package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// Restoring through the API: plan, confirmation, run, locks, errors of the input. What happens on the server is tested
// in internal/backup/restore_test.go.

func restoreErr(t *testing.T, h http.Handler, path, body string, code int, text string) {
	t.Helper()
	if w := do(h, "POST", "/api/backup/restore/"+path, body, true); w.Code != code || !strings.Contains(w.Body.String(), text) {
		t.Errorf("%s %s: %d %s", path, body, w.Code, w.Body)
	}
}

func searchIDs(t *testing.T, h http.Handler) []int {
	t.Helper()
	var r struct{ Hits []struct{ ID int } }
	json.Unmarshal(do(h, "GET", "/api/suche/query?q=", "", true).Body.Bytes(), &r)
	var ids []int
	for _, x := range r.Hits {
		ids = append(ids, x.ID)
	}
	return ids
}

func TestRestoreAPI(t *testing.T) {
	h, data := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	if j := jsonOf(t, do(h, "GET", "/api/backup/restore/job", "", true).Body); j["status"] != "idle" {
		t.Fatal(j)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	f := jsonOf(t, do(h, "GET", "/api/backup/restore/folders?account="+name, "", true).Body)["folders"].([]any)
	if len(f) != 1 || f[0].(map[string]any)["folder"] != "INBOX" || f[0].(map[string]any)["n"] != 4.0 {
		t.Fatal(f)
	}
	if w := do(h, "GET", "/api/backup/restore/folders?account=..", "", true); w.Code == 200 {
		t.Error("account ..:", w.Body)
	}
	restoreErr(t, h, "plan", `{}`, 400, "Mails auswählen")
	restoreErr(t, h, "plan", `{"account":"`+name+`","folder":"../x"}`, 400, "gibt es im Backup nicht")
	restoreErr(t, h, "plan", `{"ids":[99999]}`, 404, "nicht im Index")
	restoreErr(t, h, "run", `{"planId":"x"}`, 400, "abgelaufen")
	restoreErr(t, h, "cancel", ``, 409, "nichts wiederhergestellt")

	// a folder
	plan := func(body string) map[string]any {
		t.Helper()
		w := do(h, "POST", "/api/backup/restore/plan", body, true)
		if w.Code != 200 {
			t.Fatalf("plan: %d %s", w.Code, w.Body)
		}
		return jsonOf(t, w.Body)
	}
	p := plan(`{"account":"` + name + `","folder":"INBOX"}`)
	if p["count"] != 4.0 || p["user"] != imaptest.User || p["account"] != name || !strings.HasPrefix(p["folder"].(string), "Wiederhergestellt ") {
		t.Fatal(p)
	}
	run := `{"planId":"` + p["planId"].(string) + `"}`
	start(t, h, "/api/backup/restore/run", run)
	j := warteAuf(t, h, "/api/backup/restore/job")
	if j["status"] != "done" || j["restored"] != 4.0 || j["onServer"] != 4.0 || j["name"] != p["folder"] {
		t.Fatal(j)
	}
	if s.Count(t, j["folder"].(string)) != 4 || s.Count(t, "INBOX") != 4 {
		t.Fatal("server")
	}
	restoreErr(t, h, "run", run, 400, "schon wiederhergestellt") // the same confirmation does not count twice
	if !fileExists(filepath.Join(data, name+"_restored.jsonl")) {
		t.Fatal("no record")
	}

	// selected mails, by the ids of the search
	ids := searchIDs(t, h)
	if len(ids) != 4 {
		t.Fatal(ids)
	}
	b, _ := json.Marshal(map[string]any{"ids": ids[:2]})
	p = plan(string(b))
	if p["count"] != 2.0 || len(p["examples"].([]any)) != 2 {
		t.Fatal(p)
	}
	start(t, h, "/api/backup/restore/run", `{"planId":"`+p["planId"].(string)+`"}`)
	if j = warteAuf(t, h, "/api/backup/restore/job"); j["status"] != "done" || j["restored"] != 2.0 {
		t.Fatal(j)
	}

	// account no longer there
	if w := do(h, "DELETE", "/api/konten/"+name, "", true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	restoreErr(t, h, "plan", string(b), 400, "nicht (mehr) eingerichtet")
}

// Only what is missing on the server: a check as a job of its own, which ends with the plan to confirm.
func TestRestoreCheckAPI(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	restoreErr(t, h, "check", `{}`, 400, "Mails auswählen")
	restoreErr(t, h, "check", `{"account":"`+name+`","folder":"../x"}`, 400, "gibt es im Backup nicht")

	folder := `{"account":"` + name + `","folder":"INBOX"}`
	start(t, h, "/api/backup/restore/check", folder)
	j := warteAuf(t, h, "/api/backup/restore/job")
	if f := j["found"].(map[string]any); j["kind"] != "check" || j["status"] != "done" || j["plan"] != nil || f["present"] != 4.0 || f["missing"] != 0.0 {
		t.Fatal(j)
	}

	c, err := backup.Connect(t.Context(), s.Credentials(), imapx.Options{Plain: true, Access: imapx.Delete}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.DeleteByUID(t.Context(), "INBOX", []uint32{1, 3}); err != nil {
		t.Fatal(err)
	}
	ids, _ := json.Marshal(map[string]any{"ids": searchIDs(t, h)})
	for _, body := range []string{string(ids), folder} { // ticked mails, a folder
		start(t, h, "/api/backup/restore/check", body)
		j = warteAuf(t, h, "/api/backup/restore/job")
		p, _ := j["plan"].(map[string]any)
		if f := j["found"].(map[string]any); f["present"] != 2.0 || f["missing"] != 2.0 || p["count"] != 2.0 || p["account"] != name || len(p["examples"].([]any)) != 2 {
			t.Fatal(j)
		}
	}
	start(t, h, "/api/backup/restore/run", `{"planId":"`+j["plan"].(map[string]any)["planId"].(string)+`"}`)
	if j = warteAuf(t, h, "/api/backup/restore/job"); j["kind"] != "restore" || j["status"] != "done" || j["restored"] != 2.0 || j["found"] != nil {
		t.Fatal(j)
	}
	if s.Count(t, "INBOX") != 2 {
		t.Fatal("server")
	}
}

func TestRestoreCheckLocks(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	name := konto(t, h, proxy.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	proxy.Freeze()
	start(t, h, "/api/backup/restore/check", `{"account":"`+name+`","folder":"INBOX"}`)
	for _, path := range []string{"/api/backup/run", "/api/sorter/run", "/api/backup/restore/plan", "/api/backup/restore/check", "/api/backup/restore/run"} {
		if w := do(h, "POST", path, `{}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "wird geprüft") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	start(t, h, "/api/backup/restore/cancel", ``)
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["status"] != "cancelled" || j["plan"] != nil || j["found"] != nil {
		t.Fatal(j)
	}
}

func TestRestoreLocks(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	name := konto(t, h, proxy.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	p := jsonOf(t, do(h, "POST", "/api/backup/restore/plan", `{"account":"`+name+`","folder":"INBOX"}`, true).Body)
	proxy.Freeze() // the server never answers
	start(t, h, "/api/backup/restore/run", `{"planId":"`+p["planId"].(string)+`"}`)
	for _, path := range []string{"/api/backup/run", "/api/sorter/run", "/api/backup/restore/plan", "/api/backup/restore/run"} {
		if w := do(h, "POST", path, `{}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "wiederhergestellt") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	time.Sleep(50 * time.Millisecond)
	start(t, h, "/api/backup/restore/cancel", ``)
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["status"] != "cancelled" || j["restored"] != 0.0 || j["folder"] != "" {
		t.Fatal(j)
	}
}

// The whole account: the overview stays while one folder is restored, which is then marked in it.
func TestRestoreOverviewAPI(t *testing.T) {
	h, data := backupServer(t)
	s := testPostfach(t)
	s.Create(t, "Archiv")
	s.Create(t, "Spam")
	s.Add(t, "Archiv", mailRaw(5, "Oma <oma@example.org>", "Rezept"))
	s.Add(t, "Archiv", mailRaw(6, "Oma <oma@example.org>", "Noch ein Rezept"))
	s.Add(t, "Spam", mailRaw(7, "x@example.org", "Gewonnen"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	folders := func() map[string]any {
		return jsonOf(t, do(h, "GET", "/api/backup/restore/folders?account="+name, "", true).Body)
	}
	if f := folders(); f["deletedBefore"] != nil {
		t.Fatal(f)
	}
	stateFile := filepath.Join(data, name+"_state.json")
	b, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte(strings.Replace(string(b), "{", `{"deletedBefore":"2025-12-26",`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := folders(); f["deletedBefore"] != "2025-12-26" {
		t.Fatal(f)
	}

	overview := func() map[string]any {
		t.Helper()
		v, _ := jsonOf(t, do(h, "GET", "/api/backup/restore/overview", "", true).Body)["overview"].(map[string]any)
		return v
	}
	if v := overview(); v != nil {
		t.Fatal(v)
	}
	restoreErr(t, h, "overview", `{"account":"fremd"}`, 400, "nicht (mehr) eingerichtet")
	restoreErr(t, h, "overview", `{"account":"`+name+`","since":"gestern"}`, 400, "gültiges Datum")

	c, err := backup.Connect(t.Context(), s.Credentials(), imapx.Options{Plain: true, Access: imapx.Delete}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	for folder, uids := range map[string][]uint32{"INBOX": {1, 2, 3}, "Archiv": {2}} {
		if _, err := c.DeleteByUID(t.Context(), folder, uids); err != nil {
			t.Fatal(err)
		}
	}
	start(t, h, "/api/backup/restore/overview", `{"account":"`+name+`","since":""}`)
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["kind"] != "check" || j["whole"] != true || j["status"] != "done" || j["plan"] != nil {
		t.Fatal(j)
	}
	rows := func(v map[string]any) string {
		var out []string
		for _, x := range v["folders"].([]any) {
			f := x.(map[string]any)
			r, _ := f["restored"].(map[string]any)
			out = append(out, fmt.Sprint(f["folder"], " ", f["missing"], " ", f["trashed"], " ", f["aside"], " ", r["n"]))
		}
		return strings.Join(out, ", ")
	}
	v := overview()
	if got := rows(v); got != "INBOX 3 0 false <nil>, Archiv 1 0 false <nil>, Spam 1 1 true <nil>" || v["present"] != 2.0 || v["account"] != name {
		t.Fatal(got, v)
	}

	id := v["id"].(string)
	restoreErr(t, h, "overview/plan", `{"id":"x","folder":"INBOX"}`, 400, "abgelaufen")
	restoreErr(t, h, "overview/plan", `{"id":"`+id+`","folder":"Gibt es nicht"}`, 400, "abgelaufen")
	plan := func(folder string) map[string]any {
		t.Helper()
		w := do(h, "POST", "/api/backup/restore/overview/plan", `{"id":"`+id+`","folder":"`+folder+`"}`, true)
		if w.Code != 200 {
			t.Fatalf("plan: %d %s", w.Code, w.Body)
		}
		return jsonOf(t, w.Body)
	}
	p, twice := plan("INBOX"), plan("INBOX")
	if f := p["found"].(map[string]any); p["count"] != 3.0 || p["source"] != "INBOX" || f["missing"] != 3.0 || f["present"] != 1.0 {
		t.Fatal(p)
	}
	start(t, h, "/api/backup/restore/run", `{"planId":"`+p["planId"].(string)+`"}`)
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["kind"] != "restore" || j["whole"] != true || j["status"] != "done" || j["restored"] != 3.0 {
		t.Fatal(j)
	}
	if got := rows(overview()); got != "INBOX 3 0 false 3, Archiv 1 0 false <nil>, Spam 1 1 true <nil>" {
		t.Fatal(got)
	}
	restoreErr(t, h, "run", `{"planId":"`+twice["planId"].(string)+`"}`, 400, "schon wiederhergestellt")
	restoreErr(t, h, "overview/plan", `{"id":"`+id+`","folder":"INBOX"}`, 400, "schon wiederhergestellt")
	start(t, h, "/api/backup/restore/run", `{"planId":"`+plan("Archiv")["planId"].(string)+`"}`)
	if j := warteAuf(t, h, "/api/backup/restore/job"); j["restored"] != 1.0 {
		t.Fatal(j)
	}

	// after an hour it is gone
	h.s.mu.Lock()
	h.s.restoreOverview.ExpiresAt = time.Now().Add(-time.Second)
	h.s.mu.Unlock()
	restoreErr(t, h, "overview/plan", `{"id":"`+id+`","folder":"Spam"}`, 400, "abgelaufen")
	if v := overview(); v != nil {
		t.Fatal(v)
	}
}
