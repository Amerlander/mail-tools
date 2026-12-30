//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mail-tools/internal/lang"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Start mit der Anmeldung: Eintrag „Mail-Tools“ unter HKCU\...\Run. Gestartet wird ueber conhost --headless, so
// laeuft die Datei (ein Konsolenprogramm) ohne Fenster; sichtbar ist nur das Tray-Symbol.

// AutostartName is what the menu and the settings call the start at sign-in.
const AutostartName = "Mit Windows starten"

const (
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	goRunText = "Nur mit der gebauten Datei (go run ./cmd/build), nicht mit go run."
)

var runWert = "Mail-Tools" // a variable for the test

// Autostart fuer diese Datei und diesen Datenordner.
type Autostart struct {
	exe, home string
	fromEnv   bool // Datenordner nicht der Ordner der Datei: als --home mitgeben
	goRun     bool
}

// NeuerAutostart: home ist der Datenordner, fromEnv: kam er aus MAIL_TOOLS_HOME bzw. --home.
func NeuerAutostart(home string, fromEnv bool) (*Autostart, bool) {
	exe, err := os.Executable()
	if err != nil {
		return nil, false
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	a := &Autostart{exe: exe, home: home, fromEnv: fromEnv}
	if tmp, err := filepath.Abs(os.TempDir()); err == nil {
		if rel, err := filepath.Rel(tmp, filepath.Dir(exe)); err == nil && strings.HasPrefix(rel, "go-build") {
			a.goRun = true
		}
	}
	return a, true
}

// Befehl: die Zeile im Run-Schluessel.
func (a *Autostart) Befehl() string {
	sys, _ := windows.GetSystemDirectory()
	cmd := fmt.Sprintf(`"%s" --headless "%s" --hintergrund`, filepath.Join(sys, "conhost.exe"), a.exe)
	if a.fromEnv {
		cmd += fmt.Sprintf(` --home "%s"`, strings.TrimRight(a.home, `\`))
	}
	return cmd
}

func (a *Autostart) Status() (bool, string, error) {
	if a.goRun {
		return false, "", lang.Error(goRunText)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false, "", nil
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runWert)
	if err != nil {
		return false, "", nil
	}
	if !strings.EqualFold(v, a.Befehl()) {
		return false, lang.T("Eingetragen ist eine andere Datei oder ein anderer Datenordner: ") + v + lang.T(". Einschalten trägt diese Datei ein."), nil
	}
	return true, "", nil
}

// Move: the program now lies at exe, with its data beside it. The start with Windows follows if it was on.
func (a *Autostart) Move(exe string) error {
	if on, _, err := a.Status(); !on || err != nil {
		return nil
	}
	return (&Autostart{exe: exe}).Set(true)
}

func (a *Autostart) Set(on bool) error {
	if a.goRun {
		return lang.Error(goRunText)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(runWert, a.Befehl())
	}
	if err := k.DeleteValue(runWert); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
