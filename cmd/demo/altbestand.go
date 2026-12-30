package main

import (
	"fmt"
	"os"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
)

// --altbestand: --methoden, with mails of the last seven years in each of the three mailboxes, for the deletion period („Auf dem Server behalten“). Some have
// a star, so they stay on the server whatever the period.

const (
	oldStockFrom  = 20000 // their numbers
	oldStockEvery = 17    // days between two of them
	oldStockYears = 7
	oldStockStar  = 25 // every so many has a star
)

var oldStockMails = []mail{
	{0, "Mira Holt <mira.holt@example.org>", "Notizen aus der Werkstattrunde", "Hier sind die Notizen von gestern.", false},
	{0, "Jonas Reuter <jonas.reuter@example.org>", "Fotos vom Kurs", "Die besten habe ich ausgesucht.", false},
	{0, "Mira Holt <mira.holt@example.org>", "Frage zum Brennplan", "Passt der Donnerstag noch?", false},
	{0, "Jonas Reuter <jonas.reuter@example.org>", "Schlüssel für das Lager", "Er liegt im Büro.", false},
}

var clubServer *imaptest.Server // that of the third account (addBackedUp)

// oldStock goes before the first backup.
func oldStock(t *ohneTest) {
	n := 0
	for i, s := range []*imaptest.Server{firstServer, secondServer, clubServer} {
		user := append([]string{demoKonten[0].user, demoKonten[1].user}, clubAccount)[i]
		for day := oldStockYears * 365; day > 60; day -= oldStockEvery {
			m := oldStockMails[n%len(oldStockMails)]
			m.tage = day
			var flags []imap.Flag
			if n%oldStockStar == 0 {
				flags = append(flags, imap.FlagFlagged)
			}
			s.AddAt(t, "INBOX", roh(oldStockFrom+n, user, m), time.Now().AddDate(0, 0, -day), flags...)
			n++
		}
	}
	fmt.Fprintf(os.Stderr, "--altbestand: %d alte Mails in drei Postfächern, jede %d. mit Stern. Unter „Postfächer“ bei der Methode „Auf dem Server behalten“ wählen\n", n, oldStockStar)
}

// sayOldStock: in English.
func sayOldStock(sayMail func(*mail)) {
	for i := range oldStockMails {
		sayMail(&oldStockMails[i])
	}
}
