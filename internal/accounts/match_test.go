package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// How often a mailbox is matched, and what becomes of vanished mails: in the file only what differs from the settings at first.
func TestMatchSettings(t *testing.T) {
	s := &Store{File: filepath.Join(t.TempDir(), "accounts.json")}
	a, err := s.Add(NewInput{User: "a@x.example", Host: "x.example"})
	if err != nil {
		t.Fatal(err)
	}
	file := func() string {
		b, err := os.ReadFile(s.File)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	check := func(what string, a Account, match MatchEvery, stay bool) {
		t.Helper()
		if a.Backup.Match != match || a.Backup.Stay != stay {
			t.Errorf("%s: %+v", what, a.Backup)
		}
	}
	check("new", a, MatchWeek, false)
	if f := file(); strings.Contains(f, "match") || strings.Contains(f, "stay") {
		t.Error(f)
	}
	month, stay := MatchMonth, true
	if _, err := s.Update(a.Name, Patch{Match: &month, Stay: &stay}); err != nil {
		t.Fatal(err)
	}
	label := "Büro"
	a, err = s.Update(a.Name, Patch{Label: &label}) // another change leaves both alone
	if err != nil {
		t.Fatal(err)
	}
	check("changed", a, MatchMonth, true)
	write(t, s.File, strings.Replace(file(), `"month"`, `"yesterday"`, 1))
	if a, err = s.Get(a.Name); err != nil {
		t.Fatal(err)
	}
	check("nonsense in the file", a, MatchWeek, true)
}

// The deletion period belongs to a method, a mailbox and a match: without one of them it is off, and does not come back by itself.
func TestServerMonths(t *testing.T) {
	s := &Store{File: filepath.Join(t.TempDir(), "accounts.json")}
	a, err := s.Add(NewInput{User: "a@x.example", Host: "x.example", Method: SortServer})
	if err != nil {
		t.Fatal(err)
	}
	file := func() string {
		b, err := os.ReadFile(s.File)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	update := func(p Patch) Account {
		t.Helper()
		out, err := s.Update(a.Name, p)
		if err != nil {
			t.Fatal(err)
		}
		if read, _ := s.Get(a.Name); read.Backup != out.Backup {
			t.Errorf("read again: %+v, was %+v", read.Backup, out.Backup)
		}
		return out
	}
	check := func(what string, a Account, months int, match MatchEvery) {
		t.Helper()
		if a.Backup.ServerMonths != months || a.Backup.Match != match {
			t.Errorf("%s: %+v", what, a.Backup)
		}
	}
	check("new", a, 0, MatchWeek)
	if strings.Contains(file(), "serverMonths") {
		t.Error(file())
	}
	never, month := MatchNever, MatchMonth
	five, two, six, none := 60, 24, 6, 0
	yes, no := true, false
	only, server := BackupOnly, SortServer
	check("without a match", update(Patch{Match: &never}), 0, MatchNever)
	check("switched on", update(Patch{ServerMonths: &five}), 60, MatchWeek)
	check("with a match of its own", update(Patch{ServerMonths: &two, Match: &month}), 24, MatchMonth)
	if _, err := s.Update(a.Name, Patch{ServerMonths: &six}); err == nil {
		t.Error("6 months")
	}
	label := "Büro"
	check("another change", update(Patch{Label: &label, Method: &server}), 24, MatchMonth)
	check("paused", update(Patch{Paused: &yes}), 24, MatchMonth)
	check("goes on", update(Patch{Paused: &no}), 24, MatchMonth)
	check("another port", update(Patch{Imap: &ImapPatch{Port: 143.0}}), 24, MatchMonth)

	check("another method", update(Patch{Method: &only}), 0, MatchMonth)
	check("back again", update(Patch{Method: &server}), 0, MatchMonth)
	check("another method with a period", update(Patch{Method: &only, ServerMonths: &five}), 60, MatchMonth)
	check("another mailbox", update(Patch{Imap: &ImapPatch{User: "b@x.example"}}), 0, MatchMonth)
	update(Patch{ServerMonths: &two})
	check("no match any more", update(Patch{Match: &never}), 0, MatchNever)
	check("match again", update(Patch{Match: &month}), 0, MatchMonth)
	update(Patch{ServerMonths: &two})
	check("switched off", update(Patch{ServerMonths: &none}), 0, MatchMonth)

	// The file was changed by a hand or an earlier version
	update(Patch{ServerMonths: &two, Method: &server})
	good := file()
	for _, x := range [][3]string{
		{"nonsense", `"serverMonths": 24`, `"serverMonths": 1`},
		{"the match is off", `"match": "month"`, `"match": "never"`},
		{"no longer sorted", "\"sorter\": {\n      \"enabled\": true", "\"sorter\": {\n      \"enabled\": false"},
		{"without its method", `"method": "sort-server",`, ``},
	} {
		bad := strings.Replace(good, x[1], x[2], 1)
		if bad == good {
			t.Fatal(x[0], good)
		}
		write(t, s.File, bad)
		if a, err := s.Get(a.Name); err != nil || a.Backup.ServerMonths != 0 {
			t.Errorf("%s: %+v %v", x[0], a.Backup, err)
		}
	}
}
