package search

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/rules"
)

// What an agent may see: its account, without spam and trash, whatever it asks for.
func TestScope(t *testing.T) {
	fx := newFixture(t)
	fx.run(IndexOptions{})
	a, b, none := NewScope([]string{kontoA}), NewScope([]string{kontoB}), NewScope(nil)

	forbidden := func(what string, h ScopedHit) {
		if h.Account != kontoA || h.Spam || h.Trash || IsSpamFolder(h.Folder) || IsTrashFolder(h.Folder) {
			t.Errorf("%s: %s/%s %q", what, h.Account, h.Folder, h.Subject)
		}
	}
	for what, p := range map[string]Params{
		"everything":             {},
		"spam wanted":            {Q: "Rechnung", ExcludeSpam: "0", ExcludeTrash: "0"},
		"a folder of the other":  {Folders: []string{kontoB + ":INBOX", kontoA + ":INBOX"}},
		"the spam folder":        {Folders: []string{kontoA + ":Spam/Phishing & Betrug", "*:spam"}, ExcludeSpam: "0"},
		"fuzzy":                  {Q: "Zebar", Fuzzy: "1", ExcludeSpam: "0", ExcludeTrash: "0"},
		"only in spam":           {Q: "Zebrastreifen"},
		"its and another":        {Accounts: []string{kontoA, kontoB}, ExcludeSpam: "0"},
		"a name with a wildcard": {Accounts: []string{kontoA, "*"}},
	} {
		res, err := fx.s.ScopedSearch(a, p)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		for _, h := range res.Hits {
			forbidden(what, h)
		}
	}
	if res, _ := fx.s.ScopedSearch(a, Params{Q: "Rechnung"}); res.Total != 1 || len(res.Hits) != 1 {
		t.Errorf("one bill, the others are spam, trash and another account: %+v", res)
	}
	for what, c := range map[string]Scope{"no account": none, "only another": b} {
		if res, err := fx.s.ScopedSearch(c, Params{Accounts: []string{kontoA}}); err == nil {
			t.Errorf("%s: %+v", what, res)
		}
	}
	if res, err := fx.s.ScopedSearch(none, Params{}); err == nil {
		t.Errorf("an empty scope finds %d mails", res.Total)
	}

	folders, err := fx.s.ScopedFolders(a)
	if err != nil || len(folders) != 2 {
		t.Errorf("folders: %+v %v", folders, err)
	}

	all := func(*rules.Message) bool { return true }
	mails, err := fx.s.ScopedMailsMatching(context.Background(), a, "", all, 0)
	if err != nil || len(mails) != 4 {
		t.Errorf("mails for a rule: %d %v", len(mails), err)
	}
	if mails, _ = fx.s.ScopedMailsMatching(context.Background(), a, kontoB, all, 0); len(mails) != 0 {
		t.Errorf("mails of another account: %d", len(mails))
	}
}

// Several searches at once: a mail has to fit one of them, each with its own phrases, exclusions and similar words.
func TestAnyOf(t *testing.T) {
	fx := newFixture(t)
	fx.run(IndexOptions{})
	c := NewScope([]string{kontoA, kontoB})
	find := func(q ...string) (int, string) {
		t.Helper()
		res, err := fx.s.ScopedSearch(c, Params{AnyOf: q})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		out := []string{}
		for _, h := range res.Hits {
			out = append(out, h.Subject)
		}
		return res.Total, strings.Join(out, "|")
	}
	if n, l := find("Projektplan Alpha", "Zebra"); n != 3 || !strings.Contains(l, "Projektplan Alpha") || !strings.Contains(l, "Zebra Fütterung heute") || !strings.Contains(l, "Wochenrückblick") {
		t.Errorf("one of two: %d %s", n, l)
	}
	if n, l := find(`"Alpha Projektplan"`, "Zebra -Fütterung"); n != 1 || !strings.HasPrefix(l, "Wochenrückblick") {
		t.Errorf("phrase and exclusion stay with their search: %d %s", n, l)
	}
	one, first := find("Zebra")
	if n, l := find("Zebra", "zebra", "!!"); n != one || l != first {
		t.Errorf("twice the same, and one without words: %d %s", n, l)
	}
	if _, l := find("Projektplam", "Wochenrückblik"); !strings.Contains(l, "Projektplan Alpha") || !strings.Contains(l, "Wochenrückblick") {
		t.Errorf("similar words of each: %s", l)
	}
	if n, _ := find("!!"); n != len(fx.scopedAll(t, c)) {
		t.Errorf("nothing to find lists the newest: %d", n)
	}
}

func (fx *fixture) scopedAll(t *testing.T, c Scope) []ScopedHit {
	t.Helper()
	res, err := fx.s.ScopedSearch(c, Params{})
	if err != nil {
		t.Fatal(err)
	}
	return res.Hits
}

func TestScopedMessage(t *testing.T) {
	fx := newFixture(t)
	fx.run(IndexOptions{})
	a := NewScope([]string{kontoA})
	res, err := fx.s.ScopedSearch(a, Params{Q: "Projektplan"})
	if err != nil || len(res.Hits) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	ref := res.Hits[0].Ref
	m, err := fx.s.ScopedMessage(a, ref)
	if err != nil || m.Headers.Subject != "Projektplan Alpha" {
		t.Fatalf("%+v %v", m, err)
	}

	// The ids of what it may not see, made up as well as possible: number and mark are right
	d := fx.s.bereit()
	ids, err := idsOf(d, `SELECT id FROM docs`)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := fx.s.refs(ids)
	if err != nil {
		t.Fatal(err)
	}
	allowed := 0
	for id, r := range refs {
		m, err := fx.s.ScopedMessage(a, r)
		if err == nil {
			allowed++
			if m.Account != kontoA || IsSpamFolder(m.Folder) || IsTrashFolder(m.Folder) {
				t.Errorf("reads %s/%s", m.Account, m.Folder)
			}
		} else if !errors.Is(err, errOutside) {
			t.Errorf("%d: %v", id, err)
		}
	}
	if allowed != 4 {
		t.Errorf("reads %d mails instead of 4", allowed)
	}
	number, mark, _ := strings.Cut(ref, "-")
	for _, wrong := range []string{number, number + "-", number + "-000000000000", "-" + mark, "9999-" + mark, "", "../" + ref, "1 OR 1=1-" + mark} {
		if _, err := fx.s.ScopedMessage(a, wrong); err != errOutside {
			t.Errorf("%q: %v", wrong, err)
		}
	}

	// A rebuilt index hands out the numbers anew: an old id leads to its mail or to none, never to another
	os.RemoveAll(filepath.Dir(fx.files["muenchen"]))
	before := map[string]string{}
	for id, r := range refs {
		before[r] = subjectOf(t, d, id)
	}
	fx.s.closeDB()
	if err := RemoveDBFiles(fx.dbFile); err != nil {
		t.Fatal(err)
	}
	fx.run(IndexOptions{})
	fx.s.Reopen()
	for r, subject := range before {
		if m, err := fx.s.ScopedMessage(a, r); err == nil && m.Headers.Subject != subject {
			t.Errorf("the id of %q now leads to %q", subject, m.Headers.Subject)
		}
	}
}

func subjectOf(t *testing.T, d *dbConn, id int64) (s string) {
	t.Helper()
	if err := d.QueryRowContext(context.Background(), `SELECT subject FROM docs WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}
