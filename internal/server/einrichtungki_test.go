package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/assistant"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"

	mailtools "mail-tools"
)

// Several accounts in the assistant for a new installation, with the AI and without it.

// zweitesPostfach: an order and a mail of a person, as another account.
func zweitesPostfach(t *testing.T, name string) (*imaptest.Server, string) {
	s := imaptest.Start(t, imaptest.Options{User: name + "@toepferei-holt.example"})
	s.Add(t, "INBOX", setupMail(1, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
	s.Add(t, "INBOX", setupMail(2, neu, "Oma <oma@example.org>", "Sonntag?"))
	return s, fmt.Sprintf(`{"user":"%s@toepferei-holt.example","host":"127.0.0.1","port":%d,"password":%q,"mode":"hello","another":true}`, name, s.Port, imaptest.Password)
}

func namen(st setupOut) string {
	var out []string
	for _, k := range st.Accounts {
		n := "?"
		if k.Mails != nil {
			n = fmt.Sprint(*k.Mails)
		}
		out = append(out, strings.SplitN(k.Name, "@", 2)[0]+" "+n)
	}
	return strings.Join(out, ", ")
}

func TestEinrichtungMehrereVonHand(t *testing.T) {
	h, s := leererServer(t, true, signiert), vollesPostfach(t)
	st := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200)
	if st.Way != wayChoose || len(st.Accounts) != 1 {
		t.Fatalf("one account: %+v", st)
	}
	erstes := st.Account.Name
	zwei, body := zweitesPostfach(t, "zwei")
	hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body, 200)
	drei, body := zweitesPostfach(t, "drei")
	st = hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body, 200)
	if st.Way != wayChoose || st.Account.Name != erstes || len(st.Accounts) != 3 || !strings.HasSuffix(namen(st), " 8, "+st.Accounts[1].Name+" 2, "+st.Accounts[2].Name+" 2") {
		t.Fatalf("three accounts: %+v: %s", st, namen(st))
	}
	alle := func() []string { return []string{st.Accounts[0].Name, st.Accounts[1].Name, st.Accounts[2].Name} }()
	zeitplan := func(want ...string) { // what a run may sort: only what the owner let the assistant move in
		t.Helper()
		if got, err := h.s.sortiertVon(); err != nil || !slices.Equal(got, want) {
			t.Errorf("a run sorts %v %v, want %v", got, err, want)
		}
	}
	zeitplan()

	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200)
	if w := do(h, "POST", "/api/einrichtung/verbinden", strings.Replace(body, "drei@", "vier@", 1), true); w.Code != 409 {
		t.Errorf("one more after the way was chosen: %d", w.Code)
	}
	id, _ := zaehle(t, h)
	verschiebe(t, h, id)
	zeitplan(alle[0])
	st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	if !st.Open || st.Account.Name != alle[1] || st.Step != stepLook || st.Like == "" || st.DryRunID != "" || len(st.Runs) != 0 || len(st.Accounts) != 2 {
		t.Fatalf("the next one: %+v", st)
	}
	zeitplan(alle[0])

	// The second one goes away meanwhile
	hol[any](t, h, "DELETE", "/api/konten/"+alle[1], "", 200)
	if st = hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200); !st.Open || st.Account.Name != alle[2] || len(st.Accounts) != 1 {
		t.Fatalf("after one was removed: %+v", st)
	}
	id, _ = zaehle(t, h)
	verschiebe(t, h, id)
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open || !st.More || len(st.Accounts) != 0 {
		t.Errorf("all done: %+v", st)
	}
	zeitplan(alle[2], alle[0]) // as in accounts.json
	if zwei.Count(t, "INBOX") != 2 || drei.Count(t, "INBOX") != 1 {
		t.Errorf("inboxes: %d, %d", zwei.Count(t, "INBOX"), drei.Count(t, "INBOX"))
	}
	if z := h.s.setupLesen(); len(z.konten()) != 2 || z.konten()[0].Account != erstes {
		t.Errorf("setup.json: %+v", z)
	}
}

// A setup.json from before there was a choice goes on where it was, by hand.
func TestEinrichtungAlterStand(t *testing.T) {
	h, s := leererServer(t, true, signiert), vollesPostfach(t)
	name := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200).Account.Name
	os.WriteFile(h.s.SetupFile, fmt.Appendf(nil, `{"account":%q,"step":"suggest","left":true,"named":true}`, name), 0o644)
	st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	if !st.Open || !st.Left || st.Way != waySelf || st.Step != stepSuggest || st.Account.Name != name {
		t.Fatalf("goes on: %+v", st)
	}
	id, _ := zaehle(t, h)
	verschiebe(t, h, id)
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open || !st.More {
		t.Errorf("done: %+v", st)
	}
}

// kiServer: three accounts are connected, and the AI is a program that writes a folder with a rule for one sender.
func kiServer(t *testing.T) (*assistentTest, []string, []*imaptest.Server) {
	t.Helper()
	c := leererServer(t, true, signiert).s.Config
	dir := filepath.Dir(c.SetupFile)
	if _, err := rules.CreateFor(true, dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	c.AssistentFile = filepath.Join(dir, "assistant.json")
	a := &assistentTest{entwurfTest: entwurfTest{T: t, dir: dir}, konfig: c}
	a.neu(programm(func(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
		w, err := a.verbinde(ctx, job)
		if err != nil {
			return err
		}
		defer w.s.Close()
		if text, ok := w.ruf("senders", map[string]any{}); !ok {
			return fmt.Errorf("senders: %s", text)
		}
		b, _ := os.ReadFile(filepath.Join(job.Dir, rules.FoldersFile))
		if strings.Contains(job.Prompt, "whole inboxes") && !strings.Contains(string(b), `"familie"`) {
			s := strings.Replace(string(b), `"folders": [`, `"folders": [{ "key": "familie", "path": ["Familie"], "icon": "herz", "color": "rot" },`, 1)
			s = strings.Replace(s, `"folders": ["lesen"]`, `"folders": ["lesen", "familie"]`, 1)
			os.WriteFile(filepath.Join(job.Dir, rules.FoldersFile), []byte(s), 0o644)
			os.WriteFile(filepath.Join(job.Dir, "common", "85-familie.json"), []byte(`{ "rules": [{ "id": "familie", "folder": "familie", "when": { "from": "oma@example.org" } }] }`), 0o644)
		}
		on(assistant.Event{Text: "Fertig. " + job.Prompt})
		return nil
	}))
	eins := vollesPostfach(t)
	hol[setupOut](t, a.h, "POST", "/api/einrichtung/verbinden", verbinde(eins.Port, imaptest.Password, "hello"), 200)
	zwei, body := zweitesPostfach(t, "zwei")
	hol[setupOut](t, a.h, "POST", "/api/einrichtung/verbinden", body, 200)
	drei, body := zweitesPostfach(t, "drei")
	var all []string
	for _, k := range hol[setupOut](t, a.h, "POST", "/api/einrichtung/verbinden", body, 200).Accounts {
		all = append(all, k.Name)
		hol[setupOut](t, a.h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"method":"sort-server","account":%q}`, k.Name), 200)
	}
	return a, all, []*imaptest.Server{eins, zwei, drei}
}

func (a *assistentTest) einrichtung() setupOut {
	a.Helper()
	return hol[setupOut](a.T, a.h, "GET", "/api/einrichtung", "", 200)
}

func (a *assistentTest) uebernimm() entwurfAus {
	a.Helper()
	x := a.entwurfTest.stand()
	if !x.Open || len(x.Problems) != 0 || x.Plan == nil || x.Plan.Stale || x.Plan.Partly {
		a.Fatalf("draft: %+v %+v", x, x.Plan)
	}
	hol[any](a.T, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, x.Token), 200)
	return x
}

func TestEinrichtungMitKI(t *testing.T) {
	a, konten, s := kiServer(t)
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	if st := a.einrichtung(); st.Way != wayAI || st.AI != aiTalk && st.AI != aiDraft {
		t.Errorf("while it works: %+v", st)
	}
	g := a.ende()
	if g.State != gesprFertig || !slices.Equal(g.Accounts, slices.Sorted(slices.Values(konten))) {
		t.Fatalf("end: %+v", g)
	}
	if text := g.Messages[len(g.Messages)-1].Text; !strings.Contains(text, "first time") {
		t.Errorf("it was told: %s", text)
	}
	if st := a.einrichtung(); st.AI != aiDraft || !st.Open {
		t.Errorf("the suggestion is there: %+v", st)
	}
	hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"left":true}`, 200)
	a.neu(a.konfig.Assistenten...) // left, and started anew
	if st := a.einrichtung(); st.AI != aiDraft || !st.Left {
		t.Errorf("after a restart: %+v", st)
	}
	a.probelauf()

	// Nothing has sorted these accounts yet, so also what the supplied rules sort is new
	x := a.uebernimm()
	for i, want := range []entwurfKonto{{Total: 8, New: 6}, {Total: 2, New: 2}, {Total: 2, New: 2}} {
		want.Account, want.First = konten[i], true
		j := slices.IndexFunc(x.Plan.Accounts, func(k entwurfKonto) bool { return k.Account == konten[i] })
		if x.Plan.Accounts[j] != want {
			t.Errorf("numbers: %+v, want %+v", x.Plan.Accounts[j], want)
		}
	}
	st := a.einrichtung()
	if st.AI != aiMove || !st.Open {
		t.Fatalf("taken over: %+v", st)
	}
	if got, _ := a.h.s.sortiertVon(); len(got) != 0 {
		t.Errorf("%v are sorted before anything was moved", got)
	}

	// One account keeps its mails, so it is not done
	hol[any](t, a.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q,"exclude":{%q:[0,1]}}`, a.entwurfTest.stand().Plan.DryRunID, konten[2]), 200)
	if j := warte(t, a.h); j["status"] != "done" {
		t.Fatalf("move: %v", j)
	}
	if n := []int{s[0].Count(t, "INBOX"), s[0].Count(t, "Familie"), s[1].Count(t, "INBOX"), s[2].Count(t, "INBOX")}; !slices.Equal(n, []int{2, 2, 0, 2}) {
		t.Errorf("on the servers: %v", n)
	}
	st = a.einrichtung()
	if !st.Open || st.Way != waySelf || st.Account.Name != konten[2] || len(st.Accounts) != 1 {
		t.Fatalf("the one left goes on by hand: %+v", st)
	}
	if got, _ := a.h.s.sortiertVon(); !slices.Equal(got, konten[:2]) {
		t.Errorf("sorted from now on: %v", got)
	}
	id, _ := zaehle(t, a.h)
	verschiebe(t, a.h, id)
	if st = hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open || !st.More {
		t.Errorf("done: %+v", st)
	}
	z := a.h.s.setupLesen()
	for _, k := range z.konten() {
		if len(k.Runs) != 1 || !k.Done {
			t.Errorf("runs: %+v", k)
		}
	}
	if len(z.konten()) != 3 {
		t.Errorf("setup.json: %+v", z)
	}
}

// A method for each: the rules are suggested for all three mailboxes, mails move in one, and with that all are done.
func TestEinrichtungMitKIJeMethode(t *testing.T) {
	a, konten, s := kiServer(t)
	for i, m := range []accounts.Method{accounts.SortServer, accounts.SortBackup, accounts.BackupOnly} {
		hol[setupOut](t, a.h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"method":%q,"account":%q}`, m, konten[i]), 200)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	if g := a.ende(); g.State != gesprFertig || len(g.Accounts) != 3 {
		t.Fatalf("end: %+v", g)
	} else if text := g.Messages[len(g.Messages)-1].Text; !strings.Contains(text, methodeFuerAgenten[accounts.SortBackup]) || !strings.Contains(text, methodeFuerAgenten[accounts.BackupOnly]) {
		t.Errorf("it does not know the methods: %s", text)
	}
	a.probelauf()
	if x := a.uebernimm(); len(x.Plan.Accounts) != 3 {
		t.Errorf("tried on: %+v", x.Plan.Accounts)
	}
	if st := a.einrichtung(); st.AI != aiMove || !st.Open {
		t.Fatalf("taken over: %+v", st)
	}
	hol[any](t, a.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q}`, a.entwurfTest.stand().Plan.DryRunID), 200)
	if j := warte(t, a.h); j["status"] != "done" || len(j["results"].([]any)) != 1 {
		t.Fatalf("move: %v", j)
	}
	if n := []int{s[0].Count(t, "INBOX"), s[1].Count(t, "INBOX"), s[2].Count(t, "INBOX")}; !slices.Equal(n, []int{2, 2, 2}) || len(s[1].Moving())+len(s[2].Moving()) != 0 {
		t.Errorf("on the servers: %v", n)
	}
	if st := a.einrichtung(); st.Open {
		t.Errorf("all are done: %+v", st)
	}
	for i, want := range []string{"sort-server", "sort-backup", "backup"} {
		if m := methodeVon(t, a.h, konten[i]); m != want {
			t.Errorf("%s: %s, want %s", konten[i], m, want)
		}
	}
}

// Without a mailbox sorted on the server, taking over is the last step.
func TestEinrichtungMitKIOhneServer(t *testing.T) {
	a, konten, _ := kiServer(t)
	for i, m := range []accounts.Method{accounts.SortBackup, accounts.SortBackup, accounts.BackupOnly} {
		hol[setupOut](t, a.h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"method":%q,"account":%q}`, m, konten[i]), 200)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	a.probelauf()
	a.uebernimm()
	if st := a.einrichtung(); st.Open {
		t.Errorf("taken over: %+v", st)
	}
}

// The suggestion is thrown away, or its dry run has run out after it was taken over.
func TestEinrichtungMitKIAndersWeiter(t *testing.T) {
	a, konten, _ := kiServer(t)
	zaehle(t, a.h) // looked at by hand first, then back to the choice
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	hol[any](t, a.h, "DELETE", "/api/entwurf", "", 200)
	if st := a.einrichtung(); st.Way != wayChoose || st.AI != "" || len(st.Accounts) != 3 {
		t.Errorf("thrown away: %+v", st)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	a.probelauf()
	if a.einrichtung().DryRunID == "" {
		t.Error("the count by hand still stands")
	}
	a.uebernimm()
	if st := a.einrichtung(); st.DryRunID != "" {
		t.Errorf("a count with the rules from before: %+v", st)
	}
	a.neu(a.konfig.Assistenten...) // no dry run survives a restart
	st := a.einrichtung()
	if st.Way != waySelf || !st.Open || st.Account.Name != konten[0] || len(st.Accounts) != 3 {
		t.Fatalf("by hand, with the new rules: %+v", st)
	}
	if _, z := zaehle(t, a.h); z.Total-z.Stay != 7 { // six as above and the spam, which is shown though its group is off
		t.Errorf("numbers: %+v", z)
	}
}

// „Neu einrichten“: from the present rules, or from the supplied ones without losing what the user made.
func TestNeuEinrichten(t *testing.T) {
	a := mitAssistent(t, nil)
	if !a.konfigSupplied() {
		t.Fatal("these rules began with the supplied ones")
	}
	hol[any](t, a.h, "POST", "/api/entwurf", "", 200)
	a.kurse()
	a.schreibe("common/50-bestellungen.json", `"id": "`, `"off": true, "id": "`)
	a.probelauf()
	a.uebernimm()

	var prompt string
	a.neu(programm(func(_ context.Context, job assistant.Job, _ func(assistant.Event)) error {
		prompt = job.Prompt
		return nil
	}))
	neu := func(more string, status int) {
		t.Helper()
		if w := do(a.h, "POST", "/api/assistent", `{"action":"setup","accounts":["info","privat"]`+more+`}`, true); w.Code != status {
			t.Fatalf("%s: %d %s", more, w.Code, w.Body)
		}
	}
	neu("", 200)
	a.ende()
	if x := a.entwurfTest.stand(); len(x.Changes) != 0 || !strings.Contains(prompt, "rules that apply now") {
		t.Errorf("from the present rules: %+v %s", x.Changes, prompt)
	}
	neu(`,"supplied":true`, 409) // there is a draft, which nobody throws away for this
	hol[any](t, a.h, "DELETE", "/api/entwurf", "", 200)
	neu(`,"supplied":true`, 200)
	a.ende()
	x := a.entwurfTest.stand()
	b, _ := json.Marshal(x.Changes)
	if len(x.Changes) != 1 || x.Changes[0].How != "eingeschaltet" || len(x.Problems) != 0 {
		t.Errorf("from the supplied rules: %s %v", b, x.Problems)
	}
	if b, _ := os.ReadFile(filepath.Join(x.Dir, "common", "05-kurse.json")); len(b) == 0 || !strings.Contains(prompt, "come with Mail-Tools") {
		t.Errorf("the user's rule is gone, or it was not told: %s", prompt)
	}
	if st := a.einrichtung(); st.Open {
		t.Errorf("this is not the assistant for a new installation: %+v", st)
	}
}

func (a *assistentTest) konfigSupplied() bool {
	a.neu(programm(func(context.Context, assistant.Job, func(assistant.Event)) error { return nil }))
	return a.stand().Supplied
}

// Both ways choose the same folders for the same mailboxes.
func TestEinrichtungBeideWegeGleicheOrdner(t *testing.T) {
	a, konten, s := kiServer(t)
	s[0].Create(t, "Einkäufe")
	s[0].Create(t, "Rechnung")
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	gewaehlt := func(k accounts.Account) string {
		b, _ := json.Marshal(map[string]any{"new": slices.Sorted(slices.Values(k.Sorter.NewFolders))})
		out := string(b)
		for _, key := range slices.Sorted(slices.Values(k.Sorter.FolderPaths.Keys())) {
			out += " " + key + "=" + k.Sorter.FolderPaths.Str(key)
		}
		return out
	}
	konto := func(name string) accounts.Account {
		t.Helper()
		k, err := a.h.s.Accounts.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	d, err := a.h.s.entwurf.box.Open()
	if err != nil {
		t.Fatal(err)
	}
	var ki []string
	for _, name := range konten {
		if konto(name).Sorter.FolderPaths.Len() != 0 {
			t.Errorf("%s has them before the draft is taken over", name)
		}
		ki = append(ki, gewaehlt(d.With(konto(name))))
	}
	if !strings.Contains(ki[0], "bestellungen=Einkäufe") || !strings.Contains(ki[0], "rechnungen=Rechnung") {
		t.Fatalf("with the AI: %v", ki)
	}
	hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200)
	for i, name := range konten {
		zaehle(t, a.h)
		if got := gewaehlt(konto(name)); got != ki[i] {
			t.Errorf("%d by hand:  %s\nwith the AI: %s", i, got, ki[i])
		}
		hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	}
}

// With the AI the switch for new senders is offered as by hand, another folder can be chosen, and the setup can end without a mail moved.
func TestEinrichtungMitKIOhneVerschieben(t *testing.T) {
	a, konten, s := kiServer(t)
	s[0].Create(t, "Einkäufe")
	s[1].Create(t, "Orders")
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"setup","first":true}`, 200)
	a.ende()
	a.probelauf()

	wohin := func() (out []string) {
		t.Helper()
		places := map[string]entwurfZiel{}
		for _, z := range a.entwurfTest.stand().Plan.Targets {
			if z.Key == "bestellungen" {
				for _, k := range z.Accounts {
					places[k.Account] = k
				}
			}
		}
		for _, k := range konten {
			out = append(out, places[k].Folder+" "+places[k].State)
		}
		return out
	}
	// Its own folder, whatever it is called, else the name of the account before
	if got := wohin(); !slices.Equal(got, []string{"Einkäufe there", "Orders there", "Einkäufe new"}) {
		t.Fatalf("folders: %v", got)
	}
	x := a.entwurfTest.stand()
	if len(x.Questions) != 0 {
		t.Errorf("still asks: %+v", x.Questions)
	}
	if x.NewSenders == nil || x.NewSenders.On || x.NewSenders.Key != rules.NewSendersKey {
		t.Fatalf("the switch for new senders: %+v", x.NewSenders)
	}

	// What the user chooses instead stays, also if it is what the rules say
	pfad := "/api/konten/" + konten[2] + "/ordner?entwurf"
	hol[any](t, a.h, "GET", pfad, "", 200)
	hol[any](t, a.h, "PUT", pfad, `{"places":[{"key":"bestellungen","name":"Bestellungen und Belege"}]}`, 200)
	if x = a.aendere(fmt.Sprintf(`{"do":"group","key":%q,"on":true}`, rules.NewSendersKey)); !x.NewSenders.On {
		t.Errorf("switched on: %+v", x.NewSenders)
	}
	a.probelauf()
	if got := wohin(); got[0] != "Einkäufe there" || got[2] != "Bestellungen und Belege new" {
		t.Errorf("after another choice: %v", got)
	}

	a.uebernimm()
	if on, err := a.h.s.Rules().SetsNewAside(); !on || err != nil {
		t.Errorf("taken over with the switch: %v %v", on, err)
	}
	st := hol[setupOut](t, a.h, "PUT", "/api/einrichtung", `{"method":"backup","done":true,"all":true}`, 200)
	if st.Open || !st.More || len(st.Accounts) != 0 || len(a.h.s.setupLesen().konten()) != 3 {
		t.Errorf("finished without moving: %+v", st)
	}
	if got, _ := sorter.AccountNames(a.h.s.Accounts, "all"); len(got) != 0 {
		t.Errorf("%v are sorted though the owner did not let it move", got)
	}
	if n := []int{s[0].Count(t, "INBOX"), s[1].Count(t, "INBOX"), s[2].Count(t, "INBOX")}; !slices.Equal(n, []int{8, 2, 2}) {
		t.Errorf("on the servers: %v", n)
	}
	if x := a.entwurfTest.stand(); x.NewSenders != nil {
		t.Errorf("the switch outside the setup: %+v", x.NewSenders)
	}

	if k, err := a.h.s.Accounts.Get(konten[0]); err != nil || k.Sorter.FolderPaths.Str("bestellungen") != "Einkäufe" {
		t.Errorf("the account: %v %v", k.Sorter.FolderPaths, err)
	}
}
