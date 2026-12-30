package backup

import (
	"context"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
)

// „Backup und Postfach vergleichen“ (reconcile.go).

const compareRun = "2026-12-28T10:00:00.000Z"

func (e *restoreEnv) options() ReconcileOptions {
	return ReconcileOptions{DataDir: e.dir, StateDir: e.state, Account: e.account(), Connect: e.connect}
}

// neverMatched: the backup is one of a version that did not match mailboxes yet.
func (e *restoreEnv) neverMatched() {
	e.Helper()
	if err := os.Remove(MatchFileFor(e.dir, restoreAccount)); err != nil {
		e.Fatal(err)
	}
}

func (e *restoreEnv) compare() *Reconciliation {
	e.Helper()
	r, err := PlanReconcile(context.Background(), e.options())
	if err != nil {
		e.Fatal(err)
	}
	return r
}

func (e *restoreEnv) moves(r *Reconciliation, want ...string) {
	e.Helper()
	got := []string{}
	for _, it := range r.Items {
		got = append(got, it.Key+": "+path.Dir(it.Rel)+" > "+it.ToMailbox)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		e.Errorf("moves:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (e *restoreEnv) apply(r *Reconciliation, moved, sorted int) {
	e.Helper()
	res, n, err := r.Apply(context.Background(), e.dir, e.state, compareRun, nil)
	if err != nil || res.Moved != moved || n != sorted {
		e.Fatalf("applied: %+v, %d sorted meanwhile, %v; want %d moved, %d sorted", res, n, err, moved, sorted)
	}
}

func TestReconcile(t *testing.T) {
	received := func(id string) string {
		return "Received: from a.example by b.example; Mon, 5 Oct 2026 10:00:00 +0200\r\n" + mailOf(id)
	}
	e := newLookEnv(t, []string{"Kunden", "Papierkorb", "Spam", "Rechnungen", "*Entwürfe"}, "hand@x", "weg@x", "wieder@x", "werbung@x", "echt@x", "zwei@x", "fort@x", "bleibt@x")
	e.srv.Add(t, "INBOX", received("erhalten@x"))
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.byHand("INBOX", "Papierkorb", "wieder@x")
	e.byHand("INBOX", "Spam", "echt@x")
	e.follows(2)
	e.neverMatched()
	before := e.here()

	e.byHand("INBOX", "Kunden", "hand@x", "zwei@x")
	e.srv.Add(t, "Rechnungen", mailOf("zwei@x")) // two labels, the inbox is none of them
	e.byHand("INBOX", "Papierkorb", "weg@x", "erhalten@x")
	e.byHand("Papierkorb", "INBOX", "wieder@x")
	e.byHand("INBOX", "Spam", "werbung@x")
	e.byHand("Spam", "INBOX", "echt@x")
	e.byHand("Entwürfe", "Papierkorb", "Ton@beispiel.de")
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{7})) // fort@x
	tree1 := tree(t, e.root())

	r := e.compare()
	e.moves(r, "hand@x: INBOX > Kunden", "weg@x: INBOX > Papierkorb", "erhalten@x: INBOX > Papierkorb", "wieder@x: Papierkorb > INBOX", "werbung@x: INBOX > Spam", "echt@x: Spam > INBOX")
	want := ReconcileCounts{Right: 1, ToTrash: 2, FromTrash: 1, ToSpam: 1, FromSpam: 1, Several: 1, Drafts: 1, Gone: 1}
	if n := r.ReconcileCounts; n != want {
		t.Errorf("%+v\nwant %+v", n, want)
	}
	if it := r.Items[slices.IndexFunc(r.Items, func(it ResortItem) bool { return it.Key == "hand@x" })]; it.Subject != "Mail hand@x" || !strings.Contains(it.From, "anna@a.de") {
		t.Errorf("shown: %+v", it)
	}
	sameTree(t, "a dry run", tree(t, e.root()), tree1)

	// It knows what it found, also what lay right
	k := must(ReadKnown(e.dir, restoreAccount))
	if !k.Has("bleibt@x") || !k.Has("fort@x") || k.ComparedAt == "" { // the second one was there at the backup
		t.Errorf("known: %+v", k)
	}

	e.apply(r, 6, 0)
	e.lies(map[string]string{"hand@x": "Kunden", "weg@x": "Papierkorb", "erhalten@x": "Papierkorb", "wieder@x": "INBOX", "werbung@x": "Spam", "echt@x": "INBOX",
		"zwei@x": "INBOX", "fort@x": "INBOX", "bleibt@x": "INBOX"})
	r = e.compare()
	e.moves(r)
	eq(t, r.Right, 7)

	runs := must(ListResortRuns(e.dir, []string{restoreAccount}, 0))
	if len(runs) != 1 || !runs[0].Compare || runs[0].Count != 6 {
		t.Errorf("runs: %+v", runs)
	}
	if u := must(UndoResort(context.Background(), e.dir, restoreAccount, compareRun)); u.Restored != 6 {
		t.Errorf("undone: %+v", u)
	}
	eq(t, e.here(), before)
	if m := lastMeta(t, e.dir, restoreAccount); m != nil {
		t.Errorf("no rules looked at the backup: %v", m)
	}
	e.follows(6) // the next backup follows the mails of its period again
}

// A mail that is only in the second copy keeps its folder, one of a restore too, and at Gmail one without a label.
func TestReconcileLeaves(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Papierkorb", "Rechnungen", "Gesendet"}, "kalt@x", "archiv@x", "zurueck@x")
	e.srv.CreateMarked(t, "Alle Nachrichten", imap.MailboxAttrAll)
	e.srv.Add(t, "Alle Nachrichten", mailOf("archiv@x"))
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.follows(0)
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{2, 3}))
	if _, err := e.restore(context.Background(), must(PlanRestoreMails(nil, e.dir, restoreAccount, []string{e.eml("zurueck@x")}, restoreNow)), nil); err != nil {
		t.Fatal(err)
	}
	e.byHand("INBOX", "Kunden", "kalt@x")
	states := must(LoadStates(StatesFileFor(e.dir, restoreAccount)))
	defer states.Close()
	x := open(t, IndexFileFor(e.dir, restoreAccount), e.root())
	at, _ := x.Get("kalt@x")
	m, _ := states.Get(at.Path)
	if err := (&Upkeep{}).setCold(e.dir, restoreAccount, states, m, true); err != nil {
		t.Fatal(err)
	}
	// The trash has an old version of the draft, the mail that was sent is gone
	must(c.DeleteByUID(context.Background(), "Gesendet", []uint32{1}))
	e.srv.Add(t, "Papierkorb", ofDraft(draftDate, "Entwurf"))

	r := e.compare()
	e.moves(r)
	if n, want := r.ReconcileCounts, (ReconcileCounts{Cold: 1, Archived: 1, Restored: 1, Versions: 1}); n != want {
		t.Errorf("%+v\nwant %+v", n, want)
	}
	// With the sent mail beside it in the trash that is where it is
	e.srv.Add(t, "Papierkorb", ofDraft(sentDate, "Gesendet"))
	e.moves(e.compare(), "ton@beispiel.de: Gesendet > Papierkorb")
}

func (e *restoreEnv) eml(id string) string {
	e.Helper()
	x := open(e, IndexFileFor(e.dir, restoreAccount), e.root())
	en, _ := x.Get(id)
	return relVon(e.root(), firstEml(x.Abs(en)))
}

// What only re-sorting did goes back to where the server has it, and the dry run says so.
func TestReconcileTakesBackWhatReSortingDid(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "a@x", "b@x")
	e.ranBefore("lauf-1", "Lesen", false, "a@x")
	e.follows(0)
	r := e.compare()
	e.moves(r, "a@x: Lesen > INBOX")
	eq(t, r.Resorted, 1)
	e.apply(r, 1, 0)
	eq(t, lastMeta(t, e.dir, restoreAccount).Str("runId"), "lauf-1")
	e.lies(map[string]string{"a@x": "INBOX"})
}

// Mails that were sorted while the server was read, or between dry run and moving, are where the log of the moves says.
func TestReconcileLeavesTheMovesOfRuns(t *testing.T) {
	var reading func()
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir()}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
		if name == "Zuletzt" && reading != nil {
			reading()
			reading = nil
		}
		return nil
	}})
	for _, f := range []string{"Kunden", "Lesen", "Zuletzt"} {
		e.srv.Create(t, f)
	}
	for _, id := range []string{"a@x", "b@x", "c@x"} {
		e.srv.Add(t, "INBOX", mailOf(id))
	}
	e.follows(0)
	e.byHand("INBOX", "Kunden", "a@x", "b@x", "c@x")
	log := serverLog{t, e.state, restoreAccount}
	reading = func() { log.moved(run1, "Kunden", "Lesen", "a@x") }
	r := e.compare()
	e.moves(r, "b@x: INBOX > Kunden", "c@x: INBOX > Kunden")
	eq(t, r.Later, 1)

	log.moved(run2, "Kunden", "Lesen", "b@x")
	e.apply(r, 1, 1)
	e.lies(map[string]string{"a@x": "Lesen", "b@x": "Lesen", "c@x": "Kunden"})
}

func TestHalfAComparisonMovesNothing(t *testing.T) {
	refuse := ""
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir()}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
		if name == refuse {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "gesperrt"}
		}
		return nil
	}})
	e.srv.Create(t, "Kunden")
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.follows(0)
	e.byHand("INBOX", "Kunden", "a@x")
	before := tree(t, e.dir)
	for _, folder := range []string{"INBOX", "Kunden"} {
		refuse = folder
		if r, err := PlanReconcile(context.Background(), e.options()); r != nil || err == nil || !strings.Contains(err.Error(), folder) {
			t.Errorf("%s: %+v %v", folder, r, err)
		}
	}
	refuse = ""
	ctx, cancel := context.WithCancel(context.Background())
	o := e.options()
	o.OnProgress = func(CheckProgress) { cancel() }
	if r, err := PlanReconcile(ctx, o); r != nil || err == nil {
		t.Errorf("cancelled: %+v %v", r, err)
	}
	sameTree(t, "everything", tree(t, e.dir), before)

	o = e.options()
	o.DataDir = t.TempDir()
	if _, err := PlanReconcile(context.Background(), o); err == nil {
		t.Error("without a backup there is nothing to compare")
	}
}

// Every backup adds what it saw, once, and what is known stays known.
func TestKnown(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "a@x")
	k := must(ReadKnown(e.dir, restoreAccount))
	if !k.Has("a@x") || k.Has("b@x") || k.ComparedAt != "" {
		t.Errorf("%+v", k)
	}
	file := KnownFileFor(e.dir, restoreAccount)
	was := read(t, file)
	e.follows(0)
	eq(t, read(t, file), was)
	e.srv.Add(t, "INBOX", mailOf("b@x"))
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{1}))
	write(t, file, was+`{"key":"halb`) // the power went off here
	e.follows(0)
	k = must(ReadKnown(e.dir, restoreAccount))
	if !k.Has("a@x") || !k.Has("b@x") || len(k.keys) != 2 {
		t.Errorf("%+v", k)
	}
}
