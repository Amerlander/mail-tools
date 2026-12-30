package umzug

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/update"
)

// zuhause: a user's folder with a downloaded program, and a Mover that notes what it starts.
func zuhause(t *testing.T) (*Mover, string, *[]string) {
	t.Helper()
	user := t.TempDir()
	write(t, filepath.Join(user, "Downloads", "mail-tools (1).exe"), "programm")
	var started []string
	m := &Mover{Exe: filepath.Join(user, "Downloads", "mail-tools (1).exe"),
		Places: Places{User: user, Downloads: []string{filepath.Join(user, "Downloads")}, Temp: []string{filepath.Join(user, "Temp")},
			Caches: []string{filepath.Join(user, "Cache")}, Synced: []string{filepath.Join(user, "Wolke")}, StartMenu: filepath.Join(user, "Menü")},
		Running:  func(string) (string, bool) { return "", false },
		Start:    func(exe string) error { started = append(started, exe); return nil },
		Moved:    func(string) error { return nil },
		Shortcut: func(menu, exe string) error { return nil },
		Entry:    func(string) string { return "" },
	}
	return m, user, &started
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOffer(t *testing.T) {
	m, user, _ := zuhause(t)
	home := filepath.Join(user, "Mail-Tools")
	if o, ok := m.Offer(); !ok || o.Temp || o.Dir != home || o.Exists || o.Problem != "" {
		t.Fatalf("downloads folder: %+v %v", o, ok)
	}
	m.Exe = filepath.Join(user, "Temp", "Temp1_mail-tools.zip", "mail-tools.exe")
	if o, ok := m.Offer(); !ok || !o.Temp {
		t.Fatalf("out of a ZIP: %+v %v", o, ok)
	}
	m.Exe = filepath.Join(user, "Programme", "mail-tools.exe")
	if _, ok := m.Offer(); ok {
		t.Fatal("offered in a folder of its own")
	}
	m.Exe = filepath.Join(user, "Downloads-alt", "mail-tools.exe")
	if _, ok := m.Offer(); ok {
		t.Fatal("a similar name counts as the downloads folder")
	}
}

// An installation with data is never moved, wherever it is; the file that every start writes is no data.
func TestOfferWithData(t *testing.T) {
	for _, f := range []string{"accounts.json", "vault.json", "eigene-regeln.json", "schedule.json", "state/sorter/moves.jsonl", "rules/folders.json", "rules-folder.json"} {
		m, user, started := zuhause(t)
		write(t, filepath.Join(user, "Downloads", "state", "mail-tools.json"), "{}")
		if _, ok := m.Offer(); !ok {
			t.Fatal("the instance file counts as data")
		}
		write(t, filepath.Join(user, "Downloads", f), "{}")
		if _, ok := m.Offer(); ok {
			t.Errorf("%s: offered", f)
		}
		if _, err := m.Move(filepath.Join(user, "Mail-Tools"), false); err == nil || len(*started) > 0 {
			t.Errorf("%s: moved", f)
		}
	}
}

func TestStay(t *testing.T) {
	m, _, _ := zuhause(t)
	if err := m.Stay(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Offer(); ok {
		t.Fatal("asks again")
	}
}

func TestCheck(t *testing.T) {
	m, user, _ := zuhause(t)
	write(t, filepath.Join(user, "Dokumente", "brief.txt"), "")
	os.Mkdir(filepath.Join(user, "leer"), 0o755)
	for dir, reason := range map[string]string{
		"":                                       "Ordner angeben",
		`Mail-Tools`:                             "ganzen Pfad",
		filepath.VolumeName(user) + `\`:          "eigenen Ordner",
		filepath.Join(user, "Downloads"):         "Hier lassen",
		filepath.Join(user, "downloads", "MT"):   "Downloads-Ordner",
		filepath.Join(user, "Temp", "MT"):        "jederzeit",
		filepath.Join(user, "Cache"):             "jederzeit",
		filepath.Join(user, "Wolke", "a", "MT"):  "Cloud",
		filepath.Join(user, "OneDrive - X", "a"): "Cloud",
		filepath.Join(user, "Dokumente"):         "andere Dateien",
		filepath.Join(user, "leer"):              "",
		filepath.Join(user, "neu", "tief"):       "",
		`"` + filepath.Join(user, "neu") + `"`:   "",
		`Q:\Mail-Tools`:                          "nicht erreichbar",
	} {
		if filepath.VolumeName(user) == "" && (dir == `\` || dir == `Q:\Mail-Tools`) {
			continue // no drives here
		}
		_, err := m.Check(dir)
		if reason == "" && err != nil || reason != "" && (err == nil || !strings.Contains(err.Error(), reason)) {
			t.Errorf("%q: %v, expected %q", dir, err, reason)
		}
	}
	if _, err := os.Stat(filepath.Join(user, "neu")); err == nil {
		t.Error("checking made a folder")
	}
}

func TestMove(t *testing.T) {
	m, user, started := zuhause(t)
	dir := filepath.Join(user, "Programme", "Mail-Tools")
	r, err := m.Move(dir, false)
	if err != nil || r.Exists || r.Dir != dir {
		t.Fatalf("%+v %v", r, err)
	}
	exe := filepath.Join(dir, exeName)
	if len(*started) != 1 || (*started)[0] != exe || read(t, exe) != "programm" {
		t.Fatalf("started %q", *started)
	}
	if e, _ := os.ReadDir(filepath.Join(user, "Downloads")); len(e) != 1 {
		t.Fatalf("left behind: %v", e)
	}
}

// Another Mail-Tools in the folder is opened as it is, a running one at its own address.
func TestMoveToExisting(t *testing.T) {
	m, user, started := zuhause(t)
	dir := filepath.Join(user, "Mail-Tools")
	write(t, filepath.Join(dir, exeName), "aeltere Fassung")
	write(t, filepath.Join(dir, "accounts.json"), "konten")
	if o, _ := m.Offer(); !o.Exists {
		t.Fatalf("not recognised: %+v", o)
	}
	if r, err := m.Move(dir, false); err != nil || !r.Exists || len(*started) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if read(t, filepath.Join(dir, exeName)) != "aeltere Fassung" || read(t, filepath.Join(dir, "accounts.json")) != "konten" {
		t.Fatal("overwritten")
	}
	m.Running = func(string) (string, bool) { return "http://127.0.0.1:4781/?token=a", true }
	if r, err := m.Move(dir, false); err != nil || r.URL == "" || len(*started) != 1 {
		t.Fatalf("running: %+v %v", r, err)
	}

	// data without the program: the program joins it, the data stays
	os.Remove(filepath.Join(dir, exeName))
	if r, err := m.Move(dir, false); err != nil || !r.Exists {
		t.Fatalf("%+v %v", r, err)
	}
	if read(t, filepath.Join(dir, exeName)) != "programm" || read(t, filepath.Join(dir, "accounts.json")) != "konten" {
		t.Fatal("data alone in the folder")
	}
}

// aeltere: zuhause with a Mail-Tools 1.0.0 in its folder; the download is 1.1.0. files are those there besides the data.
func aeltere(t *testing.T) (m *Mover, dir string, started *[]string, files func() []string) {
	m, user, started := zuhause(t)
	dir = filepath.Join(user, "Mail-Tools")
	write(t, filepath.Join(dir, exeName), "aeltere Fassung")
	write(t, filepath.Join(dir, "accounts.json"), "konten")
	m.Edition = func(exe string) update.Edition {
		if b, _ := os.ReadFile(exe); string(b) == "programm" {
			return update.Edition{Version: "v1.1.0"}
		}
		return update.Edition{Version: "v1.0.0"}
	}
	return m, dir, started, func() (names []string) {
		if got := read(t, filepath.Join(dir, "accounts.json")); got != "konten" {
			t.Errorf("data changed: %q", got)
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != "accounts.json" {
				names = append(names, e.Name())
			}
		}
		return names
	}
}

// A newer download takes the place of the program there on request, and of nothing else.
func TestMoveRenews(t *testing.T) {
	m, dir, started, files := aeltere(t)
	exe := filepath.Join(dir, exeName)
	if o, _ := m.Offer(); !o.Exists || o.Update == nil || *o.Update != (Update{From: "Version 1.0.0", To: "Version 1.1.0"}) {
		t.Fatalf("%+v", o)
	}
	if r, err := m.Move(dir, false); err != nil || r.Updated || read(t, exe) != "aeltere Fassung" {
		t.Fatalf("only opened: %+v %v", r, err)
	}
	r, err := m.Move(dir, true)
	if err != nil || !r.Updated || read(t, exe) != "programm" || len(*started) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if f := files(); len(f) != 2 || !strings.HasPrefix(f[1], exeName+".alt-") { // for update.Cleanup of the new one
		t.Fatalf("%v", f)
	}
	// started once more: the same version now
	if o, _ := m.Offer(); !o.Exists || o.Update != nil {
		t.Fatalf("%+v", o)
	}
	if r, err := m.Move(dir, true); err != nil || r.Updated {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestMoveNeverGoesBack(t *testing.T) {
	m, dir, _, files := aeltere(t)
	m.Edition = func(exe string) update.Edition {
		if exe == m.Exe {
			return update.Edition{Version: "v0.9.0"}
		}
		return update.Edition{Version: "v1.0.0"}
	}
	if o, _ := m.Offer(); !o.Exists || o.Update != nil {
		t.Fatalf("%+v", o)
	}
	if r, err := m.Move(dir, true); err != nil || r.Updated || read(t, filepath.Join(dir, exeName)) != "aeltere Fassung" || len(files()) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

// The one there runs: its file is replaced, it is asked to change over and is not started a second time.
func TestMoveRenewsRunning(t *testing.T) {
	m, dir, started, _ := aeltere(t)
	const url = "http://127.0.0.1:4781/?token=a"
	var asked []string
	m.Running = func(string) (string, bool) { return url, true }
	m.Restart = func(u string) error { asked = append(asked, u+" "+read(t, filepath.Join(dir, exeName))); return nil }
	if r, err := m.Move(dir, false); err != nil || r.URL != url || len(asked) != 0 {
		t.Fatalf("only opened: %+v %v %v", r, err, asked)
	}
	if r, err := m.Move(dir, true); err != nil || r.URL != url || !r.Updated || len(*started) != 0 || len(asked) != 1 || asked[0] != url+" programm" {
		t.Fatalf("%+v %v, asked %q", r, err, asked)
	}
}

func TestRenewFails(t *testing.T) {
	m, dir, _, files := aeltere(t)
	m.Start = func(string) error { return errors.New("gesperrt") }
	if _, err := m.Move(dir, true); err == nil || !strings.Contains(err.Error(), "gesperrt") {
		t.Fatal(err)
	}
	if f := files(); len(f) != 1 || read(t, filepath.Join(dir, exeName)) != "aeltere Fassung" {
		t.Fatalf("the older one is not back: %v", f)
	}
}

// Moved elsewhere before: the entry in the start menu leads there, and so does the offer.
func TestOfferFollowsStartMenu(t *testing.T) {
	m, user, _ := zuhause(t)
	exe := filepath.Join(user, "Programme", "MT", exeName)
	m.Entry = func(string) string { return exe }
	if o, _ := m.Offer(); o.Exists {
		t.Fatalf("entry leads nowhere: %+v", o)
	}
	write(t, exe, "x")
	if o, _ := m.Offer(); !o.Exists || o.Dir != filepath.Dir(exe) {
		t.Fatalf("%+v", o)
	}
}

func TestMoveFails(t *testing.T) {
	m, user, _ := zuhause(t)
	m.Start = func(string) error { return errors.New("gesperrt") }
	if _, err := m.Move(filepath.Join(user, "Programme", "Mail-Tools"), false); err == nil || !strings.Contains(err.Error(), "gesperrt") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(user, "Programme")); err == nil {
		t.Fatal("the copy stayed")
	}
	if _, ok := m.Offer(); !ok {
		t.Fatal("no second try")
	}

	// only the entry in the start menu fails: moved, with a note
	m.Start = func(string) error { return nil }
	m.Shortcut = func(string, string) error { return errors.New("kein Zugriff") }
	if r, err := m.Move(filepath.Join(user, "Mail-Tools"), false); err != nil || !strings.Contains(r.Note, "Startmenü") {
		t.Fatalf("%+v %v", r, err)
	}
}
