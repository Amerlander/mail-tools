package drafts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

func (p *post) known(key string) Known {
	p.Helper()
	all, err := p.box.Known()
	if err != nil {
		p.Fatal(err)
	}
	k, ok := all[key]
	if !ok {
		p.Fatalf("draft %q is not known", key)
	}
	return k
}

func (p *post) change(key, account string, d Draft) (Saved, error) {
	p.Helper()
	return p.box.Change(context.Background(), p.known(key), account, d, p.connect)
}

func with(text string) Draft {
	d := some
	d.Text = text
	return d
}

// The new version takes the place of the former one, which lies in the trash. It keeps its key, also after a restart.
func TestChange(t *testing.T) {
	for _, noMove := range []bool{false, true} {
		p := start(t)
		if noMove {
			p.s = imaptest.Start(t, imaptest.Options{User: own.Address, NoMove: true, NoUIDPlus: true})
			p.proxy = p.s.Proxy(t)
		}
		p.s.Create(t, "Drafts")
		s := p.ok(some)
		if _, err := p.change(s.Key, "ich", with("Neu")); !errors.Is(err, ErrNoTrash) {
			t.Fatalf("without a trash: %v", err)
		}
		p.count("Drafts", 1)
		p.s.Create(t, "Trash")
		p.box = &Box{File: p.box.File}
		if k := p.known(s.Key); k.Agent != "agent" || k.Account != "ich" || k.Content.Text != some.Text {
			t.Errorf("known: %+v", k)
		}
		for _, text := range []string{"Neu,\n\nzwei Absätze", "Noch einmal"} {
			c, err := p.change(s.Key, "ich", with(text))
			if err != nil || c.Before || c.Left || c.Key != s.Key || c.Folder != "Drafts" {
				t.Fatalf("%q: %+v %v", text, c, err)
			}
			l := p.s.Mails(t, "Drafts")
			if len(l) != 1 || strings.TrimSpace(parse(t, l[0].Raw).Text) != text || !slices.Contains(l[0].Flags, imap.FlagDraft) {
				t.Fatalf("%q: %d drafts", text, len(l))
			}
		}
		p.count("Trash", 2)
		if c, err := p.change(s.Key, "ich", with("Noch einmal")); err != nil || !c.Before { // the same once more
			t.Errorf("again: %+v %v", c, err)
		}
		p.count("Drafts", 1)
		p.count("Trash", 2)
		id := parse(t, p.s.Mails(t, "Drafts")[0].Raw).MessageID
		if k, ok, err := p.box.ByMessageID("ich", id); !ok || err != nil || k.Key != s.Key {
			t.Errorf("by its Message-ID: %+v %v %v", k, ok, err)
		}
	}
}

// What the owner has changed, sent or deleted is not touched.
func TestChangeOwners(t *testing.T) {
	p := start(t)
	p.s.Create(t, "Drafts")
	p.s.Create(t, "Trash")
	s := p.ok(some)
	mine := p.s.Mails(t, "Drafts")[0].Raw
	c, err := imapx.Dial(t.Context(), p.s.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	away := func() {
		if _, err := c.Reopen(t.Context(), "INBOX"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Select(t.Context(), "Drafts", false); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Client().Move(imap.SeqSetNum(1), "INBOX").Wait(); err != nil {
			t.Fatal(err)
		}
	}
	away()
	p.s.Add(t, "Drafts", strings.Replace(string(mine), "Hallo Anna", "Liebe Anna", 2))
	if _, err := p.change(s.Key, "ich", with("Neu")); !errors.Is(err, ErrEdited) {
		t.Errorf("edited: %v", err)
	}
	away()
	if _, err := p.change(s.Key, "ich", with("Neu")); !errors.Is(err, ErrGone) {
		t.Errorf("gone: %v", err)
	}
	p.count("Drafts", 0)
	p.count("Trash", 0)
	k := p.known(s.Key)
	k.Version = "older"
	if _, err := p.box.Change(t.Context(), k, "ich", with("Neu"), p.connect); !errors.Is(err, ErrOther) {
		t.Errorf("another version: %v", err)
	}
	k.Key = "none"
	if _, err := p.box.Change(t.Context(), k, "ich", with("Neu"), p.connect); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}
}

// The connection breaks while the new version is written: afterwards the same call finds its way, whether the server had it or not. Refused, the
// former version still applies.
func TestChangeCut(t *testing.T) {
	for _, stored := range []bool{true, false} {
		p := start(t)
		p.s.Create(t, "Drafts")
		p.s.Create(t, "Trash")
		s := p.ok(some)
		p.on = func(bool) error {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeOverQuota, Text: "full"}
		}
		if _, err := p.change(s.Key, "ich", with("Neu")); err == nil || errors.Is(err, ErrUnclear) || p.known(s.Key).Content.Text != some.Text {
			t.Fatalf("refused: %v", err)
		}
		p.on = func(now bool) error {
			if now == stored {
				p.down = true
				p.proxy.Cut()
			}
			return nil
		}
		if _, err := p.change(s.Key, "ich", with("Neu")); !errors.Is(err, ErrUnclear) {
			t.Fatalf("stored %v: %v", stored, err)
		}
		p.on, p.down = nil, false
		p.count("Trash", 0)
		p.box = &Box{File: p.box.File}
		if c, err := p.change(s.Key, "ich", with("Neu")); err != nil || c.Left {
			t.Fatalf("stored %v, again: %+v %v", stored, c, err)
		}
		p.count("Drafts", 1)
		p.count("Trash", 1)
		if m := parse(t, p.s.Mails(t, "Drafts")[0].Raw); strings.TrimSpace(m.Text) != "Neu" {
			t.Errorf("stored %v: %q", stored, m.Text)
		}
	}
}

// Into another account, by the agent as it is known, by the owner as it lies there, with what they have changed and attached.
func TestAccount(t *testing.T) {
	p := start(t)
	p.other = imaptest.Start(t, imaptest.Options{User: "zweites@example.net"})
	p.s.Create(t, "Drafts")
	p.s.Create(t, "Trash")
	d := some
	d.InReplyTo, d.References = "<frage@example.org>", []string{"<anfang@example.org>", "<frage@example.org>"}
	s := p.ok(d)
	d.From = Address{"Jörg", "zweites@example.net"}
	if _, err := p.change(s.Key, "other", d); !errors.Is(err, ErrNoFolder) {
		t.Fatalf("without a drafts folder there: %v", err)
	}
	p.count("Drafts", 1)
	p.other.Create(t, "Entwürfe")
	p.other.Create(t, "Papierkorb")
	if _, err := p.change(s.Key, "other", d); err != nil {
		t.Fatal(err)
	}
	p.count("Drafts", 0)
	p.count("Trash", 1)
	if k := p.known(s.Key); k.Account != "other" || k.Content.From.Address != d.From.Address {
		t.Errorf("known: %+v", k)
	}

	// The owner has changed it meanwhile, and brings it back
	raw := string(p.other.Mails(t, "Entwürfe")[0].Raw)
	edited := strings.Replace(strings.Replace(raw, "Hallo Anna", "Liebe Anna", 2), "\r\nSubject:", "\r\nSender: zweites@example.net\r\nX-Program: a\r\n b\r\nSubject:", 1)
	c, err := imapx.Dial(t.Context(), p.other.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.Select(t.Context(), "Entwürfe", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Client().Move(imap.SeqSetNum(1), "INBOX").Wait(); err != nil {
		t.Fatal(err)
	}
	p.other.Add(t, "Entwürfe", edited)
	back := func() (Saved, error) {
		return p.box.MoveTo(t.Context(), p.known(s.Key), "ich", own, p.connect)
	}
	if s, err := back(); err != nil || s.Left || s.Before || s.Folder != "Drafts" {
		t.Fatalf("back: %+v %v", s, err)
	}
	if s, err := back(); err != nil || !s.Before {
		t.Errorf("again: %+v %v", s, err)
	}
	p.count("Drafts", 1)
	if n := p.other.Count(t, "Entwürfe"); n != 0 {
		t.Errorf("%d drafts left", n)
	}
	got := string(p.s.Mails(t, "Drafts")[0].Raw)
	m := parse(t, []byte(got))
	if len(m.From.Value) != 1 || m.From.Value[0].Address != own.Address || m.From.Value[0].Name != own.Name || strings.TrimSpace(m.Text) != "Liebe Anna" ||
		m.InReplyTo != "<frage@example.org>" || len(m.References) != 2 || m.Subject != "Grüße" || !strings.HasSuffix(m.MessageID, "@beispiel.de>") {
		t.Errorf("%s", got)
	}
	if strings.Contains(got, "Sender:") || !strings.Contains(got, "X-Program: a\r\n b\r\n") || strings.Count(got, "Message-ID:") != 1 {
		t.Errorf("head: %s", got)
	}
	if _, err := p.change(s.Key, "ich", with("Neu")); !errors.Is(err, ErrEdited) { // still the owner's
		t.Errorf("changed by the agent: %v", err)
	}
}
