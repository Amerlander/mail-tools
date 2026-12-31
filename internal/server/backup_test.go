package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/agents"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/search"
	"mail-tools/internal/vault"
)

// Backup und Nachsortieren ueber die API gegen den Testserver: sichern, Zustand, Probelauf, Anwenden, Laeufe,
// Rueckgaengig, Pruefungen der Eingaben und Sperren.

func backupServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MAIL_SORTER_MASTER", "geheim-123")
	data := filepath.Join(dir, "MAIL")
	store := &accounts.Store{File: filepath.Join(dir, "accounts.json")}
	v := &vault.Vault{File: filepath.Join(dir, "vault.json"), Prompt: func(string) (string, error) { return "geheim-123", nil }}
	upkeep := backup.NewUpkeep(backup.UpkeepConfig{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: data, Source: "Test"}, nil },
		Accounts: store.List, CopyFile: filepath.Join(dir, "copy.json")})
	suche := search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Cold: upkeep, Hosts: func() (map[string]string, error) {
		m, err := store.Hosts()
		for k := range m {
			m[k] = "mx1.netcup.net" // a provider whose notes are known, for unbestaetigt_test.go
		}
		return m, err
	}})
	h := New(Config{
		Port: 4780, Token: token,
		UI:       fstest.MapFS{"index.html": {Data: []byte("<h1>Mail-Tools</h1>")}},
		Accounts: store,
		Vault:    v,
		Rules:    testRules(dir),
		StateDir: filepath.Join(dir, "state"),
		IMAP:     imapx.Options{Plain: true},

		OrdnerFile: filepath.Join(dir, "account-folders.json"),
		DraftsFile: filepath.Join(dir, "drafts.json"),
		Backup: backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: data, Source: "Test"}, nil },
			Accounts: store.List, Vault: v, IMAP: imapx.Options{Plain: true}, StateDir: filepath.Join(dir, "state"), Upkeep: upkeep}),
		Upkeep: upkeep,
		Search: suche,
		Agents: agents.New(agents.Config{Dir: dir, Origin: "http://localhost:4780", Wait: geduld}),
	})
	t.Cleanup(func() { // the index file must be closed before the folder goes
		h.s.Upkeep.Pause()
		h.s.Upkeep.Idle()
		warteIndex(t, h)
		suche.Close()
	})
	if w := do(h, "POST", "/api/vault/init", `{"mode":"master"}`, true); w.Code != 200 {
		t.Fatalf("Tresor: %d %s", w.Code, w.Body)
	}
	return h, data
}

func warteAuf(t *testing.T, h http.Handler, path string) (j map[string]any) {
	t.Helper()
	warteBis(t, "the task "+path, func() (any, bool) {
		j = jsonOf(t, do(h, "GET", path, "", true).Body)
		return j, j["status"] != "running"
	})
	return j
}

func TestBackupUeberAPI(t *testing.T) {
	h, data := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)

	st := jsonOf(t, do(h, "GET", "/api/backup/status", "", true).Body)
	k := st["accounts"].([]any)[0].(map[string]any)
	if st["dataDir"] != data || k["anzeige"] != "nie" || k["inVault"] != true || st["running"] != false {
		t.Fatalf("Status: %v", st)
	}
	for body, fehler := range map[string]string{
		`{"accounts":5}`:              "Postfächer als Liste",
		`{"mode":"schnell"}`:          "Modus nur",
		`{"accounts":["gibtsnicht"]}`: "Unbekanntes oder nicht zum Sichern",
		`{"accounts":[]}`:             "Kein Postfach ausgewählt",
	} {
		if w := do(h, "POST", "/api/backup/run", body, true); w.Code != 400 || !strings.Contains(w.Body.String(), fehler) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do(h, "POST", "/api/backup/cancel", "", true); w.Code != 409 {
		t.Errorf("Abbruch ohne Lauf: %d", w.Code)
	}

	// Sichern
	if w := do(h, "POST", "/api/backup/run", `{"accounts":"all","mode":"inkrementell"}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	j := warteAuf(t, h, "/api/backup/job")
	a := j["accounts"].([]any)[0].(map[string]any)
	if j["status"] != "done" || j["phase"] != "fertig" || a["status"] != "ok" || a["saved"] != 4.0 || a["found"] != 4.0 {
		t.Fatalf("Sichern: %v", j)
	}
	var eml int
	filepath.WalkDir(filepath.Join(data, name), func(p string, d fs.DirEntry, err error) error {
		if strings.HasSuffix(p, ".eml") {
			eml++
		}
		return nil
	})
	if eml != 4 || !fileExists(filepath.Join(data, name+"_state.json")) || !fileExists(filepath.Join(data, name+"_index.jsonl")) {
		t.Fatalf("%d .eml", eml)
	}
	st = jsonOf(t, do(h, "GET", "/api/backup/status", "", true).Body)
	k = st["accounts"].([]any)[0].(map[string]any)
	if k["anzeige"] != "aktuell" || k["saved"] != 4.0 || k["coveredUntil"] == nil {
		t.Fatalf("Status danach: %v", k)
	}
	if b := jsonOf(t, do(h, "GET", "/api/suche/status", "", true).Body); b["blockiert"] != nil {
		t.Errorf("Suche blockiert: %v", b["blockiert"])
	}

	// „Neu sortieren …“ with „Backup sortieren“: the dry run
	if w := do(h, "POST", "/api/backup/resort/apply", `{"dryRunId":"x"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "schon angewendet") {
		t.Errorf("apply ohne Vorschau: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/sorter/run", `{"account":"gibtsnicht","again":{"all":true}}`, true); w.Code != 400 {
		t.Errorf("Plan unbekanntes Konto: %d %s", w.Code, w.Body)
	}
	j = backupNeu(t, h, name)
	res := ersteAusgabe(j)
	if j["status"] != "done" || j["kind"] != "dryrun" || j["dryRunId"] == nil || res["moved"] != 3.0 || res["inBackup"] != 3.0 || res["onlyBackup"] != true {
		t.Fatalf("Probelauf: %v", j)
	}
	if regel := res["rules"].([]any)[0].(map[string]any); regel["content"] != false {
		t.Errorf("Regel: %v", regel)
	}

	// Anwenden (genau einmal)
	if r := backupAnwenden(t, h, j); r["moved"] != 3.0 || r["failed"] != nil || r["skipped"] != nil {
		t.Fatalf("Anwenden: %v", r)
	}
	if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]), true); w.Code != 400 {
		t.Errorf("zweimal anwenden: %d", w.Code)
	}
	inbox, _ := os.ReadDir(filepath.Join(data, name, "INBOX"))
	if len(inbox) != 1 {
		t.Fatalf("INBOX: %d Ordner", len(inbox))
	}

	// Laeufe, Rueckgaengig
	var runs struct {
		Runs []map[string]any `json:"runs"`
	}
	json.Unmarshal(do(h, "GET", "/api/backup/resort/runs", "", true).Body.Bytes(), &runs)
	if len(runs.Runs) != 1 || runs.Runs[0]["count"] != 3.0 || runs.Runs[0]["account"] != name {
		t.Fatalf("Laeufe: %+v", runs)
	}
	runID := runs.Runs[0]["runId"].(string)
	if w := do(h, "POST", "/api/backup/resort/undo", `{"account":"x"}`, true); w.Code != 400 {
		t.Errorf("undo ohne Lauf: %d", w.Code)
	}
	if w := do(h, "POST", "/api/backup/resort/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, runID), true); w.Code != 200 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	j = warteAuf(t, h, "/api/backup/resort/job")
	res = j["results"].([]any)[0].(map[string]any)
	if j["status"] != "done" || res["restored"] != 3.0 || res["missing"] != 0.0 {
		t.Fatalf("Rueckgaengig: %v", j)
	}
	inbox, _ = os.ReadDir(filepath.Join(data, name, "INBOX"))
	if len(inbox) != 4 {
		t.Fatalf("INBOX nach Rueckgaengig: %d Ordner", len(inbox))
	}
	if w := do(h, "POST", "/api/backup/resort/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, runID), true); w.Code != 200 {
		t.Fatalf("undo 2: %d %s", w.Code, w.Body)
	}
	if j = warteAuf(t, h, "/api/backup/resort/job"); j["status"] != "error" || !strings.Contains(j["error"].(string), "schon rückgängig") {
		t.Errorf("zweimal rueckgaengig: %v", j)
	}
	if w := do(h, "POST", "/api/backup/resort/cancel", "", true); w.Code != 409 {
		t.Errorf("Abbruch ohne Nachsortieren: %d", w.Code)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestBackupSperre(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	konto(t, h, proxy.Port)
	if w := do(h, "POST", "/api/backup/run", `{}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	proxy.Freeze() // die Sicherung haengt, bis sie abgebrochen wird
	time.Sleep(50 * time.Millisecond)
	for _, p := range []string{"/api/backup/run", "/api/sorter/run"} {
		if w := do(h, "POST", p, `{}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "Sicherung") {
			t.Errorf("%s waehrend der Sicherung: %d %s", p, w.Code, w.Body)
		}
	}
	if b := jsonOf(t, do(h, "GET", "/api/suche/status", "", true).Body); b["blockiert"] == nil {
		t.Error("Suche nicht blockiert")
	}
	if w := do(h, "POST", "/api/suche/index", `{}`, true); w.Code != 409 {
		t.Errorf("Index waehrend der Sicherung: %d", w.Code)
	}
	if w := do(h, "POST", "/api/backup/cancel", "", true); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	j := warteAuf(t, h, "/api/backup/job")
	if j["status"] != "cancelled" || j["accounts"].([]any)[0].(map[string]any)["status"] != "abgebrochen" {
		t.Fatalf("Abbruch: %v", j)
	}
}
