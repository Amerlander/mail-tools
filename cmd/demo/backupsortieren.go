package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// --backup-sortieren: --benutzt, with the second account on „Backup sortieren“ from the start. Its rules file every mail in the backup, and its mailbox stays as it
// is. After the two runs somebody does with the filed mails what one does in a mail program, and new ones arrive, one of them in the spam folder that the
// rules would take for an order. The next sync files the new ones and leaves all others where they lie.
// In the first account, which is sorted on the server, old receipts that the rules filed are deleted there. So „Neu sortieren …“ after a changed rule moves mails
// on the server, their copies and these, which only the backup has.

// secondServer is that of the second account (kontenAnlegen).
var secondServer *imaptest.Server

const demoSortFrom = 9201 // their numbers

// demoSortFiled: mails of the second account the rules file, and what somebody does with them afterwards. to "": deleted for good.
var demoSortFiled = []struct {
	mail mail
	to   string
}{
	{mail{3, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für den Ausflug", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}, "Familie"},
	{mail{4, "Epic Games <help@epicgames.com>", "Dein Beleg: Rennspiel", "Vielen Dank für deinen Kauf.", false}, ""},
	{mail{5, "Bosch Hausgeräte <info@bosch-home.com>", "Frühlingsangebote im Shop", "Nur diese Woche: 20 % auf alles.", false}, "Spam"},
}

// demoSortKept: a mail of the first account the rules file, and somebody moves to „Archiv“ in the mail program. No rule touches it after that.
var demoSortKept = mail{6, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für den Workshop", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}

var archiveFolder = "Archiv"

// demoSortNew: what arrives in the second account after that, by folder.
var demoSortNew = []struct {
	folder string
	mail   mail
}{
	{"INBOX", mail{0, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon von heute", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}},
	{"INBOX", mail{0, "Epic Games <help@epicgames.com>", "Dein Beleg: Erweiterung", "Vielen Dank für deinen Kauf.", false}},
	{"Spam", mail{0, "REWE eBon <ebon@rewe-kundenkonto.example>", "Dein REWE eBon: Zahlung offen", "Bitte bestätigen Sie Ihre Daten.", false}},
}

// backupSortPrepare goes before the two runs of --benutzt.
func backupSortPrepare(t *ohneTest, port int, token string) error {
	second := accounts.DeriveName(demoKonten[1].user)
	if err := newDemoAPI(port, token).frage("PATCH", "/api/konten/"+second, map[string]any{"method": accounts.SortBackup}, nil); err != nil {
		return fmt.Errorf("--backup-sortieren: %w", err)
	}
	secondServer.Create(t, "Spam")
	for i, x := range demoSortFiled {
		secondServer.AddAt(t, "INBOX", roh(demoSortFrom+i, demoKonten[1].user, x.mail), time.Now().AddDate(0, 0, -x.mail.tage))
	}
	for i, m := range demoGone {
		firstServer.AddAt(t, "INBOX", roh(demoGoneFrom+i, demoKonten[0].user, m), time.Now().AddDate(0, 0, -m.tage))
	}
	firstServer.AddAt(t, "INBOX", roh(demoSortFrom+len(demoSortFiled)+len(demoSortNew), demoKonten[0].user, demoSortKept), time.Now().AddDate(0, 0, -demoSortKept.tage))
	return nil
}

// backupSortAfterwards goes after them.
func backupSortAfterwards(t *ohneTest) error {
	for _, x := range demoSortFiled {
		if err := byHand(secondServer, x.mail.subject, x.to); err != nil {
			return fmt.Errorf("--backup-sortieren: %w", err)
		}
	}
	for _, m := range demoGone {
		if err := byHand(firstServer, m.subject, ""); err != nil {
			return fmt.Errorf("--backup-sortieren: %w", err)
		}
	}
	if err := byHand(firstServer, demoSortKept.subject, archiveFolder); err != nil {
		return fmt.Errorf("--backup-sortieren: %w", err)
	}
	for i, x := range demoSortNew {
		secondServer.Add(t, x.folder, roh(demoSortFrom+len(demoSortFiled)+i, demoKonten[1].user, x.mail))
	}
	fmt.Fprintf(os.Stderr, "--backup-sortieren: In „%s“ hat jemand im Mailprogramm eine Mail verschoben, eine gelöscht und eine als Spam markiert, und %d neue sind da, eine davon im Spam. "+
		"„Jetzt synchronisieren“ sortiert die neuen im Backup, die drei bleiben dort, wo sie liegen. In „%s“ gibt es %d alte Mails nur noch im Backup: Sie gehen mit „Neu sortieren …“ mit. „%s“ hat dort jemand nach „%s“ verschoben, da bleibt sie\n",
		demoKonten[1].label, len(demoSortNew), demoKonten[0].label, len(demoGone), demoSortKept.subject, archiveFolder)
	return nil
}

// byHand moves the mail with this subject as a mail program does, wherever it lies. to "": deleted for good.
func byHand(s *imaptest.Server, subject, to string) error {
	ctx := context.Background()
	conn, err := imapx.Dial(ctx, s.Credentials(), imapx.Options{Plain: true, Access: imapx.Add | imapx.Move | imapx.Delete})
	if err != nil {
		return err
	}
	defer conn.Logout()
	c := &sorter.IMAP{Conn: conn}
	list, err := conn.Mailboxes(ctx)
	if err != nil {
		return err
	}
	for _, mb := range list {
		if slices.Contains([]string{to, "Sent", "Gesendet"}, mb.Mailbox) {
			continue
		}
		mails, err := c.ReadMessages(ctx, mb.Mailbox, "")
		if err != nil {
			return err
		}
		for _, m := range mails {
			if m.Subject != subject {
				continue
			}
			if to == "" {
				_, err = (&backup.IMAPClient{Conn: conn}).DeleteByUID(ctx, mb.Mailbox, []uint32{m.UID})
				return err
			}
			return c.Move(ctx, mb.Mailbox, []uint32{m.UID}, to)
		}
	}
	return fmt.Errorf("keine Mail „%s“ auf dem Server", subject)
}
