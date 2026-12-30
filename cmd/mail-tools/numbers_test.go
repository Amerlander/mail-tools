package main

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// typing: the owner, who does something in the mail program before each line they enter.
type typing struct{ steps []func() string }

func (t *typing) Read(b []byte) (int, error) {
	if len(t.steps) == 0 {
		return 0, io.EOF
	}
	n := copy(b, t.steps[0]()+"\n")
	t.steps = t.steps[1:]
	return n, nil
}

// The check of the numbers reads only. It sees a mail moved by hand, one that left a folder without a new number, and a server that numbers anew.
func TestNumbers(t *testing.T) {
	ctx := context.Background()
	mail := func(id string) string {
		return "Message-ID: <" + id + ">\r\nFrom: a@a.example\r\nSubject: " + id + "\r\nDate: Mon, 2 Mar 2015 10:00:00 +0100\r\n\r\nHallo\r\n"
	}
	old := time.Date(2015, 3, 2, 9, 0, 0, 0, time.UTC)
	srv := imaptest.Start(t, imaptest.Options{})
	srv.Create(t, "Kunden")
	srv.CreateMarked(t, "Alle Nachrichten", imap.MailboxAttrAll)
	for _, id := range []string{"a@x", "b@x", "c@x"} {
		srv.AddAt(t, "INBOX", mail(id), old)
		srv.AddAt(t, "Alle Nachrichten", mail(id), old)
	}
	srv.CreateMarked(t, "Markiert", imap.MailboxAttrFlagged)
	srv.AddAt(t, "Markiert", mail("c@x"), old)
	byHand := func(fn func(cl *imapclient.Client) error) {
		t.Helper()
		c, err := imapx.Dial(ctx, srv.Credentials(), imapx.Options{Plain: true, Access: imapx.Move | imapx.Delete})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Logout()
		if _, err := c.Select(ctx, "INBOX", false); err != nil {
			t.Fatal(err)
		}
		if err := c.Do(ctx, false, fn); err != nil {
			t.Fatal(err)
		}
	}
	run := func(steps ...func() string) (string, string) {
		t.Helper()
		var out strings.Builder
		line, err := checkNumbers(ctx, &out, bufio.NewReader(&typing{steps}), func(ctx context.Context) (backup.Client, error) {
			return backup.Connect(ctx, srv.Credentials(), imapx.Options{Plain: true}, nil)
		}, false)
		if err != nil {
			t.Fatal(err)
		}
		return line, out.String()
	}
	line, out := run(func() string { return "" }, func() string { // the first time nothing has moved yet
		byHand(func(cl *imapclient.Client) error { _, err := cl.Move(imap.UIDSetNum(1), "Kunden").Wait(); return err })
		c := srv.Commands()
		byHand(func(cl *imapclient.Client) error {
			if err := cl.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				return err
			}
			return cl.Expunge().Close()
		})
		byHand(func(cl *imapclient.Client) error { // the star goes, which is no move: nothing to tell
			if _, err := cl.Select("Markiert", nil).Wait(); err != nil {
				return err
			}
			if err := cl.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				return err
			}
			return cl.Expunge().Close()
		})
		if len(c) != 2 { // SELECT and MOVE
			t.Errorf("the check changed something: %v", c)
		}
		return ""
	})
	want := "4 Ordner, 7 Mails, alles wie erwartet, verschobene Mail hat eine neue Nummer, 1 ohne neue Nummer (archiviert)"
	if line != want {
		t.Errorf("%s\nwant %s\n%s", line, want, out)
	}
	for _, s := range []string{"Noch keine verschobene Mail", "vom 02.03.2015 hatte in „INBOX“ die Nummer 1 und hat in „Kunden“ jetzt die neue Nummer 1", "aus „INBOX“ weg und liegt noch in „Alle Nachrichten“"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	line, out = run(func() string {
		srv.Delete(t, "Kunden")
		srv.Create(t, "Kunden")
		return ""
	}, func() string { return "w" })
	if !strings.Contains(line, "1 Mal NICHT wie erwartet, keine verschobene") || !strings.Contains(out, "neu nummeriert") {
		t.Errorf("%s\n%s", line, out)
	}
}
