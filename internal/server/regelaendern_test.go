package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

// ask: a request that has to succeed, its answer in out.
func ask(t *testing.T, h http.Handler, method, path string, in, out any) {
	t.Helper()
	b := ""
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		b = string(raw)
	}
	w := do(h, method, path, b, true)
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil || w.Code != 200 {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
}

type regelVorschauAus struct {
	Rule     rules.RuleView
	Effect   *regelWirkung
	NoEffect string
}

// The page: of the supplied rules one is changed as text, one switched off and one deleted. Each time the preview says before what the dry run
// does afterwards, and the history takes all of it back.
func TestRegelnAendern(t *testing.T) {
	h, _ := backupServer(t)
	dir := t.TempDir()
	h.s.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	if _, err := rules.Create(dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	s := testPostfach(t)
	konto(t, h, s.Port)

	type alle struct {
		Rules    []regelZeile
		Editable bool
	}
	find := func(id string) *regelZeile {
		t.Helper()
		var a alle
		ask(t, h, "GET", "/api/regeln/alle", nil, &a)
		if !a.Editable {
			t.Error("not editable")
		}
		i := slices.IndexFunc(a.Rules, func(r regelZeile) bool { return r.ID == id })
		if i < 0 {
			return nil
		}
		return &a.Rules[i]
	}
	ziele := func() map[string]string { // rule -> folder, of the dry run
		t.Helper()
		out := map[string]string{}
		id, _ := probelauf(t, h)["dryRunId"].(string)
		h.s.mu.Lock()
		defer h.s.mu.Unlock()
		if h.s.dryRuns[id] == nil {
			return out // nothing to move
		}
		for _, p := range h.s.dryRuns[id].plans {
			for _, src := range p.Sources {
				for _, it := range src.Items {
					out[it.RuleID] = it.Dest
				}
			}
		}
		return out
	}
	preview := func(e rules.RuleEdit) regelVorschauAus {
		t.Helper()
		var v regelVorschauAus
		ask(t, h, "POST", "/api/regeln/aenderung/vorschau", e, &v)
		return v
	}
	apply := func(e rules.RuleEdit) {
		t.Helper()
		var r regelGeaendert
		ask(t, h, "POST", "/api/regeln/aenderung", e, &r)
		if r.Title == "" {
			if len(r.Cases) == 0 || r.Token == "" || r.Gone != (e.Do == rules.DeleteRule) {
				t.Fatalf("%+v", r)
			}
			ask(t, h, "POST", "/api/regeln/aenderung", struct {
				rules.RuleEdit
				Token string `json:"token"`
			}{e, r.Token}, &r)
		}
		if r.Title == "" {
			t.Fatalf("not carried out: %+v", r)
		}
	}

	const rewe = "bestellungen-rewe-kassenzettel"
	r := find(rewe)
	if r == nil || r.Origin != rules.Supplied || r.At != "common/50-bestellungen.json" {
		t.Fatalf("%+v", r)
	}
	off := rules.RuleEdit{At: r.At, ID: r.ID, Do: rules.SwitchOff}
	if v := preview(off); v.Effect != nil || !strings.Contains(v.NoEffect, "Suchindex") || v.Rule.ID != rewe {
		t.Errorf("without an index: %+v", v)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	before := ziele()
	if before[rewe] == "" {
		t.Fatalf("dry run: %v", before)
	}
	v := preview(off)
	if v.Effect == nil || v.Effect.Now != 1 || v.Effect.Then != 0 || len(v.Effect.Moves)+v.Effect.Same != 1 {
		t.Fatalf("off: %+v", v.Effect)
	}
	apply(off)
	if r := find(rewe); !r.Disabled || r.Origin != rules.Supplied {
		t.Errorf("off: %+v", r)
	}
	now := ziele()
	if now[rewe] != "" {
		t.Errorf("dry run with the rule off: %v", now)
	}
	if v.Effect.Same == 0 && v.Effect.Moves[0].To != "" && now[v.Effect.Moves[0].Rule] != v.Effect.Moves[0].To {
		t.Errorf("the preview said %+v, the dry run %v", v.Effect.Moves, now)
	}

	// as text: another folder, then a mistake
	var text struct{ Text, Lists string }
	const id = "bestellungen-epic"
	r = find(id)
	ask(t, h, "GET", "/api/regeln/text?"+url.Values{"at": {r.At}, "id": {id}}.Encode(), nil, &text)
	e := rules.RuleEdit{At: r.At, ID: id, Do: rules.SetText, Text: strings.Replace(text.Text, `"folder": "`+r.Folder+`"`, `"folder": "lesen"`, 1), Lists: text.Lists}
	if v := preview(e); v.Effect == nil || v.Effect.Now == 0 || len(v.Effect.Moves) != 1 || v.Effect.Moves[0].To != "Lesen" || v.Effect.Moves[0].Rule != id || len(v.Effect.Examples) == 0 {
		t.Errorf("as text: %+v", v.Effect)
	}
	apply(e)
	if now = ziele(); now[id] != "Lesen" || find(id).Origin != rules.SuppliedChanged {
		t.Errorf("as text: %v", now)
	}
	e.Text = strings.Replace(e.Text, `"when"`, `"wann"`, 1)
	if w := do(h, "POST", "/api/regeln/aenderung/vorschau", string(must(json.Marshal(e))), true); w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"text"`) || !strings.Contains(w.Body.String(), "wann") {
		t.Errorf("mistake: %d %s", w.Code, w.Body)
	}

	del := rules.RuleEdit{At: r.At, ID: id, Do: rules.DeleteRule}
	if v := preview(del); v.Rule.ID != id || v.Effect == nil || v.Effect.Then != 0 {
		t.Errorf("delete: %+v", v.Effect)
	}
	apply(del)
	if find(id) != nil || ziele()[id] != "" {
		t.Error("still there")
	}
	if w := do(h, "POST", "/api/regeln/aenderung", string(must(json.Marshal(del))), true); w.Code != 404 {
		t.Errorf("twice: %d %s", w.Code, w.Body)
	}

	// the history
	o := h.ordner(t)
	if len(o.Versions) != 4 {
		t.Fatalf("versions: %+v", o.Versions)
	}
	var c versionInhalt
	ask(t, h, "GET", "/api/regeln/versionen/"+o.Versions[1].ID, nil, &c)
	if len(c.Changes) == 0 || !slices.ContainsFunc(c.Changes, func(x versionStueck) bool {
		return x.Thing == rules.ThingRule && x.What == "geändert" && x.Name == id && x.To == "Lesen" && len(x.Sentence) > 0 && len(x.Lines) >= 2
	}) {
		t.Errorf("what changed: %+v", c)
	}
	ask(t, h, "GET", "/api/regeln/versionen/"+o.Versions[3].ID, nil, &c)
	if !c.First || c.Rules < 50 {
		t.Errorf("the first: %+v", c)
	}
	if w := do(h, "POST", "/api/regeln/versionen/"+o.Versions[3].ID+"/zurueckholen", "", true); w.Code != 200 {
		t.Fatalf("back: %d %s", w.Code, w.Body)
	}
	if now = ziele(); len(now) != len(before) || now[rewe] != before[rewe] || now[id] != before[id] {
		t.Errorf("after going back: %v, before %v", now, before)
	}
}

func must[T any](x T, err error) T {
	if err != nil {
		panic(err)
	}
	return x
}

func TestZielordner(t *testing.T) {
	dir := t.TempDir()
	h := New(Config{Port: 4780, Token: token, Home: dir,
		Rules: func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) },
		CreateRules: func(first bool) error {
			_, err := rules.CreateFor(first, dir, mailtools.Rules, mailtools.UI)
			return err
		}})
	type liste struct {
		Folders  []zielOrdner
		Groups   []zielGruppe
		Editable bool
	}
	var l liste
	ask(t, h, "GET", "/api/regeln/zielordner", nil, &l)
	if len(l.Folders) < 5 || len(l.Groups) != 5 || !l.Editable || l.Folders[0].Rules == 0 || l.Folders[0].Name != "Lesen" {
		t.Fatalf("%+v", l)
	}
	var r regelGeaendert
	ask(t, h, "POST", "/api/regeln/zielordner", rules.FolderEdit{Do: rules.NewFolder, Name: "Verein", Icon: "buch", Color: "rot", Group: "newsletter"}, &r)
	if r.Title != "Neuer Ordner: Verein" || r.Key != "verein" {
		t.Errorf("%+v", r)
	}
	for in, field := range map[string]string{
		`{"do":"new","name":"a:b","icon":"buch","color":"rot","group":"geld"}`:        "name",
		`{"do":"new","name":"Papierkorb","icon":"buch","color":"rot","group":"geld"}`: "name",
		`{"do":"new","name":"Neu","icon":"buch","color":"rot"}`:                       "group",
	} {
		if w := do(h, "POST", "/api/regeln/zielordner", in, true); w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"`+field+`"`) {
			t.Errorf("%s: %d %s", in, w.Code, w.Body)
		}
	}
	r = regelGeaendert{}
	ask(t, h, "POST", "/api/regeln/zielordner", rules.FolderEdit{Do: rules.DeleteFolder, Key: "geld"}, &r)
	if r.Title != "" || !r.Gone || len(r.Cases) == 0 || r.Token == "" {
		t.Errorf("%+v", r)
	}
}
