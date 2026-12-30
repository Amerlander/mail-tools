package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mail-tools/internal/imapx"
	"mail-tools/internal/sorter"
)

func TestAbgleichUeberAPI(t *testing.T) {
	h, data, s, name := gesichert(t)
	const job = "/api/backup/resort/job"
	body := fmt.Sprintf(`{"account":%q}`, name)
	compare := func() map[string]any {
		t.Helper()
		start(t, h, "/api/backup/compare", body)
		j := warteAuf(t, h, job)
		if j["status"] != "done" || j["kind"] != "compare" || j["compare"] != true {
			t.Fatalf("dry run: %v", j)
		}
		return j
	}
	result := func(j map[string]any) map[string]any { return j["results"].([]any)[0].(map[string]any) }

	// The same mailbox: nothing to move, and nothing to apply
	j := compare()
	if r := result(j); r["moves"] != 0.0 || r["right"] != 4.0 || j["dryRunId"] != nil {
		t.Errorf("nothing to do: %v", j)
	}

	// The owner files the receipt in the mail program
	s.Create(t, "Ablage")
	_, cred, err := sorter.LoadAccount(h.s.Accounts, h.s.Vault, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sorter.Connect(t.Context(), cred, imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if ok, err := c.MoveBack(t.Context(), "INBOX", "<m1@test>", "Ablage"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	j = compare()
	if r := result(j); r["moves"] != 1.0 || r["right"] != 3.0 {
		t.Fatalf("one moved: %v", j)
	}
	plan := jsonOf(t, do(h, "GET", "/api/backup/resort/plan/"+j["dryRunId"].(string), "", true).Body)
	mail := plan["accounts"].([]any)[0].(map[string]any)["mails"].([]any)[0].(map[string]any)
	if plan["moves"] != 1.0 || mail["folder"] != "Ablage" || mail["source"] != "INBOX" || mail["subject"] != "Dein REWE eBon vom 12.10." || mail["rule"] != "" {
		t.Errorf("plan: %v", plan)
	}
	if _, err := os.Stat(filepath.Join(data, name, "Ablage")); err == nil {
		t.Error("a dry run moves nothing")
	}

	start(t, h, "/api/backup/resort/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	j = warteAuf(t, h, job)
	if r := result(j); j["status"] != "done" || j["compare"] != true || r["moved"] != 1.0 {
		t.Fatalf("applied: %v", j)
	}
	findet(t, h, "Ablage")
	runs := jsonOf(t, do(h, "GET", "/api/backup/resort/runs", "", true).Body)
	run := runs["runs"].([]any)[0].(map[string]any)
	if run["compare"] != true || run["count"] != 1.0 {
		t.Errorf("runs: %v", runs)
	}
	if l := jsonOf(t, do(h, "GET", "/api/laeufe", "", true).Body)["runs"].([]any)[0].(map[string]any)["inBackup"].([]any)[0].(map[string]any); l["compare"] != true {
		t.Errorf("in the list of runs: %v", l)
	}
	if r := result(compare()); r["moves"] != 0.0 || r["right"] != 4.0 {
		t.Errorf("a second one: %v", r)
	}

	start(t, h, "/api/backup/resort/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run["runId"]))
	if j = warteAuf(t, h, job); j["status"] != "done" || result(j)["restored"] != 1.0 {
		t.Errorf("undone: %v", j)
	}
	findet(t, h, "INBOX")

	// While something else is under way, or without such an account
	h.s.mu.Lock()
	h.s.korrektur = true
	h.s.mu.Unlock()
	if w := do(h, "POST", "/api/backup/compare", body, true); w.Code != 409 {
		t.Errorf("busy: %d %s", w.Code, w.Body)
	}
	h.s.mu.Lock()
	h.s.korrektur = false
	was := h.s.resortJob
	h.s.resortJob = &resortJob{Status: "running", Kind: kindCompare, Compare: true}
	if grund, suche := h.s.belegt(), h.s.sucheGrund(); grund != belegtAbgleich || suche != belegtAbgleich {
		t.Errorf("meanwhile: %q, %q", grund, suche)
	}
	h.s.resortJob = was
	h.s.mu.Unlock()
	if w := do(h, "POST", "/api/backup/compare", `{"account":"fehlt"}`, true); w.Code != 400 {
		t.Errorf("no such account: %d %s", w.Code, w.Body)
	}
	if n := s.Count(t, "Ablage"); n != 1 || s.Count(t, "INBOX") != 3 {
		t.Errorf("the server is as it was: %d", n)
	}
}
