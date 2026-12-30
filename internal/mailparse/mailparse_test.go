package mailparse_test

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/nodegold"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Alle Mails hier sind erfunden.

func roh(body string) []byte {
	return []byte("From: X <x@y.example>\r\nTo: a@b.example\r\nSubject: Test\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body)
}

// aus content.test.js (bodyTextFromSource)
func TestBodyText(t *testing.T) {
	html := strings.Replace(string(roh("<html><body><p>Diese E-Mail ist eine <b>Werbeanzeige</b></p><style>p{}</style></body></html>")), "text/plain", "text/html", 1)
	got, err := mailparse.BodyText([]byte(html), rules.BodyMaxChars)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`Diese E-Mail ist eine\s+Werbeanzeige`).MatchString(got) {
		t.Errorf("HTML als Text: %q", got)
	}
	long, _ := mailparse.BodyText(roh(strings.Repeat("x", 50_000)), rules.BodyMaxChars)
	if len(long) != rules.BodyMaxChars {
		t.Errorf("Kappung: %d Zeichen", len(long))
	}
	// Bytes-Kappung wie fetchBodyTexts mit maxBytes: was danach kommt, ist nicht im Text
	src := roh(strings.Repeat("a", 100) + " ENDE-NICHT-SICHTBAR")
	cut, _ := mailparse.BodyText(src[:len(src)-30], rules.BodyMaxChars)
	if strings.Contains(cut, "ENDE-NICHT-SICHTBAR") {
		t.Error("abgeschnittene Bytes im Text")
	}
}

const crlf = "\r\n"

func mail(lines ...string) string { return strings.Join(lines, crlf) }

// Faelle fuer den Vergleich mit mailparser ohne echte Daten
var cases = map[string]string{
	"alternative": mail("From: \"Müller, Hans\" <hans@b.example>", "To: Gruppe: a@b.example, B <b@b.example>;, c@d.example",
		"Subject: =?UTF-8?B?w5xiZXI=?= =?UTF-8?B?IGRpZQ==?= Sache", "Date: Tue, 15 Oct 2024 10:00:00 +0200 (CEST)",
		"Message-ID: <abc@x>", "MIME-Version: 1.0", `Content-Type: multipart/alternative; boundary="b1"`, "",
		"--b1", "Content-Type: text/plain; charset=iso-8859-1", "Content-Transfer-Encoding: quoted-printable", "",
		"Gr=FC=DFe =", "aus K=F6ln  ", "--b1", "Content-Type: text/html; charset=utf-8", "", "<p>Grüße</p>", "--b1--", ""),
	"html-only": mail("From: a@b.example", "Subject: =?iso-8859-1?Q?Gr=FC=DFe_aus_K=F6ln?=", "Date: 1 Jan 2024 12:00", "Content-Type: text/html", "",
		"<html><head><title>T</title><style>x{}</style></head><body><h1>Titel</h1><p>Absatz mit <a href=\"https://e.example/x\">Link</a></p>",
		"<ul><li>eins</li><li>zwei</li></ul><table><tr><td>a</td><td>b</td></tr></table></body></html>"),
	"mixed-html-ohne-text": mail("From: a@b.example", `Content-Type: multipart/mixed; boundary="m"`, "", "--m",
		"Content-Type: text/html; charset=utf-8", "", "<p>nur HTML</p>", "--m", `Content-Type: application/pdf; name="r.pdf"`,
		"Content-Transfer-Encoding: base64", "Content-Disposition: attachment; filename*=utf-8''Rechnung%20M%C3%A4rz.pdf", "",
		"QUJD", "REVG", "--m--"),
	"related-cid": mail("From: a@b.example", `Content-Type: multipart/related; boundary="r"`, "", "--r", "Content-Type: text/html", "",
		`<img src="cid:bild1">`, "--r", "Content-Type: image/png", "Content-ID: <bild1>", "Content-Transfer-Encoding: base64", "",
		"QQ==", "QkM=", "--r--"),
	"flowed": mail("From: a@b.example", "Content-Type: text/plain; format=flowed; delsp=yes", "", "Ein langer ", "Satz der ",
		" weitergeht", "-- ", "Signatur"),
	"flowed-ohne-delsp": mail("From: a@b.example", "Content-Type: text/plain; format=flowed", "", "Ein langer ", " Satz", "", "Neu"),
	"embedded": mail("From: a@b.example", `Content-Type: multipart/mixed; boundary="e"`, "", "--e", "Content-Type: text/plain", "",
		"Weitergeleitet:", "--e", "Content-Type: message/rfc822", "Content-Disposition: inline", "", "From: c@d.example",
		"Subject: Innen", "Date: Mon, 2 Jan 2023 08:00:00 GMT", "", "Innerer Text", "--e--"),
	"ohne-schluss": mail("From: a@b.example", `Content-Type: multipart/mixed; boundary="o"`, "", "--o", "Content-Type: text/plain",
		"", "Text ohne", "Ende"),
	"innen-offen": mail("From: a@b.example", `Content-Type: multipart/mixed; boundary="aussen"`, "", "--aussen",
		`Content-Type: multipart/alternative; boundary="innen"`, "", "--innen", "Content-Type: text/plain", "", "Teil eins",
		"--aussen", "Content-Type: text/plain", "", "Teil zwei", "--aussen--"),
	"kaputte-kopfzeile": mail("From: a@b.example", "Kaputt ohne Doppelpunkt", " Fortsetzung: mit", "Subject:  ", "Date: gestern",
		"Reply-To: =?utf-8?Q?=3Cevil=40x=3E?= <ok@b.example>", "X-Spam: yes", "X-Spam-Level: ***", "", "Text"),
	"latin1-header": "From: J\xfcrgen <j@b.example>\r\nSubject: Gr\xfc\xdfe\r\n\r\nText \xe4",
	"delivery-status": mail("From: MAILER-DAEMON@b.example", `Content-Type: multipart/report; report-type=delivery-status; boundary="d"`,
		"", "--d", "Content-Type: text/plain", "", "Zustellung fehlgeschlagen", "--d", "Content-Type: message/delivery-status", "",
		"Status: 5.1.1", "--d--"),
	"base64-zeilen": mail("From: a@b.example", "Content-Type: text/plain; charset=windows-1252", "Content-Transfer-Encoding: base64", "",
		base64.StdEncoding.EncodeToString([]byte("Zeile eins \x80")), base64.StdEncoding.EncodeToString([]byte("zwei"))),
	"datum-iso":       mail("From: a@b.example", "Date: 2024-03-05T10:11:12Z", "", "x"),
	"datum-ohne-zone": mail("From: a@b.example", "Date: Wed, 6 Mar 2024 10:11:12", "", "x"),
	"punycode":        mail("From: =?utf-8?Q?M=C3=BCller?= <info@xn--mller-kva.example>", "", "x"),
}

// Erfundene Sonderfaelle gegen mailparser in der Node-Fassung (festgehalten in testdata/node-cases.json).
func TestCompareCases(t *testing.T) {
	nodegold.InBerlin(t)
	var names []string
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	var calls []nodegold.Fn
	for _, n := range names {
		calls = append(calls, nodegold.F("fromSource", base64.StdEncoding.EncodeToString([]byte(cases[n]))))
	}
	out := nodegold.Call(t, "testdata/node-cases.json", "internal/mailparse/testdata/dump.mjs", calls...)
	for i, name := range names {
		var node struct {
			Full struct {
				fullJS
				Text *string `json:"text"`
				HTML *string `json:"html"`
			} `json:"full"`
			Rec  *recCase `json:"rec"`
			Body *string  `json:"body"`
			Head *headJS  `json:"head"`
		}
		if err := json.Unmarshal(out[i].Value, &node); err != nil {
			t.Fatal(err)
		}
		raw := []byte(cases[name])
		m, err := mailparse.Parse(raw, mailparse.Options{SkipImageLinks: true, MaxHTMLLengthToParse: 2_000_000})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		check := func(what string, n, g any) {
			t.Helper()
			if !eqJSON(n, g) {
				t.Errorf("%s %s\n  Node: %s\n  Go:   %s", name, what, jsonOf(n), jsonOf(g))
			}
		}
		var text, html *string
		if m.HasText {
			text = &m.Text
		}
		if m.HasHTML && m.HTML != "" {
			html = &m.HTML
		}
		check("text", node.Full.Text, text)
		check("html", node.Full.HTML, html)
		var subj *string
		if m.HasSubject {
			subj = &m.Subject
		}
		check("subject", node.Full.Subject, subj)
		check("from", node.Full.From, addrOf(m.From))
		check("to", node.Full.To, addrOf(m.To))
		check("replyTo", node.Full.ReplyTo, addrOf(m.ReplyTo))
		if !m.DateInvalid {
			check("date", node.Full.Date, isoDate(m.Date))
		}
		var atts []map[string]any
		for _, a := range m.Attachments {
			atts = append(atts, map[string]any{"filename": a.Filename, "contentType": a.ContentType, "size": a.Size(), "related": a.Related, "cid": a.CID})
		}
		var natts []map[string]any
		for _, a := range node.Full.Attachments {
			x := map[string]any{"filename": "", "contentType": *a.ContentType, "size": *a.Size, "related": a.Related, "cid": ""}
			if a.Filename != nil {
				x["filename"] = *a.Filename
			}
			if a.CID != nil {
				x["cid"] = *a.CID
			}
			natts = append(natts, x)
		}
		check("attachments", natts, atts)
		body, err := mailparse.BodyText(raw, rules.BodyMaxChars)
		if err == nil {
			check("body", node.Body, &body)
		}
		if rec, err := search.ExtractRecord(raw); err == nil && node.Rec != nil && !m.DateInvalid {
			n := *node.Rec
			check("rec", n, recCase{rec.MsgID, rec.Subject, rec.SenderName, rec.SenderAddr, rec.Recipients, rec.DateTs, rec.HasAtt, rec.Body})
		}
		end := mailparse.HeadEnd(raw)
		if end < 0 {
			end = len(raw)
		}
		if msg, mid, err := mailparse.HeadMessage(raw[:end]); err == nil && node.Head != nil {
			delete(msg.Headers, "reply-to") // for rules with "replyTo", Node did not know it
			gh := headJS{mid, msg.From, msg.To, msg.Subject, isoDate(msg.Date), msg.Headers}
			nh := *node.Head
			if m.DateInvalid {
				gh.Date, nh.Date = nil, nil
			}
			check("head", nh, gh)
		}
	}
}

// recCase: Datensatz aus fromSource (Text im Wortlaut)
type recCase struct {
	MsgID      *string `json:"msgid"`
	Subject    string  `json:"subject"`
	SenderName string  `json:"senderName"`
	SenderAddr string  `json:"senderAddr"`
	Recipients string  `json:"recipients"`
	DateTs     *int64  `json:"dateTs"`
	HasAtt     int     `json:"hasAtt"`
	Body       string  `json:"body"`
}
