package server

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// Who checks the senders of an account (search.WhoChecks), as the assistant and the list of accounts say it.

// checksOf an account: a word for the case and whether the provider changes the mails
func checksOf(t *testing.T, h *Server) string {
	t.Helper()
	k := hol[struct{ Accounts []kontoOut }](t, h, "GET", "/api/konten", "", 200).Accounts[0]
	return fmt.Sprint(k.Senders.By, " ", k.Senders.Changed)
}

// withSenders gives a server a search that checks senders, with the keys of dns.
func withSenders(t *testing.T, h *Server, data string, dns *sendertest.DNS) {
	dir := t.TempDir()
	h.s.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Hosts: h.s.Accounts.Hosts,
		SenderChecks: sendercheck.Open(filepath.Join(dir, sendercheck.FileName)), KeyLookup: dns.Lookup, SenderNotes: search.OpenPlaces(filepath.Join(dir, search.PlacesFile))})
	t.Cleanup(h.s.Search.Close)
}

// arrive puts 24 new mails of 8 domains into the inbox, signed, with a note of the provider or not, and with what it adds to them.
func arrive(t *testing.T, s *imaptest.Server, dns *sendertest.DNS, noted bool, added string) {
	for i := range 24 {
		d := fmt.Sprintf("d%d.example", i%8)
		m := dns.Sign(mailRaw(200+i, "Jemand <a@"+d+">", "Hallo"), d)
		if noted {
			m = "Authentication-Results: mx.provider.example; dkim=pass header.d=" + d + "\r\n" + m
		}
		s.Add(t, "INBOX", "Received: from out.example (out.example [198.51.100.7]) by mx.provider.example; "+time.Now().Add(-time.Hour).Format(time.RFC1123Z)+"\r\n"+m+added)
	}
}

func TestErsterBlickWerPrueft(t *testing.T) {
	for _, c := range []struct {
		name, added string
		mails       bool
		noted, down bool
		want        string
	}{
		{name: "the provider notes it", mails: true, noted: true, want: "provider false"},
		{name: "no note", mails: true, want: "self false"},
		{name: "no note, and the mails are changed", mails: true, added: "Werbung\r\n", want: "self true"},
		{name: "one mail", want: "few false"},
		{name: "the DNS is out of reach", mails: true, noted: true, down: true, want: " false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, s, dns := leererServer(t, true, signiert), imaptest.Start(t, imaptest.Options{}), sendertest.New()
			withSenders(t, h, t.TempDir(), dns)
			s.Add(t, "INBOX", mailRaw(1, "Oma <oma@example.org>", "Wie geht es dir?"))
			if c.mails {
				arrive(t, s, dns, c.noted, c.added)
			}
			for i := range 8 {
				dns.Disturb(fmt.Sprintf("d%d.example", i), c.down)
			}
			st := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200)
			if st.Account.Senders.By != "" {
				t.Errorf("known before the first look: %+v", st.Account.Senders)
			}
			zaehle(t, h)
			st = hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
			if got := fmt.Sprint(st.Account.Senders.By, " ", st.Account.Senders.Changed); got != c.want || checksOf(t, h) != c.want {
				t.Errorf("assistant %q, accounts %q, want %q", got, checksOf(t, h), c.want)
			}
			for _, m := range s.Mails(t, "INBOX") {
				if slices.Contains(m.Flags, imap.FlagSeen) {
					t.Fatal("a mail was marked as read")
				}
			}
			if c.down { // the next count finds out
				for i := range 8 {
					dns.Disturb(fmt.Sprintf("d%d.example", i), false)
				}
				if zaehle(t, h); checksOf(t, h) != "provider false" {
					t.Errorf("with the DNS back: %s", checksOf(t, h))
				}
			}
		})
	}
}

// An account added in the settings: known after its first run, and what is learned later follows.
func TestKontenWerPrueft(t *testing.T) {
	h, data := backupServer(t)
	dns, s := sendertest.New(), testPostfach(t)
	withSenders(t, h, data, dns)
	konto(t, h, s.Port)
	if got := checksOf(t, h); got != " false" {
		t.Errorf("before the first run: %q", got)
	}
	sichere := func() {
		t.Helper()
		start(t, h, "/api/backup/run", `{}`)
		warteAuf(t, h, "/api/backup/job")
		warteIndex(t, h)
	}
	if sichere(); checksOf(t, h) != "few false" {
		t.Errorf("after the first backup: %q", checksOf(t, h))
	}
	arrive(t, s, dns, true, "")
	if sichere(); checksOf(t, h) != "provider false" {
		t.Errorf("with enough mails: %q", checksOf(t, h))
	}
}

// An account that is only sorted, and whose mails give no reason to ask where they come from, is looked at all the same.
func TestNurSortierenWerPrueft(t *testing.T) {
	h, data := backupServer(t)
	dns, s := sendertest.New(), testPostfach(t)
	withSenders(t, h, data, dns)
	konto(t, h, s.Port)
	arrive(t, s, dns, false, "")
	if probelauf(t, h); checksOf(t, h) != "self false" {
		t.Errorf("after a dry run: %q", checksOf(t, h))
	}
}
