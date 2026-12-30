package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	mailtools "mail-tools"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// geprueft: a mail as the provider of backupServer delivers it, with its results on top. It arrives when it is dated (mailRaw), or the rule about mails
// dated back would take it.
func geprueft(id int, from, subject, results string) string {
	return fmt.Sprintf("Return-Path: <x@out.example>\r\nReceived: from out.example (out.example [192.0.2.7]) by mx1.netcup.net (Postfix) with ESMTPS id A%d; Mon, 01 Jun 2026 10:00:05 +0200\r\n"+
		"Authentication-Results: mx1; %s\r\n", id, results) + mailRaw(id, from, subject)
}

const (
	unsigniert    = "dkim=none; spf=pass smtp.mailfrom=x@out.example"
	durchgefallen = "dkim=none; spf=fail smtp.mailfrom=x@out.example"
)

// Switched off, a new sender nothing confirms stays in the inbox. One whose check failed and one that uses the owner's address are set
// aside all the same. Switched on again, the next run takes the others too.
func TestUnbestaetigtAus(t *testing.T) {
	h, data := backupServer(t)
	dir := filepath.Dir(data)
	h.s.Config.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"))
	s.Add(t, "INBOX", geprueft(10, "Museum <kasse@museum.example>", "Ihre Anfrage", unsigniert))
	s.Add(t, "INBOX", geprueft(11, "Studie <x@studie.example>", "Hallo", "dkim=pass header.d=versand.example; spf=pass smtp.mailfrom=x@versand.example"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	if on := gruppen(t, h, ""); !on[rules.NewSendersKey] {
		t.Fatalf("an installation from before the switch goes on setting them aside: %v", on)
	}
	if r := ersteAusgabe(probelauf(t, h)); strings.Count(fmt.Sprint(r["rules"]), "unbestaetigt") != 1 {
		t.Fatalf("on: %v", r)
	}
	gruppen(t, h, `{"groups":{"neueAbsender":false}}`)
	r := ersteAusgabe(probelauf(t, h))
	if strings.Contains(fmt.Sprint(r["rules"]), "unbestaetigt") {
		t.Errorf("off: %v", r)
	}
	sortiere(t, h)
	if u := holeUebersicht(t, h).Aside; u.Count != 0 || s.Count(t, "INBOX") < 2 {
		t.Errorf("off, on the overview: %+v", u)
	}

	s.Add(t, "INBOX", geprueft(13, "Bank <service@bank.example>", "Neue Nachricht", durchgefallen))
	s.Add(t, "INBOX", geprueft(14, "Ich <"+imaptest.User+">", "Rechnung", durchgefallen))
	want := map[string]string{"<m13@test>": "pruefung-fehlgeschlagen", "<m14@test>": "pruefung-fehlgeschlagen"}
	moved := func() {
		t.Helper()
		got := map[string]string{}
		for id, x := range laufMailsVon(t, h, name, sortiere(t, h)) {
			if x.Folder == "Unbestätigt" {
				got[id] = x.Rule
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("set aside: %v, want %v", got, want)
		}
	}
	moved()
	if u := holeUebersicht(t, h).Aside; u.Count != 2 { // still waiting, so the overview asks about them
		t.Errorf("waiting: %+v", u)
	}
	gruppen(t, h, `{"groups":{"neueAbsender":true}}`)
	want = map[string]string{"<m10@test>": "unbestaetigt", "<m11@test>": "unbestaetigt"}
	moved()
}

// New senders nothing confirms are set aside, a forged one before the rule for its name; everybody else is left alone. The
// owner's word brings them to the inbox or into the spam, and each can be undone.
func TestUnbestaetigt(t *testing.T) {
	h, _ := backupServer(t)
	h.s.UnbestaetigtFile = filepath.Join(t.TempDir(), "unconfirmed.json")
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Anna <anna@bekannt.example>", 1))
	add := func(id int, from, results string, flags ...imap.Flag) {
		s.Add(t, "INBOX", geprueft(id, from, fmt.Sprintf("Betreff %d", id), results), flags...)
	}
	add(10, "Museum <kasse@museum.example>", unsigniert)
	add(11, "Museum <kasse@museum.example>", unsigniert)
	add(12, "Dachprofi <a@dach.example>", unsigniert)
	add(13, "REWE eBon <ebon@rewe.de>", durchgefallen) // a rule files this sender
	add(14, "Epic Games <help@epicgames.com>", unsigniert)
	add(15, "Anna <anna@bekannt.example>", durchgefallen) // written to
	add(16, "Gelesen <a@gelesen.example>", unsigniert, imap.FlagSeen)
	add(17, "Stern <a@stern.example>", unsigniert, imap.FlagFlagged)
	add(18, "Echt <a@echt.example>", "dkim=pass header.d=echt.example")
	add(19, "Ich <"+imaptest.User+">", durchgefallen)
	add(20, "Ich <"+imaptest.User+">", unsigniert)

	name := konto(t, h, s.Port)
	if r := ersteAusgabe(probelauf(t, h)); strings.Contains(fmt.Sprint(r["rules"]), "unbestaetigt") {
		t.Fatalf("without a backup nobody is known: %v", r)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	run := sortiere(t, h)
	warteIndex(t, h) // the backup followed, and the index follows it
	m := laufMailsVon(t, h, name, run)
	want := map[string]string{"<m10@test>": "unbestaetigt", "<m11@test>": "unbestaetigt", "<m12@test>": "unbestaetigt", "<m13@test>": "pruefung-fehlgeschlagen", "<m19@test>": "pruefung-fehlgeschlagen"}
	for id, x := range m {
		if aside := x.Folder == "Unbestätigt"; aside != (want[id] != "") || aside && x.Rule != want[id] {
			t.Errorf("%s: %+v", id, x)
		}
	}
	if n := s.Count(t, "Unbestätigt"); n != len(want) {
		t.Fatalf("%d set aside", n)
	}

	aside := func() string {
		t.Helper()
		var b strings.Builder
		u := holeUebersicht(t, h).Aside
		fmt.Fprint(&b, u.Count)
		for _, a := range u.Senders {
			fmt.Fprintf(&b, " %s=%d,%v,%v", a.Address, a.N, a.Failed, a.Own)
		}
		return b.String()
	}
	if got := aside(); !strings.HasPrefix(got, "5 ") || !strings.Contains(got, " kasse@museum.example=2,false,false") || !strings.Contains(got, imaptest.User+"=1,true,true") {
		t.Fatalf("overview: %s", got)
	}
	// To look at: the newest first, each as the backup has it
	ansehen := func(address string) []unbestaetigtMail {
		t.Helper()
		w := do(h, "GET", "/api/unbestaetigt/mails?"+url.Values{"account": {name}, "address": {address}}.Encode(), "", true)
		var out []unbestaetigtMail
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", address, w.Code, w.Body)
		}
		return out
	}
	if l := ansehen("kasse@museum.example"); len(l) != 2 || l[0].Subject != "Betreff 11" || l[1].Subject != "Betreff 10" || l[0].ID == 0 || l[0].ID == l[1].ID {
		t.Errorf("mails of the sender: %+v", l)
	} else if x := jsonOf(t, do(h, "GET", fmt.Sprintf("/api/suche/mail/%d", l[0].ID), "", true).Body); x["headers"].(map[string]any)["subject"] != "Betreff 11" {
		t.Errorf("the mail: %v", x)
	}
	if l := ansehen("a@echt.example"); len(l) != 0 {
		t.Errorf("not set aside: %+v", l)
	}
	word := func(address string, genuine bool, code int) map[string]any {
		t.Helper()
		w := do(h, "POST", "/api/unbestaetigt", fmt.Sprintf(`{"account":%q,"address":%q,"genuine":%v}`, name, address, genuine), true)
		if w.Code != code {
			t.Fatalf("%s: %d %s", address, w.Code, w.Body)
		}
		return jsonOf(t, w.Body)
	}

	// Genuine: both mails back in the inbox, a rule keeps the next one there, sorting leaves them alone
	inbox := s.Count(t, "INBOX")
	k := word("kasse@museum.example", true, 200)
	if k["moved"] != 2.0 || k["rule"] != true || k["folder"] != "INBOX" || s.Count(t, "INBOX") != inbox+2 || s.Count(t, "Unbestätigt") != 3 {
		t.Fatalf("genuine: %v", k)
	}
	word("kasse@museum.example", true, 409)
	add(21, "Museum <kasse@museum.example>", unsigniert)
	if r := ersteAusgabe(probelauf(t, h)); r["moved"] != 0.0 {
		t.Errorf("sorted again: %v", r)
	}
	// Undone as one run: asked about again
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, k["runId"]))
	if r := ersteAusgabe(warte(t, h)); r["restored"] != 2.0 {
		t.Errorf("undone: %v", r)
	}
	if got := aside(); !strings.Contains(got, "kasse@museum.example=2") {
		t.Errorf("after undoing: %s", got)
	}

	// Spam: no rule. One's own address: no rule either, it would let every forgery through
	if k := word("a@dach.example", false, 200); k["moved"] != 1.0 || k["rule"] != false || k["folder"] != "Spam / Werbung & Gewinnspiele" {
		t.Errorf("spam: %v", k)
	}
	if k := word(imaptest.User, true, 200); k["moved"] != 1.0 || k["rule"] != false {
		t.Errorf("own address: %v", k)
	}
	if w := do(h, "GET", "/api/regeln/eigene", "", true); strings.Contains(w.Body.String(), "dach.example") || strings.Contains(w.Body.String(), imaptest.User) {
		t.Errorf("rules: %s", w.Body)
	}

	// Dismissed: gone from the page, the mails stay
	n := s.Count(t, "Unbestätigt")
	u := holeUebersicht(t, h).Aside
	if w := do(h, "POST", "/api/unbestaetigt/fertig", fmt.Sprintf(`{"upTo":%q}`, u.UpTo), true); w.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	if got := aside(); got != "0" || s.Count(t, "Unbestätigt") != n {
		t.Errorf("dismissed: %s", got)
	}

	// Set aside before any backup had it: it comes from the mail server, by the same rules, and stays unread there
	raw := strings.Replace(geprueft(22, "Dachprofi <b@dach.example>", "Betreff 22", unsigniert), "\r\n\r\nHallo\r\n", "\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: multipart/alternative; boundary=\"b\"\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nHallo Text\r\n--b\r\nContent-Type: text/html\r\n\r\n"+
		"<p onclick=\"x()\">Hallo <b>HTML</b></p><script>alert(1)</script><img src=\"https://t.example/p.png\">\r\n"+
		"--b\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"Angebot.pdf\"\r\n\r\n%PDF-1.4\r\n"+
		"--b\r\nContent-Type: text/html\r\nContent-Disposition: attachment; filename=\"Seite.html\"\r\n\r\n<script>alert(1)</script>\r\n--b--\r\n", 1)
	s.Add(t, "INBOX", raw)
	sortiere(t, h)
	l := ansehen("b@dach.example")
	if len(l) != 1 || l[0].ID != 0 || l[0].MessageID != "<m22@test>" {
		t.Fatalf("not backed up: %+v", l)
	}
	load := func(id string, code int) map[string]any {
		t.Helper()
		w := do(h, "POST", "/api/unbestaetigt/mail", fmt.Sprintf(`{"account":%q,"messageId":%q}`, name, id), true)
		if w.Code != code {
			t.Fatalf("load %s: %d %s", id, w.Code, w.Body)
		}
		return jsonOf(t, w.Body)
	}
	m22 := load(l[0].MessageID, 200)
	if m22["headers"].(map[string]any)["subject"] != "Betreff 22" || !strings.Contains(m22["text"].(string), "Hallo Text") || m22["hasHtml"] != true || m22["blockedImages"] != 1.0 {
		t.Errorf("loaded: %v", m22)
	}
	if o, _ := m22["origin"].(map[string]any); o["state"] != "unconfirmed" {
		t.Errorf("origin of the loaded mail: %v", m22["origin"])
	}
	if r, _ := m22["rules"].(map[string]any); !strings.Contains(fmt.Sprint(r["moves"]), "rule:unbestaetigt") {
		t.Errorf("rules of the loaded mail: %v", m22["rules"])
	}
	for images, csp := range map[string]string{"0": search.FrameCSP(false), "1": search.FrameCSP(true)} {
		w := do(h, "GET", fmt.Sprint(m22["frame"], "?images=", images), "", true)
		doc := w.Body.String()
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") != csp || !strings.Contains(doc, "Hallo <b>HTML</b>") || strings.Contains(doc, "alert") ||
			strings.Contains(doc, "onclick") || strings.Contains(doc, "t.example") != (images == "1") {
			t.Errorf("frame, images %s: %d %v %s", images, w.Code, w.Header(), doc)
		}
	}
	// Its attachments: the browser shows a PDF and downloads a page, which could run a script here
	for file, want := range map[string]string{"0/Angebot.pdf": "application/pdf inline; filename=Angebot.pdf", "1/Seite.html": "application/octet-stream attachment; filename=Seite.html"} {
		w := do(h, "GET", fmt.Sprint(m22["files"], "/", file), "", true)
		if got := w.Header().Get("Content-Type") + " " + w.Header().Get("Content-Disposition"); w.Code != 200 || got != want || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("attachment %s: %d %v", file, w.Code, w.Header())
		}
	}
	for _, path := range []string{"/api/unbestaetigt/mail/x/koerper", "/api/unbestaetigt/mail/x/anhang/0/a.pdf", fmt.Sprint(m22["files"], "/2/a.pdf"), fmt.Sprint(m22["files"], "/x/a.pdf")} {
		if w := do(h, "GET", path, "", true); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	unread := false
	for _, x := range s.Mails(t, "Unbestätigt") {
		if strings.Contains(string(x.Raw), "<m22@test>") {
			unread = !slices.Contains(x.Flags, imap.FlagSeen)
		}
	}
	if !unread {
		t.Error("the loaded mail is read or gone on the server")
	}
	// Only mails that were set aside and are still open, and only where they were put
	load("<m18@test>", 409)
	s.Delete(t, "Unbestätigt")
	load("<m22@test>", 404)

	// The preview says where a mail comes from
	warteIndex(t, h)
	hits := jsonOf(t, do(h, "GET", "/api/suche/query?spam=1&q="+url.QueryEscape("Betreff 18"), "", true).Body)["hits"].([]any)
	if len(hits) == 0 {
		t.Fatal("not found")
	}
	x := jsonOf(t, do(h, "GET", fmt.Sprintf("/api/suche/mail/%v", hits[0].(map[string]any)["id"]), "", true).Body)
	if o, _ := x["origin"].(map[string]any); o["state"] != "confirmed" || o["domain"] != "echt.example" {
		t.Errorf("origin: %v", x["origin"])
	}
}
