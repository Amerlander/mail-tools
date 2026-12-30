package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each run once: those of the history with all their accounts, the rest from the log of the moves.
func TestLaufListe(t *testing.T) {
	h := uebersichtServer(t)
	zeile := func(run, account, dest, rule, id string) string {
		return `{"runId":"` + run + `","account":"` + account + `","source":"INBOX","dest":"` + dest + `","rule":"` + rule + `","messageId":"` + id + `","from":"x","subject":"s"}` + "\n"
	}
	const eins, zwei, drei, vier = "2026-12-20T08:00:01.000Z", "2026-12-20T08:00:09.000Z", "2026-12-21T08:00:00.000Z", "2026-12-22T08:00:00.000Z"
	moves := zeile(eins, "a", "Lesen", "r", "<1>") + zeile(eins, "a", "Lesen", "r", "<2>") + zeile(eins, "a", "Belege", "q", "") +
		zeile(zwei, "b", "INBOX.Lesen", "r", "<3>") + // another server, the same folder
		zeile(drei, "a", "INBOX", "von-hand", "<4>") +
		zeile(vier, "b", "Lesen", "r", "<5>")
	os.MkdirAll(h.s.StateDir, 0o755)
	for name, text := range map[string]string{"moves.jsonl": moves, "undone.jsonl": `{"account":"b","runId":"` + zwei + `","at":"2026-12-20T09:00:00.000Z","total":1,"restored":1}` + "\n"} {
		if err := os.WriteFile(filepath.Join(h.s.StateDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h.s.laufMerken(Lauf{ID: "k", At: "2026-12-20T08:00:00.000Z", Trigger: VonZeitplan, Status: "done",
		Sort: []LaufSort{{Account: "a", RunID: eins, Moved: 3}, {Account: "b", RunID: zwei, Moved: 1}, {Account: "c"}}, Backup: []LaufSicherung{{Account: "a", Status: "ok"}}})
	h.s.laufMerken(Lauf{ID: "s", At: "2026-12-23T08:00:00.000Z", Trigger: VonOberflaeche, Status: "done", Backup: []LaufSicherung{{Account: "a", Status: "ok"}}})

	einzeln := func() (l laufListe) { // before they are put together by day and month (laufzeitraum_test.go)
		t.Helper()
		var err error
		if l.Runs, err = h.s.laufEintraege(); err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := einzeln()
	if len(l.Runs) != 4 {
		t.Fatalf("runs: %+v", l.Runs)
	}
	if r := l.Runs[0]; r.Moved != 0 || len(r.Accounts) != 0 || len(r.Backup) != 1 {
		t.Errorf("only backed up: %+v", r)
	}
	if r := l.Runs[1]; r.At != vier || r.Trigger != "" || r.Moved != 1 || r.Accounts[0].Account != "b" {
		t.Errorf("not in the history: %+v", r)
	}
	if r := l.Runs[2]; r.Trigger != vonHandVerschoben || len(r.Folders) != 1 || r.Folders[0] != (ordnerZahl{"Posteingang", 1}) {
		t.Errorf("moved by the owner: %+v", r)
	}
	r := l.Runs[3]
	if r.Moved != 4 || r.Trigger != VonZeitplan || len(r.Accounts) != 3 || r.Accounts[0].NoID != 1 || r.Accounts[0].Undone != nil || r.Accounts[1].Undone == nil {
		t.Errorf("with all its accounts: %+v", r)
	}
	if len(r.Folders) != 2 || r.Folders[0] != (ordnerZahl{"Lesen", 3}) || r.Folders[1] != (ordnerZahl{"Belege", 1}) {
		t.Errorf("folders: %+v", r.Folders)
	}

	// While a run of the ticked steps is under way, what it has moved so far is one row with it, not one per account.
	h.s.kurz.mu.Lock()
	h.s.kurz.job = &kurzJob{ID: "jetzt", Status: "running", StartedAt: "2026-12-22T07:59:00.000Z", Trigger: VonTray}
	h.s.kurz.mu.Unlock()
	l = einzeln()
	if r := l.Runs[1]; len(l.Runs) != 4 || r.Status != "running" || r.Trigger != VonTray || r.Moved != 1 || len(r.Accounts) != 1 || r.Accounts[0].RunID != vier {
		t.Errorf("under way: %+v", l.Runs)
	}
}

// A new account has no date and sorts the whole inbox; „nur Mails ab“ is a setting of the account.
func TestOhneDatum(t *testing.T) {
	h := uebersichtServer(t)
	name := konto(t, h, testPostfach(t).Port)
	since := func() string {
		k, err := h.s.Accounts.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		return k.Sorter.Since
	}
	if s := since(); s != "" {
		t.Fatalf("a new account sorts from %q on", s)
	}
	hol[any](t, h, "PATCH", "/api/konten/"+name, `{"since":"1.2.2099"}`, 400)
	hol[any](t, h, "PATCH", "/api/konten/"+name, `{"since":"2099-02-01"}`, 200)
	if since() != "2099-02-01" {
		t.Errorf("the date: %q", since())
	}
	if k := kurzLauf(t, h, VonTray); k["moved"] != 0.0 {
		t.Errorf("run with a date to come: %v", k)
	}
	hol[any](t, h, "PATCH", "/api/konten/"+name, `{"since":""}`, 200)
	if w := do(h, "POST", "/api/kurz/run", `{}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	if k := warteAuf(t, h, "/api/kurz/job"); k["since"] != "" || !strings.Contains(k["message"].(string), "3 Mails auf dem Server verschoben") {
		t.Errorf("run without a date: %v", k)
	}
}
