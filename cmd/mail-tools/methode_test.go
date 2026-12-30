package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
)

// The command line goes by the method of the account as well: without „Postfach sortieren“ neither sort --apply nor undo sends anything that changes the
// server, and a data folder of a version without methods is changed over before it sorts.
func TestMethodeKommandozeile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAIL_TOOLS_HOME", dir)
	t.Setenv("IMAP_PASSWORD", imaptest.Password)
	for _, k := range []string{"MAIL_TOOLS_ACCOUNTS", "MAIL_SORTER_STATE_DIR", "MAIL_CORE_VAULT", "MAIL_BACKUP_DIR"} {
		t.Setenv(k, "")
	}
	s := imaptest.Start(t, imaptest.Options{})
	mail := func(id string) {
		s.Add(t, "INBOX", "Message-ID: <"+id+"@test>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: REWE eBon <ebon@rewe.de>\r\nTo: info@example.org\r\nSubject: Dein REWE eBon\r\n\r\nHallo\r\n")
	}
	mail("1")
	store := accounts.Open(dir)
	k, err := store.Add(accounts.NewInput{User: imaptest.User, Host: "127.0.0.1", Port: s.Port, Method: accounts.SortServer})
	if err != nil {
		t.Fatal(err)
	}
	setze := func(m accounts.Method) {
		t.Helper()
		if _, err := store.Update(k.Name, accounts.Patch{Method: &m}); err != nil {
			t.Fatal(err)
		}
		os.Remove(filepath.Join(dir, "schedule.json")) // the interface writes its steps to match
	}
	sort := func(args ...string) (string, error) {
		var out strings.Builder
		err := sortCmd(append([]string{"--account", k.Name}, args...), &out)
		return out.String(), err
	}
	undo := func(run string) error {
		var out strings.Builder
		return undoCmd([]string{"--account", k.Name, "--run", run}, &out)
	}
	verweigert := func(err error) bool { return err != nil && strings.Contains(err.Error(), "Postfach sortieren") }

	text, err := sort("--apply")
	run := regexp.MustCompile(`--run (\S+)`).FindStringSubmatch(text)
	if err != nil || run == nil || s.Count(t, "INBOX") != 0 {
		t.Fatalf("sorted: %v %s", err, text)
	}

	setze(accounts.BackupOnly)
	mail("2")
	vorher := len(s.Commands())
	if text, err := sort(); err != nil || !strings.Contains(text, "wuerde verschieben: 1") {
		t.Errorf("dry run: %v %s", err, text)
	}
	if _, err := sort("--apply"); !verweigert(err) {
		t.Errorf("sort --apply: %v", err)
	}
	if err := undo(run[1]); !verweigert(err) {
		t.Errorf("undo: %v", err)
	}
	if neu := s.Commands()[vorher:]; len(neu) > 0 || s.Count(t, "INBOX") != 1 {
		t.Errorf("the server got %q", neu)
	}
	setze(accounts.SortServer)
	if err := undo(run[1]); err != nil || s.Count(t, "INBOX") != 2 {
		t.Errorf("undo after switching back: %v", err)
	}

	// Of an earlier version, whose steps left the server alone although the account was to be sorted
	alt := func(zeitplan string) {
		t.Helper()
		var alle map[string]map[string]any
		b, err := os.ReadFile(store.File)
		if err == nil {
			err = json.Unmarshal(b, &alle)
		}
		if err != nil {
			t.Fatal(err)
		}
		delete(alle[k.Name], "method")
		alle[k.Name]["sorter"].(map[string]any)["enabled"] = true
		if b, err = json.Marshal(alle); err == nil {
			err = os.WriteFile(store.File, b, 0o644)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "schedule.json"), []byte(zeitplan), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(filepath.Join(dir, "account-methods.json"))
	}
	vorher = len(s.Commands())
	alt(`{"intervalHours":4,"steps":{"backup":true,"server":false}}`)
	if _, err := sort("--apply"); !verweigert(err) || len(s.Commands()) != vorher || s.Count(t, "INBOX") != 2 {
		t.Errorf("without step 2: %v", err)
	}
	alt(`{"intervalHours":4,"steps":{"backup":true,"server":true}}`)
	if _, err := sort("--apply"); err != nil || s.Count(t, "INBOX") != 0 {
		t.Errorf("with step 2: %v", err)
	}
}
