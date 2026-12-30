package server

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// The check of old senders makes way for a backup and goes on after it; cancelled by the owner it waits for the next one.
func TestAlteAbsender(t *testing.T) {
	h, data := backupServer(t)
	dns := sendertest.New()
	var slow atomic.Bool
	h.s.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Hosts: h.s.Accounts.Hosts,
		SenderChecks: sendercheck.Open(filepath.Join(t.TempDir(), sendercheck.FileName)),
		KeyLookup: func(ctx context.Context, name string) ([]string, error) {
			if slow.Load() {
				time.Sleep(50 * time.Millisecond)
			}
			return dns.Lookup(ctx, name)
		}})
	t.Cleanup(h.s.Search.Close)
	s := testPostfach(t)
	proxy := s.Proxy(t)
	konto(t, h, proxy.Port)
	const n = 200
	for i := range n {
		domain := fmt.Sprintf("d%d.example", i)
		s.Add(t, "INBOX", "Received: from out.example by mx.provider.example; "+time.Now().AddDate(0, 0, -40).Format(time.RFC1123Z)+"\r\n"+
			dns.Sign(mailRaw(100+i, "Jemand <a@"+domain+">", "Alt"), domain))
	}
	old := func() map[string]any {
		return jsonOf(t, do(h, "GET", "/api/suche/status", "", true).Body)["old"].(map[string]any)
	}
	until := func(what string, ok func(map[string]any) bool) {
		t.Helper()
		warteBis(t, what, func() (any, bool) { o := old(); return o, ok(o) })
	}
	halfway := func(o map[string]any) bool { return o["running"] == true && o["done"].(float64) > 0 }

	slow.Store(true)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	until("the check at first", halfway)
	h.s.mu.Lock()
	if h.s.indexAussteht() || h.s.belegtOderIndex() != "" {
		t.Error("it is in the way of a restart or of other runs")
	}
	h.s.mu.Unlock()
	proxy.Freeze() // this backup hangs until it is cancelled
	start(t, h, "/api/backup/run", `{}`)
	done := old()["confirmed"].(float64)
	time.Sleep(150 * time.Millisecond)
	h.checkOldNow()
	if o := old(); o["running"] != false || o["confirmed"] != done || done >= n {
		t.Errorf("during the backup: %v, before %v", o, done)
	}
	do(h, "POST", "/api/backup/cancel", "", true)
	warteAuf(t, h, "/api/backup/job")
	until("the check after the backup", halfway)

	if w := do(h, "POST", "/api/suche/alte/abbrechen", "", true); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	h.checkOldNow()
	if o := old(); o["running"] != false || o["cancelled"] != true {
		t.Errorf("cancelled: %v", o)
	}
	slow.Store(false)
	start(t, h, "/api/suche/index", `{}`)
	until("the check after the index", func(o map[string]any) bool { return o["confirmed"] == float64(n) })
}

func (S *Server) checkOldNow() { S.s.checkOld() }

// An account at a provider that notes nothing about senders: sorting checks the new mails by itself, sets a stranger's unsigned one
// aside, and asks the DNS for each key once.
func TestUnbestaetigtOhneVermerk(t *testing.T) {
	h, data := backupServer(t)
	dns := sendertest.New()
	h.s.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Hosts: h.s.Accounts.Hosts,
		SenderChecks: sendercheck.Open(filepath.Join(t.TempDir(), sendercheck.FileName)), KeyLookup: dns.Lookup})
	t.Cleanup(h.s.Search.Close)
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Anna <anna@bekannt.example>", 1))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	dns.Asked()

	n := 9
	add := func(domain string, days int, sign bool) string {
		n++
		arrived := time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z)
		m := strings.Replace(mailRaw(n, "Jemand <a@"+domain+">", "Betreff "+domain), "Mon, 01 Jun 2026 10:00:00 +0200", arrived, 1) // or it would be dated back
		if sign {
			m = dns.Sign(m, domain)
		}
		s.Add(t, "INBOX", "Received: from out.example by mx.provider.example; "+arrived+"\r\n"+m)
		return fmt.Sprintf("<m%d@test>", n)
	}
	unsigned := add("unsigned.example", 1, false)
	add("old.example", 30, false)
	add("bekannt.example", 1, false)
	// The first mail is not set aside before the mailbox has shown that it changes nothing
	if r := ersteAusgabe(probelauf(t, h)); strings.Contains(fmt.Sprint(r["rules"]), "unbestaetigt") {
		t.Fatalf("set aside without a self-test: %v", r)
	}
	for i := range 8 {
		add(fmt.Sprintf("d%d.example", i), 1, true)
	}
	add("disturbed.example", 1, true)
	dns.Disturb("disturbed.example", true)

	m := laufMailsVon(t, h, name, sortiere(t, h))
	for id, x := range m {
		if (x.Folder == "Unbestätigt") != (id == unsigned) {
			t.Errorf("%s: %+v", id, x)
		}
	}
	if m[unsigned].Rule != "unbestaetigt" || s.Count(t, "Unbestätigt") != 1 {
		t.Errorf("set aside: %+v", m[unsigned])
	}
	if asked := dns.Asked(); !slices.Contains(asked, "d0.example") || !slices.Contains(asked, "disturbed.example") {
		t.Errorf("asked: %v", asked)
	}
	dns.Disturb("disturbed.example", false)
	if r := ersteAusgabe(probelauf(t, h)); r["moved"] != 0.0 {
		t.Errorf("sorted again: %v", r)
	}
	if asked := dns.Asked(); !slices.Equal(asked, []string{"disturbed.example"}) {
		t.Errorf("asked in the second run: %v", asked)
	}
	probelauf(t, h)
	if asked := dns.Asked(); len(asked) > 0 {
		t.Errorf("asked in the third run: %v", asked)
	}
	// Switched off, a new sender's mail stays, and nothing has to be checked for it
	src, choice := h.s.Rules, filepath.Join(t.TempDir(), rules.ChoiceFileName)
	h.s.Rules = func() rules.Source { x := src(); x.Choice = choice; return x }
	gruppen(t, h, `{"groups":{"neueAbsender":false}}`)
	add("later.example", 1, false)
	add("signed.example", 1, true)
	if r := ersteAusgabe(probelauf(t, h)); r["moved"] != 0.0 {
		t.Errorf("switched off: %v", r)
	}
	if asked := dns.Asked(); len(asked) > 0 {
		t.Errorf("asked although it is off: %v", asked)
	}
	gruppen(t, h, `{"groups":{"neueAbsender":true}}`)
	if r := ersteAusgabe(probelauf(t, h)); r["moved"] != 1.0 {
		t.Errorf("switched on again: %v", r)
	}
	for _, m := range s.Mails(t, "INBOX") {
		if len(m.Flags) > 0 {
			t.Fatalf("flags changed: %v", m.Flags)
		}
	}

	// The preview asks no DNS either
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	dns.Asked()
	for domain, want := range map[string]string{"unsigned.example": "unconfirmed", "old.example": "unchecked", "d0.example": "confirmed", "disturbed.example": "confirmed"} {
		hits := jsonOf(t, do(h, "GET", "/api/suche/query?spam=1&q="+url.QueryEscape("Betreff "+domain), "", true).Body)["hits"].([]any)
		if len(hits) == 0 {
			t.Errorf("%s: not found", domain)
			continue
		}
		x := jsonOf(t, do(h, "GET", fmt.Sprintf("/api/suche/mail/%v", hits[0].(map[string]any)["id"]), "", true).Body)
		if o, _ := x["origin"].(map[string]any); o["state"] != want {
			t.Errorf("%s: %v, want %s", domain, x["origin"], want)
		}
	}
	if asked := dns.Asked(); len(asked) > 0 {
		t.Errorf("the preview asked: %v", asked)
	}
}
