package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/imapx/imaptest"
)

// Copying to another account through the API: check, plan, run, locks, errors of the input. What happens to the mails is
// tested in internal/transfer.

func transferErr(t *testing.T, h http.Handler, path, body string, code int, text string) {
	t.Helper()
	if w := do(h, "POST", "/api/transfer/"+path, body, true); w.Code != code || !strings.Contains(w.Body.String(), text) {
		t.Errorf("%s %s: %d %s", path, body, w.Code, w.Body)
	}
}

func TestTransferAPI(t *testing.T) {
	hh, _ := sortServer(t)
	h := hh.(*Server)
	from := testPostfach(t)
	from.Create(t, "Archiv")
	from.Add(t, "Archiv", mailRaw(9, "Oma <oma@example.org>", "Alt"))
	a := konto(t, h, from.Port)
	to := imaptest.Start(t, imaptest.Options{User: "neu@example.org"})
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"neu@example.org","host":"127.0.0.1","port":%d}`, to.Port), true)
	b := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)

	check := fmt.Sprintf(`{"from":%q,"to":%q}`, a, b)
	transferErr(t, h, "check", `{}`, 400, "eingerichtetes Postfach")
	transferErr(t, h, "check", check, 400, "kein Passwort gespeichert")
	do(h, "POST", "/api/konten/"+b+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), true)
	transferErr(t, h, "check", fmt.Sprintf(`{"from":%q,"to":%q}`, a, a), 400, "zwei verschiedene")
	transferErr(t, h, "cancel", ``, 409, "nichts übertragen")
	transferErr(t, h, "run", `{"id":"x"}`, 400, "abgelaufen")
	if p := jsonOf(t, do(h, "GET", "/api/transfer/plan", "", true).Body); p["plan"] != nil {
		t.Fatal(p)
	}

	start(t, h, "/api/transfer/check", check)
	if j := warteAuf(t, h, "/api/transfer/job"); j["status"] != "done" || j["kind"] != "check" {
		t.Fatal(j)
	}
	plan := func(own string) (map[string]any, []any) {
		t.Helper()
		p := jsonOf(t, do(h, "GET", "/api/transfer/plan?own="+own, "", true).Body)["plan"].(map[string]any)
		return p, p["folders"].([]any)
	}
	p, folders := plan("")
	f := folders[0].(map[string]any)
	if len(folders) != 2 || f["name"] != "Posteingang" || f["to"] != "INBOX" || f["missing"] != 4.0 || p["from"] != a || p["to"] != b {
		t.Fatal(p)
	}
	if _, folders = plan("Alt"); folders[0].(map[string]any)["to"] != "Alt/Posteingang" {
		t.Fatal(folders)
	}
	// Someone may look at it for an hour: no restart by itself in the meantime
	h.s.bedientAm.Store(0)
	if h.s.untaetig() {
		t.Error("idle while a comparison waits")
	}

	id := p["id"].(string)
	transferErr(t, h, "run", fmt.Sprintf(`{"id":%q,"folders":["gibt es nicht"]}`, id), 400, "nichts zu übertragen")
	run := fmt.Sprintf(`{"id":%q,"own":"Alt","folders":["INBOX"]}`, id)
	start(t, h, "/api/transfer/run", run)
	if j := warteAuf(t, h, "/api/transfer/job"); j["status"] != "done" || j["copied"] != 4.0 || j["total"] != 4.0 || j["folders"] != 1.0 {
		t.Fatal(j)
	}
	if to.Count(t, "Alt/Posteingang") != 4 || from.Count(t, "INBOX") != 4 {
		t.Fatal("server")
	}
	transferErr(t, h, "run", run, 400, "schon verwendet")

	// While it runs, nothing else starts
	h.s.mu.Lock()
	h.s.transferJob = &transferJob{Kind: kindTransfer, Status: "running"}
	h.s.mu.Unlock()
	transferErr(t, h, "check", check, 409, "in ein anderes Postfach übertragen")
	if w := do(h, "POST", "/api/sorter/run", `{"account":"all","since":"2026-01-01"}`, true); w.Code != 409 {
		t.Error(w.Code, w.Body)
	}
}

// New mails go along after a transfer, or without one, until the owner ends it.
func TestTransferFollow(t *testing.T) {
	hh, _ := sortServer(t)
	h := hh.(*Server)
	file := filepath.Join(t.TempDir(), "follow.json")
	h.s.FollowFile = file
	from := testPostfach(t)
	a := konto(t, h, from.Port)
	to := imaptest.Start(t, imaptest.Options{User: "neu@example.org"})
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"neu@example.org","host":"127.0.0.1","port":%d}`, to.Port), true)
	b := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	do(h, "POST", "/api/konten/"+b+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), true)

	compare := func() string {
		t.Helper()
		start(t, h, "/api/transfer/check", fmt.Sprintf(`{"from":%q,"to":%q}`, a, b))
		if j := warteAuf(t, h, "/api/transfer/job"); j["status"] != "done" {
			t.Fatal(j)
		}
		return jsonOf(t, do(h, "GET", "/api/transfer/plan", "", true).Body)["plan"].(map[string]any)["id"].(string)
	}
	state := func() []any {
		t.Helper()
		return jsonOf(t, do(h, "GET", "/api/transfer/follow", "", true).Body)["following"].([]any)
	}
	step := func() (f map[string]any) {
		t.Helper()
		if w := do(h, "POST", "/api/transfer/follow/check", fmt.Sprintf(`{"from":%q}`, a), true); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		warteBis(t, "the step of the move", func() (any, bool) { f = state()[0].(map[string]any); return f, f["running"] == false })
		return f
	}

	start(t, h, "/api/transfer/run", fmt.Sprintf(`{"id":%q,"folders":["INBOX"],"follow":["INBOX"]}`, compare()))
	if j := warteAuf(t, h, "/api/transfer/job"); j["status"] != "done" || j["following"] != true {
		t.Fatal(j)
	}
	if f := step(); f["copied"] != 0.0 || f["checkedAt"] == nil || f["error"] != nil {
		t.Fatal(f)
	}
	before := to.Count(t, "INBOX")
	from.Add(t, "INBOX", mailRaw(20, "Oma <oma@example.org>", "Noch eine"))
	compare() // does not know the mail once it was copied
	if f := step(); f["copied"] != 1.0 || to.Count(t, "INBOX") != before+1 {
		t.Fatal(f)
	}
	if p := jsonOf(t, do(h, "GET", "/api/transfer/plan", "", true).Body); p["plan"] != nil {
		t.Error("the comparison is out of date", p)
	}

	// After a restart it goes on where it was
	h.s.mu.Lock()
	h.s.follow = followState{wake: make(chan struct{}, 1)}
	h.s.mu.Unlock()
	from.Add(t, "INBOX", mailRaw(21, "Oma <oma@example.org>", "Und noch eine"))
	if f := step(); f["copied"] != 2.0 || to.Count(t, "INBOX") != before+2 {
		t.Fatal(f)
	}

	// Another mailbox under the same account: nothing is copied, the overview says so
	h.s.mu.Lock()
	h.s.follow.list[0].FromServer = "other"
	h.s.mu.Unlock()
	for range followProblem {
		if f := step(); !strings.Contains(fmt.Sprint(f["error"]), "neu vergleichen") {
			t.Fatal(f)
		}
	}
	if w := do(h, "GET", "/api/uebersicht", "", true); !strings.Contains(w.Body.String(), "kommen seit heute um") {
		t.Error(w.Body)
	}
	if n := time.Until(h.s.follow.list[0].next); n < 3*followEvery {
		t.Error("asks too often", n)
	}
	transferErr(t, h, "follow/stop", fmt.Sprintf(`{"from":%q}`, a), 200, "ok")
	if len(state()) != 0 {
		t.Error("still following")
	}

	// Without copying first; removing the account ends it
	id := compare()
	transferErr(t, h, "follow", `{"id":"x"}`, 400, "abgelaufen")
	transferErr(t, h, "follow", fmt.Sprintf(`{"id":%q,"follow":["INBOX"]}`, id), 200, "ok")
	if f := step(); f["copied"] != 0.0 || f["error"] != nil {
		t.Fatal(f)
	}
	h.s.mu.Lock()
	h.s.follow.run = h.s.follow.list[0]
	h.s.mu.Unlock()
	transferErr(t, h, "check", fmt.Sprintf(`{"from":%q,"to":%q}`, a, b), 409, "neue Mails")
	h.s.mu.Lock()
	h.s.follow.run = nil
	h.s.mu.Unlock()
	do(h, "DELETE", "/api/konten/"+b, "", true)
	if saved, _ := os.ReadFile(file); len(state()) != 0 || strings.TrimSpace(string(saved)) != "[]" {
		t.Error("account is gone")
	}
}

func TestTransferWrongPassword(t *testing.T) {
	h, _ := sortServer(t)
	a := konto(t, h, testPostfach(t).Port)
	to := imaptest.Start(t, imaptest.Options{User: "neu@example.org"})
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"neu@example.org","host":"127.0.0.1","port":%d,"label":"Neu"}`, to.Port), true)
	b := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	do(h, "POST", "/api/konten/"+b+"/passwort", `{"password":"falsch"}`, true)
	start(t, h, "/api/transfer/check", fmt.Sprintf(`{"from":%q,"to":%q}`, a, b))
	j := warteAuf(t, h, "/api/transfer/job")
	if e, _ := j["error"].(string); j["status"] != "error" || !strings.HasPrefix(e, "Neu") || !strings.Contains(e, "Anmeldung abgelehnt") {
		t.Fatal(j)
	}
}
