package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// --altbestand: --methoden, with mails of the last twelve years in each of the three mailboxes, for the periods („Wie lange Mails bleiben“) and „Alter und
// Speicherplatz“. Some have a star, so they stay on the server whatever the period, and some a picture, so that they take space.

const (
	oldStockFrom  = 20000 // their numbers
	oldStockEvery = 23    // days between two of them
	oldStockYears = 12
	oldStockStar  = 25 // every so many has a star

	oldStockGoneFrom = 5 // years: what is older is no longer on the server
)

var oldStockMails = []mail{
	{0, "Mira Holt <mira.holt@example.org>", "Notizen aus der Werkstattrunde", "Hier sind die Notizen von gestern.", false},
	{0, "Jonas Reuter <jonas.reuter@example.org>", "Fotos vom Kurs", "Die besten habe ich ausgesucht.", false},
	{0, "Mira Holt <mira.holt@example.org>", "Frage zum Brennplan", "Passt der Donnerstag noch?", false},
	{0, "Jonas Reuter <jonas.reuter@example.org>", "Schlüssel für das Lager", "Er liegt im Büro.", false},
}

var clubServer *imaptest.Server // that of the third account (addBackedUp)

const oldStockPhotos = 1 // of oldStockMails: has a picture

// noisyPhotos: pictures of different sizes that open like any other, of coloured noise, which no format makes small.
func noisyPhotos() (out [][]byte) {
	r := rand.New(rand.NewPCG(4711, 1))
	for width := 300; width <= 1100; width += 160 {
		img := image.NewRGBA(image.Rect(0, 0, width, width*2/3))
		for i := range img.Pix {
			img.Pix[i] = byte(r.IntN(256)) | 0x80
		}
		var b bytes.Buffer
		jpeg.Encode(&b, img, nil) // into memory, it cannot fail
		out = append(out, b.Bytes())
	}
	return out
}

// oldStock goes before the first backup.
func oldStock(t *ohneTest) {
	n, photos := 0, noisyPhotos()
	for i, s := range []*imaptest.Server{firstServer, secondServer, clubServer} {
		user := append([]string{demoKonten[0].user, demoKonten[1].user}, clubAccount)[i]
		for day := oldStockYears * 365; day > 60; day -= oldStockEvery {
			m := oldStockMails[n%len(oldStockMails)]
			m.tage = day
			var flags []imap.Flag
			if n%oldStockStar == 0 {
				flags = append(flags, imap.FlagFlagged)
			}
			raw := roh(oldStockFrom+n, user, m)
			if m.subject == oldStockMails[oldStockPhotos].subject {
				raw = rohPDF(oldStockFrom+n, user, pdfMail{name: "Kurs.jpg", pdf: photos[(day*7)%len(photos)], mail: m})
			}
			s.AddAt(t, "INBOX", raw, time.Now().AddDate(0, 0, -day), flags...)
			n++
		}
	}
	fmt.Fprintf(os.Stderr, "--altbestand: %d alte Mails in drei Postfächern, jede %d. mit Stern. Unter „Backup“ bei „Wie lange Mails bleiben“ einen Zeitraum wählen\n", n, oldStockStar)
}

// oldStockGone: somebody deleted the oldest ones in the mail program, all but those with a star, so they are only in the backup. It knows that already, as it does
// after a full match: the question of the last place comes as soon as there is a period.
func oldStockGone(t *ohneTest, port int, token, dataDir string) error {
	limit, n := time.Now().AddDate(-oldStockGoneFrom, 0, 0), 0
	for _, s := range []*imaptest.Server{firstServer, secondServer, clubServer} {
		k, err := deleteBefore(s, limit)
		if err != nil {
			return fmt.Errorf("--altbestand: %w", err)
		}
		n += k
	}
	files, _ := filepath.Glob(backup.ThereFileFor(dataDir, "*")) // without a period nobody reads them
	for _, f := range files {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	api := newDemoAPI(port, token)
	period := func(months int) error {
		return api.frage("PUT", "/api/backup/copy", map[string]any{"lastMonths": months}, nil)
	}
	if err := period(12 * oldStockGoneFrom); err != nil { // only then a sync looks what is still there
		return err
	}
	if err := api.frage("POST", "/api/backup/run", map[string]any{"accounts": "all"}, nil); err != nil {
		return err
	}
	if _, err := api.jobDone("/api/backup/job"); err != nil {
		return fmt.Errorf("--altbestand: %w", err)
	}
	if err := period(0); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "--altbestand: %d Mails, die älter als %d Jahre sind, gibt es nur noch im Backup. Mit einem kürzeren Zeitraum am letzten Ort (in der zweiten Kopie, ohne sie auf diesem Rechner) fragt die Übersicht nach ihnen\n",
		n, oldStockGoneFrom)
	return nil
}

func deleteBefore(s *imaptest.Server, limit time.Time) (int, error) {
	ctx := context.Background()
	conn, err := imapx.Dial(ctx, s.Credentials(), imapx.Options{Plain: true, Access: imapx.Delete})
	if err != nil {
		return 0, err
	}
	defer conn.Logout()
	mails, err := (&sorter.IMAP{Conn: conn}).ReadMessages(ctx, "INBOX", "")
	if err != nil {
		return 0, err
	}
	var uids []uint32
	for _, m := range mails {
		if m.Date != nil && m.Date.Before(limit) && !m.Flagged() {
			uids = append(uids, m.UID)
		}
	}
	return (&backup.IMAPClient{Conn: conn}).DeleteByUID(ctx, "INBOX", uids)
}

// sayOldStock: in English.
func sayOldStock(sayMail func(*mail)) {
	for i := range oldStockMails {
		sayMail(&oldStockMails[i])
	}
}
