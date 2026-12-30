package rules

import (
	"os"
	"strings"
	"testing"
)

func TestLabel(t *testing.T) {
	t.Parallel()
	for when, want := range map[string]string{
		`{ "from": "rewe", "subject": ["ebon", "kassenzettel"] }`:                                               "Absender „rewe“ und Betreff „ebon“ oder „kassenzettel“",
		`{ "from": ["a.example", "b.example", "c.example", "/x\\d+/"] }`:                                        "Absender „a.example“, „b.example“ und 2 mehr",
		`{ "all": [{ "from": "a.example" }, { "any": [{ "subject": "eins" }, { "body": "zwei" }] }] }`:          "Absender „a.example“ und (Betreff „eins“ oder Text „zwei“)",
		`{ "all": [{ "from": "a.example" }, { "not": { "subject": "code" } }] }`:                                "Absender „a.example“", // an exception is not what it is called by
		`{ "from": "/^\"?hof@a\\.example/" }`:                                                                   "Absender „hof@a.example“",
		`{ "header": { "List-Unsubscribe": "/./" } }`:                                                           "Mail mit Abmeldelink",
		`{ "from": "/^\\[ \\d+ \\]/" }`:                                                                         "Wenn der Absender ein Suchmuster enthält",
		`{ "all": [{ "from": "a.example" }, { "to": "b.example" }, { "subject": "drei" }] }`:                    "Absender „a.example“ und Empfänger „b.example“ …",
		`{ "from": ["` + strings.Repeat("a", 50) + `", "` + strings.Repeat("b", 50) + `"], "subject": "drei" }`: "Absender „" + strings.Repeat("a", 50) + "“ und 1 mehr und Betreff „drei“",
	} {
		set := `{ "rules": [{ "id": "x", "folder": "dev", "when": ` + when + ` }] }`
		folders, err := Source{FS: os.DirFS("../../rules")}.Folders()
		if err != nil {
			t.Fatal(err)
		}
		rs, err := compileFile(mustParse(set), "common/x.json", folders, nil, nil, false)
		if err != nil {
			t.Errorf("%s: %v", when, err)
			continue
		}
		if got := rs[0].Label(); got != want {
			t.Errorf("%s\n got %s\nwant %s", when, got, want)
		}
	}
	for _, r := range must(Source{FS: os.DirFS("../../rules")}.LoadAll("")) {
		if l := r.Label(); l == "" || len([]rune(l)) > labelMax+2 || strings.Contains(l, r.ID) {
			t.Errorf("%s: %q", r.ID, l)
		}
	}
}

// Titles from before there were labels name the ID, and a run knows a deleted rule by nothing else: both are said in words.
func TestRuleNames(t *testing.T) {
	t.Parallel()
	h := newProbe(t)
	old := func(e RuleEdit, title string) {
		t.Helper()
		s := h.rules().Titled(func(string) string { return title })
		p, err := s.ApplyEdit(e, "")
		if err == nil && !p.Done {
			p, err = s.ApplyEdit(e, p.Token)
		}
		if err != nil || !p.Done {
			t.Fatal(p.Done, err)
		}
	}
	first := h.history().Versions[0].ID
	old(RuleEdit{At: probe, ID: "probe-plain", Do: SwitchOff}, "Regel ausgeschaltet: probe-plain")
	old(RuleEdit{At: probe, ID: "probe-plain", Do: SwitchOn}, "Rule switched on: probe-plain (Claude)")
	old(RuleEdit{At: probe, ID: "probe-gone", Do: DeleteRule}, "Entwurf: Ordner „probe-plain“ neu, Regel „probe-gone“ gelöscht, Regel „probe-tools“ und 2 weitere")
	old(RuleEdit{At: probe, ID: "probe-tools", Do: DeleteRule}, "Zurückgeholt: Stand vom 01.02.2026 10:00 (Regel gelöscht: probe-gone)")
	h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: DeleteRule})
	old(RuleEdit{At: probe, ID: "probe-bots", Do: SwitchOff}, "Regel ausgeschaltet: Unbekannt") // no rule: it stays

	want := strings.Join([]string{
		"Regel ausgeschaltet: Unbekannt",
		"Regel gelöscht: Absender „plain.example“",
		"Zurückgeholt: Stand vom 01.02.2026 10:00 (Regel gelöscht: Absender „gone.example“)",
		"Entwurf: Ordner „probe-plain“ neu, Regel gelöscht (Absender „gone.example“), Regel geändert (Absender „alpha.example“, „beta.example“ und 1 mehr) und 2 weitere",
		"Rule switched on: Absender „plain.example“ (Claude)",
		"Regel ausgeschaltet: Absender „plain.example“",
		firstTitle,
	}, " | ")
	for range 2 { // looked up, then remembered
		if got := h.titles(); got != want {
			t.Errorf("history:\n got %s\nwant %s", got, want)
		}
	}

	n := h.rules().Names([]string{"probe-bots", "probe-gone", "nobody"})
	if len(n) != 2 || n["probe-bots"] != (Named{Label: "Absender „bots.example“"}) || n["probe-gone"] != (Named{Label: "Absender „gone.example“", Gone: true}) {
		t.Errorf("%+v", n)
	}
	if err := h.rules().BringBack(first); err != nil {
		t.Fatal(err)
	}
	if n := h.rules().Names([]string{"probe-gone"}); n["probe-gone"].Gone {
		t.Error("it is back")
	}
}
