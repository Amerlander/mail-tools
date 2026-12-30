package search

import (
	"fmt"
	"testing"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

// The general rules on mails whose sender the owner knows or not.
func TestSpares(t *testing.T) {
	rs, err := rules.Source{FS: rulestest.FS}.Load("")
	if err != nil {
		t.Fatal(err)
	}
	const (
		dhl     = "DHL Paketshop Müller <laden@paketshop-mueller.example>"
		ikea    = "IKEA Montage Schulz <schulz@montage-schulz.example>"
		lena    = "Lena Weber (Spotify) <lena.weber@posteo.example>"
		notary  = "Notariat Brandt <kanzlei@notar-brandt.example>"
		will    = "Es geht um die Erbschaft Ihres Onkels. Behandeln Sie die Unterlagen bis zum Termin bitte streng vertraulich."
		me      = "Spotify Mira <mira@toepferei-holt.example>"
		kiln    = "Spotify Ofen <ofen@toepferei-holt.example>"
		brand   = "phishing-marke-fremde-domain"
		inherit = "inhalt-betrug-erbschaft-gewinn"
	)
	x := Knowing(dhl, ikea, lena, notary, kiln)
	x.own["mira@toepferei-holt.example"] = true
	for _, c := range []struct {
		name, from, origin, body string
		x                        *Senders
		rule, spared             string
	}{
		{"known", dhl, rules.OriginConfirmed, "", x, "", brand},
		{"known", ikea, rules.OriginConfirmed, "", x, "", brand},
		{"known", lena, rules.OriginConfirmed, "", x, "", brand},
		{"known, by the text", notary, rules.OriginConfirmed, will, x, "", inherit},
		{"known, small firms do not sign", dhl, rules.OriginUnsigned, "", x, "", brand},
		{"known, nobody could tell", dhl, rules.OriginUnchecked, "", x, "", brand},
		{"known, but the check failed", dhl, rules.OriginFailed, "", x, brand, ""},
		{"known, but the check failed, by the text", notary, rules.OriginFailed, will, x, inherit, ""},
		{"stranger", dhl, rules.OriginConfirmed, "", Knowing(ikea), brand, ""},
		{"stranger, by the text", notary, rules.OriginConfirmed, will, Knowing(ikea), inherit, ""},
		{"nobody can tell who is known", dhl, rules.OriginConfirmed, "", nil, brand, ""},
		{"own address", me, rules.OriginConfirmed, "", x, brand, ""},
		{"own domain, confirmed", kiln, rules.OriginConfirmed, "", x, "", brand},
		{"own domain, not confirmed", kiln, rules.OriginUnsigned, "", x, brand, ""},
		{"own domain, nobody could tell", kiln, rules.OriginUnchecked, "", x, brand, ""},
	} {
		m := &rules.Message{From: c.from, Subject: "Hallo", Headers: map[string]string{}, Origin: c.origin}
		if c.body != "" {
			m.Excerpt(c.body)
		}
		r, spared := c.x.Classify(rs, m, "INBOX")
		if id(r) != c.rule || id(spared) != c.spared {
			t.Errorf("%s: %s: rule %q, passed over %q", c.name, c.from, id(r), id(spared))
		}
	}
}

func id(r *rules.Rule) string {
	if r == nil {
		return ""
	}
	return r.ID
}

// What is a decision about just this sender applies to somebody known too; and past a rule that does not count the next one has its turn.
func TestSparesDecisions(t *testing.T) {
	v, err := jsonx.Parse([]byte(`{ "rules": [
		{ "id": "names", "folder": "spamWerbung", "when": { "all": [{ "from": ["news@werbung.shop.example", "Riesenshop"] }, { "not": { "subject": "Bestellung" } }] } },
		{ "id": "word", "folder": "spamWerbung", "when": { "subject": "Gewinn" } },
		{ "id": "brand", "folder": "spamPhishing", "when": { "from": "/^[^<]*spotify/i" } },
		{ "id": "news", "folder": "lesen", "when": { "header": { "list-unsubscribe": "/./" } } },
		{ "id": "text", "folder": "spamPhishing", "when": { "body": "gewinn" } },
		{ "id": "text-later", "folder": "dev", "when": { "body": "protokoll", "links": "other" } }
	] }`))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.CompileFile(v, "common/test.json", rulestest.Folders)
	if err != nil {
		t.Fatal(err)
	}
	const shop, friend = "Riesenshop <news@werbung.shop.example>", "Riesenshop Fan <f@friend.example>"
	x := Knowing(shop, friend, "Spotify Fan <s@fan.example>")
	mail := func(from, subject, news, body string) *rules.Message {
		m := &rules.Message{From: from, Subject: subject, Headers: map[string]string{"list-unsubscribe": news}, Origin: rules.OriginConfirmed}
		if body != "" {
			m.Excerpt(body)
		}
		return m
	}
	for _, c := range []struct {
		name         string
		m            *rules.Message
		rule, spared string
	}{
		{"by the address of the sender", mail(shop, "Angebot", "", ""), "names", ""},
		{"by the name alone", mail(friend, "Angebot", "", ""), "", "names"},
		{"by the subject", mail(shop, "Bestellung und Gewinn", "", ""), "", "word"},
		{"another rule after it", mail("Spotify Fan <s@fan.example>", "Hallo", "<https://x.example>", ""), "news", "brand"},
		{"two of them", mail("Spotify Fan <s@fan.example>", "Gewinn", "", "Gewinn"), "", "word"},
		{"a content rule after it", mail(friend, "Gewinn", "", "Gewinn im Protokoll [hier](https://x.example)"), "text-later", "names"},
	} {
		if r, spared := x.Classify(rs, c.m, "INBOX"); id(r) != c.rule || id(spared) != c.spared {
			t.Errorf("%s: rule %q, passed over %q", c.name, id(r), id(spared))
		}
	}

	// the owner's own rule, and one of a group that is off: it holds back only what it would move if it were on
	for _, r := range rs {
		r.Own = r.ID == "word"
		r.Off = r.ID == "brand"
	}
	if r, spared := x.Classify(rs, mail(shop, "Gewinn, Bestellung", "", ""), "INBOX"); id(r) != "word" || spared != nil {
		t.Errorf("own rule: %q, %q", id(r), id(spared))
	}
	if r, spared := x.Classify(rs, mail("Spotify Fan <s@fan.example>", "Hallo", "<https://x.example>", ""), "INBOX"); id(r) != "news" || id(spared) != "brand" {
		t.Errorf("group that is off: %q, %q", id(r), id(spared))
	}

	// Links further down are read for the rule that comes after the one passed over
	m := mail("Spotify Fan <s@fan.example>", "Hallo", "", "Gewinn im Protokoll")
	m.LinksCut = true
	if !x.AsksLinks(rs, m, "INBOX") || Knowing().AsksLinks(rs, m, "INBOX") {
		t.Error("links")
	}
}

// Passed names every rule for spam a mail shows a sign for and that does not count, up to the first rule that would sort it.
func TestPassed(t *testing.T) {
	v, err := jsonx.Parse([]byte(`{ "rules": [
		{ "id": "brand", "folder": "spamPhishing", "when": { "from": "/^[^<]*DHL/" } },
		{ "id": "word", "folder": "spamPhishing", "when": { "subject": "Gewinn" } },
		{ "id": "bill", "folder": "rechnungen", "when": { "subject": "Rechnung" } },
		{ "id": "late", "folder": "spamPhishing", "when": { "subject": "sofort" } },
		{ "id": "text", "folder": "spamPhishing", "when": { "body": "erbschaft" } }
	] }`))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.CompileFile(v, "common/test.json", rulestest.Folders)
	if err != nil {
		t.Fatal(err)
	}
	body := "Eine Erbschaft"
	passed := func(from, subject string) string {
		out := ""
		for _, p := range Knowing("Laden <a@shop.example>").Passed(rs, &rules.Message{From: from, Subject: subject, Body: &body, Origin: rules.OriginConfirmed}, "INBOX") {
			out += fmt.Sprint(p.Rule.ID, " ", p.Known, ", ")
		}
		return out
	}
	const known, stranger = "DHL Paketshop <a@shop.example>", "DHL <x@fake.example>"
	check := func(from, subject, want string) {
		t.Helper()
		if got := passed(from, subject); got != want {
			t.Errorf("%s, %s: %q instead of %q", from, subject, got, want)
		}
	}
	check(known, "Gewinn", "brand true, word true, text true, ")
	check(known, "Rechnung sofort", "brand true, ")
	check(stranger, "Gewinn", "") // it goes to the spam
	for _, r := range rs {
		r.Off = ToSpam(r)
	}
	check(known, "Gewinn", "brand true, word true, text true, ")
	check(stranger, "Gewinn", "brand false, word false, text false, ")
	check(stranger, "Rechnung sofort", "brand false, ")
}
