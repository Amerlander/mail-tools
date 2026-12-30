// Portiert aus packages/core/test/accounts.test.js (zentrale Kontenliste mit Temp-Dateien). Der Teil zu
// testConnection gehoert zum IMAP-Paket (W6).
package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	return &Store{File: filepath.Join(dir, "accounts.json")}, dir
}

func TestDeriveName(t *testing.T) {
	for in, want := range map[string]string{
		"Mira.Holt@Muster.Example": "mira.holt_muster.example",
		" a+b@x.de ":               "ab_x.de",
	} {
		if got := DeriveName(in); got != want {
			t.Errorf("DeriveName(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func TestOhneKontendatei(t *testing.T) {
	s, _ := newStore(t)
	list, err := s.List()
	must(t, err)
	if len(list) != 0 {
		t.Errorf("Konten = %s", names(list))
	}
	if _, err := os.Stat(s.File); !os.IsNotExist(err) {
		t.Error("accounts.json beim Lesen angelegt")
	}
}

func TestAddDuplikate(t *testing.T) {
	s, _ := newStore(t)
	k, err := s.Add(NewInput{User: "Neu@Example.de", Host: "IMAP.example.de"})
	must(t, err)
	if k.Name != "neu_example.de" || k.Imap != (Imap{Host: "imap.example.de", Port: 993, User: "Neu@Example.de"}) {
		t.Errorf("k = %+v", k)
	}
	_, err = s.Add(NewInput{User: "neu@example.de", Host: "imap.example.de"})
	wantField(t, err, "user")
	k, err = s.Add(NewInput{User: "neu@example.de", Host: "imap.other.de", Name: "zweit", Paused: true})
	must(t, err)
	if k.Name != "zweit" || k.Backup.Enabled {
		t.Errorf("k = %+v", k)
	}
}

func TestAddPrueftFelder(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Add(NewInput{User: "", Host: "x.de"})
	wantField(t, err, "user")
	_, err = s.Add(NewInput{User: "a@b.de", Host: "kein host"})
	wantField(t, err, "host")
	_, err = s.Add(NewInput{User: "a@b.de", Host: "x.de", Port: 70000.0})
	wantField(t, err, "port")
	_, err = s.Add(NewInput{User: "a@b.de", Host: "x.de", Port: "abc"})
	wantField(t, err, "port")
}

func TestUpdateRemove(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Add(NewInput{User: "a@b.de", Host: "x.de"})
	must(t, err)
	sort, paused := SortServer, true
	u, err := s.Update("a_b.de", Patch{Method: &sort, Imap: &ImapPatch{Port: 143.0}})
	must(t, err)
	if u.Method != SortServer || !u.Sorter.Enabled || !u.Backup.Enabled || u.Imap != (Imap{Host: "x.de", Port: 143, User: "a@b.de"}) {
		t.Errorf("u = %+v", u)
	}
	u, err = s.Update("a_b.de", Patch{Paused: &paused})
	must(t, err)
	if u.Method != SortServer || !u.Paused || u.Sorter.Enabled || u.Backup.Enabled {
		t.Errorf("paused: %+v", u)
	}
	_, err = s.Update("a_b.de", Patch{Imap: &ImapPatch{Host: ""}})
	wantField(t, err, "host")
	must(t, s.Remove("a_b.de"))
	list, err := s.List()
	must(t, err)
	if len(list) != 0 {
		t.Errorf("Liste = %v", names(list))
	}
	if _, err := s.Get("a_b.de"); err == nil {
		t.Error("Konto noch da")
	}
	if got := read(t, s.File); got != "{}\n" {
		t.Errorf("Datei = %q", got)
	}
}

// New folders stand in the file only while there are any, so the file of everybody else stays byte for byte the same.
func TestNewFolders(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Add(NewInput{User: "a@b.de", Host: "x.de"})
	must(t, err)
	before := read(t, s.File)
	_, err = s.Update("a_b.de", Patch{Sorter: &SorterPatch{NewFolders: &[]string{"Belege", "Post"}}})
	must(t, err)
	must(t, s.FoldersExist("a_b.de", []string{"INBOX", "Belege"}))
	a, err := s.Get("a_b.de")
	must(t, err)
	if len(a.Sorter.NewFolders) != 1 || a.Sorter.NewFolders[0] != "Post" {
		t.Errorf("%q", a.Sorter.NewFolders)
	}
	must(t, s.FoldersExist("a_b.de", []string{"Post"}))
	if got := read(t, s.File); got != before {
		t.Errorf("file:\n%s\nwant\n%s", got, before)
	}
}

func TestParalleleSchreibvorgaenge(t *testing.T) {
	s, _ := newStore(t)
	var wg sync.WaitGroup
	for _, n := range []string{"a", "b", "c", "d"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Add(NewInput{User: n + "@x.de", Host: "x.de"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	list, _ := s.List()
	if len(list) != 4 {
		t.Errorf("%d Konten", len(list))
	}
}

func TestUnveraenderteEintraegeBleibenWieSieSind(t *testing.T) {
	s, _ := newStore(t)
	// Ein Eintrag mit eigenen Feldern und Reihenfolge, wie ihn ein Mensch oder eine aeltere Version schreibt
	write(t, s.File, `{
  "z_alt": { "imap": { "user": "z@alt.de", "host": "alt.de", "port": "993" }, "extra": [1, 2.50, "ä"], "label": "Alt" },
  "1": { "label": "Zahl" }
}`)
	_, err := s.Add(NewInput{User: "neu@x.de", Host: "x.de"})
	must(t, err)
	want := `{
  "1": {
    "label": "Zahl"
  },
  "z_alt": {
    "imap": {
      "user": "z@alt.de",
      "host": "alt.de",
      "port": "993"
    },
    "extra": [
      1,
      2.5,
      "ä"
    ],
    "label": "Alt"
  },
  "neu_x.de": {
    "label": "",
    "method": "backup",
    "imap": {
      "host": "x.de",
      "port": 993,
      "user": "neu@x.de"
    },
    "sorter": {
      "enabled": false,
      "sources": [
        "INBOX"
      ],
      "since": "",
      "folderPaths": {}
    },
    "backup": {
      "enabled": true
    }
  }
}
`
	if got := read(t, s.File); got != want {
		t.Errorf("Datei:\n%s\nerwartet:\n%s", got, want)
	}
}

// --- Hilfen

func names(list []Account) string {
	s := ""
	for i, k := range list {
		if i > 0 {
			s += ","
		}
		s += k.Name
	}
	return s
}

func wantField(t *testing.T, err error, field string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Field != field {
		t.Errorf("Fehler mit Feld %q erwartet, bekommen: %v", field, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	must(t, os.WriteFile(p, []byte(s), 0o644))
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	must(t, err)
	return string(b)
}
