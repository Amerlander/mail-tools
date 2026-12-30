package main

import (
	"fmt"
	netmail "net/mail"
	"os"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
)

// Who checks the senders (search.WhoChecks), a case for each account: the first one is at a provider Mail-Tools knows, the second one at one
// that notes nothing (demoHosts, demoHostSilent). newAccount has too few mails to tell, until more arrive. With --leer there is also one
// whose provider changes the mails.

const (
	demoHostNoting  = "mx.neupost.example"                                      // of newAccount: notes what it finds
	demoHostChanges = "mx.werbepost.example"                                    // of changedAccount
	changedAccount  = "werbepost@beispiel.de"                                   // with --leer
	moreMailsAfter  = 20 * time.Second                                          // after Mail-Tools has found too few in newAccount
	demoNewFrom     = 2_000_000                                                 // number of the first of them
	addedLine       = "\r\nGesendet mit Werbepost, dem Postfach mit Extra.\r\n" // what the provider of changedAccount puts below every mail
)

// zugestellt: a mail as a provider's server delivers it. signer: whose signature it carries, "" for none; noted: with the provider's word on it.
func zugestellt(host string, noted bool, n int, account, signer string, m pdfMail) string {
	raw, result := roh(n, account, m.mail), "dkim=none"
	if m.pdf != nil {
		raw = rohPDF(n, account, m)
	}
	if signer != "" {
		raw, result = demoDNS.Sign(raw, signer), "dkim=pass header.d="+signer
	}
	if noted {
		raw = "Authentication-Results: " + host + "; " + result + "; spf=pass smtp.mailfrom=a@out.example\r\n" + raw
	}
	return fmt.Sprintf("Received: from out.example (out.example [192.0.2.99]) by %s with ESMTPS id C%d; %s\r\n",
		host, n, time.Now().AddDate(0, 0, -m.tage).Format(time.RFC1123Z)) + raw
}

// echte: mails signed by the domains of their senders, times each
func echte(times int) (out []mail) {
	for i := range times {
		for _, m := range demoChecked {
			if a, _ := netmail.ParseAddress(m.from); m.disturbed || m.signer != domain(a.Address) {
				continue
			}
			x := m.mail
			if i > 0 {
				x.subject = demoOlder[(i-1)%len(demoOlder)].subject
			}
			out = append(out, x)
		}
	}
	return out
}

// mehrMails: once Mail-Tools has found too few mails in newAccount, more arrive there, so that its next run knows who checks.
func mehrMails(t *ohneTest, s *imaptest.Server, places *search.PlaceStore) {
	for {
		if l, err := places.Get(accounts.DeriveName(newAccount)); err == nil && l.State == search.NotesFew {
			break
		}
		time.Sleep(time.Second)
	}
	time.Sleep(moreMailsAfter)
	list := echte(3)
	for i, m := range list {
		a, _ := netmail.ParseAddress(m.from)
		m.tage = 0
		s.Add(t, "INBOX", zugestellt(demoHostNoting, true, demoNewFrom+i, newAccount, domain(a.Address), pdfMail{mail: m}))
	}
	fmt.Fprintf(os.Stderr, "%s: %d neue Mails sind angekommen. Nach dem nächsten Synchronisieren steht fest, wer dort die Absender prüft.\n", newAccount, len(list))
}

// veraendertesPostfach: every mail was signed, and then its provider put a line below it.
func veraendertesPostfach(t *ohneTest) *imaptest.Server {
	s := imaptest.Start(t, imaptest.Options{User: changedAccount})
	for i, m := range echte(3) {
		a, _ := netmail.ParseAddress(m.from)
		s.Add(t, "INBOX", zugestellt(demoHostChanges, false, 100+i, changedAccount, domain(a.Address), pdfMail{mail: m})+addedLine)
	}
	return s
}
