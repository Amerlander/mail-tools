//go:build windows

package desktop

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"mail-tools/internal/lang"

	"golang.org/x/sys/windows"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")

	pRegisterClassExW       = user32.NewProc("RegisterClassExW")
	pCreateWindowExW        = user32.NewProc("CreateWindowExW")
	pDefWindowProcW         = user32.NewProc("DefWindowProcW")
	pDestroyWindow          = user32.NewProc("DestroyWindow")
	pGetMessageW            = user32.NewProc("GetMessageW")
	pTranslateMessage       = user32.NewProc("TranslateMessage")
	pDispatchMessageW       = user32.NewProc("DispatchMessageW")
	pPostMessageW           = user32.NewProc("PostMessageW")
	pPostQuitMessage        = user32.NewProc("PostQuitMessage")
	pCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	pAppendMenuW            = user32.NewProc("AppendMenuW")
	pSetMenuDefaultItem     = user32.NewProc("SetMenuDefaultItem")
	pTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	pDestroyMenu            = user32.NewProc("DestroyMenu")
	pSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	pGetCursorPos           = user32.NewProc("GetCursorPos")
	pRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	pMessageBoxW            = user32.NewProc("MessageBoxW")
	pCreateIconIndirect     = user32.NewProc("CreateIconIndirect")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pSetDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	pCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	pCreateBitmap           = gdi32.NewProc("CreateBitmap")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
)

const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmUser          = 0x0400
	wmApp           = 0x8000
	wmLButtonUp     = 0x0202
	wmRButtonUp     = 0x0205
	ninBalloonClick = wmUser + 5

	msgTray          = wmApp + 1 // Maus am Symbol
	msgAktualisieren = wmApp + 3
	msgMelden        = wmApp + 4

	nimAdd, nimModify, nimDelete = 0, 1, 2
	nifMessage, nifIcon, nifTip  = 0x1, 0x2, 0x4
	nifInfo                      = 0x10
	niifInfo, niifWarning        = 0x1, 0x2

	mfGrayed, mfChecked, mfSeparator = 0x1, 0x8, 0x800
	tpmRightButton, tpmReturnCmd     = 0x2, 0x100
	mbYesNo, mbIconQuestion          = 0x4, 0x20
	mbSetForeground, mbTopmost       = 0x10000, 0x40000
	idYes                            = 6
	smCxSmIcon                       = 49

	klasse = "MailToolsTray"
)

// Menuepunkte
const (
	idOeffnen = iota + 1
	idKurz
	idAbbrechen
	idZeitplan
	idAutostart
	idAgenten
	idAnfragen
	idNeustart
	idBeenden
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type point struct{ X, Y int32 }

type msg struct {
	HWnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	private uint32
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             windows.HWND
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     windows.Handle
}

type plattform struct {
	mu           sync.Mutex
	hwnd         windows.HWND
	icon         [3]windows.Handle // by Dot
	tip          string
	dot          Dot
	meldungen    []meldung
	ziel         string // the tab that a click on the notification shown last opens
	letzterKlick time.Time
	da           bool // Symbol im Infobereich angelegt
	gemeldet     bool // Fehler beim Anlegen schon ausgegeben

	toastMu      sync.Mutex // toast_windows.go
	toastsBereit bool       // Windows knows who sends them
}

type meldung struct {
	titel, text string
	warnung     bool
	ziel        string
}

// Supported: gibt es ein Tray-Symbol?
func Supported() bool { return true }

func utf16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = append(u[:len(dst)-1], 0)
	}
	copy(dst, u)
}

var (
	aktiv          *Tray // es gibt nur ein Symbol je Prozess
	wndProcPtr     = windows.NewCallback(wndProc)
	taskbarCreated uintptr
)

// Run zeigt das Symbol, bis ctx endet (eigener Thread mit Nachrichtenschleife).
func (t *Tray) Run(ctx context.Context) error {
	errc := make(chan error, 1)
	bereit := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		errc <- t.schleife(bereit)
	}()
	select {
	case <-bereit:
	case err := <-errc:
		return err
	}
	t.MeldeErledigt()       // of a run that broke off: its requests are gone
	defer t.MeldeErledigt() // and so are those of this one when it ends
	stop := time.NewTicker(2 * time.Second)
	defer stop.Stop()
	for {
		select {
		case <-ctx.Done():
			t.post(wmClose)
			return <-errc
		case err := <-errc:
			return err
		case <-stop.C:
			t.post(msgAktualisieren)
		}
	}
}

func (t *Tray) post(m uint32) {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		pPostMessageW.Call(uintptr(hwnd), uintptr(m), 0, 0)
	}
}

func (t *Tray) schleife(bereit chan struct{}) error {
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	wc := wndClassEx{WndProc: wndProcPtr, Instance: inst, ClassName: utf16(klasse)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	// scharfes Symbol und Menue bei hoher Skalierung (Windows 10 1703+, sonst egal)
	if pSetDpiAwarenessContext.Find() == nil {
		pSetDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))) // schon registriert: egal
	taskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
	aktiv = t
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16(klasse))), uintptr(unsafe.Pointer(utf16("Mail-Tools"))),
		0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return fmt.Errorf("Tray-Fenster: %v", err)
	}
	size, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
	if size == 0 {
		size = 16
	}
	t.mu.Lock()
	t.hwnd = windows.HWND(hwnd)
	for dot := range t.icon {
		t.icon[dot] = makeIcon(int(size), Dot(dot))
	}
	t.mu.Unlock()
	t.zeigen()
	close(bereit)
	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func wndProc(hwnd, m, wparam, lparam uintptr) uintptr {
	t := aktiv
	if t != nil {
		switch {
		case m == msgTray:
			switch was := lparam & 0xffff; was {
			case wmLButtonUp, ninBalloonClick:
				t.mu.Lock()
				doppelt := time.Since(t.letzterKlick) < time.Second
				t.letzterKlick = time.Now()
				ziel := ""
				if was == ninBalloonClick {
					ziel = t.ziel
				}
				t.mu.Unlock()
				if !doppelt {
					go t.Oeffnen(ziel)
				}
			case wmRButtonUp:
				t.menue()
			}
			return 0
		case m == msgAktualisieren:
			t.zeigen()
			return 0
		case m == msgMelden:
			t.melden()
			return 0
		case m == taskbarCreated && taskbarCreated != 0: // Explorer neu gestartet
			t.mu.Lock()
			t.da = false
			t.mu.Unlock()
			t.zeigen()
			return 0
		case m == wmDestroy:
			t.shell(nimDelete, notifyIconData{})
			pPostQuitMessage.Call(0)
			return 0
		case m == wmClose:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wparam, lparam)
	return r
}

func (t *Tray) shell(op uintptr, nid notifyIconData) bool {
	t.mu.Lock()
	nid.HWnd = t.hwnd
	t.mu.Unlock()
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.UID = 1
	r, _, _ := pShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(&nid)))
	return r != 0
}

// zeigen: Symbol anlegen oder Tooltip und Symbol nachfuehren, wenn sich etwas geaendert hat. Fehlt es (Explorer beim
// Anmelden noch nicht bereit, neu gestartet), wird es beim naechsten Aufruf neu angelegt.
func (t *Tray) zeigen() {
	z := t.Zustand()
	tip, dot := z.tip(), z.dot()
	t.mu.Lock()
	da, gleich := t.da, t.da && tip == t.tip && dot == t.dot
	t.tip, t.dot = tip, dot
	icon := t.icon[dot]
	t.mu.Unlock()
	if gleich {
		return
	}
	nid := notifyIconData{UFlags: nifMessage | nifIcon | nifTip, UCallbackMessage: msgTray, HIcon: icon}
	copyUTF16(nid.SzTip[:], tip)
	ok := da && t.shell(nimModify, nid)
	if !ok {
		t.shell(nimDelete, notifyIconData{})
		ok = t.shell(nimAdd, nid)
	}
	t.mu.Lock()
	t.da = ok
	melden := !ok && !t.gemeldet
	t.gemeldet = t.gemeldet || melden
	t.mu.Unlock()
	if melden {
		fmt.Fprintln(os.Stderr, "Tray-Symbol: Infobereich der Taskleiste nicht erreichbar, neuer Versuch alle paar Sekunden.")
	}
}

// Melde zeigt eine Windows-Benachrichtigung am Symbol (Klick darauf oeffnet die Oberflaeche); titel darf leer sein.
func (t *Tray) Melde(titel, text string, warnung bool) {
	t.meldeAn(meldung{titel, text, warnung, ""})
}

// MeldeZu: a notification that opens this tab when clicked.
func (t *Tray) MeldeZu(tab, titel, text string) {
	t.meldeAn(meldung{titel, text, false, tab})
}

func (t *Tray) meldeAn(m meldung) {
	t.mu.Lock()
	t.meldungen = append(t.meldungen, m)
	t.mu.Unlock()
	t.post(msgMelden)
}

func (t *Tray) melden() {
	t.mu.Lock()
	liste := t.meldungen
	t.meldungen = nil
	t.mu.Unlock()
	for _, m := range liste {
		nid := notifyIconData{UFlags: nifInfo, DwInfoFlags: niifInfo}
		if m.warnung {
			nid.DwInfoFlags = niifWarning
		}
		copyUTF16(nid.SzInfoTitle[:], m.titel)
		copyUTF16(nid.SzInfo[:], m.text)
		if !t.shell(nimModify, nid) {
			fmt.Fprintln(os.Stderr, "Tray-Symbol: Benachrichtigung nicht angezeigt:", m.text)
			continue
		}
		t.mu.Lock()
		t.ziel = m.ziel
		t.mu.Unlock()
	}
}

func appendMenu(menu uintptr, flags, id uintptr, text string) {
	var p uintptr
	if text != "" {
		p = uintptr(unsafe.Pointer(utf16(text)))
	}
	pAppendMenuW.Call(menu, flags, id, p)
}

// menue: Kontextmenue am Mauszeiger, mit dem aktuellen Stand.
func (t *Tray) menue() {
	z := t.Zustand()
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	if z.NeueFassung {
		switch z.Neustart {
		case "":
			appendMenu(menu, 0, idNeustart, lang.T("Neue Fassung – neu starten"))
		case "wartet":
			appendMenu(menu, mfGrayed, 0, lang.T("Neustart nach dem laufenden Vorgang …"))
		default:
			appendMenu(menu, mfGrayed, 0, lang.T("Startet neu …"))
		}
		appendMenu(menu, mfSeparator, 0, "")
	}
	appendMenu(menu, 0, idOeffnen, lang.T("Mail-Tools öffnen"))
	pSetMenuDefaultItem.Call(menu, idOeffnen, 0)
	if z.Anfragen > 0 {
		text := lang.T("Anfrage eines Agenten ansehen …")
		if z.Anfragen > 1 {
			text = lang.T("%d Anfragen von Agenten ansehen …", z.Anfragen)
		}
		appendMenu(menu, 0, idAnfragen, text)
	}
	if z.Laeuft {
		appendMenu(menu, mfGrayed, 0, z.Schritt)
		appendMenu(menu, 0, idAbbrechen, lang.T("Abbrechen"))
	} else {
		var flags uintptr
		if z.Belegt {
			flags = mfGrayed
		}
		appendMenu(menu, flags, idKurz, lang.Word(SyncName))
	}
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfGrayed, 0, z.Zeitplan)
	if z.Letzter != "" {
		appendMenu(menu, mfGrayed, 0, z.Letzter)
	}
	appendMenu(menu, 0, idZeitplan, lang.T("Zeitplan einstellen …"))
	var flags uintptr
	if z.Autostart {
		flags |= mfChecked
	}
	if !z.AutostartMoeglich {
		flags |= mfGrayed
	}
	appendMenu(menu, flags, idAutostart, lang.Word(AutostartName))
	flags = 0
	if z.Agenten {
		flags = mfChecked
	}
	appendMenu(menu, flags, idAgenten, lang.T("Zugang für Agenten"))
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, 0, idBeenden, lang.T("Beenden"))

	t.mu.Lock()
	hwnd := uintptr(t.hwnd)
	t.mu.Unlock()
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(hwnd) // sonst schliesst das Menue nicht beim Klick daneben
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	pPostMessageW.Call(hwnd, wmNull, 0, 0)
	switch cmd {
	case idOeffnen:
		go t.Oeffnen("")
	case idKurz:
		go t.Kurz()
	case idAbbrechen:
		go t.Abbrechen()
	case idZeitplan:
		go t.Oeffnen("zeitplan")
	case idAutostart:
		go t.Autostart(!z.Autostart)
	case idAgenten:
		go t.Agenten(!z.Agenten)
	case idAnfragen:
		go t.Oeffnen("freigabe")
	case idNeustart:
		go t.Neustart()
	case idBeenden:
		go func() {
			if z.Belegt && !frage(lang.T("Mail-Tools beenden?"), lang.T("Gerade läuft ein Vorgang. Beim Beenden bricht er mittendrin ab (bereits Verschobenes lässt sich rückgängig machen). Trotzdem beenden?")) {
				return
			}
			t.Beenden()
		}()
	}
	if cmd != 0 {
		t.post(msgAktualisieren)
	}
}

func frage(titel, text string) bool {
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(titel))), mbYesNo|mbIconQuestion|mbSetForeground|mbTopmost)
	return r == idYes
}

// --- Symbol (Zeichnung in symbol.go) als Windows-Icon

type bitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  windows.Handle
	HbmColor windows.Handle
}

func makeIcon(size int, dot Dot) windows.Handle {
	px := Symbol(size, dot).Pix
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+2] = px[i+2], px[i] // RGBA -> BGRA
	}
	bi := bitmapInfoHeader{Width: int32(size), Height: -int32(size), Planes: 1, BitCount: 32}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	color, _, _ := pCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 {
		return 0
	}
	defer pDeleteObject.Call(color)
	copy(unsafe.Slice((*byte)(bits), len(px)), px)
	mask := make([]byte, ((size+15)/16)*2*size)
	hmask, _, _ := pCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	defer pDeleteObject.Call(hmask)
	ii := iconInfo{FIcon: 1, HbmMask: windows.Handle(hmask), HbmColor: windows.Handle(color)}
	h, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return windows.Handle(h)
}

// Main runs the program; only the Mac needs more for that (cocoa_darwin.go).
func Main(f func() error) error { return f() }
