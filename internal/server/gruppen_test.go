package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

func gruppen(t *testing.T, h *Server, body string) map[string]bool {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "PUT"
	}
	w := do(h, method, "/api/regeln/gruppen", body, true)
	var list []regelGruppe
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 {
		t.Fatalf("groups %s: %d %s", body, w.Code, w.Body)
	}
	out := map[string]bool{}
	for _, g := range list {
		if g.Name == "" || g.Text == "" || len(g.Folders) == 0 {
			t.Errorf("group: %+v", g)
		}
		out[g.Key] = g.On
	}
	return out
}

// A group is switched off: the next dry run leaves exactly its mails in the inbox, says why and changes no other number. The
// check, re-sorting the backup and the run of the schedule do the same, and its senders do not turn up under „Braucht dich“.
func TestGruppeAusUeberall(t *testing.T) {
	h, _ := kurzServer(t, nil)
	dir := filepath.Dir(h.s.ZeitplanFile)
	h.s.Config.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	h.s.LaeufeFile = filepath.Join(dir, "runs.jsonl")
	s := testPostfach(t)
	for i := range absenderAb {
		s.Add(t, "INBOX", mailRaw(20+i, "Epic Games <help@epicgames.com>", fmt.Sprintf("Dein Beleg %d von Epic Games", i)))
	}
	s.Add(t, "INBOX", mailRaw(40, "Casino Royal <bonus@casino-royal.example>", "Nur heute: 200 Freispiele"))
	name := konto(t, h, s.Port)

	alle := map[string]bool{"newsletter": true, "bestellungen": true, "geld": true, "benachrichtigungen": true, "spam": false, rules.NewSendersKey: true}
	if got := gruppen(t, h, ""); !maps.Equal(got, alle) {
		t.Fatalf("at first: %v", got)
	}
	const bestellt = 2 + absenderAb // of testPostfach, and the ones above
	res := ersteAusgabe(probelauf(t, h))
	if res["moved"] != bestellt+1.0 || res["unmatchedCount"] != 1.0 || res["groupOff"] != 1.0 {
		t.Fatalf("before: %v", res)
	}
	alle["bestellungen"] = false
	if got := gruppen(t, h, `{"groups":{"bestellungen":false}}`); !maps.Equal(got, alle) {
		t.Fatalf("switched off: %v", got)
	}

	j := probelauf(t, h)
	res = ersteAusgabe(j)
	if res["moved"] != 1.0 || res["unmatchedCount"] != 1.0 || res["groupOff"] != bestellt+1.0 {
		t.Errorf("dry run: %v", res)
	}
	aus, _ := json.Marshal(res["groupsOff"])
	if want := fmt.Sprintf(`[{"id":"Bestellungen und Rechnungen","n":%d},{"id":"Spam und Betrug","n":1}]`, bestellt); string(aus) != want {
		t.Errorf("by group: %s", aus)
	}
	var listen []vorschauKonto
	json.Unmarshal(do(h, "GET", fmt.Sprintf("/api/sorter/dryrun/%v/mails", j["dryRunId"]), "", true).Body.Bytes(), &listen)
	n := map[string]int{}
	for _, m := range listen[0].Stay {
		n[m.Group]++
	}
	if len(listen[0].Mails) != 1 || !maps.Equal(n, map[string]int{"": 1, "Bestellungen und Rechnungen": bestellt, "Spam und Betrug": 1}) {
		t.Errorf("lists: %d move, stay %v", len(listen[0].Mails), n)
	}

	pruefe := jsonOf(t, do(h, "POST", "/api/sorter/check", `{"from":"REWE eBon <ebon@rewe.de>","subject":"Dein REWE eBon"}`, true).Body)
	if pruefe["id"] != "bestellungen-rewe-kassenzettel" || pruefe["off"] != true || pruefe["group"] != "Bestellungen und Rechnungen" {
		t.Errorf("check: %v", pruefe)
	}
	if w := do(h, "PUT", "/api/regeln/gruppen", `{"groups":{"nichts":true}}`, true); w.Code != 400 {
		t.Errorf("unknown group: %d %s", w.Code, w.Body)
	}

	// The run of the schedule, with the backup after it
	if err := h.StartKurz(VonZeitplan); err != nil {
		t.Fatal(err)
	}
	if k := warteAuf(t, h, "/api/kurz/job"); k["moved"] != 1.0 || s.Count(t, "INBOX") != bestellt+2 {
		t.Errorf("schedule: %v, inbox %d", k, s.Count(t, "INBOX"))
	}
	u := holeUebersicht(t, h)
	if len(u.Senders) != 0 || len(u.Runs) != 1 || u.Runs[0].Sort[0].Unmatched != 1 {
		t.Errorf("overview: %+v %+v", u.Senders, u.Runs)
	}
	if res = ersteAusgabe(backupNeu(t, h, name)); res["moved"] != 0.0 || res["groupOff"] != bestellt+1.0 {
		t.Errorf("re-sorting: %v", res)
	}

	// On again, the next run takes them
	gruppen(t, h, `{"groups":{"bestellungen":true}}`)
	if res := ersteAusgabe(probelauf(t, h)); res["moved"] != float64(bestellt) || res["groupOff"] != 1.0 {
		t.Errorf("on again: %v", res)
	}
}

// Rules without groups all apply, there is only the switch for new senders. A choice nobody can read is said on the overview.
func TestOhneGruppen(t *testing.T) {
	h, _ := kurzServer(t, nil)
	if got := gruppen(t, h, ""); !maps.Equal(got, map[string]bool{rules.NewSendersKey: true}) {
		t.Errorf("without groups: %v", got)
	}
	dir := filepath.Dir(h.s.ZeitplanFile)
	h.s.Config.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	konto(t, h, testPostfach(t).Port)
	if err := os.WriteFile(filepath.Join(dir, rules.ChoiceFileName), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := problemTexte(holeUebersicht(t, h)); !strings.Contains(got, "["+bereichRegeln+"] Die Auswahl der Regelgruppen ist nicht lesbar") {
		t.Errorf("broken choice: %s", got)
	}
	if w := do(h, "GET", "/api/regeln/gruppen", "", true); w.Code != 500 {
		t.Errorf("broken choice: %d %s", w.Code, w.Body)
	}
}

// The mails of a group that is off stay in the inbox even if nothing confirms their sender; only what no rule knows is set aside.
func TestGruppeAusUnbestaetigt(t *testing.T) {
	h, data := backupServer(t)
	dir := filepath.Dir(data)
	h.s.Config.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	s := testPostfach(t)
	s.Create(t, "Sent") // without sent mails nobody is known, and nothing is set aside
	s.Add(t, "Sent", mailRaw(90, "Ich <info@example.org>", "Hallo"))
	s.Add(t, "INBOX", geprueft(10, "Museum <kasse@museum.example>", "Eintritt", unsigniert))
	s.Add(t, "INBOX", geprueft(11, "Casino Royal <bonus@casino-royal.example>", "Nur heute: 200 Freispiele", unsigniert))
	s.Add(t, "INBOX", geprueft(12, "Casino Royal <bonus@casino-royal.example>", "Nur heute: 300 Freispiele", durchgefallen))
	konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	res := ersteAusgabe(probelauf(t, h))
	if res["groupOff"] != 2.0 || strings.Count(fmt.Sprint(res["rules"]), "unbestaetigt") != 1 || strings.Contains(fmt.Sprint(res["rules"]), "pruefung-fehlgeschlagen") {
		t.Errorf("off: %v", res)
	}
	gruppen(t, h, `{"groups":{"spam":true}}`)
	if on := ersteAusgabe(probelauf(t, h)); on["groupOff"] != 0.0 || on["moved"] != res["moved"].(float64)+2 || on["unmatchedCount"] != res["unmatchedCount"] {
		t.Errorf("on: %v, off: %v", on, res)
	}
}
