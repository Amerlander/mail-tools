package backup

// Portiert aus packages/backup/test/service.test.js: Backup-Dienst ohne IMAP. Abruf, Tresor und Kontenliste sind
// ersetzt, Datenordner ist ein Temp-Ordner.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/jsonx"
)

var testNow = time.Date(2026, 10, 18, 12, 0, 0, 0, time.Local)

func testKonto(name string) accounts.Account {
	return accounts.Account{Name: name, Imap: accounts.Imap{Host: "imap.x.de", Port: 993, User: name + "@x.de"}, Method: accounts.SortServer, Sorter: accounts.Sorter{Enabled: true}, Backup: accounts.Backup{Enabled: true}}
}

type verhalten struct {
	found, saved int
	err          error
	waitForAbort bool
}

type call struct {
	name, password string
	looks          Looks
}

type fakeVault struct{ fehlend []string }

func (v fakeVault) Missing(names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		for _, f := range v.fehlend {
			if n == f {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func (v fakeVault) Get(n string) (string, bool, error) {
	for _, f := range v.fehlend {
		if n == f {
			return "", false, nil
		}
	}
	return "pw-" + n, true, nil
}

type pwClient struct{ password string }

func (pwClient) Open(context.Context, string) (uint32, uint32, error)                       { return 0, 0, nil }
func (pwClient) Heads(context.Context, string, HeadQuery) ([]Head, error)                   { return nil, nil }
func (pwClient) Load(context.Context, string, []uint32, func(uint32, []byte) error) error   { return nil }
func (pwClient) Mailboxes(context.Context) ([]*imap.ListData, error)                        { return nil, nil }
func (pwClient) Holds(context.Context, string, []string) (map[string]bool, error)          { return nil, nil }
func (pwClient) Logout()                                                                   {}

type svcTest struct {
	*Service
	dir   string
	mu    sync.Mutex
	calls []call
}

func newSvc(t *testing.T, konten []accounts.Account, v map[string]verhalten, fehlend ...string) *svcTest {
	dir := t.TempDir()
	if konten == nil {
		konten = []accounts.Account{testKonto("a"), testKonto("b")}
	}
	st := &svcTest{dir: dir}
	st.Service = New(Config{
		DataDir:  func() (home.DataDir, error) { return home.DataDir{Path: dir, Source: "Test"}, nil },
		Accounts: func() ([]accounts.Account, error) { return konten, nil },
		Vault:    fakeVault{fehlend},
		Now:      func() time.Time { return testNow },
		Connect: func(ctx context.Context, k accounts.Imap, password string) (Client, error) {
			return pwClient{password}, nil
		},
		Fetch: func(ctx context.Context, o FetchOptions) (*FetchResult, error) {
			name := filepath.Base(o.Output)
			c, _ := o.Connect(ctx)
			st.mu.Lock()
			st.calls = append(st.calls, call{name, c.(pwClient).password, o.Looks})
			st.mu.Unlock()
			vh, ok := v[name]
			if !ok {
				vh = verhalten{found: 2, saved: 2}
			}
			r := &FetchResult{Stats: map[string]*MailboxStats{}, Mailboxes: []string{"INBOX"}}
			if vh.err != nil {
				return r, vh.err
			}
			r.Stats["INBOX"] = &MailboxStats{Found: vh.found}
			for i := 1; i <= vh.found; i++ {
				if vh.waitForAbort && i == 2 {
					<-ctx.Done()
					r.Aborted = true
					return r, nil
				}
				o.Events.Progress(i, vh.found, "Processing")
				r.Stats["INBOX"].Saved = min(i, vh.saved)
			}
			return r, nil
		},
	})
	return st
}

func (s *svcTest) state(t *testing.T, name string) *jsonx.Object {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, name+"_state.json"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.Object)
}

func wantStatus(t *testing.T, err error, status int, text string) {
	t.Helper()
	var se *StatusError
	if !errors.As(err, &se) || se.Status != status || !strings.Contains(se.Msg, text) {
		t.Fatalf("erwartet %d %q, erhalten %v", status, text, err)
	}
}

func TestResolveDataDir(t *testing.T) {
	// Reihenfolge: Umgebung > Konfig > Standard (internal/home, hier wie im Node-Test)
	pkg := t.TempDir()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	d, _ := home.ResolveDataDir(env(nil), pkg)
	eq(t, d, home.DataDir{Path: filepath.Join(pkg, "MAIL"), Source: "Standard"})
	write(t, filepath.Join(pkg, "backup.config.json"), `{"dataDir":"../daten"}`)
	d, _ = home.ResolveDataDir(env(nil), pkg)
	eq(t, d, home.DataDir{Path: filepath.Join(filepath.Dir(pkg), "daten"), Source: "backup.config.json"})
	other := t.TempDir()
	d, _ = home.ResolveDataDir(env(map[string]string{"MAIL_BACKUP_DIR": other}), pkg)
	eq(t, d, home.DataDir{Path: other, Source: "MAIL_BACKUP_DIR"})
}

func stateOf(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func localISO(s string) string {
	t, _ := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local)
	return iso(t)
}

// Without marks of its own an account goes on where the version before them would have: two days before „gesichert bis“.
func TestFollowSince(t *testing.T) {
	eq(t, followSince(nil).IsZero(), true)
	eq(t, followSince(stateOf("lastRunAt", "2026-10-10T09:00:00.000Z")).IsZero(), true)
	eq(t, ymd(followSince(stateOf("coveredUntil", localISO("2026-10-10T09:00:00")))), "2026-10-08")
	eq(t, DeleteCutoffFor(24, testNow), "2024-10-18")
}

func baseRun(status string) Run {
	return Run{StartedAt: "2026-10-18T10:00:00.000Z", FinishedAt: "2026-10-18T10:05:00.000Z", Found: 5, Saved: 5, Status: status}
}

func TestNextState(t *testing.T) {
	ok := NextState(nil, baseRun("ok"))
	eq(t, ok.Str("lastSuccessAt"), "2026-10-18T10:05:00.000Z")
	eq(t, ok.Str("coveredUntil"), "2026-10-18T10:00:00.000Z")
	for _, status := range []string{"abgebrochen", "fehler"} {
		r := baseRun(status)
		r.StartedAt, r.FinishedAt = "2026-10-19T10:00:00.000Z", "2026-10-19T10:01:00.000Z"
		s := NextState(ok, r)
		eq(t, s.Str("lastSuccessAt"), ok.Str("lastSuccessAt"))
		eq(t, s.Str("coveredUntil"), ok.Str("coveredUntil"))
		eq(t, s.Str("lastRunStatus"), status)
	}
	// The period of the version before goes, everything else it left stays
	s := NextState(stateOf("source", "state", "lastRange", stateOf("since", "2026-10-01"), "deletedBefore", "2024-10-01"), baseRun("ok"))
	if _, has := s.Get("lastRange"); has || s.Str("deletedBefore") != "2024-10-01" {
		t.Fatal(s.Keys())
	}

	// nicht gespeicherte Mails: "gesichert bis" bleibt stehen
	r := baseRun("ok")
	r.StartedAt, r.FinishedAt, r.Found, r.Saved = "2026-10-20T10:00:00.000Z", "2026-10-20T10:05:00.000Z", 7, 6
	mit := NextState(ok, r)
	eq(t, mit.Str("coveredUntil"), ok.Str("coveredUntil"))
	eq(t, mit.Str("lastSuccessAt"), "2026-10-20T10:05:00.000Z")
	u, _ := mit.Get("unsaved")
	eq(t, u, any(1))
	r.Saved = 7
	ohne := NextState(ok, r)
	if !(ohne.Str("coveredUntil") > ok.Str("coveredUntil")) {
		t.Fatal(ohne.Str("coveredUntil"))
	}
	// Datei wie JSON.stringify(state, null, 2): Schluessel in der Reihenfolge von Node
	b, _ := jsonx.Stringify(ok)
	want := `{
  "lastRunAt": "2026-10-18T10:00:00.000Z",
  "lastRunFinishedAt": "2026-10-18T10:05:00.000Z",
  "lastRunStatus": "ok",
  "found": 5,
  "saved": 5,
  "unsaved": 0,
  "duplicates": 0,
  "error": null,
  "lastSuccessAt": "2026-10-18T10:05:00.000Z",
  "coveredUntil": "2026-10-18T10:00:00.000Z"
}
`
	eq(t, string(b), want)
}

func TestWarteschlange(t *testing.T) {
	svc := newSvc(t, nil, map[string]verhalten{"a": {found: 3, saved: 3}, "b": {found: 1, saved: 1}})
	if _, err := svc.StartRun(RunOptions{}); err != nil {
		t.Fatal(err)
	}
	svc.Idle()
	j := svc.Job()
	eq(t, j.Status, "done")
	eq(t, len(j.Accounts), 2)
	eq(t, *j.Accounts[0], JobAccount{Name: "a", Status: "ok", Saved: 3, Found: 3})
	eq(t, *j.Accounts[1], JobAccount{Name: "b", Status: "ok", Saved: 1, Found: 1})
	eq(t, len(svc.calls), 2)
	eq(t, fmt.Sprint(svc.calls[0]), fmt.Sprint(call{"a", "pw-a", Looks{Whole: true}}))
	eq(t, svc.calls[1].name, "b")
	st := svc.state(t, "a")
	eq(t, st.Str("lastRunStatus"), "ok")
	status, err := svc.GetStatus()
	if err != nil {
		t.Fatal(err)
	}
	eq(t, status.Accounts[0].Anzeige, "aktuell")
	eq(t, status.Accounts[1].Anzeige, "aktuell")
	eq(t, status.Accounts[0].Next.Full, true) // this run left no marks
	eq(t, status.DataDirSource, "Test")
}

func TestZweiterLaufAbgelehnt(t *testing.T) {
	svc := newSvc(t, nil, map[string]verhalten{"a": {found: 5, saved: 5, waitForAbort: true}})
	if _, err := svc.StartRun(RunOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.StartRun(RunOptions{})
	wantStatus(t, err, 409, "läuft schon")
	svc.Cancel()
	svc.Idle()
}

func TestFehlerStoppenAndereNicht(t *testing.T) {
	authErr := &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAuthenticationFailed, Text: "Command failed"}
	svc := newSvc(t, []accounts.Account{testKonto("a"), testKonto("b"), testKonto("c")}, map[string]verhalten{"b": {err: authErr}}, "a")
	svc.StartRun(RunOptions{})
	svc.Idle()
	j := svc.Job()
	eq(t, j.Status, "done")
	eq(t, j.Accounts[0].Status+" "+j.Accounts[1].Status+" "+j.Accounts[2].Status, "fehler fehler ok")
	eq(t, *j.Accounts[0].Error, "kein Passwort im Tresor")
	if !strings.Contains(*j.Accounts[1].Error, "Anmeldung abgelehnt") {
		t.Fatal(*j.Accounts[1].Error)
	}
	if exists(filepath.Join(svc.dir, "a_state.json")) {
		t.Fatal("Zustand fuer a geschrieben")
	}
	b := svc.state(t, "b")
	eq(t, b.Str("lastRunStatus"), "fehler")
	if _, has := b.Get("lastSuccessAt"); has {
		t.Fatal("lastSuccessAt nach Fehler")
	}
	st, _ := svc.GetStatus()
	got := ""
	for _, k := range st.Accounts {
		got += k.Name + ":" + k.Anzeige + ":" + map[bool]string{true: "ja", false: "nein"}[k.InVault] + " "
	}
	eq(t, got, "a:nie:nein b:fehler:ja c:aktuell:ja ")
}

func TestAbbruch(t *testing.T) {
	svc := newSvc(t, nil, map[string]verhalten{"a": {found: 5, saved: 5, waitForAbort: true}})
	svc.StartRun(RunOptions{Accounts: []string{"a", "b"}})
	for svc.Job().Current.Mail == nil {
		time.Sleep(2 * time.Millisecond)
	}
	if !svc.Cancel() {
		t.Fatal("Abbruch abgelehnt")
	}
	svc.Idle()
	j := svc.Job()
	eq(t, j.Status, "cancelled")
	eq(t, j.Accounts[0].Status+" "+j.Accounts[1].Status, "abgebrochen abgebrochen")
	eq(t, len(svc.calls), 1)
	a := svc.state(t, "a")
	eq(t, a.Str("lastRunStatus"), "abgebrochen")
	if _, has := a.Get("lastSuccessAt"); has {
		t.Fatal("lastSuccessAt nach Abbruch")
	}
	if svc.Cancel() {
		t.Fatal("zweiter Abbruch angenommen")
	}
}

func TestEinPostfachGanz(t *testing.T) {
	svc := newSvc(t, nil, nil)
	_, err := svc.StartRun(RunOptions{Accounts: []string{"x"}})
	wantStatus(t, err, 400, "Unbekanntes")
	_, err = svc.StartRun(RunOptions{Accounts: []string{}})
	wantStatus(t, err, 400, "Kein Postfach")
	svc.StartRun(RunOptions{Accounts: []string{"b"}, Mode: "voll"})
	svc.Idle()
	eq(t, len(svc.calls), 1)
	eq(t, svc.calls[0].name, "b")
	eq(t, svc.calls[0].looks.Whole, true)
}

func TestAlterStand(t *testing.T) {
	svc := newSvc(t, nil, nil)
	write(t, filepath.Join(svc.dir, "a_last_execution.txt"), "2026-10-18T11:03:09.562Z")
	st, _ := svc.GetStatus()
	a := st.Accounts[0]
	eq(t, a.Anzeige, "unsicher")
	eq(t, a.StateSource, any("legacy"))
	eq(t, a.LastSuccessAt, nil)
	eq(t, a.LastRunAt, any("2026-10-18T11:03:09.562Z"))
	eq(t, a.Next.Full, true)
	if ReadState(svc.dir, "b") != nil {
		t.Fatal("Zustand fuer b")
	}
}

func TestDienstMitIndex(t *testing.T) {
	// legt den Index an, zaehlt Duplikate im Ergebnis und im Zustand
	dir := t.TempDir()
	var erhalten *Index
	svc := New(Config{
		DataDir:  func() (home.DataDir, error) { return home.DataDir{Path: dir}, nil },
		Accounts: func() ([]accounts.Account, error) { return []accounts.Account{testKonto("konto")}, nil },
		Vault:    fakeVault{},
		Now:      func() time.Time { return testNow },
		Fetch: func(ctx context.Context, o FetchOptions) (*FetchResult, error) {
			erhalten = o.Index
			return &FetchResult{Mailboxes: []string{"INBOX"}, Stats: map[string]*MailboxStats{"INBOX": {Found: 5, Saved: 5, Duplicates: 2}}}, nil
		},
	})
	svc.StartRun(RunOptions{})
	svc.Idle()
	if erhalten == nil || !exists(filepath.Join(dir, "konto_index.jsonl")) {
		t.Fatal("kein Index")
	}
	j := svc.Job()
	eq(t, *j.Accounts[0], JobAccount{Name: "konto", Status: "ok", Saved: 5, Found: 5, Duplicates: 2})
	st := ReadState(dir, "konto")
	d, _ := st.Get("duplicates")
	eq(t, jsonx.String(d), "2")
	status, _ := svc.GetStatus()
	eq(t, status.Accounts[0].Duplicates, any(float64(2)))
	found := false
	for _, l := range j.Log {
		found = found || strings.Contains(l, "davon 2 bereits gesichert (andere Ordner)")
	}
	if !found {
		t.Fatal(j.Log)
	}
}
