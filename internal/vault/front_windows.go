package vault

import (
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

// The window of Windows Hello belongs to a program of Windows, which often opens it behind the others, because a process
// without a window asked for it. Windows Hello has no way to say where it is to open, so it is looked for and brought forward.

const (
	promptClass   = "Credential Dialog Xaml Host"
	promptProgram = "CredentialUIBroker.exe"
)

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	procIsIconic   = user32.NewProc("IsIconic")
	procShowWindow = user32.NewProc("ShowWindow")
	procForeground = user32.NewProc("SetForegroundWindow")
	procKeybdEvent = user32.NewProc("keybd_event")
)

var lookedFor struct {
	sync.Mutex
	window windows.HWND
}

var lookAt = syscall.NewCallback(func(w windows.HWND, _ uintptr) uintptr {
	if !isPrompt(w) {
		return 1 // the next one
	}
	lookedFor.window = w
	return 0
})

func findPrompt() windows.HWND {
	lookedFor.Lock()
	defer lookedFor.Unlock()
	lookedFor.window = 0
	windows.EnumWindows(lookAt, nil) // that it ended at the first match counts as an error
	return lookedFor.window
}

func isPrompt(w windows.HWND) bool {
	if !windows.IsWindowVisible(w) {
		return false
	}
	class := make([]uint16, 128)
	if n, err := windows.GetClassName(w, &class[0], int32(len(class))); err == nil && windows.UTF16ToString(class[:n]) == promptClass {
		return true
	}
	return strings.EqualFold(programOf(w), promptProgram) // should another version of Windows call the window otherwise
}

func programOf(w windows.HWND) string {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(w, &pid); err != nil {
		return ""
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	name := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(name))
	if windows.QueryFullProcessImageName(p, 0, &name[0], &n) != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(name[:n]))
}

func frontPrompt() bool {
	w := findPrompt()
	return w != 0 && toFront(w)
}

func toFront(w windows.HWND) bool {
	if minimized, _, _ := procIsIconic.Call(uintptr(w)); minimized != 0 {
		const restore = 9
		procShowWindow.Call(uintptr(w), restore)
	}
	procForeground.Call(uintptr(w))
	if windows.GetForegroundWindow() == w {
		return true
	}
	// Windows lets only the program in front do this, and that is the browser; or one that got the last key. A tap of Alt is one.
	const alt, extended, up = 0x12, 1, 2
	procKeybdEvent.Call(alt, 0, extended, 0)
	ok, _, _ := procForeground.Call(uintptr(w))
	procKeybdEvent.Call(alt, 0, extended|up, 0)
	return ok != 0
}
