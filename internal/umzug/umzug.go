// Package umzug gives the program a home. Mail-Tools keeps its data beside the program file, so whoever starts it from the
// downloads folder, a temporary folder or straight out of a ZIP (Windows unpacks it into a temporary folder) would get
// accounts, vault and backup there. As long as such a folder holds no data, the program offers to move: it copies itself
// into a folder of its own, adds an entry to the start menu and goes on from there. An installation with data is never
// moved. A Mail-Tools that is in the chosen folder already is opened; if this one is newer, it can take the place of that
// program file, and of nothing else.
package umzug

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/update"
)

const (
	exeName = "mail-tools.exe" // in the new folder, whatever the browser called the download („mail-tools (1).exe“)
	ownName = "Mail-Tools"     // the folder proposed and the entry in the start menu
	marker  = "home.json"      // in the data folder: the place was chosen, do not ask again
)

// What Mail-Tools writes into its data folder once it is used (not state/mail-tools.json, which every start writes).
// The rule folder is created at the first start, but not while a move is offered (server.CreateRules). The two files of rules beside it are from before it.
var dataFiles = []string{"accounts.json", "account-methods.json", "vault.json", "eigene-regeln.json", "rule-groups.json", "setup.json", "backup.config.json", "backup-images.json", "copy.json", "schedule.json",
	"runs.jsonl", "hidden-senders.json", "unconfirmed.json", "maybe-genuine.json", "account-folders.json", "seen.json", "newsletters.json", "sender-checks.jsonl", "sender-notes.json", "update.json", "agents.json",
	"passkeys.json", marker, "state/sorter", "rules", "rules-folder.json", "rules-draft", "supplied-hidden.json", "assistant.json"}

// Places are the folders of this computer that matter for a home (FindPlaces).
type Places struct {
	User      string   // the user's folder; the proposal is Mail-Tools in it
	Downloads []string // a program there is offered a move
	Temp      []string // the same
	Caches    []string // files there may be deleted at any time: no home
	Synced    []string // roots of OneDrive, Nextcloud and the like: no home, because the backup grows to many gigabytes
	StartMenu string   // folder for the entry in the start menu
}

// Error is a folder that cannot be the new home, with the reason for the user.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

// Offer is what the page shows when it asks for the move.
type Offer struct {
	From    string `json:"from"` // where the program is now
	Temp    bool   `json:"temp"` // a temporary folder, else the downloads folder
	Target         // the folder proposed
	Problem string `json:"problem,omitempty"` // why the proposal does not work here
}

// Target is a folder that can be the new home.
type Target struct {
	Dir    string  `json:"dir"`
	Exists bool    `json:"exists"`           // there is a Mail-Tools in it already: it is opened
	Update *Update `json:"update,omitempty"` // and it is older than this program, which can take its place
}

// Update names both programs for the owner, „Version 1.2.0“.
type Update struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Result of a move.
type Result struct {
	Target
	Updated bool   `json:"updated,omitempty"` // this program has taken the place of the older one
	URL     string `json:"url,omitempty"`     // the Mail-Tools there runs already: its page (else the new one answers at the old address)
	Note    string `json:"note,omitempty"`    // moved, but something beside it failed
}

// Mover moves the program file Exe out of its folder.
type Mover struct {
	Exe string // the running program file; its folder is the data folder
	Places

	Running  func(dir string) (url string, ok bool) // the page of a Mail-Tools that runs with this data folder
	Start    func(exe string) error                 // start the program there; it takes over once this one ends
	Restart  func(url string) error                 // the running one, whose file was replaced: change over, ends once its page answers
	Moved    func(exe string) error                 // after the start: what else names the old place (start with Windows)
	Shortcut func(menu, exe string) error           // nil: AddShortcut
	Entry    func(menu string) string               // nil: ShortcutTarget
	Edition  func(exe string) update.Edition        // nil: update.ReadEdition
}

func (m *Mover) dir() string { return filepath.Dir(m.Exe) }

// Open: is the program in a folder that is no home, without data? Then there is an Offer.
func (m *Mover) Open() bool {
	from := m.dir()
	return (insideAny(from, m.Temp) || insideAny(from, m.Downloads)) && !hasData(from)
}

// Offer says where to move, if the question is Open.
func (m *Mover) Offer() (Offer, bool) {
	if !m.Open() {
		return Offer{}, false
	}
	o := Offer{From: m.dir(), Temp: insideAny(m.dir(), m.Temp)}
	if dir := filepath.Dir(m.entry()); dir != "." { // moved before, the download was started once more
		if t, err := m.Check(dir); err == nil && t.Exists {
			o.Target = t
			return o, true
		}
	}
	t, err := m.Check(filepath.Join(m.User, ownName))
	o.Target = t
	if err != nil {
		o.Problem = err.Error()
	}
	return o, true
}

func (m *Mover) entry() string {
	if m.Entry != nil {
		return m.Entry(m.StartMenu)
	}
	return ShortcutTarget(m.StartMenu)
}

// existing: t is a folder with a Mail-Tools in it. Is this program newer than that one?
func (m *Mover) existing(t Target) Target {
	t.Exists = true
	read := m.Edition
	if read == nil {
		read = update.ReadEdition
	}
	if there, here := read(filepath.Join(t.Dir, exeName)), read(m.Exe); here.Newer(there) {
		t.Update = &Update{From: there.String(), To: here.String()}
	}
	return t
}

// Check says whether the folder can be the new home, and changes nothing.
func (m *Mover) Check(dir string) (Target, error) {
	dir = strings.Trim(strings.TrimSpace(dir), `"`) // Explorer copies a path with quotes
	if dir == "" {
		return Target{}, &Error{lang.T("Bitte einen Ordner angeben.")}
	}
	if !filepath.IsAbs(dir) {
		return Target{}, &Error{lang.T("Bitte den ganzen Pfad angeben, zum Beispiel ") + filepath.Join(m.User, ownName) + "."}
	}
	dir = filepath.Clean(dir)
	t := Target{Dir: dir}
	if same(dir, m.dir()) {
		return t, &Error{lang.T("Dort liegt Mail-Tools schon. Zum Bleiben „Hier lassen“ wählen.")}
	}
	if vol := filepath.VolumeName(dir); vol != "" {
		if _, err := os.Stat(vol + `\`); err != nil {
			return t, &Error{vol + lang.T(" ist nicht erreichbar. Bitte einen anderen Ordner nehmen.")}
		}
	}
	if hasData(dir) {
		return m.existing(t), nil
	}
	own := filepath.Join(dir, ownName)
	switch {
	case dir == filepath.Dir(dir):
		return t, &Error{lang.T("Mail-Tools braucht einen eigenen Ordner, zum Beispiel ") + own + "."}
	case insideAny(dir, m.Downloads):
		return t, &Error{lang.T("Dieser Ordner liegt im Downloads-Ordner. Bitte einen Ordner nehmen, in dem niemand aufräumt.")}
	case insideAny(dir, m.Temp), insideAny(dir, m.Caches):
		return t, &Error{lang.T("Dateien in diesem Ordner können jederzeit gelöscht werden. Bitte einen anderen nehmen.")}
	case insideAny(dir, m.Synced) || syncedByName(dir):
		return t, &Error{lang.T("Dieser Ordner wird mit einer Cloud abgeglichen. Das Backup kann viele Gigabyte groß werden, bitte einen anderen nehmen.")}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		if fi, e := os.Stat(dir); e == nil && !fi.IsDir() {
			return t, &Error{lang.T("Das ist eine Datei, kein Ordner.")}
		}
		return t, &Error{lang.T("Der Ordner lässt sich nicht öffnen: ") + err.Error()}
	}
	if isFile(filepath.Join(dir, exeName)) {
		return m.existing(t), nil
	}
	if len(entries) > 0 {
		return t, &Error{lang.T("In diesem Ordner liegen schon andere Dateien. Mail-Tools braucht einen eigenen, zum Beispiel ") + own + "."}
	}
	return t, nil
}

// Stay: the program remains where it is and does not ask again.
func (m *Mover) Stay() error { return remember(m.dir()) }

func remember(dir string) error {
	b, _ := json.Marshal(map[string]string{"chosenAt": time.Now().UTC().Format(time.RFC3339)})
	return os.WriteFile(filepath.Join(dir, marker), append(b, '\n'), 0o644)
}

// Move copies the program into the folder and starts it there. Afterwards this program has to end. If that fails, what it
// made is gone again and this program goes on. renew: an older Mail-Tools there gets this program file before it is opened.
func (m *Mover) Move(dir string, renew bool) (Result, error) {
	if !m.Open() {
		return Result{}, &Error{lang.T("Mail-Tools ist hier schon eingerichtet und bleibt, wo es ist.")}
	}
	t, err := m.Check(dir)
	if err != nil {
		return Result{}, err
	}
	r := Result{Target: t, Updated: renew && t.Update != nil}
	exe := filepath.Join(t.Dir, exeName)
	settle, failed := m.settle, lang.Word("Mail-Tools lässt sich nicht nach %s kopieren: %w")
	if r.Updated {
		settle, failed = m.renew, lang.Word("Mail-Tools lässt sich in %s nicht aktualisieren: %w")
	}
	undo, err := settle(t, exe)
	if err != nil {
		undo()
		return Result{}, fmt.Errorf(failed, t.Dir, err)
	}
	if url, ok := m.Running(t.Dir); ok {
		r.URL = url
		if r.Updated {
			if err := m.Restart(url); err != nil {
				return Result{}, lang.Errorf("Mail-Tools in %s ist aktualisiert, aber nicht wieder da: %w", t.Dir, err)
			}
		}
	} else if err := m.Start(exe); err != nil {
		undo()
		return Result{}, lang.Errorf("Mail-Tools lässt sich in %s nicht starten: %w", t.Dir, err)
	}
	add := m.Shortcut
	if add == nil {
		add = AddShortcut
	}
	if err := add(m.StartMenu, exe); err != nil {
		r.Note = lang.T("Der Eintrag im Startmenü ließ sich nicht anlegen: ") + err.Error()
	}
	if err := m.Moved(exe); err != nil {
		r.Note = strings.TrimSpace(r.Note + lang.T(" „Mit Windows starten“ nennt noch den alten Ort: ") + err.Error())
	}
	return r, nil
}

// settle puts the program into the folder unless there is one. undo takes back what it made, nothing else.
func (m *Mover) settle(t Target, exe string) (undo func(), err error) {
	var made []string
	undo = func() {
		for _, p := range slices.Backward(made) {
			os.Remove(p) // a folder only goes if it is empty
		}
	}
	for d := t.Dir; ; d = filepath.Dir(d) { // the folders that MkdirAll is about to make, innermost first
		if _, err := os.Stat(d); err == nil || d == filepath.Dir(d) {
			break
		}
		made = slices.Insert(made, 0, d)
	}
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return undo, err
	}
	if !isFile(exe) {
		tmp := exe + ".neu" // so that half a copy never passes for a program
		if err := copyFile(m.Exe, tmp); err != nil {
			return undo, err
		}
		if err := os.Rename(tmp, exe); err != nil {
			os.Remove(tmp)
			return undo, err
		}
		made = append(made, exe)
	}
	if !t.Exists {
		made = append(made, filepath.Join(t.Dir, marker))
		return undo, remember(t.Dir)
	}
	return undo, nil
}

// renew puts this program in the place of the older one and touches nothing else. undo brings the older one back; without it,
// that file goes once the new program has started (update.Cleanup).
func (m *Mover) renew(_ Target, exe string) (undo func(), err error) {
	next := exe + ".download" // not .neu: the program there may be fetching an update of its own under that name
	if err := copyFile(m.Exe, next); err != nil {
		return func() {}, err
	}
	old, err := update.Swap(exe, next)
	if err != nil {
		return func() {}, err
	}
	return func() {
		if isFile(old) && os.Remove(exe) == nil {
			os.Rename(old, exe)
		}
	}, nil
}

// copyFile leaves nothing behind if it fails.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		os.Remove(dst)
	}
	return err
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func hasData(dir string) bool {
	return slices.ContainsFunc(dataFiles, func(f string) bool {
		_, err := os.Stat(filepath.Join(dir, f))
		return err == nil
	})
}

// real: the path without links and short names (C:\Users\LONGNA~1), as far as it exists.
func real(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for d := p; ; d = filepath.Dir(d) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			return filepath.Join(r, rest)
		}
		if d == filepath.Dir(d) {
			return p
		}
		rest = filepath.Join(filepath.Base(d), rest)
	}
}

func same(a, b string) bool { return strings.EqualFold(real(a), real(b)) }

func insideAny(dir string, roots []string) bool {
	dir = strings.ToLower(real(dir))
	return slices.ContainsFunc(roots, func(root string) bool {
		if root == "" {
			return false
		}
		rel, err := filepath.Rel(strings.ToLower(real(root)), dir)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	})
}

// syncedByName: the usual names of synchronised folders, for services that do not register theirs with Windows.
func syncedByName(dir string) bool {
	for _, part := range strings.Split(strings.ToLower(real(dir)), string(filepath.Separator)) {
		for _, name := range []string{"onedrive", "dropbox", "nextcloud", "google drive", "googledrive", "iclouddrive"} {
			if part == name || strings.HasPrefix(part, name+" ") { // „OneDrive - Firma“
				return true
			}
		}
	}
	return false
}
