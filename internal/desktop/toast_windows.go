//go:build windows

package desktop

import (
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"mail-tools/internal/lang"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// A notification that stays on the screen until somebody answers it. Those of the tray symbol (Shell_NotifyIcon) are gone after five
// seconds and cannot say otherwise; this one is a toast of the scenario “reminder”, through the Windows Runtime. A click opens its address
// in the browser, so nobody has to listen for it.
//
// Windows shows toasts only for a program it knows by an ID: AppUserModelId\MailTools in the registry of the user, with name and picture.

const (
	toastID  = "MailTools"
	toastKey = `Software\Classes\AppUserModelId\` + toastID
)

var (
	combase                 = windows.NewLazySystemDLL("combase.dll")
	pRoInitialize           = combase.NewProc("RoInitialize")
	pRoActivateInstance     = combase.NewProc("RoActivateInstance")
	pRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	pWindowsCreateString    = combase.NewProc("WindowsCreateString")
	pWindowsDeleteString    = combase.NewProc("WindowsDeleteString")

	iidXMLDocument   = windows.GUID{Data1: 0xF7F3A506, Data2: 0x1E87, Data3: 0x42D6, Data4: [8]byte{0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94}}
	iidXMLDocumentIO = windows.GUID{Data1: 0x6CD0E74E, Data2: 0xEE65, Data3: 0x4489, Data4: [8]byte{0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37}}
	iidToastFactory  = windows.GUID{Data1: 0x04124B20, Data2: 0x82C6, Data3: 0x4229, Data4: [8]byte{0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53}}
	iidToastManager  = windows.GUID{Data1: 0x50AC103F, Data2: 0xD235, Data3: 0x4598, Data4: [8]byte{0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4}}
	iidToastManager2 = windows.GUID{Data1: 0x7AB93C52, Data2: 0x0E48, Data3: 0x4750, Data4: [8]byte{0xBA, 0x9D, 0x1A, 0x41, 0x13, 0x98, 0x18, 0x47}}
)

// The place of a method in its interface: IUnknown has the first three, IInspectable the next three.
const (
	methodQuery   = 0
	methodRelease = 2

	methodLoadXML        = 6 // IXmlDocumentIO
	methodCreateToast    = 6 // IToastNotificationFactory
	methodCreateNotifier = 7 // IToastNotificationManagerStatics, with the ID of the program
	methodHistory        = 6 // IToastNotificationManagerStatics2
	methodClear          = 12
	methodShow           = 6 // IToastNotifier
)

type comObject struct{ methods *[16]uintptr }

// What is passed as an address must not move meanwhile, as with a LazyProc.
//
//go:uintptrescapes
func (o *comObject) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hresult(r)
}

func (o *comObject) release() { o.call(methodRelease) }

func (o *comObject) as(id *windows.GUID) (out *comObject, err error) {
	err = o.call(methodQuery, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&out)))
	return out, err
}

func hresult(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("HRESULT 0x%08x", uint32(r))
	}
	return nil
}

func hstring(s string) (h uintptr, err error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	r, _, _ := pWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, hresult(r)
}

func factory(class string, id *windows.GUID) (out *comObject, err error) {
	name, err := hstring(class)
	if err != nil {
		return nil, err
	}
	defer pWindowsDeleteString.Call(name)
	r, _, _ := pRoGetActivationFactory.Call(name, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&out)))
	return out, hresult(r)
}

var runtimeThread = sync.OnceValues(func() (chan<- func(), error) {
	if err := pRoInitialize.Find(); err != nil { // before Windows 8
		return nil, err
	}
	jobs, ready := make(chan func()), make(chan error)
	go func() {
		runtime.LockOSThread()
		const multithreaded = 1
		r, _, _ := pRoInitialize.Call(multithreaded)
		ready <- hresult(r)
		for f := range jobs {
			f()
		}
	}()
	return jobs, <-ready
})

// inRuntime runs f on the one thread that has the Windows Runtime. It stays: with a thread for each call the runtime ends in between, and
// what comes right after that is refused (0x80080008, “server is stopping”).
func inRuntime(f func() error) error {
	jobs, err := runtimeThread()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	jobs <- func() { done <- f() }
	return <-done
}

// toastXML: what Windows shows, with a button because a reminder without one goes away like any other.
func toastXML(title, text, url string) string {
	esc := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Sprintf(`<toast scenario="reminder" activationType="protocol" launch="%[3]s"><visual><binding template="ToastGeneric"><text>%[1]s</text><text>%[2]s</text></binding></visual>`+
		`<actions><action content="%[4]s" activationType="protocol" arguments="%[3]s"/><action content="%[5]s" activationType="system" arguments="dismiss"/></actions></toast>`,
		esc(title), esc(text), esc(url), esc(lang.T("Ansehen")), esc(lang.T("Später")))
}

func showToast(title, text, url string) error {
	return inRuntime(func() error {
		class, err := hstring("Windows.Data.Xml.Dom.XmlDocument")
		if err != nil {
			return err
		}
		defer pWindowsDeleteString.Call(class)
		var made *comObject
		if r, _, _ := pRoActivateInstance.Call(class, uintptr(unsafe.Pointer(&made))); hresult(r) != nil {
			return hresult(r)
		}
		defer made.release()
		loader, err := made.as(&iidXMLDocumentIO)
		if err != nil {
			return err
		}
		defer loader.release()
		content, err := hstring(toastXML(title, text, url))
		if err != nil {
			return err
		}
		defer pWindowsDeleteString.Call(content)
		if err := loader.call(methodLoadXML, content); err != nil {
			return err
		}
		doc, err := made.as(&iidXMLDocument)
		if err != nil {
			return err
		}
		defer doc.release()

		maker, err := factory("Windows.UI.Notifications.ToastNotification", &iidToastFactory)
		if err != nil {
			return err
		}
		defer maker.release()
		var toast *comObject
		if err := maker.call(methodCreateToast, uintptr(unsafe.Pointer(doc)), uintptr(unsafe.Pointer(&toast))); err != nil {
			return err
		}
		defer toast.release()

		manager, err := factory("Windows.UI.Notifications.ToastNotificationManager", &iidToastManager)
		if err != nil {
			return err
		}
		defer manager.release()
		id, err := hstring(toastID)
		if err != nil {
			return err
		}
		defer pWindowsDeleteString.Call(id)
		var notifier *comObject
		if err := manager.call(methodCreateNotifier, id, uintptr(unsafe.Pointer(&notifier))); err != nil {
			return err
		}
		defer notifier.release()
		return notifier.call(methodShow, uintptr(unsafe.Pointer(toast)))
	})
}

// clearToasts takes them from the screen and out of the notification center.
func clearToasts() error {
	return inRuntime(func() error {
		manager, err := factory("Windows.UI.Notifications.ToastNotificationManager", &iidToastManager2)
		if err != nil {
			return err
		}
		defer manager.release()
		var history *comObject
		if err := manager.call(methodHistory, uintptr(unsafe.Pointer(&history))); err != nil {
			return err
		}
		defer history.release()
		id, err := hstring(toastID)
		if err != nil {
			return err
		}
		defer pWindowsDeleteString.Call(id)
		return history.call(methodClear, id)
	})
}

// registerToasts tells Windows who sends them. The picture has to be a file.
func registerToasts(picture string) error {
	if err := os.MkdirAll(filepath.Dir(picture), 0o700); err != nil {
		return err
	}
	f, err := os.Create(picture)
	if err != nil {
		return err
	}
	if err := errors.Join(png.Encode(f, Symbol(96, NoDot)), f.Close()); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, toastKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return errors.Join(k.SetStringValue("DisplayName", "Mail-Tools"), k.SetStringValue("IconUri", picture))
}

func toastsRegistered() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, toastKey, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
	}
	return err == nil
}

// MeldeOffen: a notification about something that waits for the owner. It stays until they click it away or MeldeErledigt takes it back,
// and replaces the one before. If Windows does not take it, one of the tray symbol has to do.
func (t *Tray) MeldeOffen(tab, titel, text string) {
	if t.MeldungsBild == "" || t.Adresse == nil {
		t.MeldeZu(tab, titel, text)
		return
	}
	t.toastMu.Lock()
	defer t.toastMu.Unlock()
	var err error
	if !t.toastsBereit {
		err = registerToasts(t.MeldungsBild)
		t.toastsBereit = err == nil
	}
	if err == nil {
		clearToasts() // nothing there: nothing to take back
		err = showToast(titel, text, t.Adresse(tab))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Toast:", err)
		t.MeldeZu(tab, titel, text)
	}
}

// MeldeErledigt takes back what MeldeOffen showed.
func (t *Tray) MeldeErledigt() {
	t.toastMu.Lock()
	defer t.toastMu.Unlock()
	if t.MeldungsBild != "" && toastsRegistered() {
		clearToasts()
	}
}
