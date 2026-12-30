package sorter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// sentClient: a mailbox with a folder of sent mails.
type sentClient struct {
	*headClient
	sentTo string
	read   int // how often the sent mails were read
}

func (c *sentClient) ListFolders(ctx context.Context) ([]FolderInfo, error) {
	list, err := c.headClient.ListFolders(ctx)
	return append(list, FolderInfo{Path: "Gesendet", Delimiter: "/", SpecialUse: `\Sent`}), err
}

func (c *sentClient) ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error) {
	if mailbox == "Gesendet" {
		c.read++
		return []Mail{{UID: 1, To: c.sentTo}}, nil
	}
	return c.headClient.ReadMessages(ctx, mailbox, since)
}

// A spam rule passes over the mails of a sender the owner knows, unless the check failed; the plan says so. An own rule does not.
func TestPlanSpares(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "own", "folder": "spamWerbung", "when": { "subject": "Wette" } },
		{ "id": "brand", "folder": "spamPhishing", "when": { "from": "/^[^<]*DHL/" } },
		{ "id": "text", "folder": "spamPhishing", "when": { "body": "erbschaft" } }
	] }`)
	rs[0].Own = true
	const bad, none, good = "dkim=none; spf=fail smtp.mailfrom=a@shop.example", "dkim=none; spf=pass smtp.mailfrom=a@shop.example", "dkim=pass header.d=shop.example"
	client := func(sentTo string) *sentClient {
		return &sentClient{headClient: &headClient{fakeClient: &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
			{uid: 1, from: "DHL Paketshop <a@shop.example>", subject: "Paket"},
			{uid: 2, from: "DHL Paketshop <a@shop.example>", subject: "Paket"},
			{uid: 3, from: "DHL Paketshop <a@shop.example>", subject: "Wette"},
			{uid: 4, from: "Notariat <a@shop.example>", subject: "Hallo", body: "Erbschaft"},
			{uid: 5, from: "Notariat <a@shop.example>", subject: "Hallo", body: "Erbschaft"},
			{uid: 6, from: "Laden <a@shop.example>", subject: "Hallo", body: "Gruß"},
		}}}}, results: map[uint32]string{1: good, 2: bad, 3: good, 4: none, 5: bad, 6: good}}, sentTo: sentTo}
	}
	plan := func(c *sentClient, x *search.Senders) string {
		t.Helper()
		p, err := PlanAccount(context.Background(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Senders: x, Judge: judgeAt("mx2f44.netcup.net", nil, nil)})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range p.Sources[0].Items {
			out = append(out, fmt.Sprint(it.UID, " ", it.RuleID))
		}
		for _, m := range p.Spared {
			out = append(out, fmt.Sprint(m.UID, " stays, not ", m.RuleID))
		}
		slices.Sort(out)
		return strings.Join(out, ", ") + fmt.Sprintf("; without a rule %v", unmatched(p))
	}
	const all, spared = "1 brand, 2 brand, 3 own, 4 text, 5 text; without a rule [6]", "1 stays, not brand, 2 brand, 3 own, 4 stays, not text, 5 text; without a rule [6]"
	if got := plan(client("x@other.example"), search.Knowing("x <x@else.example>")); got != all {
		t.Errorf("stranger: %s", got)
	}
	if got := plan(client(""), nil); got != all {
		t.Errorf("nobody can tell: %s", got)
	}
	c := client("")
	if got := plan(c, search.Knowing("Laden <a@shop.example>")); got != spared {
		t.Errorf("known: %s", got)
	}
	// The whole header only where it matters: not for the own rule. Those of the content rules come with the text. No need to look into the sent mails
	if slices.Sort(c.heads); !slices.Equal(c.heads, []uint32{1, 2}) || c.read != 0 {
		t.Errorf("headers read: %v, sent mails read %d times", c.heads, c.read)
	}
	// Written to since the last backup
	c = client("Laden <a@shop.example>")
	if got := plan(c, search.Knowing()); got != spared || c.read != 1 {
		t.Errorf("written to just now: %s, sent mails read %d times", got, c.read)
	}
}

// While the group for spam is off, it keeps back only what it would move if it were on. A mail of somebody the owner knows goes where the next rule sends it,
// or stays for that reason, also if the owner has written to them only just now.
func TestPlanSparesGroupOff(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "brand", "folder": "spamPhishing", "when": { "from": "/^[^<]*DHL/" } },
		{ "id": "bill", "folder": "rechnungen", "when": { "subject": "Rechnung" } },
		{ "id": "text", "folder": "spamPhishing", "when": { "body": "erbschaft" } }
	] }`)
	const good = "dkim=pass header.d=shop.example"
	for _, x := range []struct {
		name, sentTo string
		senders      *search.Senders
	}{{"known", "", search.Knowing("Laden <a@shop.example>")}, {"written to just now", "Laden <a@shop.example>", search.Knowing()}} {
		plan := func(rs []*rules.Rule) *Plan {
			t.Helper()
			c := &sentClient{headClient: &headClient{fakeClient: &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
				{uid: 1, from: "DHL Paketshop <a@shop.example>", subject: "Paket"},
				{uid: 2, from: "DHL Paketshop <a@shop.example>", subject: "Rechnung"},
				{uid: 3, from: "Notariat <a@shop.example>", subject: "Hallo", body: "Erbschaft"},
				{uid: 4, from: "DHL <a@fake.example>", subject: "Rechnung"},
				{uid: 5, from: "Notariat <a@fake.example>", subject: "Hallo", body: "Erbschaft"},
			}}}}, results: map[uint32]string{1: good, 2: good, 3: good}}, sentTo: x.sentTo}
			p, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Senders: x.senders, Judge: judgeAt("mx2f44.netcup.net", nil, nil)})
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		stays := func(list []StayMail) (out []string) {
			for _, m := range list {
				out = append(out, fmt.Sprint(m.UID, " ", m.RuleID, " ", m.Group))
			}
			slices.Sort(out)
			return out
		}
		on, off := plan(rs), plan(switchOff(rs, "Spam", "spamPhishing"))
		if on.Moved != 3 || on.Summary.Get("bill") != 1 {
			t.Errorf("%s, on: %+v", x.name, on.Summary)
		}
		if off.Moved != 1 || off.Sources[0].Items[0].UID != 2 || off.Sources[0].Items[0].RuleID != "bill" {
			t.Errorf("%s, off: %+v", x.name, off.Sources)
		}
		if got := stays(off.Off); !slices.Equal(got, []string{"4 brand Spam", "5 text Spam"}) {
			t.Errorf("%s, kept back by the group: %q", x.name, got)
		}
		if got := stays(off.Spared); !slices.Equal(got, []string{"1 brand ", "3 text "}) || !slices.Equal(got, stays(on.Spared)) {
			t.Errorf("%s, the owner knows the sender: %q", x.name, got)
		}
	}
}

// Sorting the spam folder again takes out what a run put there from somebody the owner knows, and nothing else.
func TestResortSpares(t *testing.T) {
	s, _ := resortServer(t)
	rs := compile(t, `{ "rules": [{ "id": "brand", "folder": "spamPhishing", "when": { "from": "/^[^<]*DHL/" } }] }`)
	folder := pathOf(t, rs, "brand")
	s.Create(t, folder)
	add := func(id, from string) {
		s.Add(t, folder, "Message-ID: <"+id+"@test.example>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: "+from+"\r\nSubject: x\r\n\r\nx\r\n")
	}
	add("known", "DHL Paketshop <a@shop.example>")
	add("stranger", "DHL <a@fake.example>")
	add("by-hand", "DHL Paketshop <a@shop.example>") // no run moved it
	origins := map[string]Origin{}
	for _, id := range []string{"<known@test.example>", "<stranger@test.example>"} {
		origins[id] = Origin{First: "INBOX", Last: folder}
	}
	p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: rs, Folders: []string{folder}, Origins: origins,
		Senders: search.Knowing("Laden <a@shop.example>"), Unconfirmed: rules.Folder{Key: rules.UnconfirmedKey, Path: []string{"Unbestätigt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := planned(p); !slices.Equal(got, []string{"<known@test.example> " + folder + " -> INBOX"}) || len(p.Spared) != 1 {
		t.Errorf("plan: %q, stay %+v", got, p.Spared)
	}
}
