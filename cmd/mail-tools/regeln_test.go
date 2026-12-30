package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

// Without --account: the one account the rules have a folder for, else the one that is sorted, else a question.
// With --rules another set than the one in the data folder.
func TestUsualAccount(t *testing.T) {
	dir := t.TempDir()
	h, store := home.Home{Dir: dir}, accounts.Open(dir)
	general, err := ruleSource(h, "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(user string) string {
		t.Helper()
		k, err := store.Add(accounts.NewInput{User: user, Host: "127.0.0.1", Port: 993, Method: accounts.SortServer})
		if err != nil {
			t.Fatal(err)
		}
		return k.Name
	}
	want := func(src rules.Source, name, question string) {
		t.Helper()
		if got, err := usualAccount(src, store); err != nil || got != name {
			t.Errorf("usual: %q %v, want %q", got, err, name)
		}
		got, err := needAccount(src, store)
		if got != name || (err == nil) != (question == "") || err != nil && !strings.Contains(err.Error(), question) {
			t.Errorf("needed: %q %v", got, err)
		}
	}
	want(general, "", "kein Konto")
	eins := add("info@toepferei-holt.example")
	want(general, eins, "")
	zwei := add("mira@holt.example")
	want(general, "", eins+", "+zwei)

	set := filepath.Join(dir, "set")
	if err := os.CopyFS(set, mailtools.Rules); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(set, "accounts", zwei), 0o755)
	os.WriteFile(filepath.Join(set, "accounts", zwei, "05-x.json"), []byte(`{ "rules": [{ "id": "nur-hier", "folder": "geld", "when": { "from": "bank@" } }] }`), 0o644)
	own, err := ruleSource(h, set)
	if err != nil {
		t.Fatal(err)
	}
	want(own, zwei, "")
	t.Setenv("MAIL_TOOLS_HOME", dir)
	var out strings.Builder
	if err := check([]string{"--rules", set, "--from", "bank@x.example"}, &out); err != nil || !strings.HasPrefix(out.String(), "nur-hier -> geld") {
		t.Errorf("check --rules: %v %s", err, out.String())
	}
	if err := check([]string{"--rules", dir, "--from", "x"}, &out); err == nil || !strings.Contains(err.Error(), "kein Regelordner") {
		t.Errorf("not a rule folder: %v", err)
	}
}

// An own rule applies on the command line as well, in check and in a dry run of sort; a broken file stops both.
// check and a dry run on the command line go by the same choice of rule groups as the interface.
func TestGruppenKommandozeile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAIL_TOOLS_HOME", dir)
	t.Setenv("IMAP_PASSWORD", imaptest.Password)
	for _, k := range []string{"MAIL_TOOLS_ACCOUNTS", "MAIL_SORTER_STATE_DIR", "MAIL_CORE_VAULT"} {
		t.Setenv(k, "")
	}
	s := imaptest.Start(t, imaptest.Options{})
	s.Add(t, "INBOX", "Message-ID: <1@test>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: REWE eBon <ebon@rewe.de>\r\nTo: info@example.org\r\nSubject: Dein REWE eBon\r\n\r\nHallo\r\n")
	k, err := accounts.Open(dir).Add(accounts.NewInput{User: imaptest.User, Host: "127.0.0.1", Port: s.Port, Method: accounts.SortServer})
	if err != nil {
		t.Fatal(err)
	}
	const aus = `[Gruppe "Bestellungen und Rechnungen" ausgeschaltet`
	run := func() (string, string) {
		t.Helper()
		var c, l strings.Builder
		if err := check([]string{"--from", "REWE eBon <ebon@rewe.de>", "--subject", "Dein REWE eBon"}, &c); err != nil {
			t.Fatal(err)
		}
		if err := sortCmd([]string{"--account", k.Name}, &l); err != nil {
			t.Fatal(err)
		}
		return c.String(), l.String()
	}
	if c, l := run(); strings.Contains(c, "ausgeschaltet") || !strings.Contains(c, " -> bestellungen") || !strings.Contains(l, "wuerde verschieben: 1") || strings.Contains(l, "ausgeschaltet") {
		t.Errorf("on: %s\n%s", c, l)
	}
	if _, err := rules.Locate(dir, mailtools.Rules, mailtools.UI).SetGroups(map[string]bool{"bestellungen": false}); err != nil {
		t.Fatal(err)
	}
	if c, l := run(); !strings.Contains(c, aus) || !strings.Contains(l, "wuerde verschieben: 0") || !strings.Contains(l, "Gruppe ausgeschaltet, bleiben liegen: 1\n      1  Bestellungen und Rechnungen") || !strings.Contains(l, "liegen geblieben: 0") {
		t.Errorf("off: %s\n%s", c, l)
	}
}

func TestEigeneRegelnKommandozeile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAIL_TOOLS_HOME", dir)
	t.Setenv("IMAP_PASSWORD", imaptest.Password)
	for _, k := range []string{"MAIL_TOOLS_ACCOUNTS", "MAIL_SORTER_STATE_DIR", "MAIL_CORE_VAULT"} {
		t.Setenv(k, "")
	}
	s := imaptest.Start(t, imaptest.Options{})
	s.Add(t, "INBOX", "Message-ID: <1@test>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: Oma <oma@example.org>\r\nTo: info@example.org\r\nSubject: Hallo\r\n\r\nHallo\r\n")
	store := accounts.Open(dir)
	k, err := store.Add(accounts.NewInput{User: imaptest.User, Host: "127.0.0.1", Port: s.Port, Method: accounts.SortServer})
	if err != nil {
		t.Fatal(err)
	}
	src := rules.Source{FS: mailtools.Rules, Own: filepath.Join(dir, rules.OwnFileName)}
	r, err := src.SaveOwn("", rules.OwnRule{Folder: "geld", Account: k.Name, Conditions: []rules.Condition{{Field: "from", Value: "oma@example.org"}}})
	if err != nil {
		t.Fatal(err)
	}

	checkArgs, sortArgs := []string{"--account", k.Name, "--from", "Oma <oma@example.org>"}, []string{"--account", k.Name}
	var out strings.Builder
	if err := check(checkArgs, &out); err != nil || !strings.HasPrefix(out.String(), r.ID+" -> geld  ("+rules.OwnFileName+")") {
		t.Errorf("check: %v %s", err, out.String())
	}
	out.Reset()
	if err := sortCmd(sortArgs, &out); err != nil || !strings.Contains(out.String(), "    1  "+r.ID) || !strings.Contains(out.String(), "liegen geblieben: 0") {
		t.Errorf("sort: %v %s", err, out.String())
	}
	if s.Count(t, "INBOX") != 1 {
		t.Error("a dry run moved the mail")
	}

	// The same rule for the inbox: named by both, and nothing would move
	if _, err := src.SaveOwn(r.ID, rules.OwnRule{Folder: rules.InboxKey, Account: k.Name, Conditions: r.Simple()}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := check(checkArgs, &out); err != nil || !strings.HasPrefix(out.String(), r.ID+" -> posteingang  (") {
		t.Errorf("check, inbox: %v %s", err, out.String())
	}
	out.Reset()
	if err := sortCmd(sortArgs, &out); err != nil || !strings.Contains(out.String(), "wuerde verschieben: 0") ||
		!strings.Contains(out.String(), "eigene Regel, bleiben liegen: 1\n      1  "+r.ID) || !strings.Contains(out.String(), "liegen geblieben: 0") {
		t.Errorf("sort, inbox: %v %s", err, out.String())
	}

	os.WriteFile(src.Own, []byte("{"), 0o644)
	if err := check(checkArgs, &out); err == nil || !strings.Contains(err.Error(), src.Own) {
		t.Errorf("check with a broken file: %v", err)
	}
	if err := sortCmd(append(sortArgs, "--apply"), &out); err == nil || !strings.Contains(err.Error(), src.Own) || s.Count(t, "INBOX") != 1 {
		t.Errorf("sort with a broken file: %v", err)
	}
}
