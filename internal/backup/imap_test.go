package backup

// Portiert aus packages/backup/test/imap-client.test.js, dazu eine Sicherung gegen einen IMAP-Server im Speicher
// (internal/imapx/imaptest): holen, Duplikate, Loeschen vom Server, Mails bleiben ungelesen.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

func list(entries ...*imap.ListData) []*imap.ListData { return entries }

func mb(path string, attrs ...imap.MailboxAttr) *imap.ListData {
	return &imap.ListData{Mailbox: path, Delim: '/', Attrs: attrs}
}

func TestOrdnerReihenfolge(t *testing.T) {
	// per Pfad, Sammelordner (nicht auswaehlbar) uebersprungen
	o := mailboxOrder(list(mb("6 Benachrichtigungen", imap.MailboxAttrNoSelect), mb("6 Benachrichtigungen/Dev & Code")))
	eq(t, o[0].skip, true)
	eq(t, o[1].path+"|"+o[1].name, "6 Benachrichtigungen/Dev & Code|Dev & Code")
	// Gmail: Alle Nachrichten, Markiert, Wichtig zuletzt, damit Mails im Label-Ordner landen
	o = mailboxOrder(list(mb("[Gmail]/Alle Nachrichten", imap.MailboxAttrAll), mb("[Gmail]/Markiert", imap.MailboxAttrFlagged), mb("INBOX"),
		mb("[Gmail]/Wichtig", `\Important`), mb("Projekte/A")))
	var got []string
	for _, x := range o {
		got = append(got, x.path)
	}
	eq(t, strings.Join(got, ", "), "INBOX, Projekte/A, [Gmail]/Markiert, [Gmail]/Wichtig, [Gmail]/Alle Nachrichten")
}

func rawMail(id, from, subject, date string) string {
	return fmt.Sprintf("Message-ID: <%s>\r\nFrom: %s\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/html; charset=utf-8\r\n\r\n<html><head><style>p{color:red}</style></head><body><h1>%s</h1><p>Hallo <b>Welt</b> "+
		"<img src=\"https://bilder.example/logo.png?x=1\"> <img src=\"cid:fehlt\"></p></body></html>\r\n", id, from, subject, date, subject)
}

func TestSicherungUeberIMAP(t *testing.T) {
	srv := imaptest.Start(t, imaptest.Options{})
	srv.Create(t, "Archiv")
	srv.Create(t, "Archiv/2020")
	srv.Add(t, "INBOX", rawMail("neu@x", "Anna <anna@a.de>", "Neue Mail", "Mon, 5 Oct 2026 10:00:00 +0200"))
	srv.Add(t, "INBOX", rawMail("alt@x", "Bernd <b@b.de>", "Alte Mail", "Tue, 2 Jan 2018 10:00:00 +0100"))
	srv.Add(t, "Archiv/2020", rawMail("alt2@x", "Bernd <b@b.de>", "Noch älter", "Wed, 1 Jan 2020 10:00:00 +0100"))
	srv.Add(t, "Archiv", rawMail("neu@x", "Anna <anna@a.de>", "Neue Mail", "Mon, 5 Oct 2026 10:00:00 +0200")) // Kopie
	_, root, file := dirs(t)
	bilder := 0
	images := func(ctx context.Context, u string) ([]byte, error) {
		bilder++
		if u != "https://bilder.example/logo.png?x=1" {
			return nil, fmt.Errorf("unerwartet: %s", u)
		}
		return []byte("PNG"), nil
	}
	connect := func(ctx context.Context) (Client, error) {
		return Connect(ctx, srv.Credentials(), imapx.Options{Plain: true}, nil)
	}
	stats := map[string]MailboxStats{}
	if _, err := FetchAndBackup(context.Background(), FetchOptions{Connect: connect, Output: root, Index: open(t, file, root), Images: images,
		Events: Events{Stats: func(m string, st MailboxStats) { stats[m] = st }}}); err != nil {
		t.Fatal(err)
	}
	// die Kopie in Archiv oder INBOX (je nach Reihenfolge des Servers) ist ein Duplikat
	eq(t, stats["INBOX"].Found+stats["INBOX"].Saved, 4)
	eq(t, stats["Archiv"].Found+stats["Archiv"].Saved, 2)
	eq(t, stats["INBOX"].Duplicates+stats["Archiv"].Duplicates, 1)
	eq(t, stats["Archiv/2020"], MailboxStats{Found: 1, Saved: 1, New: 1})
	eq(t, len(emlUnter(t, root)), 3)
	eq(t, bilder, 3)

	// Markdown: Kopf, Text aus dem HTML ohne CSS, Bild unter assets/
	var md string
	filepath.WalkDir(filepath.Join(root, "INBOX"), func(p string, d os.DirEntry, err error) error {
		if strings.HasSuffix(p, ".md") && strings.Contains(p, "Alte_Mail") {
			b, _ := os.ReadFile(p)
			md = string(b)
			if string(must(os.ReadFile(filepath.Join(filepath.Dir(p), "assets", "1.png")))) != "PNG" {
				t.Fatal("Bild fehlt")
			}
		}
		return nil
	})
	for _, want := range []string{"\n  \n### Email Metadata:\n- **Mailbox:** INBOX\n- **From:** \"Bernd\" <b@b.de>\n", "- **Subject:** Alte Mail\n",
		"- **Attachments:** None\n", "### Email Body:\n\n# Alte Mail\n\nHallo **Welt** ![](./assets/1.png) ![](cid:fehlt)"} {
		if !strings.Contains(md, want) {
			t.Fatalf("%q fehlt in\n%s", want, md)
		}
	}
	if strings.Contains(md, "color:red") {
		t.Fatal("CSS im Markdown")
	}

	// Mails bleiben ungelesen (BODY.PEEK)
	c, err := imapx.Dial(context.Background(), srv.Credentials(), imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Select(context.Background(), "INBOX", true)
	c.Do(context.Background(), true, func(cl *imapclient.Client) error {
		msgs, err := cl.Fetch(imap.SeqSetNum(1, 2), &imap.FetchOptions{Flags: true}).Collect()
		for _, m := range msgs {
			for _, f := range m.Flags {
				if f == imap.FlagSeen {
					t.Error("Mail als gelesen markiert")
				}
			}
		}
		return err
	})
	c.Logout()
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestSicherungAbbruchUndZeitlimit(t *testing.T) {
	srv := imaptest.Start(t, imaptest.Options{})
	for i := range 5 {
		srv.Add(t, "INBOX", rawMail(fmt.Sprintf("m%d@x", i), "a@a.de", "A", "Mon, 5 Oct 2026 10:00:00 +0200"))
	}
	proxy := srv.Proxy(t)
	_, root, file := dirs(t)
	ctx, cancel := context.WithCancel(context.Background())
	connect := func(ctx context.Context) (Client, error) {
		return Connect(ctx, proxy.Credentials(srv), imapx.Options{Plain: true, Timeouts: imapx.Timeouts{Connect: time.Second, Greeting: time.Second, Socket: 10 * time.Second}}, nil)
	}
	done := make(chan *FetchResult)
	go func() {
		r, _ := FetchAndBackup(ctx, FetchOptions{Connect: connect, Output: root, Index: open(t, file, root),
			Events: Events{Log: func(s string) {
				if strings.HasPrefix(s, "Found ") {
					proxy.Freeze() // der Server schweigt mitten im Abruf
					go func() { time.Sleep(50 * time.Millisecond); cancel() }()
				}
			}}})
		done <- r
	}()
	select {
	case r := <-done:
		eq(t, r.Aborted, true)
	case <-time.After(5 * time.Second):
		t.Fatal("Abbruch wirkt nicht")
	}
}
