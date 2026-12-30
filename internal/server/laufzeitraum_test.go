package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

func ortszeit(t *testing.T, s string) time.Time {
	t.Helper()
	x, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func laufZeit(x time.Time) string { return x.UTC().Format("2006-01-02T15:04:05.000Z") }

// The last seven days are one row each, what is older belongs to its month, which ends where the days begin.
func TestZeitraumVon(t *testing.T) {
	for _, x := range []struct{ now, at, want string }{
		{"2026-12-30 15:00", "2026-12-30 00:00", "2026-12-30 2026-12-30 false"},
		{"2026-12-30 15:00", "2026-12-24 00:00", "2026-12-24 2026-12-24 false"},
		{"2026-12-30 15:00", "2026-12-23 23:59", "2026-12-01 2026-12-23 true"},
		{"2026-12-30 15:00", "2026-12-01 00:00", "2026-12-01 2026-12-23 true"},
		{"2026-12-30 15:00", "2026-11-30 23:59", "2026-11-01 2026-11-30 true"},
		{"2027-01-03 00:05", "2026-12-28 12:00", "2026-12-28 2026-12-28 false"}, // the days go back into the month before
		{"2027-01-03 00:05", "2026-12-27 12:00", "2026-12-01 2026-12-27 true"},
		{"2027-01-07 12:00", "2026-12-31 12:00", "2026-12-01 2026-12-31 true"},
		{"2026-03-30 12:00", "2026-03-24 00:30", "2026-03-24 2026-03-24 false"}, // over the change to summer time
		{"2026-03-30 12:00", "2026-03-23 23:30", "2026-03-01 2026-03-23 true"},
	} {
		from, to, month := zeitraumVon(ortszeit(t, x.at), ortszeit(t, x.now))
		if got := fmt.Sprintf("%s %s %v", from.Format(ymd), to.Format(ymd), month); got != x.want {
			t.Errorf("%s, seen at %s: %s, want %s", x.at, x.now, got, x.want)
		}
	}
}

func TestNachZeitraum(t *testing.T) {
	now := ortszeit(t, "2026-12-30 18:00")
	lauf := func(at, trigger string, moved int) laufEintrag {
		id := laufZeit(ortszeit(t, at))
		l := laufEintrag{At: id, Trigger: trigger, Status: "done", Moved: moved, Folders: []ordnerZahl{}, Accounts: []laufKonto{{Account: "a", Moved: moved}}}
		if moved > 0 {
			l.Accounts[0].RunID, l.Folders = id, []ordnerZahl{{"Lesen", moved}}
		}
		return l
	}
	laufend := lauf("2026-12-30 17:55", VonZeitplan, 2)
	laufend.Status = "running"
	letzter := lauf("2026-12-30 17:40", VonZeitplan, 0)
	letzter.Backup = []LaufSicherung{{Account: "a", Status: "ok"}, {Account: "b", Status: "ok"}}
	zurueck := lauf("2026-12-30 12:00", vonZwischendurch, 3)
	zurueck.Accounts[0].Undone = &sorter.Undone{Restored: 3}
	kaputt := func(at string) laufEintrag {
		l := lauf(at, VonZeitplan, 0)
		l.Status, l.Errors = "error", []LaufFehler{{schrittSortieren, "b", "Server nicht erreichbar."}}
		l.Backup = []LaufSicherung{{Account: "a", Status: "ok", Filed: 2}, {Account: "b", Status: "fehler"}}
		return l
	}
	zwei := lauf("2026-12-30 00:10", VonZeitplan, 4)
	zwei.Accounts = append(zwei.Accounts, laufKonto{Account: "b", RunID: zwei.At, Moved: 6})
	zwei.Moved, zwei.Folders = 10, []ordnerZahl{{"Belege", 6}, {"Lesen", 4}}
	nurBackup := func(at string, n int) laufEintrag {
		id := laufZeit(ortszeit(t, at))
		return laufEintrag{At: id, Status: "done", Folders: []ordnerZahl{}, Accounts: []laufKonto{},
			InBackup: []kontoImBackup{{LaufImBackup: LaufImBackup{"a", id, n}, Folders: []ordnerZahl{{"Lesen", n}}, Undone: map[bool]*backup.RunUndone{true: {}}[n == 1]}}}
	}

	rows := nachZeitraum([]laufEintrag{
		laufend, letzter, lauf("2026-12-30 13:23", VonOberflaeche, 7), kaputt("2026-12-30 13:00"), zurueck, kaputt("2026-12-30 09:00"), zwei,
		kaputt("2026-12-29 20:00"), lauf("2026-12-29 10:00", VonZeitplan, 1),
		lauf("2026-12-28 10:00", VonZeitplan, 1), // alone on its day
		lauf("2026-12-24 00:00", "", 1), lauf("2026-12-24 00:00", VonZeitplan, 0),
		kaputt("2026-12-23 23:59"), lauf("2026-12-20 10:00", VonAgent, 1), lauf("2026-12-19 10:00", vonHandVerschoben, 1), nurBackup("2026-12-10 10:00", 5), nurBackup("2026-12-09 10:00", 1), lauf("2026-12-01 00:00", VonZeitplan, 1),
		lauf("2026-11-30 23:59", VonZeitplan, 1), lauf("2026-11-05 10:00", VonTray, 1), lauf("2026-11-04 10:00", "", 1),
	}, now)
	var got []string
	for _, l := range rows {
		x := l.Trigger + " " + fmt.Sprint(l.Moved)
		if z := l.Period; z != nil {
			x = fmt.Sprintf("%s..%s %d runs %d", z.From, z.To, z.Runs, l.Moved)
		}
		got = append(got, x)
	}
	want := []string{"zeitplan 2", "2026-12-30..2026-12-30 5 runs 13", "oberflaeche 7", "2026-12-29..2026-12-29 2 runs 1", "zeitplan 1", "2026-12-24..2026-12-24 2 runs 1",
		"2026-12-01..2026-12-23 4 runs 1", "agent 1", "verschoben 1", "2026-11-01..2026-11-30 2 runs 2", "tray 1"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	heute := rows[1]
	z := heute.Period
	if heute.At != letzter.At || z.First != zwei.At || z.Undone != 1 || !z.Open || z.Filed != 4 || z.Month {
		t.Errorf("today: %+v %+v", heute, z)
	}
	if heute.Status != "done" || len(z.Errors) != 1 || z.Errors[0].N != 2 || z.Errors[0].At != laufZeit(ortszeit(t, "2026-12-30 13:00")) {
		t.Errorf("an error that is over, twice: %s %+v", heute.Status, z.Errors)
	}
	if len(heute.Backup) != 2 || heute.Backup[1].Status != "ok" {
		t.Errorf("not the last backup: %+v", heute.Backup)
	}
	if fmt.Sprint(heute.Folders) != "[{Lesen 7} {Belege 6}]" {
		t.Errorf("folders: %v", heute.Folders)
	}
	// each run that moved something, those of an account newest first, so that undo can take back what is left
	if k := heute.Accounts; len(k) != 3 || k[0].Account != "a" || k[0].Undone == nil || k[1].RunID != zwei.At || k[2].Account != "b" || k[2].Moved != 6 {
		t.Errorf("accounts: %+v", k)
	}
	if rows[3].Status != "error" {
		t.Errorf("the last run of the day failed: %+v", rows[3])
	}
	monat := rows[6]
	if z := monat.Period; !z.Month || monat.Status != "done" || len(z.Errors) != 0 || len(monat.Backup) != 0 || z.Undone != 1 || !z.Open {
		t.Errorf("month: %+v %+v", monat, z)
	}
	if b := monat.InBackup; len(b) != 1 || b[0].Moved != 6 || b[0].RunID != "" || fmt.Sprint(b[0].Folders) != "[{Lesen 6}]" || monat.Accounts[0].RunID != "" {
		t.Errorf("month, in the backup: %+v, accounts %+v", b, monat.Accounts)
	}
}

func bewegungen(t *testing.T, h *Server, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(h.s.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.s.StateDir, "moves.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func bewegung(run, account, source, dest, id string) string {
	return fmt.Sprintf(`{"runId":%q,"account":%q,"source":%q,"dest":%q,"rule":"r","messageId":%q,"from":"x","subject":"s"}`, run, account, source, dest, id)
}

// „Ansehen“ of a month has more runs than one can name in an address, and none that somebody started. The list counts its rows.
func TestZeitraumAnsehen(t *testing.T) {
	h := uebersichtServer(t)
	monat := time.Now().AddDate(0, -2, 0)
	monat = time.Date(monat.Year(), monat.Month(), 1, 0, 0, 0, 0, time.Local)
	const n = laufMailsMax + 50
	var lines []string
	for i := range n {
		lines = append(lines, bewegung(laufZeit(monat.Add(time.Duration(i)*time.Hour)), "a", "INBOX", "Lesen", fmt.Sprintf("<%d>", i)))
	}
	hand := laufZeit(monat.Add(30 * time.Minute))
	lines = append(lines, bewegung(hand, "a", "INBOX", "Belege", "<hand>"), bewegung(laufZeit(monat.Add(-time.Second)), "a", "INBOX", "Belege", "<before>"))
	bewegungen(t, h, lines...)
	h.s.laufMerken(Lauf{ID: "h", At: hand, Trigger: VonOberflaeche, Status: "done", Sort: []LaufSort{{Account: "a", RunID: hand, Moved: 1}}})

	l := hol[laufListe](t, h, "GET", "/api/laeufe?anzahl=2", "", 200)
	if l.Total != 3 || len(l.Runs) != 2 || l.Runs[0].Period == nil || l.Runs[0].Period.Runs != n || l.Runs[0].Moved != n || l.Runs[1].Trigger != VonOberflaeche {
		t.Fatalf("rows: %d, %+v", l.Total, l.Runs)
	}
	z := l.Runs[0].Period
	runs := hol[[]laufMails](t, h, "GET", "/api/sorter/runs/mails?zeitraum="+z.From+".."+z.To, "", 200)
	if len(runs) != n || runs[0].RunID != l.Runs[0].At || runs[n-1].RunID != laufZeit(monat) || len(runs[0].Mails) != 1 || runs[0].Mails[0].Folder != "Lesen" {
		t.Fatalf("%d runs, first %+v", len(runs), runs[0])
	}
	for _, q := range []string{"", "2026-12-01", "2026-12-02..2026-12-01", "2026-12-01..x"} {
		if w := do(h, "GET", "/api/sorter/runs/mails?zeitraum="+q, "", true); w.Code != 400 {
			t.Errorf("%q: %d", q, w.Code)
		}
	}
}

// Undoing a day: a mail two runs moved gets back to where it was at first, in whatever order they are asked for, with one sign-in for each account. If one
// account cannot be reached, the others still go back.
func TestTagZurueck(t *testing.T) {
	h := uebersichtServer(t)
	s := imaptest.Start(t, imaptest.Options{})
	name := konto(t, h, s.Port)
	const zwei = "zwei_beispiel.de"
	hol[any](t, h, "POST", "/api/konten", `{"user":"zwei@beispiel.de","host":"127.0.0.1","port":1,"method":"sort-server"}`, 200) // nobody listens there
	hol[any](t, h, "POST", "/api/konten/"+zwei+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), 200)
	s.Create(t, "Lesen")
	s.Create(t, "Belege")
	s.Add(t, "Belege", mailRaw(1, "a@test.example", "twice"))
	s.Add(t, "Lesen", mailRaw(2, "a@test.example", "once"))

	const eins, danach, spaeter = "2026-12-20T08:00:00.000Z", "2026-12-20T09:00:00.000Z", "2026-12-20T10:00:00.000Z"
	bewegungen(t, h, bewegung(eins, name, "INBOX", "Lesen", "<m1@test>"), bewegung(danach, name, "Lesen", "Belege", "<m1@test>"),
		bewegung(spaeter, name, "INBOX", "Lesen", "<m2@test>"), bewegung(eins, zwei, "INBOX", "Lesen", "<m3@test>"))

	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"runs":[{"account":%q,"runId":%q},{"account":%q,"runId":%q},{"account":%q,"runId":%q},{"account":%q,"runId":%q}]}`,
		zwei, eins, name, eins, name, spaeter, name, danach))
	j := warte(t, h)
	if s.Count(t, "INBOX") != 2 || s.Count(t, "Lesen") != 0 || s.Count(t, "Belege") != 0 {
		t.Errorf("inbox %d, Lesen %d, Belege %d: %v", s.Count(t, "INBOX"), s.Count(t, "Lesen"), s.Count(t, "Belege"), j)
	}
	if j["status"] != "error" || j["failedAccount"] != zwei || len(j["results"].([]any)) != 3 {
		t.Errorf("the account that failed: %v", j)
	}
	if n := strings.Count(fmt.Sprint(j["log"]), "hole das Passwort"); n != 2 {
		t.Errorf("signed in %d times: %v", n, j["log"])
	}
	undone, err := sorter.UndoneRuns(h.s.StateDir)
	if err != nil || len(undone) != 3 || undone[zwei+"|"+eins] {
		t.Errorf("undone: %v %v", undone, err)
	}
}

// While „Vergleich ansehen“ or an agent moves mails, the history does not know that run yet. It must not count as one that ran by itself.
func TestHandlaufUnterwegs(t *testing.T) {
	h := uebersichtServer(t)
	now := time.Now()
	frueher, hand := laufZeit(tagesbeginn(now)), laufZeit(now)
	bewegungen(t, h, bewegung(frueher, "a", "INBOX", "Lesen", "<1>"), bewegung(hand, "a", "INBOX", "Lesen", "<2>"))
	h.s.mu.Lock()
	h.s.job = &job{Kind: "apply", Status: "running", StartedAt: hand}
	h.s.mu.Unlock()
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200); len(l.Runs) != 2 || l.Runs[0].Status != "running" || l.Runs[1].Status != "done" {
		t.Errorf("under way: %+v", l.Runs)
	}
	h.s.mu.Lock()
	h.s.job.Status = "done"
	h.s.mu.Unlock()
	l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200)
	if len(l.Runs) != 1 || l.Runs[0].Period == nil {
		t.Errorf("afterwards: %+v", l.Runs)
	}

	// Beside the days: what came since the last look, until then since the start of the day
	if l.New.Count != 2 || l.New.SeenAt != "" {
		t.Errorf("never looked: %+v", l.New)
	}
	hol[any](t, h, "POST", "/api/gesehen", fmt.Sprintf(`{"upTo":%d}`, l.New.UpTo), 200)
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200); l.New.Count != 0 || l.New.SeenAt == "" {
		t.Errorf("looked just now: %+v", l.New)
	}
}
