package search

import (
	"strings"
	"testing"
	"time"
)

func TestOrigin(t *testing.T) {
	note := func(s string) string { return netcupTop + "Authentication-Results: mx2f44; " + s + "\n" + from }
	const org = "bank.example"
	for _, c := range []struct {
		name, host, mail string
		want             Origin
	}{
		{"confirmed", netcup, note("dkim=pass header.d=bank.example"), Origin{OriginConfirmed, org, "", ""}},
		{"unsigned", netcup, note("dkim=none; spf=pass smtp.mailfrom=a@bank.example"), Origin{OriginUnconfirmed, org, WhyUnsigned, ""}},
		{"signed by a service", netcup, note("dkim=pass header.d=out.mailer.example; spf=pass smtp.mailfrom=x@mailer.example"), Origin{OriginUnconfirmed, org, WhyForeign, "mailer.example"}},
		{"what follows SPF may be the sender's words", netcup, note("spf=pass smtp.mailfrom=x; dkim=pass header.d=mailer.example"), Origin{OriginUnconfirmed, org, WhyUnsigned, ""}},
		{"wrong server", netcup, note("dkim=none; spf=softfail smtp.mailfrom=a@bank.example"), Origin{OriginFailed, org, WhyServer, ""}},
		{"broken signature", netcup, note("dkim=fail header.d=bank.example; spf=pass smtp.mailfrom=a@bank.example"), Origin{OriginFailed, org, WhySignature, ""}},
		{"DMARC says more than SPF", gmail, gmailTop + "Authentication-Results: mx.google.com; spf=fail smtp.mailfrom=x@evil.example; dmarc=fail header.from=bank.example\n" + from, Origin{OriginFailed, org, WhyPolicy, ""}},
		{"no note", netcup, netcupTop + from, Origin{OriginUnchecked, org, "", ""}},
		{"note of the sender", netcup, netcupTop + "X-Other: x\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, Origin{OriginUnchecked, org, "", ""}},
		{"unknown provider", "imap.example.org", note("dkim=none"), Origin{OriginUnchecked, org, "", ""}},
	} {
		if got := originOf(headerLines([]byte(strings.ReplaceAll(c.mail, "\n", "\r\n"))), providerFor(c.host), "info@bank.example"); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestSenders(t *testing.T) {
	fx := newFileFixture(t)
	const ich = "Ich <ich@example.net>"
	add := func(folder, name, from, to string, days int) string {
		raw := eml(emlOpts{from: from, to: to, subject: name, msgid: name + "@x", date: time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z)})
		return writeMail(t, fx.dataDir, kontoA, folder, name, raw)
	}
	senders := func() *Senders {
		t.Helper()
		fx.index("aktualisieren")
		x, err := fx.s.Senders(kontoA, []string{"Ich@example.net"}, []string{"Unbestätigt"})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	contacts := func(accounts ...string) *Contacts {
		t.Helper()
		c, err := fx.s.Contacts(accounts)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := contacts(); c.Covers(kontoA) || c.WroteTo("a@haus.example") {
		t.Error("contacts before the first index")
	}
	add("Lesen", "old", "Haus <a@haus.example>", ich, 40)
	if x := senders(); x != nil {
		t.Fatal("without sent mail nobody is known, so nobody may count as new")
	}
	if c := contacts(); !c.Covers(kontoA) || c.WroteTo("a@haus.example") {
		t.Error("nothing sent: the account is covered, and nobody was written to")
	}
	add("Sent", "sent", ich, "Anna <anna@gmail.com>, Bernd <bernd@werk.example>", 400)
	add("Lesen", "new", "Neu <a@neu.example>", ich, 3)
	add("INBOX", "inbox", "Liegt <a@liegt.example>", ich, 400)
	add("Spam", "spam", "Spam <a@spam.example>", ich, 400)
	add("INBOX/Unbestätigt", "aside", "Beiseite <a@beiseite.example>", ich, 400)
	x := senders()
	if x == nil {
		t.Fatal("no senders")
	}
	// Contacts are only the addresses themselves, not everybody else there and nobody whose mails are filed
	c := contacts()
	for address, want := range map[string]bool{"ANNA@gmail.com": true, "bernd@werk.example": true, "eva@werk.example": false, "a@haus.example": false, "": false} {
		if got := c.WroteTo(address); got != want {
			t.Errorf("%s: written to %v", address, got)
		}
	}
	if !contacts(kontoA).WroteTo("anna@gmail.com") || contacts("anderes_konto").WroteTo("anna@gmail.com") || c.Covers("anderes_konto") {
		t.Error("contacts of single accounts")
	}
	for from, want := range map[string]bool{
		"Haus <b@mail.haus.example>":       false, // filed long ago: the domain counts
		"Anna <ANNA@gmail.com>":            false, // written to
		"Eva <eva@gmail.com>":              true,  // the same provider says nothing
		"Eva <eva@werk.example>":           false,
		"Neu <a@neu.example>":              true, // filed only days ago
		"Liegt <a@liegt.example>":          true, // never filed
		"Spam <a@spam.example>":            true,
		"X <a@beiseite.example>":           true,
		"NAS <root@nas.lan>":               false, // a machine at home
		"Ich <ich@example.net>":            false, // that is Own
		"ohne Adresse":                     false,
		"A <a@x.example>, B <b@y.example>": false,
	} {
		if got := x.Stranger(from); got != want {
			t.Errorf("%s: stranger %v", from, got)
		}
	}
	// Known claims something of a sender, so nobody gets the benefit of the doubt
	for from, want := range map[string]bool{
		"Anna <ANNA@gmail.com>":  true,
		"Eva <eva@werk.example>": true,
		"Eva <eva@gmail.com>":    false,
		"Neu <a@neu.example>":    false,
		"Ich <ich@example.net>":  false,
		"ohne Adresse":           false,
	} {
		if got := x.Known(from); got != want {
			t.Errorf("%s: known %v", from, got)
		}
	}
	if !x.Own("Ich <ICH@example.net>") || x.Own("Ich <ich@example.org>") {
		t.Error("own addresses")
	}
	x.Wrote("Neu <a@neu.example>, , info@example.net")
	if x.Stranger("Neu <b@neu.example>") {
		t.Error("written to since the index was updated")
	}
	if x, err := fx.s.Senders("anderes_konto", nil, nil); x != nil || err != nil {
		t.Errorf("an account that is not backed up: %v %v", x, err)
	}
}
