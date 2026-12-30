package transfer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

func raw(id, subject string) string {
	line := ""
	if id != "" {
		line = "Message-ID: <" + id + "@test>\r\n"
	}
	return line + "Date: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: Oma <oma@example.org>\r\nTo: info@example.org\r\nSubject: " + subject + "\r\n\r\nHallo\r\n"
}

func server(t *testing.T, o imaptest.Options, folders map[string][]string) *imaptest.Server {
	s := imaptest.Start(t, o)
	for f, mails := range folders {
		if f != "INBOX" {
			s.Create(t, f)
		}
		for _, m := range mails {
			s.Add(t, f, raw(m, m))
		}
	}
	return s
}

func dial(cred imapx.Credentials) func(context.Context) (*imapx.Conn, error) {
	return func(ctx context.Context) (*imapx.Conn, error) {
		return imapx.Dial(ctx, cred, imapx.Options{Plain: true, Access: imapx.Add | imapx.Move})
	}
}

func read(t *testing.T, s *imaptest.Server) *Mailbox {
	t.Helper()
	c, err := dial(s.Credentials())(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	mb, err := Read(t.Context(), c, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	return mb
}

func text(rows []*Row) string {
	var out []string
	for _, r := range rows {
		s := fmt.Sprintf("%s>%s %d/%d/%d", r.From, r.To, r.Missing, r.Present, r.Gone)
		if r.New {
			s += " new"
		}
		if r.Aside {
			s += " aside"
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func expect(t *testing.T, rows []*Row, want ...string) {
	t.Helper()
	if got := text(rows); got != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func fastRetries(t *testing.T) {
	old := retries
	retries = []time.Duration{time.Millisecond, 10 * time.Millisecond}
	t.Cleanup(func() { retries = old })
}

func TestTransfer(t *testing.T) {
	from := server(t, imaptest.Options{}, map[string][]string{
		"INBOX": {"a", "b", "both"}, "Sent Items": {"s"}, "Projekte/Haus": {"h1", "h2"}, "Trash": {"t"}, "Leer": nil})
	date := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	big := raw("big", "big") + strings.Repeat("x", 100) + "\r\n"
	from.AddAt(t, "Projekte/Haus", big, date, imap.FlagSeen, imap.FlagFlagged, "$Forwarded")
	from.Add(t, "INBOX", raw("deleted", "x"), imap.FlagDeleted)
	from.Add(t, "INBOX", raw("", "without ID"))
	to := server(t, imaptest.Options{}, map[string][]string{
		"INBOX": {"own"}, "Archiv": {"both"}, "Gesendet": nil, "projekte": nil, "Papierkorb": nil})
	file := filepath.Join(t.TempDir(), "transferred.jsonl")
	record := func() Record {
		t.Helper()
		r, err := ReadRecord(file, "alt", "neu")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	src := read(t, from)
	plan := func() []*Row { return Plan(src, read(t, to), "", record()) }
	rows := plan()
	expect(t, rows,
		"INBOX>INBOX 3/1/0", // „both“ lies in another folder there
		"Sent Items>Gesendet 1/0/0",
		"Projekte/Haus>projekte/Haus 3/0/0 new",
		"Trash>Papierkorb 1/0/0 aside")

	run := func(rows []*Row, gone bool) *Result {
		t.Helper()
		res, err := Run(t.Context(), Options{From: src, To: read(t, to), Rows: rows, Gone: gone, RecordFile: file, FromName: "alt", ToName: "neu",
			ConnectFrom: dial(from.Credentials()), ConnectTo: dial(to.Credentials())})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := run(rows[:3], false); r.Copied != 7 || r.Done != 7 || r.Total != 7 || r.Folders != 3 || r.Failed+r.Lost != 0 || r.BytesDone != r.Bytes {
		t.Fatalf("%+v", r)
	}
	// Byte by byte, with date and flags
	c, err := dial(to.Credentials())(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	c.Select(t.Context(), "projekte/Haus", true)
	found := false
	set := imap.UIDSet{}
	set.AddRange(1, 0)
	c.FetchEach(t.Context(), set, &imap.FetchOptions{Flags: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}, func(m *imapclient.FetchMessageBuffer) {
		if string(m.BodySection[0].Bytes) == big {
			found = m.InternalDate.Equal(date) && hasFlag(m.Flags, imap.FlagSeen) && hasFlag(m.Flags, imap.FlagFlagged) && hasFlag(m.Flags, "$Forwarded")
		} else if hasFlag(m.Flags, imap.FlagSeen) {
			t.Error("unread mail became read")
		}
	})
	if !found {
		t.Error("mail changed on the way")
	}
	// Nothing changed in the old account
	if from.Count(t, "INBOX") != 5 || from.Count(t, "Projekte/Haus") != 3 {
		t.Error("old account changed")
	}

	// Once more: nothing to do, also after mails were sorted into other folders
	s := &sorterStub{t, c}
	s.move("INBOX", "a", "Archiv")
	expect(t, plan(), "INBOX>INBOX 0/4/0", "Sent Items>Gesendet 0/1/0", "Projekte/Haus>projekte/Haus 0/3/0", "Trash>Papierkorb 1/0/0 aside")
	// Deleted by the owner since: does not come back unless asked for
	s.move("INBOX", "b", "Papierkorb")
	rows = plan()
	expect(t, rows, "INBOX>INBOX 0/3/1", "Sent Items>Gesendet 0/1/0", "Projekte/Haus>projekte/Haus 0/3/0", "Trash>Papierkorb 1/0/0 aside")
	if r := run(rows[:1], false); r.Copied != 0 || r.Total != 0 {
		t.Fatalf("%+v", r)
	}
	if r := run(rows[:1], true); r.Copied != 1 {
		t.Fatalf("%+v", r)
	}
}

type sorterStub struct {
	t *testing.T
	c *imapx.Conn
}

func (s *sorterStub) move(folder, id, dest string) {
	s.t.Helper()
	if _, err := s.c.Select(s.t.Context(), folder, false); err != nil {
		s.t.Fatal(err)
	}
	err := s.c.Do(s.t.Context(), false, func(cl *imapclient.Client) error {
		d, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: "<" + id + "@test>"}}}, nil).Wait()
		if err != nil {
			return err
		}
		_, err = cl.Move(imap.UIDSetNum(d.AllUIDs()...), dest).Wait()
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

func TestOwnFolder(t *testing.T) {
	from := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a"}, "Gesendet": {"s"}, "Projekte/Haus": {"h"}})
	to := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"s"}, "Projekte": nil})
	src := read(t, from)
	rows := Plan(src, read(t, to), "Alt/es Konto", nil)
	expect(t, rows,
		"INBOX>Alt-es Konto/Posteingang 1/0/0 new",
		"Gesendet>Alt-es Konto/Gesendet 1/0/0 new", // sent to the other account: both are kept
		"Projekte/Haus>Alt-es Konto/Projekte/Haus 1/0/0 new")
	if _, err := Run(t.Context(), Options{From: src, To: read(t, to), Rows: rows, ConnectFrom: dial(from.Credentials()), ConnectTo: dial(to.Credentials())}); err != nil {
		t.Fatal(err)
	}
	if to.Count(t, "Alt-es Konto/Projekte/Haus") != 1 || to.Count(t, "INBOX") != 1 {
		t.Error("folders")
	}
	if n, _ := Count(Plan(src, read(t, to), "alt/es konto", nil), true); n != 0 {
		t.Error(n)
	}
}

// Two copies are two mails, and one Message-ID for different mails does not make them one.
func TestCopies(t *testing.T) {
	from := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a", "a"}, "Projekte": {"a"}})
	from.Add(t, "INBOX", strings.Replace(raw("a", "a"), "10:00", "11:00", 1))
	to := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a"}})
	expect(t, Plan(read(t, from), read(t, to), "", nil), "INBOX>INBOX 2/1/0", "Projekte>Projekte 1/0/0 new")
}

func list(delim rune, names ...string) []*imap.ListData {
	var out []*imap.ListData
	for _, n := range names {
		name, attrs, _ := strings.Cut(n, " \\")
		l := &imap.ListData{Mailbox: name, Delim: delim}
		if attrs != "" {
			l.Attrs = []imap.MailboxAttr{imap.MailboxAttr(`\` + attrs)}
		}
		out = append(out, l)
	}
	return out
}

func fill(mb *Mailbox) *Mailbox {
	for i, f := range mb.Folders {
		f.Mails = []Mail{{UID: 1, Key: Key{byte(i)}}}
	}
	return mb
}

func TestProviders(t *testing.T) {
	gmail := func() *Mailbox {
		return newMailbox(list('/', "INBOX", "[Gmail] \\Noselect", "[Gmail]/Alle Nachrichten \\All", "[Gmail]/Gesendet \\Sent", "[Gmail]/Markiert \\Flagged",
			"[Gmail]/Wichtig \\Important", "[Gmail]/Papierkorb \\Trash", "Kunden", "Kunden/A.B"))
	}
	dots := func() *Mailbox {
		return newMailbox(list('.', "INBOX", "INBOX.Sent \\Sent", "INBOX.Gesendete Objekte", "INBOX.Archive.2020", "INBOX.Trash", "INBOX.kunden"))
	}
	expect(t, Plan(fill(gmail()), dots(), "", nil),
		"INBOX>INBOX 1/0/0",
		"[Gmail]/Gesendet>INBOX.Sent 1/0/0",
		"[Gmail]/Alle Nachrichten>INBOX.Archiv 1/0/0 new",
		"Kunden>INBOX.kunden 1/0/0",
		"Kunden/A.B>INBOX.kunden.A-B 1/0/0 new",
		"[Gmail]/Papierkorb>INBOX.Trash 1/0/0 aside")
	expect(t, Plan(fill(dots()), gmail(), "", nil),
		"INBOX>INBOX 1/0/0",
		"INBOX.Sent>[Gmail]/Gesendet 1/0/0",
		"INBOX.Gesendete Objekte>Gesendete Objekte 1/0/0 new",
		"INBOX.Archive.2020>Archive/2020 1/0/0 new",
		"INBOX.kunden>Kunden 1/0/0",
		"INBOX.Trash>[Gmail]/Papierkorb 1/0/0 aside")
}

// In a view of all mails count only those that are nowhere else.
func TestViews(t *testing.T) {
	mb := newMailbox(list('/', "INBOX", "Alle \\All"))
	mb.Folders[0].Mails = []Mail{{Key: Key{1}}}
	mb.Folders[1].Mails = []Mail{{Key: Key{1}}, {Key: Key{2}}}
	mb.reduceViews()
	if m := mb.Folders[1].Mails; len(m) != 1 || m[0].Key != (Key{2}) {
		t.Fatal(m)
	}
}

func TestRefused(t *testing.T) {
	from := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a", "b"}})
	from.Add(t, "INBOX", raw("huge", "Zu groß")+strings.Repeat("0123456789", 100))
	from.Add(t, "INBOX", raw("c", "c"))
	to := server(t, imaptest.Options{AppendLimit: 600}, map[string][]string{})
	src, dst := read(t, from), read(t, to)
	res, err := Run(t.Context(), Options{From: src, To: dst, Rows: Plan(src, dst, "", nil), ConnectFrom: dial(from.Credentials()), ConnectTo: dial(to.Credentials())})
	if err != nil || res.Copied != 3 || res.Failed != 1 || res.Done != 4 || !strings.HasPrefix(res.Refused[0], "Zu groß: ") {
		t.Fatalf("%v %+v", err, res)
	}
}

// Both connections break again and again: every mail arrives, and none twice.
func TestBreaks(t *testing.T) {
	fastRetries(t)
	var ids []string
	for i := range 120 {
		ids = append(ids, fmt.Sprint("m", i))
	}
	from := server(t, imaptest.Options{}, map[string][]string{"INBOX": ids})
	to := server(t, imaptest.Options{}, map[string][]string{})
	src, dst := read(t, from), read(t, to)
	pf, pt := from.Proxy(t), to.Proxy(t)
	res, err := Run(t.Context(), Options{From: src, To: dst, Rows: Plan(src, dst, "", nil), ConnectFrom: dial(pf.Credentials(from)), ConnectTo: dial(pt.Credentials(to)),
		OnProgress: func(r Result) {
			if r.Done%10 == 3 {
				pt.Cut()
			}
			if r.Done%30 == 7 {
				pf.Cut()
			}
		}})
	if err != nil || res.Copied != 120 {
		t.Fatalf("%v %+v", err, res)
	}
	keys := map[Key]int{}
	for _, m := range read(t, to).Folders[0].Mails {
		keys[m.Key]++
	}
	for _, n := range keys {
		if n != 1 {
			t.Fatal("twice")
		}
	}
	if len(keys) != 120 {
		t.Fatal(len(keys))
	}
}

func TestCancel(t *testing.T) {
	from := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a", "b", "c"}})
	to := server(t, imaptest.Options{}, map[string][]string{})
	src := read(t, from)
	ctx, cancel := context.WithCancel(t.Context())
	o := Options{From: src, ConnectFrom: dial(from.Credentials()), ConnectTo: dial(to.Credentials()), OnProgress: func(r Result) {
		if r.Done == 1 {
			cancel()
		}
	}}
	o.To = read(t, to)
	o.Rows = Plan(src, o.To, "", nil)
	if res, err := Run(ctx, o); !errors.Is(err, context.Canceled) || res.Copied != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	// It goes on where it stopped
	expect(t, Plan(src, read(t, to), "", nil), "INBOX>INBOX 2/1/0")
}

func TestKeep(t *testing.T) {
	r := &run{flags: []imap.Flag{`\Seen`, `\Answered`}}
	got := r.keep([]imap.Flag{`\seen`, `\Recent`, `\Deleted`, "$Label1", `\Draft`})
	if !slices.Equal(got, []imap.Flag{`\seen`}) {
		t.Fatal(got)
	}
	r.flags = append(r.flags, `\*`)
	if got = r.keep([]imap.Flag{`\Seen`, `\Recent`, `\Deleted`, "$Label1"}); !slices.Equal(got, []imap.Flag{`\Seen`, "$Label1"}) {
		t.Fatal(got)
	}
}

// The connection breaks after the server took the mail, but before it said so: it is not sent again.
func TestAnswerLost(t *testing.T) {
	fastRetries(t)
	s := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"old"}})
	p := s.Proxy(t)
	mb := read(t, s)
	r := &run{Options: Options{To: mb, ConnectTo: dial(p.Credentials(s))}, res: &Result{}, rec: &recorder{}}
	var err error
	if r.to, err = r.ConnectTo(t.Context()); err != nil {
		t.Fatal(err)
	}
	row := &Row{From: "INBOX", To: "INBOX"}
	if _, err := r.open(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"old", "a"} { // „old“ was there before: that is not the one that was sent
		mail := raw(id, id)
		p.Cut()
		if id == "a" {
			s.Add(t, "INBOX", mail)
		}
		if err := r.copy(t.Context(), t.Context(), row, source{Mail: Mail{Key: keyOf([]byte(mail), 0)}, raw: []byte(mail)}); err != nil {
			t.Fatal(err)
		}
		if n := s.Count(t, "INBOX"); n != i+2 || r.res.Copied != i+1 {
			t.Fatal(id, n)
		}
	}
}
