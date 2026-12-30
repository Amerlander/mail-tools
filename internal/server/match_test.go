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

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The full match (internal/backup/match.go) as the last step of a sync, and its questions on the overview.

// matchServer: an account that is only backed up, with its first backup.
func matchServer(t *testing.T, more int) (h *Server, s *imaptest.Server, name string) {
	t.Helper()
	h, s = uebersichtServer(t), testPostfach(t)
	for i := range more {
		s.Add(t, "INBOX", mailRaw(100+i, "Post <post@verein.example>", fmt.Sprintf("Termin %d", i)))
	}
	name = konto(t, h, s.Port)
	setze(t, h, name, `{"method":"backup"}`)
	kurzLauf(t, h, VonTray)
	return h, s, name
}

func setze(t *testing.T, h *Server, name, patch string) map[string]any {
	t.Helper()
	return hol[map[string]any](t, h, "PATCH", "/api/konten/"+name, patch, 200)["account"].(map[string]any)["backup"].(map[string]any)
}

func matchOf(t *testing.T, h *Server) *backup.AccountMatch {
	t.Helper()
	return hol[backup.Status](t, h, "GET", "/api/backup/status", "", 200).Accounts[0].Match
}

// ago: the last full match was so many days before
func ago(t *testing.T, h *Server, name string, days int) {
	t.Helper()
	dir, err := h.s.dataDir()
	if err != nil {
		t.Fatal(err)
	}
	file := backup.MatchFileFor(dir, name)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var m backup.MatchState
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m.MatchedAt = time.Now().AddDate(0, 0, -days).UTC().Format("2006-01-02T15:04:05.000Z")
	b, _ = json.Marshal(m)
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func loesche(t *testing.T, s *imaptest.Server, uids ...uint32) {
	t.Helper()
	c, err := backup.Connect(t.Context(), imapx.Credentials{Host: "127.0.0.1", Port: s.Port, User: imaptest.User, Password: imaptest.Password}, imapx.Options{Plain: true, Access: imapx.Delete}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.DeleteByUID(t.Context(), "INBOX", uids); err != nil {
		t.Fatal(err)
	}
}

// imOrdner: so many mails lie in this folder of the backup
func imOrdner(t *testing.T, h *Server, name, folder string) int {
	t.Helper()
	dir, err := h.s.dataDir()
	if err != nil {
		t.Fatal(err)
	}
	list, _ := os.ReadDir(filepath.Join(dir, name, folder))
	return len(list)
}

func TestMatchGoesAlongWhenDue(t *testing.T) {
	h, s, name := matchServer(t, 0)
	m := matchOf(t, h)
	if m == nil || m.Every != accounts.MatchWeek || m.MatchedAt == "" || m.Asks {
		t.Fatalf("the first backup saw everything: %+v", m)
	}
	loesche(t, s, 4)
	k := kurzLauf(t, h, VonZeitplan)
	if text := k["message"].(string); strings.Contains(text, "abgeglichen") || imOrdner(t, h, name, "Auf dem Server gelöscht") != 0 {
		t.Errorf("not due yet: %s", text)
	}

	// Never: only by hand
	if b := setze(t, h, name, `{"match":"never"}`); b["match"] != "never" || b["stay"] != false {
		t.Errorf("account: %v", b)
	}
	ago(t, h, name, 40)
	if k = kurzLauf(t, h, VonZeitplan); strings.Contains(k["message"].(string), "abgeglichen") {
		t.Errorf("never: %v", k)
	}
	setze(t, h, name, `{"match":"week"}`)
	if w := do(h, "PATCH", "/api/konten/"+name, `{"match":"daily"}`, true); w.Code != 400 {
		t.Errorf("daily: %d %s", w.Code, w.Body)
	}

	k = kurzLauf(t, h, VonZeitplan)
	if text := k["message"].(string); !strings.Contains(text, "ein Postfach ganz abgeglichen") || k["problem"] == true {
		t.Errorf("due: %v", k)
	}
	if n := imOrdner(t, h, name, "Auf dem Server gelöscht"); n != 1 {
		t.Errorf("vanished mails in the backup: %d", n)
	}
	if m = matchOf(t, h); parseZeit(m.MatchedAt).Before(time.Now().Add(-time.Hour)) {
		t.Errorf("matched: %+v", m)
	}
	// The run says what moved, and it can be taken back there
	runs := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200).Runs
	if b := runs[0].InBackup; len(b) != 1 || b[0].Moved != 1 || !b[0].Compare || b[0].Folders[0].Folder != "Auf dem Server gelöscht" {
		t.Errorf("run: %+v", runs[0])
	}
}

func TestFailedMatchIsNoFailedBackup(t *testing.T) {
	h, _, name := matchServer(t, 0)
	dir, _ := h.s.dataDir()
	ago(t, h, name, 8)
	file := backup.MatchFileFor(dir, name)
	b, _ := os.ReadFile(file)
	var m backup.MatchState
	json.Unmarshal(b, &m)
	m.TriedAt, m.Error = time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), "Ordner „X“ ließ sich nicht öffnen"
	b, _ = json.Marshal(m)
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	u := holeUebersicht(t, h)
	if text := problemTexte(u); !strings.Contains(text, "[postfaecher?konto="+name+"] "+h.s.kontoName(name)+": Der Abgleich mit dem Postfach heute um") || !strings.Contains(text, "ließ sich nicht öffnen.") {
		t.Errorf("problems: %s", text)
	}
	if u.States[0].Text != "Abgleich gescheitert" {
		t.Errorf("state: %+v", u.States)
	}
	if k := kurzLauf(t, h, VonZeitplan); strings.Contains(k["message"].(string), "abgeglichen") { // not again with every sync
		t.Errorf("again: %v", k)
	}
}

func TestFirstMatchAsksOnTheOverview(t *testing.T) {
	h, _, name := matchServer(t, 0)
	backupAnwenden(t, h, backupNeu(t, h, name))
	if n := imOrdner(t, h, name, "INBOX"); n != 1 {
		t.Fatalf("the rules sorted the backup: %d", n)
	}
	if m := matchOf(t, h); !m.Asks {
		t.Errorf("it would take that back: %+v", m)
	}
	k := kurzLauf(t, h, VonZeitplan)
	if !strings.Contains(k["message"].(string), "die Übersicht hat eine Frage zum Abgleich") {
		t.Errorf("run: %v", k)
	}
	u := holeUebersicht(t, h)
	if len(u.Matches) != 1 || u.Matches[0].Preview == nil || u.Matches[0].Preview.Moves != 3 || u.Matches[0].Preview.Resorted != 3 {
		t.Fatalf("question: %+v", u.Matches)
	}
	if imOrdner(t, h, name, "INBOX") != 1 {
		t.Error("nothing moves before the answer")
	}

	if w := do(h, "POST", "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"perhaps"}`, name), true); w.Code != 400 {
		t.Errorf("no such answer: %d %s", w.Code, w.Body)
	}
	start(t, h, "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"move"}`, name))
	j := warteAuf(t, h, "/api/backup/job")
	if m := j["accounts"].([]any)[0].(map[string]any)["match"].(map[string]any); m["moved"] != 3.0 {
		t.Errorf("moved: %v", j)
	}
	if n := imOrdner(t, h, name, "INBOX"); n != 4 {
		t.Errorf("in the inbox: %d", n)
	}
	if u = holeUebersicht(t, h); len(u.Matches) != 0 {
		t.Errorf("answered: %+v", u.Matches)
	}
}

func TestTooManyMissingOnTheOverview(t *testing.T) {
	h, s, name := matchServer(t, backupMissing)
	loesche(t, s, slices.Collect(func(yield func(uint32) bool) {
		for uid := uint32(5); uid < 5+backupMissing; uid++ {
			if !yield(uid) {
				return
			}
		}
	})...)
	voll := fmt.Sprintf(`{"accounts":[%q],"mode":"voll"}`, name)
	start(t, h, "/api/backup/run", voll)
	warteAuf(t, h, "/api/backup/job")
	u := holeUebersicht(t, h)
	if len(u.Matches) != 1 || u.Matches[0].Missing == nil || u.Matches[0].Missing.N != backupMissing || u.Matches[0].Preview != nil {
		t.Fatalf("question: %+v", u.Matches)
	}
	if n := imOrdner(t, h, name, "INBOX"); n != 4+backupMissing {
		t.Errorf("nothing moves before the answer: %d", n)
	}

	// Look again: they are still gone
	start(t, h, "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"look"}`, name))
	warteAuf(t, h, "/api/backup/job")
	if u = holeUebersicht(t, h); len(u.Matches) != 1 {
		t.Errorf("looked again: %+v", u.Matches)
	}

	// Really gone. Something else is under way: the answer waits, is no question any more, and is carried out by itself
	h.s.mu.Lock()
	h.s.korrektur = true
	h.s.mu.Unlock()
	gone := fmt.Sprintf(`{"account":%q,"answer":"gone"}`, name)
	if r := hol[map[string]any](t, h, "POST", "/api/backup/match/answer", gone, 200); r["later"] != true {
		t.Errorf("busy: %v", r)
	}
	if a := answersOf(t, h); len(a) != 1 || a[0].State != answerWaiting || a[0].Answer != "gone" || a[0].N != backupMissing {
		t.Errorf("waits: %+v", a)
	}
	if u = holeUebersicht(t, h); len(u.Matches) != 0 {
		t.Errorf("answered: %+v", u.Matches)
	}
	h.s.mu.Lock()
	h.s.korrektur = false
	h.s.mu.Unlock()
	carriedOut(t, h)
	if a := answersOf(t, h)[0]; a.Match == nil || a.Match.Vanished != backupMissing || a.Error != "" {
		t.Errorf("done: %+v", a)
	}
	if n := imOrdner(t, h, name, "Auf dem Server gelöscht"); n != backupMissing {
		t.Errorf("vanished mails in the backup: %d", n)
	}
}

const backupMissing = 101 // more than backup takes for ordinary

func answersOf(t *testing.T, h *Server) []matchAnswer {
	t.Helper()
	return hol[[]matchAnswer](t, h, "GET", "/api/backup/match/answers", "", 200)
}

func carriedOut(t *testing.T, h *Server) {
	t.Helper()
	warteBis(t, "the answers", func() (any, bool) {
		list := answersOf(t, h)
		return fmt.Sprint(list, jsonOf(t, do(h, "GET", "/api/backup/job", "", true).Body)), !slices.ContainsFunc(list, func(a matchAnswer) bool { return a.State != answerDone })
	})
}

// The questions of two mailboxes can be answered right after one another: the second waits for the first.
func TestAnswersOneAfterTheOther(t *testing.T) {
	h, _, name := matchServer(t, 0)
	other := imaptest.Start(t, imaptest.Options{User: "second@example.org"})
	other.Add(t, "INBOX", mailRaw(1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"second@example.org","host":"127.0.0.1","port":%d,"password":%q,"method":"sort-server"}`, other.Port, imaptest.Password), true)
	if w.Code != 200 {
		t.Fatalf("second account: %d %s", w.Code, w.Body)
	}
	second := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	setze(t, h, second, `{"method":"backup"}`)
	kurzLauf(t, h, VonTray)
	for _, n := range []string{name, second} {
		backupAnwenden(t, h, backupNeu(t, h, n))
	}
	kurzLauf(t, h, VonZeitplan)
	if u := holeUebersicht(t, h); len(u.Matches) != 2 {
		t.Fatalf("questions: %+v", u.Matches)
	}
	answer := func(n string) map[string]any {
		return hol[map[string]any](t, h, "POST", "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"move"}`, n), 200)
	}
	h.s.mu.Lock()
	h.s.korrektur = true // so that the first does not end before the second comes
	h.s.mu.Unlock()
	for _, n := range []string{name, second, second} {
		if r := answer(n); r["later"] != true {
			t.Errorf("%s: %v", n, r)
		}
	}
	h.s.mu.Lock()
	h.s.korrektur = false
	h.s.mu.Unlock()
	carriedOut(t, h)
	list := answersOf(t, h)
	if len(list) != 2 || list[0].Account != name || list[1].Account != second {
		t.Fatalf("answers: %+v", list)
	}
	for i, n := range []int{3, 1} {
		if a := list[i]; a.Match == nil || a.Match.Moved != n || a.N != n || a.Error != "" {
			t.Errorf("%s: %+v", a.Account, a)
		}
	}
	if u := holeUebersicht(t, h); len(u.Matches) != 0 {
		t.Errorf("answered: %+v", u.Matches)
	}
}
