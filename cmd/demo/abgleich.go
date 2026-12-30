package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/sorter"
)

// --abgleich: a backup that differs from the mailbox, for the full match and „Backup und Postfach vergleichen“.
// Both accounts have a backup of an earlier version, which did not write down where the mails were seen (backup.KnownFileFor) and never matched
// everything (backup.MatchFileFor), nor up to where it had seen a folder (backup.SyncFileFor): the next run matches, and the overview asks what is to become of the differences. In the first one
// mails are then moved as in a mail program, which the backup does not know yet, and old ones deleted there, so that only the backup has them. The
// second one is sorted by the rules in the backup only, as earlier versions did, so that its mails lie where the server does not have them.

// demoGone: old mails of the first account that are only in its backup.
var demoGone = []mail{
	{820, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für das Sommerfest", "Danke für deinen Einkauf. Dein Bon liegt bei.", false},
	{845, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für den Kurstag", "Danke für deinen Einkauf. Dein Bon liegt bei.", false},
	{870, "Karla Sommer <notifications@github.com>", "Re: [werkstatt/kursplan] Farben für die Kursarten (PR #7)", "Sieht gut aus.", false},
}

const demoGoneFrom = 9101 // their numbers

// demoTidied: what somebody did in the mail program, all mails of a sender in a folder at once. to "": deleted for good; copy: also there.
var demoTidied = []struct{ sender, from, to, copy string }{
	{sender: "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", from: "INBOX", to: "Töpferhof"},
	{sender: "Steuerbüro Hansen <kanzlei@example.org>", from: "Archiv", to: "Rechnungen"},
	{sender: "Bosch Hausgeräte <info@bosch-home.com>", from: "INBOX", to: "Papierkorb"},
	{sender: "Anna Berger <anna.berger@example.org>", from: "Papierkorb", to: "INBOX"},
	{sender: "Casino Royal <bonus@casino-royal.example>", from: "INBOX", to: "Spam"},
	{sender: "PayPal Service <service@konto-pruefung.example>", from: "INBOX", to: "Spam"},
	{sender: "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", from: "Spam", to: "INBOX"},
	{sender: "Druckerei Sommer <buero@druckerei-sommer.example>", from: "Rechnungen", to: "Archiv", copy: "Töpferhof"}, // as with two labels at Gmail
	{sender: "Epic Games <help@epicgames.com>", from: "INBOX"},
}

func tidyUp(t *ohneTest, port int, token, dataDir string) error {
	api := newDemoAPI(port, token)
	done := func(path string) (seenJob, error) {
		job, err := api.jobDone(path)
		if err != nil {
			err = fmt.Errorf("--abgleich: %s: %w", path, err)
		}
		return job, err
	}
	before, err := api.index()
	if err != nil {
		return err
	}

	for i, m := range demoGone {
		firstServer.AddAt(t, "INBOX", roh(demoGoneFrom+i, demoKonten[0].user, m), time.Now().AddDate(0, 0, -m.tage))
	}
	if err := api.frage("POST", "/api/backup/run", map[string]any{"accounts": "all"}, nil); err != nil {
		return err
	}
	if _, err := done("/api/backup/job"); err != nil {
		return err
	}
	for _, k := range demoKonten {
		name := accounts.DeriveName(k.user)
		if err := errors.Join(os.Remove(backup.KnownFileFor(dataDir, name)), os.Remove(backup.MatchFileFor(dataDir, name)), os.Remove(backup.SyncFileFor(dataDir, name))); err != nil {
			return err
		}
	}

	second := accounts.DeriveName(demoKonten[1].user)
	method := func(m accounts.Method) error {
		return api.frage("PATCH", "/api/konten/"+second, map[string]any{"method": m}, nil)
	}
	if err := method(accounts.SortBackup); err != nil {
		return err
	}
	if err := api.frage("POST", "/api/sorter/run", map[string]any{"account": second, "again": map[string]any{"all": true}}, nil); err != nil {
		return err
	}
	plan, err := done("/api/sorter/job")
	if err != nil {
		return err
	}
	if err := api.indexDone(before); err != nil { // it is updated after the backup, and that comes first
		return fmt.Errorf("--abgleich: %w", err)
	}
	if err := api.frage("POST", "/api/sorter/apply", map[string]any{"dryRunId": plan.DryRunID}, nil); err != nil {
		return err
	}
	if _, err := done("/api/sorter/job"); err != nil {
		return err
	}
	if err := method(accounts.SortServer); err != nil {
		return err
	}

	n, err := moveByHand(t)
	if err != nil {
		return fmt.Errorf("--abgleich: %w", err)
	}
	fmt.Fprintf(os.Stderr, "--abgleich: %d Mails in „%s“ wie im Mailprogramm verschoben, %d alte gibt es nur noch im Backup. Der nächste Lauf gleicht ab und fragt auf der Übersicht und beim Postfach\n",
		n, demoKonten[0].label, len(demoGone))
	return nil
}

func moveByHand(t *ohneTest) (int, error) {
	ctx := context.Background()
	conn, err := imapx.Dial(ctx, firstServer.Credentials(), imapx.Options{Plain: true, Access: imapx.Add | imapx.Move | imapx.Delete})
	if err != nil {
		return 0, err
	}
	defer conn.Logout()
	c := &sorter.IMAP{Conn: conn}
	inbox, err := c.ReadMessages(ctx, "INBOX", "")
	if err != nil {
		return 0, err
	}
	gone := []uint32{}
	for _, m := range inbox {
		for _, g := range demoGone {
			if m.Subject == g.subject {
				gone = append(gone, m.UID)
			}
		}
	}
	if len(gone) != len(demoGone) {
		return 0, fmt.Errorf("%d von %d alten Mails im Posteingang", len(gone), len(demoGone))
	}
	if _, err := (&backup.IMAPClient{Conn: conn}).DeleteByUID(ctx, "INBOX", gone); err != nil {
		return 0, err
	}
	there := map[string]bool{}
	list, err := conn.Mailboxes(ctx)
	if err != nil {
		return 0, err
	}
	for _, mb := range list {
		there[mb.Mailbox] = true
	}
	n := 0
	for _, x := range demoTidied {
		for _, to := range []string{x.to, x.copy} {
			if to != "" && !there[to] {
				firstServer.Create(t, to)
				there[to] = true
			}
		}
		mails, err := c.ReadMessages(ctx, x.from, "")
		if err != nil {
			return n, err
		}
		_, address, _ := strings.Cut(strings.TrimSuffix(x.sender, ">"), "<")
		uids := []uint32{}
		for i, m := range mails {
			if !strings.Contains(m.From, address) {
				continue
			}
			uids = append(uids, m.UID)
			if x.copy != "" {
				firstServer.Add(t, x.copy, string(firstServer.Mails(t, x.from)[i].Raw))
			}
		}
		if len(uids) == 0 {
			return n, fmt.Errorf("keine Mail von %s in %s", x.sender, x.from)
		}
		if x.to == "" {
			_, err = (&backup.IMAPClient{Conn: conn}).DeleteByUID(ctx, x.from, uids)
		} else {
			err = c.Move(ctx, x.from, uids, x.to)
		}
		if err != nil {
			return n, err
		}
		n += len(uids)
	}
	return n, nil
}
