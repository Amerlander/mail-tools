package macapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/update"
)

// Under Windows the program asks on its page for a home (internal/umzug), since its data lies beside it. On the Mac the place
// is a given, the folder „Programme“, and the data stays where it is; so a short question before the start is enough.

// Mover puts an app that runs from the downloads folder into the folder „Programme“.
type Mover struct {
	App    string // the running app
	Home   string // the user's folder
	Data   string // the data folder, which remembers that the owner wants it to stay
	System string // /Applications

	Ask  func(title, text string, buttons ...string) int
	Open func(app string) error // start the app there

	Edition func(exe string) update.Edition // nil: update.ReadEdition
}

const marker = "home.json" // as in internal/umzug: the place was chosen, do not ask again

// Offered: does the app run from where it was downloaded or from a disk image, and was nothing decided yet?
// Unpacked together with the guide, it lies in a folder of its own among the downloads.
func (m *Mover) Offered() bool {
	if _, err := os.Stat(filepath.Join(m.Data, marker)); err == nil {
		return false
	}
	return Translocated(m.App) || strings.HasPrefix(m.App, "/Volumes/") || strings.HasPrefix(m.App, filepath.Join(m.Home, "Downloads")+string(filepath.Separator))
}

func (m *Mover) edition(app string) update.Edition {
	if m.Edition != nil {
		return m.Edition(Exe(app))
	}
	return update.ReadEdition(Exe(app))
}

// target: /Applications, or the folder of that name in the user's own if they may not write there.
func (m *Mover) target() (string, error) {
	if probe, err := os.CreateTemp(m.System, ".mail-tools-"); err == nil {
		probe.Close()
		return m.System, os.Remove(probe.Name())
	}
	own := filepath.Join(m.Home, "Applications")
	return own, os.MkdirAll(own, 0o755)
}

// Settle asks, and moves if the owner agrees. moved: the app runs from its new place now, and this one has to end.
func (m *Mover) Settle() (moved bool, err error) {
	if !m.Offered() {
		return false, nil
	}
	dir, err := m.target()
	if err != nil {
		return false, err
	}
	to := filepath.Join(dir, Name)
	title, text := lang.T("Mail-Tools in den Ordner „Programme“ bewegen?"),
		lang.T("Von dort aktualisiert es sich selbst und kann bei der Anmeldung starten. Den Download brauchst du danach nicht mehr.")
	buttons := []string{lang.T("Bewegen"), lang.T("Hier lassen")}
	stay, open := lang.T("Hier lassen"), lang.T("Vorhandenes öffnen")
	if _, err := os.Stat(to); err == nil {
		title, text = lang.T("Im Ordner „Programme“ liegt schon ein Mail-Tools. Durch dieses ersetzen?"), lang.T("Postfächer, Regeln und Backup bleiben, wie sie sind.")
		buttons = []string{lang.T("Ersetzen"), open}
		there, here := m.edition(to), m.edition(m.App)
		known := there != (update.Edition{}) && here != (update.Edition{})
		if known {
			text = lang.T("Im Ordner „Programme“: ") + there.String() + lang.T(". Heruntergeladen: ") + here.String() + ". " + text
		}
		if known && !here.Newer(there) { // the same or an older one: the first button is what Return chooses
			title, buttons = lang.T("Im Ordner „Programme“ liegt schon ein Mail-Tools."), []string{open, lang.T("Ersetzen")}
		}
	}
	n := m.Ask(title, text, buttons...)
	if n < 0 || n >= len(buttons) {
		return false, nil
	}
	switch buttons[n] {
	case stay:
		return false, m.remember()
	case open:
		return true, m.Open(to)
	}
	next := to + ".neu"
	os.RemoveAll(next)
	if err := Copy(m.App, next); err != nil {
		os.RemoveAll(next)
		return false, err
	}
	if _, err := update.Replace(to, next); err != nil {
		return false, err
	}
	return true, m.Open(to)
}

func (m *Mover) remember() error {
	if err := os.MkdirAll(m.Data, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"chosenAt": time.Now().UTC().Format(time.RFC3339)})
	return os.WriteFile(filepath.Join(m.Data, marker), append(b, '\n'), 0o644)
}
