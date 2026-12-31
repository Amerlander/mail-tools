package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mail-tools/internal/agents"
	"mail-tools/internal/agents/agentstest"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// The access for agents over the real address with the client of the library: two accounts of which the agent has one, with
// spam and trash in both.

const seite4780 = "http://localhost:4780"

type agentTest struct {
	*testing.T
	h             *Server
	url           string
	key           *agentstest.Key
	info, privat  string // account names
	infoIMAP      *imaptest.Server
	privatIMAP    *imaptest.Server
	letzteAntwort string
}

func agentServer(t *testing.T) *agentTest {
	t.Helper()
	h, _ := backupServer(t)
	f := &agentTest{T: t, h: h, key: agentstest.New(t, seite4780)}
	account := func(user string) (string, *imaptest.Server) {
		s := imaptest.Start(t, imaptest.Options{User: user})
		s.Create(t, "Spam")
		s.Create(t, "Papierkorb")
		s.Create(t, "Kunden")
		w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":%q,"host":"127.0.0.1","port":%d,"method":"sort-server"}`, user, s.Port), true)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		name := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
		if w := do(h, "POST", "/api/konten/"+name+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), true); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return name, s
	}
	f.info, f.infoIMAP = account("info@beispiel.de")
	f.privat, f.privatIMAP = account("privat@beispiel.de")
	f.infoIMAP.Add(t, "INBOX", mailRaw(1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	f.infoIMAP.Add(t, "INBOX", mailRaw(2, "Oma <oma@example.org>", "Kuchen am Sonntag"))
	f.infoIMAP.Add(t, "Kunden", mailRaw(3, "Berger <berger@example.org>", "Angebot Kuchen"))
	f.infoIMAP.Add(t, "Spam", mailRaw(4, "GEHEIM Spam <x@spam.example>", "Kuchen GEHEIM gewonnen"))
	f.infoIMAP.Add(t, "Papierkorb", mailRaw(5, "GEHEIM Weg <y@example.org>", "Kuchen GEHEIM weg"))
	f.privatIMAP.Add(t, "INBOX", mailRaw(6, "GEHEIM Arzt <arzt@example.org>", "Kuchen GEHEIM Befund"))
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/mcp"
	return f
}

// signiert sends a request of the page and signs what comes back, as often as it is asked.
func (f *agentTest) signiert(method, path, body string) map[string]any {
	f.Helper()
	w := do(f.h, method, path, body, true)
	for range 3 {
		if w.Code != 200 {
			f.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		m := jsonOf(f.T, w.Body)
		sig, ok := m["signatur"].(map[string]any)
		if !ok {
			return m
		}
		signed := f.key.Sign
		if sig["create"] == true {
			signed = f.key.Create
		}
		w = do(f.h, "POST", "/api/passkeys/signatur/"+sig["id"].(string), string(signed(f, sig["publicKey"])), true)
	}
	f.Fatal("no end of signatures")
	return nil
}

func (f *agentTest) passkey() { f.Helper(); f.signiert("POST", "/api/passkeys", "") }

func (f *agentTest) an(on bool) {
	f.Helper()
	if w := do(f.h, "PUT", "/api/agenten", fmt.Sprintf(`{"enabled":%v}`, on), true); w.Code != 200 {
		f.Fatalf("%d %s", w.Code, w.Body)
	}
}

// agent with the account „info“.
func (f *agentTest) agent(name, extra string) (id, token string) {
	f.Helper()
	m := f.signiert("POST", "/api/agenten", fmt.Sprintf(`{"name":%q,"accounts":[%q]%s}`, name, f.info, extra))
	return m["id"].(string), m["token"].(string)
}

// mitToken sends the token, and as Host the address the program really has.
type mitToken struct{ token string }

func (m mitToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "localhost:4780"
	r.Header.Set("Authorization", "Bearer "+m.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (f *agentTest) verbinde(token string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: f.url, MaxRetries: -1, HTTPClient: &http.Client{Transport: mitToken{token}}}, nil)
}

func (f *agentTest) sitzung(token string) *mcp.ClientSession {
	f.Helper()
	cs, err := f.verbinde(token)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { cs.Close() })
	return cs
}

type antwort struct {
	text   string
	fehler bool
}

func rufe(cs *mcp.ClientSession, tool string, args map[string]any) antwort {
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return antwort{err.Error(), true}
	}
	a := antwort{fehler: r.IsError}
	for _, c := range r.Content {
		a.text += c.(*mcp.TextContent).Text
	}
	return a
}

// ok: the result of a call that has to work.
func (f *agentTest) ok(cs *mcp.ClientSession, tool string, args map[string]any) map[string]any {
	f.Helper()
	a := rufe(cs, tool, args)
	if a.fehler {
		f.Fatalf("%s: %s", tool, a.text)
	}
	f.letzteAntwort = a.text
	var m map[string]any
	if err := json.Unmarshal([]byte(a.text), &m); err != nil {
		f.Fatalf("%s: %s", tool, a.text)
	}
	return m
}

// nach: what search_mails is asked for, in the account of the agent.
func (f *agentTest) nach(queries ...string) map[string]any {
	return map[string]any{"accounts": []string{f.info}, "queries": queries}
}

func (f *agentTest) anfragen() []map[string]any {
	f.Helper()
	var o struct{ Anfragen []map[string]any }
	if err := json.Unmarshal(do(f.h, "GET", "/api/anfragen", "", true).Body.Bytes(), &o); err != nil {
		f.Fatal(err)
	}
	return o.Anfragen
}

func (f *agentTest) anfrage() map[string]any {
	f.Helper()
	var l []map[string]any
	warteBis(f.T, "the call that is to be approved", func() (any, bool) { l = f.anfragen(); return l, len(l) > 0 })
	return l[0]
}

// neustart: the agents as after a restart of the program; from now on a call waits this long for its approval.
func (f *agentTest) neustart(wait time.Duration) {
	f.h.s.Agents = agents.New(agents.Config{Dir: filepath.Dir(f.h.s.Accounts.File), Origin: seite4780, Wait: wait})
}

// nichtFreigegeben: how long a call waits that nobody approves.
const nichtFreigegeben = 50 * time.Millisecond

func mails(m map[string]any) []map[string]any {
	l, _ := m["mails"].([]any)
	out := make([]map[string]any, len(l))
	for i, x := range l {
		out[i], _ = x.(map[string]any)
	}
	return out
}

func TestAgentFreigabe(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	id, token := f.agent("Claude Code", "")
	cs := f.sitzung(token)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 19 {
		t.Fatalf("tools: %+v %v", tools, err)
	}
	if _, warnung := json.Marshal(tools); warnung != nil {
		t.Error(warnung)
	}

	// The call waits for the owner, the page shows exactly what is wanted
	ch := make(chan antwort, 1)
	suche := f.nach("Kuchen")
	go func() { ch <- rufe(cs, "search_mails", suche) }()
	q := f.anfrage()
	if q["agent"] != "Claude Code" || q["title"] != "In deinen Mails suchen?" || !strings.Contains(fmt.Sprint(q["details"]), "Kuchen") {
		t.Errorf("request: %v", q)
	}
	f.signiert("POST", "/api/anfragen/"+q["id"].(string), `{"antwort":"free"}`)
	if a := <-ch; a.fehler || !strings.Contains(a.text, "Kuchen am Sonntag") {
		t.Fatalf("after the approval: %+v", a)
	}

	// Within the hour it goes on without asking, also for another tool of the toolset
	hits := mails(f.ok(cs, "search_mails", f.nach("Kuchen Sonntag")))
	m := f.ok(cs, "read_mail", map[string]any{"id": hits[0]["id"]})
	if m["subject"] != "Kuchen am Sonntag" || !strings.Contains(m["text"].(string), "Hallo") || m["note"] == nil {
		t.Errorf("the mail: %v", m)
	}
	if len(f.anfragen()) != 0 {
		t.Error("asked within the hour")
	}

	// „Jetzt sperren“, off, removed: refused, each with its reason
	start(t, f.h, "/api/agenten/"+id+"/sperren", "")
	f.neustart(nichtFreigegeben)
	if a := rufe(cs, "search_mails", suche); !a.fehler || !strings.Contains(a.text, "not approved") {
		t.Errorf("after locking: %+v", a)
	}
	do(f.h, "POST", "/api/anfragen/"+f.anfrage()["id"].(string), `{"antwort":"deny"}`, true)
	f.neustart(geduld)
	go func() { ch <- rufe(cs, "search_mails", suche) }()
	do(f.h, "POST", "/api/anfragen/"+f.anfrage()["id"].(string), `{"antwort":"deny"}`, true)
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "declined") {
		t.Errorf("declined: %+v", a)
	}
	f.an(false)
	if a := rufe(cs, "search_mails", suche); !a.fehler || !strings.Contains(a.text, "switched off") {
		t.Errorf("switched off: %+v", a)
	}
	f.an(true)
	if w := do(f.h, "DELETE", "/api/agenten/"+id, "", true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if a := rufe(cs, "search_mails", suche); !a.fehler {
		t.Errorf("removed: %+v", a)
	}

	// Every call is in the log, without sender or subject
	log := do(f.h, "GET", "/api/agenten/protokoll", "", true).Body.String()
	for _, how := range []string{`"how":"unlock"`, `"how":"free"`, `"how":"timeout"`, `"how":"denied"`, `"how":"refused"`, "Suche: Kuchen"} {
		if !strings.Contains(log, how) {
			t.Errorf("not in the log: %s", how)
		}
	}
	if strings.Contains(log, "Oma") || strings.Contains(log, "am Sonntag") {
		t.Errorf("out of a mail in the log: %s", log)
	}
}

// An agent knows its accounts and what the owner says about them before it asks for anything, and hears why the owner declines.
func TestAgentKontoInfo(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", "")
	const info, grund = "Hier sind nur meine eigenen Konten.", "Der Verein hat ein eigenes Postfach."
	const arbeit, privat = "nur Arbeit", "alles Private"
	konten, err := f.h.s.Accounts.List()
	if err != nil {
		t.Fatal(err)
	}
	notes := map[string]string{}
	for _, k := range konten {
		notes[k.Name] = privat
	}
	notes[f.info] = arbeit
	b, _ := json.Marshal(map[string]any{"note": info, "accountNotes": notes})
	if w := do(f.h, "PUT", "/api/agenten", string(b), true); w.Code != 200 || jsonOf(t, w.Body)["note"] != info || !f.h.s.Agents.Enabled() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	was := func() (anleitung, suche string) {
		t.Helper()
		cs := f.sitzung(token)
		tools, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range tools.Tools {
			if x.Name == "search_mails" {
				suche = x.Description
			}
		}
		return cs.InitializeResult().Instructions, suche
	}
	anleitung, suche := was()
	for what, text := range map[string]string{"instructions": anleitung, "search_mails": suche} {
		if !strings.Contains(text, f.info+" (info@beispiel.de") || !strings.Contains(text, info) || !strings.Contains(text, "“"+arbeit+"”") ||
			strings.Contains(text, "privat@beispiel.de") || strings.Contains(text, privat) {
			t.Errorf("%s: %s", what, text)
		}
		if len(text) > 2000 { // Claude Code cuts what is longer
			t.Errorf("%s: %d characters", what, len(text))
		}
	}
	if len(f.anfragen()) != 0 {
		t.Error("asked for that")
	}

	ch := make(chan antwort, 2)
	cs := f.sitzung(token)
	const weshalb = "Ich suche die Belege für das Inventar."
	for _, q := range []string{"Vereinsheim", "Satzung"} {
		go func() {
			ch <- rufe(cs, "search_mails", map[string]any{"accounts": []string{f.info}, "queries": []string{q}, "reason": weshalb + "\n"})
		}()
	}
	var l []map[string]any
	warteBis(t, "both searches", func() (any, bool) { l = f.anfragen(); return l, len(l) == 2 })
	if l[0]["reason"] != weshalb || strings.Contains(fmt.Sprint(l[0]["details"]), weshalb) {
		t.Errorf("why it asks: %v", l[0])
	}
	if w := do(f.h, "POST", "/api/anfragen/"+l[0]["id"].(string), fmt.Sprintf(`{"antwort":"deny","hinweis":%q,"alle":true}`, grund), true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for range 2 {
		if a := <-ch; !a.fehler || !strings.Contains(a.text, "declined") || !strings.Contains(a.text, grund) {
			t.Errorf("%+v", a)
		}
	}

	if log := do(f.h, "GET", "/api/agenten/protokoll", "", true).Body.String(); strings.Contains(log, weshalb) {
		t.Errorf("the words of the agent in the log: %s", log)
	}

	f.an(false)
	if a, s := was(); strings.Contains(a+s, "beispiel.de") || strings.Contains(a+s, info) {
		t.Errorf("switched off: %s %s", a, s)
	}
}

// The accounts an agent has it may list without asking, to choose where to search; the request then shows the chosen mailboxes, all
// searches and the period, each for itself.
func TestAgentSucheAnfrage(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	m := f.signiert("POST", "/api/agenten", fmt.Sprintf(`{"name":"Claude Code","accounts":[%q,%q]}`, f.info, f.privat))
	cs := f.sitzung(m["token"].(string))
	if l := f.ok(cs, "list_accounts", nil)["accounts"].([]any); len(l) != 2 || len(f.anfragen()) != 0 {
		t.Fatalf("the accounts: %v, asked: %v", l, f.anfragen())
	}
	if a := rufe(cs, "search_mails", map[string]any{"accounts": []string{}, "queries": []string{"Kuchen"}}); !a.fehler || !strings.Contains(a.text, f.privat) {
		t.Errorf("without accounts: %+v", a)
	}
	if a := rufe(cs, "search_mails", map[string]any{"queries": []string{"Kuchen"}}); !a.fehler || !strings.Contains(a.text, "accounts") {
		t.Errorf("without the word accounts: %+v", a)
	}
	if a := rufe(cs, "search_mails", f.nach(strings.Split("a b c d e f g h i j k", " ")...)); !a.fehler || !strings.Contains(a.text, "At most 10") {
		t.Errorf("too many searches: %+v", a)
	}
	details := func(args map[string]any) map[string]agents.Detail {
		t.Helper()
		ch := make(chan antwort, 1)
		go func() { ch <- rufe(cs, "search_mails", args) }()
		q := f.anfrage()
		b, _ := json.Marshal(q["details"])
		var l []agents.Detail
		if err := json.Unmarshal(b, &l); err != nil {
			t.Fatal(err)
		}
		f.signiert("POST", "/api/anfragen/"+q["id"].(string), `{"antwort":"once"}`)
		if a := <-ch; a.fehler {
			t.Errorf("%v: %s", args, a.text)
		}
		out := map[string]agents.Detail{}
		for _, d := range l {
			out[d.Label] = d
		}
		return out
	}
	d := details(map[string]any{"accounts": []string{f.info, f.info}, "queries": []string{" Angebot  Kuchen ", "offer", "offer", ""}, "from_date": "2026-01-01", "to_date": "2026-03-31"})
	if s := d["Suche nach"]; !slices.Equal(s.Values, []string{"Angebot Kuchen", "offer"}) || !s.Or {
		t.Errorf("searches: %+v", d)
	}
	if k := d["Postfach"]; !slices.Equal(k.Values, []string{"info@beispiel.de"}) || k.Note != "1 von 2" || d["Zeitraum"].Value != "01.01.2026 bis 31.03.2026" {
		t.Errorf("mailbox and period: %+v", d)
	}
	if d := details(map[string]any{"accounts": []string{f.privat, f.info}}); !slices.Equal(d["Postfächer"].Values, []string{"info@beispiel.de", "privat@beispiel.de"}) ||
		d["Postfächer"].Note != "alle 2" || d["Zeitraum"].Note != "ohne Grenze" {
		t.Errorf("all of them, without a period: %+v", d)
	}
}

// A request names the mailboxes that are closed to the agent, to the owner alone. Once they open one, the agent is told to look again.
func TestAgentGesperrtePostfaecher(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	id, token := f.agent("Claude Code", "")
	cs := f.sitzung(token)
	ch := make(chan antwort, 1)
	go func() { ch <- rufe(cs, "search_mails", f.nach("Kuchen")) }()
	q := f.anfrage()
	l := q["details"].([]any)
	if q["agentId"] != id || !slices.ContainsFunc(l, func(x any) bool {
		d := x.(map[string]any)
		return d["label"] == "Gesperrt" && d["locked"] == true && fmt.Sprint(d["values"]) == "[privat@beispiel.de]"
	}) {
		t.Errorf("the request: %v", q)
	}
	f.signiert("PATCH", "/api/agenten/"+id, fmt.Sprintf(`{"accounts":[%q,%q]}`, f.info, f.privat))
	if a := <-ch; !a.fehler || !strings.Contains(a.text, "list_accounts") || strings.Contains(a.text, "privat") {
		t.Errorf("after the change: %+v", a)
	}
	if l := f.ok(cs, "list_accounts", nil)["accounts"].([]any); len(l) != 2 || len(f.anfragen()) != 0 {
		t.Errorf("the accounts now: %v", l)
	}
}

// An approval opens the mailboxes of its request alone. A call for another one asks anew, and one that names none is about all it would look
// into: the mailboxes of the agent, or those a dry run takes.
func TestAgentFreigabeJePostfach(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	neu := func(name, extra string) *mcp.ClientSession {
		t.Helper()
		m := f.signiert("POST", "/api/agenten", fmt.Sprintf(`{"name":%q,"accounts":[%q,%q]%s}`, name, f.info, f.privat, extra))
		return f.sitzung(m["token"].(string))
	}
	cs := neu("Claude Code", `,"choice":"hour"`)
	// asks: the call waits for an approval that would open these mailboxes; it gets the answer
	asks := func(wie, tool string, args map[string]any, konten ...string) {
		t.Helper()
		ch := make(chan antwort, 1)
		go func() { ch <- rufe(cs, tool, args) }()
		q := f.anfrage()
		if got := fmt.Sprint(q["accounts"]); got != fmt.Sprint(konten) || q["all"] != (len(konten) == 2) {
			t.Errorf("%s %v would open %s, all: %v", tool, args, got, q["all"])
		}
		f.signiert("POST", "/api/anfragen/"+q["id"].(string), fmt.Sprintf(`{"antwort":%q}`, wie))
		if a := <-ch; a.fehler {
			t.Errorf("%s: %s", tool, a.text)
		}
	}
	free := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		m := f.ok(cs, tool, args)
		if n := len(f.anfragen()); n != 0 {
			t.Errorf("%s %v asked", tool, args)
		}
		return m
	}
	info, privat := map[string]any{"account": f.info}, map[string]any{"account": f.privat}

	asks("free", "search_mails", f.nach("Kuchen"), f.info)
	hits := mails(free("search_mails", f.nach("Kuchen Sonntag")))
	free("read_mail", map[string]any{"id": hits[0]["id"]})
	free("list_rules", info)
	free("create_rule", map[string]any{"account": f.info, "conditions": bedingung("subject", "Kuchen"), "target_folder": "5 Lesen"})

	// Whatever is about the other one asks, also through the id of a mail or a rule for all
	befund, err := f.h.s.Search.ScopedSearch(search.NewScope([]string{f.privat}), search.Params{})
	if err != nil || len(befund.Hits) != 1 {
		t.Fatal(befund, err)
	}
	asks("once", "read_mail", map[string]any{"id": befund.Hits[0].Ref}, f.privat)
	asks("once", "search_mails", map[string]any{"accounts": []string{f.info, f.privat}, "queries": []string{"Kuchen"}}, f.info, f.privat)
	asks("once", "list_rules", nil, f.info, f.privat)
	asks("once", "list_runs", nil, f.info, f.privat)
	asks("once", "list_folders", privat, f.privat)
	asks("once", "create_rule", map[string]any{"conditions": bedingung("subject", "Angebot"), "target_folder": "5 Lesen"}, f.info, f.privat)

	// A dry run by itself takes only the accounts sorted on the server, and only those are asked for
	asks("once", "dry_run", nil, f.info, f.privat)
	if w := do(f.h, "PATCH", "/api/konten/"+f.privat, `{"method":"backup"}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m := free("dry_run", nil)
	if l := m["accounts"].([]any); len(l) != 1 || l[0].(map[string]any)["account"] != f.info {
		t.Errorf("the dry run: %v", m)
	}
	free("dry_run_mails", map[string]any{"dry_run_id": m["dry_run_id"]})
	free("apply_dry_run", map[string]any{"dry_run_id": m["dry_run_id"]})
}

// No tool lets an agent see another account, spam or trash, whatever it asks for.
func TestAgentGrenzen(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	start(t, f.h, "/api/regeln/eigene", fmt.Sprintf(`{"folder":"posteingang","account":%q,"conditions":[{"field":"subject","value":"GEHEIM"}]}`, f.privat))
	start(t, f.h, "/api/regeln/eigene", `{"folder":"posteingang","conditions":[{"field":"subject","value":"Angebot"}]}`)
	_, token := f.agent("Codex", `,"noPasskey":true`)
	cs := f.sitzung(token)

	sieh := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		a := rufe(cs, tool, args)
		if strings.Contains(a.text, "GEHEIM") || strings.Contains(a.text, "spam.example") || strings.Contains(a.text, `"account":"`+f.privat) {
			t.Errorf("%s %v shows too much: %s", tool, args, a.text)
		}
		var m map[string]any
		json.Unmarshal([]byte(a.text), &m)
		return m
	}
	if m := sieh("list_accounts", nil); len(m["accounts"].([]any)) != 1 {
		t.Errorf("accounts: %v", m)
	}
	if m := sieh("list_folders", nil); strings.Contains(strings.ToLower(fmt.Sprint(m)), "spam") || strings.Contains(fmt.Sprint(m), "Papierkorb") || !strings.Contains(fmt.Sprint(m), "Kunden") {
		t.Errorf("folders: %v", m)
	}
	if m := sieh("search_mails", f.nach("Kuchen")); m["total"] != 2.0 {
		t.Errorf("two of the five: %v", m)
	}
	if m := sieh("search_mails", f.nach("Kuchen gewonnen")); m["total"] != 0.0 || strings.Contains(strings.ToLower(fmt.Sprint(m)), "spam") {
		t.Errorf("learns of hidden spam: %v", m)
	}
	if m := sieh("search_mails", f.nach("Angebot", "Kuchen Sonntag", "GEHEIM")); m["total"] != 2.0 {
		t.Errorf("several searches at once: %v", m)
	}
	if m := sieh("search_mails", f.nach()); m["total"] != 3.0 {
		t.Errorf("the newest: %v", m)
	}
	sieh("search_mails", map[string]any{"accounts": []string{f.info}, "folder": "Spam"})
	sieh("search_mails", f.nach("GEHIEM"))
	for _, tool := range []string{"search_mails", "list_folders", "list_rules", "preview_rule", "dry_run", "senders_without_rule", "fetch_new_mails"} {
		args := map[string]any{"account": f.privat}
		switch tool {
		case "preview_rule":
			args["conditions"] = bedingung("subject", "Kuchen")
		case "search_mails":
			args = map[string]any{"accounts": []string{f.info, f.privat}}
		}
		if a := rufe(cs, tool, args); !a.fehler || !strings.Contains(a.text, "no account") {
			t.Errorf("%s for another account: %+v", tool, a)
		}
	}

	// Reading by number: right number and mark, but not allowed
	alle, err := f.h.s.Search.ScopedSearch(search.NewScope([]string{f.privat}), search.Params{})
	if err != nil || len(alle.Hits) != 1 {
		t.Fatal(alle, err)
	}
	for _, id := range []string{alle.Hits[0].Ref, fmt.Sprint(alle.Hits[0].ID), "1", "2", "3", "4", "5", "6"} {
		if a := rufe(cs, "read_mail", map[string]any{"id": id}); !a.fehler || !strings.Contains(a.text, "no such mail") {
			t.Errorf("reads %s: %s", id, a.text)
		}
	}

	if m := sieh("list_rules", nil); m["total"] != 1.0 {
		t.Errorf("rules: %v", m)
	}
	if m := sieh("list_rules", map[string]any{"which": "all"}); m["total"].(float64) < 50 || m["next_offset"] != 50.0 {
		t.Errorf("all rules: %v of them, next %v", m["total"], m["next_offset"])
	}
	if m := sieh("preview_rule", map[string]any{"conditions": bedingung("subject", "Kuchen")}); m["mails_it_catches"] != 2.0 || m["warnings"] != nil {
		t.Errorf("preview: %v", m)
	}
	// A weak rule may be tried; how many of the senders the user knows is not told
	if m := sieh("preview_rule", map[string]any{"conditions": []map[string]any{{"field": "kind", "is_not": "newsletter"}}}); m["mails_it_catches"] != 3.0 || !strings.Contains(fmt.Sprint(m["warnings"]), "refuse to save") || strings.Contains(fmt.Sprint(m), "known") {
		t.Errorf("preview of a weak rule: %v", m)
	}

	// The account sorts its spam, too: not for an agent
	b, _ := os.ReadFile(f.h.s.Accounts.File)
	var konten map[string]map[string]any
	json.Unmarshal(b, &konten)
	konten[f.info]["sorter"].(map[string]any)["sources"] = []string{"INBOX", "Spam", "Papierkorb"}
	b, _ = json.Marshal(konten)
	os.WriteFile(f.h.s.Accounts.File, b, 0o644)
	m := sieh("dry_run", nil)
	k := m["accounts"].([]any)[0].(map[string]any)
	if k["would_move"] != 1.0 || k["stay"] != 1.0 {
		t.Errorf("dry run: %v", m)
	}
	id := m["dry_run_id"].(string)
	if l := mails(sieh("dry_run_mails", map[string]any{"dry_run_id": id})); len(l) != 1 || l[0]["subject"] != "Dein REWE eBon vom 12.10." {
		t.Errorf("mails of the dry run: %v", l)
	}
	if l := mails(sieh("dry_run_mails", map[string]any{"dry_run_id": id, "stay": true})); len(l) != 1 || l[0]["why"] != "no rule applies" {
		t.Errorf("mails that stay: %v", l)
	}

	m = sieh("senders_without_rule", nil)
	k = m["accounts"].([]any)[0].(map[string]any)
	if l := k["senders"].([]any); len(m["accounts"].([]any)) != 1 || k["mails_without_rule"] != 1.0 || len(l) != 1 || l[0].(map[string]any)["address"] != "oma@example.org" ||
		fmt.Sprint(l[0].(map[string]any)["subjects"]) != "[Kuchen am Sonntag]" {
		t.Errorf("senders without a rule: %v", m)
	}

	// Its dry run belongs to it: neither the page nor another agent may use it
	if w := do(f.h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", true); w.Code != 404 {
		t.Errorf("the page lists it: %d", w.Code)
	}
	if w := do(f.h, "POST", "/api/sorter/apply", `{"dryRunId":"`+id+`"}`, true); w.Code != 400 {
		t.Errorf("the page applies it: %d %s", w.Code, w.Body)
	}
	if j := jsonOf(t, do(f.h, "GET", "/api/sorter/job", "", true).Body); j["agent"] != "Codex" {
		t.Errorf("whose dry run: %v", j["agent"])
	}
	_, anderes := f.agent("Claude Code", `,"noPasskey":true`)
	if a := rufe(f.sitzung(anderes), "dry_run_mails", map[string]any{"dry_run_id": id}); !a.fehler {
		t.Errorf("another agent reads it: %s", a.text)
	}
	start(t, f.h, "/api/sorter/run", `{}`)
	eigener := warte(t, f.h)["dryRunId"].(string)
	if a := rufe(cs, "dry_run_mails", map[string]any{"dry_run_id": eigener}); !a.fehler {
		t.Errorf("an agent reads that of the page: %s", a.text)
	}
	for range 3 {
		sieh("dry_run", nil)
	}
	if a := rufe(cs, "dry_run_mails", map[string]any{"dry_run_id": id}); !a.fehler {
		t.Error("an agent piles up dry runs")
	}
}

// Many mails, one answer: by sender, the newest subjects, without the senders the owner has hidden. People come out in TestLeuteBrauchenKeineRegel.
func TestOhneRegel(t *testing.T) {
	at := func(day int) *time.Time { d := time.Date(2026, 10, day, 8, 0, 0, 0, time.UTC); return &d }
	var list []sorter.Mail
	for i := range 9 {
		list = append(list, sorter.Mail{From: "Kurse <Kurse@example.org>", Subject: fmt.Sprintf("Kurs %d", i/2), Date: at(1 + i)})
	}
	list = append(list, sorter.Mail{From: "oma@example.org", Subject: "Sonntag?", Date: at(20)}, sorter.Mail{From: "Weg <weg@example.org>", Date: at(21)}, sorter.Mail{From: "Weg <weg@example.org>"}, sorter.Mail{})
	l, people := ohneRegel(list, []AusgeblendeterAbsender{{Address: "WEG@example.org"}}, nil)
	if len(l) != 2 || people != 0 || l[0].Address != "kurse@example.org" || l[0].Name != "Kurse" || l[0].Mails != 9 || l[0].Newest != "2026-10-09" || !slices.Equal(l[0].Subjects, []string{"Kurs 4", "Kurs 3", "Kurs 2"}) {
		t.Errorf("%+v", l[0])
	}
	if l[1].Address != "oma@example.org" || l[1].Mails != 1 {
		t.Errorf("%+v", l[1])
	}
}

// Connecting an agent: done once it has come in and called something, and with it the step of „Nächste Schritte“.
func TestAgentSchritt(t *testing.T) {
	f := agentServer(t)
	schritt := func() agentSchritt {
		return *hol[struct{ Schritt *agentSchritt }](t, f.h, "GET", "/api/agenten?schritt=1", "", 200).Schritt
	}
	if a := schritt(); a.Done || !a.Ready || a.Inbox != 3 || a.At == "" || a.Name != "" {
		t.Errorf("before: %+v", a)
	}
	if m := jsonOf(t, do(f.h, "GET", "/api/agenten", "", true).Body); m["schritt"] != nil {
		t.Errorf("not asked for: %v", m["schritt"])
	}
	f.an(true)
	read, _ := f.agent("Codex", `,"choice":"read"`)
	if w := do(f.h, "PATCH", "/api/agenten/"+read, `{"choice":"alles"}`, true); w.Code != 400 {
		t.Errorf("an unknown choice: %d", w.Code)
	}
	if w := do(f.h, "DELETE", "/api/agenten/"+read, "", true); w.Code != 200 {
		t.Errorf("%d", w.Code)
	}
	id, _ := f.agent("Claude Code", `,"choice":"suggest"`) // as agentschritt.js does
	if st := do(f.h, "GET", "/api/agenten", "", true).Body.String(); !strings.Contains(st, `"choice":"suggest"`) || !strings.Contains(st, `"label":"Vorschlagen"`) {
		t.Errorf("the page does not learn the choice: %s", st)
	}
	token := f.signiert("POST", "/api/agenten/"+id+"/befehl", "")["token"].(string)
	cs := f.sitzung(token)
	tools := []string{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools = append(tools, tool.Name)
	}
	for _, name := range []string{"senders_without_rule", "create_rule", "apply_dry_run", "create_draft"} {
		if !slices.Contains(tools, name) {
			t.Errorf("the step gives no %s: %v", name, tools)
		}
	}
	if a := rufe(cs, "list_folders", nil); !a.fehler {
		t.Error("let in without a passkey")
	}
	if a := schritt(); a.Done || a.Name != "Claude Code" {
		t.Errorf("refused: %+v", a)
	}
	f.passkey()
	if a := schritt(); !a.Done || a.Last == "" {
		t.Errorf("after a call: %+v", a)
	}
	st, err := f.h.s.Backup.GetStatus()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := f.h.s.blickSchritt(st); err != nil || b == nil || !b.Done || b.Agent != "Claude Code" || b.Last == "" { // „Posteingang ansehen lassen“, also without the assistant
		t.Errorf("on the overview: %+v, %v", b, err)
	}
	f.an(false)
	if schritt().Done {
		t.Error("done with the access off")
	}
}

func TestAgentNeueMails(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	_, token := f.agent("Claude Code", `,"noPasskey":true`)
	cs := f.sitzung(token)
	f.infoIMAP.Add(t, "INBOX", mailRaw(20, "Tante <tante@example.org>", "Streusel"))
	if a := rufe(cs, "fetch_new_mails", map[string]any{"delete_older_than_months": 12}); !a.fehler {
		t.Errorf("takes a deletion period: %s", a.text)
	}
	m := f.ok(cs, "fetch_new_mails", nil)
	if k := m["accounts"].([]any); len(k) != 1 || k[0].(map[string]any)["new_mails"] != 1.0 || m["searchable"] != true {
		t.Fatalf("%v", m)
	}
	if m := f.ok(cs, "search_mails", f.nach("Streusel")); m["total"] != 1.0 {
		t.Errorf("not found after fetching: %v", m)
	}
	if l := do(f.h, "GET", "/api/backup/job", "", true).Body.String(); !strings.Contains(l, `"agent":"Claude Code"`) || strings.Contains(l, `"clear"`) {
		t.Errorf("the job: %s", l)
	}
	// Something else is running: the usual message
	f.h.s.mu.Lock()
	f.h.s.kontoAktion = true
	f.h.s.mu.Unlock()
	if a := rufe(cs, "fetch_new_mails", nil); !a.fehler || !strings.Contains(a.text, "Einen Moment") {
		t.Errorf("busy: %+v", a)
	}
	f.h.s.mu.Lock()
	f.h.s.kontoAktion = false
	f.h.s.mu.Unlock()
}

func TestAgentZugang(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	_, token4 := f.agent("Claude Code", "")
	for what, tok := range map[string]string{"none": "", "that of the page": token, "a wrong one": token4 + "0"} {
		if cs, err := f.verbinde(tok); err == nil {
			cs.Close()
			t.Errorf("token %s opens /mcp", what)
		}
	}
	// Neither the cookie of the page opens /mcp nor the token of the agent the page
	if w := do(f.h, "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, true); w.Code != 403 {
		t.Errorf("/mcp with the cookie: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/api/agenten", nil)
	r.Host = "localhost:4780"
	r.Header.Set("Authorization", "Bearer "+token4)
	r.Header.Set("Cookie", "mt-4780="+strings.TrimPrefix(token4, "mta_"))
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("the page with the agent's token: %d", w.Code)
	}

	// Without a passkey the agent is refused, not let through. It only gets the list of its accounts
	cs := f.sitzung(token4)
	if a := rufe(cs, "list_folders", nil); !a.fehler || !strings.Contains(a.text, "passkey") {
		t.Errorf("without a passkey: %+v", a)
	}
	if m := f.ok(cs, "list_accounts", nil); len(m["accounts"].([]any)) != 1 {
		t.Errorf("its accounts: %v", m)
	}

	// A page at another port of localhost gets the cookie from the browser, but may change nothing
	fremd := func(method string, header ...string) int {
		r := httptest.NewRequest(method, "/api/agenten", strings.NewReader(`{"enabled":true}`))
		r.Host = "localhost:4780"
		r.Header.Set("Cookie", "mt-4780="+token)
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		return w.Code
	}
	if c := fremd("PUT", "Sec-Fetch-Site", "same-site", "Origin", "http://localhost:5173"); c != 403 {
		t.Errorf("another port: %d", c)
	}
	if c := fremd("PUT", "Origin", "http://localhost:5173"); c != 403 {
		t.Errorf("another port, an old browser: %d", c)
	}
	if c := fremd("PUT", "Sec-Fetch-Site", "same-origin", "Origin", seite4780); c != 200 {
		t.Errorf("the own page: %d", c)
	}

	// From the old address to the one passkeys work at
	if w := do(f.h, "GET", "/localhost?tab=agenten", "", true); w.Code != 302 || w.Header().Get("Location") != seite4780+"/?token="+token+"&tab=agenten" {
		t.Errorf("%d %s", w.Code, w.Header().Get("Location"))
	}
	if w := do(f.h, "GET", "/localhost", "", false); w.Code != 401 {
		t.Errorf("the token for anybody: %d", w.Code)
	}
	// There the browser says that it comes from another address, and would leave out the cookie after a redirect
	r = httptest.NewRequest("GET", "/?token="+token+"&tab=agenten", nil)
	r.Host = "localhost:4780"
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Set-Cookie") == "" || !strings.Contains(w.Body.String(), `url=/#agenten"`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// A signature made on the page of another program with the same passkey, one used before and a wrong one open nothing.
func TestAgentSignaturen(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	id, token := f.agent("Claude Code", "")
	cs := f.sitzung(token)
	f.neustart(nichtFreigegeben)
	rufe(cs, "list_folders", nil)
	pfad := "/api/anfragen/" + f.anfrage()["id"].(string)
	frage := func() (string, any) {
		sig := jsonOf(t, do(f.h, "POST", pfad, `{"antwort":"free"}`, true).Body)["signatur"].(map[string]any)
		return "/api/passkeys/signatur/" + sig["id"].(string), sig["publicKey"]
	}
	frei := func() bool {
		return strings.Contains(do(f.h, "GET", "/api/agenten", "", true).Body.String(), `"free":[{`)
	}
	andere := *f.key
	andere.Origin = "http://localhost:4792"
	for what, k := range map[string]*agentstest.Key{"another port": &andere, "a stranger": agentstest.New(t, seite4780)} {
		p, o := frage()
		if w := do(f.h, "POST", p, string(k.Sign(t, o)), true); w.Code != 400 || frei() {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	p, o := frage()
	signed := string(f.key.Sign(t, o))
	if w := do(f.h, "POST", p, signed, true); w.Code != 200 || !frei() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	start(t, f.h, "/api/agenten/"+id+"/sperren", "")
	if w := do(f.h, "POST", p, signed, true); w.Code != 400 || frei() {
		t.Errorf("once more: %d %s", w.Code, w.Body)
	}

	// The page cannot loosen anything past the passkey
	for _, x := range [][3]string{{"PATCH", "/api/agenten/" + id, `{"noPasskey":true}`}, {"PATCH", "/api/agenten/" + id, `{"accounts":["` + f.info + `","` + f.privat + `"]}`},
		{"PATCH", "/api/agenten/" + id, `{"levels":{"read":"open"}}`}, {"POST", "/api/agenten", `{"name":"x","accounts":["` + f.info + `"]}`}, {"POST", "/api/passkeys", ``}} {
		before, _ := f.h.s.Agents.State()
		if w := do(f.h, x[0], x[1], x[2], true); w.Code != 200 || !strings.Contains(w.Body.String(), `"signatur"`) {
			t.Errorf("%v: %d %s", x, w.Code, w.Body)
		}
		if after, _ := f.h.s.Agents.State(); fmt.Sprint(before) != fmt.Sprint(after) {
			t.Errorf("%v happened without a signature", x)
		}
	}
}

// A restart by itself waits for calls and requests, not for a free time.
func TestAgentUntaetig(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", "")
	cs := f.sitzung(token)
	f.neustart(nichtFreigegeben)
	ruhe := func() { f.h.s.bedientAm.Store(time.Now().Add(-time.Hour).UnixNano()) }
	// The agent has its answer a moment before the server is done with the call
	beantwortet := func() (any, bool) { n := f.h.s.agenten.aktiv.Load(); return n, n == 0 }
	untaetig := func() (any, bool) {
		n, _ := beantwortet()
		return fmt.Sprintf("calls being answered: %v, open requests: %d", n, f.h.s.Agents.Open()), f.h.s.untaetig()
	}
	ruhe()
	warteBis(t, "being idle to begin with", untaetig)
	rufe(cs, "list_folders", nil)
	if time.Since(time.Unix(0, f.h.s.bedientAm.Load())) > time.Minute {
		t.Error("a call is no use")
	}
	warteBis(t, "the end of the call", beantwortet) // else the call, not its request, would be what holds up the restart
	ruhe()
	if f.h.s.untaetig() {
		t.Error("idle with an open request")
	}
	f.signiert("POST", "/api/anfragen/"+f.anfrage()["id"].(string), `{"antwort":"free"}`)
	ruhe()
	warteBis(t, "being idle with nothing but a free time", untaetig)

	// After a restart the agent finds back, without its free time
	f.neustart(nichtFreigegeben)
	if a := rufe(cs, "list_folders", nil); !a.fehler || !strings.Contains(a.text, "not approved") {
		t.Errorf("after a restart: %+v", a)
	}
}

func TestListen(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })}
	ende := make(chan error, 1)
	go func() { ende <- Serve(srv, l) }()
	for _, x := range l {
		r, err := http.Get("http://" + x.Addr().String())
		if err != nil || r.StatusCode != 204 {
			t.Errorf("%s: %v", x.Addr(), err)
		}
	}
	srv.Close()
	if err := <-ende; err != http.ErrServerClosed {
		t.Error(err)
	}
	if len(l) != 2 {
		t.Skip("no IPv6 on this computer")
	}
	// Another program at one of the two addresses would get the token: then another port
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		other, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		port := other.Addr().(*net.TCPAddr).Port
		if l, err := Listen(port); err == nil {
			l.Close()
			t.Errorf("shares the port with %s", other.Addr())
		}
		l, err := ListenNear(port)
		if err != nil || l.Port() == port || len(l) != 2 {
			t.Errorf("%v %v", l, err)
		}
		l.Close()
		other.Close()
	}
}
