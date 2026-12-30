package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/assistant"
	"mail-tools/internal/assistant/standin"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

const alteEigene = `{ "rules": [
  { "id": "eigene:hof", "folder": "lesen", "when": { "from": "hof.example" } },
  { "id": "eigene:hof-nochmal", "folder": "dev", "when": { "from": "hof.example" } },
  { "id": "eigene:hof-kurse", "folder": "dev", "when": { "from": "kurse@hof.example" } },
  { "id": "eigene:markt", "folder": "bestellungen", "when": { "subject": "Kunstmarkt 2020" } },
  { "id": "eigene:museum", "folder": "lesen", "when": { "from": "museum.example" } }
] }
`

// mitAltenRegeln: the accounts of mitAssistent with a backup, own rules that sorted, and two invoices the owner moved by hand after that. The log of
// "info" begins 400 days ago, and "privat" is the only one where the rule for the museum has sorted something.
func mitAltenRegeln(t *testing.T) *assistentTest {
	t.Helper()
	a := mitAssistent(t, nil)
	for i, s := range []string{"Rechnung 1: Ton", "Rechnung 2: Glasur"} {
		a.info.Add(t, "INBOX", setupMail(200+i, neu, "Töpferhof <kurse@hof.example>", s))
	}
	data := func() (home.DataDir, error) {
		return home.DataDir{Path: filepath.Join(a.dir, "MAIL"), Source: "Test"}, nil
	}
	a.konfig.Upkeep = backup.NewUpkeep(backup.UpkeepConfig{DataDir: data, CopyFile: filepath.Join(a.dir, "copy.json")})
	a.konfig.Search = search.New(search.Options{DataDir: func() (string, error) { return filepath.Join(a.dir, "MAIL"), nil }, Cold: a.konfig.Upkeep, Hosts: a.konfig.Accounts.Hosts})
	a.konfig.Backup = backup.New(backup.Config{DataDir: data, Accounts: a.konfig.Accounts.List, Vault: a.konfig.Vault, IMAP: imapx.Options{Plain: true}, Upkeep: a.konfig.Upkeep})
	t.Cleanup(func() { // the index file must be closed before the folder goes
		a.konfig.Upkeep.Pause()
		a.konfig.Upkeep.Idle()
		warteIndex(t, a.h)
		a.konfig.Search.Close()
	})
	a.neu(&standin.Program{})
	start(t, a.h, "/api/vault/init", `{"mode":"master"}`)
	for _, name := range []string{kontoInfo, kontoPrivat} {
		start(t, a.h, "/api/konten/"+name+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password))
	}
	if err := os.WriteFile(filepath.Join(a.dir, "rules", rules.ChoiceFileName), []byte(`{ "groups": { "spam": true } }`), 0o644); err != nil {
		t.Fatal(err)
	}

	hol[any](t, a.h, "POST", "/api/entwurf", "{}", 200)
	a.schreibe(rules.OwnFileName, "", alteEigene)
	a.schreibe("common/06-falle.json", "", `{ "rules": [{ "id": "falle", "folder": "spamPhishing", "when": { "subject": "Zwergpinguin" } }] }`)
	hol[any](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, a.entwurfTest.stand().Token), 200)

	var log strings.Builder
	for i, x := range []struct{ account, rule string }{{kontoInfo, "eigene:hof"}, {kontoPrivat, "eigene:museum"}} {
		fmt.Fprintf(&log, `{"runId":%q,"account":%q,"source":"INBOX","dest":"Lesen","rule":%q,"messageId":"<alt%d@test>","from":"x","subject":"y"}`+"\n",
			time.Now().AddDate(0, 0, -400).UTC().Format("2006-01-02T15:04:05.000Z"), x.account, x.rule, i)
	}
	os.MkdirAll(a.konfig.StateDir, 0o755)
	if err := os.WriteFile(filepath.Join(a.konfig.StateDir, "moves.jsonl"), []byte(log.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	start(t, a.h, "/api/backup/run", `{}`)
	if j := warteAuf(t, a.h, "/api/backup/job"); strings.Contains(fmt.Sprint(j), "fehler") {
		t.Fatal(j)
	}
	warteIndex(t, a.h)
	run := sortiere(t, a.h)
	for i := range 2 {
		korrigiere(t, a.h, kontoInfo, run, fmt.Sprintf("<s%d@test>", 200+i), "rechnungen", 200)
	}
	warteIndex(t, a.h)
	return a
}

// abschnitt: what the findings say under a heading.
func abschnitt(text, kopf string) string {
	_, nach, _ := strings.Cut(text, "== "+kopf)
	teil, _, _ := strings.Cut(nach, "\n\n")
	return teil
}

// The findings name what was counted; what proves nothing is only counted, and a quiet rule against fraud does not go by itself.
func TestRegelBefund(t *testing.T) {
	a := mitAltenRegeln(t)
	g := a.mit(`"info"`, false, func(w *werkzeuge, _ assistant.Job) {
		text, ok := w.ruf("rule_findings", map[string]any{})
		if !ok || !strings.Contains(text, "reaches back 400 days") {
			t.Errorf("findings: %s", text)
		}
		for _, x := range []struct{ kopf, id, sagt string }{
			{"OFTEN CORRECTED", "eigene:hof ", "moved again 2: 2 to „Bestellungen und Belege / Rechnungen“"},
			{"OFTEN CORRECTED", "eigene:hof ", "„Rechnung 1: Ton“"},
			{"NEVER GETS A MAIL", "eigene:hof-nochmal ", "Says the same as the earlier rule eigene:hof (eigene-regeln.json), which sorts to lesen"},
			{"NEVER GETS A MAIL", "eigene:hof-kurse ", "eigene:hof takes "},
			{"WITHOUT HITS for", "eigene:markt ", "sorted 0. In the backup no mail fits"},
		} {
			if teil := abschnitt(text, x.kopf); !strings.Contains(teil, "- "+x.id) || !strings.Contains(teil, x.sagt) {
				t.Errorf("%s: %s has no %s\n%s", x.kopf, x.id, x.sagt, teil)
			}
		}
		for _, id := range []string{"- falle ", "- eigene:museum "} { // quiet against fraud; used in an account it may not see
			if strings.Contains(text, id) {
				t.Errorf("%s is there: %s", id, text)
			}
		}
		if !strings.Contains(text, "AGAINST SPAM OR FRAUD, without hits") || !strings.Contains(text, "Used in an account you may not see: 1.") {
			t.Errorf("counts: %s", text)
		}

		if text, ok := w.ruf("delete_rule", map[string]any{"id": "falle"}); ok || !strings.Contains(text, "against spam or fraud") {
			t.Errorf("a quiet rule against fraud: %v %s", ok, text)
		}
		if text, ok := w.ruf("check_draft", map[string]any{}); !ok || strings.Contains(text, "falle") {
			t.Errorf("before: %v %s", ok, text)
		}
		if text, ok := w.ruf("delete_rule", map[string]any{"id": "falle", "asked": true}); !ok {
			t.Errorf("asked for: %s", text)
		}
		if text, ok := w.ruf("check_draft", map[string]any{}); !ok || !strings.Contains(text, "falle") || !strings.Contains(text, "against spam or fraud") {
			t.Errorf("after: %v %s", ok, text)
		}
		if text, ok := w.ruf("delete_rule", map[string]any{"id": "nie-gesehen"}); ok {
			t.Errorf("no such rule: %s", text)
		}
	})
	if g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
}

// The whole way: the proposal names the doubled rule, the one without hits and the one that was corrected, and the overview has the numbers before and after.
func TestRegelnOptimieren(t *testing.T) {
	a := mitAltenRegeln(t)
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"rules","accounts":["info","privat"]}`, 200)
	g := a.ende()
	if g.State != gesprFertig || g.Problem != nil {
		t.Fatalf("end: %+v %+v", g, g.Problem)
	}
	last := g.Messages[len(g.Messages)-1].Text
	for _, s := range []string{"„kurse@hof.example“ hat 0 Mails", "„Kunstmarkt 2020“ hat 0 Mails", "„hof.example“ hat 7 Mails sortiert, 2 davon", "400 Tage"} {
		if !strings.Contains(last, s) {
			t.Errorf("no %s in: %s", s, last)
		}
	}
	x := a.entwurfTest.stand()
	if x.Plan == nil || x.Plan.Rules == nil || len(x.Problems) > 0 {
		t.Fatalf("overview: %+v %+v", x, x.Plan)
	}
	if x.Plan.Groups == nil || len(x.Plan.Groups) > 0 {
		t.Errorf("groups, all of them on: %#v", x.Plan.Groups) // null would stop the page
	}
	r := x.Plan.Rules
	if r.Now != r.Was-2 || r.Hand == nil || *r.Hand != (entwurfHand{2, 0, 2}) || r.Since == "" {
		t.Errorf("before and after: %+v %+v", r, r.Hand)
	}
	var said []string
	for _, z := range r.Rules {
		said = append(said, fmt.Sprintf("%s %s %d %d", z.ID, z.What, z.Sorted, z.Corrected))
		switch z.ID {
		case "eigene:hof-nochmal":
			if z.Same == nil || z.Same.Name != "eigene:hof" {
				t.Errorf("twin: %+v", z)
			}
		case "eigene:hof-kurse":
			if len(z.Taken) != 1 || z.Taken[0].ID != "eigene:hof" || z.Taken[0].Text != "Absender „hof.example“" || z.Text != "Absender „kurse@hof.example“" || z.Fits == nil || *z.Fits != z.Taken[0].N {
				t.Errorf("taken: %+v", z)
			}
		case "eigene:markt":
			if z.Fits == nil || *z.Fits != 0 || !z.Logged || z.New {
				t.Errorf("without hits: %+v", z)
			}
		case "eigene:hof":
			if len(z.MovedTo) != 1 || z.MovedTo[0] != (entwurfZahl{"Bestellungen und Belege / Rechnungen", 2}) || z.Hand == nil || *z.Hand != (entwurfHand{2, 0, 2}) {
				t.Errorf("corrected: %+v", z)
			}
		}
	}
	slices.Sort(said)
	if got := strings.Join(said, ", "); got != "eigene:hof  7 2, eigene:hof-kurse gelöscht 0 0, eigene:hof-nochmal gelöscht 0 0, eigene:markt gelöscht 0 0" {
		t.Errorf("rules: %s", got)
	}

	// One of those that go is kept: the assistant hears of it, the next dry run no longer lists it, and it applies after taking over
	const keep = `{"do":"keep","at":"eigene-regeln.json","id":"eigene:markt"}`
	if x := a.aendere(keep); !x.Plan.Stale || len(x.Problems) > 0 {
		t.Errorf("kept: %+v", x)
	}
	a.aendere(keep) // twice does no harm
	if d, err := a.h.s.entwurf.box.Open(); err != nil || len(d.ByHand) != 1 || !strings.Contains(d.ByHand[0], "put the rule eigene:markt") {
		t.Errorf("notes: %+v %v", d, err)
	}
	if w := do(a.h, "POST", "/api/entwurf/aendern", `{"do":"keep","at":"eigene-regeln.json","id":"eigene:nie"}`, true); w.Code != 400 {
		t.Errorf("no such rule: %d", w.Code)
	}
	p := a.probelauf()
	if p.Rules.Now != r.Now+1 || slices.ContainsFunc(p.Rules.Rules, func(z entwurfAlteRegel) bool { return z.ID == "eigene:markt" }) {
		t.Errorf("after the dry run: %+v", p.Rules)
	}
	hol[any](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, a.entwurfTest.stand().Token), 200)
	b, _ := os.ReadFile(filepath.Join(a.dir, "rules", rules.OwnFileName))
	if s := string(b); !strings.Contains(s, `"eigene:markt"`) || strings.Contains(s, `"eigene:hof-kurse"`) || strings.Index(s, `"eigene:markt"`) > strings.Index(s, `"eigene:museum"`) {
		t.Errorf("taken over: %s", s)
	}
}
