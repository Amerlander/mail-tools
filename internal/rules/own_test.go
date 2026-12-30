package rules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/lang"
)

var testRepo = fstest.MapFS{
	"folders.json": {Data: []byte(`{ "folders": [
		{ "key": "dev", "path": ["Technik"], "icon": "code", "color": "blau" },
		{ "key": "lesen", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" },
		{ "key": "geld", "path": ["Geld"], "icon": "euro", "color": "gruen" },
		{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }
	] }`)},
	"common/10-test.json":         {Data: []byte(`{ "rules": [{ "id": "gh", "folder": "dev", "when": { "from": "github" } }] }`)},
	"accounts/konto/05-test.json": {Data: []byte(`{ "rules": [{ "id": "k", "folder": "lesen", "when": { "to": "news@" } }] }`)},
}

func ownSource(t *testing.T) Source {
	t.Helper()
	return Source{FS: testRepo, Own: filepath.Join(t.TempDir(), OwnFileName)}
}

func ids(rs []*Rule) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return strings.Join(out, " ")
}

func save(t *testing.T, s Source, id string, o OwnRule) *Rule {
	t.Helper()
	r, err := s.SaveOwn(id, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func from(v string) []Condition { return []Condition{{Field: "from", Value: v}} }

// Own rules come before all others, the newest first, and only for their account.
func TestOwnOrder(t *testing.T) {
	s := ownSource(t)
	if rs, err := s.Load("konto"); err != nil || ids(rs) != "k gh" {
		t.Fatalf("without a file: %v %v", ids(rs), err)
	}
	save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("notifications@github.com")})
	save(t, s, "", OwnRule{Folder: "geld", Account: "konto", Conditions: from("Töpferhof")})
	rs, err := s.Load("konto")
	if err != nil || ids(rs) != "eigene:toepferhof eigene:notifications-github-com k gh" {
		t.Fatalf("order: %s %v", ids(rs), err)
	}
	if rs[0].File != OwnFileName || !rs[0].Own || rs[2].Own {
		t.Errorf("origin: %+v", rs[0])
	}
	if rs, _ := s.Load("anderes"); ids(rs) != "eigene:notifications-github-com gh" {
		t.Errorf("other account: %s", ids(rs))
	}
	if rs, _ := s.Load(""); ids(rs) != "eigene:notifications-github-com gh" {
		t.Errorf("no account: %s", ids(rs))
	}
	if r := Classify(rs, &Message{From: "GitHub <notifications@github.com>"}, "INBOX"); r == nil || r.Folder != "lesen" {
		t.Errorf("an own rule wins: %+v", r)
	}
}

func TestOwnChangeAndDelete(t *testing.T) {
	s := ownSource(t)
	a := save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("a@x.example")})
	b := save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("b@x.example")})
	if a.ID == b.ID {
		t.Fatal("same ID twice")
	}
	// Changed: same ID, same place, the note stays
	raw, _ := os.ReadFile(s.Own)
	os.WriteFile(s.Own, []byte(strings.Replace(string(raw), `"folder": "lesen", "when": { "from": "a@`, `"folder": "lesen", "note": "why", "when": { "from": "a@`, 1)), 0o644)
	save(t, s, a.ID, OwnRule{Folder: "geld", Account: "konto", Conditions: append(from(" a@x.example "), Condition{Field: "subject", Value: "@rechnung"}, Condition{Field: "subject", Value: "/2026"})})
	rs, _ := s.AllOwn()
	if ids(rs) != b.ID+" "+a.ID || rs[1].Folder != "geld" || rs[1].Account != "konto" || rs[1].Note != "why" {
		t.Fatalf("changed: %s %+v", ids(rs), rs[1])
	}
	// Text that looks like a list or a regex stays text, and comes back into the editor as it was
	if got := fmt.Sprint(rs[1].Simple()); got != "[{from a@x.example false} {subject @rechnung false} {subject /2026 false}]" {
		t.Errorf("conditions: %s", got)
	}
	if !rs[1].When.Matches(&Message{From: "A <A@x.example>", Subject: "Ihre @Rechnung 1/2026"}) || rs[1].When.Matches(&Message{From: "A <a@x.example>", Subject: "@rechnung"}) {
		t.Error("all conditions have to hold")
	}
	if err := s.DeleteOwn(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOwn(b.ID); !errors.Is(err, ErrNoOwnRule) {
		t.Errorf("deleted twice: %v", err)
	}
	if _, err := s.SaveOwn(b.ID, OwnRule{Folder: "geld", Conditions: from("b@x.example")}); !errors.Is(err, ErrNoOwnRule) {
		t.Errorf("changed after deleting: %v", err)
	}
	if err := s.DeleteOwn(a.ID); err != nil {
		t.Fatal(err)
	}
	if rs, err := s.Load("konto"); err != nil || ids(rs) != "k gh" {
		t.Errorf("all deleted: %s %v", ids(rs), err)
	}
}

// A change is carried out as planned and taken back byte by byte, or not at all.
func TestOwnChangeBack(t *testing.T) {
	s := ownSource(t)
	save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("a@x.example")})
	b := save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("b@x.example")})
	save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("c@x.example")})
	file := func() string { x, _ := os.ReadFile(s.Own); return string(x) }
	before := file()

	plan, err := s.PlanOwn(b.ID, OwnRule{Folder: "geld", Conditions: from("b@x.example")})
	if err != nil || file() != before {
		t.Fatalf("planning writes: %v", err)
	}
	if err := s.ApplyOwn(plan); err != nil || file() == before {
		t.Fatal(err)
	}
	if err := s.ApplyOwn(plan); !errors.Is(err, ErrOwnChanged) {
		t.Errorf("applied twice: %v", err)
	}
	if err := s.ApplyOwn(plan.Back()); err != nil || file() != before {
		t.Errorf("the former version: %v\n%s", err, file())
	}
	del, err := s.PlanDelete(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyOwn(del); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyOwn(plan); !errors.Is(err, ErrOwnChanged) {
		t.Errorf("changes a deleted rule: %v", err)
	}
	if err := s.ApplyOwn(del.Back()); err != nil || file() != before {
		t.Errorf("back at its place: %v\n%s", err, file())
	}
	if _, c, err := s.CreateOwn(OwnRule{Folder: "geld", Conditions: from("d@x.example")}); err != nil {
		t.Fatal(err)
	} else if err := s.ApplyOwn(c.Back()); err != nil || file() != before {
		t.Errorf("a new rule taken back: %v", err)
	}
}

func TestOwnInput(t *testing.T) {
	s := ownSource(t)
	save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("a@x.example")})
	for _, c := range []struct {
		o     OwnRule
		field string
	}{
		{OwnRule{Folder: "", Conditions: from("abc")}, "folder"},
		{OwnRule{Folder: "gibtsnicht", Conditions: from("abc")}, "folder"},
		{OwnRule{Folder: "geld"}, "conditions"},
		{OwnRule{Folder: "geld", Conditions: append(from("abc"), Condition{Field: "subject", Value: "  "})}, "conditions.1"},
		{OwnRule{Folder: "geld", Conditions: from("a")}, "conditions.0"},
		{OwnRule{Folder: "geld", Conditions: []Condition{{Field: "body", Value: "abc"}}}, "conditions.0"},
		{OwnRule{Folder: "geld", Account: "../x", Conditions: from("abc")}, ""},
		{OwnRule{Folder: "geld", Conditions: from("A@X.example")}, ""}, // there is one for this sender already
	} {
		_, err := s.SaveOwn("", c.o)
		var ie *InputError
		if !errors.As(err, &ie) || ie.Field != c.field {
			t.Errorf("%+v: %v", c.o, err)
		}
	}
	if rs, _ := s.AllOwn(); len(rs) != 1 {
		t.Errorf("saved after all: %s", ids(rs))
	}
	// The same sender for one account only is another rule
	save(t, s, "", OwnRule{Folder: "geld", Account: "konto", Conditions: from("a@x.example")})
	if rs, _ := s.AllOwn(); ids(rs) != "eigene:a-x-example-2 eigene:a-x-example" {
		t.Errorf("IDs: %s", ids(rs))
	}
}

// A rule for exactly one address, which the interface can still edit.
func TestOwnFromAddress(t *testing.T) {
	s := ownSource(t)
	r := save(t, s, "", FromAddress("news@x.example", "spamWerbung"))
	if r.ID != "eigene:news-x-example" || fmt.Sprint(r.Simple()) != "[{from <news@x.example> false}]" {
		t.Errorf("rule: %s %v", r.ID, r.Simple())
	}
	for from, want := range map[string]bool{
		"X News <News@X.example>":          true,
		" <news@x.example>":                true,
		SenderText("news@x.example"):       true,
		"X <info@x.example>":               false,
		"X <xnews@x.example>":              false,
		"X <news@x.example.org>":           false,
		"news@x.example <other@y.example>": false,
	} {
		if r.When.Matches(&Message{From: from}) != want {
			t.Errorf("%q: want %v", from, want)
		}
	}
}

// The target „Posteingang“ is for own rules only: it saves, wins over the others and has a name.
func TestOwnInbox(t *testing.T) {
	s := ownSource(t)
	r := save(t, s, "", OwnRule{Folder: InboxKey, Conditions: from("notifications@github.com")})
	rs, err := s.Load("konto")
	if err != nil || ids(rs) != r.ID+" k gh" {
		t.Fatalf("load: %s %v", ids(rs), err)
	}
	if got := Classify(rs, &Message{From: "GitHub <notifications@github.com>"}, "INBOX"); got == nil || got.ID != r.ID || !got.Stays() || rs[2].Stays() {
		t.Errorf("classified: %+v", got)
	}
	if v := View(rs)[0]; v.Folder != InboxKey || v.FolderPath != "Posteingang" || len(v.Conditions) != 1 {
		t.Errorf("view: %+v", v)
	}
	if _, err := s.SaveOwn("", OwnRule{Folder: "dev", Conditions: from("notifications@github.com")}); err == nil || !strings.Contains(err.Error(), "nach „Posteingang“") {
		t.Errorf("same conditions: %v", err)
	}
	if _, err := CompileFile(parse(t, `{ "rules": [{ "id": "a", "folder": "posteingang", "when": { "from": "x" } }] }`), "common/99-test.json", testFolders); err == nil {
		t.Error("allowed in the repository")
	}
}

// A broken file stops everything that loads rules, and nothing writes over it.
func TestOwnBroken(t *testing.T) {
	rule := func(id, rest string) string {
		return fmt.Sprintf(`{ "id": %q, "folder": "dev", "when": { "from": "x" }%s }`, id, rest)
	}
	for _, c := range []struct{ name, data, want string }{
		{"empty", "", "kein gueltiges JSON"},
		{"cut off", `{ "rules": [{ "id": "eigene:a", "fol`, "kein gueltiges JSON"},
		{"folder", `{ "rules": [{ "id": "eigene:a", "folder": "nix", "when": { "from": "x" } }] }`, `Regel "eigene:a": den Ordner "nix" gibt es nicht`},
		{"ID", `{ "rules": [` + rule("gh", "") + `] }`, `muss mit "eigene:" beginnen`},
		{"ID twice", `{ "rules": [` + rule("eigene:a", "") + `, ` + rule("eigene:a", "") + `] }`, `Doppelte Regel-ID "eigene:a"`},
		{"account", `{ "rules": [` + rule("eigene:a", `, "account": ""`) + `] }`, `"account" darf nicht leer sein`},
	} {
		s := ownSource(t)
		os.WriteFile(s.Own, []byte(c.data), 0o644)
		_, err := s.Load("konto")
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), s.Own) {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := s.SaveOwn("", OwnRule{Folder: "dev", Conditions: from("abc")}); err == nil {
			t.Errorf("%s: saved over it", c.name)
		}
		if raw, _ := os.ReadFile(s.Own); string(raw) != c.data {
			t.Errorf("%s: the file was changed", c.name)
		}
	}
	s := ownSource(t)
	os.WriteFile(s.Own, []byte("\ufeff"+`{ "rules": [`+rule("eigene:a", "")+`] }`), 0o644)
	if rs, err := s.Load("konto"); err != nil || ids(rs) != "eigene:a k gh" {
		t.Errorf("with a BOM: %s %v", ids(rs), err)
	}
}

// IDs of own rules never meet those of the repository: neither side may use the other's.
func TestOwnIDsInRepository(t *testing.T) {
	_, err := CompileFile(parse(t, `{ "rules": [{ "id": "eigene:a", "folder": "dev", "when": { "from": "x" } }] }`), "common/99-test.json", testFolders)
	if err == nil || !strings.Contains(err.Error(), "so heissen nur eigene Regeln") {
		t.Errorf("own ID in the repository: %v", err)
	}
	_, err = CompileFile(parse(t, `{ "rules": [{ "id": "a", "folder": "dev", "account": "konto", "when": { "from": "x" } }] }`), "common/99-test.json", testFolders)
	if err == nil || !strings.Contains(err.Error(), `unbekannter Schluessel "account"`) {
		t.Errorf("account in the repository: %v", err)
	}
}

// words puts a sentence together as the interface does.
func words(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		v := p.Values
		if p.Patterns > 0 {
			v = append(v[:len(v):len(v)], fmt.Sprintf("%d Suchmuster", p.Patterns))
		}
		if n := len(v); n > 1 {
			b.WriteString(strings.Join(v[:n-1], ", ") + " oder " + v[n-1])
		} else if n == 1 {
			b.WriteString(v[0])
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

func TestSentence(t *testing.T) {
	for _, c := range []struct{ when, want string }{
		{`{ "from": "a@b.de" }`, `Wenn der Absender „a@b.de“ enthält`},
		{`{ "from": "<a@b.de>", "subject": "x" }`, `Wenn der Absender genau „a@b.de“ ist und der Betreff „x“ enthält`},
		{`{ "not": { "from": "<a@b.de>" } }`, `Wenn der Absender nicht genau „a@b.de“ ist`},
		{`{ "from": ["a", "b", "c"], "subject": "x" }`, `Wenn der Absender „a“, „b“ oder „c“ enthält und der Betreff „x“ enthält`},
		{`{ "all": [{ "from": "a" }, { "not": { "subject": ["x", "y"] } }] }`, `Wenn der Absender „a“ enthält und der Betreff nicht „x“ oder „y“ enthält`},
		{`{ "any": [{ "from": "a" }, { "to": "b" }] }`, `Wenn der Absender „a“ enthält oder der Empfänger „b“ enthält`},
		{`{ "all": [{ "any": [{ "from": "a" }, { "from": "b", "subject": "c" }] }, { "since": "2026-01-31" }] }`,
			`Wenn (der Absender „a“ enthält oder (der Absender „b“ enthält und der Betreff „c“ enthält)) und die Mail vom 31.01.2026 oder neuer ist`},
		{`{ "subject": "code", "youngerThan": "15m" }`, `Wenn der Betreff „code“ enthält und die Mail jünger als 15 Minuten ist`},
		{`{ "not": { "youngerThan": "24h" } }`, `Wenn die Mail älter als 24 Stunden ist`},
		{`{ "from": "a", "not": { "youngerThan": "30d" } }`, `Wenn der Absender „a“ enthält und die Mail älter als 30 Tage ist`},
		{`{ "subject": "code", "read": true }`, `Wenn der Betreff „code“ enthält und du die Mail gelesen hast`},
		{`{ "read": false }`, `Wenn du die Mail noch nicht gelesen hast`},
		{`{ "not": { "read": false } }`, `Wenn du die Mail gelesen hast`},
		{`{ "not": { "origin": "failed" } }`, `Wenn die Prüfung des Absenders nicht fehlgeschlagen ist`},
		{`{ "header": { "list-unsubscribe": "/./" } }`, `Wenn die Mail einen Abmeldelink hat`},
		{`{ "not": { "header": { "list-id": "/./" } } }`, `Wenn die Mail nicht aus einem Verteiler kommt`},
		{`{ "bodyScore": { "patterns": ["a", "b", "c"], "min": 2 } }`, `Wenn der Text mindestens 2 dieser Merkmale enthält: „a“, „b“ oder „c“`},
		{`{ "subject": "/r[uü]cksendung/i" }`, `Wenn der Betreff „rücksendung“ enthält`},
		{`{ "from": "/[@.](google|youtube)\\.(com|de)\\b/i" }`, `Wenn der Absender „google.com“, „google.de“, „youtube.com“ oder „youtube.de“ enthält`},
		{`{ "from": "/@[^>]*aldi/i" }`, `Wenn der Absender „@…aldi“ enthält`},
		{`{ "subject": ["/^(re|aw):/i", "/^\\[ \\d+ \\] \\[/"] }`, `Wenn der Betreff „re:“ am Anfang, „aw:“ am Anfang oder 1 Suchmuster enthält`},
		{`{ "subject": "/log-?in/i" }`, `Wenn der Betreff „log-in“ enthält`},
		{`{ "from": "/easybank\\b(?!x)/i" }`, `Wenn der Absender 1 Suchmuster enthält`},
	} {
		rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+c.when+` }] }`), "x.json", testFolders)
		if err != nil {
			t.Fatal(err)
		}
		if got := words(rs[0].Sentence()); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.when, got, c.want)
		}
	}
}

func TestSentenceInEnglish(t *testing.T) {
	lang.Set(lang.English)
	defer lang.Set(lang.German)
	for _, c := range []struct{ when, want string }{
		{`{ "from": "a@b.de" }`, `If the sender contains “a@b.de”`},
		{`{ "from": "<a@b.de>", "subject": "x" }`, `If the sender is exactly “a@b.de” and the subject contains “x”`},
		{`{ "not": { "from": "<a@b.de>" } }`, `If the sender is not exactly “a@b.de”`},
		{`{ "all": [{ "from": "a" }, { "not": { "subject": ["x", "y"] } }] }`, `If the sender contains “a” and the subject does not contain “x” or “y”`},
		{`{ "all": [{ "any": [{ "from": "a" }, { "from": "b", "subject": "c" }] }, { "since": "2026-01-31" }] }`, `If (the sender contains “a” or (the sender contains “b” and the subject contains “c”)) and the mail is from 31/01/2026 or newer`},
		{`{ "not": { "youngerThan": "24h" } }`, `If the mail is older than 24 hours`},
		{`{ "read": true }`, `If you have read the mail`},
		{`{ "read": false }`, `If you have not read the mail yet`},
		{`{ "not": { "origin": "failed" } }`, `If the check of the sender has not failed`},
		{`{ "header": { "list-unsubscribe": "/./" } }`, `If the mail has an unsubscribe link`},
		{`{ "not": { "header": { "list-id": "/./" } } }`, `If the mail does not come from a mailing list`},
		{`{ "bodyScore": { "patterns": ["a", "b", "c"], "min": 2 } }`, `If the text has at least 2 of these signs: “a”, “b” or “c”`},
	} {
		rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+c.when+` }] }`), "x.json", testFolders)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(words(rs[0].Sentence()), " oder ", " or "); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.when, got, c.want)
		}
	}
}

// Every rule there is has a sentence without pieces of JSON or regular expressions in it.
func TestSentencesOfRepository(t *testing.T) {
	rs, err := Source{FS: repoRules}.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		w := words(r.Sentence())
		t.Logf("%s: %s", r.ID, w)
		if !strings.HasPrefix(w, "Wenn d") && !strings.HasPrefix(w, "Wenn (") || strings.ContainsAny(w, "\\{}\x01\x02") {
			t.Errorf("%s: %s", r.ID, w)
		}
	}
}
