package sorter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

const (
	noteGood = "dkim=pass header.d=%s"
	noteNone = "dkim=none; spf=pass smtp.mailfrom=x@out.example"
	noteBad  = "dkim=fail header.d=%s; spf=fail smtp.mailfrom=x@out.example"
)

// spamServer: a mailbox whose provider has put genuine mails and others among the spam. The owner is info@toepferei.example.
func spamServer(t *testing.T) (*imaptest.Server, func(folder, id, from, subject, note, body string, flags ...imap.Flag)) {
	t.Helper()
	s := imaptest.Start(t, imaptest.Options{})
	for _, f := range []string{"Spam", "Papierkorb", "5 Lesen"} {
		s.Create(t, f)
	}
	return s, func(folder, id, from, subject, note, body string, flags ...imap.Flag) {
		t.Helper()
		domain := from[strings.LastIndexByte(from, '@')+1 : len(from)-1]
		if strings.Contains(note, "%s") {
			note = fmt.Sprintf(note, domain)
		}
		s.Add(t, folder, "Return-Path: <x@out.example>\r\nReceived: from out.example (out.example [192.0.2.7]) by mx2f44.netcup.net (Postfix) with ESMTPS id A; "+
			time.Now().Format(time.RFC1123Z)+"\r\nAuthentication-Results: mx2f44; "+note+"\r\nMessage-ID: <"+id+"@x>\r\nDate: "+time.Now().Format(time.RFC1123Z)+
			"\r\nFrom: "+from+"\r\nTo: info@toepferei.example\r\nSubject: "+subject+"\r\n\r\n"+body+"\r\n", flags...)
	}
}

func spamRules(t *testing.T) []*rules.Rule {
	return compile(t, `{ "rules": [
		{ "id": "invoice", "folder": "spamPhishing", "when": { "subject": "Mahnung" } },
		{ "id": "heir", "folder": "spamPhishing", "when": { "body": "erbschaft" } },
		{ "id": "news", "folder": "lesen", "when": { "subject": "Rundbrief" } }
	] }`)
}

// Out of spam and trash comes only what is genuine for certain, all others are an offer that says why. Nothing moves without the owner's pick.
func TestRescue(t *testing.T) {
	s, add := spamServer(t)
	add("Spam", "genuine", "Anna <anna@verein.example>", "Treffen", noteGood, "Hallo")
	add("Spam", "news", "Verein <post@verein.example>", "Rundbrief Mai", noteGood, "Hallo")
	add("Spam", "invoice", "Verein <post@verein.example>", "Letzte Mahnung", noteGood, "Hallo")
	add("Spam", "heir", "Verein <post@verein.example>", "Hallo", noteGood, "Ihre Erbschaft wartet")
	add("Spam", "forged", "Anna <anna@verein.example>", "Rechnung", noteBad, "Hallo")
	add("Spam", "unsigned", "Anna <anna@verein.example>", "Rechnung", noteNone, "Hallo")
	add("Spam", "stranger", "Gewinn <win@gewinn.example>", "Hallo", noteGood, "Hallo")
	add("Spam", "me", "Ich <info@toepferei.example>", "Dein Konto", noteNone, "Hallo")
	add("Spam", "colleague", "Chef <chef@toepferei.example>", "Bitte überweisen", noteNone, "Hallo") // forges the owner's domain
	add("Spam", "nas", "NAS <root@nas.lan>", "Festplatte voll", noteNone, "Hallo")
	add("Spam", "star", "Anna <anna@verein.example>", "Stern", noteGood, "Hallo", imap.FlagFlagged)
	add("Spam", "sorted", "Anna <anna@verein.example>", "Von Mail-Tools", noteGood, "Hallo") // a run put it there
	add("Papierkorb", "unread", "Anna <anna@verein.example>", "Ungelesen", noteGood, "Hallo")
	add("Papierkorb", "seen", "Anna <anna@verein.example>", "Gelesen", noteGood, "Hallo", imap.FlagSeen)
	add("Papierkorb", "old", "Gewinn <win@gewinn.example>", "Alt", noteGood, "Hallo")
	add("5 Lesen", "filed", "Anna <anna@verein.example>", "Rundbrief April", noteGood, "Hallo")
	add("INBOX", "new", "Anna <anna@verein.example>", "Rundbrief Juni", noteGood, "Hallo")

	senders := search.Knowing("Anna <anna@verein.example>", "Chef <chef@toepferei.example>").As("info@toepferei.example")
	plan := func(offer bool) *Plan {
		t.Helper()
		p, err := PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: goConnect(t, s), Rules: spamRules(t), Senders: senders,
			Folders: []string{"Spam", "Papierkorb", "5 Lesen", "INBOX"}, Offer: offer, Judge: judgeAt("mx2f44.netcup.net", nil, nil),
			Origins: map[string]Origin{"<sorted@x>": {First: "INBOX", Last: "Spam"}}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan(true)
	var got []string
	for _, src := range p.Sources {
		for _, it := range src.Items {
			line := fmt.Sprintf("%s %s %s %s", strings.Trim(*it.MessageID, "<>"), it.RuleID, it.Dest, it.Why+it.WhyRule)
			if it.Offered {
				line += " offered"
			}
			got = append(got, strings.TrimSpace(line))
		}
	}
	slices.Sort(got)
	want := []string{
		"colleague@x kein-spam INBOX unconfirmed offered",
		"forged@x kein-spam INBOX failed offered",
		"genuine@x kein-spam INBOX genuine",
		"heir@x kein-spam INBOX ruleheir offered",
		"invoice@x kein-spam INBOX ruleinvoice offered",
		"me@x kein-spam INBOX own offered",
		"nas@x kein-spam INBOX network offered",
		"new@x news 5 Lesen",
		"news@x news 5 Lesen genuine",
		"old@x kein-spam INBOX unknown offered",
		"seen@x kein-spam INBOX read offered",
		"sorted@x zurueck-ohne-regel INBOX",
		"stranger@x kein-spam INBOX unknown offered",
		"unread@x kein-spam INBOX genuine",
		"unsigned@x kein-spam INBOX unconfirmed offered",
	}
	if !slices.Equal(got, want) {
		t.Errorf("plan:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p.Moved != 5 || p.Offered != 10 || len(p.Starred) != 1 {
		t.Errorf("moved %d, offered %d, starred %d", p.Moved, p.Offered, len(p.Starred))
	}

	state := t.TempDir()
	r, err := Apply(context.Background(), p.Without(nil, nil), goConnect(t, s), state, "2026-12-28T08:00:00.000Z")
	if err != nil || r.Moved != 5 || s.Count(t, "Spam") != 9 || s.Count(t, "Papierkorb") != 2 {
		t.Fatalf("applied: %+v %v, spam %d, trash %d", r, err, s.Count(t, "Spam"), s.Count(t, "Papierkorb"))
	}
	// What the owner let out stays out, whatever a rule says
	o, err := ReadOrigins(state, "k")
	if err != nil || !o["<genuine@x>"].ByHand || o["<news@x>"].ByHand {
		t.Errorf("origins: %+v %v", o, err)
	}
	if _, err := UndoRun(context.Background(), goConnect(t, s), state, "k", r.RunID, nil); err != nil || s.Count(t, "Spam") != 12 || s.Count(t, "Papierkorb") != 3 {
		t.Errorf("undone: %v, spam %d, trash %d", err, s.Count(t, "Spam"), s.Count(t, "Papierkorb"))
	}
	// A pick moves an offer too
	n := 0
	for _, src := range p.Sources {
		for _, it := range src.Items {
			if *it.MessageID == "<nas@x>" {
				if q := p.Without(nil, map[int]bool{n: true}); q.Moved != 6 || q.Offered != 0 {
					t.Errorf("picked: %d", q.Moved)
				}
			}
			n++
		}
	}
	// Nobody is known without a backup: everything stays
	senders = nil
	if p := plan(true); p.Moved != 2 { // the one in the inbox and the one a run put into spam
		t.Errorf("without a backup: %d", p.Moved)
	}
}

// The look at new spam reads each mail once and names only what may be genuine.
func TestLookThroughSpam(t *testing.T) {
	s, add := spamServer(t)
	add("Spam", "genuine", "Anna <anna@verein.example>", "Treffen", noteGood, "Hallo")
	add("Spam", "news", "Verein <post@verein.example>", "Rundbrief Mai", noteGood, "Hallo")
	add("Spam", "invoice", "Verein <post@verein.example>", "Letzte Mahnung", noteGood, "Hallo")
	add("Spam", "colleague", "Chef <chef@toepferei.example>", "Bitte überweisen", noteNone, "Hallo")
	add("Papierkorb", "trash", "Anna <anna@verein.example>", "Treffen", noteGood, "Hallo")
	marks := map[string]SpamMark{}
	look := func() string {
		t.Helper()
		list, err := LookThroughSpam(context.Background(), PlanOptions{Account: "k", Client: goConnect(t, s), Rules: spamRules(t), Judge: judgeAt("mx2f44.netcup.net", nil, nil),
			Senders: search.Knowing("Anna <anna@verein.example>", "Chef <chef@toepferei.example>")}, marks)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range list {
			out = append(out, fmt.Sprintf("%s %s %s %s", strings.Trim(*x.MessageID, "<>"), x.Folder, x.Why, x.To))
		}
		return strings.Join(out, ", ")
	}
	if got := look(); got != "genuine@x Spam genuine posteingang, news@x Spam genuine lesen" {
		t.Errorf("first look: %s", got)
	}
	add("Spam", "nas", "NAS <root@nas.lan>", "Festplatte voll", noteNone, "Hallo")
	if got := look(); got != "nas@x Spam network posteingang" {
		t.Errorf("second look: %s", got)
	}
	if got := look(); got != "" || s.Count(t, "Spam") != 5 {
		t.Errorf("third look: %s", got)
	}
}
