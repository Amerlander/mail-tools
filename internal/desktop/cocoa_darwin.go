package desktop

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"mail-tools/internal/lang"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// AppKit without cgo (purego), so that the Mac program can be built on any system. AppKit wants to be used from the first
// thread of the process only, and that one has to run its event loop: Main does so while the program itself runs beside it,
// and everything that touches AppKit goes through onMain.

func init() {
	runtime.LockOSThread() // main() stays on the first thread
	loadOnce = sync.OnceValue(load)
}

type (
	point struct{ X, Y float64 }
	size  struct{ W, H float64 }
	rect  struct {
		Origin point
		Size   size
	}
)

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func nsString(s string) objc.ID {
	return class("NSString").Send(sel("stringWithUTF8String:"), s)
}

func goString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, sel("UTF8String"))
}

var (
	app      objc.ID // NSApplication
	delegate objc.ID // the one object that AppKit calls back
	looping  atomic.Bool
	quitting atomic.Bool // the system or the Dock asked the program to end and waits for an answer

	jobsMu sync.Mutex
	jobs   []func()
)

// hasScreen: is somebody signed in at the screen? Over SSH there is no menu bar, and AppKit would end the program.
func hasScreen() bool {
	lib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return false
	}
	var session func() uintptr
	purego.RegisterLibFunc(&session, lib, "CGSessionCopyCurrentDictionary")
	return session() != 0
}

var loadOnce func() error

func load() error {
	for _, f := range []string{"AppKit", "UserNotifications"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+f+".framework/"+f, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			return err
		}
	}
	c, err := objc.RegisterClass("MailToolsDelegate", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{Cmd: sel("job:"), Fn: func(objc.ID, objc.SEL, objc.ID) { nextJob() }},
		{Cmd: sel("applicationShouldHandleReopen:hasVisibleWindows:"), Fn: reopened},
		{Cmd: sel("applicationShouldTerminate:"), Fn: shouldTerminate},
		{Cmd: sel("menuNeedsUpdate:"), Fn: fillMenu},
		{Cmd: sel("menuChosen:"), Fn: menuChosen},
		{Cmd: sel("userNotificationCenter:willPresentNotification:withCompletionHandler:"), Fn: willPresent},
		{Cmd: sel("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"), Fn: noticeClicked},
	})
	if err != nil {
		return err
	}
	delegate = objc.ID(c).Send(sel("new"))
	app = class("NSApplication").Send(sel("sharedApplication"))
	app.Send(sel("setActivationPolicy:"), 1) // accessory: menu bar only, no Dock (as LSUIElement in Info.plist)
	app.Send(sel("setDelegate:"), delegate)
	app.Send(sel("setMainMenu:"), editMenu())
	return nil
}

// editMenu is never seen, but without it ⌘V does nothing in the field for the master password.
func editMenu() objc.ID {
	menu := func() objc.ID { return class("NSMenu").Send(sel("new")) }
	bar, sub := menu(), menu()
	for _, e := range [][3]string{{lang.T("Ausschneiden"), "cut:", "x"}, {lang.T("Kopieren"), "copy:", "c"}, {lang.T("Einsetzen"), "paste:", "v"}, {lang.T("Alles auswählen"), "selectAll:", "a"}} {
		sub.Send(sel("addItemWithTitle:action:keyEquivalent:"), nsString(e[0]), sel(e[1]), nsString(e[2]))
	}
	item := bar.Send(sel("addItemWithTitle:action:keyEquivalent:"), nsString(lang.T("Bearbeiten")), objc.SEL(0), nsString(""))
	item.Send(sel("setSubmenu:"), sub)
	return bar
}

// Main runs the program f beside the event loop of the system and ends with it. To be called from main().
func Main(f func() error) error {
	if !hasScreen() {
		return f()
	}
	if err := loadOnce(); err != nil {
		return f()
	}
	end := make(chan error, 1)
	looping.Store(true)
	go func() {
		err := f()
		end <- err
		onMain(func() {
			if quitting.Load() && err == nil {
				app.Send(sel("replyToApplicationShouldTerminate:"), true) // ends the process
			}
			app.Send(sel("stop:"), objc.ID(0))
			// stop takes effect after the next event
			e := class("NSEvent").Send(sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
				uint(15), point{}, uint(0), float64(0), 0, objc.ID(0), int16(0), 0, 0)
			app.Send(sel("postEvent:atStart:"), e, true)
		})
	}()
	app.Send(sel("run"))
	looping.Store(false)
	return <-end
}

// onMain runs f on the first thread soon, also while a menu or a dialog is open.
func onMain(f func()) {
	jobsMu.Lock()
	jobs = append(jobs, f)
	jobsMu.Unlock()
	delegate.Send(sel("performSelectorOnMainThread:withObject:waitUntilDone:"), sel("job:"), objc.ID(0), false)
}

func nextJob() {
	jobsMu.Lock()
	var f func()
	if len(jobs) > 0 {
		f, jobs = jobs[0], jobs[1:]
	}
	jobsMu.Unlock()
	if f != nil {
		f()
	}
}

// onMainWait must not be called from the first thread while the loop runs; before and after it runs f right here.
func onMainWait(f func()) {
	if !looping.Load() {
		f()
		return
	}
	done := make(chan struct{})
	onMain(func() { defer close(done); f() })
	<-done
}

// The program was opened once more in the Finder or the Dock: macOS starts no second one but tells the running one.
func reopened(_ objc.ID, _ objc.SEL, _ objc.ID, _ bool) bool {
	if t := active.Load(); t != nil {
		go func() {
			time.Sleep(300 * time.Millisecond)
			if time.Since(time.Unix(0, noticeAt.Load())) > time.Second { // else a click on a notification: it opens its own page
				t.Oeffnen("")
			}
		}()
	}
	return false
}

// shouldTerminate: signing out, shutting down, or „Beenden“ from outside. Main answers once everything is put away.
func shouldTerminate(objc.ID, objc.SEL, objc.ID) uint {
	const now, later = 1, 2
	t := active.Load()
	if t == nil {
		return now
	}
	quitting.Store(true)
	go t.Beenden()
	return later
}

// --- Dialogs

var errNoScreen = lang.Error("kein Bildschirm für die Abfrage")

func newAlert(title, text string, buttons ...string) objc.ID {
	a := class("NSAlert").Send(sel("new"))
	a.Send(sel("setMessageText:"), nsString(title))
	a.Send(sel("setInformativeText:"), nsString(text))
	for _, b := range buttons {
		a.Send(sel("addButtonWithTitle:"), nsString(b))
	}
	return a
}

// runAlert says which button was pressed, from 0. A program that lives in the menu bar only is not let to the front by
// macOS, and its dialog would not get the keyboard; so it is an ordinary one with a symbol in the Dock while it asks.
func runAlert(a objc.ID) int {
	const regular, accessory = 0, 1
	app.Send(sel("setActivationPolicy:"), regular)
	defer app.Send(sel("setActivationPolicy:"), accessory)
	app.Send(sel("activateIgnoringOtherApps:"), true)
	window := a.Send(sel("window"))
	const floating = 3 // above the browser, where the owner may just have clicked
	window.Send(sel("setLevel:"), floating)
	window.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
	const first = 1000 // NSAlertFirstButtonReturn
	n := objc.Send[int](a, sel("runModal"))
	window.Send(sel("orderOut:"), objc.ID(0))
	a.Send(sel("release"))
	return n - first
}

// Ask shows a question with these buttons, the first of them for Return. It says which was pressed; -1: could not ask.
func Ask(title, text string, buttons ...string) int {
	if !hasScreen() || loadOnce() != nil {
		return -1
	}
	n := -1
	onMainWait(func() { n = runAlert(newAlert(title, text, buttons...)) })
	return n
}

// AskPassword asks in a window of its own; what is typed stays hidden.
func AskPassword(question string) (string, error) {
	if !hasScreen() || loadOnce() != nil {
		return "", errNoScreen
	}
	password, ok := "", false
	onMainWait(func() {
		a := newAlert(question, lang.T("Mail-Tools braucht es, um die Passwörter deiner Postfächer zu entschlüsseln."), "OK", lang.T("Abbrechen"))
		field := class("NSSecureTextField").Send(sel("alloc")).Send(sel("initWithFrame:"), rect{Size: size{260, 24}})
		a.Send(sel("setAccessoryView:"), field)
		a.Send(sel("window")).Send(sel("setInitialFirstResponder:"), field)
		if ok = runAlert(a) == 0; ok {
			password = goString(field.Send(sel("stringValue")))
		}
		field.Send(sel("release"))
	})
	if !ok {
		return "", lang.Error("Eingabe abgebrochen")
	}
	return password, nil
}
