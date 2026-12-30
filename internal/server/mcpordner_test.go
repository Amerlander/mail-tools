package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

// Agents make a target folder together with the rule that needs it.

// mitRegelordner: an agent that is asked every time, in an installation whose rules have a folder of their own.
func mitRegelordner(t *testing.T) (*agentTest, *mcp.ClientSession) {
	t.Helper()
	f := agentServer(t)
	dir := t.TempDir()
	if _, err := rules.Create(dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	f.h.s.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"always","sort":"off"}`)
	return f, f.sitzung(token)
}

func (f *agentTest) ordnerDa(name string) bool {
	f.Helper()
	names, _, err := f.h.s.zielOrdner()
	if err != nil {
		f.Fatal(err)
	}
	return slices.Contains(names, name)
}

func (f *agentTest) eigene() int {
	f.Helper()
	l, err := f.h.s.Rules().AllOwn()
	if err != nil {
		f.Fatal(err)
	}
	return len(l)
}

func (f *agentTest) nimmZurueck(e map[string]any, code int) {
	f.Helper()
	if w := do(f.h, "POST", "/api/agenten/protokoll/"+e["id"].(string)+"/zurueck", "", true); w.Code != code {
		f.Fatalf("taken back: %d %s", w.Code, w.Body)
	}
}

// musterRegel: everything from a customer into a folder that is not there yet.
func (f *agentTest) musterRegel() map[string]any {
	return map[string]any{"account": f.info, "conditions": []map[string]any{{"field": "sender_domain", "is": "muster.example"}},
		"new_target_folder": map[string]any{"name": "Kunden/Muster", "rule_group": "bestellungen"}}
}

// A folder and two rules as a chain: the folder comes with the first of them and one approval, and goes with it as long as no other rule needs it.
func TestAgentNeuerOrdner(t *testing.T) {
	f, cs := mitRegelordner(t)
	const ordner = "Kunden / Muster"
	if l := f.ok(cs, "list_rules", nil); !strings.Contains(fmt.Sprint(l["rule_groups"]), "bestellungen") {
		t.Errorf("groups: %v", l["rule_groups"])
	}

	// Refused: nothing of it is there
	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, "create_rule", f.musterRegel()) }()
	f.frei("deny")
	if a := <-ch; !a.fehler || f.ordnerDa(ordner) || f.eigene() != 0 {
		t.Fatalf("refused: %+v", a)
	}

	go func() { ch <- rufe(cs, "create_rule", f.musterRegel()) }()
	q, inhalt := f.frei("once")
	if a := <-ch; a.fehler || !strings.Contains(a.text, ordner) {
		t.Fatalf("made: %+v", a)
	}
	if q["title"] != "Neue Regel mit neuem Ordner speichern?" {
		t.Errorf("title: %v", q["title"])
	}
	if o, _ := inhalt["ordner"].(map[string]any); o["name"] != ordner || o["group"] != "Bestellungen und Rechnungen" || o["icon"] != "ordner" {
		t.Errorf("the folder on the page: %v", inhalt["ordner"])
	}
	if n := inhalt["nachher"].(map[string]any); n["folderPath"] != ordner {
		t.Errorf("the rule on the page: %v", n)
	}
	if !f.ordnerDa(ordner) || f.eigene() != 1 {
		t.Fatal("folder or rule is missing")
	}

	rechnungen := rulesName(t, f.h, "rechnungen")
	inhalt, _ = f.gefragt(cs, "create_rule", map[string]any{"account": f.info, "applies_in": ordner, "conditions": bedingung("subject", "Rechnung"), "target_folder": rechnungen})
	if inhalt["ordner"] != nil {
		t.Errorf("a rule without a new folder shows one: %v", inhalt["ordner"])
	}
	f.infoIMAP.Add(t, "INBOX", mailRaw(11, "Muster GmbH <buero@muster.example>", "Rechnung 7"))
	f.infoIMAP.Add(t, "INBOX", mailRaw(12, "Muster GmbH <buero@muster.example>", "Neue Maße"))
	_, mails, _ := wege(t, f.h)
	for _, want := range []string{"Neue Maße: " + ordner, "Rechnung 7: INBOX > " + ordner + " > " + rechnungen} {
		if !slices.Contains(mails, want) {
			t.Errorf("not %q: %q", want, mails)
		}
	}

	// The log: the first rule can go, its folder only once the second one is gone too
	l := f.aenderungen()
	kette, erste := l[0], l[1]
	if !strings.HasSuffix(erste["what"].(string), ", neuer Ordner") || erste["zurueck"] != zurueckLoeschen || erste["ordner"] != ordnerBleibt || kette["ordner"] != nil {
		t.Errorf("log: %v\n%v", erste, kette)
	}
	f.nimmZurueck(erste, 200)
	if f.eigene() != 1 || !f.ordnerDa(ordner) {
		t.Fatal("the folder went although a rule applies in it")
	}
	if e := f.aenderungen()[1]; e["zurueck"] != nil || e["stand"] != standGeloescht {
		t.Errorf("without its rule: %v", e)
	}
	f.nimmZurueck(kette, 200)
	erste = f.aenderungen()[1]
	if erste["zurueck"] != zurueckOrdner || erste["ordner"] != ordnerGeht {
		t.Errorf("nobody needs the folder any more: %v", erste)
	}
	f.nimmZurueck(erste, 200)
	if e := f.aenderungen()[1]; f.ordnerDa(ordner) || e["zurueck"] != nil {
		t.Errorf("the folder is still there: %v", e)
	}

	// Without a second rule both go at once
	f.gefragt(cs, "create_rule", f.musterRegel())
	if e := f.aenderungen()[0]; e["zurueck"] != zurueckLoeschen || e["ordner"] != ordnerGeht {
		t.Errorf("log: %v", e)
	}
	f.nimmZurueck(f.aenderungen()[0], 200)
	if f.ordnerDa(ordner) || f.eigene() != 0 {
		t.Error("something of it is left")
	}
}

// A rule can also change to a folder that comes with the change. If the folder comes from elsewhere meanwhile, the agent has to ask anew.
func TestAgentAendertInNeuenOrdner(t *testing.T) {
	f, cs := mitRegelordner(t)
	lesen := rulesName(t, f.h, "lesen")
	_, out := f.gefragt(cs, "create_rule", map[string]any{"account": f.info, "conditions": bedingung("subject", "Kuchen"), "target_folder": lesen})
	id := out["rule"].(map[string]any)["id"].(string)
	args := map[string]any{"id": id, "new_target_folder": map[string]any{"name": "Feste", "rule_group": "Newsletter"}}

	inhalt, out := f.gefragt(cs, "change_rule", args)
	if o, _ := inhalt["ordner"].(map[string]any); o["name"] != "Feste" || out["rule"].(map[string]any)["target_folder"] != "Feste" {
		t.Errorf("%v %v", inhalt["ordner"], out)
	}
	e := f.aenderungen()[0]
	if e["zurueck"] != zurueckFassung || e["ordner"] != ordnerGeht {
		t.Errorf("log: %v", e)
	}
	f.nimmZurueck(e, 200)
	if r, _ := f.h.s.Rules().AllOwn(); f.ordnerDa("Feste") || r[0].Folder != "lesen" {
		t.Errorf("taken back: %+v", r)
	}

	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, "change_rule", args) }()
	q := f.anfrage()
	ask(t, f.h, "POST", "/api/regeln/zielordner", rules.FolderEdit{Do: rules.NewFolder, Name: "Feste", Icon: "buch", Color: "rot", Group: "newsletter"}, &regelGeaendert{})
	if w := do(f.h, "GET", "/api/anfragen/"+q["id"].(string)+"/inhalt", "", true); w.Code != 410 || !strings.Contains(w.Body.String(), "Feste") {
		t.Errorf("the page: %d %s", w.Code, w.Body)
	}
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "target_folder") {
		t.Errorf("the agent: %+v", a)
	}
}

// What cannot be a new folder is refused before anybody is asked.
func TestAgentNeuerOrdnerGrenzen(t *testing.T) {
	f, cs := mitRegelordner(t)
	neu := func(name, gruppe string, more ...string) map[string]any {
		m := map[string]any{"account": f.info, "conditions": bedingung("subject", "Kuchen"), "new_target_folder": map[string]any{"name": name, "rule_group": gruppe}}
		for i := 0; i < len(more); i += 2 {
			m[more[i]] = more[i+1]
		}
		return m
	}
	for name, x := range map[string]struct {
		args map[string]any
		want string
	}{
		"no target":     {map[string]any{"account": f.info, "conditions": bedingung("subject", "Kuchen")}, "new_target_folder"},
		"both":          {neu("Feste", "geld", "target_folder", "inbox"), "not both"},
		"there already": {neu(strings.ToUpper(rulesName(t, f.h, "lesen")), "geld"), "already"},
		"the inbox":     {neu("Posteingang", "geld"), "already"},
		"trash":         {neu("Papierkorb", "geld"), ""},
		"no name":       {neu(" / ", "geld"), ""},
		"characters":    {neu("a:b", "geld"), ""},
		"no group":      {neu("Feste", ""), "bestellungen"},
		"unknown group": {neu("Feste", "feste"), "bestellungen"},
	} {
		if a := rufe(cs, "create_rule", x.args); !a.fehler || strings.Contains(a.text, "not approved") || !strings.Contains(a.text, x.want) {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if len(f.anfragen()) != 0 {
		t.Error("asked for what cannot be done")
	}
}
