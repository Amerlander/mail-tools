package drafts

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/mailparse"
)

func parse(t *testing.T, raw []byte) *mailparse.Mail {
	t.Helper()
	m, err := mailparse.Parse(raw, mailparse.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func incoming(t *testing.T, head, body string) *mailparse.Mail {
	t.Helper()
	return parse(t, []byte(strings.ReplaceAll(head+"\n\n"+body+"\n", "\n", "\r\n")))
}

func addresses(l []Address) string {
	out := []string{}
	for _, a := range l {
		out = append(out, a.Address)
	}
	return strings.Join(out, " ")
}

var own = Address{"Jörg Müller", "ich@beispiel.de"}

// What is written can be read again: umlauts, emojis, long lines.
func TestRaw(t *testing.T) {
	long := strings.Repeat("Töpferkurs für Anfänger 🏺 ", 12)
	d := Draft{From: own, Subject: CleanSubject("Grüße: " + long), Text: "Hallo Änne,\n\n.\nüber " + strings.Repeat("lang ", 60) + "\nZeile=2 €",
		To: []Address{{`Änne "die Große" Weiß-Straßenbahnhaltestellenschild, GmbH`, "aenne@example.org"}, {`Berger, A. "B" \C`, "berger@example.org"}, {"", "ohne@example.org"}},
		Cc: []Address{{"=?UTF-8?Q?x?=", "cc@example.org"}}}
	raw := d.raw("<1@beispiel.de>", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	for i, l := range strings.Split(string(raw), "\r\n") {
		if len(l) > 200 || strings.ContainsAny(l, "\r\n") || strings.IndexFunc(l, func(r rune) bool { return r > '~' }) >= 0 {
			t.Errorf("line %d: %q", i, l)
		}
	}
	m := parse(t, raw)
	if m.Subject != d.Subject || m.MessageID != "<1@beispiel.de>" {
		t.Errorf("subject %q", m.Subject)
	}
	if f := m.From.Value[0]; f.Name != own.Name || f.Address != own.Address {
		t.Errorf("from %+v", f)
	}
	if len(m.To.Value) != 3 {
		t.Fatalf("to: %s", raw)
	}
	for i, a := range m.To.Value {
		if a.Name != d.To[i].Name || a.Address != d.To[i].Address {
			t.Errorf("to %+v, not %+v", a, d.To[i])
		}
	}
	if a := m.Cc.Value[0]; a.Name != "=?UTF-8?Q?x?=" {
		t.Errorf("a name that looks like an encoded word: %q", a.Name)
	}
	if got := strings.TrimSpace(m.Text); got != d.Text {
		t.Errorf("text %q", got)
	}
}

// The formatted version has a line for each line of the text, and nothing in the text is markup.
func TestHTML(t *testing.T) {
	d := Draft{From: own, Subject: "x", Text: "Guten Tag,\n\nerster <b>Absatz</b> & mehr:\n  - siehe https://example.org/a?b=1&c=2.\n\nGruß\nJörg",
		Quote: "Am 1. schrieb Berger:\n> Hallo,\n>\n>> alt\n> neu"}
	m := parse(t, d.raw("<1@beispiel.de>", time.Now()))
	want := "<div>Guten Tag,</div>\n<div><br></div>\n<div>erster &lt;b&gt;Absatz&lt;/b&gt; &amp; mehr:</div>\n" +
		`<div>&nbsp;&nbsp;- siehe <a href="https://example.org/a?b=1&amp;c=2">https://example.org/a?b=1&amp;c=2</a>.</div>` + "\n<div><br></div>\n<div>Gruß</div>\n<div>Jörg</div>\n" +
		"<div><br></div>\n<div>Am 1. schrieb Berger:</div>\n"
	got := strings.ReplaceAll(m.HTML, "\r\n", "\n")
	if !strings.Contains(got, want) {
		t.Errorf("html: %s", got)
	}
	if strings.Count(got, "<blockquote") != 2 || strings.Count(got, "</blockquote>") != 2 || !strings.Contains(got, "<div>alt</div>\n</blockquote>\n<div>neu</div>\n</blockquote>") {
		t.Errorf("the quoted mail: %s", got)
	}
	if strings.TrimSpace(m.Text) != d.whole() || len(m.Attachments) != 0 {
		t.Errorf("text: %q", m.Text)
	}
}

// Line breaks do not become header lines.
func TestInjection(t *testing.T) {
	for _, brk := range []string{"\r\n", "\n", "\r", "\u2028", "\u0085", "\x00\n", "\v"} {
		a, err := ParseAddress("Anna" + brk + "Bcc: x@evil.example <anna@example.org>")
		if err != nil {
			t.Fatal(err)
		}
		d := Draft{From: Address{"Ich", own.Address}, To: []Address{a}, Subject: CleanSubject("Hallo" + brk + "Bcc: x@evil.example"), Text: "x"}
		m := parse(t, d.raw("<1@beispiel.de>", time.Now()))
		if m.Bcc != nil || len(m.To.Value) != 1 || m.To.Value[0].Address != "anna@example.org" || m.Subject != "Hallo Bcc: x@evil.example" {
			t.Errorf("%q: %+v %q", brk, m.Bcc, m.Subject)
		}
		for _, bad := range []string{"anna@example.org" + brk + "Bcc: x@evil.example", "an" + brk + "na@example.org", "Anna <anna@exam" + brk + "ple.org>"} {
			if a, err := ParseAddress(bad); err == nil {
				t.Errorf("accepted %q as %+v", bad, a)
			}
		}
	}
	for _, bad := range []string{"", "anna", "@example.org", "anna@", "a@example.org, b@example.org", "Anna <a@example.org>, Bert <b@example.org>", "a b@example.org", "änne@example.org", "a@exa\u202Emple.org"} {
		if a, err := ParseAddress(bad); err == nil {
			t.Errorf("accepted %q as %+v", bad, a)
		}
	}
	if a, err := ParseAddress("Töpferei <post@töpferei.example>"); err != nil || a.Address != "post@xn--tpferei-90a.example" || a.Name != "Töpferei" {
		t.Errorf("umlauts in the domain: %+v %v", a, err)
	}
	if s := CleanSubject("Rechnung\u202Efdp.exe"); s != "Rechnungfdp.exe" {
		t.Errorf("%q", s)
	}
}

func TestReply(t *testing.T) {
	const head = "Message-ID: <3@example.org>\nReferences: <1@example.org>\n <2@example.org>\nDate: Mon, 01 Jun 2026 10:00:00 +0200\n" +
		"From: Berger <berger@example.org>\nTo: Ich <ICH@beispiel.de>, Carla <carla@example.org>\nCc: dora@example.org, berger@example.org\nSubject: Angebot Kacheln"
	reply := func(m *mailparse.Mail, all bool) *Reply {
		t.Helper()
		r, err := MakeReply(m, own, "Danke!\r\n\r\nJörg\n", all)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	m := incoming(t, head, "Hallo,\n\n> alt\nkostet 5 €.")
	r := reply(m, false)
	if addresses(r.To) != "berger@example.org" || len(r.Cc) != 0 || r.Subject != "Re: Angebot Kacheln" || r.Elsewhere != "" {
		t.Errorf("%+v", r)
	}
	if r.InReplyTo != "<3@example.org>" || !slices.Equal(r.References, []string{"<1@example.org>", "<2@example.org>", "<3@example.org>"}) {
		t.Errorf("conversation: %q %q", r.InReplyTo, r.References)
	}
	when := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC).Local().Format("02.01.2006 um 15:04")
	if want := "Am " + when + " schrieb Berger <berger@example.org>:\n> Hallo,\n>\n>> alt\n> kostet 5"; !strings.HasPrefix(r.Quote, want) {
		t.Errorf("quote %q", r.Quote)
	}
	back := parse(t, r.raw("<4@beispiel.de>", time.Now()))
	if back.InReplyTo != "<3@example.org>" || len(back.References) != 3 || !strings.Contains(back.Text, "Danke!\n\nJörg\n\nAm ") {
		t.Errorf("written: %q %q %q", back.InReplyTo, back.References, back.Text)
	}

	r = reply(m, true)
	if addresses(r.To) != "berger@example.org" || addresses(r.Cc) != "carla@example.org dora@example.org" {
		t.Errorf("to all: %v %v", r.To, r.Cc)
	}

	r = reply(incoming(t, head+"\nReply-To: Buero <buero@example.net>", "x"), false)
	if addresses(r.To) != "buero@example.net" || r.Elsewhere != "berger@example.org" {
		t.Errorf("Reply-To: %+v", r)
	}
	r = reply(incoming(t, head+"\nReply-To: BERGER@example.org", "x"), false)
	if r.Elsewhere != "" {
		t.Errorf("the same address: %+v", r)
	}

	// Sent by the owner: again to those it went to
	r = reply(incoming(t, "Message-ID: <5@beispiel.de>\nFrom: ich@beispiel.de\nTo: berger@example.org\nReply-To: ich@beispiel.de\nSubject: AW: Angebot", "x"), false)
	if addresses(r.To) != "berger@example.org" || r.Subject != "AW: Angebot" {
		t.Errorf("own mail: %+v", r)
	}

	r = reply(incoming(t, "From: berger@example.org\nSubject: Ohne", ""), false)
	if r.InReplyTo != "" || r.References != nil || r.Quote != "" {
		t.Errorf("without Message-ID: %+v", r)
	}
	if s := string(r.raw("<6@beispiel.de>", time.Now())); strings.Contains(s, "In-Reply-To") || strings.Contains(s, "References") {
		t.Errorf("without Message-ID: %s", s)
	}

	r = reply(incoming(t, "From: berger@example.org\nTo: Undisclosed <kaputt>, carla@example.org\nSubject: x", "x"), true)
	if addresses(r.Cc) != "carla@example.org" {
		t.Errorf("a broken address: %+v", r)
	}
	if _, err := MakeReply(incoming(t, "Subject: niemand", "x"), own, "x", false); err != ErrNobody {
		t.Errorf("nobody: %v", err)
	}

	// A long conversation keeps its beginning and its end
	refs := ""
	for i := range 80 {
		refs += fmt.Sprintf(" <r%d@example.org>", i)
	}
	r = reply(incoming(t, "Message-ID: <99@example.org>\nFrom: berger@example.org\nSubject: x\nReferences:"+refs, "x"), false)
	if n := len(r.References); n != referencesMax || r.References[0] != "<r0@example.org>" || r.References[n-2] != "<r79@example.org>" || r.References[n-1] != "<99@example.org>" {
		t.Errorf("%d references: %q", len(r.References), r.References)
	}
}
