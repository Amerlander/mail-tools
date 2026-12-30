package rules

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestLinkHost(t *testing.T) {
	for link, want := range map[string]string{
		"https://www.Shop.example/a?b=c":           "www.Shop.example",
		" HTTP://shop.example:8080#x":              "shop.example",
		"//shop.example/a":                         "shop.example",
		"https:\\\\shop.example\\a":                "shop.example", // as browsers read it
		"https://bank.example@evil.example/login":  "evil.example", // what stands before the @ is a user name
		"https://bank.example/?to=@evil.example":   "bank.example",
		"ht\ntps://shop.example":                   "shop.example",
		"https://m%C3%BCller.example":              "müller.example",
		"https://shop.example.":                    "shop.example",
		"mailto:info@shop.example":                 "",
		"tel:+493300000":                           "",
		"#top":                                     "",
		"shop.example/a":                           "",
		"https://shop.exampleuser_id=1&token=aIb/": "", // no name, a broken address
		"https://":                                 "",
	} {
		if got := linkHost(link); got != want {
			t.Errorf("%q: %q, want %q", link, got, want)
		}
	}
}

func TestLinks(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"Hallo", "none"},
		{"[Schreib uns](mailto:info@other.example)", "none"},
		{"[Zum Shop](https://click.shop.example/x)", "same"},
		{"https://other.example/a und www.shop.example", "same"},
		{"[Zum Shop](https://other.example/x) [Impressum](https://third.example)", "other"},
	} {
		m := &Message{From: "Shop <news@mail.shop.example>"}
		m.Excerpt(c.body)
		for _, v := range linkValues {
			if got := when(t, `{ "links": "`+v+`" }`).Matches(m); got != (v == c.want) {
				t.Errorf("%s: %s is %v", c.body, v, got)
			}
		}
	}
	if when(t, `{ "links": "none" }`).Matches(&Message{From: "a@shop.example"}) {
		t.Error("nothing is known about the links of a mail that was not read")
	}
}

func TestDisguisedLink(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"[Hier klicken](https://evil.example)", "none"}, // shows no address
		{"[www.bank.example/konto](https://www.bank.example/x)", "none"},
		{"[https://login.bank.example](https://bank.example)", "none"}, // the same firm
		{"[www.shop.example](https://list.example/c/1)", "fromSender"},
		{"[www.video.example/1](https://click.shop.example/1)", "toSender"},
		{"[www.bank.example](https://evil.example/bank.example/)", "other"},
		{"[Jetzt auf HTTPS://WWW.Bank.example/Konto anmelden.](https://evil.example)", "other"},
		{"[www.b\u200bank.example](https://evil.example)", "other"},                                                    // an invisible character
		{"[www.bank.example](https://safe.example/?url=https%3A%2F%2Fwww.bank.example%2Fx&d=1)", "none"},               // a mail program that checks links
		{"[www.bank.example](https://evil.example/?u=1) [www.shop.example](https://list.example)", "fromSender other"}, // several
		{"[Bank.example](https://list.example/c/2)", "none"},                                                           // a brand, not meant as an address
		{"[info@bank.example](https://list.example/c/2)", "none"},
		{"[www.version](https://list.example/c/2)", "none"},
	} {
		m := &Message{From: "Shop <news@shop.example>"}
		m.Excerpt(c.body)
		var got []string
		for _, v := range disguiseValues {
			if when(t, `{ "disguisedLink": "`+v+`" }`).Matches(m) {
				got = append(got, v)
			}
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %s, want %s", c.body, s, c.want)
		}
	}
}

func TestSpelling(t *testing.T) {
	for host, want := range map[string]string{
		"www.shop.example":                     "",
		"müller-bäckerei.example":              "", // names like any other
		"xn--mller-kva.example":                "",
		"café-señor.example":                   "",
		"例え-shop.example":                      "foreign",
		"p\u03c3stbank.example":                "foreign mixed", // a Greek sigma
		"xn--pstbank-5pf.example":              "foreign mixed", // the same, as it goes over the wire
		"раураl.example":                       "foreign mixed", // Cyrillic up to the l
		"\u0430\u0440\u0440\u04cf\u0435.com":   "foreign mixed", // Cyrillic throughout
		"магазин.рф":                           "foreign",
		"сосна.рф":                             "foreign", // look-alikes, but the whole address is Cyrillic
		"xn--80aswg.xn--p1ai":                  "foreign",
		"b\u0131ld.example":                    "mixed", // an i without its dot
		"b\u0131ld.tr":                         "",
		"\uff42ank.example":                    "mixed",
		"bank.example\u2044login.evil.example": "mixed", // not a slash
		"bank\u00ad.example":                   "mixed",

		"paypaI.example":           "case",
		"PaypaI.example":           "case",
		"goIden.example":           "case",
		"GoogIe.example":           "case",
		"www.paypaI-login.example": "case",
		"lKEA.example":             "case",
		"PAYPAl.EXAMPLE":           "case",
		"LinkedIn.example":         "",
		"MeineImmobilien.example":  "",
		"Ikea.example":             "",
		"IKEA.example":             "",
		"lidl.example":             "",
		"KiTa-Info.example":        "",
		"GmbHlogo.example":         "",
		"I.example":                "",
		"l.example":                "",
	} {
		got := spelling(host)
		slices.Sort(got)
		w := strings.Fields(want)
		slices.Sort(w)
		if !slices.Equal(got, w) {
			t.Errorf("%s (%+q): %v, want %v", host, host, got, w)
		}
	}
}

func TestSpellingConditions(t *testing.T) {
	m := &Message{From: `"info@bank.example" <info@PaypaI.example>`}
	m.Excerpt("[Anmelden](https://p\u03c3stbank.example) [www.lKEA.example](https://x.example)")
	for src, want := range map[string]bool{
		`{ "senderSpelling": "case" }`:               true,
		`{ "senderSpelling": ["mixed", "foreign"] }`: false,
		`{ "linkSpelling": "mixed" }`:                true,
		`{ "linkSpelling": "case" }`:                 true, // of the address shown
		`{ "linkSpelling": ["case", "foreign"] }`:    true,
	} {
		if got := when(t, src).Matches(m); got != want {
			t.Errorf("%s: %v", src, got)
		}
	}
	if when(t, `{ "senderSpelling": "case" }`).usesBody() {
		t.Error("the sender's domain is known without the text")
	}
	if when(t, `{ "not": { "linkSpelling": "case" } }`).usesBody() == false {
		t.Error("the links are only known with the text")
	}
}

// Of a mail read only in part, just what the links seen so far show for certain counts, and more is asked for where a rule depends on it.
func TestAsksLinks(t *testing.T) {
	const evil, own = "[www.bank.example](https://evil.example)", "[Shop](https://shop.example)"
	rs := rulesOf(t, `{ "rules": [
		{ "id": "first", "folder": "dev", "when": { "body": "newsletter" } },
		{ "id": "invoice", "folder": "spamPhishing", "when": { "subject": "Rechnung", "links": "other" } },
		{ "id": "disguise", "folder": "spamPhishing", "when": { "subject": "Konto", "origin": "failed", "disguisedLink": "other" } },
		{ "id": "origin", "folder": "spamPhishing", "when": { "subject": "Paket", "body": "shop", "origin": "failed" } },
		{ "id": "behind", "folder": "spamPhishing", "when": { "subject": "Paket", "linkSpelling": "mixed" } }] }`)
	for _, c := range []struct {
		subject, body, origin string
		cut, want             bool
	}{
		{"Rechnung", evil, OriginFailed, true, true}, // one to the sender may follow
		{"Rechnung", evil, OriginFailed, false, false},
		{"Rechnung", evil + own, OriginFailed, true, false}, // it is there already
		{"Rechnung", evil + " newsletter", OriginFailed, true, false},
		{"Hallo", evil, OriginFailed, true, false},
		{"Konto", evil, OriginFailed, true, false}, // seen already
		{"Konto", own, OriginFailed, true, true},
		{"Konto", own, OriginConfirmed, true, false},
		{"Konto", own, "", true, true}, // the origin is asked for afterwards, and may fit
		{"Paket", own, "", true, true}, // the rule before it may not match after all
		{"Paket", own, OriginFailed, true, false},
	} {
		m := &Message{From: "Shop <a@shop.example>", Subject: c.subject, Headers: map[string]string{}, Origin: c.origin}
		m.Excerpt(c.body)
		m.LinksCut = c.cut
		if got := AsksLinks(rs, m, "INBOX"); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	m := &Message{From: "Shop <a@shop.example>", LinksCut: true}
	m.Excerpt(evil)
	for src, want := range map[string]bool{
		`{ "links": "other" }`: false, `{ "links": "none" }`: false, `{ "disguisedLink": "none" }`: false,
		`{ "disguisedLink": "other" }`: true, `{ "linkSpelling": "mixed" }`: false,
	} {
		if got := when(t, src).Matches(m); got != want {
			t.Errorf("%s with only the beginning read: %v", src, got)
		}
	}
}

func TestLinkSentences(t *testing.T) {
	for src, want := range map[string]string{
		`{ "links": "other" }`:                               "Wenn alle Links zu fremden Domains führen",
		`{ "disguisedLink": "other" }`:                       "Wenn ein Link eine fremde Adresse zeigt, aber zu einer dritten führt",
		`{ "linkSpelling": "foreign" }`:                      "Wenn die Domain eines Links Buchstaben einer anderen Schrift enthält",
		`{ "senderSpelling": ["mixed", "case"] }`:            "Wenn (die Domain des Absenders täuschend ähnliche Zeichen enthält oder die Domain des Absenders ein großes I statt eines kleinen L enthält (oder umgekehrt))",
		`{ "not": { "links": "same" } }`:                     "Wenn nicht gilt: (ein Link zur Domain des Absenders führt)",
		`{ "subject": "Rechnung", "disguisedLink": "none" }`: "Wenn der Betreff „Rechnung“ enthält und alle Links dorthin führen, wohin es dransteht",
	} {
		if got := words((&Rule{When: when(t, src)}).Sentence()); got != want {
			t.Errorf("%s:\n got %s\nwant %s", src, got, want)
		}
	}
	for key, values := range map[string][]string{"links": linkValues, "disguisedLink": disguiseValues, "linkSpelling": spellingValues, "senderSpelling": spellingValues} {
		for _, v := range values {
			if got := words((&Rule{When: when(t, fmt.Sprintf(`{ %q: %q }`, key, v))}).Sentence()); len(got) < 20 {
				t.Errorf("%s %s: %q", key, v, got)
			}
		}
		if _, err := CompileFile(parse(t, fmt.Sprintf(`{ "rules": [{ "id": "r", "folder": "dev", "when": { %q: "elsewhere" } }] }`, key)), "common/x.json", testFolders); err == nil || !strings.Contains(err.Error(), "when."+key) {
			t.Errorf("%s with an unknown value: %v", key, err)
		}
	}
}
