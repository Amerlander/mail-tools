package backup

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/accounts"
)

// Only mails of a chosen time, and for what waits in the default folder the time the account has („Nur Mails ab“), which is none for the other folders.
func TestPlanSince(t *testing.T) {
	e := newResort(t)
	mail := func(folder, id, date string) {
		o := gh(id + "@t")
		o.date = date
		e.lege(t, folder, id, o)
	}
	const old, new = "Tue, 2 Jan 2024 10:11:12 +0100", "Mon, 5 Oct 2026 10:00:00 +0200"
	mail("INBOX", "alt", old)
	mail("INBOX", "neu", new)
	mail("Kunden", "alt2", old)
	mail("Kunden", "neu2", new)
	for _, c := range []struct{ since, standard, want string }{
		{"", "", "INBOX/alt,INBOX/neu,Kunden/alt2,Kunden/neu2"},
		{"2026-10-05", "", "INBOX/neu,Kunden/neu2"},
		{"2026-10-06", "", ""},
		{"", "2026-01-01", "INBOX/neu,Kunden/alt2,Kunden/neu2"},
		{"2023-01-01", "2026-01-01", "INBOX/alt,INBOX/neu,Kunden/alt2,Kunden/neu2"},
	} {
		p := must(PlanAccount(t.Context(), PlanOptions{DataDir: e.dataDir, Account: "konto", Rules: compile(t, testRegeln), Since: c.since, StandardSince: c.standard}))
		if got := strings.Join(rels(p), ","); got != c.want {
			t.Errorf("since %q, %q: %s, want %s", c.since, c.standard, got, c.want)
		}
	}
}

// What is on the server is left out of a plan: that is sorted there. The folders to choose from say what a rule put there.
func TestPlanOnlyHere(t *testing.T) {
	e := newDraftEnv(t, "Kunden", "#Müll")
	e.state = t.TempDir()
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "INBOX", mailOf("b@x"))
	e.srv.Add(t, "Kunden", mailOf("c@x"))
	e.srv.Add(t, "Müll", mailOf("d@x"))
	e.backup("")
	e.deleteOnServer("INBOX", "b@x")
	conn := must(e.connect(t.Context()))
	defer conn.Logout()
	da := must(OnServer(t.Context(), conn, func(CheckProgress) {}))
	if len(da) != 3 || !da["a@x"] || !da["c@x"] || !da["d@x"] {
		t.Errorf("on the server: %v", da)
	}
	e.files(filingRules, nil)
	p := e.again2()
	eq(t, strings.Join(keys(p), " "), "a@x b@x c@x")
	q := p.OnlyHere(da)
	eq(t, strings.Join(keys(q), " "), "b@x")
	if q.Moves() != 1 || q.Summary.Get("anna") != 1 || p.Moves() != 3 {
		t.Errorf("counted: %d %v, before %d", q.Moves(), q.Summary, p.Moves())
	}
	must(ApplyAccount(context.Background(), e.dir, q, "r1", nil))
	var got []string
	for _, f := range must(SortFolders(t.Context(), e.dir, e.state, restoreAccount, "")) {
		got = append(got, fmt.Sprintf("%s %v %v %v %v", f.Path, f.Sorted, f.Default, f.Spam, f.Trash))
	}
	eq(t, strings.Join(got, ", "), "5 Lesen true false false false, INBOX false true false false, Kunden false false false false, Müll false false false false")
}

func keys(p *ResortPlan) (out []string) {
	for _, it := range p.Items {
		out = append(out, it.Key)
	}
	return out
}

// Leaving „Backup sortieren“ offers one match, also where the owner wants none. Declined or done, it is not offered again.
func TestOfferMatch(t *testing.T) {
	e := newLookEnv(t, nil, "a@x")
	e.match()
	k, now := e.account(), time.Now()
	due := func() bool { return e.stand().Due(accounts.MatchNever, now) }
	offer := func() {
		t.Helper()
		if err := OfferMatch(e.dir, k); err != nil {
			t.Fatal(err)
		}
		if s := e.stand(); !due() || s.Moves || s.MatchedAt != "" {
			t.Errorf("offered: %+v", s)
		}
	}
	if due() {
		t.Error("due although never")
	}
	offer()
	if err := DeclineMatch(e.dir, k); err != nil {
		t.Fatal(err)
	}
	if due() {
		t.Error("declined")
	}
	offer()
	e.match()
	if due() || !e.stand().Moves {
		t.Errorf("matched: %+v", e.stand())
	}
}
