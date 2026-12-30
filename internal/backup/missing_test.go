package backup

// Restoring only what is missing on the server, against the IMAP server in memory (newRestoreEnv: the three mails of
// „Rechnungen“ are backed up and gone from the server).

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx/imaptest"
)

var (
	rawR1    = rawMail("r1@x", "Bernd <b@b.de>", "Rechnung 1", "Tue, 2 Jan 2018 10:00:00 +0100")
	rawR2    = rawMail("r2@x", "Bernd <b@b.de>", "Rechnung 2", "Wed, 1 Jan 2020 10:00:00 +0100")
	rawNoID  = "From: c@c.de\r\nSubject: Rechnung 3\r\nDate: Thu, 4 Mar 2021 08:00:00 +0100\r\n\r\nohne Kennung\nzweite Zeile\r\n"
	otherNoI = "From: c@c.de\r\nSubject: Rechnung 3\r\nDate: Thu, 4 Mar 2021 08:00:00 +0100\r\n\r\nohne Kennung\nandere Zeile\r\n"
)

func (e *restoreEnv) check(ctx context.Context, onProgress func(CheckProgress)) (*RestorePlan, RestoreCheck, error) {
	return PlanRestoreMissing(ctx, CheckOptions{DataDir: e.dir, Plan: e.plan("Rechnungen"), Connect: e.connect, OnProgress: onProgress})
}

func (e *restoreEnv) mustCheck() (*RestorePlan, RestoreCheck) {
	e.Helper()
	p, c, err := e.check(context.Background(), nil)
	if err != nil {
		e.Fatal(err)
	}
	return p, c
}

func subjects(p *RestorePlan) string {
	var s []string
	for _, x := range p.Examples {
		s = append(s, x.Subject)
	}
	return strings.Join(s, ", ")
}

func TestRestoreMissing(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	e.srv.Create(t, "Steuer")
	e.srv.Create(t, "Papierkorb")
	e.srv.Create(t, "Spam")
	e.srv.Create(t, "Spam/Werbung")
	e.srv.Add(t, "Steuer", rawNoID) // moved to another folder, without Message-ID
	e.srv.Add(t, "Papierkorb", rawR2)
	e.srv.Add(t, "Spam/Werbung", rawMail("fremd@x", "a@a.de", "Fremd", "Fri, 25 Dec 2026 10:00:00 +0100"))
	before := e.server()

	var last CheckProgress
	p, c, err := e.check(context.Background(), func(x CheckProgress) { last = x })
	if err != nil {
		t.Fatal(err)
	}
	e.same(before) // nothing has changed, not even „unread“
	eq(t, len(e.server()), len(before))
	eq(t, c, RestoreCheck{Missing: 2, Trashed: 1, Present: 1})
	eq(t, last.FoldersDone, last.Folders-1)
	eq(t, last.Done, last.Total)
	eq(t, subjects(p), "Rechnung 1, Rechnung 2")
	eq(t, fmt.Sprint(p.Account, " ", p.Source, " ", p.Target, " ", p.Bytes > 0), restoreAccount+" Rechnungen "+restoreFolder+" true")

	r, err := e.restore(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Restored, 2)
	if got := e.server()[restoreFolder]; !slices.Equal(got, restoredMails[:2]) {
		t.Fatal(got)
	}
	e.same(before)

	// what was restored counts as present
	p, c = e.mustCheck()
	eq(t, p == nil, true)
	eq(t, c, RestoreCheck{Present: 3})
}

func TestRestoreMissingSpam(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	e.srv.Create(t, "Spam")
	e.srv.Create(t, "Spam/Werbung")
	e.srv.Add(t, "Spam/Werbung", rawR1)
	e.srv.Add(t, "INBOX", otherNoI) // as long as the lost one, with the same head: another mail
	e.srv.Add(t, "INBOX", rawR2)
	p, c := e.mustCheck()
	eq(t, c, RestoreCheck{Missing: 2, Trashed: 1, Present: 1})
	eq(t, subjects(p), "Rechnung 1, Rechnung 3")
}

// After a cancelled run a second one gets only the rest.
func TestRestoreMissingAfterCancelled(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	before := e.server()
	p, c := e.mustCheck()
	eq(t, c, RestoreCheck{Missing: 3})
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := e.restore(ctx, p, func(r RestoreResult) {
		if r.Restored == 1 {
			cancel()
		}
	}); err != context.Canceled {
		t.Fatal(err)
	}
	p, c = e.mustCheck()
	eq(t, c, RestoreCheck{Missing: 2, Present: 1})
	r, err := e.restore(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Folder, restoreFolder+" 2")
	if got := e.server()[r.Folder]; !slices.Equal(got, restoredMails[1:]) {
		t.Fatal(got)
	}
	// The mail without Message-ID was sent with CRLF, so its key on the server is another one than in the backup
	p, c = e.mustCheck()
	eq(t, p == nil, true)
	eq(t, c, RestoreCheck{Present: 3})
	e.same(before)
}

// Half a result would call mails missing that are there: a check that cannot read everything ends with an error.
func TestRestoreMissingIncomplete(t *testing.T) {
	wantErr := func(e *restoreEnv, onProgress func(CheckProgress), text string) {
		e.Helper()
		p, c, err := e.check(context.Background(), onProgress)
		if err == nil || !strings.Contains(err.Error(), text) || p != nil || c != (RestoreCheck{}) {
			e.Errorf("%v %v %v, expected %q", p, c, err, text)
		}
	}
	t.Run("connection breaks off", func(t *testing.T) {
		e := newRestoreEnv(t, imaptest.Options{})
		e.proxy = e.srv.Proxy(t)
		wantErr(e, func(p CheckProgress) {
			if p.FoldersDone == 1 {
				e.proxy.Cut()
			}
		}, "Verbindung zum Server brach")
	})
	t.Run("folder cannot be opened", func(t *testing.T) {
		e := newRestoreEnv(t, imaptest.Options{})
		c := e.client()
		defer c.Logout()
		gone := false
		wantErr(e, func(CheckProgress) {
			if !gone {
				gone = true
				if err := c.Do(context.Background(), true, func(cl *imapclient.Client) error { return cl.Delete("Rechnungen/Alt").Wait() }); err != nil {
					t.Error(err)
				}
			}
		}, "beim Ordner „Rechnungen/Alt“ einen Fehler")
	})
	t.Run("server leaves out mails", func(t *testing.T) {
		e := newRestoreEnv(t, imaptest.Options{SearchLimit: 3})
		e.srv.Create(t, "Voll")
		for i := range 4 {
			e.srv.Add(t, "Voll", rawMail(fmt.Sprint("v", i, "@x"), "a@a.de", "Voll", "Fri, 25 Dec 2026 10:00:00 +0100"))
		}
		wantErr(e, nil, "beim Ordner „Voll“ nicht alle Mails")
	})
	t.Run("cancelled while the server is silent", func(t *testing.T) {
		e := newRestoreEnv(t, imaptest.Options{})
		e.proxy = e.srv.Proxy(t)
		ctx, cancel := context.WithCancel(context.Background())
		start := time.Now()
		_, _, err := e.check(ctx, func(CheckProgress) {
			e.proxy.Freeze()
			time.AfterFunc(50*time.Millisecond, cancel)
		})
		eq(t, err, context.Canceled)
		if d := time.Since(start); d > 5*time.Second {
			t.Error("cancelling took", d)
		}
	})
}

// More mails than fit into one request, with gaps in between.
func TestRestoreMissingManyMails(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	e.srv.Create(t, "Viele")
	for i := range checkBatch + 60 {
		raw := rawMail(fmt.Sprint("viele", i, "@x"), "a@a.de", "Viele", "Fri, 25 Dec 2026 10:00:00 +0100")
		if i%10 == 0 {
			raw = strings.Replace(raw, "Message-ID:", "X-ID:", 1)
		}
		e.srv.Add(t, "Viele", raw)
	}
	e.srv.Add(t, "Viele", rawR1)
	c := e.client()
	defer c.Logout()
	if _, err := c.DeleteByUID(context.Background(), "Viele", []uint32{2, 3, 500, checkBatch + 1}); err != nil {
		t.Fatal(err)
	}
	_, found := e.mustCheck()
	eq(t, found, RestoreCheck{Missing: 2, Present: 1})
}

func TestTrashAndSpam(t *testing.T) {
	list := []*imap.ListData{
		{Mailbox: "INBOX", Delim: '.'},
		{Mailbox: "INBOX.Weg damit", Delim: '.', Attrs: []imap.MailboxAttr{imap.MailboxAttrTrash}},
		{Mailbox: "INBOX.Weg damit.2025", Delim: '.'},
		{Mailbox: "INBOX.Weg damit doch nicht", Delim: '.'},
		{Mailbox: "Muell", Delim: '.', Attrs: []imap.MailboxAttr{`\junk`}},
		{Mailbox: "INBOX.Trash.Alt", Delim: '.'},
		{Mailbox: "Archiv.Papierkorb", Delim: '.'},
		{Mailbox: "Gelöschte Elemente", Delim: '.'},
		{Mailbox: "Junk E-Mail"},
		{Mailbox: "Wiederhergestellt 2026-12-26 14-30", Delim: '.'},
	}
	var got []string
	in := trashAndSpam(list)
	for _, l := range list {
		if in[l.Mailbox] {
			got = append(got, l.Mailbox)
		}
	}
	eq(t, strings.Join(got, "|"), "INBOX.Weg damit|INBOX.Weg damit.2025|Muell|INBOX.Trash.Alt|Archiv.Papierkorb|Gelöschte Elemente|Junk E-Mail")
}

// --- The whole account

func (e *restoreEnv) checkAccount(since string) *AccountCheck {
	e.Helper()
	c, err := CheckAccount(context.Background(), CheckOptions{DataDir: e.dir, Connect: e.connect}, restoreAccount, since)
	if err != nil {
		e.Fatal(err)
	}
	return c
}

func gaps(c *AccountCheck) string {
	var out []string
	for _, f := range c.Folders {
		s := fmt.Sprintf("%s %d/%d/%d", f.Folder, f.Missing, f.Trashed, f.Present)
		if f.Aside {
			s += " aside"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// newAccountEnv: gaps in „Rechnungen“ (3 mails, one of them in the trash by now) and „Rechnungen/Alt“ (1); in the backup there
// are also trash and spam, whose mails still lie where they were on the server.
func newAccountEnv(t *testing.T) *restoreEnv {
	e := newRestoreEnv(t, imaptest.Options{})
	for _, f := range []string{"Papierkorb", "Spam", "Spam/Werbung"} {
		e.srv.Create(t, f)
	}
	e.srv.Add(t, "Papierkorb", rawMail("weg1@x", "a@a.de", "Weg 1", "Thu, 24 Dec 2026 10:00:00 +0100"))
	e.srv.Add(t, "Papierkorb", rawMail("weg2@x", "a@a.de", "Weg 2", "Fri, 25 Dec 2020 10:00:00 +0100"))
	e.srv.Add(t, "Spam/Werbung", rawMail("werbung@x", "a@a.de", "Werbung", "Fri, 25 Dec 2026 10:00:00 +0100"))
	e.backup("")
	e.srv.Add(t, "Papierkorb", rawR2)
	c := e.client()
	defer c.Logout()
	if _, err := c.DeleteByUID(context.Background(), "Rechnungen/Alt", []uint32{1}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCheckAccount(t *testing.T) {
	e := newAccountEnv(t)
	before := e.server()
	c := e.checkAccount("")
	e.same(before)
	eq(t, len(e.server()), len(before))
	eq(t, gaps(c), "Rechnungen 3/1/0, Papierkorb 2/2/0 aside, Rechnungen/Alt 1/0/0, Spam/Werbung 1/1/0 aside")
	eq(t, c.Present, 1)

	p, err := c.PlanFolder(nil, e.dir, c.Folders[0], restoreNow)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, subjects(p), "Rechnung 1, Rechnung 2, Rechnung 3")
	eq(t, fmt.Sprint(p.Account, " ", p.Source, " ", p.Target), restoreAccount+" Rechnungen "+restoreFolder)
	r, err := e.restore(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Restored, 3)
	if got := e.server()[restoreFolder]; !slices.Equal(got, restoredMails) {
		t.Fatal(got)
	}
	e.same(before)
	eq(t, gaps(e.checkAccount("")), "Papierkorb 2/2/0 aside, Rechnungen/Alt 1/0/0, Spam/Werbung 1/1/0 aside")
}

// Exactly the mails that a deletion period with this limit takes off the server do not count as missing.
func TestCheckAccountSince(t *testing.T) {
	e := newAccountEnv(t)
	c := e.checkAccount("2020-01-01") // „Rechnung 2“ is of that day, 9 o'clock UTC
	eq(t, gaps(c), "Papierkorb 2/2/0 aside, Rechnungen 2/1/0, Spam/Werbung 1/1/0 aside")
	p, err := c.PlanFolder(nil, e.dir, c.Folders[1], restoreNow)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, subjects(p), "Rechnung 2, Rechnung 3")
	eq(t, gaps(e.checkAccount("2020-01-02")), "Papierkorb 2/2/0 aside, Rechnungen 1/0/0, Spam/Werbung 1/1/0 aside")
	eq(t, gaps(e.checkAccount("2030-01-01")), "")

	_, err = CheckAccount(context.Background(), CheckOptions{DataDir: e.dir, Connect: e.connect}, restoreAccount, "1.1.2020")
	eq(t, err != nil && strings.Contains(err.Error(), "Ungültiges Datum"), true)
	_, err = CheckAccount(context.Background(), CheckOptions{DataDir: e.dir, Connect: e.connect}, "leer", "")
	eq(t, err != nil && strings.Contains(err.Error(), "nichts gesichert"), true)
}

// What the deletion period took off the server is no gap. An earlier version left no line for each mail, only its limit.
func TestCheckAccountAfterDeletionPeriod(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	e.backup("2020-06-01")
	eq(t, e.srv.Count(t, "Rechnungen/Alt"), 0)
	eq(t, gaps(e.checkAccount("")), "Rechnungen 3/0/0")
	if err := os.Remove(DeletedFileFor(e.dir, restoreAccount)); err != nil {
		t.Fatal(err)
	}
	eq(t, gaps(e.checkAccount("")), "Rechnungen 3/0/0, Rechnungen/Alt 1/0/0")
	eq(t, gaps(e.checkAccount("2020-06-01")), "Rechnungen 1/0/0")
}

func TestOlderThan(t *testing.T) {
	limit := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for date, want := range map[string]bool{
		"Date: Tue, 31 Dec 2019 23:59:59 +0000\r\n": true,
		"Date: Wed, 1 Jan 2020 00:30:00 +0100\r\n":  true, // still the old year in UTC, as when deleting
		"Date: Wed, 1 Jan 2020 00:00:00 +0000\r\n":  false,
		"Date: irgendwann\r\n":                      false,
		"":                                          false,
	} {
		if got := olderThan([]byte("From: a@a.de\r\n"+date+"\r\nText"), limit); got != want {
			t.Errorf("%q: %v", date, got)
		}
	}
}

// Moved by re-sorting since the check: no plan for what is no longer there.
func TestCheckAccountMoved(t *testing.T) {
	e := newAccountEnv(t)
	c := e.checkAccount("")
	dir := filepath.Join(e.dir, restoreAccount, "Rechnungen", "Alt")
	if err := os.Rename(dir, dir+"er"); err != nil {
		t.Fatal(err)
	}
	_, err := c.PlanFolder(nil, e.dir, c.Folders[2], restoreNow)
	eq(t, err != nil && strings.Contains(err.Error(), "Postfach neu prüfen"), true)
}
