package server

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The next steps after the assistant, and a further account in it.

type testAutostart struct{ on bool }

func (a *testAutostart) Status() (bool, string, error) { return a.on, "", nil }
func (a *testAutostart) Set(on bool) error             { a.on = on; return nil }

// schritteServer: leererServer with backup, search history and a start with Windows.
func schritteServer(t *testing.T) *Server {
	t.Helper()
	return New(mitSchritten(leererServer(t, true, signiert).s.Config))
}

func mitSchritten(c Config) Config {
	dir := filepath.Dir(c.SetupFile)
	c.GesehenFile = filepath.Join(dir, "seen.json")
	c.Autostart = &testAutostart{}
	c.Backup = backup.New(backup.Config{DataDir: func() (home.DataDir, error) {
		return home.DataDir{Path: filepath.Join(dir, "MAIL"), Source: "Test"}, nil
	},
		Accounts: c.Accounts.List, Vault: c.Vault, IMAP: imapx.Options{Plain: true}})
	return c
}

// „Posteingang ansehen lassen“ is open after the setup, also after one by the AI, and done once the assistant has looked at the inbox.
func TestSchrittAssistent(t *testing.T) {
	a, konten, _ := kiServer(t)
	a.konfig = mitSchritten(a.konfig)
	a.neu(a.konfig.Assistenten...)
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	hol[any](t, a.h, "DELETE", "/api/entwurf", "", 200)
	hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200)
	hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"method":"backup","done":true,"all":true}`, 200)
	if x := a.stand(); x.Talk == nil || !x.Talk.DraftGone || !x.Supplied { // the page can begin another one beside it
		t.Errorf("the conversation of the setup: %+v", x)
	}
	blick := func() blickSchritt {
		t.Helper()
		n := holeUebersicht(t, a.h).Next
		if n == nil || n.Look == nil {
			t.Fatalf("no step: %+v", n)
		}
		return *n.Look
	}
	if n := holeUebersicht(t, a.h).Next; n == nil || n.Look != nil {
		t.Errorf("no mailbox is sorted, so there is nothing to look for: %+v", n)
	}
	for _, k := range konten {
		methode(t, a.h, k, accounts.SortServer)
	}
	if b := blick(); b.Done || b.Ready {
		t.Errorf("after the setup by the AI: %+v", b)
	}
	start(t, a.h, "/api/backup/run", `{}`)
	warteAuf(t, a.h, "/api/backup/job")
	if b := blick(); b.Done || !b.Ready || b.At == "" {
		t.Errorf("backed up: %+v", b)
	}

	wunsch := func(was string) {
		t.Helper()
		hol[assistentAus](t, a.h, "POST", "/api/assistent", fmt.Sprintf(`{%s,"accounts":[%q]}`, was, konten[0]), 200)
		if g := a.ende(); g.State != gesprFertig {
			t.Fatalf("%s: %+v", was, g)
		}
	}
	wunsch(`"action":"folders"`)
	if b := blick(); b.Done {
		t.Errorf("done by something else: %+v", b)
	}
	wunsch(`"action":"inbox"`)
	hol[assistentAus](t, a.h, "DELETE", "/api/assistent", "", 200)
	if b := blick(); !b.Done || b.Looked == "" || b.Agent != "" {
		t.Errorf("looked at: %+v", b)
	}

	a.neu() // a Mail-Tools without the assistant has nobody to lead to, but what is done stays done
	if b := blick(); !b.Done {
		t.Errorf("without the assistant: %+v", b)
	}
	if err := a.h.s.setupAendern(func(z *setupState) { z.Looked = nil }); err != nil {
		t.Fatal(err)
	}
	if n := holeUebersicht(t, a.h).Next; n == nil || n.Look != nil {
		t.Errorf("a step that leads nowhere: %+v", n)
	}
}

func zaehle(t *testing.T, h *Server) (string, setupZahlen) {
	t.Helper()
	hol[map[string]string](t, h, "POST", "/api/einrichtung/blick", "", 200)
	j := warte(t, h)
	if j["status"] != "done" {
		t.Fatalf("count: %v", j)
	}
	id := j["dryRunId"].(string)
	return id, hol[setupZahlen](t, h, "GET", "/api/einrichtung/zahlen?dryRunId="+id, "", 200)
}

func verschiebe(t *testing.T, h *Server, id string) {
	t.Helper()
	methodeWaehlen(t, h, accounts.SortServer)
	groups, _ := json.Marshal(hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200).Groups)
	hol[map[string]string](t, h, "POST", "/api/einrichtung/verschieben", fmt.Sprintf(`{"dryRunId":%q,"groups":%s}`, id, groups), 200)
	if j := warte(t, h); j["status"] != "done" {
		t.Fatalf("move: %v", j)
	}
}

func TestNaechsteSchritte(t *testing.T) {
	h, s := schritteServer(t), vollesPostfach(t)
	if u := holeUebersicht(t, h); u.Next != nil {
		t.Errorf("before the first account: %+v", u.Next)
	}
	st := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200)
	name := st.Account.Name
	if u := holeUebersicht(t, h); u.Next != nil || len(u.Problems) != 0 || !u.States[0].New || st.More {
		t.Errorf("in the assistant: %+v %s %+v", u.Next, problemTexte(u), u.States)
	}
	// A name of the user's own for the orders, to be used for the second account too
	id, _ := zaehle(t, h)
	hol[kontoOrdner](t, h, "GET", "/api/konten/"+name+"/ordner?dryRunId="+id, "", 200)
	hol[kontoOrdner](t, h, "PUT", "/api/konten/"+name+"/ordner", `{"places":[{"key":"bestellungen","name":"Einkauf"}]}`, 200)
	verschiebe(t, h, id)
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open || !st.More {
		t.Fatalf("done: %+v", st)
	}

	// Everything open, and none of it a problem
	u := holeUebersicht(t, h)
	n := u.Next
	if n == nil || len(u.Problems) != 0 {
		t.Fatalf("after the first move: %+v %s", n, problemTexte(u))
	}
	if n.Backup.Done || n.Schedule.Done || n.Second.Done || !slices.Equal(n.Backup.Accounts, []string{name}) || n.Backup.Free <= 0 || !strings.HasSuffix(n.Backup.Dir, "MAIL") {
		t.Errorf("open: %+v", n)
	}
	if len(n.Results) != 1 || n.Results[0].Moved != 4 || n.Results[0].Undone || len(n.Results[0].Runs) != 1 {
		t.Errorf("result: %+v", n.Results)
	}

	// Each is ticked off by what is set up
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	if u = holeUebersicht(t, h); !u.Next.Backup.Done || u.States[0].New {
		t.Errorf("backed up: %+v", u.Next.Backup)
	}
	hol[map[string]any](t, h, "PUT", "/api/zeitplan", `{"intervalHours":2}`, 200)
	if u = holeUebersicht(t, h); u.Next.Schedule.Done {
		t.Error("a schedule that ends with the next restart of Windows is no done step")
	}
	hol[map[string]any](t, h, "PUT", "/api/autostart", `{"enabled":true}`, 200)
	if u = holeUebersicht(t, h); !u.Next.Schedule.Done {
		t.Errorf("schedule: %+v", u.Next.Schedule)
	}

	// The second account: the same folders and ticks. Its own „Newsletter“ would fit, but the first one has „Lesen“.
	zwei := imaptest.Start(t, imaptest.Options{User: "zwei@toepferei-holt.example"})
	zwei.Create(t, "Newsletter")
	zwei.Create(t, "einkauf")
	zwei.Add(t, "INBOX", setupMail(1, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
	zwei.Add(t, "INBOX", setupMail(2, neu, "Oma <oma@example.org>", "Sonntag?"))
	body := fmt.Sprintf(`{"user":"zwei@toepferei-holt.example","host":"127.0.0.1","port":%d,"password":%q,"mode":"hello"`, zwei.Port, imaptest.Password)
	if w := do(h, "POST", "/api/einrichtung/verbinden", body+"}", true); w.Code != 409 {
		t.Errorf("without saying that it is another one: %d", w.Code)
	}
	st = hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body+`,"another":true}`, 200)
	if !st.Open || st.Step != stepLook || st.Like == "" || st.DryRunID != "" || len(st.Runs) != 0 {
		t.Fatalf("second account: %+v", st)
	}
	if u = holeUebersicht(t, h); u.Next == nil || u.Next.Second.Done || u.Next.Backup.Done || len(u.Next.Results) != 1 || len(u.Problems) != 0 {
		t.Errorf("while it is set up: %+v %s", u.Next, problemTexte(u))
	}
	// The schedule does not sort it before the assistant has
	if err := h.StartKurz(VonZeitplan); err != nil {
		t.Fatal(err)
	}
	if j := warteAuf(t, h, "/api/kurz/job"); j["status"] != "done" || zwei.Count(t, "INBOX") != 2 {
		t.Errorf("sorted by the schedule: %v, %d left", j, zwei.Count(t, "INBOX"))
	}
	if u = holeUebersicht(t, h); !u.Next.Backup.Done {
		t.Errorf("but backed up: %+v", u.Next.Backup)
	}
	id, z := zaehle(t, h)
	if g := gruppe(z, "bestellungen"); g.N != 1 || g.Places[0] != (setupOrdner{Name: "einkauf", N: 1}) {
		t.Errorf("the name chosen for the first account: %+v", g.Places)
	}
	if g := gruppe(z, "newsletter"); g.Places[0].Name != "Lesen" || !g.Places[0].New {
		t.Errorf("the folder of the first account: %+v", g.Places)
	}
	verschiebe(t, h, id)
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	if zwei.Count(t, "einkauf") != 1 || zwei.Count(t, "INBOX") != 1 {
		t.Error("not sorted into the same folder")
	}
	if u = holeUebersicht(t, h); !u.Next.Second.Done || !u.Next.Backup.Done || len(u.Next.Results) != 2 || len(u.Problems) != 0 {
		t.Errorf("two accounts: %+v %s", u.Next, problemTexte(u))
	}

	// Undone from the overview: that account can go through the assistant again, from the suggestions on
	erg := u.Next.Results[0]
	if w := do(h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"again":%q}`, name), true); w.Code != 409 {
		t.Errorf("again while its mails are sorted: %d", w.Code)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, erg.Runs[0]))
	warte(t, h)
	if u = holeUebersicht(t, h); !u.Next.Results[0].Undone || u.Next.Results[1].Undone {
		t.Errorf("undone: %+v", u.Next.Results)
	}
	st = hol[setupOut](t, h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"again":%q}`, name), 200)
	if !st.Open || st.Account.Name != name || st.Step != stepSuggest || st.Undone || st.DryRunID != "" {
		t.Errorf("again: %+v", st)
	}
	if _, z = zaehle(t, h); gruppe(z, "bestellungen").Places[0].Name != "Einkauf" {
		t.Errorf("its folders are kept: %+v", gruppe(z, "bestellungen").Places)
	}
}

// With a master password the start with Windows is no use, and the list says so.
func TestSchritteMasterPasswort(t *testing.T) {
	h, s := schritteServer(t), vollesPostfach(t)
	hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "master"), 200)
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	if n := holeUebersicht(t, h).Next; n == nil || !n.Schedule.Master || n.Schedule.Done || len(n.Results) != 0 {
		t.Errorf("%+v", n)
	}
	hol[map[string]any](t, h, "PUT", "/api/zeitplan", `{"intervalHours":2}`, 200)
	if n := holeUebersicht(t, h).Next; !n.Schedule.Done {
		t.Errorf("%+v", n.Schedule)
	}

	// Closed: gone for good, and what is not backed up is a problem as anywhere else
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"closed":true}`, 200)
	if u := holeUebersicht(t, h); u.Next != nil || !strings.Contains(problemTexte(u), "Noch nie gesichert.") {
		t.Errorf("closed: %+v %s", u.Next, problemTexte(u))
	}
}
