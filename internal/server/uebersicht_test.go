package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/rules/rulestest"
)

// Run history (runs.jsonl) and overview.

func uebersichtServer(t *testing.T) *Server {
	t.Helper()
	h, datei := kurzServer(t, nil)
	h.s.LaeufeFile = filepath.Join(filepath.Dir(datei), "runs.jsonl")
	h.s.AusgeblendetFile = filepath.Join(filepath.Dir(datei), "hidden-senders.json")
	h.s.GesehenFile = filepath.Join(filepath.Dir(datei), "seen.json")
	return h
}

func holeUebersicht(t *testing.T, h *Server) uebersicht {
	t.Helper()
	w := do(h, "GET", "/api/uebersicht", "", true)
	var u uebersicht
	if err := json.Unmarshal(w.Body.Bytes(), &u); err != nil || w.Code != 200 {
		t.Fatalf("overview: %d %s", w.Code, w.Body)
	}
	return u
}

func problemTexte(u uebersicht) string {
	var b strings.Builder
	for _, p := range u.Problems {
		fmt.Fprintf(&b, "[%s] %s\n", p.Area, p.Text)
	}
	return b.String()
}

func TestUebersichtUndVerlauf(t *testing.T) {
	h := uebersichtServer(t)
	if u := holeUebersicht(t, h); !u.Vault || u.Accounts != 0 || len(u.Problems) != 0 || len(u.Runs) != 0 {
		t.Fatalf("without accounts: %+v", u)
	}
	s := testPostfach(t)
	for i := 0; i < absenderAb; i++ { // a frequent sender without a rule, written in two ways
		s.Add(t, "INBOX", mailRaw(20+i, []string{"Turnverein <Post@turnverein.example>", "post@turnverein.example"}[i%2], fmt.Sprintf("Termin %d", i)))
	}
	name := konto(t, h, s.Port)
	if u := holeUebersicht(t, h); !strings.Contains(problemTexte(u), "Noch nie gesichert.") || u.Backup.Accounts != 1 || u.Backup.Today != 0 ||
		len(u.States) != 1 || u.States[0] != (kontoStand{Account: name, Text: "noch nie gesichert", Area: "postfaecher?konto=" + name}) || u.Problems[0].Account != name {
		t.Fatalf("before the first run: %+v", u)
	}

	if err := h.StartKurz(VonTray); err != nil {
		t.Fatal(err)
	}
	k := warteAuf(t, h, "/api/kurz/job")
	u := holeUebersicht(t, h)
	if len(u.Problems) != 0 || u.Backup.Today != 1 || u.Backup.Oldest == "" || u.States[0].Text != "" || u.States[0].Backup != u.Backup.Oldest {
		t.Errorf("after the run: %s %+v", problemTexte(u), u.Backup)
	}
	if u.Sorted.Count != 3 || len(u.Sorted.Folders) == 0 || u.Sorted.SeenAt != "" {
		t.Errorf("sorted today: %+v", u.Sorted)
	}
	if len(u.Senders) != 1 || u.Senders[0].Address != "post@turnverein.example" || u.Senders[0].Name != "Turnverein" || u.Senders[0].N != absenderAb || !slices.Equal(u.Senders[0].Accounts, []string{name}) {
		t.Errorf("senders without a rule: %+v", u.Senders)
	}
	if len(u.Runs) != 1 {
		t.Fatalf("runs: %+v", u.Runs)
	}
	l := u.Runs[0]
	if l.ID != k["id"] || l.Trigger != VonTray || l.Status != "done" || len(l.Errors) != 0 || len(l.Sort) != 1 || l.Sort[0].Moved != 3 ||
		l.Sort[0].RunID == "" || l.Sort[0].Undone || len(l.Backup) != 1 || l.Backup[0].Status != "ok" {
		t.Errorf("run: %+v", l)
	}

	// Undone: no longer sorted today, and the run says so
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, l.Sort[0].RunID))
	warte(t, h)
	if u = holeUebersicht(t, h); u.Sorted.Count != 0 || !u.Runs[0].Sort[0].Undone {
		t.Errorf("undone: %+v", u)
	}

	// By hand: a dry run is no run, applying it and a backup are one each
	start(t, h, "/api/sorter/run", `{}`)
	j := warte(t, h)
	if u = holeUebersicht(t, h); len(u.Runs) != 1 {
		t.Fatalf("after a dry run: %d runs", len(u.Runs))
	}
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	warte(t, h)
	if u = holeUebersicht(t, h); len(u.Runs) != 2 || u.Runs[0].Trigger != VonOberflaeche || u.Runs[0].Sort[0].Moved != 3 || len(u.Runs[0].Backup) != 0 || len(u.Senders) != 1 {
		t.Fatalf("after applying: %+v", u.Runs)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteBis(t, "the backup in the list of runs", func() (any, bool) { u = holeUebersicht(t, h); return u.Runs, len(u.Runs) >= 3 }) // recorded right after the end
	if len(u.Runs) != 3 || len(u.Runs[0].Backup) != 1 || len(u.Runs[0].Sort) != 0 {
		t.Fatalf("after a backup: %+v", u.Runs)
	}
	// What each run did to the mailbox, for its row on „Postfächer“: the first saved all mails, this one found nothing new
	if first := l.Backup[0]; first.Saved < 3 || u.Runs[0].Backup[0].Saved != 0 {
		t.Errorf("saved: %+v, then %+v", first, u.Runs[0].Backup[0])
	}

	// The file outlives the program, a cut off line costs only itself
	f, _ := os.OpenFile(h.s.LaeufeFile, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"id":"halb","at":"2026`)
	f.Close()
	h.s.laeufe = laeufeZustand{}
	h.s.laufMerken(Lauf{ID: "neu", At: isoNow(), Trigger: VonZeitplan, Status: "error", Errors: []LaufFehler{{schrittSortieren, name, "Anmeldung abgelehnt"}}})
	h.s.laeufe = laeufeZustand{}
	u = holeUebersicht(t, h)
	if len(u.Runs) != 4 || u.Runs[0].ID != "neu" || u.Runs[1].Backup == nil {
		t.Fatalf("read again: %+v", u.Runs)
	}
	if got := problemTexte(u); !strings.Contains(got, "[postfaecher?konto="+name+"] Sortieren heute um") || !strings.Contains(got, "gescheitert: Anmeldung abgelehnt.") {
		t.Errorf("problem: %s", got)
	}
}

func TestUebersichtProbleme(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	h.StartKurz(VonTray)
	warteAuf(t, h, "/api/kurz/job")
	h.s.zeitplanSchreiben(func(z *Zeitplan) { z.IntervalHours = 24 })
	at := func(tage int) string {
		u, err := h.s.uebersicht(time.Now().AddDate(0, 0, tage))
		if err != nil {
			t.Fatal(err)
		}
		return problemTexte(*u)
	}
	if got := at(1); got != "" {
		t.Errorf("a day later: %s", got)
	}
	if got := at(3); !strings.Contains(got, "Seit 3 Tagen nicht gesichert.") {
		t.Errorf("three days later: %s", got)
	}
	if err := h.s.Vault.Remove(name); err != nil {
		t.Fatal(err)
	}
	if got := at(3); !strings.HasPrefix(got, "[postfaecher?konto="+name+"] ") || strings.Count(got, "\n") != 1 || strings.Count(got, name) != 1 {
		t.Errorf("without a password: %s", got)
	}
}

func TestLaeufeBleibenBegrenzt(t *testing.T) {
	h := uebersichtServer(t)
	for i := 0; i < laeufeMax+laeufeUeberhang+5; i++ {
		h.s.laufMerken(Lauf{ID: fmt.Sprint(i), At: isoNow(), Status: "done"})
	}
	b, _ := os.ReadFile(h.s.LaeufeFile)
	if n := strings.Count(string(b), "\n"); n < laeufeMax || n > laeufeMax+laeufeUeberhang {
		t.Errorf("%d lines", n)
	}
	h.s.laeufe = laeufeZustand{}
	if l := h.s.laeufeListe(); len(l) != laeufeMax || l[0].ID != fmt.Sprint(laeufeMax+laeufeUeberhang+4) {
		t.Errorf("%d runs, newest %s", len(l), l[0].ID)
	}
}

func TestZielOrdner(t *testing.T) {
	for dest, want := range map[string]string{
		"Spam/Phishing & Betrug":       "Spam / Phishing & Betrug",
		"Spam.Phishing & Betrug":       "Spam / Phishing & Betrug",
		"INBOX.3 Geld und Verträge":    "3 Geld und Verträge",
		"INBOX/5 Lesen":                "5 Lesen",
		"Etwas ganz anderes/mit.Punkt": "Etwas ganz anderes / mit.Punkt",
	} {
		if got := zielNamen(rulestest.Folders).name(dest); got != want {
			t.Errorf("%s: %s", dest, got)
		}
	}
}
