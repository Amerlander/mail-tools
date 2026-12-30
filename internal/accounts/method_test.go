package accounts

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// file writes one account "a" with these fields, as this version writes them, an earlier one or a hand.
func file(t *testing.T, s *Store, fields string, sorts, saves bool) {
	t.Helper()
	write(t, s.File, fmt.Sprintf(`{ "a": { %s "imap": { "host": "x.example", "port": 993, "user": "a@x.example" }, "sorter": { "enabled": %v }, "backup": { "enabled": %v } } }`, fields, sorts, saves))
}

// If the fields contradict each other, the more careful one counts.
func TestMethodSettles(t *testing.T) {
	for _, c := range []struct {
		name          string
		fields        string // of accounts.json
		remembered    string // in account-methods.json
		sorts, saves  bool
		method        Method
		paused        bool
		server, saved bool
	}{
		{"sorted", `"method": "sort-server",`, "", true, true, SortServer, false, true, true},
		{"sorting switched off by an earlier version or a hand", `"method": "sort-server",`, "", false, true, BackupOnly, false, false, true},
		{"sorting switched on by an earlier version", `"method": "backup",`, "", true, true, BackupOnly, false, false, true},
		{"the backup is not sorted on the server", `"method": "sort-backup",`, "", true, true, SortBackup, false, false, true},
		{"paused", `"method": "sort-server", "paused": true,`, "", false, false, SortServer, true, false, false},
		{"paused, switches on", `"method": "sort-server", "paused": true,`, "", true, true, SortServer, true, false, false},
		{"both switched off", `"method": "sort-server",`, "", false, false, BackupOnly, true, false, false},
		{"sorted without a backup", `"method": "sort-server",`, "", true, false, SortServer, false, true, true},
		{"the backup switched off", `"method": "backup",`, "", false, false, BackupOnly, true, false, false},

		{"dropped by an earlier version", ``, "sort-backup", false, true, SortBackup, false, false, true},
		{"dropped, and sorting switched on", ``, "sort-backup", true, true, SortBackup, false, false, true},
		{"dropped, still sorted", ``, "sort-server", true, true, SortServer, false, true, true},
		{"dropped, and sorting switched off", ``, "sort-server", false, true, BackupOnly, false, false, true},
		{"dropped while paused", ``, "sort-server", false, false, BackupOnly, true, false, false},
		{"the file counts, not what is remembered", `"method": "backup",`, "sort-server", true, true, BackupOnly, false, false, true},

		{"not changed over", ``, "", true, true, SortBackup, false, false, true},
		{"not changed over, both off", ``, "", false, false, SortBackup, true, false, false},
		{"a method of a later version", `"method": "new",`, "", true, true, SortBackup, false, false, true},
	} {
		s, _ := newStore(t)
		file(t, s, c.fields, c.sorts, c.saves)
		if c.remembered != "" {
			write(t, s.methodsFile(), `{ "a": "`+c.remembered+`" }`)
		}
		a, err := s.Get("a")
		must(t, err)
		if a.Method != c.method || a.Paused != c.paused || a.Sorter.Enabled != c.server || a.Backup.Enabled != c.saved {
			t.Errorf("%s: %s, paused %v, sorted %v, saved %v", c.name, a.Method, a.Paused, a.Sorter.Enabled, a.Backup.Enabled)
		}
	}
}

// The switches of earlier versions are written to match the method.
func TestOldSwitchesMatch(t *testing.T) {
	for _, c := range []struct {
		m      Method
		paused bool
		want   string
	}{{BackupOnly, false, "false true"}, {SortBackup, false, "false true"}, {SortServer, false, "true true"}, {SortServer, true, "false false"}} {
		s, _ := newStore(t)
		_, err := s.Add(NewInput{User: "a@x.example", Host: "x.example", Name: "a", Method: c.m, Paused: c.paused})
		must(t, err)
		data, err := readRaw(s.File)
		must(t, err)
		sorts, saves := switches(data.Obj("a"))
		if got := fmt.Sprint(sorts, saves); got != c.want {
			t.Errorf("%s, paused %v: sorter and backup %s", c.m, c.paused, got)
		}
		if got := read(t, s.methodsFile()); !strings.Contains(got, string(c.m)) {
			t.Errorf("remembered: %s", got)
		}
	}
}

func TestChangeOver(t *testing.T) {
	s, _ := newStore(t)
	write(t, s.File, `{
  "a": { "sorter": { "enabled": true }, "backup": { "enabled": true } },
  "b": { "sorter": { "enabled": false }, "backup": { "enabled": true } }
}`)
	// Another change before it leaves the switches as they are and gives no method
	_, err := s.Update("a", Patch{Sorter: &SorterPatch{NewFolders: &[]string{"Belege"}}})
	must(t, err)
	data, err := readRaw(s.File)
	must(t, err)
	if sorts, _ := switches(data.Obj("a")); !sorts || data.Obj("a").Str("method") != "" {
		t.Errorf("before: %s", read(t, s.File))
	}

	asked := ""
	choose := func(a Account) (Method, bool) {
		asked += fmt.Sprint(a.Name, a.Sorter.Enabled, a.Backup.Enabled, " ")
		if a.Sorter.Enabled {
			return SortServer, false
		}
		return SortBackup, false
	}
	neu, err := s.ChangeOver("2026-03-01", choose)
	must(t, err)
	if asked != "atrue true bfalse true " || names(neu) != "a,b" {
		t.Errorf("asked: %q, new: %s", asked, names(neu))
	}
	a, err := s.Get("a")
	must(t, err)
	if a.Method != SortServer || a.Sorter.Since != "2026-03-01" || len(a.Sorter.NewFolders) != 1 {
		t.Errorf("%+v", a)
	}

	// Once is enough
	before := read(t, s.File)
	neu, err = s.ChangeOver("", choose)
	must(t, err)
	if len(neu) != 0 || read(t, s.File) != before {
		t.Errorf("a second time: %s", names(neu))
	}

	// An earlier version changes b and drops its method: it is not asked again, and the method is back in the file
	data, err = readRaw(s.File)
	must(t, err)
	data.Obj("b").Delete("method")
	must(t, writeRaw(data, s.File))
	asked = ""
	neu, err = s.ChangeOver("", choose)
	must(t, err)
	if len(neu) != 0 || asked != "" || read(t, s.File) != before {
		t.Errorf("dropped: new %s, asked %q\n%s", names(neu), asked, read(t, s.File))
	}

	// What is remembered cannot be read: nobody is changed over by guess
	data, _ = readRaw(s.File)
	data.Obj("b").Delete("method")
	must(t, writeRaw(data, s.File))
	must(t, os.WriteFile(s.methodsFile(), []byte("{"), 0o644))
	if _, err := s.ChangeOver("", choose); err == nil {
		t.Error("no error")
	}
	if b, _ := s.Get("b"); b.Sorter.Enabled || b.Method != SortBackup {
		t.Errorf("%+v", b)
	}
}
