package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"mail-tools/internal/imapx/imaptest"
)

// korrekturLauf: the test mails backed up in the inbox, then sorted by a run. Returns account and run.
func korrekturLauf(t *testing.T, h *Server, s *imaptest.Server) (name, run string) {
	t.Helper()
	name = konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	return name, sortiere(t, h)
}

// sortiere: dry run and moving; the ID of the run
func sortiere(t *testing.T, h *Server) string {
	t.Helper()
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, probelauf(t, h)["dryRunId"]))
	run, _ := ersteAusgabe(warte(t, h))["runId"].(string)
	if run == "" {
		t.Fatal("nothing moved")
	}
	return run
}

func korrigiere(t *testing.T, h *Server, name, run, id, folder string, code int) map[string]any {
	t.Helper()
	w := do(h, "POST", "/api/sorter/korrektur", fmt.Sprintf(`{"account":%q,"runId":%q,"messageId":%q,"folder":%q}`, name, run, id, folder), true)
	if w.Code != code {
		t.Fatalf("correct %s: %d %s", id, w.Code, w.Body)
	}
	return jsonOf(t, w.Body)
}

func laufMailsVon(t *testing.T, h *Server, name, run string) map[string]laufMail {
	t.Helper()
	var l []laufMails
	w := do(h, "GET", "/api/sorter/runs/mails?run="+url.QueryEscape(name+"|"+run), "", true)
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || len(l) != 1 {
		t.Fatalf("mails: %d %s", w.Code, w.Body)
	}
	out := map[string]laufMail{}
	for _, m := range l[0].Mails {
		out[m.MessageID] = m
	}
	return out
}

// The way of the owner: a mail is in the wrong folder, one click moves it, a rule takes the next one there, undo works.
// Overview and chart do not count it, the backup follows and re-sorting it leaves the mail alone.
func TestFalscherOrdner(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name, run := korrekturLauf(t, h, s)
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] != "7 Bestellungen & Belege" {
		t.Fatalf("before: %v", got)
	}

	k := korrigiere(t, h, name, run, "<m1@test>", "lesen", 200)
	if k["folder"] != "5 Lesen" || k["backup"] != backupGefolgt || s.Count(t, "5 Lesen") != 1 || s.Count(t, "7 Bestellungen & Belege") != 1 { // Epic Games
		t.Fatalf("corrected: %v, %d and %d", k, s.Count(t, "5 Lesen"), s.Count(t, "7 Bestellungen & Belege"))
	}
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] != "5 Lesen" {
		t.Errorf("search: %v", got)
	}
	m := laufMailsVon(t, h, name, run)
	if x := m["<m1@test>"]; x.Rule != "bestellungen-rewe-kassenzettel" || x.ByHand == nil || x.ByHand.Folder != "5 Lesen" || x.ByHand.RunID != k["runId"] {
		t.Errorf("in the run: %+v", x)
	}
	if x := m["<m2@test>"]; x.ByHand != nil {
		t.Errorf("another mail: %+v", x)
	}
	u := holeUebersicht(t, h)
	if u.Sorted.Count != 3 {
		t.Errorf("overview: %+v", u.Sorted)
	}
	l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200)
	if l.Days[29].Count != 3 || l.Total != 2 || l.Runs[0].Trigger != vonHandVerschoben || l.Runs[0].Moved != 1 || l.Runs[1].Moved != 3 {
		t.Errorf("runs: %+v", l)
	}

	// Re-sorting the backup leaves alone what a run or a correction moved
	if p := ersteAusgabe(backupNeu(t, h, name)); p["moved"] != 0.0 {
		t.Errorf("re-sorting the backup: %v", p)
	}
	if runs := jsonOf(t, do(h, "GET", "/api/backup/resort/runs", "", true).Body)["runs"].([]any); len(runs) != 0 {
		t.Errorf("a correction is no run of re-sorting: %v", runs)
	}

	// The next one follows the new rule
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`)
	s.Add(t, "INBOX", mailRaw(6, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 19.10."))
	zweiter := sortiere(t, h)
	if x := laufMailsVon(t, h, name, zweiter); len(x) != 1 || x["<m6@test>"].Folder != "5 Lesen" {
		t.Errorf("next one: %+v", x)
	}

	// Undone like a run, on the server and in the backup
	w := do(h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, k["runId"]), true)
	if j := warte(t, h); w.Code != 200 || ersteAusgabe(j)["restored"] != 1.0 || s.Count(t, "7 Bestellungen & Belege") != 2 {
		t.Fatalf("undo: %d %v", w.Code, j)
	}
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] != "7 Bestellungen & Belege" {
		t.Errorf("search after undo: %v", got)
	}
	if x := laufMailsVon(t, h, name, run)["<m1@test>"]; x.ByHand != nil {
		t.Errorf("in the run after undo: %+v", x)
	}
	if p := ersteAusgabe(backupNeu(t, h, name)); p["moved"] != 1.0 { // a rule put it there, and by now another one has the say
		t.Errorf("re-sorting after undo: %v", p)
	}
}

// Back in the inbox a mail stays there, though the rule still matches, also in a backup made only afterwards.
func TestZurueckInDenPosteingang(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	run := sortiere(t, h)
	k := korrigiere(t, h, name, run, "<m3@test>", "posteingang", 200)
	if k["backup"] != backupOhne || s.Count(t, "INBOX") != 2 {
		t.Fatalf("corrected: %v, inbox %d", k, s.Count(t, "INBOX"))
	}
	res := ersteAusgabe(probelauf(t, h))
	if res["moved"] != 0.0 || res["byHand"] != 1.0 || res["unmatchedCount"] != 1.0 {
		t.Errorf("next dry run: %v", res)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	if p := ersteAusgabe(backupNeu(t, h, name)); p["moved"] != 0.0 {
		t.Errorf("re-sorting the backup: %v", p)
	}

	// The way back from the dialog; a second time there is nothing to undo
	zurueck := fmt.Sprintf(`{"account":%q,"runId":%q}`, name, k["runId"])
	if w := do(h, "POST", "/api/sorter/korrektur/zurueck", zurueck, true); w.Code != 200 || s.Count(t, "INBOX") != 1 {
		t.Errorf("undo: %d %s", w.Code, w.Body)
	} else if a := jsonOf(t, w.Body); a["restored"] != 1.0 || a["folder"] != laufMailsVon(t, h, name, run)["<m3@test>"].Folder {
		t.Errorf("undo: %v", a)
	}
	if w := do(h, "POST", "/api/sorter/korrektur/zurueck", zurueck, true); w.Code != 409 {
		t.Errorf("undo twice: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/sorter/korrektur/zurueck", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run), true); w.Code != 409 || s.Count(t, "INBOX") != 1 {
		t.Errorf("a whole run is no correction: %d %s", w.Code, w.Body)
	}
}

// The folder a corrected mail came from is gone: undone, it goes into the inbox, on the server and in the backup, from the
// dialog and from the list of runs.
func TestZurueckOhneDenOrdner(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name, run := korrekturLauf(t, h, s)
	k := korrigiere(t, h, name, run, "<m1@test>", "lesen", 200)
	s.Delete(t, "7 Bestellungen & Belege")
	w := do(h, "POST", "/api/sorter/korrektur/zurueck", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, k["runId"]), true)
	if a := jsonOf(t, w.Body); w.Code != 200 || a["restored"] != 1.0 || a["inbox"] != 1.0 || a["folder"] != "7 Bestellungen & Belege" || a["backup"] != backupGefolgt {
		t.Errorf("from the dialog: %d %v", w.Code, a)
	}
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] != "INBOX" || s.Count(t, "5 Lesen") != 0 {
		t.Errorf("search: %v", got)
	}

	zweiter := sortiere(t, h) // the folder is made anew
	k = korrigiere(t, h, name, zweiter, "<m1@test>", "lesen", 200)
	s.Delete(t, "7 Bestellungen & Belege")
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, k["runId"]))
	if r := ersteAusgabe(warte(t, h)); r["restored"] != 1.0 || r["inbox"] != 1.0 {
		t.Errorf("from the list: %v", r)
	}
	if l := do(h, "GET", "/api/sorter/runs", "", true).Body.String(); !strings.Contains(l, `"restored":1,"inbox":1`) {
		t.Errorf("earlier runs: %s", l)
	}
}

func TestFalscherOrdnerGehtNicht(t *testing.T) {
	h, _ := sortServer(t)
	s := testPostfach(t)
	s.Add(t, "INBOX", strings.Replace(mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 19.10."), "Message-ID: <m5@test>\r\n", "", 1))
	name := konto(t, h, s.Port)
	S := h.(*Server)
	run := sortiere(t, S)
	if x, ok := laufMailsVon(t, S, name, run)[""]; !ok || x.Rule == "" {
		t.Errorf("mail without a Message-ID is not listed: %+v", x)
	}
	for _, c := range []struct {
		id, folder string
		code       int
		text       string
	}{
		{"", "lesen", 400, "keine Message-ID"},
		{"<m1@test>", "bestellungen", 409, "liegt schon"},
		{"<m1@test>", "nichts", 400, "Zielordner"},
		{"<m4@test>", "lesen", 400, "steht nicht im Protokoll"},
	} {
		if e := korrigiere(t, S, name, run, c.id, c.folder, c.code)["error"].(string); !strings.Contains(e, c.text) {
			t.Errorf("%s to %s: %s", c.id, c.folder, e)
		}
	}
	S.s.mu.Lock()
	S.s.kontoAktion = true
	S.s.mu.Unlock()
	korrigiere(t, S, name, run, "<m1@test>", "lesen", 409)
	S.s.mu.Lock()
	S.s.kontoAktion = false
	S.s.mu.Unlock()

	// Undone first: the mail is back, there is nothing to correct
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	warte(t, h)
	korrigiere(t, S, name, run, "<m1@test>", "lesen", 409)
}
