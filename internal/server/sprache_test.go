package server

import (
	"os"
	"path/filepath"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// The folders are named in the language chosen on the first page of the setup. Once there is an account, or mails were sorted, another
// language renames none.
func TestSpracheDerOrdner(t *testing.T) {
	lang.Set(lang.German)
	t.Cleanup(func() { lang.Set(lang.German) })
	start := func(dir string) *Server {
		return New(Config{Port: 4780, Token: token, Home: dir, StateDir: filepath.Join(dir, "state"),
			Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")},
			Rules:    func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) },
			CreateRules: func(first bool) error {
				_, err := rules.CreateFor(first, dir, mailtools.Rules, mailtools.UI)
				return err
			}})
	}
	write := func(file, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const account = `{ "k": { "imap": { "host": "imap.example.org", "port": 993, "user": "info@example.org" } } }`

	dir := t.TempDir()
	h := start(dir)
	speak := func(l, want string) {
		t.Helper()
		if w := do(h, "PUT", "/api/sprache", `{"language":"`+l+`"}`, true); w.Code != 200 || lang.Current() != lang.Language(l) {
			t.Fatalf("%s: %d %s", l, w.Code, w.Body)
		}
		folders, err := h.s.Rules().Folders()
		if err != nil {
			t.Fatal(err)
		}
		if f, _ := folders.Get("lesen"); f.Name() != want {
			t.Errorf("%s: %s, not %s", l, f.Name(), want)
		}
	}
	speak("en", "Reading")
	speak("de", "Lesen")
	speak("en", "Reading")
	write(filepath.Join(dir, "accounts.json"), account)
	speak("de", "Reading")

	h = start(dir) // a restart changes nothing either
	speak("en", "Reading")
	speak("de", "Reading")

	// the last account is gone, but its mails were sorted
	write(filepath.Join(dir, "accounts.json"), `{}`)
	write(filepath.Join(dir, "state", "moves.jsonl"), `{"account":"k","runId":"r1","messageId":"<1@example.org>","rule":"x","source":"INBOX","dest":"Reading"}`+"\n")
	speak("en", "Reading")
	speak("de", "Reading")

	// an installation from before there were English names
	dir = t.TempDir()
	write(filepath.Join(dir, "accounts.json"), account)
	h = start(dir)
	speak("en", "Lesen")
}
