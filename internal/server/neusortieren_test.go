package server

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// vorschauVon: the only account in the mails of a dry run
func vorschauVon(t *testing.T, h *Server, j map[string]any) vorschauKonto {
	t.Helper()
	var k []vorschauKonto
	w := do(h, "GET", "/api/sorter/dryrun/"+j["dryRunId"].(string)+"/mails", "", true)
	if err := json.Unmarshal(w.Body.Bytes(), &k); err != nil || len(k) != 1 {
		t.Fatalf("mails: %d %s", w.Code, w.Body)
	}
	return k[0]
}

// Backed up first, sorted afterwards: the backup follows, and goes back with the run.
func TestBackupFollowsRun(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	s.Add(t, "INBOX", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 19.10.")) // not backed up yet

	j := probelauf(t, h)
	for _, m := range vorschauVon(t, h, j).Mails {
		if m.Source != "" || m.Filed {
			t.Errorf("from the inbox: %+v", m)
		}
	}
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	r := ersteAusgabe(warte(t, h))
	if b, _ := r["backup"].(map[string]any); r["moved"] != 4.0 || b["moved"] != 3.0 || b["error"] != nil {
		t.Fatalf("moved: %v", r)
	}
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); !reflect.DeepEqual(got, []string{"7 Bestellungen & Belege"}) {
		t.Errorf("search: %v", got)
	}
	if runs := jsonOf(t, do(h, "GET", "/api/backup/resort/runs", "", true).Body)["runs"].([]any); len(runs) != 0 {
		t.Errorf("runs of re-sorting the backup: %v", runs)
	}
	if p := ersteAusgabe(backupNeu(t, h, name)); p["moved"] != 0.0 {
		t.Errorf("left to re-sort: %v", p)
	}

	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, r["runId"]))
	u := ersteAusgabe(warte(t, h))
	if b, _ := u["backup"].(map[string]any); u["restored"] != 4.0 || b["moved"] != 3.0 || b["error"] != nil {
		t.Fatalf("undone: %v", u)
	}
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); !reflect.DeepEqual(got, []string{"INBOX"}) {
		t.Errorf("search after undo: %v", got)
	}
}

// After a rule changed, the mails in the chosen folders are sorted again: those a run put there move, those filed in another way are an offer.
func TestSortFoldersAgain(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	sortiere(t, h)
	for _, f := range []string{"Privat", "Spam"} {
		s.Create(t, f)
	}
	s.Add(t, "Privat", mailRaw(7, "REWE eBon <ebon@rewe.de>", "Von Hand abgelegt"))
	s.Add(t, "Spam", mailRaw(8, "REWE eBon <ebon@rewe.de>", "Vom Anbieter abgelegt"))
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`)
	senders := holeUebersicht(t, h).Senders

	ids := map[string]int{} // by subject
	again := func(folders ...string) (map[string]any, []string) {
		t.Helper()
		paths, _ := json.Marshal(folders)
		start(t, h, "/api/sorter/run", fmt.Sprintf(`{"accounts":[%q],"again":{"folders":{%q:%s}}}`, name, name, paths))
		j := warte(t, h)
		if j["status"] != "done" || j["again"] == nil || j["account"] != name {
			t.Fatalf("%s: %v", folders, j)
		}
		got := []string{}
		for _, m := range vorschauVon(t, h, j).Mails {
			line := fmt.Sprintf("%s: %s -> %s", m.Subject, m.Source, m.Folder)
			if m.Offered {
				line += fmt.Sprintf(" offered %v %s", m.Filed, m.Why)
			}
			ids[m.Subject] = m.ID
			got = append(got, line)
		}
		return j, got
	}
	const (
		sorted = "Dein REWE eBon vom 12.10.: 7 Bestellungen & Belege -> 5 Lesen"
		filed  = "Von Hand abgelegt: Privat -> 5 Lesen offered true "
		spam   = "Vom Anbieter abgelegt: Spam -> 5 Lesen offered true unknown"
	)
	for _, x := range []struct{ folders, want []string }{
		{[]string{"7 Bestellungen & Belege"}, []string{sorted}},
		{[]string{"Privat", "Weg"}, []string{filed}}, // chosen from a list that is no longer true
		{[]string{"Spam"}, []string{spam}},
	} {
		if j, got := again(x.folders...); !reflect.DeepEqual(got, x.want) {
			t.Errorf("%s: %q, want %q, %v", x.folders, got, x.want, ersteAusgabe(j))
		}
	}
	for _, choice := range []string{`"again":{}`, `"again":{"folders":{}}`, `"again":{"folders":{"other":["x"]}}`, `"accounts":[]`} {
		if w := do(h, "POST", "/api/sorter/run", `{`+choice+`}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "Bitte") {
			t.Errorf("%s: %d %s", choice, w.Code, w.Body)
		}
	}

	// Nothing but an offer, and none taken
	j, _ := again("Privat", "Spam")
	if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]), true); w.Code != 400 {
		t.Errorf("no offer taken: %d %s", w.Code, w.Body)
	}
	j, _ = again("7 Bestellungen & Belege", "Privat", "Spam")
	if r := ersteAusgabe(j); r["moved"] != 1.0 || r["offered"] != 2.0 {
		t.Errorf("counted: %v", r)
	}
	if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q,"include":{%q:[99]}}`, j["dryRunId"], name), true); w.Code != 400 {
		t.Errorf("an offer nobody made: %d %s", w.Code, w.Body)
	}
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q,"include":{%q:[%d]}}`, j["dryRunId"], name, ids["Von Hand abgelegt"]))
	r := ersteAusgabe(warte(t, h))
	if r["moved"] != 2.0 || r["excluded"] != 0.0 || s.Count(t, "5 Lesen") != 2 || s.Count(t, "Privat") != 0 || s.Count(t, "Spam") != 1 || s.Count(t, "INBOX") != 1 {
		t.Fatalf("moved: %v", r)
	}
	if got := holeUebersicht(t, h).Senders; !reflect.DeepEqual(got, senders) {
		t.Errorf("senders without a rule come from the inbox: %+v, before %+v", got, senders)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, r["runId"]))
	if warte(t, h); s.Count(t, "Privat") != 1 || s.Count(t, "7 Bestellungen & Belege") != 2 {
		t.Errorf("undone: Privat %d, 7 Bestellungen & Belege %d", s.Count(t, "Privat"), s.Count(t, "7 Bestellungen & Belege"))
	}
}
