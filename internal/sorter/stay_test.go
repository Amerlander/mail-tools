package sorter

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mail-tools/internal/rules"
)

// inboxRule is an own rule that leaves the mails of a sender in the inbox.
func inboxRule(t *testing.T, from string) *rules.Rule {
	t.Helper()
	r, err := rules.OwnRule{Folder: rules.InboxKey, Conditions: []rules.Condition{{Field: "from", Value: from}}}.Compile("eigene:"+from, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// An own rule for the inbox comes before the built-in rules and the spam protection, and does not use up the limit.
func TestOwnRuleKeepsInInbox(t *testing.T) {
	s, state := resortServer(t)
	mail := func(id, from, subject, head string) {
		s.Add(t, "INBOX", "Message-ID: <"+id+"@test.example>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: "+from+"\r\nTo: info@toepferei-holt.example\r\nSubject: "+subject+"\r\n"+head+"\r\nHallo\r\n")
	}
	mail("bon", "REWE eBon <ebon@rewe.de>", "Dein REWE eBon", "")
	mail("anmeldung", "Google <no-reply@accounts.google.com>", "Neue Anmeldung", "")
	mail("muster", "Ratgeber Haushalt <support@muster-haus.example>", "Was viele nicht wissen",
		"List-Unsubscribe: <https://muster.example/u>\r\nX-Spamd-Result: default: False [11.41 / 15.00]; DMARC_NA(0.00)[]\r\n")
	plan := func(limit int, own ...*rules.Rule) *Plan {
		t.Helper()
		p, err := PlanAccount(context.Background(), PlanOptions{Account: beispielKonto, Limit: limit, Client: goConnect(t, s), Rules: append(own, repoRules(t)...)})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := plan(100); p.Moved != 3 || len(p.Stay) != 0 {
		t.Fatalf("without own rules: %q", planned(p))
	}
	own := []*rules.Rule{inboxRule(t, "accounts.google.com"), inboxRule(t, "muster-haus.example")}
	p := plan(1, own...)
	if p.Moved != 1 || len(p.Unmatched) != 0 || len(p.Stay) != 2 || p.Stay[0].RuleID != own[0].ID || p.Stay[1].RuleID != own[1].ID {
		t.Fatalf("with own rules: %q, stay %+v", planned(p), p.Stay)
	}
	if r, err := Apply(context.Background(), p, goConnect(t, s), state, NewRunID()); err != nil || r.Moved != 1 || s.Count(t, "INBOX") != 2 {
		t.Errorf("apply: %+v %v, INBOX %d", r, err, s.Count(t, "INBOX"))
	}
}

// Re-sorting: what a run moved goes back to the inbox, which is no sorting; what the log does not know stays.
func TestOwnRuleBackToInbox(t *testing.T) {
	s, state := resortServer(t)
	ctx := context.Background()
	google, max := inboxRule(t, "accounts.google.com"), inboxRule(t, "max.muster")
	plan := func(folders ...string) *Plan {
		t.Helper()
		origins, err := ReadOrigins(state, beispielKonto)
		if err != nil {
			t.Fatal(err)
		}
		p, err := PlanAccount(ctx, PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s),
			Rules: append([]*rules.Rule{google, max}, repoRules(t)...), Folders: folders, Origins: origins})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan(konten)
	want := []string{"<google@test.example> " + konten + " -> INBOX", "<person@test.example> " + konten + " -> INBOX"}
	if got := planned(p); !reflect.DeepEqual(got, want) || p.Summary.Get(google.ID) != 1 || p.Summary.Get(BackRule) != 1 {
		t.Fatalf("plan: %q", got)
	}
	if len(p.Stay) != 1 || p.Stay[0].RuleID != max.ID {
		t.Errorf("filed in the mail program: %+v", p.Stay)
	}
	if r, err := Apply(ctx, p, goConnect(t, s), state, NewRunID()); err != nil || r.Moved != 2 || s.Count(t, "INBOX") != 2 {
		t.Fatalf("apply: %+v %v", r, err)
	}
	if p := plan(); p.Moved != 0 || len(p.Stay) != 1 {
		t.Errorf("next run: %q, stay %+v", planned(p), p.Stay)
	}
	if runs, err := MovedSince(state, time.Now().Add(-time.Hour)); err != nil || len(runs) != 0 {
		t.Errorf("counted as sorted: %+v %v", runs, err)
	}
}
