package sorter

import (
	"reflect"
	"slices"
	"testing"

	"mail-tools/internal/rules"
)

// switchOff: the rules with those that sort into these folders switched off, as if their group was.
func switchOff(rs []*rules.Rule, group string, folders ...string) []*rules.Rule {
	out := slices.Clone(rs)
	for i, r := range out {
		if slices.Contains(folders, r.Folder) {
			c := *r
			c.Group, c.Off = group, true
			out[i] = &c
		}
	}
	return out
}

// A group that is off keeps exactly its mails in the inbox, those its content rules match too. Nothing else changes, and no
// mail slides to a later rule.
func TestGroupOffInbox(t *testing.T) {
	s, _ := resortServer(t)
	mail := func(id, from, subject, head, body string) {
		s.Add(t, "INBOX", "Message-ID: <"+id+"@test.example>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: "+from+"\r\nTo: info@toepferei-holt.example\r\nSubject: "+subject+"\r\n"+head+"\r\n"+body+"\r\n")
	}
	const news = "List-Unsubscribe: <https://muster.example/u>\r\n"
	mail("bon", "REWE eBon <ebon@rewe.de>", "Dein REWE eBon", "", "Hallo")
	mail("rundbrief", "Verein <news@verein.example>", "Rundbrief Juli", news, "Hallo")
	mail("casino", "Casino Royal <bonus@casino-royal.example>", "Nur heute: 200 Freispiele", news, "Hallo") // also a newsletter
	mail("anzeige", "Gartenfreund <x@kxq.example>", "Der alte Reiniger", "", "Diese E-Mail ist eine Werbeanzeige.")
	mail("oma", "Oma <oma@example.org>", "Wie geht es dir?", "", "Bis Sonntag")
	plan := func(limit int, rs []*rules.Rule) *Plan {
		t.Helper()
		p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: limit, Client: goConnect(t, s), Rules: rs})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	all := repoRules(t)
	on, off := plan(100, all), plan(100, switchOff(all, "Spam", "spamWerbung", "spamGesund", "spamPhishing"))
	if on.Moved != 4 || len(on.Off) != 0 || off.Moved != 2 || len(off.Off) != 2 {
		t.Fatalf("on: %q, off: %q, stay %+v", planned(on), planned(off), off.Off)
	}
	for _, line := range planned(off) {
		if !slices.Contains(planned(on), line) {
			t.Errorf("new with the group off: %s", line)
		}
	}
	if len(off.Unmatched) != len(on.Unmatched) || off.BodyChecked != on.BodyChecked {
		t.Errorf("other numbers changed: %d/%d unmatched, %d/%d read", len(on.Unmatched), len(off.Unmatched), on.BodyChecked, off.BodyChecked)
	}
	for _, m := range off.Off {
		if m.Group != "Spam" || on.Summary.Get(m.RuleID) != 1 {
			t.Errorf("stays: %+v", m)
		}
	}
	if n := off.OffByGroup(); n.Get("Spam") != 2 || len(n.Keys()) != 1 {
		t.Errorf("by group: %+v", n)
	}
	// Mails that stay do not use up the limit
	if p := plan(2, switchOff(all, "Spam", "spamWerbung", "spamGesund", "spamPhishing")); p.Moved != 2 || len(p.Off) == 0 {
		t.Errorf("limit: %q, stay %d", planned(p), len(p.Off))
	}
}

// Sorting a folder again takes back nothing of a group that is off, whether a run or the owner filed it there.
func TestGroupOffStaysSorted(t *testing.T) {
	s, state := resortServer(t)
	origins, err := ReadOrigins(state, beispielKonto)
	if err != nil {
		t.Fatal(err)
	}
	plan := func(rs []*rules.Rule) *Plan {
		t.Helper()
		p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: rs, Folders: []string{"5 Lesen"}, Origins: origins})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := plan(repoRules(t)); !reflect.DeepEqual(planned(p), []string{"<spam@test.example> 5 Lesen -> Spam/Werbung & Gewinnspiele"}) {
		t.Fatalf("all on: %q", planned(p))
	}
	if p := plan(switchOff(repoRules(t), "Aus", "lesen", "spamWerbung")); p.Moved != 0 || len(p.Off) != 3 {
		t.Errorf("off: %q, stay %d", planned(p), len(p.Off))
	}
}
