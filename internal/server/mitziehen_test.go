package server

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// The backup follows every run on the server, whoever started it. From the page: TestBackupFollowsRun; an agent: TestAgentAendert.

const belege = "7 Bestellungen & Belege" // where the rules sort the receipt „eBon“

// gesichert: the test mails are backed up in the inbox.
func gesichert(t *testing.T) (h *Server, data string, s *imaptest.Server, name string) {
	t.Helper()
	h, data = backupServer(t)
	s = testPostfach(t)
	name = konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	findet(t, h, "INBOX")
	return h, data, s, name
}

// findet waits until the search shows the receipt in this folder alone.
func findet(t *testing.T, h *Server, folder string) {
	t.Helper()
	warteBis(t, "the search for the mail in "+folder, func() (any, bool) {
		got := treffer(t, h, "eBon")
		return got, reflect.DeepEqual(got, []string{folder})
	})
}

func zurueck(t *testing.T, h *Server, name, run string) map[string]any {
	t.Helper()
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	b, _ := ersteAusgabe(warte(t, h))["backup"].(map[string]any)
	return b
}

// The schedule.
func TestZeitplanZiehtMit(t *testing.T) {
	h, _, s, name := gesichert(t)
	zeitplanDatei(t, h, `{"intervalHours":6,"steps":{"backup":true,"server":true}}`)
	if k := kurzLauf(t, h, VonZeitplan); k["status"] != "done" || k["moved"] != 3.0 || s.Count(t, "INBOX") != 1 {
		t.Fatalf("run: %v", k)
	}
	findet(t, h, belege)
	runs, err := sorter.ListRuns(h.s.StateDir, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs: %+v %v", runs, err)
	}
	if b := zurueck(t, h, name, runs[0].RunID); b["moved"] != 3.0 || s.Count(t, "INBOX") != 4 {
		t.Errorf("undone: %v", b)
	}
	findet(t, h, "INBOX")
}

// The command line touches the server and the log alone. The running program sees that, and so does the next backup.
func TestBefehlszeileZiehtMit(t *testing.T) {
	h, _, s, name := gesichert(t)
	conf, cred, err := sorter.LoadAccount(h.s.Accounts, h.s.Vault, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sorter.ConnectToSort(t.Context(), h.s.Accounts, name, cred, imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	rs, err := h.s.Rules().Load(name)
	if err != nil {
		t.Fatal(err)
	}
	sort := func() string {
		t.Helper()
		r, err := sorter.SortAccount(t.Context(), sorter.PlanOptions{Account: name, Conf: conf, Limit: 100, Client: c, Rules: rs}, true, h.s.StateDir, nil)
		if err != nil || r.Moved != 3 {
			t.Fatalf("sort: %+v %v", r, err)
		}
		return r.RunID
	}
	undo := func(run string) {
		t.Helper()
		if r, err := sorter.UndoRun(t.Context(), c, h.s.StateDir, name, run, nil); err != nil || r.Restored != 3 {
			t.Fatalf("undo: %+v %v", r, err)
		}
	}
	run := sort()
	findet(t, h, "INBOX")
	h.s.aufholen() // as with the upkeep
	findet(t, h, belege)
	undo(run)
	h.s.aufholen()
	findet(t, h, "INBOX")

	sort()
	start(t, h, "/api/backup/run", `{}`)
	if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" {
		t.Fatalf("backup: %v", j)
	}
	findet(t, h, belege)
	if s.Count(t, "INBOX") != 1 {
		t.Errorf("%d in the inbox", s.Count(t, "INBOX"))
	}

	// Undone before anybody followed: nothing happens in the backup
	for i := range 3 {
		s.Add(t, "INBOX", mailRaw(20+i, "REWE eBon <ebon@rewe.de>", fmt.Sprintf("Kassenzettel %d", i)))
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	undo(sort())
	vorher := indexJob(h)
	h.s.aufholen()
	if warteIndex(t, h); indexJob(h) != vorher {
		t.Error("the index was updated for nothing")
	}
}

// An index job the owner started is at the backup: the run goes ahead, and the backup follows once that is through.
func TestSortierenBeiBelegtemBackup(t *testing.T) {
	h, data, s, name := gesichert(t)
	for i := range 400 { // enough that it is still running when the run is through
		dir := filepath.Join(data, "alt", "INBOX", fmt.Sprintf("m%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "m.eml"), []byte(mailRaw(i+100, "Alt <alt@example.org>", fmt.Sprintf("Altbestand %d", i))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	j := probelauf(t, h)
	start(t, h, "/api/suche/index", `{}`)
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	r := ersteAusgabe(warte(t, h))
	if !h.s.Search.IsIndexing() {
		t.Skip("the index was faster")
	}
	if b, _ := r["backup"].(map[string]any); r["moved"] != 3.0 || b["open"] != 3.0 || b["moved"] != 0.0 || s.Count(t, "INBOX") != 1 {
		t.Fatalf("moved: %v", r)
	}
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200); l.Runs[0].Accounts[0].BackupOpen != 3 {
		t.Errorf("in the list: %+v", l.Runs[0])
	}
	findet(t, h, belege)
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200); l.Runs[0].Accounts[0].BackupOpen != 0 {
		t.Errorf("in the list afterwards: %+v", l.Runs[0])
	}
	warteIndex(t, h)
	if b := zurueck(t, h, name, r["runId"].(string)); b["moved"] != 3.0 {
		t.Errorf("undone: %v", b)
	}
	findet(t, h, "INBOX")
}

// A file of the backup is open in another program: the result says so, and the mail follows later.
func TestSortierenBeiOffenerDatei(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere an open file does not hold its folder")
	}
	h, data, _, name := gesichert(t)
	mails, err := filepath.Glob(filepath.Join(data, name, "INBOX", "*eBon*", "*.eml"))
	if err != nil || len(mails) != 1 {
		t.Fatalf("%v %v", mails, err)
	}
	f, err := os.Open(mails[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, probelauf(t, h)["dryRunId"]))
	r := ersteAusgabe(warte(t, h))
	if b, _ := r["backup"].(map[string]any); r["moved"] != 3.0 || b["moved"] != 2.0 || b["open"] != 1.0 {
		t.Fatalf("moved: %v", r)
	}
	warteIndex(t, h)
	findet(t, h, "INBOX")
	f.Close()
	h.s.aufholen()
	findet(t, h, belege)
}

// While a sync runs, or anything else, nobody catches up in between.
func TestAufholenWartet(t *testing.T) {
	h, _, _, name := gesichert(t)
	run := sortiere(t, h)
	warteIndex(t, h)
	if err := os.WriteFile(filepath.Join(h.s.StateDir, "undone.jsonl"),
		[]byte(fmt.Sprintf(`{"account":%q,"runId":%q,"at":%q,"total":3,"restored":3,"mails":["<m1@test>","<m2@test>","<m3@test>"]}`+"\n", name, run, sorter.Stamp())), 0o644); err != nil {
		t.Fatal(err)
	}
	h.s.mu.Lock()
	h.s.korrektur = true
	h.s.mu.Unlock()
	h.s.aufholen()
	findet(t, h, belege)
	h.s.mu.Lock()
	h.s.korrektur = false
	h.s.mu.Unlock()
	h.s.aufholen()
	findet(t, h, "INBOX")
}
