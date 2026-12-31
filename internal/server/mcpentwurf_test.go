package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/mailparse"
)

// Drafts over the real address: what the approval page shows is what lies in the drafts folder.

func (f *agentTest) sichern() {
	f.Helper()
	start(f.T, f.h, "/api/backup/run", `{}`)
	warteAuf(f.T, f.h, "/api/backup/job")
	warteIndex(f.T, f.h)
}

func (f *agentTest) entwuerfe(folder string) []*mailparse.Mail {
	f.Helper()
	var out []*mailparse.Mail
	for _, x := range f.infoIMAP.Mails(f, folder) {
		m, err := mailparse.Parse(x.Raw, mailparse.Options{})
		if err != nil {
			f.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func an(l *mailparse.AddressList) string {
	if l == nil {
		return ""
	}
	out := []string{}
	for _, a := range l.Value {
		out = append(out, strings.TrimSpace(a.Name+" "+a.Address))
	}
	return strings.Join(out, ", ")
}

func TestAgentEntwurf(t *testing.T) {
	f := agentServer(t)
	f.infoIMAP.CreateMarked(t, "Vorbereitet", imap.MailboxAttrDrafts)
	f.infoIMAP.Create(t, "Gesendet")
	f.infoIMAP.Add(t, "Gesendet", mailRaw(10, "=?UTF-8?Q?T=C3=B6pferei_Holt?= <info@beispiel.de>", "Alt"))
	f.infoIMAP.Add(t, "INBOX", "Message-ID: <frage@example.org>\r\nReferences: <anfang@example.org>\r\nDate: Tue, 02 Jun 2026 10:00:00 +0200\r\nFrom: Carla <carla@example.org>\r\n"+
		"To: info@beispiel.de, Dora <dora@example.org>\r\nReply-To: shop@example.net\r\nSubject: Streng vertraulich\r\n\r\nWann kommt es?\r\n")
	f.sichern()
	melden := f.meldungen()
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","drafts":"always","rules":"off","sort":"off"}`)
	cs := f.sitzung(token)
	ch := make(chan antwort, 1)

	// A new mail
	neu := map[string]any{"to": []string{"Änne Weiß <aenne@example.org>"}, "cc": []string{"berger@example.org"}, "subject": "Grüße\r\nBcc: boese@example.net", "text": "Hallo Änne,\n\nbis bald."}
	go func() { ch <- rufe(cs, "create_draft", neu) }()
	q, inhalt := f.frei("once")
	a := <-ch
	if a.fehler {
		t.Fatal(a.text)
	}
	if q["title"] != "Neue Mail als Entwurf ablegen?" {
		t.Errorf("request: %v", q)
	}
	e := inhalt["entwurf"].(map[string]any)
	if s := fmt.Sprint(e["von"], e["an"], e["cc"]); e["konto"] != f.info || !strings.Contains(s, "Töpferei Holt") || !strings.Contains(s, "aenne@example.org") || !strings.Contains(s, "berger@example.org") {
		t.Errorf("on the page: %v", e)
	}
	if e["betreff"] != "Grüße Bcc: boese@example.net" || e["text"] != "Hallo Änne,\n\nbis bald." || e["antwort"] != false {
		t.Errorf("on the page: %v", e)
	}
	l := f.entwuerfe("Vorbereitet")
	if len(l) != 1 {
		t.Fatalf("%d drafts", len(l))
	}
	if m := l[0]; an(m.From) != "Töpferei Holt info@beispiel.de" || an(m.To) != "Änne Weiß aenne@example.org" || an(m.Cc) != "berger@example.org" || m.Bcc != nil || m.Subject != e["betreff"] || strings.TrimSpace(m.Text) != e["text"] {
		t.Errorf("the draft: %s | %s | %s | %q | %q", an(m.From), an(m.To), an(m.Cc), m.Subject, m.Text)
	}
	if m := jsonOf(t, stringBytes(a.text)); m["folder"] != "Vorbereitet" || m["sent"] != false {
		t.Errorf("the answer: %s", a.text)
	}
	melden.kommt(t, "aenderungen: Claude Code hat einen Entwurf abgelegt")

	// The same call again writes no second one and changes nothing
	go func() { ch <- rufe(cs, "create_draft", neu) }()
	f.frei("once")
	if a := <-ch; a.fehler || !strings.Contains(a.text, "there already") {
		t.Errorf("again: %+v", a)
	}

	// A reply goes to the Reply-To, and the page says so
	id := mails(f.ok(cs, "search_mails", f.nach("Wann kommt")))[0]["id"]
	go func() { ch <- rufe(cs, "draft_reply", map[string]any{"id": id, "text": "Morgen."}) }()
	_, inhalt = f.frei("once")
	if a := <-ch; a.fehler || !strings.Contains(a.text, "asks for replies to another address") {
		t.Fatalf("reply: %+v", a)
	}
	e = inhalt["entwurf"].(map[string]any)
	if !strings.Contains(fmt.Sprint(e["hinweise"]), "carla@example.org") || !strings.Contains(e["zitat"].(string), "> Wann kommt es?") || e["antwort"] != true {
		t.Errorf("the reply on the page: %v", e)
	}
	l = f.entwuerfe("Vorbereitet")
	if len(l) != 2 {
		t.Fatalf("%d drafts", len(l))
	}
	if m := l[1]; an(m.To) != "shop@example.net" || m.Cc != nil || m.Subject != "Re: Streng vertraulich" || m.InReplyTo != "<frage@example.org>" || len(m.References) != 2 || !strings.HasPrefix(m.Text, "Morgen.") {
		t.Errorf("the reply: %s | %s | %q | %q %q", an(m.To), an(m.Cc), m.Subject, m.InReplyTo, m.References)
	}
	go func() { ch <- rufe(cs, "draft_reply", map[string]any{"id": id, "text": "Morgen.", "reply_all": true}) }()
	f.frei("once")
	if a := <-ch; a.fehler {
		t.Fatal(a.text)
	}
	if l = f.entwuerfe("Vorbereitet"); len(l) != 3 || an(l[2].Cc) != "Dora dora@example.org" {
		t.Errorf("to all: %s", an(l[len(l)-1].Cc))
	}
	if n := f.infoIMAP.Count(t, "Gesendet"); n != 1 {
		t.Errorf("%d sent mails", n)
	}

	// The log: three changes without a way back, nothing out of the mail
	c := f.aenderungen()
	if len(c) != 3 || c[0]["zurueck"] != nil || !strings.Contains(c[2]["what"].(string), "aenne@example.org") {
		t.Errorf("changes: %v", c)
	}
	if l := f.lies(filepath.Join(filepath.Dir(f.h.s.Accounts.File), "agents-log.jsonl")); strings.Contains(l, "vertraulich") || strings.Contains(l, "carla") || strings.Contains(l, "shop@") {
		t.Errorf("out of a mail in the log: %s", l)
	}

	// Refused before anybody is asked
	for name, args := range map[string]map[string]any{
		"account":   {"account": f.privat, "to": []string{"a@example.org"}, "subject": "x", "text": "x"},
		"recipient": {"to": []string{"a@example.org\r\nBcc: b@example.org"}, "subject": "x", "text": "x"},
		"subject":   {"subject": " \n", "text": "x"},
		"text":      {"subject": "x", "text": "\n"},
	} {
		if a := rufe(cs, "create_draft", args); !a.fehler || strings.Contains(a.text, "approved") {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if a := rufe(cs, "draft_reply", map[string]any{"id": "1-x", "text": "x"}); !a.fehler {
		t.Errorf("a mail that is not there: %+v", a)
	}
}

// An agent corrects its own draft, also a reply, and brings it into another account; the owner does so from the log.
func TestAgentEntwurfAendern(t *testing.T) {
	f := agentServer(t)
	f.infoIMAP.Create(t, "Entwürfe")
	f.infoIMAP.Add(t, "INBOX", "Message-ID: <frage@example.org>\r\nDate: Tue, 02 Jun 2026 10:00:00 +0200\r\nFrom: Carla <carla@example.org>\r\nTo: info@beispiel.de\r\nSubject: Kacheln\r\n\r\nWann kommt es?\r\n")
	f.sichern()
	f.passkey()
	f.an(true)
	_, token := f.agent("Claude Code", `,"levels":{"read":"free","drafts":"always","rules":"off","sort":"off"}`)
	cs := f.sitzung(token)
	ch := make(chan antwort, 1)
	tu := func(tool string, args map[string]any) (q, inhalt, out map[string]any) {
		t.Helper()
		go func() { ch <- rufe(cs, tool, args) }()
		q, inhalt = f.frei("once")
		a := <-ch
		if a.fehler {
			t.Fatal(a.text)
		}
		return q, inhalt["entwurf"].(map[string]any), jsonOf(t, stringBytes(a.text))
	}
	id := mails(f.ok(cs, "search_mails", f.nach("Wann kommt")))[0]["id"]
	_, _, out := tu("draft_reply", map[string]any{"id": id, "text": "Morgen."})
	key := out["draft_id"]
	q, e, out := tu("change_draft", map[string]any{"id": key, "text": "Guten Tag,\n\nam Freitag.", "cc": []string{"dora@example.org"}})
	if q["title"] != "Entwurf ändern?" || e["ersetzt"] == nil || e["aus"] != nil || e["text"] != "Guten Tag,\n\nam Freitag." || !strings.Contains(e["zitat"].(string), "> Wann kommt es?") {
		t.Errorf("on the page: %v %v", q, e)
	}
	l := f.entwuerfe("Entwürfe")
	if len(l) != 1 || out["draft_id"] != key {
		t.Fatalf("%d drafts, %v", len(l), out)
	}
	if m := l[0]; !strings.HasPrefix(m.Text, "Guten Tag,\n\nam Freitag.\n\nAm ") || !strings.Contains(m.HTML, "<div>Guten Tag,</div>\n<div><br></div>\n<div>am Freitag.</div>") ||
		an(m.To) != "Carla carla@example.org" || an(m.Cc) != "dora@example.org" || m.Subject != "Re: Kacheln" || m.InReplyTo != "<frage@example.org>" {
		t.Errorf("the draft: %s | %s | %q | %q | %q", an(m.To), an(m.Cc), m.Subject, m.InReplyTo, m.Text)
	}
	if n := f.infoIMAP.Count(t, "Papierkorb"); n != 2 {
		t.Errorf("%d in the trash", n)
	}

	// By the id the search gives it
	f.sichern()
	id = mails(f.ok(cs, "search_mails", f.nach("Freitag")))[0]["id"]
	tu("change_draft", map[string]any{"id": id, "cc": []string{}, "subject": "Re: Kacheln für Carla"})
	if l = f.entwuerfe("Entwürfe"); len(l) != 1 || l[0].Cc != nil || l[0].Subject != "Re: Kacheln für Carla" || !strings.HasPrefix(l[0].Text, "Guten Tag,") {
		t.Errorf("by the id of the search: %d", len(l))
	}

	// Refused before anybody is asked: another account, nothing to change, a draft of another agent
	_, fremd := f.agent("Codex", `,"noPasskey":true`)
	for name, a := range map[string]antwort{
		"account": rufe(cs, "change_draft", map[string]any{"id": key, "account": f.privat}),
		"nothing": rufe(cs, "change_draft", map[string]any{"id": key}),
		"unknown": rufe(cs, "change_draft", map[string]any{"id": "gibtsnicht", "text": "x"}),
		"agent":   rufe(f.sitzung(fremd), "change_draft", map[string]any{"id": key, "text": "x"}),
	} {
		if !a.fehler || strings.Contains(a.text, "approved") {
			t.Errorf("%s: %+v", name, a)
		}
	}

	// The log offers the newest change to be brought into another mailbox, and nothing of the mail is in it
	c := f.aenderungen()
	if len(c) != 3 || c[0]["entwurf"] == nil || c[1]["entwurf"] != nil || c[0]["zurueck"] != nil {
		t.Fatalf("changes: %v", c)
	}
	if l := f.lies(filepath.Join(filepath.Dir(f.h.s.Accounts.File), "agents-log.jsonl")); strings.Contains(l, "Kacheln") || strings.Contains(l, "carla") {
		t.Errorf("out of a mail in the log: %s", l)
	}
	// The owner looks at it there, as it was written last, and nobody has to open the vault for it
	w := do(f.h, "GET", fmt.Sprint("/api/agenten/entwuerfe/", key), "", true)
	if w.Code != 200 {
		t.Fatalf("looking at it: %d %s", w.Code, w.Body)
	}
	m := jsonOf(t, w.Body)
	if h := m["headers"].(map[string]any); h["subject"] != "Re: Kacheln für Carla" || !strings.Contains(fmt.Sprint(h["to"]), "carla@example.org") || !strings.HasPrefix(m["text"].(string), "Guten Tag,") ||
		m["account"] != f.info || m["origin"] != nil || m["rules"] != nil {
		t.Errorf("the draft to look at: %v", m)
	}
	if w := do(f.h, "GET", fmt.Sprint(m["frame"], "?images=0"), "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "am Freitag.") {
		t.Errorf("its body: %d %s", w.Code, w.Body)
	}
	if w := do(f.h, "GET", "/api/agenten/entwuerfe/nichts", "", true); w.Code != 404 {
		t.Errorf("an unknown draft: %d", w.Code)
	}
	weg := fmt.Sprintf("/api/agenten/entwuerfe/%s/postfach", key)
	if w := do(f.h, "POST", weg, `{"konto":"`+f.privat+`"}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "Entwurfsordner") {
		t.Errorf("without a drafts folder there: %d %s", w.Code, w.Body)
	}
	f.privatIMAP.Create(t, "Entwürfe")
	if w := do(f.h, "POST", weg, `{"konto":"`+f.privat+`"}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := f.infoIMAP.Count(t, "Entwürfe"); n != 0 || f.privatIMAP.Count(t, "Entwürfe") != 1 {
		t.Errorf("%d drafts left", n)
	}
	if e := f.aenderungen()[0]["entwurf"].(map[string]any); e["konto"] != f.privat {
		t.Errorf("in the log: %v", e)
	}
	if a := rufe(cs, "change_draft", map[string]any{"id": key, "text": "x"}); !a.fehler || !strings.Contains(a.text, "an account you cannot use") {
		t.Errorf("in an account the agent does not have: %+v", a)
	}
	for path, body := range map[string]string{weg: `{"konto":"gibt-es-nicht"}`, "/api/agenten/entwuerfe/nichts/postfach": `{"konto":"` + f.info + `"}`} {
		if w := do(f.h, "POST", path, body, true); w.Code != 404 {
			t.Errorf("%s %s: %d", path, body, w.Code)
		}
	}
}

func TestAgentEntwurfOhneOrdner(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	_, token := f.agent("Claude Code", `,"noPasskey":true`)
	cs := f.sitzung(token)
	if a := rufe(cs, "create_draft", map[string]any{"subject": "x", "text": "x"}); !a.fehler || !strings.Contains(a.text, "no drafts folder") {
		t.Errorf("%+v", a)
	}
	if n := f.infoIMAP.Count(t, "INBOX"); n != 2 || len(f.aenderungen()) != 0 {
		t.Errorf("something was written: %d", n)
	}
	// The mails of the other account are not there for a reply
	b, _ := os.ReadFile(f.h.s.Accounts.File)
	if !strings.Contains(string(b), f.privat) {
		t.Fatal("no second account")
	}
	if m := f.ok(cs, "search_mails", f.nach("Befund")); m["total"] != 0.0 {
		t.Errorf("%v", m)
	}
}

// The next backup saves the draft like any other mail. The finished one is saved beside it, whether the mail program gives it a
// Message-ID of its own or keeps that of the draft (docs/backup.md).
func TestEntwurfImBackup(t *testing.T) {
	f := agentServer(t)
	f.infoIMAP.Create(t, "Entwürfe")
	f.infoIMAP.Create(t, "Gesendet")
	f.an(true)
	_, token := f.agent("Claude Code", `,"noPasskey":true`)
	cs := f.sitzung(token)
	f.ok(cs, "create_draft", map[string]any{"subject": "Bestellung Ton", "text": "Entwurfsfassung"})
	f.sichern()
	treffer := func(q string) float64 {
		t.Helper()
		return f.ok(cs, "search_mails", f.nach(q))["total"].(float64)
	}
	if treffer("Entwurfsfassung") != 1 {
		t.Fatal("the draft is not in the backup")
	}
	id := f.entwuerfe("Entwürfe")[0].MessageID
	gesendet := func(id, text string) {
		f.infoIMAP.Add(t, "Gesendet", "Message-ID: "+id+"\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: info@beispiel.de\r\nTo: x@example.org\r\nSubject: Bestellung Ton\r\n\r\n"+text+"\r\n")
	}
	gesendet("<neu@beispiel.de>", "Endfassung")
	gesendet(id, "Gleichfassung")
	f.sichern()
	if treffer("Endfassung") != 1 || treffer("Entwurfsfassung") != 1 {
		t.Error("with an id of its own there are two mails")
	}
	if treffer("Gleichfassung") != 1 {
		t.Error("the mail sent under the Message-ID of the draft is not in the backup")
	}
	if treffer("Bestellung Ton") != 3 {
		t.Error("the search does not show the draft and both sent mails")
	}
}
