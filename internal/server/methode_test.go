package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// One method per mailbox: what each lets happen on the server, and what a data folder of an earlier version becomes.

// methode sets it as the page „Postfächer“ does.
func methode(t *testing.T, h *Server, name string, m accounts.Method) {
	t.Helper()
	hol[any](t, h, "PATCH", "/api/konten/"+name, fmt.Sprintf(`{"method":%q}`, m), 200)
}

func methodeVon(t *testing.T, h *Server, name string) string {
	t.Helper()
	k, err := h.s.Accounts.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	if k.Paused {
		return "paused"
	}
	return string(k.Method)
}

// altesKonto: the two switches of an earlier version, and its date.
type altesKonto struct {
	sorts, saves bool
	since        string
}

// alterOrdner makes the data folder one of a version without methods: only the old switches, and this schedule.json (empty: none).
func alterOrdner(t *testing.T, h *Server, konten map[string]altesKonto, zeitplan string) {
	t.Helper()
	var alle map[string]map[string]any
	if err := json.Unmarshal([]byte(lies(t, h.s.Accounts.File)), &alle); err != nil {
		t.Fatal(err)
	}
	for name, k := range konten {
		delete(alle[name], "method")
		delete(alle[name], "paused")
		sorter := alle[name]["sorter"].(map[string]any)
		sorter["enabled"], sorter["since"] = k.sorts, k.since
		alle[name]["backup"] = map[string]any{"enabled": k.saves}
	}
	b, err := json.Marshal(alle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.s.Accounts.File, b, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(filepath.Dir(h.s.Accounts.File), "account-methods.json"))
	os.Remove(h.s.ZeitplanFile)
	if zeitplan != "" {
		if err := os.WriteFile(h.s.ZeitplanFile, []byte(zeitplan), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// With „Nur sichern“ no way leads to a command that moves or deletes: not even a folder is opened for writing. Everything was prepared while the mailbox was
// sorted, so that there is something each of them could move.
func TestNurSichernBewegtNichts(t *testing.T) {
	h, _ := backupServer(t)
	dir := t.TempDir()
	h.s.UnbestaetigtFile, h.s.LaeufeFile = filepath.Join(dir, "unconfirmed.json"), filepath.Join(dir, "runs.jsonl")
	zeitplanDatei(t, h, "")
	s, name := spamPostfach(t, h)
	s.Add(t, "INBOX", geprueft(40, "Museum <kasse@museum.example>", "Ihre Anfrage", unsigniert))
	s.Add(t, "INBOX", mailRaw(41, "Verein <post@verein.example>", "Halle geschlossen"))
	regelAnlegen(t, h, `{"folder":"lesen","suggest":true,"conditions":[{"field":"from","value":"verein.example"}]}`)
	if k := kurzLauf(t, h, VonZeitplan); k["status"] != "done" || k["moved"].(float64) < 4 {
		t.Fatalf("the run before: %v", k)
	}
	warteIndex(t, h)
	u := holeUebersicht(t, h)
	if u.Aside.Count == 0 || len(u.Suggest) != 1 || len(u.Genuine.Senders) == 0 {
		t.Fatalf("nothing prepared: %+v %+v %+v", u.Aside, u.Suggest, u.Genuine)
	}
	runs, err := sorter.ListRuns(h.s.StateDir, 1)
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	run := runs[0].RunID
	hand := korrigiere(t, h, name, run, "<m1@test>", "lesen", 200)["runId"].(string)
	s.Add(t, "INBOX", mailRaw(42, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 14.10."))
	dry := probelauf(t, h)["dryRunId"].(string)

	methode(t, h, name, accounts.BackupOnly)
	davor := s.Commands()
	if !slices.ContainsFunc(davor, func(c string) bool { return strings.HasPrefix(c, "MOVE ") }) {
		t.Fatalf("the test server notes no moves: %q", davor)
	}
	for _, x := range []struct{ what, path, body string }{
		{"a dry run by hand", "/api/sorter/run", `{}`},
		{"a dry run of this account", "/api/sorter/run", fmt.Sprintf(`{"account":%q}`, name)},
		{"a dry run from before", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, dry)},
		{"undoing a run", "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run)},
		{"„Falscher Ordner“", "/api/sorter/korrektur", fmt.Sprintf(`{"account":%q,"runId":%q,"messageId":"<m2@test>","folder":"lesen"}`, name, run)},
		{"„Falscher Ordner“, back", "/api/sorter/korrektur/zurueck", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, hand)},
		{"„Unbestätigt“", "/api/unbestaetigt", fmt.Sprintf(`{"account":%q,"address":"kasse@museum.example","genuine":true}`, name)},
		{"„Vielleicht kein Spam“", "/api/keinspam", fmt.Sprintf(`{"account":%q,"address":"anna@bekannt.example","genuine":true}`, name)},
		{"„Zum Durchgehen“", "/api/vorschlaege", fmt.Sprintf(`{"mails":[{"account":%q,"messageId":"<m41@test>"}]}`, name)},
	} {
		w := do(h, "POST", x.path, x.body, true)
		if w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d %s", x.what, w.Code, w.Body)
			if w.Code == 200 && strings.HasPrefix(x.path, "/api/sorter/") {
				warte(t, h)
			}
		} else if !strings.Contains(w.Body.String(), "Postfach sortieren") {
			t.Errorf("%s says not why: %s", x.what, w.Body)
		}
	}
	for _, trigger := range []string{VonZeitplan, VonTray, VonOberflaeche} {
		if k := kurzLauf(t, h, trigger); k["status"] != "done" || k["problem"] != nil || k["moved"] != 0.0 {
			t.Errorf("run, %s: %v", trigger, k)
		}
	}
	if d := s.Commands()[len(davor):]; len(d) != 0 {
		t.Errorf("sent to the server: %q", d)
	}

	// None of it is offered either, and the list of runs says why there is no way back
	if u = holeUebersicht(t, h); u.Aside.Count != 0 || len(u.Suggest) != 0 || len(u.Genuine.Senders) != 0 || u.Plan.Steps.Server {
		t.Errorf("still offered: %+v %+v %+v %+v", u.Aside, u.Suggest, u.Genuine, u.Plan)
	}
	fest := func(want string) {
		t.Helper()
		n := 0
		for _, l := range hol[laufListe](t, h, "GET", "/api/laeufe", "", 200).Runs {
			for _, k := range l.Accounts {
				if k.RunID != "" {
					if n++; k.Locked != want {
						t.Errorf("run %s: %q, want %q", k.RunID, k.Locked, want)
					}
				}
			}
		}
		if n < 2 {
			t.Errorf("%d runs", n)
		}
	}
	fest("Nur sichern")

	// The connection itself refuses, whoever asked for it
	conf, cred, err := sorter.LoadAccount(h.s.Accounts, h.s.Vault, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sorter.ConnectToSort(t.Context(), h.s.Accounts, name, cred, imapx.Options{Plain: true}); err == nil {
		t.Error("a connection to sort with")
	}
	c, err := sorter.Connect(t.Context(), cred, imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	rs, err := h.s.Rules().Load(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sorter.SortAccount(t.Context(), sorter.PlanOptions{Account: name, Conf: conf, Limit: 100, Client: c, Rules: rs}, true, t.TempDir(), nil); err == nil {
		t.Error("a connection that reads sorts")
	}
	if d := s.Commands()[len(davor):]; len(d) != 0 {
		t.Errorf("sent to the server: %q", d)
	}

	// Switched back, the run can be undone, and what was open is offered again
	methode(t, h, name, accounts.SortServer)
	fest("")
	if u = holeUebersicht(t, h); u.Aside.Count == 0 || len(u.Suggest) != 1 || len(u.Genuine.Senders) == 0 {
		t.Errorf("switched back: %+v %+v %+v", u.Aside, u.Suggest, u.Genuine)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	if r := ersteAusgabe(warte(t, h)); r["restored"].(float64) < 3 {
		t.Errorf("undone: %v", r)
	}
}

// Restoring and copying to another account add mails with every method, and that is all they do. The draft of an agent: TestAgentNurSichern.
func TestNurSichernAusnahmen(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	methode(t, h, name, accounts.BackupOnly)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	p := jsonOf(t, do(h, "POST", "/api/backup/restore/plan", fmt.Sprintf(`{"account":%q,"folder":"INBOX"}`, name), true).Body)
	start(t, h, "/api/backup/restore/run", fmt.Sprintf(`{"planId":%q}`, p["planId"]))
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["status"] != "done" || j["restored"] != 4.0 {
		t.Fatalf("restored: %v", j)
	}

	to := imaptest.Start(t, imaptest.Options{User: "neu@example.org"})
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"neu@example.org","host":"127.0.0.1","port":%d}`, to.Port), true)
	neu := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	do(h, "POST", "/api/konten/"+neu+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), true)
	if m := methodeVon(t, h, neu); m != string(accounts.BackupOnly) {
		t.Errorf("a new account without a word on its method: %s", m)
	}
	start(t, h, "/api/transfer/check", fmt.Sprintf(`{"from":%q,"to":%q}`, name, neu))
	warteAuf(t, h, "/api/transfer/job")
	id := jsonOf(t, do(h, "GET", "/api/transfer/plan", "", true).Body)["plan"].(map[string]any)["id"]
	start(t, h, "/api/transfer/run", fmt.Sprintf(`{"id":%q,"folders":["INBOX"]}`, id))
	if j := warteAuf(t, h, "/api/transfer/job"); j["status"] != "done" || j["copied"] != 4.0 {
		t.Fatalf("copied: %v", j)
	}
	for _, x := range []*imaptest.Server{s, to} {
		if m := x.Moving(); len(m) != 0 {
			t.Errorf("moved: %q", m)
		}
	}
	if slices.ContainsFunc(s.Commands(), func(c string) bool { return !strings.Contains(c, "Wiederhergestellt") }) {
		t.Errorf("beside the restored mails: %q", s.Commands())
	}
}

// An agent sees the method, may look what the rules would do and file a draft. Moving and undoing are refused, and it learns why.
func TestAgentNurSichern(t *testing.T) {
	f := agentServer(t)
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","rules":"off","drafts":"free","sort":"free"}`)
	cs := f.sitzung(token)
	method := func() string {
		k := f.ok(cs, "list_accounts", nil)["accounts"].([]any)[0].(map[string]any)
		return fmt.Sprint(k["method"], "; ", k["sorted_by_rules"])
	}
	if m := method(); m != "backed up and sorted by the rules on the server; true" {
		t.Errorf("sorted: %s", m)
	}
	id := f.ok(cs, "dry_run", nil)["dry_run_id"]
	f.ok(cs, "apply_dry_run", map[string]any{"dry_run_id": id})
	runs, err := sorter.ListRuns(f.h.s.StateDir, 1)
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	f.infoIMAP.Add(t, "INBOX", mailRaw(7, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
	id = f.ok(cs, "dry_run", nil)["dry_run_id"]

	methode(t, f.h, f.info, accounts.BackupOnly)
	davor := len(f.infoIMAP.Commands())
	if m := method(); !strings.HasPrefix(m, "only backed up") || !strings.HasSuffix(m, "; false") {
		t.Errorf("not sorted: %s", m)
	}
	for tool, args := range map[string]map[string]any{
		"apply_dry_run": {"dry_run_id": id},
		"undo_run":      {"account": f.info, "run_id": runs[0].RunID},
	} {
		if a := rufe(cs, tool, args); !a.fehler || !strings.Contains(a.text, "„Nur sichern“") || !strings.Contains(a.text, "Only the user can change the method") {
			t.Errorf("%s: %+v", tool, a)
		}
	}
	if a := rufe(cs, "dry_run", nil); !a.fehler || !strings.Contains(a.text, "sorted on the server") {
		t.Errorf("a dry run of all: %+v", a)
	}
	if m := f.ok(cs, "dry_run", map[string]any{"account": f.info}); m["accounts"].([]any)[0].(map[string]any)["would_move"] != 1.0 {
		t.Errorf("a dry run that only looks: %v", m)
	}
	if d := f.infoIMAP.Commands()[davor:]; len(d) != 0 {
		t.Errorf("sent to the server: %q", d)
	}
	f.infoIMAP.Create(t, "Drafts")
	f.ok(cs, "create_draft", map[string]any{"to": []string{"berger@example.org"}, "subject": "Angebot", "text": "Danke!"})
	if d := f.infoIMAP.Commands()[davor:]; !slices.Equal(d, []string{"APPEND Drafts"}) {
		t.Errorf("the draft: %q", d)
	}
	hol[any](t, f.h, "PATCH", "/api/konten/"+f.info, `{"paused":true}`, 200)
	if a := rufe(cs, "dry_run", map[string]any{"account": f.info}); !a.fehler || !strings.Contains(a.text, "paused") {
		t.Errorf("paused: %+v", a)
	}
}

// The draft of the AI, taken over and looked at: once an account is „Nur sichern“, its mails stay when the others move.
func TestEntwurfNurSichern(t *testing.T) {
	e := mitEntwurf(t)
	hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	e.kurse()
	p := e.probelauf()
	hol[map[string]any](t, e.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, e.stand().Token), 200)
	methode(t, e.h, kontoInfo, accounts.BackupOnly)
	hol[any](t, e.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q}`, p.DryRunID), 200)
	if j := warte(t, e.h); j["status"] != "done" || len(j["results"].([]any)) != 1 {
		t.Errorf("only the other one: %v", j)
	}
	if m := e.info.Moving(); len(m) != 0 || methodeVon(t, e.h, kontoInfo) != "backup" {
		t.Errorf("%q", m)
	}
}

// A data folder of today does after the change what it did before, and an earlier version on the new files sorts only what has „Postfach sortieren“.
func TestUmstellung(t *testing.T) {
	const (
		beides    = `{"intervalHours":6,"steps":{"backup":true,"server":true}}`
		ohneZwei  = `{"intervalHours":6,"steps":{"backup":true,"server":false}}`
		ohneEins  = `{"intervalHours":6,"steps":{"backup":false,"server":true}}`
		alterPlan = `{"intervalHours":6}` // from before there were steps
	)
	for _, tt := range []struct {
		name          string
		sorts, saves  bool
		zeitplan      string
		resorted      bool
		want          string
		moved         float64
		gesichertNeu  bool
		steps         Schritte // for an earlier version
		sorterEnabled bool     // the same
	}{
		{"sorted and backed up", true, true, beides, false, "sort-server", 3, false, Schritte{true, true}, true},
		{"the same from before there were steps", true, true, alterPlan, false, "sort-server", 3, false, Schritte{true, true}, true},
		{"step 2 not ticked", true, true, ohneZwei, false, "backup", 0, false, Schritte{Backup: true}, false},
		{"nobody has set the steps", true, true, "", false, "backup", 0, false, Schritte{Backup: true}, false},
		{"only backed up", false, true, beides, false, "backup", 0, false, Schritte{Backup: true}, false},
		{"the backup sorted by the rules", false, true, beides, true, "sort-backup", 0, false, Schritte{Backup: true}, false},
		{"sorted without a backup", true, false, beides, false, "sort-server", 3, true, Schritte{true, true}, true},
		{"step 1 not ticked", true, true, ohneEins, false, "sort-server", 3, true, Schritte{true, true}, true},
		{"both off", false, false, beides, false, "paused", 0, false, Schritte{Backup: true}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := backupServer(t)
			zeitplanDatei(t, h, "")
			s := testPostfach(t)
			name := konto(t, h, s.Port)
			if tt.resorted {
				methode(t, h, name, accounts.BackupOnly)
				start(t, h, "/api/backup/run", `{}`)
				warteAuf(t, h, "/api/backup/job")
				warteIndex(t, h)
				if r := backupAnwenden(t, h, backupNeu(t, h, name)); r["moved"] != 3.0 {
					t.Fatalf("re-sorted: %v", r)
				}
				warteIndex(t, h)
			}
			alterOrdner(t, h, map[string]altesKonto{name: {sorts: tt.sorts, saves: tt.saves}}, tt.zeitplan)
			for range 2 { // a second start changes nothing
				h = New(h.s.Config)
				if m := methodeVon(t, h, name); h.s.methodeFehler != nil || m != tt.want {
					t.Fatalf("method %s, want %s, %v", m, tt.want, h.s.methodeFehler)
				}
			}
			k := hol[struct{ Accounts []kontoOut }](t, h, "GET", "/api/konten", "", 200).Accounts[0]
			if (k.SavedFrom != "") != tt.gesichertNeu {
				t.Errorf("backed up from now on: %q", k.SavedFrom)
			}

			// What an earlier version reads
			var alt map[string]struct{ Sorter, Backup struct{ Enabled bool } }
			if err := json.Unmarshal([]byte(lies(t, h.s.Accounts.File)), &alt); err != nil {
				t.Fatal(err)
			}
			if z := h.s.zeitplanLesen(); z.Steps == nil || *z.Steps != tt.steps || alt[name].Sorter.Enabled != tt.sorterEnabled || alt[name].Backup.Enabled != (tt.want != "paused") {
				t.Errorf("for an earlier version: %+v, steps %+v", alt[name], z.Steps)
			}

			if tt.want == "paused" {
				if w := do(h, "POST", "/api/kurz/run", `{}`, true); w.Code == 200 {
					warteAuf(t, h, "/api/kurz/job")
				}
			} else if r := kurzLauf(t, h, VonZeitplan); r["moved"] != tt.moved || r["problem"] != nil {
				t.Errorf("run: %v", r)
			}
			if n := s.Count(t, "INBOX"); n != 4-int(tt.moved) || tt.moved == 0 && len(s.Moving()) != 0 {
				t.Errorf("%d in the inbox, %q", n, s.Moving())
			}
		})
	}
}

// The one date of the schedule becomes the date of every account.
func TestUmstellungDatum(t *testing.T) {
	h, _ := backupServer(t)
	zeitplanDatei(t, h, "")
	name := konto(t, h, testPostfach(t).Port)
	since := func() string {
		return hol[struct{ Accounts []kontoOut }](t, h, "GET", "/api/konten", "", 200).Accounts[0].Since
	}
	for zeitplan, want := range map[string]string{
		`{"intervalHours":6,"since":"2099-01-01"}`: "2099-01-01",
		`{"intervalHours":6}`:                      "2098-01-01", // its own one stays
	} {
		alterOrdner(t, h, map[string]altesKonto{name: {sorts: true, saves: true, since: "2098-01-01"}}, zeitplan)
		h = New(h.s.Config)
		if got := since(); got != want || h.s.zeitplanLesen().Since != "" {
			t.Errorf("%s: %q, want %q", zeitplan, got, want)
		}
	}
	if k := kurzLauf(t, h, VonZeitplan); k["moved"] != 0.0 {
		t.Errorf("mails from before the date: %v", k)
	}
}

// The files contradict each other because an earlier version changed them: the more careful one counts.
func TestAeltereFassungDazwischen(t *testing.T) {
	h, _ := backupServer(t)
	zeitplanDatei(t, h, "")
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	hol[any](t, h, "PUT", "/api/zeitplan", `{"intervalHours":6}`, 200)
	aendere := func(old, new string) {
		t.Helper()
		for _, file := range []string{h.s.Accounts.File, h.s.ZeitplanFile} {
			if b := lies(t, file); strings.Contains(b, old) {
				os.WriteFile(file, []byte(strings.Replace(b, old, new, 1)), 0o644)
				h = New(h.s.Config)
				return
			}
		}
		t.Fatalf("no %q", old)
	}
	soll := func(want string) {
		t.Helper()
		if got := methodeVon(t, h, name); got != want {
			t.Errorf("method %s, want %s", got, want)
		}
	}
	// Step 2 unticked there: the mailbox stays as it is from now on
	aendere(`"server": true`, `"server": false`)
	soll("backup")
	// Sorting switched off there, the method still says otherwise
	methode(t, h, name, accounts.SortServer)
	soll("sort-server")
	var e map[string]map[string]any
	json.Unmarshal([]byte(lies(t, h.s.Accounts.File)), &e)
	e[name]["sorter"].(map[string]any)["enabled"] = false
	b, _ := json.Marshal(e)
	os.WriteFile(h.s.Accounts.File, b, 0o644)
	h = New(h.s.Config)
	soll("backup")
	if k := kurzLauf(t, h, VonZeitplan); k["moved"] != 0.0 || len(s.Moving()) != 0 {
		t.Errorf("run: %v %q", k, s.Moving())
	}
}

// While something moves on a server the method stays what it is.
func TestMethodeWaehrendEinesLaufs(t *testing.T) {
	h, _ := kurzServer(t, nil)
	name := konto(t, h, testPostfach(t).Port)
	h.s.mu.Lock()
	h.s.job = &job{Kind: "apply", Status: "running"}
	h.s.mu.Unlock()
	hol[any](t, h, "PATCH", "/api/konten/"+name, `{"method":"backup"}`, 409)
	h.s.mu.Lock()
	h.s.job = nil
	h.s.mu.Unlock()
	hol[any](t, h, "PATCH", "/api/konten/"+name, `{"method":"gibtsnicht"}`, 400)
	methode(t, h, name, accounts.BackupOnly)
}
