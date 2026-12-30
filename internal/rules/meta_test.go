package rules

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestOrigin(t *testing.T) {
	for _, c := range []struct{ when, origin, want string }{
		{`"failed"`, OriginFailed, "yes"},
		{`"failed"`, OriginUnsigned, "no"},
		{`"unconfirmed"`, OriginUnsigned, "yes"},
		{`"unconfirmed"`, OriginForeign, "yes"},
		{`"unconfirmed"`, OriginFailed, "no"},
		{`"unconfirmed"`, OriginUnchecked, "no"},
		{`"foreign"`, OriginUnsigned, "no"},
		{`["unconfirmed", "failed"]`, OriginFailed, "yes"},
		{`["unconfirmed", "failed"]`, OriginConfirmed, "no"},
		{`"confirmed"`, "", "no"},
	} {
		got := "no"
		if when(t, `{ "origin": `+c.when+` }`).Matches(&Message{Origin: c.origin}) {
			got = "yes"
		}
		if got != c.want {
			t.Errorf("%s with %q: %s", c.when, c.origin, got)
		}
	}
}

// The origin costs a look at the whole header: only for a mail on which a rule depends on it.
func TestAsksOrigin(t *testing.T) {
	rs := rulesOf(t, `{ "rules": [
		{ "id": "shop", "folder": "bestellungen", "when": { "from": "shop@" } },
		{ "id": "fake", "folder": "spamPhishing", "when": { "subject": "invoice", "origin": "failed" } },
		{ "id": "text", "folder": "spamPhishing", "when": { "body": "invoice", "origin": "failed" } }] }`)
	for _, c := range []struct {
		from, subject string
		want          bool
	}{
		{"shop@a.example", "invoice", false}, // an earlier rule matches
		{"x@a.example", "invoice", true},
		{"x@a.example", "hello", false}, // the rule with the text has its turn later, with the header at hand
	} {
		m := &Message{From: c.from, Subject: c.subject, Headers: map[string]string{}, Origin: OriginFailed}
		if got := AsksOrigin(rs, m, "INBOX"); got != c.want {
			t.Errorf("%s %s: %v", c.from, c.subject, got)
		}
		if m.Origin != OriginFailed {
			t.Error("the mail itself changed")
		}
	}
}

func TestReplyTo(t *testing.T) {
	for _, c := range []struct{ from, header, want string }{
		{"Shop <a@shop.example>", "", replyNone},
		{"Shop <a@shop.example>", "b@shop.example", replySame},
		{"Shop <a@mail.shop.example>", "Service <b@shop.example>", replySame}, // subdomains are the same firm
		{"Shop <a@SHOP.example>", "b@Shop.Example", replySame},
		{"Shop <a@shop.example>", "Shop <b@other.example>", replyOther},
		{"Shop <a@shop.example>", "b@gmail.com", replyFreemail},
		{"Shop <a@shop.example>", "<b@shop.example>, <c@other.example>", replyOther},
		{"Shop <a@shop.example>", `"info@shop.example" <c@other.example>`, replyOther}, // the address in the name is a disguise
		{"Shop <a@shop.co.uk>", "b@other.co.uk", replyOther},
		{"Mira <a@gmail.com>", "b@gmail.com", replySame},
		{"Shop <a@shop.example>", "not an address", replyNone},
		{"Shop", "b@other.example", replyNone},
	} {
		if got := replyTo(c.from, c.header); got != c.want {
			t.Errorf("%s, Reply-To %s: %s, want %s", c.from, c.header, got, c.want)
		}
	}
	m := &Message{From: "a@shop.example", Headers: map[string]string{"reply-to": "b@gmail.com"}}
	for src, want := range map[string]bool{`"other"`: true, `"freemail"`: true, `"same"`: false, `["none", "same"]`: false} {
		if got := when(t, `{ "replyTo": `+src+` }`).Matches(m); got != want {
			t.Errorf("%s: %v", src, got)
		}
	}
}

func TestSenderInText(t *testing.T) {
	for _, c := range []struct {
		from, text string
		want       bool
	}{
		{"Baumann <a@strandhotel.example>", "Ihre Rechnung. Baumann Elektrotechnik", false},
		{"Baumann <a@strandhotel.example>", "Grüße vom Strandhotel", true},
		{"Baumann <a@post.strandhotel.example>", "www.strandhotel.example", true},
		{"Druck <a@druck-sommer.example>", "Ihre Druck Sommer GmbH", true},
		{"Müller <a@xn--mller-kva.example>", "Bäckerei Müller", true},
		{"Mira <a@gmail.com>", "Hallo", true}, // the domain says nothing
		{"Mira", "Hallo", true},               // no domain
	} {
		m := &Message{From: c.from, Body: str(c.text)}
		if got := when(t, `{ "senderInText": true }`).Matches(m); got != c.want {
			t.Errorf("%s | %s: %v", c.from, c.text, got)
		}
		if got := when(t, `{ "senderInText": false }`).Matches(m); got == c.want {
			t.Errorf("%s | %s: both", c.from, c.text)
		}
	}
	// Without the text neither holds
	for _, v := range []string{"true", "false"} {
		if when(t, `{ "senderInText": `+v+` }`).Matches(&Message{From: "a@strandhotel.example"}) {
			t.Errorf("%s without a text", v)
		}
	}
	if !when(t, `{ "atLeast": { "min": 1, "of": [{ "from": "a" }, { "senderInText": true }] } }`).usesBody() {
		t.Error("a rule with senderInText needs the text")
	}
}

func TestAtLeast(t *testing.T) {
	m := &Message{From: "a@b.example", Subject: "x"}
	for min, want := range map[string]bool{"1": true, "2": true, "3": false} {
		src := `{ "atLeast": { "min": ` + min + `, "of": [{ "from": "a@" }, { "subject": "nope" }, { "not": { "subject": "y" } }] } }`
		if got := when(t, src).Matches(m); got != want {
			t.Errorf("%s of 3: %v", min, got)
		}
	}
}

const testKinds = `{ "lists": { "words": { "patterns": ["rechnung", "invoice"] } }, "kinds": [
	{ "key": "newsletter", "name": "ein Newsletter", "when": { "header": { "list-unsubscribe": "/./" } } },
	{ "key": "invoice", "name": "eine Rechnung", "when": { "all": [{ "subject": "@words" }, { "not": { "kind": "newsletter" } }] } }] }`

// The same sign counts against an invoice and means nothing with a newsletter.
func TestKind(t *testing.T) {
	kinds, err := ParseKinds([]byte(testKinds))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "spamPhishing", "when": { "kind": "invoice", "replyTo": "other" } }] }`), "common/x.json", testFolders, kinds...)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		subject string
		headers map[string]string
		want    bool
	}{
		{"Ihre Rechnung", map[string]string{"reply-to": "x@other.example"}, true},
		{"Ihre Rechnung", map[string]string{"reply-to": "x@shop.example"}, false},
		{"Hallo", map[string]string{"reply-to": "x@other.example"}, false},
		{"Rechnung schreiben leicht gemacht", map[string]string{"reply-to": "x@other.example", "list-unsubscribe": "<https://x.example>"}, false},
	} {
		if got := rs[0].When.Matches(&Message{From: "a@shop.example", Subject: c.subject, Headers: c.headers}); got != c.want {
			t.Errorf("%s %v: %v", c.subject, c.headers, got)
		}
	}
	for src, want := range map[string]string{
		`{ "kind": "invoice", "replyTo": "other" }`:            "Wenn die Mail eine Rechnung ist und Antworten an eine fremde Domain gehen",
		`{ "not": { "kind": "newsletter" } }`:                  "Wenn die Mail kein Newsletter ist",
		`{ "not": { "kind": ["newsletter", "invoice"] } }`:     "Wenn die Mail weder ein Newsletter noch eine Rechnung ist",
		`{ "senderInText": false }`:                            "Wenn der Text die Domain des Absenders nirgends nennt",
		`{ "origin": "failed" }`:                               "Wenn die Prüfung des Absenders fehlgeschlagen ist",
		`{ "atLeast": { "min": 1, "of": [{ "from": "a" }] } }`: "Wenn mindestens 1 davon gelten: (der Absender „a“ enthält)",
	} {
		one, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+src+` }] }`), "common/x.json", testFolders, kinds...)
		if err != nil {
			t.Fatal(err)
		}
		if got := words(one[0].Sentence()); got != want {
			t.Errorf("%s:\n got %s\nwant %s", src, got, want)
		}
	}

	for src, want := range map[string]string{
		`{`:               "kinds.json: kein gueltiges JSON",
		`{ "kinds": [] }`: `"kinds" fehlt oder ist keine nicht leere Liste`,
		`{ "kinds": [{ "key": "a b", "name": "x", "when": { "from": "a" } }] }`:                                                     `"key" aus a-z`,
		`{ "kinds": [{ "key": "a", "when": { "from": "a" } }] }`:                                                                    `Art "a": "name" fehlt`,
		`{ "kinds": [{ "key": "a", "name": "x" }] }`:                                                                                `Art "a": "when" fehlt`,
		`{ "kinds": [{ "key": "a", "name": "x", "when": { "from": "a" } }, { "key": "a", "name": "y", "when": { "from": "a" } }] }`: "gibt es doppelt",
		`{ "kinds": [{ "key": "c", "name": "z", "when": { "from": "c" } }, { "key": "a", "name": "x", "when": { "kind": "b" } }, { "key": "b", "name": "y", "when": { "from": "a" } }] }`: `"b"`, // only the kinds before it
		`{ "kinds": [{ "key": "a", "name": "x", "when": { "from": "a" }, "folder": "dev" }] }`:                                                                                            `unbekannter Schluessel "folder"`,
	} {
		if _, err := ParseKinds([]byte(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestMetaErrors(t *testing.T) {
	kinds, _ := ParseKinds([]byte(testKinds))
	for src, want := range map[string]string{
		`{ "origin": "fake" }`:                                      "when.origin",
		`{ "origin": [] }`:                                          "when.origin",
		`{ "replyTo": "elsewhere" }`:                                "when.replyTo",
		`{ "senderInText": "no" }`:                                  "when.senderInText",
		`{ "kind": "advert" }`:                                      "advert",
		`{ "atLeast": { "of": [{ "from": "a" }] } }`:                "atLeast.min",
		`{ "atLeast": { "min": 3, "of": [{ "from": "a" }] } }`:      "3 ist mehr als",
		`{ "atLeast": { "min": 1, "of": [] } }`:                     "atLeast.of",
		`{ "atLeast": { "min": 1, "of": [{ "origin": "fake" }] } }`: "atLeast.of[0].origin",
	} {
		_, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+src+` }] }`), "common/x.json", testFolders, kinds...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// Rules, also the owner's own ones, use the kinds of their set.
func TestKindsOfSet(t *testing.T) {
	set := ownSet("v1")
	set[KindsFile] = &fstest.MapFile{Data: Format(parse(t, testKinds))}
	set["common/40-d.json"] = &fstest.MapFile{Data: Format(parse(t, `{ "rules": [{ "id": "v1-d", "folder": "dev", "when": { "kind": "invoice" } }] }`))}
	h := t.TempDir()
	byHand(t, set, h)
	if got := idsIn(t, h); !strings.Contains(got, "v1-d") {
		t.Fatal(got)
	}
	if err := os.WriteFile(Locate(h, repoRules, nil).Own, []byte(`{ "rules": [{ "id": "eigene:x", "folder": "dev", "when": { "kind": "invoice" } }] }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := idsIn(t, h); !strings.HasPrefix(got, "eigene:x") {
		t.Fatal(got)
	}
	delete(set, "common/40-d.json")
	set[KindsFile] = &fstest.MapFile{Data: Format(parse(t, strings.ReplaceAll(testKinds, "invoice\", \"name", "bill\", \"name")))}
	byHand(t, set, h)
	if _, err := Locate(h, repoRules, nil).Load("konto"); err == nil || !strings.Contains(err.Error(), "invoice") {
		t.Fatalf("a rule names a kind that is gone: %v", err)
	}
}
