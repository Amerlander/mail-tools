package server

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx/imaptest"
)

// The deletion period in the interface: asked about with a number, set per mailbox, followed by the next sync. What may be deleted at all is tested in
// internal/backup/clear_test.go.

// alteServer: a mailbox with this method, backed up, that has three old mails, one of them with a star, beside the four new ones.
func alteServer(t *testing.T, method accounts.Method) (h *Server, s *imaptest.Server, name string) {
	t.Helper()
	h, s = uebersichtServer(t), testPostfach(t)
	s.Dated = true
	for i := range 3 {
		var flags []imap.Flag
		if i == 0 {
			flags = append(flags, imap.FlagFlagged)
		}
		s.Add(t, "INBOX", strings.Replace(mailRaw(50+i, "Bernd <bernd@verein.example>", fmt.Sprintf("Protokoll %d", i)), "01 Jun 2026", fmt.Sprintf("%02d Jun %d", i+1, time.Now().Year()-4), 1), flags...)
	}
	name = konto(t, h, s.Port)
	setze(t, h, name, fmt.Sprintf(`{"method":%q}`, method))
	kurzLauf(t, h, VonTray)
	return h, s, name
}

func clearOf(t *testing.T, h *Server) *backup.AccountClear {
	t.Helper()
	return hol[backup.Status](t, h, "GET", "/api/backup/status", "", 200).Accounts[0].Clear
}

func TestDeletionPeriodAsksFirst(t *testing.T) {
	h, s, name := alteServer(t, accounts.BackupOnly)
	url := "/api/konten/" + name
	if b := setze(t, h, name, `{"stay":false}`); b["serverMonths"] != 0.0 || b["mayClear"] != true {
		t.Errorf("at first: %v", b)
	}
	before := len(s.Commands())

	// The number comes from the server
	if n := hol[backup.OldMails](t, h, "GET", url+"/alte?months=36", "", 200); n.N != 2 || n.Starred != 1 || n.Restored != 0 || n.Before == "" {
		t.Errorf("3 years: %+v", n)
	}
	if n := hol[backup.OldMails](t, h, "GET", url+"/alte?months=60", "", 200); n.N != 0 || n.Starred != 0 {
		t.Errorf("5 years: %+v", n)
	}
	for _, q := range []string{"", "?months=13", "?months=0", "?months=x"} {
		if w := do(h, "GET", url+"/alte"+q, "", true); w.Code != 400 {
			t.Errorf("%q: %d %s", q, w.Code, w.Body)
		}
	}

	nein := func(patch, why string) {
		t.Helper()
		if w := do(h, "PATCH", url, patch, true); w.Code != 400 || !strings.Contains(w.Body.String(), why) {
			t.Errorf("%s: %d %s", patch, w.Code, w.Body)
		}
	}
	const confirm = "ausdrücklich bestätigt"
	nein(`{"serverMonths":36}`, confirm)
	nein(`{"serverMonths":13,"confirmDelete":true}`, "1, 2, 3 oder 5 Jahren")
	nein(`{"serverMonths":36,"confirmDelete":true,"imap":{"host":"anders.example"}}`, "Zuerst das Postfach speichern")
	if clearOf(t, h) != nil {
		t.Error("nothing was set")
	}

	// Without the full match the period would do nothing
	setze(t, h, name, `{"match":"never"}`)
	if b := setze(t, h, name, `{"serverMonths":36,"confirmDelete":true}`); b["serverMonths"] != 36.0 || b["match"] != "week" {
		t.Errorf("set: %v", b)
	}
	if b := setze(t, h, name, `{"serverMonths":60}`); b["serverMonths"] != 60.0 {
		t.Errorf("a longer one needs no question: %v", b)
	}
	nein(`{"serverMonths":36}`, confirm)
	nein(`{"serverMonths":60,"method":"sort-server"}`, confirm) // the one for the method before does not count
	if b := setze(t, h, name, `{"match":"never"}`); b["serverMonths"] != 0.0 {
		t.Errorf("no match, no period: %v", b)
	}
	setze(t, h, name, `{"serverMonths":36,"confirmDelete":true}`)
	if b := setze(t, h, name, `{"method":"sort-server"}`); b["serverMonths"] != 0.0 {
		t.Errorf("another method: %v", b)
	}
	if b := setze(t, h, name, `{"method":"backup"}`); b["serverMonths"] != 0.0 {
		t.Errorf("and back: %v", b)
	}
	if c := s.Commands()[before:]; len(c) != 0 {
		t.Errorf("asking and setting changed the server: %q", c)
	}
}

func TestNoDeletionPeriodForGmail(t *testing.T) {
	h, _, name := alteServer(t, accounts.BackupOnly)
	gmail := "imap.gmail.com"
	if _, err := h.s.Accounts.Update(name, accounts.Patch{Imap: &accounts.ImapPatch{Host: gmail}}); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][3]string{{"GET", "/alte?months=36", ""}, {"PATCH", "", `{"serverMonths":36,"confirmDelete":true}`}} {
		if w := do(h, x[0], "/api/konten/"+name+x[1], x[2], true); w.Code != 400 || !strings.Contains(w.Body.String(), "Bei Gmail löscht Mail-Tools nichts") {
			t.Errorf("%v: %d %s", x, w.Code, w.Body)
		}
	}
	if b := setze(t, h, name, `{"stay":false}`); b["mayClear"] != false {
		t.Errorf("account: %v", b)
	}
}

func TestSyncFollowsTheDeletionPeriod(t *testing.T) {
	for _, m := range []accounts.Method{accounts.BackupOnly, accounts.SortBackup, accounts.SortServer} {
		t.Run(string(m), func(t *testing.T) {
			h, s, name := alteServer(t, m)
			dir, _ := h.s.dataDir()
			davor := s.Count(t, "INBOX")
			if k := kurzLauf(t, h, VonZeitplan); strings.Contains(k["message"].(string), "gelöscht") || s.Count(t, "INBOX") != davor {
				t.Fatalf("no period yet: %v", k)
			}
			setze(t, h, name, `{"serverMonths":36,"confirmDelete":true}`)
			if c := clearOf(t, h); c == nil || c.Months != 36 || !c.Due || c.Last.At != "" {
				t.Errorf("set: %+v", c)
			}
			k := kurzLauf(t, h, VonZeitplan)
			text := k["message"].(string)
			if k["problem"] == true || !strings.Contains(text, "2 alte Mails vom Server gelöscht") || strings.Contains(text, "ganz abgeglichen") == (m == accounts.SortBackup) {
				t.Errorf("run: %v", k)
			}
			left := s.Mails(t, "INBOX")
			if len(left) != davor-2 || !slices.ContainsFunc(left, func(x imaptest.Mail) bool { return strings.Contains(string(x.Raw), "Protokoll 0") }) {
				t.Errorf("on the server: %d of %d", len(left), davor)
			}
			if c := clearOf(t, h); c.Due || c.Last.N != 2 || c.Last.Kept.Starred != 1 || c.Last.Error != "" || c.Waits != "" {
				t.Errorf("afterwards: %+v", c)
			}

			// The history says so. Its row stands for several runs of the schedule by now
			r := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200).Runs
			i := slices.IndexFunc(r, func(l laufEintrag) bool { return len(l.Deleted) > 0 })
			if i < 0 || r[i].Deleted[0].Account != name || r[i].Deleted[0].N != 2 || r[i].Period == nil {
				t.Errorf("runs: %+v", r)
			}

			// For the backup nothing happened: the mails lie where they were, and no match takes them for deleted by the owner
			voll := fmt.Sprintf(`{"accounts":[%q],"mode":"voll"}`, name)
			start(t, h, "/api/backup/run", voll)
			j := warteAuf(t, h, "/api/backup/job")
			a := j["accounts"].([]any)[0].(map[string]any)
			if x, ok := a["match"].(map[string]any); ok && x["vanished"] != 0.0 || a["clear"].(map[string]any)["n"] != 0.0 {
				t.Errorf("the next match: %v", a)
			}
			if n := imOrdner(t, h, name, backup.VanishFolder()); n != 0 {
				t.Errorf("%d mails moved in the backup", n)
			}
			b, err := os.ReadFile(backup.DeletedFileFor(dir, name))
			if err != nil || strings.Count(string(b), "\n") != 2 {
				t.Errorf("written down: %v\n%s", err, b)
			}
		})
	}
}

// What the owner has to answer first keeps the mails on the server, and the mailbox says so.
func TestQuestionHoldsBackTheDeletion(t *testing.T) {
	h, s, name := alteServer(t, accounts.BackupOnly)
	backupAnwenden(t, h, backupNeu(t, h, name)) // the rules sorted the backup: the first match asks
	setze(t, h, name, `{"serverMonths":36,"confirmDelete":true}`)
	k := kurzLauf(t, h, VonZeitplan)
	if text := k["message"].(string); !strings.Contains(text, "die Übersicht hat eine Frage zum Abgleich") || strings.Contains(text, "gelöscht") {
		t.Errorf("run: %v", k)
	}
	if n := s.Count(t, "INBOX"); n != 7 {
		t.Errorf("on the server: %d", n)
	}
	if c := clearOf(t, h); c.Waits != "preview" || c.Due {
		t.Errorf("clear: %+v", c)
	}
	// Answered, it goes on
	start(t, h, "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"move"}`, name))
	warteAuf(t, h, "/api/backup/job")
	if c := clearOf(t, h); c.Waits != "" || c.Last.N != 2 || s.Count(t, "INBOX") != 5 {
		t.Errorf("answered: %+v", c)
	}
	if a := answersOf(t, h); len(a) != 1 || a[0].Match == nil || a[0].Clear == nil || a[0].Clear.N != 2 { // the line in the place of the question
		t.Errorf("what became of the answer: %+v", a)
	}
	// „Dieses Postfach nie ganz abgleichen“ ends the period
	hol[map[string]any](t, h, "POST", "/api/backup/match/answer", fmt.Sprintf(`{"account":%q,"answer":"never"}`, name), 200)
	if clearOf(t, h) != nil {
		t.Error("never matched, but deleted")
	}
}

func TestDeletionErrorsInTheHistory(t *testing.T) {
	why := "die Verbindung brach ab"
	j := &backup.Job{}
	if err := json.Unmarshal([]byte(`{"accounts":[{"name":"a","clear":{"before":"2024-01-01","n":3,"error":"`+why+`"}},
		{"name":"b","match":{"error":"kaputt"},"clear":{"error":"Das Postfach ließ sich nicht ganz abgleichen: kaputt"}},
		{"name":"c","match":{"preview":{"moves":3}},"clear":{"error":"Zuerst fragt die Übersicht"}},{"name":"d"}]}`), j); err != nil {
		t.Fatal(err)
	}
	list, fehler := laufGeloescht(j)
	if len(list) != 1 || list[0] != (LaufGeloescht{"a", 3, "2024-01-01"}) {
		t.Errorf("deleted: %+v", list)
	}
	if len(fehler) != 1 || fehler[0].Account != "a" || fehler[0].Step != schrittLoeschen || !strings.HasSuffix(fehler[0].Text, why) {
		t.Errorf("errors: %+v", fehler)
	}
}
