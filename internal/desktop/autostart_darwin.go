package desktop

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/macapp"
)

// AutostartName is what the menu and the settings call the start at sign-in.
const AutostartName = "Bei der Anmeldung starten"

const goRunText = "Nur mit der gebauten Datei (go run ./cmd/build), nicht mit go run."

// Autostart: a file in ~/Library/LaunchAgents, which macOS reads at the next sign-in. It then says once that Mail-Tools
// starts by itself, and lists it under System Settings › General › Login Items.
type Autostart struct {
	exe, home string
	fromEnv   bool   // the data folder was chosen: hand it over as --home
	dir       string // LaunchAgents
	problem   string // why it cannot be switched on
}

// NeuerAutostart: home is the data folder, fromEnv: it came from MAIL_TOOLS_HOME or --home.
func NeuerAutostart(home string, fromEnv bool) (*Autostart, bool) {
	exe, err := os.Executable()
	if err != nil {
		return nil, false
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return nil, false
	}
	a := &Autostart{exe: exe, home: home, fromEnv: fromEnv, dir: filepath.Join(user, "Library", "LaunchAgents")}
	switch {
	case strings.Contains(exe, "/go-build"):
		a.problem = lang.Word(goRunText)
	case macapp.Translocated(exe):
		a.problem = lang.T("Dazu muss Mail-Tools im Ordner „Programme“ liegen.")
	}
	return a, true
}

func (a *Autostart) file() string { return filepath.Join(a.dir, macapp.ID+".plist") }

func (a *Autostart) plist() []byte {
	args := []string{a.exe, "--hintergrund"}
	if a.fromEnv {
		args = append(args, "--home", a.home)
	}
	var b bytes.Buffer
	b.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + macapp.ID + `</string>
	<key>AssociatedBundleIdentifiers</key>
	<string>` + macapp.ID + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, s := range args {
		b.WriteString("\t\t<string>")
		xml.EscapeText(&b, []byte(s))
		b.WriteString("</string>\n")
	}
	// AbandonProcessGroup: after an update the new version, started by this one, must survive its end
	b.WriteString(`	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>AbandonProcessGroup</key>
	<true/>
</dict>
</plist>
`)
	return b.Bytes()
}

// Status: is it set up? The text says what else there is to know.
func (a *Autostart) Status() (bool, string, error) {
	if a.problem != "" {
		return false, "", errors.New(a.problem)
	}
	b, err := os.ReadFile(a.file())
	if err != nil {
		return false, "", nil
	}
	if !bytes.Equal(b, a.plist()) {
		return false, lang.T("Eingetragen ist ein anderes Mail-Tools oder ein anderer Datenordner. Einschalten trägt dieses ein."), nil
	}
	return true, "", nil
}

// Move: the program now lies at exe. The start at sign-in follows if it was on.
func (a *Autostart) Move(exe string) error {
	if on, _, err := a.Status(); !on || err != nil {
		return nil
	}
	moved := *a
	moved.exe = exe
	return moved.Set(true)
}

func (a *Autostart) Set(on bool) error {
	if a.problem != "" {
		return errors.New(a.problem)
	}
	if !on { // launchd is not told: it would end this very program if it started it
		if err := os.Remove(a.file()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(a.file(), a.plist(), 0o644)
}
