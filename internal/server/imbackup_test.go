package server

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// The rules at the backup (imbackup.go): new mails are filed there, „Neu sortieren …“ goes over server and backup, and the hint after a change of the rules.

// verschiebeSelbst moves a mail in the mailbox, as somebody does in the mail program.
func verschiebeSelbst(t *testing.T, s *imaptest.Server, uid uint32, from, to string) {
	t.Helper()
	c, err := imapx.Dial(t.Context(), s.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if err := (&sorter.IMAP{Conn: c}).Move(t.Context(), from, []uint32{uid}, to); err != nil {
		t.Fatal(err)
	}
}

// regelServer has everything the rules at the backup meet: the search, the schedule, the history and the hint.
func regelServer(t *testing.T) *Server {
	t.Helper()
	h, data := backupServer(t)
	dir := filepath.Dir(data)
	zeitplanDatei(t, h, `{"intervalHours":6,"changedAt":"2026-01-01T00:00:00.000Z"}`)
	h.s.LaeufeFile, h.s.HinweisFile = filepath.Join(dir, "runs.jsonl"), filepath.Join(dir, "rules-hint.json")
	return h
}

// liegt says where the mails lie in the backup, by their subjects, as the search knows it.
func liegt(t *testing.T, h *Server, want map[string]string) {
	t.Helper()
	warteIndex(t, h)
	for word, folder := range want {
		if got := treffer(t, h, word); !reflect.DeepEqual(got, []string{folder}) {
			t.Errorf("%s lies in %q, want %s", word, got, folder)
		}
	}
}

// With „Backup sortieren“ every new mail is filed once, when it is saved. What happens to it in the mailbox afterwards changes nothing, and „Neu sortieren …“
// right after that finds nothing to do.
func TestBackupSortieren(t *testing.T) {
	h := regelServer(t)
	h.s.GesehenFile = filepath.Join(t.TempDir(), "seen.json")
	s := testPostfach(t)
	for _, f := range []string{"Kunden", "Spam", "Papierkorb"} {
		s.Create(t, f)
	}
	s.Add(t, "Kunden", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Kundenbeleg"))
	s.Add(t, "Kunden", mailRaw(6, "Kundin <kundin@kunden.example>", "Auftrag"))
	s.Add(t, "Spam", mailRaw(7, "REWE eBon <ebon@rewe.de>", "Gutschein"))
	name := konto(t, h, s.Port)
	setze(t, h, name, `{"method":"sort-backup"}`)
	kurzLauf(t, h, VonZeitplan)
	want := map[string]string{"12.10.": belege, "Epic": belege, "Oma": "INBOX", "Kundenbeleg": "5 Lesen", "Auftrag": "Kunden", "Gutschein": "Spam"}
	liegt(t, h, want)
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200).Runs; len(l) != 1 || len(l[0].Backup) != 1 || l[0].Backup[0].Filed != 4 {
		t.Errorf("the run says how many were filed: %+v", l)
	}
	if n := s.Count(t, "INBOX"); n != 4 || len(s.Moving()) != 0 {
		t.Errorf("the mailbox: %d in the inbox, %q", n, s.Moving())
	}
	// The overview and the chart count them like those moved on the server, until the owner has looked
	u := holeUebersicht(t, h).Sorted
	if u.Count != 4 || u.Filed != 4 || len(u.Folders) == 0 {
		t.Errorf("the overview: %+v", u)
	}
	if d := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200); d.Days[len(d.Days)-1].Count != 4 || d.Total != 1 {
		t.Errorf("the chart: %+v, %d runs", d.Days[len(d.Days)-1], d.Total)
	} else if n := d.New; n.Count != u.Count || n.From != u.From || n.UpTo != u.UpTo || n.FiledFrom != u.FiledFrom || n.FiledUpTo != u.FiledUpTo {
		t.Errorf("above the runs: %+v, on the overview %+v", n, u)
	}
	l := hol[[]laufMails](t, h, "GET", fmt.Sprintf("/api/sorter/runs/mails?seit=%d&backup=%s", u.From, u.FiledFrom), "", 200)
	if len(l) != 1 || !l[0].Filed || l[0].Total != 4 || len(l[0].Mails) != 4 || slices.ContainsFunc(l[0].Mails, func(m laufMail) bool { return m.From == "" || m.Subject == "" || m.Rule == "" }) {
		t.Errorf("the list: %+v", l)
	}
	hol[any](t, h, "POST", "/api/gesehen", `{"upTo":0,"filed":"gestern"}`, 400)
	hol[any](t, h, "POST", "/api/gesehen", fmt.Sprintf(`{"upTo":%d,"filed":%q}`, u.UpTo, u.FiledUpTo), 200)
	if u = holeUebersicht(t, h).Sorted; u.Count != 0 || u.SeenAt == "" {
		t.Errorf("seen: %+v", u)
	}
	nichts := func() {
		t.Helper()
		if j := backupNeu(t, h, name); j["status"] != "done" || ersteAusgabe(j)["moved"] != 0.0 {
			t.Errorf("sorted again: %v", j)
		}
	}
	nichts()

	// Moved, marked as spam and deleted in the mailbox
	verschiebeSelbst(t, s, 1, "INBOX", "Kunden")
	verschiebeSelbst(t, s, 2, "INBOX", "Spam")
	loesche(t, s, 4)
	kurzLauf(t, h, VonZeitplan)
	kurzLauf(t, h, VonZeitplan)
	liegt(t, h, want)
	if l := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200); len(l.Runs) == 0 || l.Runs[0].Period.filed() != 4 || l.New.Count != 0 {
		t.Errorf("the row of the day: %+v", l)
	}
	nichts()
	if m := matchOf(t, h); m != nil && m.Asks {
		t.Errorf("no match: %+v", m)
	}

	// The folders to choose are those of the backup
	var sorted, all []string
	for _, f := range hol[ordnerBaum](t, h, "GET", "/api/sorter/ordner", "", 200).Folders {
		if all = append(all, f.Label); f.Accounts[0].Sorted {
			sorted = append(sorted, f.Label)
		}
	}
	if !slices.Contains(all, "Kunden") || !slices.Contains(all, "Posteingang") || !slices.Contains(sorted, belege) || slices.Contains(sorted, "Kunden") {
		t.Errorf("folders: %q, sorted %q", all, sorted)
	}
}

// With „Postfach sortieren“ one „Neu sortieren …“ moves a mail on the server, its copy in the backup, and one that is only in the backup. That is one row in
// the list, and one undo takes all of it back.
func TestNeuSortierenPostfachUndBackup(t *testing.T) {
	h := regelServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	s.Add(t, "INBOX", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Gelöschter eBon"))
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	loesche(t, s, 5)
	sortiere(t, h)
	liegt(t, h, map[string]string{"12.10.": belege, "Gelöschter": "INBOX"})
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`)

	start(t, h, "/api/sorter/run", `{"again":{"all":true}}`)
	j := warte(t, h)
	r := ersteAusgabe(j)
	if j["status"] != "done" || r["moved"] != 2.0 || r["inBackup"] != 1.0 || r["onlyBackup"] != nil || r["backupError"] != nil {
		t.Fatalf("dry run: %v", j)
	}
	var mails []string
	ids := map[string]int{}
	for _, m := range vorschauVon(t, h, j).Mails {
		ids[m.Subject] = m.ID
		mails = append(mails, fmt.Sprintf("%s: %s -> %s, %v", m.Subject, m.Source, m.Folder, m.OnlyBackup))
	}
	slices.Sort(mails)
	if want := []string{"Dein REWE eBon vom 12.10.: " + belege + " -> 5 Lesen, false", "Gelöschter eBon: INBOX -> 5 Lesen, true"}; !reflect.DeepEqual(mails, want) {
		t.Errorf("preview: %q", mails)
	}
	v := hol[vergleich](t, h, "GET", fmt.Sprintf("/api/sorter/dryrun/%v/vergleich", j["dryRunId"]), "", 200)
	if v.Moves != 2 {
		t.Errorf("comparison: %+v", v)
	}

	// Unticked, the one in the backup stays
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	r = ersteAusgabe(warte(t, h))
	if b, _ := r["inBackup"].(map[string]any); r["moved"] != 1.0 || b["moved"] != 1.0 {
		t.Fatalf("moved: %v", r)
	}
	if n := s.Count(t, "5 Lesen"); n != 1 {
		t.Errorf("on the server: %d", n)
	}
	liegt(t, h, map[string]string{"12.10.": "5 Lesen", "Gelöschter": "5 Lesen"})
	list := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200).Runs
	if len(list) != 2 || list[0].Moved != 1 || len(list[0].InBackup) != 1 || list[0].InBackup[0].Moved != 1 {
		t.Fatalf("one row: %+v", list)
	}

	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"runs":[{"account":%q,"runId":%q}],"backup":[{"account":%q,"runId":%q}]}`,
		name, list[0].Accounts[0].RunID, name, list[0].InBackup[0].RunID))
	if j = warte(t, h); j["status"] != "done" || len(j["results"].([]any)) != 2 || s.Count(t, belege) != 2 || s.Count(t, "5 Lesen") != 0 {
		t.Fatalf("undone: %v", j)
	}
	liegt(t, h, map[string]string{"12.10.": belege, "Gelöschter": "INBOX"})
	if list = hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200).Runs; list[0].Accounts[0].Undone == nil || list[0].InBackup[0].Undone == nil {
		t.Errorf("in the list: %+v", list[0])
	}

	// Both unticked, there is nothing to move; one of them, the other moves
	start(t, h, "/api/sorter/run", `{"again":{"all":true}}`)
	j = warte(t, h)
	apply := func(weg ...int) string {
		return fmt.Sprintf(`{"dryRunId":%q,"exclude":{%q:%s}}`, j["dryRunId"], name, strings.ReplaceAll(fmt.Sprint(weg), " ", ","))
	}
	if w := do(h, "POST", "/api/sorter/apply", apply(ids["Dein REWE eBon vom 12.10."], ids["Gelöschter eBon"]), true); w.Code != 400 {
		t.Errorf("nothing left: %d %s", w.Code, w.Body)
	}
	start(t, h, "/api/sorter/apply", apply(ids["Dein REWE eBon vom 12.10."]))
	if r = ersteAusgabe(warte(t, h)); r["moved"] != 0.0 || r["excluded"] != 1.0 || r["inBackup"] == nil {
		t.Errorf("only in the backup: %v", r)
	}
	liegt(t, h, map[string]string{"12.10.": belege, "Gelöschter": "5 Lesen"})
}

// Leaving „Backup sortieren“ offers one full match, also to a mailbox that is never matched, and asks before it takes anything back.
func TestBackupSortierenVerlassen(t *testing.T) {
	h := regelServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	setze(t, h, name, `{"method":"sort-backup"}`)
	kurzLauf(t, h, VonZeitplan)
	liegt(t, h, map[string]string{"12.10.": belege})
	setze(t, h, name, `{"match":"never"}`)
	setze(t, h, name, `{"method":"backup"}`)
	frage := func(n int) {
		t.Helper()
		kurzLauf(t, h, VonZeitplan)
		if u := holeUebersicht(t, h); len(u.Matches) != n || n > 0 && (u.Matches[0].Preview == nil || u.Matches[0].Preview.Moves != 3) {
			t.Fatalf("questions: %+v", u.Matches)
		}
	}
	frage(1)
	liegt(t, h, map[string]string{"12.10.": belege})
	if r := hol[map[string]any](t, h, "POST", "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"never"}`, name), 200); r["never"] != true {
		t.Errorf("never: %v", r)
	}
	frage(0)

	// There and back it is offered again
	setze(t, h, name, `{"method":"sort-backup"}`)
	setze(t, h, name, `{"method":"backup"}`)
	frage(1)
	start(t, h, "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"move"}`, name))
	warteAuf(t, h, "/api/backup/job")
	liegt(t, h, map[string]string{"12.10.": "INBOX"})
	frage(0)
}

// After a change of the rules the hint says how many mails would lie elsewhere by now, without those the owner moved. Put away, it comes back with the next change.
func TestRegelHinweis(t *testing.T) {
	for _, m := range []accounts.Method{accounts.SortServer, accounts.SortBackup} {
		t.Run(string(m), func(t *testing.T) {
			h := regelServer(t)
			s := testPostfach(t)
			for i := range 3 {
				s.Add(t, "INBOX", mailRaw(10+i, "REWE eBon <ebon@rewe.de>", fmt.Sprintf("Dein REWE eBon Nr. %d", i)))
			}
			name := konto(t, h, s.Port)
			methode(t, h, name, m)
			hinweis := func(want int) {
				t.Helper()
				var x regelHinweis
				warteBis(t, "the hint", func() (any, bool) {
					x = hol[regelHinweis](t, h, "GET", "/api/regeln/hinweis", "", 200)
					return x, !x.Pending
				})
				if x.Moves != want || (len(x.Accounts) > 0) != (want > 0) {
					t.Fatalf("hint %+v, want %d", x, want)
				}
				if u := holeUebersicht(t, h); u.Hint.Moves != want {
					t.Errorf("on the overview: %+v", u.Hint)
				}
			}
			start(t, h, "/api/backup/run", `{}`)
			warteAuf(t, h, "/api/backup/job")
			warteIndex(t, h)
			hinweis(0)
			if m == accounts.SortServer {
				run := sortiere(t, h)
				korrigiere(t, h, name, run, "<m11@test>", "konten", 200)
				warteIndex(t, h)
			}
			hinweis(0)
			befehle := len(s.Commands())
			r := regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`)
			want := map[accounts.Method]int{accounts.SortServer: 3, accounts.SortBackup: 4}[m]
			hinweis(want)
			if n := len(s.Commands()); n != befehle {
				t.Errorf("the server was asked: %q", s.Commands()[befehle:])
			}

			// Put away, it stays away until the rules change again
			hol[any](t, h, "POST", "/api/regeln/hinweis/weg", "", 200)
			hinweis(0)
			do(h, "PUT", "/api/regeln/eigene/"+r.ID, `{"folder":"konten","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`, true)
			hinweis(want)

			// The comparison can be shown once more until the rules change
			gilt := func(id any, want bool) {
				t.Helper()
				if r := hol[map[string]bool](t, h, "GET", fmt.Sprintf("/api/sorter/dryrun/%v/gilt", id), "", 200); r["valid"] != want {
					t.Errorf("comparison %v valid: %v, want %v", id, r["valid"], want)
				}
			}
			start(t, h, "/api/sorter/run", `{"again":{"all":true}}`)
			alt := warte(t, h)["dryRunId"]
			gilt(alt, true)
			do(h, "PUT", "/api/regeln/eigene/"+r.ID, `{"folder":"lesen","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`, true)
			gilt(alt, false)
			do(h, "PUT", "/api/regeln/eigene/"+r.ID, `{"folder":"konten","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`, true)
			gilt(alt, true)

			// „Ansehen“ moves them, and then there is nothing more to say
			start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, alt))
			warte(t, h)
			gilt(alt, false)
			warteIndex(t, h)
			hinweis(0)
		})
	}
}

// backupNeu is „Neu sortieren …“ with all mails of an account of which only the backup is sorted: the dry run. The account has its method back afterwards.
func backupNeu(t *testing.T, h *Server, name string) map[string]any {
	t.Helper()
	was := accounts.Method(methodeVon(t, h, name))
	if was != accounts.SortBackup {
		methode(t, h, name, accounts.SortBackup)
		defer methode(t, h, name, was)
	}
	start(t, h, "/api/sorter/run", fmt.Sprintf(`{"account":%q,"again":{"all":true}}`, name))
	return warte(t, h)
}

// backupAnwenden applies such a dry run. It returns what the job said of the backup.
func backupAnwenden(t *testing.T, h *Server, j map[string]any) map[string]any {
	t.Helper()
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	j = warte(t, h)
	r, _ := ersteAusgabe(j)["inBackup"].(map[string]any)
	if j["status"] != "done" || r == nil {
		t.Fatalf("sorting the backup: %v", j)
	}
	return r
}
