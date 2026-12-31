package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/vault"
)

const (
	books = "Zur Buchhaltung"
	shop  = "Druckerei <post@druckerei.example>"
)

// between runs what notices new mails, as fast as a test wants it. No look comes by itself for an hour unless looks says how often.
func between(t *testing.T, h *Server, looks time.Duration) {
	t.Helper()
	if looks == 0 {
		looks = time.Hour
	}
	t.Cleanup(runBetween(h, looks, 20*time.Millisecond))
}

func runBetween(h *Server, looks, retry time.Duration) (stop func()) {
	h.s.between.pace = betweenPace{minutes: looks, tend: 20 * time.Millisecond, settle: 10 * time.Millisecond, busy: 10 * time.Millisecond, retry: retry}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.RunBetween(ctx)
		close(done)
	}()
	return func() {
		cancel()
		<-done
	}
}

// betweenServer: an account with a folder „Zur Buchhaltung“ and one mail in the inbox no rule is for, sorted by the schedule.
func betweenServer(t *testing.T, o imaptest.Options, schedule string) (h *Server, s *imaptest.Server, name string) {
	t.Helper()
	h, _ = backupServer(t)
	s = imaptest.Start(t, o)
	s.Create(t, books)
	s.Add(t, "INBOX", mailRaw(1, "Oma <oma@example.org>", "Wie geht es dir?"))
	name = konto(t, h, s.Port)
	zeitplanDatei(t, h, schedule)
	return h, s, name
}

// looks waits until every folder of the account that is there is looked at, as the settings are now.
func looks(t *testing.T, h *Server, name string, folders ...string) {
	t.Helper()
	warteBis(t, "looking at "+strings.Join(folders, ", "), func() (any, bool) {
		b := &h.s.between
		b.mu.Lock()
		defer b.mu.Unlock()
		x := b.on[name]
		if x == nil {
			return nil, false
		}
		st := x.Status()
		st.LookedAt = time.Time{}
		return st, slices.Equal(st.Folders, folders) && strings.HasSuffix(x.key, fmt.Sprintf("|%d", b.renewed[name])) && strings.HasPrefix(x.key, h.s.zeitplanLesen().between()+"|")
	})
}

func listens(t *testing.T, h *Server, s *imaptest.Server, name string) {
	t.Helper()
	warteBis(t, "listening", func() (any, bool) {
		_, idle, _ := s.Connections()
		return idle, idle == 1
	})
}

// drag moves the mails of a folder as a mail program does.
func drag(t *testing.T, s *imaptest.Server, from, to string) {
	t.Helper()
	ctx := context.Background()
	c, err := imapx.Dial(ctx, s.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.Select(ctx, from, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Client().Move(imap.UIDSet{{Start: 1, Stop: 0}}, to).Wait(); err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, s *imaptest.Server, folder string, n int) {
	t.Helper()
	warteBis(t, fmt.Sprintf("%d mails in %s", n, folder), func() (any, bool) {
		is := s.Count(t, folder)
		return is, is == n
	})
}

// target is the folder the rules of these tests move to. It is there already.
func target(t *testing.T, h *Server, s *imaptest.Server) string {
	t.Helper()
	path := strings.ReplaceAll(rulesName(t, h, "lesen"), " / ", "/")
	s.Create(t, path)
	return path
}

func ruleHere(t *testing.T, h *Server) {
	t.Helper()
	regelAnlegen(t, h, fmt.Sprintf(`{"folder":"lesen","in":%q,"conditions":[]}`, books))
}

// „Sofort“: a rule for a folder is saved while Mail-Tools runs, a mail is dragged there from the inbox, and it moves on without a click. It stands in the lists
// and can be undone, after which it stays until the next whole run.
func TestBetweenAtOnce(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24}`)
	between(t, h, 0)
	looks(t, h, name, "INBOX")
	s.Add(t, books, mailRaw(2, shop, "Lag schon da"))
	to := target(t, h, s)
	ruleHere(t, h)
	looks(t, h, name, "INBOX", books)
	listens(t, h, s, name)
	if z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); z.Between != betweenNow || len(z.Notes) != 0 {
		t.Errorf("the setting: %+v", z)
	}

	drag(t, s, "INBOX", books)
	holds(t, s, to, 1)
	if n := s.Count(t, books); n != 1 {
		t.Errorf("%d mails in the folder; the one that lay there before the rule was to stay", n)
	}
	var run laufEintrag
	warteBis(t, "the run in the list", func() (any, bool) {
		l := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200)
		if len(l.Runs) == 1 {
			run = l.Runs[0]
		}
		return l, len(l.Runs) == 1
	})
	if run.Trigger != vonZwischendurch || run.Moved != 1 || run.Accounts[0].Account != name {
		t.Errorf("the run: %+v", run)
	}
	if z := h.s.zeitplanLesen(); z.LastRun != nil {
		t.Errorf("it counts as a run of the schedule: %+v", z.LastRun)
	}

	zurueck(t, h, name, run.Accounts[0].RunID)
	if s.Count(t, books) != 2 {
		t.Fatalf("undone, %d mails in the folder", s.Count(t, books))
	}
	s.Add(t, books, mailRaw(3, shop, "Neue Rechnung"))
	s.Add(t, "INBOX", mailRaw(4, "Oma <oma@example.org>", "Noch etwas")) // whatever happens there, all folders are looked at
	holds(t, s, to, 1)
	if s.Count(t, books) != 2 {
		t.Errorf("%d mails in the folder; the one whose run was undone was to stay", s.Count(t, books))
	}
}

// A mail for a rule of the default folder does not wait either.
func TestBetweenInbox(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24,"between":"now"}`)
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"druckerei.example"}]}`)
	to := target(t, h, s)
	s.Add(t, "INBOX", mailRaw(2, shop, "Lag schon da"))
	between(t, h, 0)
	looks(t, h, name, "INBOX")
	listens(t, h, s, name)
	s.Add(t, "INBOX", mailRaw(3, shop, "Neue Rechnung"))
	holds(t, s, to, 1)
	if n := s.Count(t, "INBOX"); n != 2 {
		t.Errorf("%d mails in the inbox; only the new one was to move", n)
	}
}

// „alle paar Minuten“ holds no connection, „gar nicht“ leaves the mail there, and a change counts at once.
func TestBetweenSettings(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24}`)
	between(t, h, 50*time.Millisecond)
	set := func(how string) {
		t.Helper()
		if z := hol[zeitplanAusgabe](t, h, "PUT", "/api/zeitplan", fmt.Sprintf(`{"between":%q}`, how), 200); z.Between != how || z.IntervalHours != 24 {
			t.Errorf("%s: %+v", how, z)
		}
	}
	off := func() {
		t.Helper()
		warteBis(t, "nobody looks", func() (any, bool) {
			h.s.between.mu.Lock()
			n := len(h.s.between.on)
			h.s.between.mu.Unlock()
			open, _, _ := s.Connections()
			return []int{n, open}, n == 0 && open == 0
		})
	}
	set(betweenMinutes)
	looks(t, h, name, "INBOX")
	to := target(t, h, s)
	ruleHere(t, h)
	looks(t, h, name, "INBOX", books)
	s.Add(t, books, mailRaw(2, shop, "Rechnung 1"))
	holds(t, s, to, 1)
	if slices.ContainsFunc(s.Commands(), func(c string) bool { return strings.HasPrefix(c, "IDLE") }) {
		t.Error("it listens")
	}

	set(betweenNever)
	off()
	s.Add(t, books, mailRaw(3, shop, "Rechnung 2"))
	if k := kurzLauf(t, h, VonZeitplan); k["status"] != "done" || k["moved"] != 1.0 {
		t.Errorf("the whole run: %v", k)
	}
	holds(t, s, to, 2)

	set(betweenNow)
	looks(t, h, name, "INBOX", books)
	listens(t, h, s, name)
	drag(t, s, "INBOX", books)
	holds(t, s, to, 3)

	hol[zeitplanAusgabe](t, h, "PUT", "/api/zeitplan", `{"intervalHours":0}`, 200)
	off()
	if w := do(h, "PUT", "/api/zeitplan", `{"between":"soon"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"between"`) {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
}

// Another program moves the mail back each time: after a few times it stays, so that the two do not go on for ever.
func TestBetweenBackAndForth(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24,"between":"minutes"}`)
	between(t, h, 50*time.Millisecond)
	looks(t, h, name, "INBOX")
	to := target(t, h, s)
	ruleHere(t, h)
	looks(t, h, name, "INBOX", books)
	s.Add(t, books, mailRaw(2, shop, "Rechnung"))
	for range betweenOften - 1 {
		holds(t, s, to, 1)
		drag(t, s, to, books)
	}
	holds(t, s, to, 1)
	drag(t, s, to, books)
	s.Add(t, books, mailRaw(3, shop, "Noch eine"))
	holds(t, s, to, 1)
	if n := s.Count(t, books); n != 1 {
		t.Errorf("%d mails in the folder, want the one that comes back each time", n)
	}
}

// A server without IDLE: „Sofort“ looks every few minutes, and the page says so.
func TestBetweenNoIdle(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{NoIdle: true}, `{"intervalHours":24}`)
	between(t, h, 50*time.Millisecond)
	looks(t, h, name, "INBOX")
	to := target(t, h, s)
	ruleHere(t, h)
	looks(t, h, name, "INBOX", books)
	s.Add(t, books, mailRaw(2, shop, "Rechnung"))
	holds(t, s, to, 1)
	if z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); len(z.Notes) != 1 || !strings.Contains(z.Notes[0], "alle paar Minuten") {
		t.Errorf("notes: %q", z.Notes)
	}
}

// The server lets only one connection be open: the one that listens makes room for the run, and from then on it only looks.
func TestBetweenOneConnection(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{MaxConns: 1}, `{"intervalHours":24}`)
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"druckerei.example"}]}`)
	to := target(t, h, s)
	between(t, h, 300*time.Millisecond)
	looks(t, h, name, "INBOX")
	listens(t, h, s, name)
	s.Add(t, "INBOX", mailRaw(2, shop, "Rechnung 1"))
	holds(t, s, to, 1)
	s.Add(t, "INBOX", mailRaw(3, shop, "Rechnung 2"))
	holds(t, s, to, 2)
	warteBis(t, "the note", func() (any, bool) {
		z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200)
		return z.Notes, len(z.Notes) == 1 && strings.Contains(z.Notes[0], "Verbindungen")
	})
}

// What came in while Mail-Tools was closed is sorted once it runs again.
func TestBetweenAfterRestart(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24,"between":"minutes"}`)
	to := target(t, h, s)
	ruleHere(t, h)
	run := func(want func()) {
		h.s.between.init()
		h.s.between.done, h.s.between.loaded = nil, false
		defer runBetween(h, 50*time.Millisecond, 20*time.Millisecond)()
		want()
	}
	run(func() { looks(t, h, name, "INBOX", books) })
	s.Add(t, books, mailRaw(2, shop, "Rechnung"))
	run(func() { holds(t, s, to, 1) })
}

// The backup follows, and the search finds the mail in its new folder.
func TestBetweenBackup(t *testing.T) {
	h, _, s, name := gesichert(t)
	zeitplanDatei(t, h, `{"intervalHours":24}`)
	s.Create(t, books)
	between(t, h, 0)
	looks(t, h, name, "INBOX")
	to := target(t, h, s)
	ruleHere(t, h)
	looks(t, h, name, "INBOX", books)
	listens(t, h, s, name)
	drag(t, s, "INBOX", books)
	holds(t, s, to, 4)
	findet(t, h, to)
}

// A new mail is saved before it moves, and the search finds it in its folder. What the owner sent is saved too.
func TestBetweenSaves(t *testing.T) {
	h, _, s, name := gesichert(t)
	s.CreateMarked(t, "Sent", imap.MailboxAttrSent)
	zeitplanDatei(t, h, `{"intervalHours":24}`)
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"druckerei.example"}]}`)
	to := target(t, h, s)
	between(t, h, 50*time.Millisecond)
	looks(t, h, name, "INBOX", "Sent")
	listens(t, h, s, name)
	found := func(subject, folder string) {
		t.Helper()
		warteBis(t, subject+" in "+folder, func() (any, bool) {
			got := treffer(t, h, subject)
			return got, slices.Equal(got, []string{folder})
		})
	}
	s.Add(t, "INBOX", mailRaw(20, shop, "Kalenderdruck"))
	holds(t, s, to, 1)
	found("Kalenderdruck", to)
	warteBis(t, "the search is not busy with it any more", func() (any, bool) { b := h.s.comesIn(); return b, !b })
	h.s.mu.Lock()
	if h.s.index.between == "" || h.s.index.between != h.s.index.auto {
		t.Errorf("the index update does not count as one for a mail that came in: %+v", h.s.index)
	}
	h.s.mu.Unlock()
	var in *cameIn
	warteBis(t, "the mail at its account", func() (any, bool) {
		in = holeUebersicht(t, h).States[0].CameIn
		return in, in != nil
	})
	if in.Saved != 1 || in.Moved != 1 {
		t.Errorf("came in: %+v", in)
	}
	s.Add(t, "Sent", mailRaw(21, "Ich <"+imaptest.User+">", "Zusage"))
	found("Zusage", "Sent")
	if z := h.s.zeitplanLesen(); z.LastRun != nil {
		t.Errorf("it counts as a run of the schedule: %+v", z.LastRun)
	}
}

// Where nothing is sorted new mails are saved at once as well, and stay where they are.
func TestBetweenBackupOnly(t *testing.T) {
	for _, m := range []accounts.Method{accounts.BackupOnly, accounts.SortBackup} {
		t.Run(string(m), func(t *testing.T) {
			h, _, s, name := gesichert(t)
			methode(t, h, name, m)
			regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"druckerei.example"}]}`)
			folder := "INBOX"
			if m == accounts.SortBackup {
				folder = strings.ReplaceAll(rulesName(t, h, "lesen"), " / ", "/")
			}
			zeitplanDatei(t, h, `{"intervalHours":24}`)
			between(t, h, 0)
			looks(t, h, name, "INBOX")
			listens(t, h, s, name)
			s.Add(t, "INBOX", mailRaw(20, shop, "Kalenderdruck"))
			warteBis(t, "the search", func() (any, bool) {
				got := treffer(t, h, "Kalenderdruck")
				return got, slices.Equal(got, []string{folder})
			})
			if n := s.Count(t, "INBOX"); n != 5 {
				t.Errorf("%d mails in the inbox", n)
			}
		})
	}
}

// A mail that cannot be saved does not move, until it can.
func TestBetweenNotSaved(t *testing.T) {
	h, data, s, name := gesichert(t)
	zeitplanDatei(t, h, `{"intervalHours":24}`)
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"druckerei.example"}]}`)
	to := target(t, h, s)
	index := backup.IndexFileFor(data, name)
	if err := errors.Join(os.Rename(index, index+".away"), os.Mkdir(index, 0o755)); err != nil {
		t.Fatal(err)
	}
	between(t, h, 0)
	looks(t, h, name, "INBOX")
	listens(t, h, s, name)
	s.Add(t, "INBOX", mailRaw(20, shop, "Kalenderdruck"))
	warteBis(t, "the note", func() (any, bool) {
		z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200)
		return z.Notes, len(z.Notes) == 1
	})
	if n := s.Count(t, to); n != 0 {
		t.Errorf("%d mails moved without being saved", n)
	}
	warteBis(t, "the backup whole again", func() (any, bool) {
		err := errors.Join(os.Remove(index), os.Rename(index+".away", index))
		return err, err == nil
	})
	holds(t, s, to, 1)
}

// An earlier version could look every hour, and only sorted then.
func TestBetweenHourly(t *testing.T) {
	h, _, _ := betweenServer(t, imaptest.Options{}, `{"intervalHours":24,"between":"hourly"}`)
	if z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); z.IntervalHours != 1 || z.Between != betweenNever {
		t.Errorf("%+v", z.Zeitplan)
	}
}

// A schedule of an earlier version with a whole run every few hours beside the new mails: at the start it becomes the one choice there is now. Hours alone stay.
func TestBetweenOnceADay(t *testing.T) {
	h, _ := backupServer(t)
	for file, want := range map[string]int{
		`{"intervalHours":2}`:                     24,
		`{"intervalHours":6,"between":"minutes"}`: 24,
		`{"intervalHours":2,"between":"never"}`:   2,
		`{"intervalHours":24,"between":"hourly"}`: 1,
		`{"intervalHours":0}`:                     0,
	} {
		zeitplanDatei(t, h, file)
		h.s.onceADay()
		if z := h.s.zeitplanLesen(); z.IntervalHours != want {
			t.Errorf("%s: %+v", file, z)
		}
	}
}

// Two accounts begin at the same time with a vault whose master password is known but not used yet: neither takes the other's reading for a locked vault.
func TestBetweenTwoAccounts(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24}`)
	other := imaptest.Start(t, imaptest.Options{User: "zwei@beispiel.de"})
	k := hol[map[string]map[string]any](t, h, "POST", "/api/konten", fmt.Sprintf(`{"user":"zwei@beispiel.de","host":"127.0.0.1","port":%d,"method":"sort-server","password":%q}`, other.Port, imaptest.Password), 200)
	h.s.Vault = &vault.Vault{File: h.s.Vault.File, Prompt: h.s.Vault.Prompt}
	t.Cleanup(runBetween(h, time.Hour, time.Hour)) // an error would stay
	looks(t, h, name, "INBOX")
	looks(t, h, k["account"]["name"].(string), "INBOX")
	listens(t, h, s, name)
	listens(t, h, other, name)
}

// The vault is locked: nobody looks and nobody is asked, until something else has opened it.
func TestBetweenLocked(t *testing.T) {
	h, s, name := betweenServer(t, imaptest.Options{}, `{"intervalHours":24}`)
	t.Setenv("MAIL_SORTER_MASTER", "")
	asked := 0
	h.s.Vault = &vault.Vault{File: h.s.Vault.File, Prompt: func(string) (string, error) { asked++; return "geheim-123", nil }}
	between(t, h, 0)
	warteBis(t, "the note", func() (any, bool) {
		z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200)
		return z.Notes, len(z.Notes) == 1 && strings.Contains(z.Notes[0], "Tresor")
	})
	if open, _, peak := s.Connections(); open+peak > 0 || asked > 0 {
		t.Errorf("%d connections, asked %d times", peak, asked)
	}
	if _, _, err := h.s.Vault.Get(name); err != nil {
		t.Fatal(err)
	}
	looks(t, h, name, "INBOX")
	if z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); len(z.Notes) != 0 || asked != 1 {
		t.Errorf("open: %q, asked %d times", z.Notes, asked)
	}
}
