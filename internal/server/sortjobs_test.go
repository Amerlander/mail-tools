package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/vault"
)

// Sortieren ueber die API gegen den Testserver: Probelauf, Anwenden, Laeufe, Rueckgaengig, Sperre und Abbruch.

func sortServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MAIL_SORTER_MASTER", "geheim-123")
	state := filepath.Join(dir, "state")
	h := New(Config{
		Port: 4780, Token: token,
		UI: fstest.MapFS{"index.html": {Data: []byte("<h1>Mail-Tools</h1>")}},
		Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")},
		Vault:    &vault.Vault{File: filepath.Join(dir, "vault.json"), Prompt: func(string) (string, error) { return "geheim-123", nil }},
		Rules:    testRules(dir),
		StateDir: state,
		IMAP:     imapx.Options{Plain: true},
	})
	if w := do(h, "POST", "/api/vault/init", `{"mode":"master"}`, true); w.Code != 200 {
		t.Fatalf("Tresor: %d %s", w.Code, w.Body)
	}
	return h, state
}

func mailRaw(id int, from, subject string) string {
	return fmt.Sprintf("Message-ID: <m%d@test>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: %s\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\n\r\nHallo\r\n", id, from, subject)
}

func testPostfach(t *testing.T) *imaptest.Server {
	s := imaptest.Start(t, imaptest.Options{})
	s.Add(t, "INBOX", mailRaw(1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	s.Add(t, "INBOX", mailRaw(2, "Epic Games <help@epicgames.com>", "Dein Beleg von Epic Games"))
	s.Add(t, "INBOX", mailRaw(3, "Proxmox VE <root@pve.example>", "vzdump backup status (pve.example): backup successful"))
	s.Add(t, "INBOX", mailRaw(4, "Oma <oma@example.org>", "Wie geht es dir?"))
	return s
}

func jsonOf(t *testing.T, w interface{ Bytes() []byte }) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Bytes(), &m); err != nil {
		t.Fatalf("kein JSON: %s", w.Bytes())
	}
	return m
}

// warte, bis die Aufgabe nicht mehr laeuft.
func warte(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	return warteAuf(t, h, "/api/sorter/job")
}

func konto(t *testing.T, h http.Handler, port int) string {
	t.Helper()
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":%q,"host":"127.0.0.1","port":%d,"method":"sort-server"}`, imaptest.User, port), true)
	if w.Code != 200 {
		t.Fatalf("Konto: %d %s", w.Code, w.Body)
	}
	name := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	if w := do(h, "POST", "/api/konten/"+name+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), true); w.Code != 200 {
		t.Fatalf("Passwort: %d %s", w.Code, w.Body)
	}
	return name
}

func TestSortierenUeberAPI(t *testing.T) {
	h, _ := sortServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)

	if w := do(h, "POST", "/api/konten/"+name+"/test", "", true); w.Code != 200 || w.Body.String() != "{\"ok\":true,\"folders\":1}\n" {
		t.Errorf("Verbindungstest: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/sorter/run", `{"since":"1.6.2026"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"since"`) {
		t.Errorf("Datum: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/sorter/run", `{"account":"gibtsnicht"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "Unbekanntes Postfach: gibtsnicht") {
		t.Errorf("unbekanntes Konto: %d %s", w.Code, w.Body)
	}

	// Probelauf
	if w := do(h, "POST", "/api/sorter/run", `{"account":"all","since":"","limit":5000}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	j := warte(t, h)
	res := j["results"].([]any)[0].(map[string]any)
	if j["status"] != "done" || j["dryRunId"] == nil || res["moved"] != 3.0 || res["unmatchedCount"] != 1.0 || s.Count(t, "INBOX") != 4 {
		t.Fatalf("Probelauf: %v", j)
	}
	if top := res["unmatchedTop"].([]any); len(top) != 1 || top[0].(map[string]any)["from"] != "Oma <oma@example.org>" {
		t.Errorf("ohne Regel: %v", top)
	}
	if p := j["progress"].(map[string]any); p["total"].(float64) == 0 || p["done"] != p["total"] || j["folders"] != nil {
		t.Errorf("progress of the dry run: %v, folders: %v", p, j["folders"])
	}

	// Anwenden (genau einmal)
	apply := fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"])
	if w := do(h, "POST", "/api/sorter/apply", apply, true); w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	j = warte(t, h)
	res = j["results"].([]any)[0].(map[string]any)
	if j["status"] != "done" || res["moved"] != 3.0 || res["runId"] == nil || s.Count(t, "INBOX") != 1 {
		t.Fatalf("Anwenden: %v", j)
	}
	n := 0.0
	for _, f := range j["folders"].([]any) { // all that was to go there has gone
		f := f.(map[string]any)
		if f["folder"] == "" || f["n"] == 0.0 || f["moved"] != f["n"] {
			t.Errorf("folder of the run: %v", f)
		}
		n += f["n"].(float64)
	}
	if n != 3 {
		t.Errorf("folders of the run: %v", j["folders"])
	}
	if w := do(h, "POST", "/api/sorter/apply", apply, true); w.Code != 400 || !strings.Contains(w.Body.String(), "schon angewendet") {
		t.Errorf("zweimal anwenden: %d %s", w.Code, w.Body)
	}

	// Laeufe und Rueckgaengig
	var runs []map[string]any
	json.Unmarshal(do(h, "GET", "/api/sorter/runs", "", true).Body.Bytes(), &runs)
	if len(runs) != 1 || runs[0]["count"] != 3.0 || runs[0]["runId"] != res["runId"] {
		t.Fatalf("Laeufe: %v", runs)
	}
	if w := do(h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, res["runId"]), true); w.Code != 200 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	j = warte(t, h)
	res = j["results"].([]any)[0].(map[string]any)
	if j["status"] != "done" || res["restored"] != 3.0 || res["total"] != 3.0 || s.Count(t, "INBOX") != 4 {
		t.Fatalf("Rueckgaengig: %v", j)
	}
	json.Unmarshal(do(h, "GET", "/api/sorter/runs", "", true).Body.Bytes(), &runs)
	if runs[0]["undone"] == nil {
		t.Errorf("Lauf ohne undone: %v", runs)
	}
}

// A mail without a Message-ID cannot be found again: undo counts it, says so and leaves it. In undone.jsonl total stays the
// number of mails with one, as every earlier version wrote it.
func TestUndoWithoutMessageID(t *testing.T) {
	h, state := sortServer(t)
	s := testPostfach(t)
	s.Add(t, "INBOX", strings.Replace(mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 19.10."), "Message-ID: <m5@test>\r\n", "", 1))
	name := konto(t, h, s.Port)
	run := sortiere(t, h.(*Server))
	if n := s.Count(t, "INBOX"); n != 1 {
		t.Fatalf("%d mails left in the inbox, want 1", n)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	res := ersteAusgabe(warte(t, h))
	if res["total"] != 4.0 || res["restored"] != 3.0 || res["noId"] != 1.0 || s.Count(t, "INBOX") != 4 {
		t.Errorf("undo: %v, %d in the inbox", res, s.Count(t, "INBOX"))
	}
	var runs []map[string]any
	json.Unmarshal(do(h, "GET", "/api/sorter/runs", "", true).Body.Bytes(), &runs)
	if len(runs) != 1 || runs[0]["count"] != 4.0 || runs[0]["noId"] != 1.0 || runs[0]["undone"] == nil {
		t.Errorf("runs: %v", runs)
	}
	line, err := os.ReadFile(filepath.Join(state, "undone.jsonl"))
	if err != nil || !strings.HasSuffix(string(line), `"total":3,"restored":3,"mails":["<m1@test>","<m2@test>","<m3@test>"]}`+"\n") {
		t.Errorf("undone.jsonl: %s %v", line, err)
	}
}

func TestSortierenAbbrechen(t *testing.T) {
	h, _ := sortServer(t)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	name := konto(t, h, proxy.Port)
	proxy.Freeze() // der Server antwortet nicht mehr: der Probelauf haengt beim Anmelden
	if w := do(h, "POST", "/api/sorter/run", `{}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	// waehrend der Lauf haengt: Sperre
	if w := do(h, "POST", "/api/sorter/run", `{}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "Sortiervorgang") {
		t.Errorf("zweiter Lauf: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/konten/"+name+"/test", "", true); w.Code != 409 {
		t.Errorf("Verbindungstest waehrend des Laufs: %d %s", w.Code, w.Body)
	}
	start := time.Now()
	if w := do(h, "POST", "/api/sorter/cancel", "", true); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	j := warte(t, h)
	if log := fmt.Sprint(j["log"]); !strings.Contains(log, "Abbruch angefordert.") || !strings.Contains(log, "Abgebrochen, nichts verschoben.") {
		t.Errorf("Protokoll: %s", log)
	}
	if j["status"] != "cancelled" || j["dryRunId"] != nil || time.Since(start) > 10*time.Second { // by itself it gives up on the server after 16 s
		t.Errorf("Abbruch: %v nach %s", j, time.Since(start))
	}
	if w := do(h, "POST", "/api/sorter/cancel", "", true); w.Code != 409 {
		t.Errorf("Abbruch ohne Lauf: %d", w.Code)
	}
}
