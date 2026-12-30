package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/rules"
)

func (h *Server) ordner(t *testing.T) (out regelOrdnerAus) {
	t.Helper()
	w := do(h, "GET", "/api/regeln/ordner", "", true)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("folder: %d %s", w.Code, w.Body)
	}
	return out
}

// The page „Regeln“: files are edited by hand, one with a typo, one that sends a case elsewhere; taking them over and going back.
func TestRegelOrdner(t *testing.T) {
	dir := t.TempDir()
	h := New(Config{Port: 4780, Token: token, Home: dir,
		Rules: func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) },
		CreateRules: func(first bool) error {
			_, err := rules.CreateFor(first, dir, mailtools.Rules, mailtools.UI)
			return err
		}})
	take := func(tok string) (out regelUebernommen) {
		t.Helper()
		w := do(h, "POST", "/api/regeln/ordner/uebernehmen", `{"token":"`+tok+`"}`, true)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("take over: %d %s", w.Code, w.Body)
		}
		return out
	}
	first := h.ordner(t)
	if first.Dir != filepath.Join(dir, "rules") || first.Error != "" || len(first.Versions) != 1 || !first.Versions[0].Applies || len(first.Edits) != 0 {
		t.Fatalf("new: %+v", first)
	}

	// a rule of its own with a case, before all others: what the supplied ones say may change at any time
	const rule = `{ "rules": [{ "id": "probe", "folder": "dev", "when": { "from": "probe.example" } }] }`
	file := filepath.Join(first.Dir, "common", "01-probe.json")
	put := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(rule)
	cases := filepath.Join(first.Dir, rules.CasesFile)
	b, err := os.ReadFile(cases)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cases, []byte(strings.Replace(string(b), "[", `[{ "from": "x@probe.example", "subject": "Hello", "expect": "dev" },`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := take(""); r.Title == "" {
		t.Fatalf("the rule of the test: %+v", r)
	}
	mine := h.ordner(t).Versions[0].ID
	if b, err = os.ReadFile(file); err != nil {
		t.Fatal(err)
	}

	put(strings.Replace(rule, `"rules": [`, `"rules": [,`, 1))
	if o := h.ordner(t); len(o.Edits) != 1 || o.Edits[0] != (regelDatei{"common/01-probe.json", "geändert"}) {
		t.Errorf("edited: %+v", o)
	}
	if r := take(""); len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "01-probe.json, Zeile") || r.Title != "" {
		t.Errorf("typo: %+v", r)
	}
	if w := do(h, "GET", "/api/regeln/gruppen", "", true); w.Code != 200 {
		t.Errorf("the rules stop at a typo: %d %s", w.Code, w.Body)
	}

	put(strings.Replace(rule, `"folder": "dev"`, `"folder": "lesen"`, 1))
	r := take("")
	if len(r.Cases) != 1 || r.Token == "" || r.Cases[0].Want != "Benachrichtigungen" || r.Cases[0].Got != "Lesen" || r.Cases[0].Rule != "probe" {
		t.Fatalf("case: %+v", r)
	}
	if r = take(r.Token); r.Title == "" || len(h.ordner(t).Edits) != 0 {
		t.Fatalf("taken over: %+v", r)
	}

	if w := do(h, "POST", "/api/regeln/versionen/"+mine+"/zurueckholen", "", true); w.Code != 200 {
		t.Fatalf("back: %d %s", w.Code, w.Body)
	}
	if o := h.ordner(t); len(o.Versions) != 4 || !strings.HasPrefix(o.Versions[0].Title, "Zurückgeholt") || !o.Versions[0].Applies {
		t.Errorf("after going back: %+v", o)
	}
	if now, _ := os.ReadFile(file); string(now) != string(b) {
		t.Error("the file is not back")
	}
	if w := do(h, "POST", "/api/regeln/versionen/0000000000000000000000000000000000000000/zurueckholen", "", true); w.Code != 400 {
		t.Errorf("a version that does not exist: %d %s", w.Code, w.Body)
	}
}

// A new installation does not set new senders aside. One that has accounts already goes on doing it, whether it gets its rule folder only
// now or has one from before there was the switch.
func TestNeueAbsenderZuBeginn(t *testing.T) {
	aside := func(dir string) bool {
		t.Helper()
		locate := func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
		h := New(Config{Port: 4780, Token: token, Home: dir, Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")}, Rules: locate,
			CreateRules: func(first bool) error {
				_, err := rules.CreateFor(first, dir, mailtools.Rules, mailtools.UI)
				return err
			}})
		on := gruppen(t, h, "")[rules.NewSendersKey]
		if got, err := locate().SetsNewAside(); err != nil || got != on {
			t.Errorf("the page says %v, sorting %v %v", on, got, err)
		}
		return on
	}
	withAccount := func(dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(`{ "k": { "imap": { "host": "imap.example.org", "port": 993, "user": "info@example.org" } } }`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fresh := t.TempDir()
	if aside(fresh) {
		t.Error("on in a new installation")
	}
	withAccount(fresh)
	if aside(fresh) {
		t.Error("on once it has an account")
	}
	old := t.TempDir()
	withAccount(old)
	if !aside(old) {
		t.Error("off after the update, without a rule folder before")
	}
	before := t.TempDir()
	if _, err := rules.Create(before, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	withAccount(before)
	if !aside(before) {
		t.Error("off after the update, with a rule folder")
	}
}

// No folder while the program offers to move elsewhere, one as soon as it stays. If it cannot be created, the page says so.
func TestRegelnAnlegen(t *testing.T) {
	n := 0
	var problem error
	u := &umzugStub{offen: true}
	c := Config{Port: 4780, Token: token, Home: t.TempDir(), Umzug: u, CreateRules: func(bool) error { n++; return problem },
		Rules: func() rules.Source { return rules.Source{FS: mailtools.Rules, General: mailtools.Rules} }}
	h := New(c)
	if n != 0 {
		t.Error("created although a move is offered")
	}
	if w := do(h, "POST", "/api/umzug/bleiben", "", true); w.Code != 200 || n != 1 {
		t.Errorf("staying: %d %s, created %d times", w.Code, w.Body, n)
	}
	problem = errors.New("Platte voll")
	if o := New(c).ordner(t); o.Error != "Platte voll" || o.Dir != "" {
		t.Errorf("%+v", o)
	}
}
