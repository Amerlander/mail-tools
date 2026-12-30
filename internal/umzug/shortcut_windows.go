package umzug

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"mail-tools/internal/lang"

	"golang.org/x/sys/windows"
)

// The entry in the start menu is a shortcut (.lnk), written and read by Windows itself (IShellLinkW, IPersistFile).

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW   = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type unknown struct {
	queryInterface, addRef, release uintptr
}

type shellLink struct{ vtbl *shellLinkVtbl }

type shellLinkVtbl struct {
	unknown
	getPath, getIDList, setIDList, getDescription, setDescription, getWorkingDirectory, setWorkingDirectory, getArguments,
	setArguments, getHotkey, setHotkey, getShowCmd, setShowCmd, getIconLocation, setIconLocation, setRelativePath, resolve, setPath uintptr
}

type persistFile struct{ vtbl *persistFileVtbl }

type persistFileVtbl struct {
	unknown
	getClassID, isDirty, load, save, saveCompleted, getCurFile uintptr
}

func hresult(r uintptr) error {
	if int32(r) < 0 {
		return syscall.Errno(uint32(r))
	}
	return nil
}

// withLink gives fn an empty shortcut and its file side.
func withLink(fn func(l *shellLink, f *persistFile) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if err == nil || errors.Is(err, syscall.Errno(1)) { // S_FALSE: already done on this thread, still to be paired
		defer windows.CoUninitialize()
	}
	var l *shellLink
	const inProcess = 1
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, inProcess, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&l)))
	if err := hresult(r); err != nil {
		return err
	}
	defer syscall.SyscallN(l.vtbl.release, uintptr(unsafe.Pointer(l)))
	var f *persistFile
	r, _, _ = syscall.SyscallN(l.vtbl.queryInterface, uintptr(unsafe.Pointer(l)), uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&f)))
	if err := hresult(r); err != nil {
		return err
	}
	defer syscall.SyscallN(f.vtbl.release, uintptr(unsafe.Pointer(f)))
	return fn(l, f)
}

// AddShortcut adds „Mail-Tools“ to the start menu. An entry that leads to another Mail-Tools which still exists stays; the
// new one is then called „Mail-Tools 2“.
func AddShortcut(menu, exe string) error {
	if menu == "" {
		return lang.Error("Windows nennt keinen Ordner dafür")
	}
	if err := os.MkdirAll(menu, 0o755); err != nil {
		return err
	}
	for i := 1; ; i++ {
		file := filepath.Join(menu, ownName+".lnk")
		if i > 1 {
			file = filepath.Join(menu, fmt.Sprintf("%s %d.lnk", ownName, i))
		}
		if _, err := os.Stat(file); err == nil {
			to, err := readShortcut(file)
			if err == nil && strings.EqualFold(to, exe) {
				return nil
			}
			if err != nil || isFile(to) {
				continue
			}
		}
		return writeShortcut(file, exe)
	}
}

// ShortcutTarget: the program file that „Mail-Tools“ in the start menu leads to, empty if there is none.
func ShortcutTarget(menu string) string {
	file := filepath.Join(menu, ownName+".lnk")
	if menu == "" || !isFile(file) {
		return ""
	}
	to, _ := readShortcut(file)
	return to
}

func writeShortcut(file, exe string) error {
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	return withLink(func(l *shellLink, f *persistFile) error {
		self := uintptr(unsafe.Pointer(l))
		r, _, _ := syscall.SyscallN(l.vtbl.setPath, self, uintptr(unsafe.Pointer(path)))
		if err := hresult(r); err != nil {
			return err
		}
		r, _, _ = syscall.SyscallN(l.vtbl.setWorkingDirectory, self, uintptr(unsafe.Pointer(dir)))
		if err := hresult(r); err != nil {
			return err
		}
		r, _, _ = syscall.SyscallN(f.vtbl.save, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(name)), 1)
		return hresult(r)
	})
}

func readShortcut(file string) (string, error) {
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 1024)
	err = withLink(func(l *shellLink, f *persistFile) error {
		r, _, _ := syscall.SyscallN(f.vtbl.load, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(name)), 0)
		if err := hresult(r); err != nil {
			return err
		}
		r, _, _ = syscall.SyscallN(l.vtbl.getPath, uintptr(unsafe.Pointer(l)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		return hresult(r)
	})
	return windows.UTF16ToString(buf), err
}
