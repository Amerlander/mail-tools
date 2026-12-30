package server

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"mail-tools/internal/backup"
)

// Automatic index update: after a backup, a re-sorting and its undo, whoever started it; it makes way for the next run.

// warteIndex waits until no index update is running or about to start.
func warteIndex(t *testing.T, h *Server) {
	t.Helper()
	warteBis(t, "the index update", func() (any, bool) {
		h.s.mu.Lock()
		aussteht := h.s.indexAussteht()
		h.s.mu.Unlock()
		if !aussteht || h.s.Search == nil {
			return nil, !aussteht
		}
		return h.s.Search.Job(), false // not its status, which opens the index that is being written
	})
}

func start(t *testing.T, h http.Handler, path, body string) {
	t.Helper()
	if w := do(h, "POST", path, body, true); w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
}

// treffer: folder of each exact hit for the query (the search adds similar ones when there are few)
func treffer(t *testing.T, h http.Handler, q string) []string {
	t.Helper()
	out := []string{}
	hits, _ := jsonOf(t, do(h, "GET", "/api/suche/query?ohneSpam=0&q="+q, "", true).Body)["hits"].([]any)
	for _, x := range hits {
		if m := x.(map[string]any); m["fuzzy"] != true {
			out = append(out, m["folder"].(string))
		}
	}
	return out
}

func indexJob(h *Server) string {
	if j := h.s.Search.Job(); j != nil {
		return j.ID
	}
	return ""
}

func TestIndexNachBackupUndNachsortieren(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)

	// Backup from the interface: the first index too is built without being asked
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	if got := treffer(t, h, "Oma"); len(got) != 1 {
		t.Fatalf("nach der Sicherung: %v", got)
	}

	// A mail that arrives later is found after the next run, here from the tray
	s.Add(t, "INBOX", mailRaw(5, "Tante <tante@example.org>", "Streuselkuchen am Sonntag"))
	if got := treffer(t, h, "Streuselkuchen"); len(got) != 0 {
		t.Fatalf("vor der Sicherung: %v", got)
	}
	if _, err := h.s.startBackup(backup.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	h.s.Backup.Idle()
	warteIndex(t, h)
	if got := treffer(t, h, "Streuselkuchen"); len(got) != 1 {
		t.Fatalf("nach der zweiten Sicherung: %v", got)
	}

	// Dry run of the re-sorting: nothing moved, no update
	vorher := indexJob(h)
	j := backupNeu(t, h, name)
	if warteIndex(t, h); indexJob(h) != vorher {
		t.Error("Probelauf hat den Index aktualisiert")
	}

	// Applied: the index knows the new folder; undone: the old one again
	backupAnwenden(t, h, j)
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] == "INBOX" {
		t.Fatalf("nach dem Nachsortieren: %v", got)
	}
	runs := jsonOf(t, do(h, "GET", "/api/backup/resort/runs", "", true).Body)["runs"].([]any)
	runID := runs[0].(map[string]any)["runId"].(string)
	start(t, h, "/api/backup/resort/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, runID))
	warteAuf(t, h, "/api/backup/resort/job")
	warteIndex(t, h)
	if got := treffer(t, h, "eBon"); len(got) != 1 || got[0] != "INBOX" {
		t.Fatalf("nach dem Rueckgaengigmachen: %v", got)
	}
}

// job as the backup leaves it, already ended
// An index of an older version is rebuilt after the program starts, a current one or none is left alone
func TestRebuildOldIndex(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	konto(t, h, s.Port)
	h.RebuildOldIndex()
	if j := indexJob(h); j != "" {
		t.Fatalf("job without an index: %s", j)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	before := indexJob(h)
	if h.RebuildOldIndex(); indexJob(h) != before {
		t.Fatal("a current index was rebuilt")
	}

	st, err := h.s.Search.Status()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", st.IndexFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE meta SET value = '2' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if st, _ := h.s.Search.Status(); st.Ready {
		t.Fatal("an old index is used")
	}
	h.RebuildOldIndex()
	warteIndex(t, h)
	if got := treffer(t, h, "Oma"); indexJob(h) == before || len(got) != 1 {
		t.Fatalf("after the rebuild: %v", got)
	}
}

func endeBackup(status string, accounts ...*backup.JobAccount) *backup.Job {
	return &backup.Job{Status: status, Accounts: accounts}
}

func TestIndexNurWennGesichert(t *testing.T) {
	h, data := backupServer(t)
	if err := os.MkdirAll(filepath.Join(data, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		was    string
		job    *backup.Job
		update bool
	}{
		{"Fehler, nichts gesichert", endeBackup("done", &backup.JobAccount{Status: "fehler"}), false},
		{"abgebrochen, nichts gesichert", endeBackup("cancelled", &backup.JobAccount{Status: "abgebrochen"}), false},
		{"Fehler nach 2 Mails", endeBackup("done", &backup.JobAccount{Status: "fehler", Saved: 2}), true},
		{"abgebrochen nach 2 Mails", endeBackup("cancelled", &backup.JobAccount{Status: "abgebrochen", Saved: 2}), true},
		{"mittendrin abgestuerzt", endeBackup("error", &backup.JobAccount{Status: "läuft"}), true},
		{"ok", endeBackup("done", &backup.JobAccount{Status: "ok"}), true},
	} {
		vorher := indexJob(h)
		h.s.mu.Lock()
		h.s.index.nachlauf = true
		h.s.mu.Unlock()
		h.s.indexNachBeendetem(f.job)
		warteIndex(t, h)
		if (indexJob(h) != vorher) != f.update {
			t.Errorf("%s: Aktualisierung %v", f.was, !f.update)
		}
	}
}

// The automatic update makes way for the next backup and starts again after it, even if that run saves nothing;
// one started by hand is in the way.
func TestIndexMachtPlatz(t *testing.T) {
	h, data := backupServer(t)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	konto(t, h, proxy.Port)
	// enough mails that the update is still running when the backup starts
	for i := range 400 {
		dir := filepath.Join(data, "alt", "INBOX", fmt.Sprintf("m%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "m.eml"), []byte(mailRaw(i+10, "Alt <alt@example.org>", fmt.Sprintf("Altbestand %d", i))), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if w := do(h, "POST", "/api/suche/index", `{}`, true); w.Code != 200 {
		t.Fatalf("Index von Hand: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/backup/run", `{}`, true); w.Code != 409 {
		t.Fatalf("Sicherung waehrend des Index von Hand: %d %s", w.Code, w.Body)
	}
	do(h, "POST", "/api/suche/index/abbrechen", "", true)
	h.s.Search.Idle()

	h.s.mu.Lock()
	h.s.indexNachholen(true)
	erster := h.s.index.auto
	laeuft := h.s.autoIndexLaeuft()
	h.s.mu.Unlock()
	if !laeuft {
		t.Fatal("Aktualisierung laeuft nicht")
	}
	// refused for another reason: the update starts again
	if w := do(h, "POST", "/api/backup/run", `{"accounts":["gibtsnicht"]}`, true); w.Code != 400 {
		t.Fatalf("unbekanntes Konto: %d %s", w.Code, w.Body)
	}
	h.s.mu.Lock()
	zweiter := h.s.index.auto
	h.s.mu.Unlock()
	if zweiter == erster {
		t.Fatal("nach dem abgelehnten Start nicht wieder angelaufen")
	}
	proxy.Freeze() // this backup hangs until it is cancelled and saves nothing
	start(t, h, "/api/backup/run", `{}`)
	if h.s.Search.IsIndexing() {
		t.Error("Index und Sicherung laufen gleichzeitig")
	}
	do(h, "POST", "/api/backup/cancel", "", true)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	if j := h.s.Search.Job(); j.ID == zweiter || j.Status != "done" {
		t.Fatalf("nach der Sicherung: %+v", j)
	}
	if got := treffer(t, h, "Altbestand"); len(got) == 0 {
		t.Error("Altbestand nicht im Index")
	}
}
