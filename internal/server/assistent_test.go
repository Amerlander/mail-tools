package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mail-tools/internal/assistant"
	"mail-tools/internal/assistant/standin"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

// programm: an AI program that does what a test says.
type programm func(ctx context.Context, job assistant.Job, on func(assistant.Event)) error

func (programm) Name() string                { return "Test" }
func (programm) Vendor() string              { return "" }
func (programm) OwnFiles() bool              { return true }
func (programm) Installed() bool             { return true }
func (programm) Ready(context.Context) error { return nil }
func (p programm) Run(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
	return p(ctx, job, on)
}

// zu sends everything to the test server, whatever the address says. The Host stays the one the program really has.
type zu struct{ addr string }

func (z zu) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host, r.URL.Host = r.URL.Host, z.addr
	return http.DefaultTransport.RoundTrip(r)
}

type assistentTest struct {
	entwurfTest
	netz   zu
	spam   *imaptest.Server
	konfig Config
}

// mitAssistent: the accounts of mitEntwurf, with more mails of the pottery in the first, a doctor in the second and spam in a folder of its own.
func mitAssistent(t *testing.T, p assistant.Program) *assistentTest {
	t.Helper()
	e := mitEntwurf(t)
	for i, s := range []string{"Brenntermin am Freitag", "Neue Glasuren sind da"} {
		e.info.Add(t, "INBOX", setupMail(100+i, neu, "Töpferhof <kurse@hof.example>", s))
	}
	e.info.Create(t, "Spam")
	e.info.Add(t, "Spam", setupMail(110, neu, "GEHEIM Spam <x@spam.example>", "GEHEIM gewonnen"))
	x := &assistentTest{entwurfTest: e}
	x.konfig = e.h.s.Config
	x.konfig.AssistentFile = filepath.Join(e.dir, "assistant.json")
	if p == nil {
		x.neu()
	} else {
		x.neu(p)
	}
	return x
}

// neu starts Mail-Tools once more on the same folder, with these programs.
func (a *assistentTest) neu(list ...assistant.Program) {
	a.Helper()
	a.konfig.Assistenten = list
	a.h = New(a.konfig)
	srv := httptest.NewServer(a.h)
	a.Cleanup(srv.Close)
	a.Cleanup(a.h.EndAssistant)
	a.netz = zu{strings.TrimPrefix(srv.URL, "http://")}
	for _, p := range list {
		if s, ok := p.(*standin.Program); ok {
			s.Client = a.netz
		}
	}
}

func (a *assistentTest) stand() assistentAus {
	a.Helper()
	return hol[assistentAus](a.T, a.h, "GET", "/api/assistent", "", 200)
}

// ende waits until the run is over.
func (a *assistentTest) ende() (g *gesprAus) {
	a.Helper()
	warteBis(a.T, "the run of the assistant", func() (stand any, done bool) {
		stand, done = a.gelaufen()
		g, _ = stand.(*gesprAus)
		return stand, done
	})
	return g
}

// gelaufen: the conversation, with every message and step so far, and whether its run is over.
func (a *assistentTest) gelaufen() (any, bool) {
	a.Helper()
	g := a.stand().Talk
	return g, g != nil && g.State != gesprLaeuft
}

func (a *assistentTest) beginne(konten string, texte bool) {
	a.Helper()
	hol[assistentAus](a.T, a.h, "POST", "/api/assistent", fmt.Sprintf(`{"action":"inbox","accounts":[%s],"texts":%v}`, konten, texte), 200)
}

// werkzeuge: the tools as the program of a run reaches them.
type werkzeuge struct {
	ctx context.Context
	s   *mcp.ClientSession
}

func (a *assistentTest) verbinde(ctx context.Context, job assistant.Job) (*werkzeuge, error) {
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: job.URL, MaxRetries: -1,
		HTTPClient: &http.Client{Transport: mitLauf{job.Token, a.netz}}}, nil)
	return &werkzeuge{ctx, s}, err
}

type mitLauf struct {
	token string
	next  http.RoundTripper
}

func (m mitLauf) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+m.token)
	return m.next.RoundTrip(r)
}

func (w *werkzeuge) ruf(name string, args any) (text string, ok bool) {
	res, err := w.s.CallTool(w.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error(), false
	}
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text += t.Text
		}
	}
	return text, !res.IsError
}

// mit runs fn as the program, once, and waits for its end.
func (a *assistentTest) mit(konten string, texte bool, fn func(w *werkzeuge, job assistant.Job)) *gesprAus {
	a.Helper()
	a.neu(programm(func(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
		w, err := a.verbinde(ctx, job)
		if err != nil {
			return err
		}
		defer w.s.Close()
		fn(w, job)
		return nil
	}))
	a.beginne(konten, texte)
	return a.ende()
}

// The whole way with the stand-in: it asks, survives a restart, leaves a draft that passes and can be taken over, and moves no mail.
func TestAssistent(t *testing.T) {
	a := mitAssistent(t, &standin.Program{})
	a.beginne(`"info","privat"`, false)
	g := a.ende()
	if g.State != gesprFragt || len(g.Open) != 1 || !strings.Contains(g.Open[0].Text, "Töpferhof") || !slices.Contains(g.Open[0].Options, standin.OwnFolder) {
		t.Fatalf("question: %+v", g)
	}

	a.neu(&standin.Program{}) // the program was started anew meanwhile
	if x := a.stand(); x.Talk == nil || x.Talk.State != gesprFragt || len(x.Talk.Open) != 1 || len(x.Talk.Messages) != len(g.Messages) {
		t.Fatalf("after a restart: %+v", x.Talk)
	}
	if w := do(a.h, "POST", "/api/assistent/nachricht", `{"answers":[[]]}`, true); w.Code != 400 {
		t.Errorf("no answer: %d", w.Code)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent/nachricht", fmt.Sprintf(`{"answers":[[%q]]}`, standin.OwnFolder), 200)
	g = a.ende()
	if g.State != gesprFertig || g.Problem != nil {
		t.Fatalf("end: %+v %+v", g, g.Problem)
	}
	var said []string
	for _, m := range g.Messages {
		said = append(said, m.From)
	}
	if got := strings.Join(said, " "); got != "user assistant steps assistant user steps assistant" {
		t.Errorf("conversation: %s", got)
	}

	x := a.entwurfTest.stand()
	if !x.Open || len(x.Problems) != 0 || x.Plan == nil || x.Plan.Stale || x.Plan.Partly || zahlenVon(x.Plan) != "[{info 5 3 0 0 1} {privat 3 1 0 0 1}]" {
		t.Fatalf("draft: %+v %+v", x, x.Plan)
	}
	if n := a.info.Count(t, "INBOX"); n != 5 {
		t.Errorf("mails in the inbox: %d", n)
	}
	hol[any](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, x.Token), 200)
	if y := a.stand(); !y.Talk.DraftGone || y.Draft {
		t.Errorf("after it was taken over: %+v", y)
	}
	hol[assistentAus](t, a.h, "DELETE", "/api/assistent", "", 200)
	if _, err := os.Stat(a.konfig.AssistentFile); !os.IsNotExist(err) || a.stand().Talk != nil {
		t.Error("the conversation is still there")
	}
}

// What the assistant may see is decided at every call.
func TestAssistentGrenzen(t *testing.T) {
	a := mitAssistent(t, nil)
	var token string
	g := a.mit(`"info"`, false, func(w *werkzeuge, job assistant.Job) {
		token = job.Token
		list, err := w.s.ListTools(w.ctx, nil)
		if err != nil {
			t.Error(err)
			return
		}
		var names []string
		for _, x := range list.Tools {
			names = append(names, x.Name)
		}
		slices.Sort(names)
		if want := []string{"add_cases", "ask_user", "check_draft", "delete_rule", "dry_run", "dry_run_mails", "folders", "rule_findings", "senders"}; !slices.Equal(names, want) {
			t.Errorf("tools: %v", names)
		}
		for _, name := range []string{"read_mails", "apply_dry_run", "read_mail", "create_draft"} {
			if text, ok := w.ruf(name, map[string]any{"account": "info", "sender": "hof.example"}); ok {
				t.Errorf("%s: %s", name, text)
			}
		}
		all, ok := w.ruf("senders", map[string]any{"all": true})
		if !ok || !strings.Contains(all, "kurse@hof.example") || !strings.Contains(all, "rewe.de") || strings.Contains(all, "GEHEIM") || strings.Contains(all, kontoPrivat) {
			t.Errorf("senders: %s", all)
		}
		for _, name := range []string{"senders", "dry_run_mails"} {
			if text, ok := w.ruf(name, map[string]any{"account": kontoPrivat}); ok {
				t.Errorf("%s of another account: %s", name, text)
			}
		}
		if text, ok := w.ruf("folders", map[string]any{}); !ok || strings.Contains(text, "in "+kontoPrivat) || strings.Contains(text, "unbestaetigt") || !strings.Contains(text, "lesen · Lesen · newsletter (on)") {
			t.Errorf("folders: %v %s", ok, text)
		}
		if text, ok := w.ruf("dry_run", map[string]any{}); !ok || strings.Contains(text, "== "+kontoPrivat) {
			t.Errorf("dry run: %v %s", ok, text)
		}
	})
	if g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
	if x := a.entwurfTest.stand(); x.Plan == nil || !x.Plan.Partly {
		t.Errorf("the numbers do not say that an account is missing: %+v", x.Plan)
	}
	// the access has ended with the run, and it never was one to the interface
	if _, err := a.verbinde(t.Context(), assistant.Job{URL: "http://127.0.0.1:4780/mcp", Token: token}); err == nil {
		t.Error("the access still works")
	}
	b, _ := os.ReadFile(a.konfig.AssistentFile)
	if strings.Contains(string(b), token) {
		t.Error("the access is in the file")
	}
}

// With the tick it reads texts, marked as what a stranger wrote.
func TestAssistentTexte(t *testing.T) {
	a := mitAssistent(t, nil)
	g := a.mit(`"info"`, true, func(w *werkzeuge, _ assistant.Job) {
		text, ok := w.ruf("read_mails", map[string]any{"account": kontoInfo, "sender": "hof.example", "count": 9})
		if !ok || strings.Count(text, "Hallo") != 3 || !strings.Contains(text, assistentFremd) {
			t.Errorf("texts: %v %s", ok, text)
		}
		if text, ok := w.ruf("read_mails", map[string]any{"account": kontoInfo, "sender": "spam.example"}); ok {
			t.Errorf("out of spam: %s", text)
		}
		if text, ok := w.ruf("read_mails", map[string]any{"account": kontoPrivat, "sender": "hof.example"}); ok {
			t.Errorf("of another account: %s", text)
		}
	})
	if g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
}

// Cases are invented mails: a copy is refused, and one that went around the tool is taken out at the end.
func TestAssistentFaelle(t *testing.T) {
	a := mitAssistent(t, nil)
	fall := func(subject string) map[string]any {
		return map[string]any{"cases": []map[string]any{{"from": "Hof <x@hof.example>", "subject": subject, "expect": nil}}}
	}
	g := a.mit(`"info"`, false, func(w *werkzeuge, job assistant.Job) {
		w.ruf("senders", map[string]any{})
		if text, ok := w.ruf("add_cases", fall("neue  Glasuren sind da")); ok {
			t.Errorf("a copy: %s", text)
		}
		if text, ok := w.ruf("add_cases", fall("Erfundene Termine")); !ok {
			t.Errorf("an invented one: %s", text)
		}
		if err := rules.AddCases(job.Dir, []rules.NewCase{{From: "Hof <x@hof.example>", Subject: "Brenntermin am Freitag"}}); err != nil {
			t.Error(err)
		}
	})
	last := g.Messages[len(g.Messages)-1]
	if last.From != "note" || !strings.Contains(last.Text, "1 Testfall") {
		t.Errorf("last: %+v", last)
	}
	b, err := os.ReadFile(filepath.Join(a.entwurfTest.stand().Dir, rules.CasesFile))
	if err != nil || strings.Contains(string(b), "Brenntermin") || !strings.Contains(string(b), "Erfundene Termine") {
		t.Errorf("cases: %v", err)
	}
}

// Ending a run ends its access at once; the draft is locked meanwhile and stays, and the conversation goes on.
func TestAssistentAbbrechen(t *testing.T) {
	a := mitAssistent(t, nil)
	var mu sync.Mutex
	var jobs []assistant.Job
	da := make(chan struct{}, 9)
	p := programm(func(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
		mu.Lock()
		jobs = append(jobs, job)
		n := len(jobs)
		mu.Unlock()
		switch n {
		case 1:
			on(assistant.Event{Text: "Moment."})
			da <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		case 2: // it does not know the conversation any more
			return &assistant.Problem{Kind: assistant.NoSession, Text: "?"}
		case 3:
			return &assistant.Problem{Kind: assistant.Limit, Text: "aufgebraucht", Until: time.Unix(1_800_000_000, 0)}
		}
		on(assistant.Event{Text: "Fertig."})
		return nil
	})
	a.neu(p)
	a.beginne(`"info"`, false)
	<-da
	if w := do(a.h, "DELETE", "/api/entwurf", "", true); w.Code != 409 {
		t.Errorf("thrown away while it works: %d %s", w.Code, w.Body)
	}
	if w := do(a.h, "POST", "/api/assistent/nachricht", `{"text":"Hallo"}`, true); w.Code != 409 {
		t.Errorf("two at once: %d", w.Code)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent/abbrechen", "", 200)
	g := a.ende()
	if g.State != gesprHalt || g.Problem == nil || g.Problem.Kind != "cancelled" || !a.entwurfTest.stand().Open {
		t.Fatalf("cancelled: %+v", g)
	}
	if _, err := a.verbinde(t.Context(), jobs[0]); err == nil {
		t.Error("the access still works")
	}

	hol[assistentAus](t, a.h, "POST", "/api/assistent/weiter", "", 200)
	g = a.ende()
	if g.State != gesprHalt || g.Problem.Kind != assistant.Limit || g.Problem.Until != "2027-01-15T08:00:00Z" {
		t.Fatalf("limit: %+v", g.Problem)
	}
	if !jobs[1].Resume || jobs[1].Session != jobs[0].Session {
		t.Errorf("does not go on in its conversation")
	}
	if jobs[2].Resume || jobs[2].Session == jobs[0].Session || !strings.Contains(jobs[2].Prompt, "user: Posteingang ansehen") || !strings.Contains(jobs[2].Prompt, "Accounts you may see") {
		t.Errorf("a new conversation without the old one: %+v", jobs[2])
	}
	a.neu(p) // and after a restart
	hol[assistentAus](t, a.h, "POST", "/api/assistent/weiter", "", 200)
	if g = a.ende(); g.State != gesprFertig {
		t.Errorf("%+v", g)
	}
}

// A run Mail-Tools ended in the middle of can go on.
func TestAssistentUnterbrochen(t *testing.T) {
	a := mitAssistent(t, nil)
	b := `{"session":"x","begun":true,"accounts":["info"],"state":"running","messages":[{"at":"2026-11-01T10:00:00Z","from":"user","text":"Posteingang ansehen"},
		{"at":"2026-11-01T10:01:00Z","from":"assistant","text":"Wohin mit dem Töpferhof?"},{"at":"2026-11-01T10:02:00Z","from":"user","text":"Lesen"}]}`
	if err := os.WriteFile(a.konfig.AssistentFile, []byte(b), 0o600); err != nil {
		t.Fatal(err)
	}
	a.neu(programm(func(_ context.Context, job assistant.Job, _ func(assistant.Event)) error {
		// the answer may never have reached it: it comes again, with its question
		if !job.Resume || !strings.Contains(job.Prompt, "cut off") || !strings.Contains(job.Prompt, "assistant: Wohin mit dem Töpferhof?\nuser: Lesen\n") {
			return errors.New("it does not go on")
		}
		return nil
	}))
	if g := a.stand().Talk; g.State != gesprHalt || g.Problem.Kind != "restart" {
		t.Fatalf("%+v", g)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent/weiter", "", 200)
	if g := a.ende(); g.State != gesprFertig {
		t.Errorf("%+v", g.Problem)
	}
}

func TestAbsenderSummen(t *testing.T) {
	day := func(n int) *time.Time { d := time.Date(2026, 5, n, 0, 0, 0, 0, time.UTC); return &d }
	list := absenderSummen([]absenderMail{
		{"Hof <a@hof.example>", "Rechnung 1", day(1), ""},
		{"Hof <b@mail.hof.example>", "Rechnung 2", day(2), ""},
		{"Hof <a@hof.example>", "Er sagt: „Ende“ und \"mehr\"", day(3), ""},
		{"Anna <anna.a@gmail.com>", "Privates", day(4), ""},
		{"Bert <bert.b@gmail.com>", "Anderes", day(5), ""},
	})
	if len(list) != 3 || list[0].wer != "hof.example" || list[0].privat() || !list[1].privat() || !list[2].privat() {
		t.Fatalf("%+v", list)
	}
	if got, want := list[0].zeile(), "3 · Hof <a@hof.example> 2 <b@mail.hof.example> 1 · 2026-05-03 · „Er sagt: Ende und 'mehr'“ „Rechnung 2“"; got != want {
		t.Errorf("%s\n%s", got, want)
	}
}
