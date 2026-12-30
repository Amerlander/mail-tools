package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/search"
	"mail-tools/internal/unsub/unsubtest"
)

// newsletterServer: a server whose accounts count as ones at Netcup, a sender to unsubscribe from, and mails in the backup
func newsletterServer(t *testing.T) (h *Server, sender *unsubtest.Server, mail func(folder, address string, daysAgo float64, confirmed bool, path string), index func()) {
	h, data := backupServer(t)
	sender = unsubtest.Start(nil)
	t.Cleanup(sender.Close)
	dir := t.TempDir()
	h.s.Unsub, h.s.NewsletterFile = sender.Client(), filepath.Join(dir, "newsletters.json")
	h.s.Search.Close()
	h.s.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, IndexFile: func() string { return filepath.Join(dir, "index.sqlite") },
		Hosts: func() (map[string]string, error) { return map[string]string{"info_x.de": "mx1.netcup.net"}, nil }})
	t.Cleanup(h.s.Search.Close)
	nr := 0
	mail = func(folder, address string, daysAgo float64, confirmed bool, path string) {
		t.Helper()
		nr++
		at := time.Now().Add(-time.Duration(daysAgo * 24 * float64(time.Hour)))
		_, domain, _ := strings.Cut(address, "@")
		m := ""
		if confirmed {
			m = fmt.Sprintf("Received: from out.example (out.example [192.0.2.7]) by mx1.netcup.net (Postfix) with ESMTPS id A%d; %s\r\n"+
				"Authentication-Results: mx1; dkim=pass header.d=%s\r\n"+
				"DKIM-Signature: v=1; d=%s; s=s; h=from:list-unsubscribe:list-unsubscribe-post; b=x\r\n", nr, at.Format(time.RFC1123Z), domain, domain)
		}
		post := "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
		if strings.HasPrefix(path, "https://") { // a page
			post = ""
		} else {
			path = sender.URL + path
		}
		m += fmt.Sprintf("Message-ID: <%d@x>\r\nFrom: News <%s>\r\nTo: info@x.de\r\nSubject: Ausgabe %d\r\nDate: %s\r\nList-Unsubscribe: <%s>\r\n%s\r\nText\r\n", nr, address, nr, at.Format(time.RFC1123Z), path, post)
		name := fmt.Sprintf("%s mail %d", at.Format("2006-01-02_15-04-05"), nr)
		d := filepath.Join(data, "info_x.de", filepath.FromSlash(folder), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, name+".eml"), []byte(m), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	index = func() {
		t.Helper()
		if _, err := h.s.Search.StartIndex("aktualisieren", nil); err != nil {
			t.Fatal(err)
		}
		h.s.Search.Idle()
	}
	return h, sender, mail, index
}

func newsletterVon(t *testing.T, h *Server, address string) newsletterAbsender {
	t.Helper()
	w := do(h, "GET", "/api/newsletter", "", true)
	var v newsletterAusgabe
	if json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "https:") || strings.Contains(w.Body.String(), "geheim") {
		t.Errorf("the list contains a link: %s", w.Body)
	}
	for _, n := range v.Senders {
		if n.Address == address {
			return n
		}
	}
	return newsletterAbsender{}
}

func abmelden(h *Server, address, stand string) (int, string) {
	w := do(h, "POST", "/api/newsletter/abmelden", fmt.Sprintf(`{"account":"info_x.de","address":%q,"name":"News","stand":%q}`, address, stand), true)
	return w.Code, w.Body.String()
}

func TestNewsletterAbmelden(t *testing.T) {
	h, sender, mail, index := newsletterServer(t)
	if w := do(h, "GET", "/api/newsletter", "", true); w.Code != 409 {
		t.Errorf("without an index: %d %s", w.Code, w.Body)
	}
	mail("INBOX", "a@gut.example", 5, true, "/ok/gut?an=geheim")
	mail("INBOX", "a@kaputt.example", 5, true, "/fehler/kaputt?an=geheim")
	mail("INBOX", "a@fremd.example", 5, false, "/ok/fremd")
	mail("INBOX", "a@spam.example", 9, true, "/ok/spam")
	mail("Spam", "a@spam.example", 5, true, "/ok/spam")
	mail("Spam", "a@nurspam.example", 5, true, "/ok/spam")
	mail("INBOX", "a@seite.example", 5, true, "https://example.org/geheim")
	mail("INBOX", "notifications@github.com", 5, true, "/ok/github")
	index()

	// Whoever must not get a request gets none
	for _, a := range []string{"a@fremd.example", "a@spam.example", "a@nurspam.example", "a@seite.example", "notifications@github.com", "a@unbekannt.example", ""} {
		if code, body := abmelden(h, a, ""); code < 400 || strings.Contains(body, "https:") {
			t.Errorf("%s: %d %s", a, code, body)
		}
	}
	if r := sender.Requests(); len(r) != 0 {
		t.Fatalf("requests to senders that must not get one: %+v", r)
	}
	for a, way := range map[string]string{"a@gut.example": "klick", "a@fremd.example": "", "a@spam.example": "", "a@seite.example": "seite", "notifications@github.com": "github"} {
		if n := newsletterVon(t, h, a); n.Way != way || n.State != "offen" || n.Count != 1 {
			t.Errorf("%s: %+v", a, n)
		}
	}

	// Many clicks at once, from several windows that all know the same: one request
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := abmelden(h, "a@gut.example", "")
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if r := sender.Requests(); len(r) != 1 || r[0].Path != "/ok/gut?an=geheim" || r[0].Body != "List-Unsubscribe=One-Click" || codes[200] != 1 || codes[409] != 7 {
		t.Fatalf("requests: %+v, answers %v", r, codes)
	}
	n := newsletterVon(t, h, "a@gut.example")
	if n.State != "abgemeldet" || n.How != "klick" || n.UnsubAt == "" || n.Problem != "" {
		t.Errorf("after unsubscribing: %+v", n)
	}
	if code, _ := abmelden(h, "a@gut.example", n.TriedAt); code != 409 {
		t.Errorf("again although nothing came since: %d", code)
	}

	// Not confirmed: said so, not recorded as unsubscribed, and a window that does not know of it does not send again
	code, body := abmelden(h, "a@kaputt.example", "")
	if code != 200 || !strings.Contains(body, `"confirmed":false`) || strings.Contains(body, "geheim") {
		t.Errorf("not confirmed: %d %s", code, body)
	}
	n = newsletterVon(t, h, "a@kaputt.example")
	if n.State != "offen" || n.UnsubAt != "" || !strings.Contains(n.Problem, "500") || n.TriedAt == "" {
		t.Errorf("not confirmed: %+v", n)
	}
	if code, _ := abmelden(h, "a@kaputt.example", ""); code != 409 || len(sender.Requests()) != 2 {
		t.Errorf("second window: %d, %d requests", code, len(sender.Requests()))
	}
	if code, _ := abmelden(h, "a@kaputt.example", n.TriedAt); code != 200 || len(sender.Requests()) != 3 { // the owner tries again
		t.Errorf("new try: %d, %d requests", code, len(sender.Requests()))
	}
	if b, _ := os.ReadFile(h.s.NewsletterFile); strings.Contains(string(b), "https") || strings.Contains(string(b), "geheim") {
		t.Errorf("the file contains the link: %s", b)
	}

	// The page of a sender: only in the redirect, and not from where
	w := do(h, "GET", "/api/newsletter/seite?account=info_x.de&address=a@fremd.example", "", true)
	if w.Code != 409 || w.Header().Get("Location") != "" {
		t.Errorf("page of an unconfirmed sender: %d %v", w.Code, w.Header())
	}
	w = do(h, "GET", "/api/newsletter/seite?account=info_x.de&address=a@gut.example", "", true) // leads to this computer
	if w.Code != 409 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "geheim") {
		t.Errorf("page on this computer: %d %v %s", w.Code, w.Header(), w.Body)
	}

	// Without being able to put it on record first, nothing is sent
	os.WriteFile(h.s.NewsletterFile, []byte("kaputt"), 0o644)
	if code, body := abmelden(h, "a@kaputt.example", n.TriedAt); code != 500 || !strings.Contains(body, "Nichts gesendet") || len(sender.Requests()) != 3 {
		t.Errorf("unreadable file: %d %s, %d requests", code, body, len(sender.Requests()))
	}
	if b, _ := os.ReadFile(h.s.NewsletterFile); string(b) != "kaputt" {
		t.Errorf("wrote over a file it cannot read: %s", b)
	}
}

func TestNewsletterEntscheidungen(t *testing.T) {
	h, sender, mail, index := newsletterServer(t)
	mail("INBOX", "a@weiter.example", 20, true, "/ok/1")
	mail("INBOX", "a@weiter.example", 1, true, "/ok/2")
	mail("INBOX", "a@unterwegs.example", 8, true, "/ok/1")
	mail("INBOX", "a@regel.example", 5, true, "/ok/1")
	index()
	merken := func(a, was string) {
		t.Helper()
		if w := do(h, "POST", "/api/newsletter/merken", fmt.Sprintf(`{"account":"info_x.de","address":%q,"name":"News","was":%q}`, a, was), true); w.Code != 200 {
			t.Fatalf("%s %s: %d %s", a, was, w.Code, w.Body)
		}
	}
	merken("a@weiter.example", "behalten")
	if n := newsletterVon(t, h, "a@weiter.example"); n.State != "behalten" {
		t.Errorf("kept: %+v", n)
	}
	merken("a@weiter.example", "offen")
	if b, _ := os.ReadFile(h.s.NewsletterFile); strings.Contains(string(b), "weiter.example") {
		t.Errorf("a decision taken back stays in the file: %s", b)
	}

	// Unsubscribed ten days ago: a mail of yesterday counts, one two days after unsubscribing does not
	at := time.Now().AddDate(0, 0, -10).UTC().Format(time.RFC3339)
	var senders []string
	for _, a := range []string{"a@weiter.example", "a@unterwegs.example", "a@still.example"} {
		senders = append(senders, fmt.Sprintf(`{"account":"info_x.de","address":%q,"name":"News","unsubscribedAt":%q,"how":"klick","triedAt":%q}`, a, at, at))
	}
	os.WriteFile(h.s.NewsletterFile, []byte(`{"senders":[`+strings.Join(senders, ",")+`]}`), 0o644)
	if n := newsletterVon(t, h, "a@weiter.example"); n.State != "weiter" || n.Since != 1 || n.UnderWay != 0 {
		t.Errorf("keeps sending: %+v", n)
	}
	if n := newsletterVon(t, h, "a@unterwegs.example"); n.State != "abgemeldet" || n.Since != 0 || n.UnderWay != 1 {
		t.Errorf("under way: %+v", n)
	}
	if n := newsletterVon(t, h, "a@still.example"); n.State != "abgemeldet" || n.Count != 0 {
		t.Errorf("silent since: %+v", n)
	}
	// Whoever keeps sending may get another request, on another click
	if code, body := abmelden(h, "a@weiter.example", at); code != 200 || len(sender.Requests()) != 1 {
		t.Errorf("once more: %d %s", code, body)
	}
	if n := newsletterVon(t, h, "a@weiter.example"); n.State != "abgemeldet" {
		t.Errorf("the time counts anew: %+v", n)
	}

	// An own rule for the sender is a decision too, one that also looks at the subject is not
	regel := func(cond string) {
		if w := do(h, "POST", "/api/regeln/eigene", `{"folder":"lesen","conditions":[`+cond+`]}`, true); w.Code != 200 {
			t.Fatalf("rule: %d %s", w.Code, w.Body)
		}
	}
	regel(`{"field":"from","value":"a@regel.example"},{"field":"subject","value":"Ausgabe"}`)
	if n := newsletterVon(t, h, "a@regel.example"); n.State != "offen" || n.Rule != nil {
		t.Errorf("rule for some mails: %+v", n)
	}
	regel(`{"field":"domain","value":"regel.example"},{"field":"subject","value":"Ausgabe"}`)
	if n := newsletterVon(t, h, "a@regel.example"); n.State != "offen" {
		t.Errorf("rule for some mails of the domain: %+v", n)
	}
	regel(`{"field":"domain","value":"regel.example"}`)
	n := newsletterVon(t, h, "a@regel.example")
	if n.State != "behalten" || n.Rule == nil {
		t.Fatalf("rule for the domain: %+v", n)
	}
	if w := do(h, "DELETE", "/api/regeln/eigene/"+n.Rule.ID, "", true); w.Code != 200 {
		t.Fatalf("deleting: %d %s", w.Code, w.Body)
	}
	regel(`{"field":"from","value":"a@regel.example"}`)
	if n := newsletterVon(t, h, "a@regel.example"); n.State != "behalten" || n.Rule == nil || n.Rule.FolderPath != "5 Lesen" {
		t.Errorf("rule: %+v", n)
	}
}
