package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/oldrules"
)

// vomDezember: an installation from the end of December 2026. The user has changed one rule since, deleted another and switched off a third.
func vomDezember(t *testing.T) entwurfTest {
	t.Helper()
	old, err := oldrules.Open(filepath.Join("..", ".."), mailtools.Rules)
	if err != nil {
		t.Fatal(err)
	}
	e := mitRegelnVon(t, old)
	at := "common/40-konten-dienste.json"
	text, err := e.h.s.Rules().Text(at, "konten-linkedin")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []rules.RuleEdit{
		{At: at, ID: "konten-linkedin", Do: rules.SetText, Text: strings.Replace(text.Text, `"folder": "konten"`, `"folder": "lesen"`, 1)},
		{At: "common/97-werbung-betreff.json", ID: "werbung-betreff-aktion", Do: rules.SwitchOff},
		{At: "common/30-dev.json", ID: "dev-tools", Do: rules.DeleteRule},
	} {
		p, err := e.h.s.Rules().ApplyEdit(x, "")
		if err == nil && !p.Done {
			_, err = e.h.s.Rules().ApplyEdit(x, p.Token)
		}
		if err != nil {
			t.Fatalf("%s: %v", x.ID, err)
		}
	}
	return e
}

func (e entwurfTest) hinweis() *regelNeuigkeit {
	e.Helper()
	return hol[regelOrdnerAus](e.T, e.h, "GET", "/api/regeln/ordner", "", 200).Supplied
}

func (e entwurfTest) wahl(x entwurfAus, id string) entwurfWahl {
	e.Helper()
	if x.Supplied == nil {
		e.Fatal("the draft has no supplied rules")
	}
	i := slices.IndexFunc(x.Supplied.Offers, func(o entwurfWahl) bool { return o.ID == id })
	if i < 0 {
		e.Fatalf("%s: %+v", id, x.Supplied.Offers)
	}
	return x.Supplied.Offers[i]
}

// The hint, hiding it, the draft with its choices, and taking over, after which the hint is gone.
func TestNeueRegeln(t *testing.T) {
	e := vomDezember(t)
	n := e.hinweis()
	if n == nil || n.New == 0 || n.Better == 0 || n.State != "" {
		t.Fatalf("%+v", n)
	}
	hol[map[string]bool](t, e.h, "POST", "/api/regeln/neue/ausblenden", "", 200)
	if x := e.hinweis(); x != nil {
		t.Errorf("hidden: %+v", x)
	}
	// hidden for another improvement than the one there is
	os.WriteFile(e.h.s.NeueRegelnFile, []byte(`{ "rules": { "dev-tools": "older" } }`), 0o644)
	if x := e.hinweis(); x == nil || *x != *n {
		t.Errorf("not back: %+v", x)
	}

	// another draft is in the way
	hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	if x := e.hinweis(); x == nil || x.State != neuEntwurf {
		t.Errorf("with another draft: %+v", x)
	}
	hol[any](t, e.h, "DELETE", "/api/entwurf", "", 200)

	x := hol[entwurfAus](t, e.h, "POST", "/api/entwurf", `{"newer":true}`, 200)
	if x.Supplied == nil || !x.Supplied.Newer || len(x.Problems) != 0 {
		t.Fatalf("%+v", x.Problems)
	}
	if h := e.hinweis(); h == nil || h.State != neuImEntwurf {
		t.Errorf("with this draft: %+v", h)
	}
	linkedin, dev := "Regel|konten-linkedin", "Regel|dev-tools"
	if w := e.wahl(x, linkedin); w.Taken || w.Deleted || w.Mine == nil || w.New == nil || w.Mine.Folder != "Lesen" || w.New.Folder != "Benachrichtigungen" {
		t.Errorf("%+v", w)
	}
	if w := e.wahl(x, dev); w.Taken || !w.Deleted || w.Mine != nil || w.New == nil || w.New.Note != "" {
		t.Errorf("%+v", w)
	}
	x = e.aendere(`{"do":"supplied","id":"` + dev + `","on":true}`)
	if !e.wahl(x, dev).Taken || e.wahl(x, linkedin).Taken {
		t.Errorf("%+v", x.Supplied.Offers)
	}
	x = e.aendere(`{"do":"supplied","id":"` + linkedin + `","on":true}`)
	x = e.aendere(`{"do":"supplied","id":"` + linkedin + `","on":false}`)
	if e.wahl(x, linkedin).Taken {
		t.Error("theirs is not back")
	}
	if w := do(e.h, "POST", "/api/entwurf/aendern", `{"do":"supplied","id":"Regel|gibt-es-nicht","on":true}`, true); w.Code != 400 {
		t.Errorf("an offer that is none: %d", w.Code)
	}

	// the notes of supplied rules are no reasons for the user
	p := e.probelauf()
	for _, z := range p.Targets {
		for _, r := range z.Rules {
			if r.Note != "" {
				t.Errorf("%s: %s", r.ID, r.Note)
			}
		}
	}
	x = e.stand()
	hol[map[string]any](t, e.h, "POST", "/api/entwurf/uebernehmen", `{"token":"`+x.Token+`"}`, 200)
	if h := e.hinweis(); h != nil {
		t.Errorf("after taking over: %+v", h)
	}
	rs, err := e.h.s.Rules().Every()
	if err != nil {
		t.Fatal(err)
	}
	what := map[string]string{}
	for _, r := range rs {
		what[r.ID] = r.Folder
		if r.Disabled {
			what[r.ID] = "off"
		}
	}
	if what["dev-tools"] == "" || what["konten-linkedin"] != "lesen" || what["werbung-betreff-aktion"] != "off" {
		t.Errorf("%q %q %q", what["dev-tools"], what["konten-linkedin"], what["werbung-betreff-aktion"])
	}
}
