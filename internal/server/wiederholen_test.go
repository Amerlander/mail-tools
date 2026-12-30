package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
)

// The setup asks for the method of each mailbox. It applies at once, but no run sorts a mailbox the setup is not done with, unless it has moved mails there.

func methodeWaehlen(t *testing.T, h *Server, m accounts.Method) setupOut {
	t.Helper()
	return hol[setupOut](t, h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"method":%q}`, m), 200)
}

// verbunden: a new installation right after the first mailbox is connected.
func verbunden(t *testing.T) (*Server, *imaptest.Server, string) {
	t.Helper()
	h, s := schritteServer(t), vollesPostfach(t)
	return h, s, hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200).Account.Name
}

func zeitplanStellen(t *testing.T, h *Server, body string) zeitplanAusgabe {
	t.Helper()
	return hol[zeitplanAusgabe](t, h, "PUT", "/api/zeitplan", body, 200)
}

func TestEinrichtungFragtNachDerMethode(t *testing.T) {
	h, _, eins := verbunden(t)
	st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	if k := st.Accounts[0]; k.Asked || k.Method != accounts.BackupOnly || st.Suggest != accounts.SortServer {
		t.Fatalf("before the answer: %+v, suggested %s", k, st.Suggest)
	}
	hol[any](t, h, "PUT", "/api/einrichtung", `{"method":"gibtsnicht"}`, 400)
	hol[any](t, h, "PUT", "/api/einrichtung", `{"method":"backup","account":"fremd"}`, 409)
	if st = methodeWaehlen(t, h, accounts.SortBackup); !st.Accounts[0].Asked || st.Accounts[0].Method != accounts.SortBackup || st.Suggest != accounts.SortBackup {
		t.Errorf("answered: %+v", st)
	}

	// The next one gets the last choice suggested, and is asked for itself
	_, body := zweitesPostfach(t, "zwei")
	st = hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body, 200)
	if st.Way != wayChoose || !st.Accounts[0].Asked || st.Accounts[1].Asked || st.Suggest != accounts.SortBackup {
		t.Errorf("a second one: %+v", st)
	}
	zwei := st.Accounts[1].Name
	st = hol[setupOut](t, h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"method":"backup","account":%q}`, zwei), 200)
	if st.Accounts[0].Method != accounts.SortBackup || st.Accounts[1].Method != accounts.BackupOnly || st.Suggest != accounts.BackupOnly {
		t.Errorf("both answered: %+v", st)
	}

	// By hand there is nothing to go through where nothing is sorted
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200); !st.Open || len(st.Accounts) != 1 || st.Account.Name != eins || st.Like != "" { // the one that is only backed up has no folders to take over
		t.Errorf("the way by hand: %+v", st)
	}
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open {
		t.Errorf("done: %+v", st)
	}
	if methodeVon(t, h, eins) != "sort-backup" || methodeVon(t, h, zwei) != "backup" {
		t.Error("the methods are not those chosen")
	}

	// Asked again after it was done, for a further account, the last choice still stands
	_, body = zweitesPostfach(t, "drei")
	if st = hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body, 200); st.Accounts[0].Asked || st.Suggest != accounts.BackupOnly {
		t.Errorf("a further one: %+v", st)
	}
}

// With only „Nur sichern“ chosen, the way by hand is over before it begins.
func TestEinrichtungNurSichern(t *testing.T) {
	h, s, name := verbunden(t)
	methodeWaehlen(t, h, accounts.BackupOnly)
	if st := hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200); st.Open || !st.More {
		t.Errorf("%+v", st)
	}
	if k := kurzLauf(t, h, VonOberflaeche); k["status"] != "done" || k["moved"] != 0.0 || s.Count(t, "INBOX") != 8 || methodeVon(t, h, name) != "backup" {
		t.Errorf("run: %v", k)
	}
}

// Whatever starts a run: it sorts nothing before the owner has let the setup move the mails, and goes on by the method afterwards. The schedule asks nothing any more.
func TestEinrichtungLaesstLaeufeWarten(t *testing.T) {
	h, s, name := verbunden(t)
	hol[any](t, h, "PUT", "/api/autostart", `{"enabled":true}`, 200)
	methodeWaehlen(t, h, accounts.SortServer)
	z := zeitplanStellen(t, h, `{"intervalHours":6}`)
	if z.Steps.Server || z.Does != "backup" || h.s.zeitplanLesen().Steps.Server {
		t.Errorf("while the setup is at it: %+v", z)
	}
	for _, trigger := range []string{VonZeitplan, VonTray, VonOberflaeche} {
		if k := kurzLauf(t, h, trigger); k["status"] != "done" || k["moved"] != 0.0 || s.Count(t, "INBOX") != 8 {
			t.Errorf("%s: %v", trigger, k)
		}
	}
	h = New(h.s.Config) // the file for an earlier version says „not sorted“, which is no change of the method
	if m := methodeVon(t, h, name); m != "sort-server" {
		t.Fatalf("after a restart: %s", m)
	}

	id, _ := zaehle(t, h)
	verschiebe(t, h, id)
	rest := s.Count(t, "INBOX")
	s.Add(t, "INBOX", setupMail(90, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 14.10."))
	if z = hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); !z.Steps.Server || z.Does != "sort-server" || !h.s.zeitplanLesen().Steps.Server {
		t.Errorf("moved: %+v", z)
	}
	if k := kurzLauf(t, h, VonZeitplan); k["moved"] != 1.0 || s.Count(t, "INBOX") != rest {
		t.Errorf("run after it: %v", k)
	}
	st := hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	if n := holeUebersicht(t, h).Next; st.Open || !n.Schedule.Done {
		t.Errorf("done: %+v %+v", st, n)
	}
}

// Everything the setup moved is taken back: the next run would move it again, so the mailbox is only backed up from then on. Not where the owner has said so
// under „Postfächer“.
func TestEinrichtungRueckgaengig(t *testing.T) {
	for _, selbst := range []bool{false, true} {
		h, _, name := verbunden(t)
		methodeWaehlen(t, h, accounts.SortServer)
		id, _ := zaehle(t, h)
		verschiebe(t, h, id)
		st := hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
		want := "backup"
		if selbst {
			methode(t, h, name, accounts.SortServer)
			want = "sort-server"
		}
		start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, st.Runs[0].RunID))
		warte(t, h)
		if m := methodeVon(t, h, name); m != want {
			t.Errorf("chosen elsewhere %v: %s, want %s", selbst, m, want)
		}
		if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", fmt.Sprintf(`{"again":%q}`, name), 200); st.Accounts[0].Asked {
			t.Errorf("once more, without asking: %+v", st)
		}
	}
}

// „Backup sortieren“: a run leaves the backup in the order of the mailbox until the owner is done with the rules, and files everything after that.
func TestEinrichtungBackupSortieren(t *testing.T) {
	h, s, name := verbunden(t)
	methodeWaehlen(t, h, accounts.SortBackup)
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"way":"self"}`, 200)
	id, z := zaehle(t, h)
	if gruppe(z, "bestellungen").N != 2 {
		t.Errorf("the look: %+v", z)
	}
	if w := do(h, "POST", "/api/einrichtung/verschieben", fmt.Sprintf(`{"dryRunId":%q,"groups":["bestellungen","rechnungen","benachrichtigungen","newsletter"]}`, id), true); w.Code < 400 || len(s.Moving()) != 0 {
		t.Errorf("moved on the server: %d %q", w.Code, s.Moving())
	}
	gefiled := func(want int) {
		t.Helper()
		k := kurzLauf(t, h, VonOberflaeche)
		if msg := k["message"].(string); k["status"] != "done" || k["problem"] != nil || strings.Contains(msg, "im Backup einsortiert") != (want > 0) {
			t.Errorf("run: %v", k)
		}
		l := h.s.laeufeListe()[0]
		if len(l.Backup) != 1 || l.Backup[0].Filed != want {
			t.Errorf("filed: %+v, want %d", l.Backup, want)
		}
	}
	gefiled(0)
	if !slices.Contains(h.s.einzurichten(), name) {
		t.Fatal("the setup is over")
	}
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	gefiled(5)
	if s.Count(t, "INBOX") != 8 || len(s.Moving()) != 0 {
		t.Errorf("the mailbox: %q", s.Moving())
	}
}

// What a schedule from before the methods does it goes on doing.
func TestWiederholenBestehenderZeitplan(t *testing.T) {
	h, _, name := verbunden(t)
	methodeWaehlen(t, h, accounts.SortServer)
	id, _ := zaehle(t, h)
	verschiebe(t, h, id)
	hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200)
	hol[any](t, h, "PUT", "/api/autostart", `{"enabled":true}`, 200)
	for file, want := range map[string]Schritte{
		`{"intervalHours":6}`: {Backup: true, Server: true}, // from before there was the choice of the steps
		`{"intervalHours":6,"steps":{"backup":true,"server":false}}`:                  {Backup: true},
		`{"intervalHours":6,"undecided":true,"steps":{"backup":true,"server":false}}`: {Backup: true}, // it still asked
		`{"intervalHours":0,"steps":{"backup":true,"server":false}}`:                  {Backup: true},
		`{"intervalHours":6,"steps":{"backup":true,"server":true}}`:                   {Backup: true, Server: true},
	} {
		alterOrdner(t, h, map[string]altesKonto{name: {sorts: true, saves: true}}, file)
		h = New(h.s.Config)
		z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200)
		if z.Steps != want {
			t.Errorf("%s: %+v", file, z)
		}
		if n := holeUebersicht(t, h).Next; n.Schedule.Done != (z.IntervalHours > 0) {
			t.Errorf("%s: %+v", file, n.Schedule)
		}
		if z = zeitplanStellen(t, h, `{"intervalHours":12}`); z.Steps != want {
			t.Errorf("%s, another interval: %+v", file, z)
		}
	}
}
