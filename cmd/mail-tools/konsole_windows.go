//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/term"

	"mail-tools/internal/home"
	"mail-tools/internal/lang"
)

// Ohne Konsolenfenster: das Manifest (winres/mail-tools.manifest, consoleAllocationPolicy „detached“, ab Windows 11
// 24H2) sagt Windows, der Datei beim Start aus dem Explorer (Doppelklick, Verknuepfung, Startmenue) keine Konsole zu
// geben; sichtbar ist dann nur das Tray-Symbol. Aus einer Shell gestartet erbt sie deren Konsole wie jedes
// Konsolenprogramm (die Shell wartet, Ausgabe und Passwortabfrage dort). Aeltere Windows-Versionen ueberlesen das
// Manifest und oeffnen das Fenster wie bisher.
//
// Die Ressourcen-Dateien rsrc_windows_*.syso (von go build eingebunden) enthalten neben dem Manifest Name und Symbol der
// Datei (winres/winres.json): Benachrichtigungen, Explorer und Task-Manager zeigen „Mail-Tools“ (FileDescription) statt
// mail-tools.exe. Neu erzeugen: go generate ./cmd/mail-tools
//
//go:generate go run winres/symbol.go
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --arch amd64,arm64

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procAllocConsole = kernel32.NewProc("AllocConsole")
	procSetTitle     = kernel32.NewProc("SetConsoleTitleW")
	procConsoleWnd   = kernel32.NewProc("GetConsoleWindow")
	user32           = windows.NewLazySystemDLL("user32.dll")
	procMessageBox   = user32.NewProc("MessageBoxW")
	procForeground   = user32.NewProc("SetForegroundWindow")
)

// ohneKonsoleGestartet: weder Konsole noch umgeleitete Ausgabe, also aus dem Explorer gestartet. Ueber
// conhost --headless (Autostart) haengt der Prozess an einer unsichtbaren Konsole, in einer Shell an deren Konsole,
// von Programmen mit umgeleiteter Ausgabe gestartet hat er gueltige Handles: dann bleibt alles wie bisher.
// Beim Neustart auf eine neue Fassung startet die alte Instanz die neue ohne Konsole (neustartAttr), mit Handles nach NUL.
func ohneKonsoleGestartet() bool {
	if os.Getenv(neustartEnv) != "" {
		return true
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr("CONOUT$"), windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		windows.CloseHandle(h)
		return false
	}
	return !gueltig(os.Stdout)
}

func gueltig(f *os.File) bool {
	if f == nil {
		return false
	}
	h := windows.Handle(f.Fd())
	_, err := windows.GetFileType(h)
	return h != 0 && h != windows.InvalidHandle && err == nil
}

// stdNachNul: ohne Konsole gibt Windows keine gueltigen Standard-Handles mit; Ausgaben und gestartete Programme
// (PowerShell fuer Tresor und Hello) gehen dann nach NUL statt an ungueltigen Handles zu scheitern.
func stdNachNul() {
	for _, f := range []**os.File{&os.Stdin, &os.Stdout, &os.Stderr} {
		if gueltig(*f) {
			continue
		}
		if n, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
			*f = n
		}
	}
}

// konsoleAnlegen oeffnet ein Konsolenfenster fuer diesen Prozess (hat er schon eines, dieses) und liefert dessen
// Ein- und Ausgabe.
func konsoleAnlegen(titel string) (in, out *os.File, err error) {
	procAllocConsole.Call()
	if t, err := windows.UTF16PtrFromString(titel); err == nil {
		procSetTitle.Call(uintptr(unsafe.Pointer(t)))
	}
	if w, _, _ := procConsoleWnd.Call(); w != 0 {
		procForeground.Call(w)
	}
	in, err1 := os.OpenFile("CONIN$", os.O_RDWR, 0)
	out, err2 := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err := errors.Join(err1, err2); err != nil {
		return nil, nil, err
	}
	return in, out, nil
}

// befehlsKonsole: ein Befehl (check, sort, undo) ohne Konsole gestartet, etwa ueber eine Verknuepfung, bekommt
// ein eigenes Fenster wie bisher.
func befehlsKonsole() {
	if in, out, err := konsoleAnlegen("Mail-Tools"); err == nil {
		os.Stdin, os.Stdout, os.Stderr = in, out, out
	}
}

var abfrageMu sync.Mutex

// konsolenAbfrage fragt das Master-Passwort in einem eigenen Konsolenfenster ab (Start ohne Konsole): die
// Datei startet sich dafuer selbst mit passwortBefehl in einer neuen Konsole und liest die Eingabe aus deren
// Ausgabe. Ein eigener Prozess, damit Schliessen des Fensters nur die Abfrage beendet und nicht Mail-Tools.
func konsolenAbfrage(question string) (string, error) {
	abfrageMu.Lock()
	defer abfrageMu.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(exe, passwortBefehl, question)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", lang.Error("Master-Passwort: Abfrage abgebrochen")
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// passwortFenster: der Kindprozess von konsolenAbfrage, in seiner eigenen Konsole; das Passwort geht an die
// umgeleitete Standardausgabe.
func passwortFenster(question string) error {
	// CREATE_NEW_CONSOLE gibt dem Kind keine Konsole, wenn das Manifest „detached“ sagt: selbst anlegen
	in, con, err := konsoleAnlegen(lang.T("Mail-Tools – Master-Passwort"))
	if err != nil {
		return err
	}
	fmt.Fprint(con, question)
	b, err := term.ReadPassword(int(in.Fd()))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, string(b))
	return err
}

// neustartAttr: die neue Fassung ohne Konsole und unabhaengig von dieser Instanz starten.
func neustartAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
}

// fehlerFenster zeigt einen Fehler, der Mail-Tools ohne Konsole beendet, als Meldungsfenster.
func fehlerFenster(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("Mail-Tools")
	const mbIconError = 0x10
	procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), mbIconError)
}

const backgroundPrompt = "Master-Passwort: im Hintergrund keine Abfrage möglich. Mail-Tools beenden und per Doppelklick starten (oder den Tresor mit Windows Hello oder Windows-Konto anlegen)."

// settle: under Windows the page offers the move (umzug.go).
func settle(home.Home, bool) (bool, error) { return false, nil }
