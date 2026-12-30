package sorter

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// headClient: a mailbox whose mails carry the results of the mail provider in their headers.
type headClient struct {
	*fakeClient
	results map[uint32]string
	heads   []uint32 // read on their own
}

func (c *headClient) head(uid uint32) []byte {
	return []byte("Return-Path: <a@shop.example>\r\nReceived: from out.example (out.example [192.0.2.7])\r\n\tby mx2f44.netcup.net (Postfix) with ESMTPS id A; Tue, 1 Dec 2026 10:00:00 +0100\r\n" +
		"Authentication-Results: mx2f44; " + c.results[uid] + "\r\nFrom: Shop <a@shop.example>\r\nSubject: x\r\n\r\n")
}

func (c *headClient) FetchHeads(ctx context.Context, mailbox string, uids []uint32, onHead func(uint32, []byte)) error {
	c.heads = append(c.heads, uids...)
	for _, u := range uids {
		onHead(u, c.head(u))
	}
	return nil
}

func (c *headClient) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	return c.fakeClient.FetchBodies(ctx, mailbox, uids, size, batchSize, func(uid uint32, b mailparse.Body, _ []byte) { onBody(uid, b, c.head(uid)) }, onProgress)
}

func TestPlanOrigin(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "known", "folder": "bestellungen", "when": { "from": "known@" } },
		{ "id": "failed", "folder": "spamPhishing", "when": { "subject": "Rechnung", "origin": "failed" } },
		{ "id": "unsigned", "folder": "spamPhishing", "when": { "body": "zahlbar", "origin": "unconfirmed" } }
	] }`)
	const bad, none, good = "dkim=fail header.d=shop.example; spf=fail smtp.mailfrom=a@shop.example", "dkim=none; spf=pass smtp.mailfrom=a@shop.example", "dkim=pass header.d=shop.example"
	client := func() *headClient {
		return &headClient{fakeClient: &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
			{uid: 1, from: "Shop <a@shop.example>", subject: "Rechnung 1"},
			{uid: 2, from: "Shop <a@shop.example>", subject: "Rechnung 2", body: "zahlbar"},
			{uid: 3, from: "Shop <a@shop.example>", subject: "Rechnung 3", body: "zahlbar"},
			{uid: 4, from: "Shop <known@shop.example>", subject: "Rechnung 4"},
			{uid: 5, from: "Shop <a@shop.example>", subject: "Hallo", body: "zahlbar"},
			{uid: 6, from: "Shop <a@shop.example>", subject: "Rechnung 6", flagged: true},
		}}}}, results: map[uint32]string{1: bad, 2: none, 3: good, 4: bad, 5: none, 6: bad}}
	}
	folder := pathOf(t, rs, "failed")
	c := client()
	p, err := PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Judge: judgeAt("mx2f44.netcup.net", nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	want := `[1,"failed","` + folder + `"] [4,"known","7 Bestellungen & Belege"] [5,"unsigned","` + folder + `"]* [2,"unsigned","` + folder + `"]*`
	if got := items(p); got != want {
		t.Errorf("plan:\n got %s\nwant %s", got, want)
	}
	// Whole headers only where a rule asks; the content rules find them with the text
	if slices.Sort(c.heads); !slices.Equal(c.heads, []uint32{1, 2, 3}) {
		t.Errorf("headers read: %v", c.heads)
	}

	// A provider whose notes mean nothing here, and nothing to check with: no mail counts as forged
	c = client()
	if p, err = PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Judge: judgeAt("imap.example.org", nil, nil)}); err != nil {
		t.Fatal(err)
	}
	if got := items(p); got != `[4,"known","7 Bestellungen & Belege"]` {
		t.Errorf("unknown provider: %s", got)
	}
	// Nobody to ask: nothing is read
	c = client()
	if p, err = PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs}); err != nil {
		t.Fatal(err)
	}
	if got := items(p); got != `[4,"known","7 Bestellungen & Belege"]` || len(c.heads) > 0 {
		t.Errorf("without a judge: %s, headers %v", got, c.heads)
	}
}

// judgeAt: the judge of the account „k“ at a mail server
func judgeAt(host string, kept *sendercheck.Store, lookup sendercheck.Lookup) *search.Judge {
	return search.New(search.Options{SenderChecks: kept, KeyLookup: lookup, Hosts: func() (map[string]string, error) {
		return map[string]string{"k": host}, nil
	}}).Judge("k")
}

// At a provider that notes nothing the mails are loaded whole and checked, those for which a rule asks and no others: the rules by
// header, the rules by text, a mail too large to load. None is marked as read.
func TestPlanChecksSenders(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "genuine", "folder": "bestellungen", "when": { "subject": "Rechnung", "origin": "confirmed" } },
		{ "id": "unsigned", "folder": "spamPhishing", "when": { "body": "zahlbar", "origin": "unconfirmed" } }
	] }`)
	s, dns := imaptest.Start(t, imaptest.Options{}), sendertest.New()
	add := func(domain, subject, text string, sign bool) {
		m := "Message-ID: <" + domain + "@x>\r\nFrom: Shop <a@" + domain + ">\r\nSubject: " + subject + "\r\n\r\n" + text + "\r\n"
		if sign {
			m = dns.Sign(m, domain)
		}
		s.Add(t, "INBOX", "Received: from out.example by mx.provider.example; "+time.Now().Add(-time.Hour).Format(time.RFC1123Z)+"\r\n"+m)
	}
	for i := range 8 {
		add(fmt.Sprintf("d%d.example", i), "Hallo", "Gruß", true)
	}
	add("shop.example", "Rechnung 1", "x", true)
	add("fake.example", "Rechnung 2", "zahlbar", false)
	add("text.example", "Hallo", "zahlbar", true)
	add("large.example", "Rechnung 3", strings.Repeat(strings.Repeat("x", 70)+"\r\n", maxCheckSize/72+100), true)
	file := filepath.Join(t.TempDir(), sendercheck.FileName)
	plan := func() string {
		t.Helper()
		p, err := PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: goConnect(t, s), Rules: rs,
			Judge: judgeAt("imap.example.org", sendercheck.Open(file), dns.Lookup)})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, src := range p.Sources {
			for _, it := range src.Items {
				out = append(out, *it.MessageID+" "+it.RuleID)
			}
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	const want = "<fake.example@x> unsigned, <shop.example@x> genuine"
	if got := plan(); got != want {
		t.Errorf("first: %s", got)
	}
	asked := dns.Asked()
	if !slices.Contains(asked, "text.example") || slices.Contains(asked, "large.example") || len(asked) != 10 {
		t.Errorf("asked: %v", asked)
	}
	if got := plan(); got != want {
		t.Errorf("second: %s", got)
	}
	if asked := dns.Asked(); len(asked) > 0 {
		t.Errorf("asked again: %v", asked)
	}
	for _, m := range s.Mails(t, "INBOX") {
		if len(m.Flags) > 0 {
			t.Fatalf("flags changed: %v", m.Flags)
		}
	}
}

// Without a backup, sorting learns from the newest mails on the server where an unknown provider puts its note. From then on the note
// decides, the own check is not asked any more.
func TestPlanLearnsNotes(t *testing.T) {
	rs := compile(t, `{ "rules": [{ "id": "genuine", "folder": "bestellungen", "when": { "subject": "Rechnung", "origin": "confirmed" } }] }`)
	s, dns := imaptest.Start(t, imaptest.Options{}), sendertest.New()
	add := func(n int, domain, subject, result string) {
		m := fmt.Sprintf("Message-ID: <%d@x>\r\nFrom: Shop <a@%s>\r\nSubject: %s\r\n\r\nText\r\n", n, domain, subject)
		if result == "pass" {
			m = dns.Sign(m, domain)
		}
		s.Add(t, "INBOX", "Received: from out.example (out.example [198.51.100.7]) by mx.provider.example; "+time.Now().Add(-time.Hour).Format(time.RFC1123Z)+
			"\r\nAuthentication-Results: mx.provider.example; dkim="+result+" header.d="+domain+"\r\n"+m)
	}
	for i := range 24 {
		add(i, fmt.Sprintf("d%d.example", i%12), "Hallo", "pass")
	}
	add(100, "d0.example", "Rechnung 1", "pass")
	add(101, "fake.example", "Rechnung 2", "none")
	places, data := filepath.Join(t.TempDir(), search.PlacesFile), t.TempDir() // data: no backup in it
	kept := sendercheck.Open(filepath.Join(t.TempDir(), sendercheck.FileName))
	plan := func() string {
		t.Helper()
		judge := search.New(search.Options{DataDir: func() (string, error) { return data, nil }, SenderChecks: kept, KeyLookup: dns.Lookup, SenderNotes: search.OpenPlaces(places),
			Hosts: func() (map[string]string, error) { return map[string]string{"k": "imap.provider.example"}, nil }}).Judge("k")
		p, err := PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: goConnect(t, s), Rules: rs, Judge: judge})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, src := range p.Sources {
			for _, it := range src.Items {
				out = append(out, *it.MessageID)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := plan(); got != "<100@x>" {
		t.Errorf("first: %s", got)
	}
	if l, err := search.OpenPlaces(places).Get("k"); err != nil || l.State != search.NotesLearned {
		t.Fatalf("%+v, %v", l, err)
	}
	dns.Asked()
	add(102, "new.example", "Rechnung 3", "pass")
	if got := plan(); got != "<100@x> <102@x>" {
		t.Errorf("second: %s", got)
	}
	if asked := dns.Asked(); len(asked) > 0 {
		t.Errorf("asked the DNS though there is a note: %v", asked)
	}
	for _, m := range s.Mails(t, "INBOX") {
		if len(m.Flags) > 0 {
			t.Fatalf("flags changed: %v", m.Flags)
		}
	}
}

func pathOf(t *testing.T, rs []*rules.Rule, id string) string {
	t.Helper()
	for _, r := range rs {
		if r.ID == id {
			return strings.Join(r.Path, "/")
		}
	}
	t.Fatal(id)
	return ""
}
