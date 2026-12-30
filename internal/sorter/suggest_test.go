package sorter

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules/rulestest"
)

// suggestServer: a club whose rule only suggests, a bank whose notices wait until they are read, and a shop that is sorted as ever.
func suggestServer(t *testing.T) (s *imaptest.Server, state string, plan func() *Plan) {
	t.Helper()
	s, state = imaptest.Start(t, imaptest.Options{}), t.TempDir()
	add := func(id, from string, flags ...imap.Flag) {
		s.Add(t, "INBOX", fmt.Sprintf("Message-ID: <%s@test.example>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: %s\r\nSubject: %s\r\n\r\nHallo\r\n", id, from, id), flags...)
	}
	add("club1", "club@verein.example")
	add("club2", "club@verein.example", imap.FlagSeen)
	add("star", "club@verein.example", imap.FlagFlagged)
	add("bank", "bank@geld.example")
	add("shop", "shop@laden.example")
	rs := compile(t, `{ "rules": [
		{ "id": "club", "folder": "lesen", "suggest": true, "when": { "from": "club@" } },
		{ "id": "unread", "folder": "posteingang", "when": { "from": "bank@", "read": false } },
		{ "id": "bank", "folder": "geld", "when": { "from": "bank@" } },
		{ "id": "shop", "folder": "bestellungen", "when": { "from": "shop@" } }
	] }`)
	return s, state, func() *Plan {
		t.Helper()
		origins, err := ReadOrigins(state, beispielKonto)
		if err != nil {
			t.Fatal(err)
		}
		p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: rs, Origins: origins})
		if err != nil {
			t.Fatal(err)
		}
		if err := RecordSuggestions(state, p, Conf{}); err != nil {
			t.Fatal(err)
		}
		return p
	}
}

// open: the mails to go through, by the names in their IDs.
func open(t *testing.T, state string) string {
	t.Helper()
	all, err := Suggestions(state, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range all[beispielKonto] {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(x.MessageID, "<"), "@test.example>")+" "+x.Key)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func mid(names ...string) []string {
	for i, n := range names {
		names[i] = "<" + n + "@test.example>"
	}
	return names
}

// A rule that only suggests never moves a mail, read or not. The owner's click marks it as read and moves it, and undoing that brings
// it back as it was.
func TestSuggestedMailsWaitForTheOwner(t *testing.T) {
	s, state, plan := suggestServer(t)
	p := plan()
	if got := planned(p); len(got) != 1 || !strings.Contains(got[0], "shop") || len(p.Suggest) != 2 || len(p.Waiting) != 1 || len(p.Unmatched) != 0 {
		t.Fatalf("plan: %q, suggested %d, waiting %d, without a rule %d", got, len(p.Suggest), len(p.Waiting), len(p.Unmatched))
	}
	if got := open(t, state); got != "bank geld, club1 lesen, club2 lesen" {
		t.Fatalf("to go through: %s", got)
	}

	c := goConnect(t, s)
	r, err := MoveSuggested(t.Context(), c, state, beispielKonto, Conf{}, mid("club1", "club2", "bank", "nobody"), rulestest.Folders)
	if err != nil || len(r.Moved) != 3 || r.Gone != 1 || len(r.Dests) != 2 || len(r.Created) != 2 {
		t.Fatalf("moved: %+v %v", r, err)
	}
	for _, dest := range r.Dests {
		for _, m := range s.Mails(t, dest) {
			if !slices.Contains(m.Flags, imap.FlagSeen) {
				t.Errorf("unread in %s: %s", dest, m.Raw)
			}
		}
	}
	if n := s.Count(t, "INBOX"); n != 2 || open(t, state) != "" {
		t.Errorf("afterwards: %d in the inbox, to go through %q", n, open(t, state))
	}

	if u, err := UndoRun(t.Context(), c, state, beispielKonto, r.RunID, nil); err != nil || u.Restored != 3 {
		t.Fatalf("undo: %+v %v", u, err)
	}
	unread := 0
	for _, m := range s.Mails(t, "INBOX") {
		if !slices.Contains(m.Flags, imap.FlagSeen) {
			unread++
		}
	}
	if unread != 4 { // club1, star, bank and shop
		t.Errorf("unread after the undo: %d", unread)
	}
	if got := open(t, state); got != "bank geld, club1 lesen, club2 lesen" {
		t.Errorf("to go through after the undo: %s", got)
	}
	plan()
	if got := open(t, state); got != "bank geld, club1 lesen, club2 lesen" {
		t.Errorf("after the next run: %s", got)
	}
}

// What the owner wants to keep in the inbox is not suggested again, and no run moves it, until the owner takes that back.
func TestSuggestedMailsKept(t *testing.T) {
	_, state, plan := suggestServer(t)
	plan()
	if err := KeepSuggested(state, beispielKonto, mid("club1", "bank"), true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if p := plan(); len(p.Kept) != 2 || open(t, state) != "club2 lesen" {
			t.Errorf("kept %d, to go through: %s", len(p.Kept), open(t, state))
		}
	}
	if err := KeepSuggested(state, beispielKonto, mid("club1"), false); err != nil {
		t.Fatal(err)
	}
	if got := open(t, state); got != "club1 lesen, club2 lesen" {
		t.Errorf("taken back: %s", got)
	}
}

// Starred since the last run, a mail stays; one that is gone is counted. Neither is suggested any more.
func TestSuggestedMailsChanged(t *testing.T) {
	s, state, plan := suggestServer(t)
	plan()
	c := goConnect(t, s)
	found, err := c.FindIDs(t.Context(), "INBOX", mid("club1", "bank"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Select(t.Context(), "INBOX", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(t.Context(), false, func(cl *imapclient.Client) error {
		return cl.Store(uidSetOf(found["<club1@test.example>"]), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close()
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateFolder(t.Context(), "Anderswo", "/"); err != nil {
		t.Fatal(err)
	}
	if err := c.Move(t.Context(), "INBOX", found["<bank@test.example>"], "Anderswo"); err != nil {
		t.Fatal(err)
	}
	r, err := MoveSuggested(t.Context(), c, state, beispielKonto, Conf{}, mid("club1", "club2", "bank"), rulestest.Folders)
	if err != nil || len(r.Moved) != 1 || r.Gone != 1 || r.Starred != 1 || open(t, state) != "" {
		t.Errorf("%+v %v, to go through: %s", r, err, open(t, state))
	}
}

// Without its list nobody knows what the owner wants to keep, so nothing is sorted.
func TestSuggestionsUnreadable(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, suggestFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOrigins(state, beispielKonto); err != ErrSuggestions {
		t.Errorf("origins: %v", err)
	}
	if err := KeepSuggested(state, beispielKonto, mid("a"), true); err != ErrSuggestions {
		t.Errorf("keep: %v", err)
	}
}
