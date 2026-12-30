package rules

import (
	"os"
	"testing"
)

// An own rule for read mails keeps the unread ones that its other conditions fit, whichever rule would sort them; read, they go as before.
func TestOwnReadRuleKeepsUnread(t *testing.T) {
	s := ownSource(t)
	put := func(rules string) []*Rule {
		t.Helper()
		if err := os.WriteFile(s.Own, []byte(`{ "rules": [`+rules+`] }`), 0o644); err != nil {
			t.Fatal(err)
		}
		rs, err := s.Load("konto")
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	rule := func(id, folder, when string) string {
		return `{ "id": "eigene:` + id + `", "folder": "` + folder + `", "when": ` + when + ` }`
	}
	const read = `{ "from": "github", "read": true }`
	for _, c := range []struct {
		name, rules    string
		unread, isRead string
		keeps          bool
	}{
		{"before the rules of the files", rule("r", "lesen", read), "eigene:r posteingang", "eigene:r lesen", true},
		{"as one that only suggests", `{ "id": "eigene:r", "folder": "lesen", "suggest": true, "when": ` + read + ` }`, "eigene:r posteingang", "eigene:r lesen", true},
		{"several conditions of a kind", rule("r", "lesen", `{ "all": [{ "from": "github" }, { "from": "hub" }, { "read": true }] }`), "eigene:r posteingang", "eigene:r lesen", true},
		{"written the other way round", rule("r", "lesen", `{ "from": "github", "not": { "read": false } }`), "eigene:r posteingang", "eigene:r lesen", true},
		{"the other conditions do not fit", rule("r", "lesen", `{ "subject": "Rechnung", "read": true }`), "gh dev", "gh dev", false},
		{"one of two will do", rule("r", "lesen", `{ "any": [{ "from": "github" }, { "read": true }] }`), "eigene:r lesen", "eigene:r lesen", false},
		{"switched off", `{ "id": "eigene:r", "folder": "lesen", "off": true, "when": ` + read + ` }`, "gh dev", "gh dev", false},
		{"another own rule in front", rule("first", "geld", `{ "subject": "Hallo" }`) + "," + rule("r", "lesen", read), "eigene:r posteingang", "eigene:first geld", true},
		{"spam in front", rule("spam", "spamWerbung", `{ "from": "x@github" }`) + "," + rule("r", "lesen", read), "eigene:spam spamWerbung", "eigene:spam spamWerbung", false},
		{"spam in front that does not come first", rule("first", "geld", `{ "subject": "Hallo" }`) + "," + rule("spam", "spamWerbung", `{ "from": "x@github" }`) + "," + rule("r", "lesen", read),
			"eigene:r posteingang", "eigene:first geld", true},
		{"spam behind it", rule("r", "lesen", read) + "," + rule("spam", "spamWerbung", `{ "from": "x@github" }`), "eigene:r posteingang", "eigene:r lesen", true},
		{"the inbox in front", rule("stay", "posteingang", `{ "from": "x@github" }`) + "," + rule("r", "lesen", read), "eigene:stay posteingang", "eigene:stay posteingang", false},
		{"for the inbox itself", rule("r", "posteingang", read), "eigene:r posteingang", "eigene:r posteingang", false},
	} {
		rs := put(c.rules)
		for unread, want := range map[bool]string{true: c.unread, false: c.isRead} {
			r := Classify(rs, &Message{From: "x@github.example", Subject: "Hallo", Unread: unread}, "INBOX")
			got := "none"
			if r != nil {
				got = r.ID + " " + r.Folder
			}
			if got != want || r != nil && (r.Keeps() != (unread && c.keeps) || r.Keeps() && !r.Waits()) {
				t.Errorf("%s, unread %v: %s, want %s", c.name, unread, got, want)
			}
		}
	}

	// It is nowhere among the rules, neither in the file nor in the list the page shows
	rs := put(rule("r", "lesen", read))
	if ids(rs) != "eigene:r k gh" || len(View(rs)) != 3 {
		t.Errorf("rules: %s", ids(rs))
	}
	if err := s.DeleteOwn("eigene:r"); err != nil {
		t.Fatal(err)
	}
	rs, _ = s.Load("konto")
	if r := Classify(rs, &Message{From: "x@github.example", Unread: true}, "INBOX"); r == nil || r.ID != "gh" {
		t.Errorf("deleted: %+v", r)
	}
}

// Whether the sender is confirmed decides about keeping a mail, too, so it has to be read for it. Rules in files keep nothing.
func TestKeepingAsksForTheOrigin(t *testing.T) {
	const when = `{ "read": true, "from": "github", "origin": "confirmed" }`
	own, err := compileFile(parse(t, `{ "rules": [{ "id": "eigene:r", "folder": "lesen", "when": `+when+` }] }`), OwnFileName, testFolders, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	file, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "lesen", "when": `+when+` }] }`), "common/10-test.json", testFolders)
	if err != nil {
		t.Fatal(err)
	}
	m := &Message{From: "x@github.example", Unread: true}
	if !AsksOrigin(own, m, "INBOX") || AsksOrigin(file, m, "INBOX") {
		t.Error("asks for the origin")
	}
	m.Origin = OriginConfirmed
	if r := Classify(own, m, "INBOX"); r == nil || !r.Keeps() {
		t.Errorf("confirmed: %+v", r)
	}
	if r := Classify(file, m, "INBOX"); r != nil {
		t.Errorf("in a file: %+v", r)
	}
	m.Origin = OriginUnsigned
	if r := Classify(own, m, "INBOX"); r != nil {
		t.Errorf("not confirmed: %+v", r)
	}
}
