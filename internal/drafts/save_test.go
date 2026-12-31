package drafts

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

type post struct {
	*testing.T
	s     *imaptest.Server
	proxy *imaptest.Proxy
	other *imaptest.Server // the account “other”, where a test needs it
	box   *Box
	dials int
	down  bool // no connection comes about
	on    func(stored bool) error
}

func start(t *testing.T) *post {
	p := &post{T: t, box: &Box{File: filepath.Join(t.TempDir(), "drafts.json")}}
	p.s = imaptest.Start(t, imaptest.Options{User: own.Address, OnAppend: func(stored bool) error {
		if p.on != nil {
			return p.on(stored)
		}
		return nil
	}})
	p.proxy = p.s.Proxy(t)
	before := retries
	retries = []time.Duration{time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond}
	t.Cleanup(func() { retries = before })
	return p
}

func (p *post) save(d Draft) (Saved, error) {
	return p.box.Save(context.Background(), "ich", "agent", d, p.connect)
}

func (p *post) connect(ctx context.Context, account string, access imapx.Access) (*imapx.Conn, error) {
	p.dials++
	if p.down {
		return nil, errors.New("no network")
	}
	if account == "other" {
		return imapx.Dial(ctx, p.other.Credentials(), imapx.Options{Plain: true, Access: access})
	}
	return imapx.Dial(ctx, p.proxy.Credentials(p.s), imapx.Options{Plain: true, Access: access})
}

func (p *post) ok(d Draft) Saved {
	p.Helper()
	s, err := p.save(d)
	if err != nil {
		p.Fatal(err)
	}
	return s
}

func (p *post) count(folder string, want int) {
	p.Helper()
	if n := p.s.Count(p, folder); n != want {
		p.Errorf("%d mails in %s, not %d", n, folder, want)
	}
}

var some = Draft{From: own, To: []Address{{"Anna", "anna@example.org"}}, Subject: "Grüße", Text: "Hallo Anna"}

func TestFolder(t *testing.T) {
	p := start(t)
	p.s.Create(t, "Kunden")
	if _, err := p.save(some); !errors.Is(err, ErrNoFolder) {
		t.Fatalf("without a drafts folder: %v", err)
	}
	p.count("INBOX", 0)
	if l := p.s.Mails(t, "Kunden"); len(l) != 0 {
		t.Error("written elsewhere")
	}

	p.s.Create(t, "Entwürfe") // by its name
	if s := p.ok(some); s.Folder != "Entwürfe" || s.Before {
		t.Errorf("%+v", s)
	}
	l := p.s.Mails(t, "Entwürfe")
	if len(l) != 1 || !slices.Contains(l[0].Flags, imap.FlagDraft) || !slices.Contains(l[0].Flags, imap.FlagSeen) {
		t.Fatalf("%+v", l)
	}
	if m := parse(t, l[0].Raw); m.Subject != "Grüße" || m.To.Value[0].Address != "anna@example.org" || !strings.HasSuffix(m.MessageID, "@beispiel.de>") {
		t.Errorf("%s", l[0].Raw)
	}

	p.s.CreateMarked(t, "Vorbereitet", imap.MailboxAttrDrafts) // what the server says comes first
	other := some
	other.Text = "Noch einer"
	if s := p.ok(other); s.Folder != "Vorbereitet" {
		t.Errorf("%+v", s)
	}
	p.count("Entwürfe", 1)
	p.count("Vorbereitet", 1)
}

// The same draft is written once, also after a restart and under another name of the sender. Once it is gone, it is another one.
func TestOnce(t *testing.T) {
	p := start(t)
	p.s.Create(t, "Drafts")
	p.ok(some)
	p.box = &Box{File: p.box.File}
	again := some
	again.From.Name = "J. Müller"
	if s := p.ok(again); !s.Before {
		t.Errorf("%+v", s)
	}
	p.count("Drafts", 1)

	first := parse(t, p.s.Mails(t, "Drafts")[0].Raw).MessageID
	p.s.Create(t, "Sent") // the owner has sent it
	c, err := imapx.Dial(context.Background(), p.s.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.Select(context.Background(), "Drafts", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Client().Move(imap.UIDSetNum(1), "Sent").Wait(); err != nil {
		t.Fatal(err)
	}
	if s := p.ok(some); s.Before {
		t.Errorf("%+v", s)
	}
	if l := p.s.Mails(t, "Drafts"); len(l) != 1 || parse(t, l[0].Raw).MessageID == first {
		t.Errorf("the same Message-ID as the sent mail")
	}
}

// The connection breaks after the server has stored the draft, or before.
func TestCut(t *testing.T) {
	for _, stored := range []bool{true, false} {
		p := start(t)
		p.s.Create(t, "Drafts")
		cuts := 0
		p.on = func(s bool) error {
			if s == stored && cuts == 0 {
				cuts++
				p.proxy.Cut()
			}
			return nil
		}
		if s := p.ok(some); s.Before {
			t.Errorf("stored %v: %+v", stored, s)
		}
		if cuts != 1 || p.dials != 2 {
			t.Errorf("stored %v: cut %d times, %d connections", stored, cuts, p.dials)
		}
		p.count("Drafts", 1)
	}
}

// It breaks and no connection comes about any more: unclear. The same call later looks first, also after a restart.
func TestUnclear(t *testing.T) {
	for _, stored := range []bool{true, false} {
		p := start(t)
		p.s.Create(t, "Drafts")
		p.on = func(s bool) error {
			if s == stored {
				p.down = true
				p.proxy.Cut()
			}
			return nil
		}
		if _, err := p.save(some); !errors.Is(err, ErrUnclear) {
			t.Fatalf("stored %v: %v", stored, err)
		}
		p.on = nil
		p.box = &Box{File: p.box.File}
		if _, err := p.save(some); !errors.Is(err, ErrUnclear) { // still no network
			t.Fatalf("stored %v, again: %v", stored, err)
		}
		p.down = false
		if s := p.ok(some); s.Before {
			t.Errorf("stored %v: %+v", stored, s)
		}
		p.count("Drafts", 1)
	}
}

func TestRefused(t *testing.T) {
	p := start(t)
	p.s.Create(t, "Drafts")
	p.on = func(bool) error {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeOverQuota, Text: "full"}
	}
	if _, err := p.save(some); err == nil || errors.Is(err, ErrUnclear) {
		t.Errorf("refused: %v", err)
	}
	if p.dials != 1 {
		t.Errorf("%d attempts", p.dials)
	}
	p.count("Drafts", 0)
	p.on = nil
	p.ok(some)
	p.count("Drafts", 1)

	p.down = true
	if _, err := p.save(Draft{From: own, Text: "x"}); err == nil || errors.Is(err, ErrUnclear) {
		t.Errorf("without a connection nothing is unclear: %v", err)
	}
}
