package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
	"unsafe"

	"mail-tools/internal/lang"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The symbol in the menu bar. As usual on the Mac, a click on it opens the menu, whose first entry opens the page.

type plattform struct {
	item   objc.ID    // NSStatusItem
	images [2]objc.ID // idle, busy
	tip    string
	busy   bool
	shown  Zustand // what the open menu was made of
}

var active atomic.Pointer[Tray] // there is one symbol per process

// Supported: gibt es ein Tray-Symbol?
func Supported() bool { return true }

// Run shows the symbol until ctx ends.
func (t *Tray) Run(ctx context.Context) error {
	if !looping.Load() { // nobody at the screen (Main)
		<-ctx.Done()
		return nil
	}
	active.Store(t)
	onMainWait(t.show)
	if inBundle() {
		askForNotices() // macOS asks the owner once, best while they are there
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			onMainWait(func() {
				class("NSStatusBar").Send(sel("systemStatusBar")).Send(sel("removeStatusItem:"), t.item)
			})
			return nil
		case <-tick.C:
			z := t.Zustand()
			onMain(func() { t.update(z) })
		}
	}
}

func (t *Tray) show() {
	for i := range t.images {
		t.images[i] = menuBarImage(i == 1)
	}
	const variableLength = float64(-1)
	t.item = class("NSStatusBar").Send(sel("systemStatusBar")).Send(sel("statusItemWithLength:"), variableLength)
	t.item.Send(sel("retain"))
	button := t.item.Send(sel("button"))
	button.Send(sel("setImage:"), t.images[0])
	button.Send(sel("setAccessibilityLabel:"), nsString("Mail-Tools"))
	menu := class("NSMenu").Send(sel("new"))
	menu.Send(sel("setAutoenablesItems:"), false)
	menu.Send(sel("setDelegate:"), delegate)
	t.item.Send(sel("setMenu:"), menu)
	t.update(t.Zustand())
}

func (t *Tray) update(z Zustand) {
	tip := z.tip()
	button := t.item.Send(sel("button"))
	if tip != t.tip {
		t.tip = tip
		button.Send(sel("setToolTip:"), nsString(tip))
	}
	if busy := z.Laeuft || z.Belegt; busy != t.busy {
		t.busy = busy
		i := 0
		if busy {
			i = 1
		}
		button.Send(sel("setImage:"), t.images[i])
	}
}

// menuBarImage: 18 points high, drawn with twice the pixels. As a template macOS colours it for a light or a dark bar.
func menuBarImage(busy bool) objc.ID {
	var b bytes.Buffer
	png.Encode(&b, Template(36, busy))
	data := class("NSData").Send(sel("dataWithBytes:length:"), b.Bytes(), uint(b.Len()))
	img := class("NSImage").Send(sel("alloc")).Send(sel("initWithData:"), data)
	img.Send(sel("setSize:"), size{18, 18})
	img.Send(sel("setTemplate:"), true)
	return img
}

// fillMenu: macOS asks for the entries each time just before it opens the menu.
func fillMenu(_ objc.ID, _ objc.SEL, menu objc.ID) {
	t := active.Load()
	if t == nil {
		return
	}
	t.shown = t.Zustand()
	menu.Send(sel("removeAllItems"))
	for _, e := range menuEntries(t.shown) {
		if e.separator {
			menu.Send(sel("addItem:"), class("NSMenuItem").Send(sel("separatorItem")))
			continue
		}
		item := menu.Send(sel("addItemWithTitle:action:keyEquivalent:"), nsString(e.text), sel("menuChosen:"), nsString(""))
		item.Send(sel("setTarget:"), delegate)
		item.Send(sel("setTag:"), int(e.cmd))
		item.Send(sel("setEnabled:"), !e.greyed)
		if e.checked {
			item.Send(sel("setState:"), 1)
		}
	}
}

func menuChosen(_ objc.ID, _ objc.SEL, item objc.ID) {
	if t := active.Load(); t != nil {
		c, z := command(objc.Send[int](item, sel("tag"))), t.shown
		go func() {
			t.do(c, z, func(title, text, yes string) bool { return Ask(title, text, yes, lang.T("Abbrechen")) == 0 })
			z := t.Zustand()
			onMain(func() { t.update(z) })
		}()
	}
}

// --- Notifications

// inBundle: only a program with an Info.plist may notify; asking for the notification center without one ends it.
func inBundle() bool {
	return class("NSBundle").Send(sel("mainBundle")).Send(sel("bundleIdentifier")) != 0
}

func noticeCenter() objc.ID {
	return class("UNUserNotificationCenter").Send(sel("currentNotificationCenter"))
}

func logError(what string, err objc.ID) {
	if err != 0 {
		fmt.Fprintln(os.Stderr, what+":", goString(err.Send(sel("localizedDescription"))))
	}
}

func askForNotices() {
	onMain(func() {
		center := noticeCenter()
		center.Send(sel("setDelegate:"), delegate)
		const sound, alert = 1 << 1, 1 << 2
		done := objc.NewBlock(func(_ objc.Block, _ bool, err objc.ID) { logError("Mitteilungen", err) })
		center.Send(sel("requestAuthorizationWithOptions:completionHandler:"), uint(sound|alert), done)
		done.Release()
	})
}

// Melde shows a notification; a click on it opens the page. The title may be empty.
func (t *Tray) Melde(titel, text string, warnung bool) { t.notify("", titel, text) }

// MeldeZu: a notification that opens this tab when clicked.
func (t *Tray) MeldeZu(tab, titel, text string) { t.notify(tab, titel, text) }

// MeldeOffen: about something that waits for the owner. How long macOS shows a notification is their choice in its settings; it then stays
// in the notification center.
func (t *Tray) MeldeOffen(tab, titel, text string) { t.notify(tab, titel, text) }

func (t *Tray) MeldeErledigt() {}

func (t *Tray) notify(tab, title, text string) {
	if !looping.Load() {
		fmt.Fprintln(os.Stderr, title, text)
		return
	}
	if title == "" {
		title = "Mail-Tools"
	}
	if !inBundle() { // started from a terminal: the notification comes from the script program
		exec.Command("osascript", "-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", title, text).Start()
		return
	}
	onMain(func() {
		c := class("UNMutableNotificationContent").Send(sel("new"))
		c.Send(sel("setTitle:"), nsString(title))
		c.Send(sel("setBody:"), nsString(text))
		c.Send(sel("setUserInfo:"), class("NSDictionary").Send(sel("dictionaryWithObject:forKey:"), nsString(tab), nsString("tab")))
		id := class("NSUUID").Send(sel("UUID")).Send(sel("UUIDString"))
		r := class("UNNotificationRequest").Send(sel("requestWithIdentifier:content:trigger:"), id, c, objc.ID(0))
		done := objc.NewBlock(func(_ objc.Block, err objc.ID) { logError("Mitteilung nicht angezeigt", err) })
		noticeCenter().Send(sel("addNotificationRequest:withCompletionHandler:"), r, done)
		done.Release()
		c.Send(sel("release"))
	})
}

// willPresent: show it also while the program is in front (a dialog of it is open).
func willPresent(_ objc.ID, _ objc.SEL, _, _ objc.ID, done objc.Block) {
	const sound, list, banner = 1 << 1, 1 << 3, 1 << 4
	callBlock(done, sound|list|banner)
}

// callBlock calls a block that macOS handed over. objc.Block.Invoke only knows blocks made in Go and panics on others.
func callBlock(b objc.Block, args ...uintptr) {
	layout := *(**[3]uintptr)(unsafe.Pointer(&b)) // isa, flags and reserved, the function
	purego.SyscallN(layout[2], append([]uintptr{uintptr(b)}, args...)...)
}

var noticeAt atomic.Int64 // when a notification was clicked last; macOS reports that as opening the app too (reopened)

func noticeClicked(_ objc.ID, _ objc.SEL, _, response objc.ID, done objc.Block) {
	noticeAt.Store(time.Now().UnixNano())
	info := response.Send(sel("notification")).Send(sel("request")).Send(sel("content")).Send(sel("userInfo"))
	tab := goString(info.Send(sel("objectForKey:"), nsString("tab")))
	if t := active.Load(); t != nil {
		go t.Oeffnen(tab)
	}
	callBlock(done)
}
