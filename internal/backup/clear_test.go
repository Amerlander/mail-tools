package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The deletion period (clear.go): what is old and provably in the backup goes from the server, and every doubt keeps it there.

const (
	clearBefore = "2026-01-01"
	oldDate     = "Tue, 2 Jan 2018 10:00:00 +0100"
)

func oldMail(id string) string { return rawMail(id, "Bernd <b@b.example>", "Mail "+id, oldDate) }

// newClearEnv: an account that is matched, with „neu@x“ and these old mails in its inbox, all backed up.
func newClearEnv(t *testing.T, o imaptest.Options, ids ...string) *restoreEnv {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, o), dir: t.TempDir(), state: t.TempDir()}
	e.srv.Dated = true
	e.srv.Add(t, "INBOX", mailOf("neu@x"))
	for _, id := range ids {
		e.srv.Add(t, "INBOX", oldMail(id))
	}
	e.follows(0)
	return e
}

// cleared runs the full match with the period and says what it did. The run itself is always in order.
func (e *restoreEnv) cleared() Cleared {
	e.Helper()
	r := e.clears(context.Background(), clearBefore)
	if r.Status != "ok" || r.Clear == nil {
		e.Fatalf("%s %s %+v", r.Status, strOr(r.Error), r.Clear)
	}
	return *r.Clear
}

func (e *restoreEnv) clearsTo(n int, kept ClearKept) {
	e.Helper()
	if got, want := e.cleared(), (Cleared{Before: clearBefore, N: n, Kept: kept}); got != want {
		e.Errorf("cleared %+v\nwant    %+v", got, want)
	}
}

// emlOf: the file of a mail in the backup
func (e *restoreEnv) emlOf(id string) string {
	e.Helper()
	x := NewIndex(IndexFileFor(e.dir, restoreAccount), e.root())
	must(x.Load())
	en, ok := x.Get(id)
	if !ok {
		e.Fatal(id, "is not in the backup")
	}
	return firstEml(x.Abs(en))
}

// onServer runs a command in a folder, as another mail program would.
func (e *restoreEnv) onServer(folder string, fn func(*imapclient.Client) error) {
	e.Helper()
	c := e.client()
	defer c.Logout()
	must(c.Select(context.Background(), folder, false))
	if err := c.Do(context.Background(), false, fn); err != nil {
		e.Fatal(err)
	}
}

func (e *restoreEnv) mark(folder string, uid uint32, flag imap.Flag) {
	e.Helper()
	e.onServer(folder, func(c *imapclient.Client) error {
		return c.Store(uidSet([]uint32{uid}), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{flag}}, nil).Close()
	})
}

// Whatever the method: the old mails go, each with its line, the backup keeps them where they are, and no later match takes them for vanished.
func TestClear(t *testing.T) {
	for _, m := range []accounts.Method{accounts.BackupOnly, accounts.SortServer, accounts.SortBackup} {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{}), dir: t.TempDir(), state: t.TempDir(), method: m, sorted: m == accounts.SortServer}
			e.srv.Dated = true
			e.srv.Create(t, "Archiv")
			e.srv.Create(t, "Papierkorb")
			e.srv.Add(t, "INBOX", mailOf("neu@x"))
			e.srv.Add(t, "INBOX", oldMail("a@x"))
			e.srv.Add(t, "Archiv", oldMail("b@x"))
			e.srv.Add(t, "Archiv", "From: c@c.example\r\nSubject: Ohne Kennung\r\nDate: "+oldDate+"\r\n\r\nHallo\r\n")
			e.srv.Add(t, "Papierkorb", oldMail("weg@x"))
			// It says to be old, but arrived today. And one without a date
			e.srv.AddAt(t, "INBOX", oldMail("falsch@x"), time.Now())
			e.srv.AddAt(t, "INBOX", "Message-ID: <ohne@x>\r\nFrom: c@c.example\r\nSubject: Ohne Datum\r\n\r\nHallo\r\n", time.Date(2018, 1, 2, 0, 0, 0, 0, time.UTC))
			e.follows(0)
			before := tree(t, e.root())

			e.clearsTo(4, ClearKept{})
			eq(t, e.srv.Count(t, "INBOX"), 3)
			eq(t, e.srv.Count(t, "Archiv")+e.srv.Count(t, "Papierkorb"), 0)
			sameTree(t, "the backup", tree(t, e.root()), before)
			g := must(readGone(DeletedFileFor(e.dir, restoreAccount)))
			if len(g) != 4 || g["a@x"].Folder != "INBOX" || g["b@x"].Folder != "Archiv" || g["weg@x"].Folder != "Papierkorb" {
				t.Errorf("%+v", g)
			}
			st := e.stand().Clear
			if st.Months != 12 || st.N != 4 || st.Before != clearBefore || st.At == "" || st.TriedAt != "" {
				t.Errorf("%+v", st)
			}

			if Matches(e.account()) {
				e.matches(MatchResult{})
			}
			e.clearsTo(0, ClearKept{})
			sameTree(t, "the backup, matched again", tree(t, e.root()), before)
		})
	}
}

// Each of these mails stays, and the others go.
func TestClearKeepsWhatIsInDoubt(t *testing.T) {
	const id = "zweifel@x"
	for name, c := range map[string]struct {
		do   func(e *restoreEnv)
		kept ClearKept
	}{
		"with a star": {func(e *restoreEnv) { e.mark("INBOX", 3, imap.FlagFlagged) }, ClearKept{Starred: 1}},
		"damaged in the backup": {func(e *restoreEnv) {
			f := e.emlOf(id)
			write(e.T, f, strings.Replace(read(e.T, f), "Hallo", "Hallp", 1))
		}, ClearKept{Unproven: 1}},
		"nothing recorded to compare with": {func(e *restoreEnv) {
			var rest []string
			file := StatesFileFor(e.dir, restoreAccount)
			for line := range strings.Lines(read(e.T, file)) {
				if !strings.Contains(line, id) {
					rest = append(rest, line)
				}
			}
			write(e.T, file, strings.Join(rest, ""))
		}, ClearKept{Unproven: 1}},
		"another mail under the same Message-ID": {func(e *restoreEnv) {
			e.deleteOnServer("INBOX", id)
			e.srv.Add(e.T, "INBOX", strings.ReplaceAll(oldMail(id), "Welt", "Mond"))
		}, ClearKept{Other: 1}},
		"the same one with another date": {func(e *restoreEnv) {
			e.deleteOnServer("INBOX", id)
			e.srv.Add(e.T, "INBOX", rawMail(id, "Bernd <b@b.example>", "Mail "+id, "Wed, 3 Jan 2018 10:00:00 +0100"))
		}, ClearKept{Other: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newClearEnv(t, imaptest.Options{}, "a@x", id, "b@x")
			c.do(e)
			e.clearsTo(2, c.kept)
			eq(t, e.srv.Count(t, "INBOX"), 2)
			if got := must(readGone(DeletedFileFor(e.dir, restoreAccount))); got.gone(id) || !got.gone("a@x") || !got.gone("b@x") {
				t.Errorf("%+v", got)
			}
			eq(t, e.stand().Clear.Kept, c.kept)
		})
	}
}

// A file that is gone in the backup: the match before the deletion loads the mail anew. Were it gone only after that, the mail stays.
func TestClearWithoutTheFile(t *testing.T) {
	e := newClearEnv(t, imaptest.Options{}, "a@x", "b@x")
	os.RemoveAll(filepath.Dir(e.emlOf("a@x")))
	e.clearsTo(2, ClearKept{})
	if e.emlOf("a@x") == "" {
		t.Error("not saved again")
	}

	e = newClearEnv(t, imaptest.Options{}, "a@x", "b@x")
	os.RemoveAll(filepath.Dir(e.emlOf("a@x")))
	e.months, e.now = 12, func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local) }
	c := e.service().clear(context.Background(), e.dir, e.account(), AccountOptions{Password: imaptest.Password})
	if c.N != 1 || c.Kept != (ClearKept{Unproven: 1}) || e.srv.Count(t, "INBOX") != 2 {
		t.Errorf("%+v", c)
	}
}

// Some servers write the source of a mail anew at every fetch. What a reader sees is the same.
func TestClearOfARewrittenMail(t *testing.T) {
	e := newClearEnv(t, imaptest.Options{}, "a@x")
	e.deleteOnServer("INBOX", "a@x")
	e.srv.Add(t, "INBOX", "Received: from anders.example; "+oldDate+"\r\n"+oldMail("a@x"))
	e.clearsTo(1, ClearKept{})
}

// The server is asked once more right before the deletion. The first look at the folder is over then: whatever happens in between counts.
func TestClearLooksAgainRightBefore(t *testing.T) {
	var opened func()
	var e *restoreEnv
	// writing: once the folder is opened for the deletion itself, which is the last time
	during := func(do func()) {
		n := 0
		opened = func() {
			if n++; n == 4 { // sync, match, looking for old mails, deleting
				opened = nil
				do()
			}
		}
	}
	o := imaptest.Options{OnSelect: func(name string) error {
		if fn := opened; name == "INBOX" && fn != nil {
			fn()
		}
		return nil
	}}
	start := func() {
		opened = nil
		e = newClearEnv(t, o, "a@x", "b@x")
		e.srv.Create(t, "Ablage")
		e.follows(0)
	}
	start()
	during(func() { e.mark("INBOX", 2, imap.FlagFlagged) })
	e.clearsTo(1, ClearKept{Starred: 1})

	start()
	during(func() { e.byHand("INBOX", "Ablage", "a@x") })
	e.clearsTo(1, ClearKept{})
	eq(t, e.srv.Count(t, "Ablage"), 1)

	// The owner switches it off, or takes a longer period
	for _, months := range []int{0, 24} {
		start()
		during(func() { e.months = months })
		if c := e.cleared(); c.N != 0 || !strings.Contains(c.Error, "geändert") {
			t.Errorf("%d months: %+v", months, c)
		}
		eq(t, e.srv.Count(t, "INBOX"), 3)
	}

	// Cancelled: nothing more happens, and the next sync goes on, but not on the same day
	start()
	ctx, cancel := context.WithCancel(context.Background())
	during(cancel)
	r := e.clears(ctx, clearBefore)
	st := e.stand()
	e.months = 12
	if r.Status != "abgebrochen" || r.Clear.N != 0 || e.srv.Count(t, "INBOX") != 3 || st.Clear.TriedAt == "" || st.Clear.Error != "" ||
		st.clearDue(e.account(), time.Now()) || !st.clearDue(e.account(), time.Now().Add(25*time.Hour)) {
		t.Errorf("%s %+v %+v", r.Status, r.Clear, st.Clear)
	}
	e.months = 0
	e.clearsTo(2, ClearKept{})
}

// The connection breaks between the line and the deletion. Every mail that is gone has its line, one that is still there loses it, and the next time goes on.
func TestClearBreaksOff(t *testing.T) {
	refuse := true
	e := newClearEnv(t, imaptest.Options{OnExpunge: func() error {
		if refuse {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "gerade nicht"}
		}
		return nil
	}}, "a@x", "b@x")
	if c := e.cleared(); c.N != 0 || !strings.Contains(c.Error, "gerade nicht") {
		t.Errorf("%+v", c)
	}
	file := DeletedFileFor(e.dir, restoreAccount)
	eq(t, e.notes(file), "a@x: INBOX, b@x: INBOX")
	if st := e.stand().Clear; st.Error == "" || st.Months != 0 || st.At != "" {
		t.Errorf("%+v", st)
	}
	e.matches(MatchResult{})
	eq(t, e.notes(file), "")
	refuse = false
	e.clearsTo(2, ClearKept{})
	eq(t, e.notes(file), "a@x: INBOX, b@x: INBOX")
	if st := e.stand().Clear; st.Error != "" || st.Months != 12 {
		t.Errorf("%+v", st)
	}
	e.matches(MatchResult{})
}

// A server that can only delete everything that is marked: not if somebody else has marked something.
func TestClearWithoutUIDPlus(t *testing.T) {
	e := newClearEnv(t, imaptest.Options{NoUIDPlus: true}, "a@x")
	e.mark("INBOX", 1, imap.FlagDeleted)
	if c := e.cleared(); c.N != 0 || !strings.Contains(c.Error, "schon andere Mails") {
		t.Errorf("%+v", c)
	}
	eq(t, e.srv.Count(t, "INBOX"), 2)
	e.onServer("INBOX", func(c *imapclient.Client) error {
		return c.Store(uidSet([]uint32{1}), &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
	})
	e.clearsTo(1, ClearKept{})
}

// Folders that only show what lies in others are left alone.
func TestClearSparesViews(t *testing.T) {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{}), dir: t.TempDir(), state: t.TempDir()}
	e.srv.Dated = true
	e.srv.CreateMarked(t, "Alle", imap.MailboxAttrAll)
	e.srv.Add(t, "Alle", oldMail("a@x"))
	e.follows(0)
	e.clearsTo(0, ClearKept{})
	eq(t, e.srv.Count(t, "Alle"), 1)
}

// The connection can delete only where there is a period, and never at Gmail.
func TestClearAccess(t *testing.T) {
	e := newClearEnv(t, imaptest.Options{}, "a@x")
	var asked []imapx.Access
	run := func(k accounts.Account) *Cleared {
		s := e.service()
		dial := s.c.Dial
		s.c.Dial = func(ctx context.Context, i accounts.Imap, pw string, access imapx.Access) (*imapx.Conn, error) {
			asked = append(asked, access)
			return dial(ctx, i, pw, access)
		}
		return s.BackupAccount(context.Background(), k, AccountOptions{Mode: "voll", Password: imaptest.Password}).Clear
	}
	if c := run(e.account()); c != nil || len(asked) != 1 || asked[0] != 0 {
		t.Errorf("without a period: %+v %v", c, asked)
	}
	e.months = 60
	asked = nil
	if c := run(e.account()); c == nil || c.N != 1 || len(asked) != 2 || asked[0] != 0 || asked[1] != imapx.Delete {
		t.Errorf("with a period: %+v %v", c, asked)
	}
	k := e.account()
	k.Imap.Host = "imap.gmail.com"
	if clears(k) || MayClear(k) || (MatchState{}).clearDue(k, time.Now()) {
		t.Error("Gmail")
	}
	k = e.account()
	k.Paused, k.Backup.Enabled = true, false
	if clears(k) {
		t.Error("paused")
	}
}

// When a period has its turn beside the full match.
func TestClearDue(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	ago := func(d time.Duration) string { return iso(now.Add(-d)) }
	const h, day = time.Hour, 24 * time.Hour
	k := func(m accounts.Method, months int) accounts.Account {
		return accounts.Account{Method: m, Imap: accounts.Imap{Host: "imap.x.example"}, Backup: accounts.Backup{Enabled: true, Match: accounts.MatchMonth, ServerMonths: months}}
	}
	only, filed := k(accounts.BackupOnly, 24), k(accounts.SortBackup, 24)
	for name, c := range map[string]struct {
		k    accounts.Account
		m    MatchState
		want bool
	}{
		"no period":                      {k(accounts.BackupOnly, 0), MatchState{}, false},
		"new":                            {only, MatchState{MatchedAt: ago(h)}, true},
		"done":                           {only, MatchState{Clear: ClearState{Months: 24, At: ago(40 * day)}}, false}, // with the match
		"shorter than the last":          {only, MatchState{Clear: ClearState{Months: 36, At: ago(h)}}, true},
		"longer than the last":           {only, MatchState{Clear: ClearState{Months: 12, At: ago(h)}}, false},
		"broke off just now":             {only, MatchState{Clear: ClearState{TriedAt: ago(h)}}, false},
		"broke off yesterday":            {only, MatchState{Clear: ClearState{Months: 24, TriedAt: ago(25 * h)}}, true},
		"the match failed just now":      {only, MatchState{TriedAt: ago(h)}, false},
		"the overview asks":              {only, MatchState{Preview: &MatchPreview{}}, false},
		"too many mails are gone":        {only, MatchState{Missing: &MatchMissing{}}, false},
		"no match, a week ago":           {filed, MatchState{Clear: ClearState{Months: 24, At: ago(7 * day)}}, true},
		"no match, less than a week ago": {filed, MatchState{Clear: ClearState{Months: 24, At: ago(5 * day)}}, false},
	} {
		if got := c.m.clearDue(c.k, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The number for the question, from the server and without changing anything there. And the question again after another period was chosen.
func TestCountOld(t *testing.T) {
	e := newClearEnv(t, imaptest.Options{}, "a@x", "stern@x", "zurueck@x", "b@x")
	e.srv.Add(t, "INBOX", rawMail("mittel@x", "b@b.example", "Mittel", "Thu, 2 Jan 2025 10:00:00 +0100"))
	e.mark("INBOX", 3, imap.FlagFlagged)
	write(t, RestoredFileFor(e.dir, restoreAccount), `{"key":"zurueck@x"}`+"\n")
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	conn := must(e.dial(context.Background(), 0))
	defer conn.Logout()
	before := e.srv.Mails(t, "INBOX")
	for months, want := range map[int]OldMails{12: {Before: "2025-11-20", N: 3, Starred: 1, Restored: 1}, 36: {Before: "2023-11-20", N: 2, Starred: 1, Restored: 1}} {
		if got := must(CountOld(context.Background(), conn, e.dir, e.account(), months, now)); got != want {
			t.Errorf("%d months: %+v", months, got)
		}
	}
	eq(t, len(e.srv.Mails(t, "INBOX")), len(before))

	e.clearsTo(3, ClearKept{Starred: 1, Restored: 1}) // the limit is another day here
	e.months = 12
	if e.stand().clearDue(e.account(), time.Now()) {
		t.Error("done, but due")
	}
	if err := NewPeriod(e.dir, e.account()); err != nil {
		t.Fatal(err)
	}
	if st := e.stand(); !st.clearDue(e.account(), time.Now()) || st.MatchedAt == "" {
		t.Errorf("a new period: %+v", st)
	}
}
