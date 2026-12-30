package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
)

// The mails of a dry run, moving without the unticked ones, and the mails of the run afterwards.
func TestMailsDesProbelaufs(t *testing.T) {
	h, _ := sortServer(t)
	s := testPostfach(t)
	s.Add(t, "INBOX", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 19.10."), imap.FlagFlagged)
	name := konto(t, h, s.Port)
	if w := do(h, "POST", "/api/sorter/run", `{}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	id := warte(t, h)["dryRunId"].(string)

	var konten []vorschauKonto
	w := do(h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", true)
	if json.Unmarshal(w.Body.Bytes(), &konten); w.Code != 200 || len(konten) != 1 || konten[0].Account != name {
		t.Fatalf("mails: %d %s", w.Code, w.Body)
	}
	k := konten[0]
	if len(k.Mails) != 3 || len(k.Stay) != 2 {
		t.Fatalf("mails: %+v", k)
	}
	bon := -1
	for _, m := range k.Mails {
		if m.From == "" || m.Subject == "" || m.Rule == "" || m.Date == "" || !m.NewFolder {
			t.Errorf("incomplete: %+v", m)
		}
		if strings.Contains(m.From, "rewe") {
			bon = m.ID
			if m.Folder != "7 Bestellungen & Belege" {
				t.Errorf("folder: %q", m.Folder)
			}
		}
	}
	stern := 0
	for _, m := range k.Stay {
		if m.Star {
			stern++
		}
	}
	if stern != 1 {
		t.Errorf("starred: %+v", k.Stay)
	}

	// What the dry run does not know moves nothing and leaves the dry run usable
	for _, weg := range []string{fmt.Sprintf(`{%q:[3]}`, name), fmt.Sprintf(`{%q:[-1]}`, name), `{"other":[0]}`, fmt.Sprintf(`{%q:[0,1,2]}`, name), `"x"`} {
		if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q,"exclude":%s}`, id, weg), true); w.Code != 400 {
			t.Errorf("exclude %s: %d %s", weg, w.Code, w.Body)
		}
	}
	if n := s.Count(t, "INBOX"); n != 5 {
		t.Fatalf("inbox: %d", n)
	}

	if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q,"exclude":{%q:[%d]}}`, id, name, bon), true); w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	j := warte(t, h)
	res := j["results"].([]any)[0].(map[string]any)
	if j["status"] != "done" || res["moved"] != 2.0 || res["planned"] != 2.0 || res["excluded"] != 1.0 || s.Count(t, "INBOX") != 3 {
		t.Fatalf("apply: %v", j)
	}

	// The run lists what it moved: not the unticked mail
	run := url.QueryEscape(name + "|" + res["runId"].(string))
	var laeufe []laufMails
	w = do(h, "GET", "/api/sorter/runs/mails?run="+run+"&run="+url.QueryEscape(name+"|2020-01-01T00:00:00.000Z"), "", true)
	if json.Unmarshal(w.Body.Bytes(), &laeufe); w.Code != 200 || len(laeufe) != 2 || len(laeufe[0].Mails) != 2 || len(laeufe[1].Mails) != 0 {
		t.Fatalf("runs/mails: %d %s", w.Code, w.Body)
	}
	for _, m := range laeufe[0].Mails {
		if strings.Contains(m.From, "rewe") || m.Folder == "" || m.Rule == "" || m.Subject == "" {
			t.Errorf("run: %+v", m)
		}
	}
	for _, q := range []string{"", "?run=x", "?run=%7Cy"} {
		if w := do(h, "GET", "/api/sorter/runs/mails"+q, "", true); w.Code != 400 {
			t.Errorf("%q: %d", q, w.Code)
		}
	}
	if w := do(h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", true); w.Code != 404 {
		t.Errorf("applied dry run: %d", w.Code)
	}
}

// How many mails each rule has sorted, and which: all runs of the log, without what was undone.
func TestMailsJeRegel(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	zahlen := func() (z regelZahlen) {
		t.Helper()
		if w := do(h, "GET", "/api/regeln/sortiert", "", true); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &z) != nil {
			t.Fatalf("numbers: %d %s", w.Code, w.Body)
		}
		return z
	}
	if z := zahlen(); z.Since != "" || len(z.Rules) != 0 {
		t.Fatalf("without a run: %+v", z)
	}
	run := sortiere(t, h)
	z := zahlen()
	if z.Since != run || len(z.Rules) == 0 {
		t.Fatalf("after a run: %+v", z)
	}
	for rule, n := range z.Rules {
		var liste []regelMail
		q := "?rule=" + url.QueryEscape(rule)
		w := do(h, "GET", "/api/regeln/sortiert/mails"+q+"&account="+url.QueryEscape(name), "", true)
		if json.Unmarshal(w.Body.Bytes(), &liste); w.Code != 200 || len(liste) != n[name] || n[name] == 0 {
			t.Fatalf("%s: %d %s", rule, w.Code, w.Body)
		}
		for _, m := range liste {
			if m.Rule != rule || m.Account != name || m.RunID != run || m.Folder == "" || m.Subject == "" {
				t.Errorf("%s: %+v", rule, m)
			}
		}
		if w := do(h, "GET", "/api/regeln/sortiert/mails"+q+"&account=other", "", true); strings.TrimSpace(w.Body.String()) != "[]" {
			t.Errorf("other account: %s", w.Body)
		}
	}
	if w := do(h, "GET", "/api/regeln/sortiert/mails", "", true); w.Code != 400 {
		t.Errorf("no rule: %d", w.Code)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	warte(t, h)
	if z := zahlen(); len(z.Rules) != 0 {
		t.Errorf("after undo: %+v", z)
	}
}
