package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testAccount = "mira_toepferei-holt.example"
	otherOne    = "laden_toepferei-holt.example"
)

func put(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testBackup: a data folder whose own rules have a folder for phishing, a small backup, and a set of rules to measure.
func testBackup(t *testing.T) (home, set string) {
	home, set = filepath.Join(t.TempDir(), "Programm"), filepath.Join(t.TempDir(), "rules")
	folders := func(phishing string) string {
		return `{ "folders": [
  { "key": "lesen", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" },
  { "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" },
  { "key": "spamPhishing", "path": [` + phishing + `], "icon": "gesperrt", "color": "grau" }
] }`
	}
	put(t, filepath.Join(home, "rules", "folders.json"), folders(`"Spam", "Betrug"`))
	put(t, filepath.Join(home, "accounts.json"), `{ "`+testAccount+`": { "imap": { "host": "imap.toepferei-holt.example", "user": "mira@toepferei-holt.example" } } }`)

	put(t, filepath.Join(set, "folders.json"), folders(`"Spam"`))
	put(t, filepath.Join(set, "common", "10-werbung.json"), `{ "rules": [
  { "id": "rabatt", "folder": "spamWerbung", "when": { "from": "post@rabatt.example" } },
  { "id": "betreff", "folder": "lesen", "when": { "subject": "angebot" } },
  { "id": "nie", "folder": "lesen", "when": { "from": "niemand.example" } }
] }`)
	put(t, filepath.Join(set, "common", "96-inhalt.json"), `{ "rules": [
  { "id": "inhalt", "folder": "spamPhishing", "when": { "all": [{ "body": "konto gesperrt" }, { "origin": "unchecked" }] } }
] }`)
	put(t, filepath.Join(set, "accounts", otherOne, "05-eigen.json"), `{ "rules": [
  { "id": "nur-laden", "folder": "lesen", "when": { "to": "laden@" } }
] }`)

	n := 0
	mail := func(account, folder, from, subject, body string) {
		n++
		dir := filepath.Join(home, "MAIL", account, filepath.FromSlash(folder), fmt.Sprintf("2026-05-%02d_10-00-00_%d", n, n))
		to := strings.Replace(account, "_", "@", 1)
		put(t, filepath.Join(dir, "mail.eml"), "Message-ID: <"+fmt.Sprint(n)+"@x.example>\r\nFrom: "+from+"\r\nTo: "+to+"\r\nSubject: "+subject+
			"\r\nDate: Mon, 4 May 2026 10:00:00 +0200\r\n\r\n"+body+"\r\n")
		put(t, filepath.Join(dir, "mail.md"), body)
		os.Mkdir(filepath.Join(dir, "assets"), 0o755)
	}
	const rabatt, ada = "Rabatt <post@rabatt.example>", "Ada Lind <ada@werkstatt-lind.example>"
	mail(testAccount, "INBOX", rabatt, "Angebot der Woche", "Hallo")
	mail(testAccount, "Spam", rabatt, "Angebot", "Hallo")
	mail(testAccount, "[Google Mail]/Spam", rabatt, "Nur heute", "Dein Konto gesperrt")
	mail(testAccount, "INBOX/Papierkorb", rabatt, "Nur heute", "Hallo")
	mail(testAccount, "Spam/Betrug", "Bank <x@fremd.example>", "Wichtig \x1b[31m", "Ihr Konto gesperrt!")
	mail(testAccount, "Lesen", ada, "Mein Angebot", "Anbei")
	mail(testAccount, "INBOX", ada, "Termin am Montag", "Passt es um neun?")
	mail(testAccount, "Sent", rabatt, "Angebot", "eine eigene Mail")
	mail(otherOne, "INBOX", ada, "Tonkrug", "Ist er noch da?")
	put(t, filepath.Join(home, "MAIL", testAccount, "INBOX", "2020-01-01_10-00-00_alt", "alt.md"), "nur Text")
	return home, set
}

// snapshot: every file and folder with its content and time.
func snapshot(t *testing.T, dir string) string {
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Stat(p) // d.Info() gives what the folder says, on Windows not always up to date
		if err != nil {
			return err
		}
		var raw []byte
		if !d.IsDir() {
			if raw, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		fmt.Fprintf(&b, "%s %d %v %x\n", p, fi.Size(), fi.ModTime(), sha256.Sum256(raw))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// measured runs the command and checks that it left the data folder as it was.
func measured(t *testing.T, set string, a measureArgs) (string, error) {
	t.Helper()
	before := snapshot(t, a.home)
	var out bytes.Buffer
	err := measure(context.Background(), set, a, &out, io.Discard)
	if snapshot(t, a.home) != before {
		t.Error("the data folder has changed")
	}
	return out.String(), err
}

// wantRow: the row after the heading (empty: anywhere) has these numbers: genuine, spam, phishing, trash, all.
func wantRow(t *testing.T, out, heading, name string, want ...int) {
	t.Helper()
	_, rest, ok := strings.Cut(out, heading)
	for line := range strings.Lines(rest) {
		if after, found := strings.CutPrefix(strings.TrimSpace(line), name+" "); ok && found {
			if got := strings.Join(strings.Fields(after), " "); got != strings.Trim(fmt.Sprint(want), "[]") {
				t.Errorf("%s: %s, want %v", name, got, want)
			}
			return
		}
	}
	t.Errorf("no row %q after %q in\n%s", name, heading, out)
}

func TestMeasureSet(t *testing.T) {
	home, set := testBackup(t)
	out, err := measured(t, set, measureArgs{home: home})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "", "rabatt -> spamWerbung", 1, 2, 0, 1, 4)
	wantRow(t, out, "", "betreff -> lesen", 1, 0, 0, 0, 1) // the others go to the rule before it
	wantRow(t, out, "", "inhalt -> spamPhishing", 0, 0, 1, 0, 1)
	wantRow(t, out, "", "nur-laden -> lesen", 1, 0, 0, 0, 1)
	wantRow(t, out, "", "keine Regel", 1, 0, 0, 0, 1)
	wantRow(t, out, "", "alle gemessenen Mails", 4, 2, 1, 1, 8)
	for _, s := range []string{"1 Regeln ohne Treffer: nie", "1 eigene Mails", "1 Mail-Ordner ohne .eml"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing in\n%s", s, out)
		}
	}
	if strings.Contains(out, "rabatt.example") || strings.Contains(out, "zählt als Spam") {
		t.Errorf("examples nobody asked for, or no folder for phishing:\n%s", out)
	}

	out, err = measured(t, set, measureArgs{home: home, account: otherOne})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "", "alle gemessenen Mails", 1, 0, 0, 0, 1)
}

func TestMeasureSingleRules(t *testing.T) {
	home, set := testBackup(t)
	out, err := measured(t, set, measureArgs{home: home, ids: []string{"betreff", "inhalt"}, examples: 1})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "betreff -> lesen", "Treffer, für sich allein", 2, 1, 0, 0, 3)
	wantRow(t, out, "betreff -> lesen", "davon hätte sonst keine Regel", 1, 0, 0, 0, 1)
	wantRow(t, out, "betreff -> lesen", "davon sonst rabatt -> spamWerbung", 1, 1, 0, 0, 2)
	// By itself a content rule also sees the mail that a rule by sender would have before it
	wantRow(t, out, "inhalt -> spamPhishing", "Treffer, für sich allein", 0, 1, 1, 0, 2)
	wantRow(t, out, "inhalt -> spamPhishing", "davon hätte sonst keine Regel", 0, 0, 1, 0, 1)
	wantRow(t, out, "inhalt -> spamPhishing", "davon sonst rabatt -> spamWerbung", 0, 1, 0, 0, 1)
	if strings.Contains(out, "nur-laden") {
		t.Errorf("rules nobody asked for:\n%s", out)
	}
	// Of two genuine hits the newest, with its file; nothing a terminal would obey
	_, examples, _ := strings.Cut(out, "Beispiele betreff -> lesen, echt:")
	if !strings.HasPrefix(examples, "\n  Ada Lind <ada@werkstatt-lind.example> | Mein Angebot\n") || !strings.Contains(examples, filepath.Join("Lesen", "2026-05-06_10-00-00_6", "mail.eml")) {
		t.Errorf("examples:\n%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Error("a control character of a mail in the output")
	}

	if _, err := measured(t, set, measureArgs{home: home, ids: []string{"gibtsnicht"}}); err == nil || !strings.Contains(err.Error(), "„gibtsnicht“") {
		t.Errorf("unknown rule: %v", err)
	}
	if _, err := measured(t, set, measureArgs{home: home, account: "fremd"}); err == nil || !strings.Contains(err.Error(), testAccount) {
		t.Errorf("unknown account: %v", err)
	}
}

func TestMeasureCondition(t *testing.T) {
	home, set := testBackup(t)
	when := filepath.Join(t.TempDir(), "bedingung.json")
	put(t, when, `{ "any": [{ "from": "werkstatt-lind.example" }, { "body": "konto gesperrt" }] }`)
	out, err := measured(t, set, measureArgs{home: home, when: when})
	if err != nil {
		t.Fatal(err)
	}
	const name = "Bedingung bedingung.json"
	wantRow(t, out, name, "Treffer, für sich allein", 3, 1, 1, 0, 5)
	wantRow(t, out, name, "davon hätte sonst keine Regel", 1, 0, 0, 0, 1)
	wantRow(t, out, name, "davon sonst inhalt -> spamPhishing", 0, 0, 1, 0, 1)

	for text, want := range map[string]string{
		`{ "form": "x" }`:                        `bedingung.json, Bedingung.form: unbekannter Matcher "form"`,
		`{ "from": "/(/i" }`:                     "kaputte Regex",
		`{ "from": "x" `:                         "kein gueltiges JSON",
		`{ "id": "a", "when": { "from": "x" } }`: `das in einer Regel unter "when" steht`,
		`{ "kind": "rechnung" }`:                 "unbekannter Wert",
		`{ "from": "@liste" }`:                   "unbekannte Liste",
		`["from"]`:                               "muss ein Objekt sein",
	} {
		put(t, when, text)
		if out, err := measured(t, set, measureArgs{home: home, when: when}); err == nil || !strings.Contains(err.Error(), want) || out != "" {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
}

// Against the set of testBackup, in the newer one a mail goes to another folder, one is hit for the first time, one loses its rule, one
// only changes the rule and the others stay.
func TestMeasureAgainst(t *testing.T) {
	home, old := testBackup(t)
	set := filepath.Join(t.TempDir(), "neu")
	if err := os.CopyFS(set, os.DirFS(old)); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(set, "common", "10-werbung.json"), `{ "rules": [
  { "id": "rabatt-wochen", "folder": "lesen", "when": { "all": [{ "from": "post@rabatt.example" }, { "subject": "woche" }] } },
  { "id": "rabatt-heute", "folder": "spamWerbung", "when": { "all": [{ "from": "post@rabatt.example" }, { "subject": "nur heute" }] } },
  { "id": "rabatt", "folder": "spamWerbung", "when": { "from": "post@rabatt.example" } },
  { "id": "termin", "folder": "lesen", "when": { "subject": "termin" } }
] }`)

	out, err := measured(t, set, measureArgs{home: home, against: old, examples: 1})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "", "gleiches Ergebnis", 1, 1, 1, 0, 3)
	wantRow(t, out, "", "nur die Regel wechselt, Ordner bleibt", 0, 1, 0, 1, 2)
	wantRow(t, out, "", "anderer Ordner", 3, 0, 0, 0, 3)
	wantRow(t, out, "", "alle gemessenen Mails", 4, 2, 1, 1, 8)
	const changes = "Anderer Ordner: alt => neu"
	wantRow(t, out, changes, "rabatt -> spamWerbung  =>  rabatt-wochen -> lesen", 1, 0, 0, 0, 1)
	wantRow(t, out, changes, "keine Regel  =>  termin -> lesen", 1, 0, 0, 0, 1)
	wantRow(t, out, changes, "betreff -> lesen  =>  keine Regel", 1, 0, 0, 0, 1)
	if n := strings.Count(out, "  =>  "); n != 6 { // three rows, three examples
		t.Errorf("%d changes named, want 6:\n%s", n, out)
	}
	_, examples, _ := strings.Cut(out, "Beispiele keine Regel  =>  termin -> lesen, echt:")
	if !strings.HasPrefix(examples, "\n  Ada Lind <ada@werkstatt-lind.example> | Termin am Montag\n") || !strings.Contains(examples, filepath.Join("INBOX", "2026-05-07_10-00-00_7", "mail.eml")) {
		t.Errorf("examples:\n%s", out)
	}

	out, err = measured(t, set, measureArgs{home: home, against: old, account: otherOne})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "", "gleiches Ergebnis", 1, 0, 0, 0, 1)

	if out, err = measured(t, old, measureArgs{home: home, against: old}); err != nil {
		t.Fatal(err)
	}
	wantRow(t, out, "", "gleiches Ergebnis", 4, 2, 1, 1, 8)
	wantRow(t, out, "", "anderer Ordner", 0, 0, 0, 0, 0)
	if !strings.Contains(out, "Keine Mail käme in einen anderen Ordner.") || strings.Contains(out, "=>") {
		t.Errorf("the same rules differ:\n%s", out)
	}

	if _, err := measured(t, set, measureArgs{home: home, against: filepath.Join(old, "fehlt")}); err == nil || !strings.Contains(err.Error(), "-against") {
		t.Errorf("no such folder: %v", err)
	}
	put(t, filepath.Join(old, "common", "10-werbung.json"), `{ "rules": [`)
	if _, err := measured(t, set, measureArgs{home: home, against: old}); err == nil || !strings.Contains(err.Error(), "alter Regelstand") {
		t.Errorf("the older rules are broken: %v", err)
	}
}

func TestMeasureFlags(t *testing.T) {
	for _, x := range []struct {
		format bool
		m      measureArgs
	}{{false, measureArgs{ids: []string{"a"}}}, {true, measureArgs{home: "x"}}, {false, measureArgs{home: "x", examples: -1}}} {
		if err := start("rules", x.format, x.m); err == nil || !strings.Contains(err.Error(), "-") {
			t.Errorf("%+v: %v", x, err)
		}
	}
	for _, m := range []measureArgs{{against: "alt"}, {home: "x", against: "alt", ids: []string{"a"}}, {home: "x", against: "alt", when: "b.json"}} {
		if err := start("rules", false, m); err == nil || !strings.Contains(err.Error(), "-against") {
			t.Errorf("%+v: %v", m, err)
		}
	}
	if err := measure(context.Background(), t.TempDir(), measureArgs{home: t.TempDir()}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "kein Backup") {
		t.Errorf("without a backup: %v", err)
	}
}
