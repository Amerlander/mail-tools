package sorter

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

// However fast they follow each other, no two runs have the same key.
func TestRunIDsDiffer(t *testing.T) {
	last := NewRunID()
	for range 5 {
		id := NewRunID()
		if id <= last {
			t.Fatalf("%s after %s", id, last)
		}
		last = id
	}
}

// Mails the owner corrected stay where they are, both ways of sorting: neither the rule that matches nor the rule that is
// missing moves them. Without the correction the same mails would move.
func TestCorrectedMailsStay(t *testing.T) {
	s, state := resortServer(t)
	ctx, c := context.Background(), goConnect(t, s)
	run := RunKey{beispielKonto, "2026-10-18T10:00:00.000Z"}
	correct := func(id, folder string) (*Correction, error) {
		return Correct(ctx, c, state, run, Conf{}, "<"+id+"@test.example>", folder, rulestest.Folders)
	}
	inboxPlan := func() *Plan {
		t.Helper()
		origins, err := ReadOrigins(state, beispielKonto)
		if err != nil {
			t.Fatal(err)
		}
		p, err := PlanAccount(ctx, PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: repoRules(t), Origins: origins})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	person, err := correct("person", "lesen") // no rule, a run moved it: would go back to the inbox
	if err != nil || person.Dest != "5 Lesen" || person.From != konten {
		t.Fatalf("person: %+v %v", person, err)
	}
	google, err := correct("google", rules.InboxKey) // a rule: the next run would move it again
	if err != nil || google.Dest != "INBOX" || s.Count(t, "INBOX") != 1 {
		t.Fatalf("google: %+v %v", google, err)
	}
	if p, err := resortPlan(t, s, state, konten, "5 Lesen"); err != nil || len(p.Kept) != 1 ||
		!reflect.DeepEqual(planned(p), []string{"<spam@test.example> 5 Lesen -> Spam/Werbung & Gewinnspiele"}) {
		t.Errorf("re-sort: %q %+v %v", planned(p), p, err)
	}
	if p := inboxPlan(); p.Moved != 0 || len(p.Kept) != 1 || len(p.Unmatched) != 0 {
		t.Errorf("inbox: %q, kept %d", planned(p), len(p.Kept))
	}

	// Corrected again, from where the first correction put it; undoing the first one then leaves it alone
	again, err := correct("person", "spamWerbung")
	if err != nil || again.From != "5 Lesen" {
		t.Fatalf("again: %+v %v", again, err)
	}
	if u, err := UndoRun(ctx, c, state, beispielKonto, person.RunID, nil); err != nil || u.Total != 1 || u.Restored != 0 {
		t.Errorf("undo of the first: %+v %v", u, err)
	}

	// The original run undone: only what still lies where it put it (star, news, spam)
	if u, err := UndoRun(ctx, c, state, beispielKonto, run.RunID, nil); err != nil || u.Total != 5 || u.Restored != 3 {
		t.Errorf("undo of the run: %+v %v", u, err)
	}
	if n := s.Count(t, "Spam/Werbung & Gewinnspiele"); n != 1 {
		t.Errorf("corrected mail: %d", n)
	}
	if _, err := correct("news", "lesen"); !errors.Is(err, ErrMoveUndone) {
		t.Errorf("mail of an undone run: %v", err)
	}

	// Undone, the rules apply again
	if u, err := UndoRun(ctx, c, state, beispielKonto, google.RunID, nil); err != nil || u.Restored != 1 || s.Count(t, konten) != 2 {
		t.Errorf("undo of google: %+v %v", u, err)
	}
	if o, _ := ReadOrigins(state, beispielKonto); o["<google@test.example>"].ByHand || !o["<person@test.example>"].ByHand {
		t.Errorf("origins: %+v", o)
	}
}

func TestCorrectRefused(t *testing.T) {
	s, state := resortServer(t)
	ctx, c := context.Background(), goConnect(t, s)
	run := RunKey{beispielKonto, "2026-10-18T10:00:00.000Z"}
	before := ordnerZahlen(t, s, c)
	for _, x := range []struct {
		run        RunKey
		id, folder string
		want       error
	}{
		{run, "", "lesen", ErrNoMessageID},
		{run, "<vonhand@test.example>", "lesen", ErrNotInLog},
		{RunKey{"anderes", run.RunID}, "<news@test.example>", "lesen", ErrNotInLog},
		{run, "<news@test.example>", "lesen", ErrAlreadyIn},
		{run, "<news@test.example>", "gibtsnicht", ErrNoTarget},
	} {
		if _, err := Correct(ctx, c, state, x.run, Conf{}, x.id, x.folder, rulestest.Folders); !errors.Is(err, x.want) {
			t.Errorf("%s to %s: %v, want %v", x.id, x.folder, err, x.want)
		}
	}
	// The owner moved it in the mail program meanwhile
	if ok, err := c.MoveBack(ctx, "5 Lesen", "<news@test.example>", "Spam"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	var gone *GoneError
	if _, err := Correct(ctx, c, state, run, Conf{}, "<news@test.example>", "server", rulestest.Folders); !errors.As(err, &gone) || gone.Folder != "5 Lesen" {
		t.Errorf("gone: %v", err)
	}
	before["5 Lesen"]--
	before["Spam"]++
	after := ordnerZahlen(t, s, goConnect(t, s))
	for f, n := range before {
		if after[f] != n {
			t.Errorf("%s: %d, want %d", f, after[f], n)
		}
	}
	if runs, _ := ListRuns(state, 40); len(runs) != 1 {
		t.Errorf("a refused correction is in the log: %d runs", len(runs))
	}
}

// Corrections are no sorted mails for chart and overview; they mark the mail in the run it came from.
func TestCorrectionsInTheLists(t *testing.T) {
	s, state := resortServer(t)
	run := RunKey{beispielKonto, "2026-10-18T10:00:00.000Z"}
	day := time.Date(2026, 10, 18, 0, 0, 0, 0, time.UTC)
	k, err := Correct(context.Background(), goConnect(t, s), state, run, Conf{}, "<person@test.example>", "lesen", rulestest.Folders)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := MovedSince(state, day); err != nil || len(r) != 1 || r[0].Count != 5 {
		t.Errorf("chart: %+v %v", r, err)
	}
	marked := func(runs []*RunMails, err error) (out []string) {
		t.Helper()
		if err != nil || len(runs) == 0 {
			t.Fatal(runs, err)
		}
		for _, m := range runs[0].Mails {
			if m.ByHand != nil {
				out = append(out, m.MessageID+m.ByHand.RunID+m.ByHand.Dest)
			}
		}
		return out
	}
	want := []string{"<person@test.example>" + k.RunID + "5 Lesen"}
	news, err := MovesFrom(state, 0)
	if got := marked(news.Runs, err); !reflect.DeepEqual(got, want) || len(news.Runs) != 1 {
		t.Errorf("overview: %q, %d runs", got, len(news.Runs))
	}
	if got := marked(MailsOf(state, []RunKey{run})); !reflect.DeepEqual(got, want) {
		t.Errorf("run: %q", got)
	}
	if got := marked(MailsOf(state, []RunKey{{beispielKonto, k.RunID}})); !reflect.DeepEqual(got, want) {
		t.Errorf("the correction itself: %q", got)
	}
	if _, err := UndoRun(context.Background(), goConnect(t, s), state, beispielKonto, k.RunID, nil); err != nil {
		t.Fatal(err)
	}
	if got := marked(MailsOf(state, []RunKey{run})); got != nil {
		t.Errorf("undone: %q", got)
	}
}
