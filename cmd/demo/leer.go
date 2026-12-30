package main

import (
	"context"
	"fmt"
	"math/rand"
	netmail "net/mail"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/discover"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
	"mail-tools/internal/vault"
)

// --leer: a new installation without accounts, to show the assistant (packages/ui/public/einrichtung.js). Its addresses, all
// with the password of the test server:

const (
	fullAccount     = "info@beispiel.de"   // years of mail in the inbox
	secondAccount   = "privat@beispiel.de" // the same senders, fewer mails, and folders of its own: for „Zweites Konto“
	tidyAccount     = newAccount           // one mail, which stays; more arrive later (mehrMails)
	emptyAccount    = "leer@beispiel.de"   // nothing at all
	appAccount      = "app@beispiel.de"    // the provider wants an app password
	imapOffAccount  = "aus@beispiel.de"    // IMAP is switched off
	outlookAccount  = "karla@outlook.com"  // blocked, no server is asked
	gmailAccount    = "karla@gmail.com"    // what Gmail wants, before the password; connecting would ask the real one
	defaultNumber   = 1840                 // mails in the inbox of fullAccount, without --mails
	helloDa         = "da"                 // --hello: set up
	helloFehlt      = "fehlt"              // not set up
	helloAbgebroche = "abbruch"            // the first dialog is cancelled, the next one is not
	helloWartet     = "wartet"             // the first dialog lies behind the browser until it is brought forward
)

// demoHello puts an invented Windows Hello into the vault: the real one is never asked, and no key of it is made or replaced.
func demoHello(v *vault.Vault, art string) error {
	switch art {
	case helloDa, helloFehlt, helloAbgebroche, helloWartet:
	default:
		return fmt.Errorf("--hello %s: %s, %s, %s oder %s", art, helloDa, helloFehlt, helloAbgebroche, helloWartet)
	}
	v.HelloCheck = func() (bool, error) { return art != helloFehlt, nil }
	if art == helloWartet {
		var asked atomic.Bool
		front := make(chan struct{}, 1)
		v.Front = func() bool {
			select {
			case front <- struct{}{}:
			default:
			}
			return true
		}
		v.HelloSign = func(string, bool, string) (string, error) {
			if !asked.Swap(true) {
				fmt.Fprintln(os.Stderr, "Das nachgestellte Windows Hello wartet: „Nach vorn holen“ im Hinweis der Oberfläche bestätigt es")
				<-front
				time.Sleep(1500 * time.Millisecond) // the finger
			}
			return demoSignature, nil
		}
		return nil
	}
	abgebrochen := false
	v.HelloSign = func(string, bool, string) (string, error) {
		time.Sleep(time.Second)
		if art == helloFehlt {
			return "", vault.ErrHelloMissing
		}
		if art == helloAbgebroche && !abgebrochen {
			abgebrochen = true
			return "", vault.ErrHelloCanceled
		}
		return demoSignature, nil
	}
	return nil
}

const demoSignature = "ZGVtbw=="

// leereAuskunft finds the test servers of --leer, and says of Outlook and Gmail what is known without the internet.
func leereAuskunft(t *ohneTest, n int, store *accounts.Store, places *search.PlaceStore) (func(context.Context, string) (discover.Server, error), error) {
	server := map[string]*imaptest.Server{
		fullAccount:    vollesPostfach(t, n),
		secondAccount:  zweitesPostfach(t),
		tidyAccount:    imaptest.Start(t, imaptest.Options{User: tidyAccount}),
		emptyAccount:   imaptest.Start(t, imaptest.Options{User: emptyAccount}),
		changedAccount: veraendertesPostfach(t),
		appAccount:     imaptest.Start(t, imaptest.Options{User: appAccount, Refuse: "Application-specific password required"}),
		imapOffAccount: imaptest.Start(t, imaptest.Options{User: imapOffAccount, Refuse: "Your account is not enabled for IMAP use."}),
	}
	server[tidyAccount].Add(t, "INBOX", roh(0, tidyAccount, mail{1, "Lisa <lisa@example.org>", "Schöne neue Adresse", "Kommt meine Mail an?", false}))
	go mehrMails(t, server[tidyAccount], places)
	// Started again with --dir: the servers have other ports now
	list, err := store.List()
	if err != nil {
		return nil, err
	}
	for _, k := range list {
		if s := server[k.Imap.User]; s != nil {
			if _, err := store.Update(k.Name, accounts.Patch{Imap: &accounts.ImapPatch{Port: float64(s.Port)}}); err != nil {
				return nil, err
			}
		}
	}
	var real discover.Finder
	return func(ctx context.Context, address string) (discover.Server, error) {
		address = strings.ToLower(strings.TrimSpace(address))
		select {
		case <-ctx.Done():
		case <-time.After(700 * time.Millisecond): // about as long as a real one takes
		}
		switch {
		case server[address] != nil:
			return discover.Server{Host: server[address].Host, Port: server[address].Port, Source: discover.Provider}, nil
		case strings.HasSuffix(address, "@beispiel.de"):
			return discover.Server{}, discover.ErrNotFound
		case address == outlookAccount:
			return discover.Server{Host: "outlook.office365.com", Port: 993, Source: discover.Mozilla, OAuth: true}, nil
		case address == gmailAccount:
			return discover.Server{Host: "imap.gmail.com", Port: 993, Source: discover.Mozilla}, nil
		}
		return real.Find(ctx, address)
	}, nil
}

// vollesPostfach: an inbox of some years that nobody tidied up, with a few folders of the owner's (one, „Rechnungen“, fits a target of the rules) and the provider's own „Spam“.
// The folders are named in the language of --lang, the mails are the same.
func vollesPostfach(t *ohneTest, n int) *imaptest.Server {
	s := imaptest.Start(t, imaptest.Options{User: fullAccount, Junk: "Spam"})
	family, invoices := "Familie", "Rechnungen"
	folders := []string{"Spam", family, "Reisen", "Steuer", "Benachrichtigungen", invoices}
	if lang.Current() == lang.English {
		family, invoices = "Family", "Invoices"
		folders = []string{"Spam", family, "Travel", "Tax", "Notifications", invoices}
	}
	for _, o := range folders {
		s.Create(t, o)
	}
	for i, m := range []mail{ // sorted by hand: suggested for new ones, and these stay as they are
		{700, "Stadtwerke Lindenau <service@stadtwerke-lindenau.example>", "Ihre Jahresrechnung Strom", "Anbei die Abrechnung.", false},
		{410, "Pinguin Druck GmbH <service@pinguindruck.de>", "Ihre Rechnung 8 von Pinguin Druck", "Vielen Dank für Ihren Auftrag.", false},
		{190, "Glaserei Brandt <buero@glaserei-brandt.example>", "Rechnung Nr. 2214", "Zahlbar in 14 Tagen.", false},
	} {
		s.Add(t, invoices, roh(10+i, fullAccount, m))
	}
	s.Add(t, family, roh(1, fullAccount, mail{20, "Oma <oma@example.org>", "Wie geht es dir?", "Kommst du am Sonntag zum Kaffee?", false}))
	fuelle(t, s, fullAccount, n-len(demoKnown))
	// Whom the owner knows before the first backup: Anna by a sent mail, the parcel shop by the invoice of its firm. Without that both of their mails
	// would go to the spam, as the other two of demoKnown do.
	geschrieben(t, s, fullAccount, "Anna Berger <anna.berger@example.org>", "Lisa <lisa@example.org>", "Kanzlei Hansen <kanzlei@example.org>")
	s.Add(t, invoices, roh(21, fullAccount, mail{420, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Rechnung 2207: Drehscheibe", "Vielen Dank für Ihren Einkauf.", false}))
	for i, m := range demoKnown {
		s.Add(t, "INBOX", rohNeu(30+i, fullAccount, m.results+m.header, m.mail))
	}
	return s
}

// zweitesPostfach: a second account of the same owner. None of its folders fits a target of the rules.
func zweitesPostfach(t *ohneTest) *imaptest.Server {
	s := imaptest.Start(t, imaptest.Options{User: secondAccount})
	s.Create(t, "Urlaub")
	s.Add(t, "Urlaub", roh(1, secondAccount, mail{200, "Lisa <lisa@example.org>", "Packliste", "Denk an die Regenjacke.", false}))
	geschrieben(t, s, secondAccount, "Lisa <lisa@example.org>")
	fuelle(t, s, secondAccount, 260)
	return s
}

// geschrieben: whom the owner writes to. Without these mails nobody is known, and „Braucht dich“ would ask for rules for people.
func geschrieben(t *ohneTest, s *imaptest.Server, account string, to ...string) {
	sent := "Gesendet"
	if lang.Current() == lang.English {
		sent = "Sent"
	}
	s.Create(t, sent)
	for i, a := range to {
		s.Add(t, sent, roh(50+i, a, mail{3 + 8*i, "Karla Sommer <" + account + ">", "Re: Danke!", "Vielen Dank, ich melde mich am Montag.", false}))
	}
}

// fuelle puts n mails of the last four years into the inbox.
func fuelle(t *ohneTest, s *imaptest.Server, account string, n int) {
	arten := []struct {
		oft  int
		mail // %d in the subject: a number
	}{
		{10, mail{from: "REWE eBon <ebon@rewe.de>", subject: "Dein REWE eBon vom %d.10."}},
		{7, mail{from: "DHL Paket <noreply@dhl.de>", subject: "Ihr Paket %d kommt heute"}},
		{5, mail{from: "Epic Games <help@epicgames.com>", subject: "Dein Beleg %d von Epic Games"}},
		{4, mail{from: "Pinguin Druck GmbH <service@pinguindruck.de>", subject: "Ihre Rechnung %d von Pinguin Druck"}},
		{14, mail{from: "IKEA Family <family@email.ikea.de>", subject: "Neu im Sortiment, Ausgabe %d"}},
		{11, mail{from: "Bosch Hausgeräte <info@bosch-home.com>", subject: "Jetzt -20 %% im Shop, Woche %d"}},
		{6, mail{from: "Mein Grundeinkommen <news@mein-grundeinkommen.de>", subject: "Update %d"}},
		{4, mail{from: "PayPal <service@paypal.de>", subject: "Sie haben eine Zahlung erhalten (%d)"}},
		{3, mail{from: "Trading 212 <info@trading212.com>", subject: "Dein Monatsbericht %d"}},
		{9, mail{from: "Karla Sommer <notifications@github.com>", subject: "Re: [werkstatt/kursplan] Druckansicht (PR #%d)"}},
		{6, mail{from: "Proxmox VE <root@pve.beispiel.de>", subject: "vzdump backup status, Meldung %d: backup successful"}},
		{4, mail{from: "LinkedIn <invitations@linkedin.com>", subject: "Einladung %d wurde angenommen"}},
		{3, mail{from: "Casino Royal <bonus@casino-royal.example>", subject: "Nur heute: %d Freispiele"}},
		{2, mail{from: "PayPal Service <service@konto-pruefung.example>", subject: "Ihr Konto wurde eingeschränkt"}},
		{6, mail{from: "Anna Berger <anna.berger@example.org>", subject: "Rückfrage %d zum Workshop"}},
		{5, mail{from: "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", subject: "Kurs %d: noch zwei Plätze"}},
		{4, mail{from: "Lisa <lisa@example.org>", subject: "Fotos vom Wochenende"}},
		{3, mail{from: "Steuerbüro Hansen <kanzlei@example.org>", subject: "Unterlagen %d für die Steuererklärung"}},
	}
	var reihe []mail
	for _, a := range arten {
		for range a.oft {
			reihe = append(reihe, a.mail)
		}
	}
	z := rand.New(rand.NewSource(7)) // the same mailbox at every start
	for i := range n {
		m := reihe[z.Intn(len(reihe))]
		m.tage, m.text = (n-i)*4*365/n, "Beispieltext."
		if strings.Contains(m.subject, "%d") {
			m.subject = fmt.Sprintf(m.subject, 1+z.Intn(28))
		}
		var flags []imap.Flag
		if m.stern = z.Intn(150) == 0; m.stern {
			flags = append(flags, imap.FlagFlagged)
		}
		raw := roh(100+i, account, m)
		if account == secondAccount { // its provider notes nothing about the senders, but they sign
			a, _ := netmail.ParseAddress(m.from)
			raw = zugestellt(demoHostSilent, false, 100+i, account, domain(a.Address), pdfMail{mail: m})
		}
		s.Add(t, "INBOX", raw, flags...)
	}
}

// demoAutostart stands in for the start with Windows, which a demo must not set up.
type demoAutostart struct{ on atomic.Bool }

func (a *demoAutostart) Status() (bool, string, error) { return a.on.Load(), "", nil }
func (a *demoAutostart) Set(on bool) error             { a.on.Store(on); return nil }

func leerHinweis() {
	fmt.Fprintf(os.Stderr, "Neue Installation, Passwort überall %s: %s (volles Postfach), %s (als zweites Konto), %s (nichts zu sortieren), %s (leer), %s (will ein App-Passwort), %s (IMAP ausgeschaltet), %s und %s (was der Anbieter verlangt)\n",
		imaptest.Password, fullAccount, secondAccount, tidyAccount, emptyAccount, appAccount, imapOffAccount, outlookAccount, gmailAccount)
	fmt.Fprintf(os.Stderr, "Wer die Absender prüft: bei %s der Anbieter, bei %s Mail-Tools, bei %s nur teilweise, weil der Anbieter die Mails verändert, bei %s erst nach mehr Mails; die kommen %s später\n",
		fullAccount, secondAccount, changedAccount, tidyAccount, moreMailsAfter)
}
