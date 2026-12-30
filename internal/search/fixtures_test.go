package search

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Selbst erzeugte Fixture-Mails in einem Temp-Datenordner (keine echten Daten), wie packages/search/test/fixtures.js.

var re76 = regexp.MustCompile(`(.{76})`)

func b64(s string) string {
	return re76.ReplaceAllString(base64.StdEncoding.EncodeToString([]byte(s)), "$1\r\n")
}

// pngB64: 1x1 PNG
const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAAABJRU5ErkJggg=="

type attachment struct{ name, typ, content string }
type related struct{ cid, typ, b64 string }

type emlOpts struct {
	from, to, cc, subjectRaw, subject, date, msgid, text, html string
	attachments                                                []attachment
	related                                                    []related
}

// eml wie eml() in fixtures.js
func eml(o emlOpts) string {
	if o.from == "" {
		o.from = "Absender <a@example.de>"
	}
	if o.to == "" {
		o.to = "Empfaenger <e@example.de>"
	}
	if o.subject == "" {
		o.subject = "Ohne Betreff"
	}
	if o.date == "" {
		o.date = "Mon, 01 Jan 2024 10:00:00 +0100"
	}
	if o.text == "" {
		o.text = "Hallo"
	}
	subject := o.subject
	if o.subjectRaw != "" {
		subject = o.subjectRaw
	}
	kopf := []string{"From: " + o.from, "To: " + o.to}
	if o.cc != "" {
		kopf = append(kopf, "Cc: "+o.cc)
	}
	kopf = append(kopf, "Subject: "+subject, "Date: "+o.date)
	if o.msgid != "" {
		kopf = append(kopf, "Message-ID: <"+o.msgid+">")
	}
	kopf = append(kopf, "MIME-Version: 1.0")
	j := func(p ...string) string { return strings.Join(p, "\r\n") }
	textTeil := j("Content-Type: text/plain; charset=utf-8", "Content-Transfer-Encoding: base64", "", b64(o.text))
	inhalt := textTeil
	if o.html != "" {
		alt := "ALT-b0undary"
		htmlTeil := j("Content-Type: text/html; charset=utf-8", "Content-Transfer-Encoding: base64", "", b64(o.html))
		if len(o.related) > 0 {
			rel := "REL-b0undary"
			parts := []string{`Content-Type: multipart/related; boundary="` + rel + `"`, "", "--" + rel, htmlTeil}
			for _, r := range o.related {
				parts = append(parts, j("--"+rel, "Content-Type: "+r.typ, "Content-Transfer-Encoding: base64", "Content-ID: <"+r.cid+">", "Content-Disposition: inline", "", r.b64))
			}
			htmlTeil = j(append(parts, "--"+rel+"--")...)
		}
		inhalt = j(`Content-Type: multipart/alternative; boundary="`+alt+`"`, "", "--"+alt, textTeil, "--"+alt, htmlTeil, "--"+alt+"--")
	}
	if len(o.attachments) > 0 {
		mix := "MIX-b0undary"
		parts := []string{`Content-Type: multipart/mixed; boundary="` + mix + `"`, "", "--" + mix, inhalt}
		for _, a := range o.attachments {
			parts = append(parts, j("--"+mix, "Content-Type: "+a.typ+`; name="`+a.name+`"`, "Content-Transfer-Encoding: base64",
				`Content-Disposition: attachment; filename="`+a.name+`"`, "", b64(a.content)))
		}
		inhalt = j(append(parts, "--"+mix+"--")...)
	}
	return strings.Join(kopf, "\r\n") + "\r\n" + inhalt + "\r\n"
}

const gefaehrlichHTML = `<html><head><style>.x{background:url(https://tracker.example/bg.png)}</style>
<script>window.parent.document.title='HACKED'</script></head>
<body onload="alert('onload')"><h1>Gefährliche Vorschau</h1>
<p onclick="alert('klick')">Bitte <a href="javascript:alert('js')">hier klicken</a> oder <a href="https://example.org/ok">sicherer Link</a>.</p>
<img src="https://tracker.example/pixel.gif" onerror="alert('img')" alt="Pixel">
<img src="cid:logo123" alt="Logo">
<iframe src="https://example.org/frame"></iframe><object data="x.swf"></object>
<form action="https://phish.example/login"><input name="pw" type="password"><button>Senden</button></form>
<a href="data:text/html,<script>alert(1)</script>">data-link</a>
</body></html>`

// writeMail: <dataDir>/<konto>/<ordner>/<maildir>/<name>.eml (+ .md wie im Backup)
func writeMail(t testing.TB, dataDir, account, folder, dirName, content string) string {
	t.Helper()
	dir := filepath.Join(append([]string{dataDir, account}, append(strings.Split(folder, "/"), dirName)...)...)
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, dirName+".eml")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, dirName+".md"), []byte("# md"), 0o644)
	return file
}

const (
	kontoA = "konto_a.de"
	kontoB = "konto_b.de"
)

// makeFixture: zwei Konten, verschachtelte Ordner, Spam-Unterordner, Papierkorb (wie makeFixture)
func makeFixture(t testing.TB, dataDir string) map[string]string {
	files := map[string]string{}
	w := func(key, account, folder, dirName string, o emlOpts) {
		files[key] = writeMail(t, dataDir, account, folder, dirName, eml(o))
	}
	w("muenchen", kontoA, "INBOX", "2024-03-10_10-00-00 juergen Treffen", emlOpts{
		from:       "=?UTF-8?Q?J=C3=BCrgen_M=C3=BCller?= <juergen@example.de>",
		subjectRaw: "=?UTF-8?Q?Treffen_in_M=C3=BCnchen_am?=\r\n =?UTF-8?Q?_Hauptbahnhof?=",
		date:       "Sun, 10 Mar 2024 10:00:00 +0100", msgid: "m1@example.de",
		text: "Hallo zusammen, wir sehen uns in München am Gleis 12. Grüße, Jürgen",
	})
	w("rechnung", kontoA, "INBOX", "2024-04-02_09-30-00 shop Rechnung", emlOpts{
		from: "Shop GmbH <rechnung@shop.example>", subject: "Ihre Rechnung 2024-0815", date: "Tue, 02 Apr 2024 09:30:00 +0200", msgid: "m2@example.de",
		text:        "Anbei Ihre Rechnung als PDF. Vielen Dank für Ihren Einkauf.",
		attachments: []attachment{{"Rechnung-2024-0815.pdf", "application/pdf", "%PDF-1.4 fake"}},
	})
	w("html", kontoA, "INBOX", "2024-05-01_08-00-00 news Gefaehrlich", emlOpts{
		from: "Newsletter <news@example.org>", subject: "Gefährliche Vorschau Test", date: "Wed, 01 May 2024 08:00:00 +0200", msgid: "m3@example.de",
		text: "Textfassung der gefaehrlichen Mail", html: gefaehrlichHTML, related: []related{{"logo123", "image/png", pngB64}},
	})
	w("projekt", kontoA, "INBOX/Projekte/Alpha", "2024-06-01_12-00-00 team Projektplan", emlOpts{
		from: "Team <team@example.de>", subject: "Projektplan Alpha", date: "Sat, 01 Jun 2024 12:00:00 +0200", msgid: "m4@example.de",
		text: "Der Workshop findet in Muenchen statt. Bitte den Projektplan lesen.",
	})
	w("spam1", kontoA, "Spam/Phishing & Betrug", "2024-06-05_03-00-00 bank Konto", emlOpts{
		from: "Bank <security@phish.example>", subject: "Rechnung offen: Konto gesperrt", date: "Wed, 05 Jun 2024 03:00:00 +0200", msgid: "m5@example.de",
		text: "Ihr Konto in München wurde gesperrt. Zahlen Sie die Rechnung sofort.",
	})
	w("spam2", kontoA, "Spam/Werbung & Gewinnspiele", "2024-06-06_03-00-00 promo Gewinn", emlOpts{
		from: "Promo <win@promo.example>", subject: "Sie haben gewonnen", date: "Thu, 06 Jun 2024 03:00:00 +0200", msgid: "m6@example.de",
		text: "Zebrastreifen-Gewinnspiel",
	})
	w("trash", kontoA, "Trash", "2024-02-01_11-00-00 ich Entwurf", emlOpts{
		from: "Ich <ich@example.de>", subject: "Alter Entwurf Rechnung", date: "Thu, 01 Feb 2024 11:00:00 +0100", msgid: "m7@example.de",
		text: "Nur ein alter Entwurf.",
	})
	w("munchen", kontoB, "INBOX", "2024-07-01_10-00-00 travel Oktober", emlOpts{
		from: "Travel <info@travel.example>", subject: "Newsletter Oktober", date: "Mon, 01 Jul 2024 10:00:00 +0200", msgid: "m8@example.de",
		text: "Cheap flights to Munchen and Berlin.",
	})
	w("zebraSubject", kontoB, "INBOX", "2024-01-15_10-00-00 zoo Zebra", emlOpts{
		from: "Zoo <zoo@example.de>", subject: "Zebra Fütterung heute", date: "Mon, 15 Jan 2024 10:00:00 +0100", msgid: "m9@example.de",
		text: "Kommen Sie vorbei.",
	})
	w("zebraBody", kontoB, "INBOX", "2024-08-15_10-00-00 bla Allerlei", emlOpts{
		from: "Blog <blog@example.de>", subject: "Wochenrückblick", date: "Thu, 15 Aug 2024 10:00:00 +0200", msgid: "m10@example.de",
		text: "Viele Themen diese Woche, unter anderem ein Zebra im Park, Wetter, Sport, Politik und Kultur, dazu lange Texte über alles Mögliche.",
	})
	w("sent", kontoB, "Sent", "2024-04-03_10-00-00 ich Re", emlOpts{
		from: "Ich <ich@konto-b.example>", to: "Shop GmbH <rechnung@shop.example>", subject: "Re: Ihre Rechnung", date: "Wed, 03 Apr 2024 10:00:00 +0200", msgid: "m11@example.de",
		text: "Danke, Rechnung erhalten.",
	})
	return files
}

type mailSpec struct {
	konto, ordner string
	o             emlOpts
}

// fuzzyMails wie MAILS in fuzzy.test.js
var fuzzyMails = []mailSpec{
	// Beobachtung: echte Vornamen-Treffer gegen "emron"-Teilstuecke und verstreute Buchstaben
	{kontoA, "INBOX", emlOpts{from: "Semron Berg <s.berg@example.de>", subject: "Unterlagen fuer Montag", date: "Mon, 02 Jan 2023 10:00:00 +0100", text: "Anbei die Unterlagen."}},
	{kontoB, "Inbox", emlOpts{from: "Semron Wolfram <wolfram@example.org>", subject: "Rueckfrage zum Vertrag", date: "Mon, 02 Jan 2022 10:00:00 +0100", text: "Kurze Rueckfrage."}},
	{kontoA, "INBOX", emlOpts{from: "Getraenke Shop <shop@example.de>", subject: "Lemron-Eistee im Angebot", date: "Mon, 01 Jul 2024 10:00:00 +0200", text: "Nur diese Woche."}},
	{kontoA, "INBOX", emlOpts{from: "Service Team Sonnenjahr <service@example.de>", subject: "Sie erhalten mehr Informationen jetzt online zum neuen Angebot", date: "Tue, 02 Jul 2024 10:00:00 +0200", text: "Viele Grüße"}},
	{kontoB, "Inbox", emlOpts{from: "Newsletter <news@example.org>", subject: "Sensationelle Emissionen: Marmelade, Jogurt, Ostern und Nachtisch", date: "Wed, 03 Jul 2024 10:00:00 +0200", text: "Lesen Sie mehr"}},
	// Stufen: neuere Mails in schlechteren Stufen, damit die Reihenfolge nicht vom Datum kommt
	{kontoA, "INBOX", emlOpts{subject: "Kalender fuer das Team", date: "Mon, 01 Jan 2018 10:00:00 +0100", text: "Bitte eintragen."}},
	{kontoA, "INBOX", emlOpts{subject: "Allgemeine Info", date: "Mon, 01 Jan 2019 10:00:00 +0100", text: "Bitte den Kalender pruefen."}},
	{kontoA, "INBOX", emlOpts{subject: "Kalenderblatt Oktober", date: "Mon, 01 Jan 2020 10:00:00 +0100", text: "x"}},
	{kontoA, "INBOX", emlOpts{subject: "Neuer Wandkalender", date: "Mon, 01 Jan 2021 10:00:00 +0100", text: "x"}},
	{kontoA, "INBOX", emlOpts{subject: "Kalendar bestellt", date: "Mon, 01 Jan 2022 10:00:00 +0100", text: "x"}},
	{kontoA, "INBOX", emlOpts{subject: "Der Kallendar ist da", date: "Mon, 01 Jan 2023 10:00:00 +0100", text: "x"}},
	{kontoA, "INBOX", emlOpts{subject: "Kalendoxyer Lieferung", date: "Mon, 01 Jan 2024 10:00:00 +0100", text: "x"}},
	// Diakritika
	{kontoA, "INBOX/Projekte", emlOpts{from: "=?UTF-8?Q?D=C3=B6rte_M=C3=BCller?= <doerte@example.de>", subject: "Projekt Nordlicht", date: "Mon, 01 Jan 2024 10:00:00 +0100", text: "x"}},
	{kontoB, "Inbox/Projekte", emlOpts{from: "Hans Mueller <hans@example.org>", subject: "Projekt Suedwind", date: "Mon, 01 Jan 2024 11:00:00 +0100", text: "x"}},
	{kontoB, "Sent Items", emlOpts{from: "Ich <ich@example.org>", to: "Muller Logistik <info@example.com>", subject: "Lieferung Paletten", date: "Mon, 01 Jan 2024 12:00:00 +0100", text: "x"}},
	{kontoA, "Sent", emlOpts{from: "=?UTF-8?Q?J=C3=BCrgen_Kessel?= <jk@example.de>", subject: "Termin Werkstatt", date: "Mon, 01 Jan 2024 13:00:00 +0100", text: "x"}},
	// Spam in beiden Konten (verschieden geschrieben)
	{kontoA, "Spam/Phishing & Betrug", emlOpts{subject: "Konto gesperrt", date: "Mon, 01 Jan 2024 14:00:00 +0100", text: "x"}},
	{kontoB, "Junk/Phishing & Betrug", emlOpts{subject: "Konto gesperrt sofort", date: "Mon, 01 Jan 2024 15:00:00 +0100", text: "x"}},
}
