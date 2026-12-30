package rules

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func kind(key string) Condition        { return Condition{Field: FieldKind, Value: key} }
func notKind(key string) Condition     { return Condition{Field: FieldKind, Value: key, Not: true} }
func origin(value string) Condition    { return Condition{Field: FieldOrigin, Value: value} }
func state(value string) Condition     { return Condition{Field: FieldRead, Value: value} }
func dated(value string) Condition     { return Condition{Field: FieldDated, Value: value} }
func older(days string) Condition      { return Condition{Field: FieldOlder, Value: days} }
func subject(value string) Condition   { return Condition{Field: "subject", Value: value} }
func list(cs ...Condition) (x OwnRule) { return OwnRule{Folder: "geld", Conditions: cs} }

// A rule by kind of mail and origin is written as a rule file has it, with the origin last, and comes back into the editor.
func TestOwnSigns(t *testing.T) {
	for _, c := range []struct {
		o                    OwnRule
		when, back, sentence string
	}{
		{list(kind("invoice"), origin("confirmed")), `{"kind":"invoice","origin":"confirmed"}`, "", "Wenn die Mail eine Rechnung ist und der Absender bestätigt ist"},
		{list(origin("unconfirmed"), kind("invoice")), `{"kind":"invoice","origin":["unconfirmed","failed"]}`, "[{kind invoice false} {origin unconfirmed false}]",
			"Wenn die Mail eine Rechnung ist und der Absender nicht bestätigt ist"},
		{list(Condition{Field: "from", Value: "@shop"}, notKind("newsletter")), `{"from":"@shop","not":{"kind":"newsletter"}}`, "",
			"Wenn der Absender „@shop“ enthält und die Mail kein Newsletter ist"},
		{list(origin("confirmed"), notKind("newsletter"), notKind("invoice")), `{"all":[{"not":{"kind":"newsletter"}},{"not":{"kind":"invoice"}},{"origin":"confirmed"}]}`,
			"[{kind newsletter true} {kind invoice true} {origin confirmed false}]", "Wenn die Mail kein Newsletter ist und die Mail keine Rechnung ist und der Absender bestätigt ist"},
		{list(Condition{Field: "from", Value: "@shop"}, state(Read)), `{"from":"@shop","read":true}`, "", "Wenn der Absender „@shop“ enthält und du die Mail gelesen hast"},
		{list(dated(DatedAhead)), `{"datedAhead":"24h"}`, "", "Wenn die Mail mehr als 24 Stunden nach ihrer Zustellung datiert ist"},
		{list(dated(DatedBack), origin("unconfirmed")), `{"datedBack":"7d","origin":["unconfirmed","failed"]}`, "", "Wenn die Mail mehr als 7 Tage vor ihrer Zustellung datiert ist und der Absender nicht bestätigt ist"},
		{list(Condition{Field: "from", Value: "@shop"}, older("30")), `{"from":"@shop","not":{"youngerThan":"30d"}}`, "", "Wenn der Absender „@shop“ enthält und die Mail älter als 30 Tage ist"},
		{list(older(" 007 ")), `{"not":{"youngerThan":"7d"}}`, "[{older 7 false}]", "Wenn die Mail älter als 7 Tage ist"},
		{list(notKind("newsletter"), older("1"), state(Read)), `{"all":[{"not":{"kind":"newsletter"}},{"not":{"youngerThan":"1d"}},{"read":true}]}`, "",
			"Wenn die Mail kein Newsletter ist und die Mail älter als 24 Stunden ist und du die Mail gelesen hast"},
		{list(subject("Strom"), subject("Abschlag"), state(Unread)), `{"all":[{"subject":"Strom"},{"subject":"Abschlag"},{"read":false}]}`, "",
			"Wenn der Betreff „Strom“ enthält und der Betreff „Abschlag“ enthält und du die Mail noch nicht gelesen hast"},
	} {
		s := ownSource(t)
		s.General = fstest.MapFS{KindsFile: {Data: []byte(testKinds)}}
		r := save(t, s, "", c.o)
		if v := View([]*Rule{r})[0]; v.When != c.when {
			t.Errorf("%+v: %s", c.o.Conditions, v.When)
		}
		rs, err := s.AllOwn()
		if err != nil {
			t.Fatal(err)
		}
		if c.back == "" {
			c.back = fmt.Sprint(c.o.Conditions)
		}
		if got := fmt.Sprint(rs[0].Simple()); got != c.back {
			t.Errorf("back: %s, want %s", got, c.back)
		}
		if got := words(r.Sentence()); got != c.sentence {
			t.Errorf("sentence: %s", got)
		}
	}
}

func TestOwnSignsInput(t *testing.T) {
	s := ownSource(t)
	s.General = fstest.MapFS{KindsFile: {Data: []byte(testKinds)}}
	save(t, s, "", list(kind("invoice"), notKind("newsletter")))
	for _, c := range []struct {
		o     OwnRule
		field string
	}{
		{list(kind("")), "conditions.0"},
		{list(kind("advert")), "conditions.0"},
		{list(origin("failed")), "conditions.0"}, // for rule files only
		{list(Condition{Field: "from", Value: "abc", Not: true}), "conditions.0"},
		{list(Condition{Field: FieldOrigin, Value: "confirmed", Not: true}), "conditions.0"},
		{list(kind("invoice"), subject("abc"), notKind("invoice")), "conditions.2"}, // never holds
		{list(origin("confirmed"), origin("unconfirmed")), "conditions.1"},
		{list(state("")), "conditions.0"},
		{list(Condition{Field: FieldRead, Value: Read, Not: true}), "conditions.0"},
		{list(subject("abc"), state(Unread), state(Read)), "conditions.2"},
		{list(dated("")), "conditions.0"},
		{list(dated("24h")), "conditions.0"},
		{list(dated(DatedAhead), dated(DatedBack)), "conditions.1"},
		{list(older("")), "conditions.0"},
		{list(older("0")), "conditions.0"},
		{list(older("-3")), "conditions.0"},
		{list(older("1.5")), "conditions.0"},
		{list(subject("abc"), older("10000")), "conditions.1"},
		{list(Condition{Field: FieldOlder, Value: "30", Not: true}), "conditions.0"},
		{list(notKind("newsletter"), kind("invoice")), ""}, // there is that rule already
	} {
		_, err := s.SaveOwn("", c.o)
		var ie *InputError
		if !errors.As(err, &ie) || ie.Field != c.field {
			t.Errorf("%+v: %v", c.o.Conditions, err)
		}
	}
	// „ist nicht“ is another rule than „ist“, and the ID names the text
	if r := save(t, s, "", list(kind("invoice"), kind("newsletter"), subject("Strom"))); r.ID != "eigene:strom" {
		t.Error(r.ID)
	}
	if r := save(t, s, "", list(kind("invoice"), kind("newsletter"))); r.ID != "eigene:invoice-2" {
		t.Error(r.ID)
	}

	// The age gives the ID only if nothing else can
	if r := save(t, s, "", list(older("30"), subject("Gas"))); r.ID != "eigene:gas" {
		t.Error(r.ID)
	}

	// A whole number of days is one, however the file says it
	for when, want := range map[string]string{`{ "not": { "youngerThan": "48h" } }`: "2", `{ "subject": "abc", "not": { "youngerThan": "1440m" } }`: "1"} {
		os.WriteFile(s.Own, []byte(`{ "rules": [{ "id": "eigene:x", "folder": "geld", "when": `+when+` }] }`), 0o644)
		rs, err := s.AllOwn()
		if err != nil {
			t.Fatal(err)
		}
		if cs := rs[0].Simple(); len(cs) == 0 || cs[len(cs)-1] != older(want) {
			t.Errorf("%s: %v", when, cs)
		}
	}

	// What the dialog cannot say is a rule written by hand
	for _, when := range []string{`{ "kind": ["invoice", "newsletter"] }`, `{ "not": { "origin": "confirmed" } }`, `{ "origin": "failed" }`, `{ "origin": "unconfirmed" }`,
		`{ "not": { "kind": "invoice", "from": "a" } }`, `{ "from": "abc", "replyTo": "other" }`, `{ "not": { "read": true } }`, `{ "datedAhead": "12h" }`, `{ "datedBack": "24h" }`, `{ "not": { "datedAhead": "24h" } }`,
		`{ "youngerThan": "7d" }`, `{ "not": { "youngerThan": "36h" } }`, `{ "not": { "youngerThan": "15m" } }`, `{ "not": { "youngerThan": "7d", "from": "abc" } }`} {
		os.WriteFile(s.Own, []byte(`{ "rules": [{ "id": "eigene:x", "folder": "geld", "when": `+when+` }] }`), 0o644)
		if rs, err := s.AllOwn(); err != nil || rs[0].Simple() != nil {
			t.Errorf("%s: %v %v", when, rs[0].Simple(), err)
		}
	}
}

func TestWeak(t *testing.T) {
	for _, c := range []struct {
		conditions []Condition
		want       string
	}{
		{[]Condition{kind("invoice")}, WeakKind},
		{[]Condition{notKind("newsletter"), kind("invoice")}, WeakKind},
		{[]Condition{kind("invoice"), notKind("newsletter")}, WeakKind},
		{[]Condition{notKind("newsletter"), notKind("invoice")}, WeakNotKind},
		{[]Condition{origin("confirmed")}, WeakConfirmed},
		{[]Condition{origin("unconfirmed")}, WeakUnconfirmed},
		{[]Condition{kind("invoice"), origin("confirmed")}, ""},
		{[]Condition{origin("unconfirmed"), kind("invoice")}, ""},
		{[]Condition{notKind("newsletter"), origin("unconfirmed")}, ""},
		{[]Condition{kind("invoice"), subject("Strom")}, ""},
		{[]Condition{subject("Strom")}, ""},
		{[]Condition{{Field: "to", Value: "shop@"}, origin("unconfirmed")}, ""},
		{[]Condition{state(Read)}, WeakRead},
		{[]Condition{state(Unread), kind("invoice")}, WeakKind},
		{[]Condition{kind("invoice"), state(Read), origin("confirmed")}, ""},
		{[]Condition{state(Read), subject("Strom")}, ""},
		{[]Condition{older("30")}, WeakOlder},
		{[]Condition{state(Read), older("30")}, WeakOlder},
		{[]Condition{older("30"), kind("invoice")}, WeakKind},
		{[]Condition{older("30"), subject("Strom")}, ""},
		{[]Condition{dated(DatedAhead)}, ""}, // no genuine mail in 39,684 has it
		{[]Condition{dated(DatedBack), state(Read)}, ""},
		{nil, ""},
	} {
		if got := Weak(c.conditions); got != c.want {
			t.Errorf("%+v: %q, want %q", c.conditions, got, c.want)
		}
	}
}

// What sender, recipients and subject alone can tell about a condition.
func TestIndexed(t *testing.T) {
	kinds, err := ParseKinds([]byte(testKinds))
	if err != nil {
		t.Fatal(err)
	}
	for when, want := range map[string]string{
		`{ "subject": "rechnung" }`:                                                        "yes",
		`{ "subject": "angebot" }`:                                                         "no",
		`{ "origin": "confirmed" }`:                                                        "open",
		`{ "datedBack": "7d" }`:                                                            "open",
		`{ "subject": "rechnung", "read": true }`:                                          "yes", // in the backup every mail counts as read
		`{ "subject": "rechnung", "read": false }`:                                         "no",
		`{ "subject": "angebot", "origin": "confirmed" }`:                                  "no",
		`{ "subject": "rechnung", "origin": "confirmed" }`:                                 "open",
		`{ "kind": "newsletter" }`:                                                         "open",
		`{ "kind": "invoice" }`:                                                            "open", // here one that is no newsletter
		`{ "not": { "kind": "newsletter" } }`:                                              "open",
		`{ "not": { "subject": "rechnung" } }`:                                             "no",
		`{ "any": [{ "subject": "rechnung" }, { "origin": "failed" }] }`:                   "yes",
		`{ "any": [{ "subject": "angebot" }, { "origin": "failed" }] }`:                    "open",
		`{ "atLeast": { "min": 2, "of": [{ "subject": "rechnung" }, { "from": "a@" }] } }`: "yes",
		`{ "atLeast": { "min": 2, "of": [{ "subject": "rechnung" }, { "from": "x@" }] } }`: "no",
		`{ "atLeast": { "min": 2, "of": [{ "subject": "rechnung" }, { "from": "x@" }, { "body": "abc" }] } }`: "open",
	} {
		rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+when+` }] }`), "x.json", testFolders, kinds...)
		if err != nil {
			t.Fatal(err)
		}
		may, sure := rs[0].When.Indexed(&Message{From: "A <a@b.example>", Subject: "Rechnung 1"})
		got := map[[2]bool]string{{true, true}: "yes", {true, false}: "open", {false, true}: "no"}[[2]bool{may, sure}]
		if got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
}

// For a set without kinds of its own the general ones apply, and one with its own does not get them.
func TestGeneralKinds(t *testing.T) {
	h := t.TempDir()
	set := ownSet("v1")
	byHand(t, set, h)
	s := Locate(h, repoRules, nil)
	if _, err := s.SaveOwn("", OwnRule{Folder: "dev", Conditions: []Condition{kind("parcel"), origin("confirmed")}}); err != nil {
		t.Fatal(err)
	}
	if got := idsIn(t, h); !strings.HasPrefix(got, "eigene:parcel") {
		t.Fatal(got)
	}
	set[KindsFile] = &fstest.MapFile{Data: Format(parse(t, testKinds))}
	byHand(t, set, h)
	if _, err := Locate(h, repoRules, nil).Load("konto"); err == nil || !strings.Contains(err.Error(), "parcel") {
		t.Errorf("an own rule names a kind that is gone: %v", err)
	}
}
