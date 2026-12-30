package rules

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func domain(d string) Condition { return Condition{Field: FieldDomain, Value: d} }

// ownFile writes a file of own rules with this condition.
func ownFile(t *testing.T, s Source, when string) []byte {
	t.Helper()
	text := []byte(`{ "rules": [{ "id": "eigene:x", "folder": "geld", "note": "why", "when": ` + when + ` }] }`)
	if err := os.WriteFile(s.Own, text, 0o644); err != nil {
		t.Fatal(err)
	}
	return text
}

// A domain is written as the guide and the assistant write it, and matches it with its subdomains and nothing else.
func TestDomain(t *testing.T) {
	s := ownSource(t)
	r := save(t, s, "", list(domain(" @mein-hof.example "), subject("Kurs")))
	if v := View([]*Rule{r})[0]; v.When != `{"from":"/@([^>]*\\.)?mein-hof\\.example>/i","subject":"Kurs"}` {
		t.Errorf("written: %s", v.When)
	}
	if r.ID != "eigene:mein-hof-example" || r.about() != "mein-hof.example" {
		t.Errorf("called %s, %s", r.ID, r.about())
	}
	if got := words(r.Sentence()); got != "Wenn die Domain des Absenders „mein-hof.example“ ist und der Betreff „Kurs“ enthält" {
		t.Errorf("sentence: %s", got)
	}
	for from, want := range map[string]bool{
		"Hof <kurse@mein-hof.example>":            true,
		"Hof <kurse@News.Mein-Hof.example>":       true,
		SenderText("kurse@mein-hof.example"):      true,
		"Hof <kurse@dein.mein-hof.example.other>": false,
		"Hof <kurse@allmein-hof.example>":         false,
		"Hof <kurse@mein-hofxexample>":            false,
		"mein-hof.example <kurse@other.example>":  false,
	} {
		if r.When.Matches(&Message{From: from, Subject: "Kurs"}) != want {
			t.Errorf("%s: not %v", from, want)
		}
	}

	// Beside another condition on the sender both hold
	r = save(t, s, "", list(domain("hof.example"), Condition{Field: "from", Value: "Anna"}))
	if v := View([]*Rule{r})[0]; v.When != `{"all":[{"from":"/@([^>]*\\.)?hof\\.example>/i"},{"from":"Anna"}]}` || fmt.Sprint(r.Simple()) != "[{domain hof.example false} {from Anna false}]" {
		t.Errorf("two on the sender: %s %v", v.When, r.Simple())
	}
	if _, err := s.SaveOwn("", list(Condition{Field: "from", Value: "Anna"}, domain("Hof.example"))); err == nil {
		t.Error("the same rule twice")
	}
}

func TestDomainInput(t *testing.T) {
	s := ownSource(t)
	for _, d := range []string{"", "hof", "kurse@hof.example", "https://hof.example/", "hof.example>", "hof .example", "*.hof.example", "hof..example", ".hof.example", "(a|b).example",
		strings.Repeat("a", 200) + ".example"} {
		var ie *InputError
		if _, err := s.SaveOwn("", list(domain(d))); !errors.As(err, &ie) || ie.Field != "conditions.0" {
			t.Errorf("%q: %v", d, err)
		}
	}
	if _, err := s.SaveOwn("", list(Condition{Field: FieldDomain, Value: "hof.example", Not: true})); err == nil {
		t.Error("„nicht“ is for kinds only")
	}
	save(t, s, "", list(domain("töpferhof.example")))
}

// A rule that is there already opens in the dialog, and saved unchanged its condition stays as it was. That goes for both ways to save.
func TestDomainRecognised(t *testing.T) {
	for _, c := range []struct{ when, want string }{
		{`{"from":"/@([^>]*\\.)?hof\\.example>/i"}`, "[{domain hof.example false}]"},
		{`{"from":"/@([^>]*\\.)?Mein-Hof\\.co\\.example>/i","subject":"kurs"}`, "[{domain Mein-Hof.co.example false} {subject kurs false}]"},
		{`{"all":[{"from":"/@([^>]*\\.)?hof\\.example>/i"},{"from":"anna"}]}`, "[{domain hof.example false} {from anna false}]"},
	} {
		s := ownSource(t)
		ownFile(t, s, c.when)
		rs, err := s.AllOwn()
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(rs[0].Simple()); got != c.want {
			t.Errorf("%s: %s", c.when, got)
			continue
		}
		same := OwnRule{Folder: "geld", Conditions: rs[0].Simple()}
		p, err := s.PlanOwn("eigene:x", same)
		if err != nil || string(p.Before) == "" || !strings.Contains(string(p.After), c.when) {
			t.Errorf("own rule: %v\n%s\n%s", err, p.Before, p.After)
		}
		d, err := s.DraftEdit(RuleEdit{At: OwnFileName, ID: "eigene:x", Do: SetSimple, Rule: same})
		if err != nil {
			t.Fatal(err)
		}
		if rs, err = d.Rules.AllOwn(); err != nil || View(rs)[0].When != c.when {
			t.Errorf("rule in a file: %v %+v", err, rs)
		}
	}
}

// Any other expression says something else, or says it otherwise: it stays text.
func TestDomainOtherwise(t *testing.T) {
	for _, when := range []string{
		`{ "from": "/@([^>]*\\.)?hof\\.example>/" }`,
		`{ "from": "/@([^>]*\\.)?hof\\.example>/im" }`,
		`{ "from": "/@([^>]*\\.)?hof\\.example/i" }`,
		`{ "from": "/@([^>]*\\.)?hof.example>/i" }`,
		`{ "from": "/@([^>]*\\.)?mein\\-hof\\.example>/i" }`,
		`{ "from": "/@([^>]*\\.)?(hof|gut)\\.example>/i" }`,
		`{ "from": "/@([^>]*\\.)?hof\\.\\w+>/i" }`,
		`{ "from": "/@([^>]*\\.)?example>/i" }`,
		`{ "from": "/@hof\\.example>/i" }`,
		`{ "from": "/@[^>]*hof\\.example>/i" }`,
		`{ "from": ["/@([^>]*\\.)?hof\\.example>/i"] }`,
		`{ "to": "/@([^>]*\\.)?hof\\.example>/i" }`,
		`{ "not": { "from": "/@([^>]*\\.)?hof\\.example>/i" } }`,
	} {
		s := ownSource(t)
		ownFile(t, s, when)
		if rs, err := s.AllOwn(); err != nil || rs[0].Simple() != nil {
			t.Errorf("%s: %v %v", when, rs[0].Simple(), err)
		}
	}
}
