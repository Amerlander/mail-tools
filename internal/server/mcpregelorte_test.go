package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mail-tools/internal/assistant"
	"mail-tools/internal/assistant/standin"
)

// Rules for a folder, made by agents and by the assistant.

// gefragt calls a tool that asks, and approves it: what the page showed and what the agent got.
func (f *agentTest) gefragt(cs *mcp.ClientSession, tool string, args map[string]any) (inhalt, out map[string]any) {
	f.Helper()
	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, tool, args) }()
	_, inhalt = f.frei("once")
	a := <-ch
	if a.fehler {
		f.Fatalf("%s: %s", tool, a.text)
	}
	return inhalt, jsonOf(f.T, stringBytes(a.text))
}

// An agent makes a chain; it applies once it was approved. The page says how many mails lie in the folder, and they stay there unless it was asked otherwise.
func TestAgentKette(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	dev, lesen := rulesName(t, f.h, "dev"), rulesName(t, f.h, "lesen")
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"always","sort":"off"}`)
	cs := f.sitzung(token)

	if l := f.ok(cs, "list_rules", nil); l["rule_folders_note"] == nil {
		t.Errorf("nobody has asked the server for its folders yet: %v", l)
	}
	f.ok(cs, "dry_run", nil)
	l := f.ok(cs, "list_rules", nil)
	orte := fmt.Sprint(l["rule_folders"])
	if !strings.Contains(orte, "Kunden") || strings.Contains(orte, "Spam") || strings.Contains(orte, "Papierkorb") || strings.Contains(orte, f.privat) || l["rule_folders_note"] != nil {
		t.Errorf("folders for rules: %s", orte)
	}

	alles := map[string]any{"account": f.info, "conditions": []map[string]any{{"field": "sender_domain", "is": "muster.example"}}, "target_folder": dev}
	inhalt, _ := f.gefragt(cs, "create_rule", alles)
	if inhalt["ort"] != nil {
		t.Errorf("a rule for the inbox names a folder: %v", inhalt["ort"])
	}
	// The target of the first rule can be named before its first mail creates it
	weiter := map[string]any{"account": f.info, "applies_in": dev, "conditions": bedingung("subject", "Rechnung"), "target_folder": lesen}
	inhalt, _ = f.gefragt(cs, "create_rule", weiter)
	if o, _ := inhalt["ort"].(map[string]any); o["name"] != dev || o["mails"] != 0.0 {
		t.Errorf("the folder on the page: %v", inhalt["ort"])
	}
	p := f.ok(cs, "preview_rule", map[string]any{"account": f.info, "applies_in": "Kunden", "conditions": bedingung("subject", "Kuchen")})
	if p["mails_it_catches"] != 1.0 || p["applies_in"] != "Kunden" { // the one in the folder, not those in the inbox
		t.Errorf("preview: %v", p)
	}
	inhalt, out := f.gefragt(cs, "create_rule", map[string]any{"account": f.info, "applies_in": "kunden", "conditions": bedingung("subject", "Rechnung"), "target_folder": lesen})
	if o, _ := inhalt["ort"].(map[string]any); o["name"] != "Kunden" || o["mails"] != 1.0 || o["for"] != ortNeue || o["backup"] != nil {
		t.Errorf("the folder on the page: %v", inhalt["ort"])
	}
	r := out["rule"].(map[string]any)
	if r["applies_in"] != "Kunden" || !strings.Contains(out["note"].(string), "stay") {
		t.Errorf("the rule: %v", out)
	}
	id := r["id"].(string)

	f.infoIMAP.Add(t, "INBOX", mailRaw(11, "Muster GmbH <buero@muster.example>", "Rechnung 7"))
	f.infoIMAP.Add(t, "INBOX", mailRaw(12, "Muster GmbH <buero@muster.example>", "Neue Maße"))
	_, mails, _ := wege(t, f.h)
	for _, want := range []string{"Neue Maße: " + dev, "Rechnung 7: INBOX > " + dev + " > " + lesen} {
		if !slices.Contains(mails, want) {
			t.Errorf("not %q: %q", want, mails)
		}
	}
	d := f.ok(cs, "dry_run", nil)
	if m := fmt.Sprint(f.ok(cs, "dry_run_mails", map[string]any{"dry_run_id": d["dry_run_id"], "folder": lesen})); !strings.Contains(m, "way:[INBOX "+dev+"]") {
		t.Errorf("the way for the agent: %s", m)
	}

	// From now on for all mails there, also the one that was there before
	inhalt, out = f.gefragt(cs, "change_rule", map[string]any{"id": id, "all_mails": true, "also_mails_already_there": true})
	if o, _ := inhalt["ort"].(map[string]any); o["mails"] != 1.0 || o["for"] != ortAlle {
		t.Errorf("the folder on the page: %v", inhalt["ort"])
	}
	if r := out["rule"].(map[string]any); r["all_mails"] != true || r["conditions"] != nil {
		t.Errorf("for all mails: %v", r)
	}
	if _, mails, _ := wege(t, f.h); !slices.Contains(mails, "Angebot Kuchen: Kunden > "+lesen) {
		t.Errorf("the mail that was there stays: %q", mails)
	}
	if l := f.ok(cs, "list_rules", map[string]any{"contains": "kunden"}); l["total"] != 1.0 {
		t.Errorf("rules: %v", l)
	}

	// Back to the inbox
	inhalt, out = f.gefragt(cs, "change_rule", map[string]any{"id": id, "applies_in_inbox": true, "conditions": bedingung("subject", "Rechnung")})
	if r := out["rule"].(map[string]any); inhalt["ort"] != nil || r["applies_in"] != nil {
		t.Errorf("in the inbox: %v %v", inhalt["ort"], r)
	}
}

// What the dialog refuses is refused to agents as well, before anybody is asked.
func TestAgentOrtGrenzen(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"always","sort":"off"}`)
	cs := f.sitzung(token)
	f.ok(cs, "dry_run", nil) // now the folders are known
	mit := func(more map[string]any) map[string]any {
		m := map[string]any{"account": f.info, "applies_in": "Kunden", "conditions": bedingung("subject", "Kuchen"), "target_folder": "5 Lesen"}
		for k, v := range more {
			if m[k] = v; v == nil {
				delete(m, k)
			}
		}
		return m
	}
	for name, args := range map[string]map[string]any{
		"spam":               mit(map[string]any{"applies_in": "Spam"}),
		"trash":              mit(map[string]any{"applies_in": "Papierkorb"}),
		"unconfirmed":        mit(map[string]any{"applies_in": "Unbestätigt"}),
		"unknown":            mit(map[string]any{"applies_in": "Gibt es nicht"}),
		"only suggest":       mit(map[string]any{"suggest_only": true}),
		"to the inbox":       mit(map[string]any{"target_folder": "Posteingang"}),
		"nothing asked":      mit(map[string]any{"conditions": nil}),
		"both":               mit(map[string]any{"all_mails": true}),
		"all of the inbox":   mit(map[string]any{"applies_in": nil, "conditions": nil, "all_mails": true}),
		"there, but where":   mit(map[string]any{"applies_in": nil, "also_mails_already_there": true}),
		"weak in the inbox":  mit(map[string]any{"applies_in": nil, "conditions": []map[string]any{{"field": "kind", "is": "invoice"}}}),
		"of another account": mit(map[string]any{"account": f.privat}),
	} {
		if a := rufe(cs, "create_rule", args); !a.fehler || strings.Contains(a.text, "not approved") || strings.Contains(a.text, "GEHEIM") {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if len(f.anfragen()) != 0 {
		t.Fatal("asked for what cannot be done")
	}
}

// The assistant suggests a chain for a sentence, and a mail that comes in afterwards goes all its way.
func TestAssistentKette(t *testing.T) {
	a := mitAssistent(t, &standin.Program{})
	a.info.Add(t, "INBOX", setupMail(120, neu, "Töpferhof <kurse@hof.example>", "Rechnung 2026-17"))
	hol[assistentAus](t, a.h, "POST", "/api/assistent",
		`{"text":"Alles von Töpferhof in einen Ordner, die Rechnungen davon weiter.","accounts":["info","privat"],"texts":false}`, 200)
	g := a.ende()
	if g.State != gesprFertig || g.Problem != nil {
		t.Fatalf("end: %+v %+v", g, g.Problem)
	}
	x := a.entwurfTest.stand()
	if !x.Open || len(x.Problems) != 0 || len(x.Cases) != 0 {
		t.Fatalf("draft: %+v", x)
	}
	hol[any](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, x.Token), 200)
	_, mails, _ := wege(t, a.h)
	for _, want := range []string{"Rechnung 2026-17: INBOX > Töpferhof > " + rulesName(t, a.h, "rechnungen"), "Neue Glasuren sind da: Töpferhof"} {
		if !slices.Contains(mails, want) {
			t.Errorf("not %q: %q", want, mails)
		}
	}
}

// check_draft names what is wrong with the folder of a rule, dry_run the way of a chain. Once taken over, the rule is for what comes in from then on.
func TestAssistentOrte(t *testing.T) {
	a := mitAssistent(t, nil)
	a.konfig.OrdnerFile = filepath.Join(a.dir, "folders.json")
	a.info.Create(t, "Ablage")
	a.info.Add(t, "Ablage", setupMail(130, neu, "Druckerei <post@druckerei.example>", "Alte Rechnung"))
	g := a.mit(`"info"`, false, func(w *werkzeuge, job assistant.Job) {
		w.ruf("folders", map[string]any{})
		schreibe := func(list ...map[string]any) {
			b, _ := json.Marshal(map[string]any{"rules": list})
			if err := os.WriteFile(filepath.Join(job.Dir, "common", "85-test.json"), b, 0o644); err != nil {
				t.Error(err)
			}
		}
		regel := func(id, folder, in string, when map[string]any) map[string]any {
			r := map[string]any{"id": id, "folder": folder, "when": when}
			if in != "" {
				r["sources"] = []string{in}
			}
			return r
		}
		alle := map[string]any{}
		for _, x := range [][2]string{{"Spam", "lesen"}, {"Papierkorb", "lesen"}, {"Unbestätigt", "lesen"}, {"Gibt es nicht", "lesen"}, {rulesName(t, a.h, "lesen"), "lesen"}, {"Ablage", "posteingang"}} {
			schreibe(regel("dort", x[1], x[0], alle))
			if text, ok := w.ruf("check_draft", map[string]any{}); !ok || !strings.Contains(text, "does not work yet") {
				t.Errorf("%s to %s: %s", x[0], x[1], text)
			}
		}
		schreibe(regel("hof", "dev", "", map[string]any{"from": `/@([^>]*\.)?hof\.example>/i`}), regel("hof-weiter", "lesen", strings.ReplaceAll(rulesName(t, a.h, "dev"), " / ", "/"), map[string]any{"subject": "Glasuren"}),
			regel("ablage", "lesen", "Ablage", alle))
		if text, ok := w.ruf("check_draft", map[string]any{}); !ok || !strings.Contains(text, "The draft passes") {
			t.Errorf("check: %s", text)
		}
		text, ok := w.ruf("dry_run", map[string]any{})
		if !ok || !strings.Contains(text, "rule hof → "+rulesName(t, a.h, "dev")+", then rule hof-weiter → "+rulesName(t, a.h, "lesen")) || strings.Contains(text, "Alte Rechnung") {
			t.Errorf("dry run: %s", text)
		}
		if text, _ := w.ruf("dry_run_mails", map[string]any{"rule": "hof"}); !strings.Contains(text, "3 mails") || !strings.Contains(text, "by rule hof-weiter on to") {
			t.Errorf("mails of the first rule: %s", text)
		}
	})
	if g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
	hol[any](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, a.entwurfTest.stand().Token), 200)
	a.info.Add(t, "Ablage", setupMail(131, neu, "Druckerei <post@druckerei.example>", "Neue Rechnung")) // before the first run
	_, mails, _ := wege(t, a.h)
	if n := slices.IndexFunc(mails, func(m string) bool { return strings.HasPrefix(m, "Neue Rechnung: Ablage") }); n < 0 || strings.Contains(strings.Join(mails, "\n"), "Alte Rechnung") {
		t.Errorf("after taking over: %q", mails)
	}
	// What the assistant tells the user: the tick in the dialog brings in those that were there
	hol[regelGeaendert](t, a.h, "POST", "/api/regeln/aenderung", `{"at":"common/85-test.json","id":"ablage","do":"change","all":true,"rule":{"folder":"lesen","in":"Ablage","conditions":[]}}`, 200)
	if _, mails, _ := wege(t, a.h); !strings.Contains(strings.Join(mails, "\n"), "Alte Rechnung") {
		t.Errorf("with the tick: %q", mails)
	}
}
