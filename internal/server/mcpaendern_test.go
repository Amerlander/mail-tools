package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/sorter"
)

// What agents change: rules, moving and undoing, over the real address, with the approval page and the log beside it.

type meldungen struct {
	mu   sync.Mutex
	list []string
}

func (f *agentTest) meldungen() *meldungen {
	m := &meldungen{}
	f.h.s.MeldeAgenten = func(tab, titel, text string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.list = append(m.list, tab+": "+titel+": "+text)
	}
	return m
}

// kommt waits for a notification with this text.
func (m *meldungen) kommt(t *testing.T, text string) {
	t.Helper()
	warteBis(t, fmt.Sprintf("the notification %q", text), func() (any, bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		all := strings.Join(m.list, "\n")
		return all, strings.Contains(all, text)
	})
}

func (f *agentTest) protokoll(nur string) []map[string]any {
	f.Helper()
	var o struct{ Eintraege []map[string]any }
	w := do(f.h, "GET", "/api/agenten/protokoll"+nur, "", true)
	if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
		f.Fatal(err)
	}
	return o.Eintraege
}

func (f *agentTest) aenderungen() []map[string]any {
	f.Helper()
	return f.protokoll("?nur=aenderungen")
}

// frei approves the open request and returns what the page showed of it.
func (f *agentTest) frei(antwort string) (q, inhalt map[string]any) {
	f.Helper()
	q = f.anfrage()
	id := q["id"].(string)
	if q["subject"] == true {
		w := do(f.h, "GET", "/api/anfragen/"+id+"/inhalt", "", true)
		if w.Code != 200 {
			f.Fatalf("what would change: %d %s", w.Code, w.Body)
		}
		inhalt = jsonOf(f.T, w.Body)
	}
	f.signiert("POST", "/api/anfragen/"+id, fmt.Sprintf(`{"antwort":%q}`, antwort))
	return q, inhalt
}

func (f *agentTest) lies(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func bedingung(field, text string) []map[string]any {
	return []map[string]any{{"field": field, "contains": text}}
}

// An agent makes a rule, sorts by it and undoes the run; the rule is then deleted from the log.
func TestAgentAendert(t *testing.T) {
	f := agentServer(t)
	f.h.s.LaeufeFile = filepath.Join(t.TempDir(), "runs.jsonl")
	os.WriteFile(f.h.s.LaeufeFile, []byte(`{"id":"alt","at":"2026-01-01T06:00:00Z","trigger":"zeitplan","status":"done"}`+"\n"), 0o600)
	melden := f.meldungen()
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"1h","sort":"1h"}`)
	cs := f.sitzung(token)
	f.ok(cs, "list_rules", nil)
	ch := make(chan antwort, 1)
	gefragt := func(tool string, args map[string]any, antwort string) (q, inhalt map[string]any, text string) {
		t.Helper()
		go func() { ch <- rufe(cs, tool, args) }()
		q, inhalt = f.frei(antwort)
		a := <-ch
		if a.fehler {
			t.Fatalf("%s: %s", tool, a.text)
		}
		return q, inhalt, a.text
	}

	// The first change asks, although reading is free, and shows the rule with its preview
	neu := map[string]any{"account": f.info, "conditions": bedingung("subject", "Kuchen"), "target_folder": "5 lesen"}
	q, inhalt, text := gefragt("create_rule", neu, "free")
	if d, ok := q["details"].([]any); !ok || len(d) != 0 { // the page counts them
		t.Errorf("details: %v", q["details"])
	}
	if q["title"] != "Neue Regel speichern?" || inhalt["vorher"] != nil {
		t.Errorf("request: %v %v", q, inhalt)
	}
	if n := inhalt["nachher"].(map[string]any); n["folderPath"] != "5 Lesen" || n["account"] != f.info || !strings.Contains(fmt.Sprint(n["sentence"]), "Kuchen") {
		t.Errorf("the rule on the page: %v", n)
	}
	// Counted for the owner: with the spam folder of this account, never with the other account
	if v := inhalt["treffer"].(map[string]any); v["total"].(float64) < 3 || !strings.Contains(fmt.Sprint(v), "Spam") || strings.Contains(fmt.Sprint(v), "Arzt") {
		t.Errorf("preview: %v", v)
	}
	if strings.Contains(text, "GEHEIM") || strings.Contains(strings.ToLower(text), "spam") {
		t.Errorf("the agent learns of the spam: %s", text)
	}
	regel := jsonOf(t, stringBytes(text))["rule"].(map[string]any)["id"].(string)
	melden.kommt(t, "aenderungen: Claude Code hat eine Regel gespeichert")

	// The next change within the hour does not ask, but is in the log and notified; also what the group „sort“ does
	f.ok(cs, "change_rule", map[string]any{"id": regel, "conditions": bedingung("subject", "Kuchen am")})
	melden.kommt(t, "hat eine Regel geändert")
	d := f.ok(cs, "dry_run", nil)
	id := d["dry_run_id"].(string)
	m := f.ok(cs, "apply_dry_run", map[string]any{"dry_run_id": id})
	konto := m["accounts"].([]any)[0].(map[string]any)
	if m["status"] != "done" || konto["moved"] != 2.0 || f.infoIMAP.Count(t, "INBOX") != 0 {
		t.Fatalf("applied: %v", m)
	}
	if b, _ := konto["in_backup"].(map[string]any); b["moved"] != 2.0 {
		t.Errorf("in the backup: %v", m)
	}
	findet(t, f.h, "7 Bestellungen & Belege")
	melden.kommt(t, "hat 2 Mails verschoben")
	if len(f.anfragen()) != 0 {
		t.Error("asked within the hour")
	}
	if a := rufe(cs, "apply_dry_run", map[string]any{"dry_run_id": id}); !a.fehler {
		t.Errorf("applied twice: %s", a.text)
	}

	// The history names the agent, and the older line stays
	laeufe := f.lies(f.h.s.LaeufeFile)
	if !strings.Contains(laeufe, `"trigger":"`+VonAgent+`"`) || !strings.Contains(laeufe, `"agent":"Claude Code"`) || !strings.Contains(laeufe, `"id":"alt"`) {
		t.Errorf("runs.jsonl: %s", laeufe)
	}
	runs := f.ok(cs, "list_runs", nil)["runs"].([]any)
	if r := runs[0].(map[string]any); len(runs) != 1 || r["run_id"] != konto["run_id"] || r["started_by"] != "agent Claude Code" || r["mails"] != 2.0 {
		t.Errorf("list_runs: %v", runs)
	}

	u := f.ok(cs, "undo_run", map[string]any{"account": f.info, "run_id": konto["run_id"]})
	if b, _ := u["in_backup"].(map[string]any); f.infoIMAP.Count(t, "INBOX") != 2 || b["moved"] != 2.0 {
		t.Errorf("not back in the inbox: %v", u)
	}
	findet(t, f.h, "INBOX")
	melden.kommt(t, "hat einen Lauf rückgängig gemacht")
	if a := rufe(cs, "undo_run", map[string]any{"account": f.info, "run_id": konto["run_id"]}); !a.fehler || !strings.Contains(a.text, "already") {
		t.Errorf("undone twice: %+v", a)
	}

	// The log: newest first, each with what can be done about it
	l := f.aenderungen()
	if len(l) != 4 {
		t.Fatalf("changes: %v", l)
	}
	if l[0]["zurueck"] != nil || l[1]["stand"] != standUndone || l[2]["zurueck"] != zurueckFassung || l[3]["stand"] != standGeaendert || l[3]["zurueck"] != nil {
		t.Errorf("states: %v", l)
	}
	if was := l[2]["change"].(map[string]any)["was"].(string); !strings.Contains(was, "Kuchen") || strings.Contains(was, "Kuchen am") {
		t.Errorf("the former version: %s", was)
	}
	start(t, f.h, "/api/agenten/protokoll/"+l[2]["id"].(string)+"/zurueck", "")
	l = f.aenderungen()
	if l[2]["stand"] != standWieVorher || l[3]["zurueck"] != zurueckLoeschen {
		t.Errorf("after bringing back the former version: %v", l)
	}
	start(t, f.h, "/api/agenten/protokoll/"+l[3]["id"].(string)+"/zurueck", "")
	if m := f.ok(cs, "list_rules", nil); m["total"] != 0.0 {
		t.Errorf("not deleted from the log: %v", m)
	}
	if w := do(f.h, "POST", "/api/agenten/protokoll/"+l[3]["id"].(string)+"/zurueck", "", true); w.Code != 409 {
		t.Errorf("deleted twice: %d %s", w.Code, w.Body)
	}
	if l := f.lies(filepath.Join(filepath.Dir(f.h.s.Accounts.File), "agents-log.jsonl")); strings.Contains(l, "Oma") || strings.Contains(l, "eBon") {
		t.Errorf("out of a mail in the log: %s", l)
	}
}

type stringBytes string

func (s stringBytes) Bytes() []byte { return []byte(s) }

// The approval page shows the mails of the dry run and of the run to undo; what has run out by then is refused.
func TestAgentVerschiebenFreigabe(t *testing.T) {
	f := agentServer(t)
	f.h.s.LaeufeFile = filepath.Join(t.TempDir(), "runs.jsonl")
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"off","sort":"always"}`)
	cs := f.sitzung(token)
	if tools := rufe(cs, "create_rule", map[string]any{"conditions": bedingung("subject", "Kuchen"), "target_folder": "5 Lesen"}); !tools.fehler {
		t.Error("creates a rule with the toolset off")
	}
	ch := make(chan antwort, 1)
	anwenden := func(id string) { go func() { ch <- rufe(cs, "apply_dry_run", map[string]any{"dry_run_id": id}) }() }

	id := f.ok(cs, "dry_run", nil)["dry_run_id"].(string)
	anwenden(id)
	q := f.anfrage()
	f.h.s.mu.Lock()
	f.h.s.dryRuns[id].expiresAt = time.Now().Add(-time.Second)
	f.h.s.mu.Unlock()
	w := do(f.h, "POST", "/api/anfragen/"+q["id"].(string), `{"antwort":"once"}`, true)
	if w.Code == 200 || !strings.Contains(w.Body.String(), "abgelaufen") {
		t.Errorf("approved after it ran out: %d %s", w.Code, w.Body)
	}
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "dry_run") {
		t.Errorf("what the agent hears: %+v", a)
	}
	if len(f.anfragen()) != 0 || f.infoIMAP.Count(t, "INBOX") != 2 {
		t.Error("still open, or moved")
	}
	if w := do(f.h, "GET", "/api/anfragen/"+q["id"].(string)+"/inhalt", "", true); w.Code != 404 {
		t.Errorf("content of a closed request: %d", w.Code)
	}

	id = f.ok(cs, "dry_run", nil)["dry_run_id"].(string)
	f.infoIMAP.Add(t, "INBOX", mailRaw(30, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10.")) // came after the dry run
	anwenden(id)
	q, inhalt := f.frei("once")
	konten := inhalt["verschieben"].([]any)
	if k := konten[0].(map[string]any); len(konten) != 1 || k["account"] != f.info || len(mails(k)) != 1 || mails(k)[0]["subject"] != "Dein REWE eBon vom 12.10." || mails(k)[0]["newFolder"] != true {
		t.Errorf("the mails on the page: %v", inhalt)
	}
	if q["title"] != "1 Mail verschieben?" {
		t.Errorf("title: %v", q["title"])
	}
	a := <-ch
	if a.fehler || f.infoIMAP.Count(t, "INBOX") != 2 {
		t.Fatalf("exactly the mails of the dry run: %+v, %d left", a, f.infoIMAP.Count(t, "INBOX"))
	}
	run := jsonOf(t, stringBytes(a.text))["accounts"].([]any)[0].(map[string]any)["run_id"]

	undo := map[string]any{"account": f.info, "run_id": run}
	go func() { ch <- rufe(cs, "undo_run", undo) }()
	q, inhalt = f.frei("once")
	if !strings.Contains(q["title"].(string), "(1 Mail)") || !strings.Contains(fmt.Sprint(q["details"]), "Claude Code") || len(mails(inhalt["zurueck"].(map[string]any))) != 1 {
		t.Errorf("undo on the page: %v %v", q, inhalt)
	}
	if a := <-ch; a.fehler || f.infoIMAP.Count(t, "INBOX") != 3 {
		t.Errorf("undone: %+v", a)
	}

	// Undone by the owner while the request waits
	start(t, f.h, "/api/sorter/run", fmt.Sprintf(`{"account":%q}`, f.info))
	start(t, f.h, "/api/sorter/apply", `{"dryRunId":"`+warte(t, f.h)["dryRunId"].(string)+`"}`)
	eigener := warte(t, f.h)["results"].([]any)[0].(map[string]any)["runId"]
	go func() { ch <- rufe(cs, "undo_run", map[string]any{"account": f.info, "run_id": eigener}) }()
	q = f.anfrage()
	start(t, f.h, "/api/sorter/undo", fmt.Sprintf(`{"runs":[{"account":%q,"runId":%q}]}`, f.info, eigener))
	warte(t, f.h)
	if w := do(f.h, "GET", "/api/anfragen/"+q["id"].(string)+"/inhalt", "", true); w.Code != 410 {
		t.Errorf("a run undone meanwhile: %d %s", w.Code, w.Body)
	}
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "already") {
		t.Errorf("what the agent hears: %+v", a)
	}
	if n := len(f.aenderungen()); n != 2 {
		t.Errorf("only what changed something: %d", n)
	}
	if a := rufe(cs, "undo_run", map[string]any{"account": f.privat, "run_id": eigener}); !a.fehler || !strings.Contains(a.text, "no account") {
		t.Errorf("another account: %+v", a)
	}
}

// Rules change only as they were shown, and only where they apply to accounts of the agent alone.
func TestAgentRegelGrenzen(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	rs := f.h.s.Rules()
	fuer := func(account, text string) string {
		w := do(f.h, "POST", "/api/regeln/eigene", fmt.Sprintf(`{"folder":"lesen","account":%q,"conditions":[{"field":"subject","value":%q}]}`, account, text), true)
		if w.Code != 200 {
			t.Fatal(w.Body)
		}
		return jsonOf(t, w.Body)["id"].(string)
	}
	alle, privat, eigene := fuer("", "Alle"), fuer(f.privat, "GEHEIM"), fuer(f.info, "Angebot")
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"always","sort":"off"}`)
	cs := f.sitzung(token)
	for tool, args := range map[string]map[string]any{
		"create_rule":  {"conditions": bedingung("subject", "Kuchen"), "target_folder": "5 Lesen"},
		"create_rule ": {"account": f.info, "conditions": bedingung("subject", "Kuchen"), "target_folder": "Gibt es nicht"},
		"create_rule_": {"account": f.info, "conditions": bedingung("body", "Kuchen"), "target_folder": "5 Lesen"},
		"change_rule":  {"id": alle, "target_folder": "Posteingang"},
		"change_rule ": {"id": eigene, "all_accounts": true},
		"change_rule_": {"id": eigene, "target_folder": "5 Lesen"},
		"delete_rule":  {"id": privat},
		"delete_rule ": {"id": alle},
	} {
		if a := rufe(cs, strings.TrimRight(tool, " _"), args); !a.fehler || strings.Contains(a.text, "GEHEIM") || strings.Contains(a.text, "not approved") {
			t.Errorf("%s %v: %+v", tool, args, a)
		}
	}
	if len(f.anfragen()) != 0 {
		t.Fatal("asked for what cannot be done")
	}

	// Changed by the owner while the request waits: nothing happens
	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, "change_rule", map[string]any{"id": eigene, "target_folder": "Posteingang"}) }()
	q := f.anfrage()
	x := jsonOf(t, do(f.h, "GET", "/api/anfragen/"+q["id"].(string)+"/inhalt", "", true).Body)
	if x["vorher"].(map[string]any)["folderPath"] != "5 Lesen" || x["nachher"].(map[string]any)["folderPath"] != "Posteingang" {
		t.Errorf("before and after: %v", x)
	}
	if w := do(f.h, "PUT", "/api/regeln/eigene/"+eigene, fmt.Sprintf(`{"folder":"dev","account":%q,"conditions":[{"field":"subject","value":"Angebot"}]}`, f.info), true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := do(f.h, "POST", "/api/anfragen/"+q["id"].(string), `{"antwort":"once"}`, true); w.Code == 200 {
		t.Errorf("approved another rule than was shown: %s", w.Body)
	}
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "in the meantime") {
		t.Errorf("what the agent hears: %+v", a)
	}

	// Deleted, and back at its place from the log, byte by byte
	vorher := f.lies(rs.Own)
	go func() { ch <- rufe(cs, "delete_rule", map[string]any{"id": eigene}) }()
	if _, x := f.frei("once"); x["vorher"] == nil || x["nachher"] != nil || x["treffer"] != nil {
		t.Errorf("deleting on the page: %v", x)
	}
	if a := <-ch; a.fehler || strings.Contains(f.lies(rs.Own), "Angebot") {
		t.Fatalf("deleted: %+v", a)
	}
	l := f.aenderungen()
	if len(l) != 1 || l[0]["zurueck"] != zurueckAnlegen {
		t.Fatalf("log: %v", l)
	}
	start(t, f.h, "/api/agenten/protokoll/"+l[0]["id"].(string)+"/zurueck", "")
	if f.lies(rs.Own) != vorher {
		t.Errorf("not as before: %s", f.lies(rs.Own))
	}
	if l := f.aenderungen(); l[0]["stand"] != standWiederDa {
		t.Errorf("log: %v", l)
	}
	if w := do(f.h, "POST", "/api/agenten/protokoll/gibt-es-nicht/zurueck", "", true); w.Code != 404 {
		t.Errorf("unknown entry: %d", w.Code)
	}
}

// An agent makes a rule by kind and confirmed sender. One that rests on a weak sign alone is refused before anybody is asked,
// also when it would become one by a change, and when it was the owner who made it.
func TestAgentRegelMerkmale(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"always","sort":"off"}`)
	cs := f.sitzung(token)
	type cond = map[string]any
	rechnung, bestaetigt := cond{"field": "kind", "is": "invoice"}, cond{"field": "sender_check", "is": "confirmed"}
	gelesen := cond{"field": "read_status", "is": "read"}

	kinds, _ := f.ok(cs, "list_rules", nil)["kinds"].([]any)
	if len(kinds) != 5 || fmt.Sprint(kinds[2].(map[string]any)["kind"], kinds[2].(map[string]any)["name"]) != "invoiceeine Rechnung" {
		t.Errorf("kinds: %v", kinds)
	}

	create := func(conditions ...cond) map[string]any {
		return map[string]any{"account": f.info, "conditions": conditions, "target_folder": "7 Bestellungen & Belege / Rechnungen"}
	}
	for _, c := range []struct {
		conditions []cond
		want       string
	}{
		{[]cond{rechnung}, "sender_check"},
		{[]cond{rechnung, {"field": "kind", "is_not": "newsletter"}}, "sender_check"},
		{[]cond{{"field": "kind", "is_not": "newsletter"}}, "Nearly every mail"},
		{[]cond{bestaetigt}, "advertising"},
		{[]cond{{"field": "sender_check", "is": "unconfirmed"}}, "museums"},
		{[]cond{{"field": "sender_check", "is": "failed"}}, "confirmed or unconfirmed"},
		{[]cond{{"field": "sender_check", "is_not": "confirmed"}}, "confirmed or unconfirmed"},
		{[]cond{{"field": "kind", "is": "advert"}}, "newsletter, reply, invoice"},
		{[]cond{{"field": "kind", "contains": "invoice"}}, "either is or is_not"},
		{[]cond{{"field": "kind", "is": "invoice", "is_not": "newsletter"}}, "either is or is_not"},
		{[]cond{{"field": "subject", "is": "Rechnung"}}, "has contains"},
		{[]cond{{"field": "replyTo", "contains": "other"}}, "from, sender_domain, to, subject, kind, sender_check, mail_date, older_than_days, read_status"},
		{[]cond{{"field": "older_than_days", "is": "30"}}, "every mail that stays"},
		{[]cond{{"field": "older_than_days", "is": "30"}, gelesen}, "every mail that stays"},
		{[]cond{{"field": "older_than_days", "contains": "30"}}, "number of days"},
		{[]cond{{"field": "subject", "contains": "Angebot"}, {"field": "older_than_days", "is": "30d"}}, "1 "},
		{[]cond{{"field": "sender_domain", "contains": "rewe.de"}}, "sender_domain has is"},
		{[]cond{{"field": "sender_domain", "is": "ebon@rewe.de"}}, "Domain"},
		{[]cond{{"field": "mail_date", "is": "24h"}}, "ahead or back"},
		{[]cond{gelesen}, "every mail sooner or later"},
		{[]cond{rechnung, gelesen}, "sender_check"},
		{[]cond{{"field": "read_status", "is_not": "read"}}, "read or unread"},
	} {
		if a := rufe(cs, "create_rule", create(c.conditions...)); !a.fehler || !strings.Contains(a.text, c.want) {
			t.Errorf("%v: %+v", c.conditions, a)
		}
	}
	if len(f.anfragen()) != 0 {
		t.Fatal("asked for what is refused")
	}

	// Both wait until they are read, the receipt too, which another rule sorts otherwise; the backup does not say what was read
	for _, c := range []struct {
		from, is string
		held     any
	}{{"ebon@rewe.de", "read", 1.0}, {"ebon@rewe.de", "unread", nil}, {"oma@", "read", 1.0}} {
		m := f.ok(cs, "preview_rule", map[string]any{"conditions": []cond{{"field": "from", "contains": c.from}, {"field": "read_status", "is": c.is}}})
		if m["mails_it_catches"] != 1.0 || !strings.HasSuffix(fmt.Sprint(m["read_status"]), "counted as "+c.is+" here.") || m["warnings"] != nil || m["wait_in_the_inbox_while_unread"] != c.held {
			t.Errorf("%+v: %v", c, m)
		}
	}

	// Old mails by their date: the receipt is sorted by another rule long before
	m := f.ok(cs, "preview_rule", map[string]any{"conditions": []cond{{"field": "from", "contains": "ebon@rewe.de"}, {"field": "older_than_days", "is": "2"}}})
	if m["mails_it_catches"] != 1.0 || m["not_old_enough_yet"] != 0.0 || len(m["rules_that_sort_them_before_they_are_old_enough"].([]any)) != 1 || m["warnings"] != nil {
		t.Errorf("old ones: %v", m)
	}

	// A domain, but not the end of one
	for domain, n := range map[string]float64{"rewe.de": 1, "ewe.de": 0} {
		if m := f.ok(cs, "preview_rule", map[string]any{"conditions": []cond{{"field": "sender_domain", "is": domain}}}); m["mails_it_catches"] != n || m["warnings"] != nil && n == 1 {
			t.Errorf("%s: %v", domain, m)
		}
	}

	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, "create_rule", create(bestaetigt, gelesen, rechnung)) }()
	if _, x := f.frei("once"); !strings.Contains(fmt.Sprint(x["nachher"]), "invoice") || x["treffer"] == nil {
		t.Errorf("on the page: %v", x)
	}
	a := <-ch
	if a.fehler {
		t.Fatal(a.text)
	}
	r := jsonOf(t, stringBytes(a.text))["rule"].(map[string]any)
	if got := fmt.Sprint(r["conditions"]); got != "[map[field:read_status is:read] map[field:kind is:invoice] map[field:sender_check is:confirmed]]" {
		t.Errorf("conditions: %s", got)
	}

	id := r["id"].(string)
	if a := rufe(cs, "change_rule", map[string]any{"id": id, "conditions": []cond{rechnung}}); !a.fehler || !strings.Contains(a.text, "weak sign") {
		t.Errorf("changed into a weak one: %+v", a)
	}
	// Made so by the owner: a change that leaves it weak is refused as well, deleting it is not
	if w := do(f.h, "PUT", "/api/regeln/eigene/"+id, fmt.Sprintf(`{"folder":"rechnungen","account":%q,"conditions":[{"field":"kind","value":"invoice"}]}`, f.info), true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if a := rufe(cs, "change_rule", map[string]any{"id": id, "target_folder": "5 Lesen"}); !a.fehler || !strings.Contains(a.text, "weak sign") {
		t.Errorf("a weak one elsewhere: %+v", a)
	}
	if len(f.anfragen()) != 0 {
		t.Fatal("asked for what is refused")
	}
	go func() { ch <- rufe(cs, "delete_rule", map[string]any{"id": id}) }()
	f.frei("once")
	if a := <-ch; a.fehler {
		t.Errorf("deleting: %+v", a)
	}
}

// What the owner moved by hand is nobody else's to undo, and nothing of it is told.
func TestAgentVonHand(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	_, token := f.agent("Claude Code", `,"noPasskey":true`)
	cs := f.sitzung(token)
	id := f.ok(cs, "dry_run", nil)["dry_run_id"].(string)
	f.ok(cs, "apply_dry_run", map[string]any{"dry_run_id": id})
	log := filepath.Join(f.h.s.StateDir, "moves.jsonl")
	line := strings.Split(strings.TrimSpace(f.lies(log)), "\n")[0]
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	m["runId"], m["rule"] = "2026-06-02T08:00:00.000Z", sorter.ManualRule
	b, _ := json.Marshal(m)
	os.WriteFile(log, append([]byte(f.lies(log)), append(b, '\n')...), 0o600)
	if m := f.ok(cs, "list_runs", nil); m["total"] != 1.0 {
		t.Errorf("list_runs: %v", m)
	}
	if a := rufe(cs, "undo_run", map[string]any{"account": f.info, "run_id": "2026-06-02T08:00:00.000Z"}); !a.fehler || !strings.Contains(a.text, "by hand") {
		t.Errorf("undoes what the owner did: %+v", a)
	}
}
