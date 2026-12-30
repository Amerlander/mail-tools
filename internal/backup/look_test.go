package backup

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

// What the owner does in the mail program, and where the mail lies in the backup after the next run (look.go).

// newLookEnv: an account whose moves are logged, with the folders in this order (newDraftEnv) and a mail in the inbox for each of the IDs.
func newLookEnv(t *testing.T, folders []string, ids ...string) *restoreEnv {
	e := newDraftEnv(t, folders...)
	e.state = t.TempDir()
	for _, id := range ids {
		e.srv.Add(t, "INBOX", mailOf(id))
	}
	e.follows(0)
	return e
}

// follows runs a backup, which has to move so many mails.
func (e *restoreEnv) follows(want int) Run {
	e.Helper()
	r := e.backup("")
	if r.Followed != want {
		e.Errorf("%d mails followed, want %d", r.Followed, want)
	}
	return r
}

func (e *restoreEnv) byHand(from, to string, ids ...string) {
	e.Helper()
	c := &sorter.IMAP{Conn: must(e.connect(context.Background()))}
	defer c.Logout()
	for _, id := range ids {
		if ok, err := c.MoveBack(context.Background(), from, "<"+id+">", to); err != nil || !ok {
			e.Fatalf("%s from %s to %s: %v %v", id, from, to, ok, err)
		}
	}
}

func (e *restoreEnv) lies(want map[string]string) {
	e.Helper()
	for id, folder := range want {
		if got := e.where(id); got != folder {
			e.Errorf("%s lies in %s, want %s", id, got, folder)
		}
	}
}

func TestBackupFollowsTheMailProgram(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Papierkorb", "Spam", "Gesendet", "*Entwürfe"}, "hand@x", "weg@x", "wieder@x", "werbung@x", "zwei@x", "bleibt@x")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.srv.Add(t, "Gesendet", mailOf("ablage@x"))
	e.srv.Add(t, "INBOX", "From: c@c.de\r\nSubject: Ohne Kennung\r\nDate: Thu, 4 Mar 2021 08:00:00 +0100\r\n\r\nHallo\r\n")
	e.byHand("INBOX", "Papierkorb", "wieder@x")
	e.follows(1)
	all := len(emlUnter(t, e.root()))
	eq(t, all, 9)

	e.byHand("INBOX", "Kunden", "hand@x")
	e.byHand("INBOX", "Papierkorb", "weg@x")
	e.byHand("Papierkorb", "INBOX", "wieder@x")
	e.byHand("INBOX", "Spam", "werbung@x")
	e.byHand("Gesendet", "Kunden", "ablage@x") // a sent mail filed with the customer
	e.byHand("Entwürfe", "Papierkorb", "Ton@beispiel.de")
	e.srv.Add(t, "Kunden", mailOf("zwei@x")) // a copy
	want := map[string]string{"hand@x": "Kunden", "weg@x": "Papierkorb", "wieder@x": "INBOX", "werbung@x": "Spam", "ablage@x": "Kunden",
		"zwei@x": "INBOX", "bleibt@x": "INBOX", "ton@beispiel.de": "Entwürfe"}
	e.follows(5)
	for range 2 { // and that is that
		e.lies(want)
		eq(t, len(emlUnter(t, e.root())), all)
		before := tree(t, e.dir)
		e.follows(0)
		delete(before, restoreAccount+"_state.json")
		after := tree(t, e.dir)
		delete(after, restoreAccount+"_state.json")
		sameTree(t, "the backup", after, before)
	}

	// Emptying the trash is not deleting in the backup
	c := e.client()
	must(c.DeleteByUID(context.Background(), "Papierkorb", []uint32{1, 2, 3}))
	c.Logout()
	eq(t, e.srv.Count(t, "Papierkorb"), 0)
	e.follows(0)
	e.lies(want)
	eq(t, len(emlUnter(t, e.root())), all)

	// It is no run of re-sorting, and re-sorting leaves these mails alone, except what came back into the inbox
	if runs := must(ListResortRuns(e.dir, []string{restoreAccount}, 10)); len(runs) != 0 {
		t.Errorf("runs: %+v", runs)
	}
	rs := compile(t, `{"rules": [{"id": "anna", "folder": "lesen", "when": {"from": "anna@a.de"}}]}`)
	p := must(PlanAccount(context.Background(), PlanOptions{DataDir: e.dir, Account: restoreAccount, Rules: rs}))
	var moves []string
	for _, it := range p.Items {
		moves = append(moves, it.Key)
	}
	slices.Sort(moves)
	eq(t, strings.Join(moves, ", "), "bleibt@x, wieder@x, zwei@x")
}

// A mail without a Message-ID has no line in the log of the moves, but a look at the server finds it.
func TestLookFindsAMailWithoutAMessageID(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"})
	raw := "From: c@c.de\r\nSubject: Ohne Kennung\r\nDate: Thu, 4 Mar 2021 08:00:00 +0100\r\n\r\nHallo\r\n"
	e.srv.Add(t, "INBOX", raw)
	e.follows(0)
	e.srv.Add(t, "Kunden", raw)
	e.follows(0)
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{1}))
	e.follows(0) // it left the folder without a new number elsewhere, which only the full match sees
	e.matches(MatchResult{Moved: 1})
	eq(t, e.here(), "Kunden 1")
}

// The backup followed a mail into the trash. It comes back, and by now the server writes its source a little differently.
func TestMailBackFromTheTrashIsSavedOnce(t *testing.T) {
	anew := func(s string) string { return "X-Server: 2\r\n" + s }
	for _, trash := range []string{"Papierkorb", "#Corbeille"} { // by its name, by the mark of the server
		e := newLookEnv(t, []string{trash, "Kunden"}, "weg@x")
		trash = strings.TrimPrefix(trash, "#")
		e.byHand("INBOX", trash, "weg@x")
		e.follows(1)
		c := e.client()
		must(c.DeleteByUID(context.Background(), trash, []uint32{1}))
		e.srv.Add(t, trash, anew(mailOf("weg@x")))
		e.counts(e.follows(0), 1, 1, 0, 0)
		must(c.DeleteByUID(context.Background(), trash, []uint32{2}))
		c.Logout()
		e.srv.Add(t, "Kunden", anew(anew(mailOf("weg@x"))))
		e.follows(1)
		e.lies(map[string]string{"weg@x": "Kunden"})
		e.follows(0)
		eq(t, len(emlUnter(t, e.root())), 1)
	}
}

// The trash of the backup holds the mail that was sent, moved there, and that of the server old versions of its draft too: each is saved
// before it is taken off the server.
func TestVersionsBesideAMailInTheTrash(t *testing.T) {
	e := newLookEnv(t, []string{"Papierkorb", "Gesendet", "Kunden"})
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.follows(0)
	e.byHand("Gesendet", "Papierkorb", "Ton@beispiel.de")
	e.follows(1)
	eq(t, e.inIndex(), "Papierkorb")
	e.srv.Add(t, "Papierkorb", ofDraft(draftDate, "Entwurf"))
	r := e.backup("2021-01-01")
	e.counts(r, 1, 1, 0, 2) // the one that was new to the backup is looked at, and both go
	eq(t, e.texts("Papierkorb"), "Entwurf,Gesendet")
	// Another mail under this Message-ID is not the one in the trash
	e.srv.Add(t, "Kunden", ofDraft(sentDate, "anders"))
	e.counts(e.backup("2021-01-01"), 1, 1, 0, 1)
	eq(t, e.texts("Kunden"), "anders")
	eq(t, e.texts("Papierkorb"), "Entwurf,Gesendet")
}

// An old version of the draft in the trash does not mean that the mail that was sent was deleted.
func TestVersionInTheTrashIsNoPlace(t *testing.T) {
	e := newLookEnv(t, []string{"Papierkorb", "Gesendet"})
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.follows(0)
	e.srv.Add(t, "Papierkorb", ofDraft(draftDate, "Entwurf"))
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Gesendet", []uint32{1}))
	e.follows(0)
	eq(t, e.inIndex(), "Gesendet")
}

func TestFoldersThatAreNoPlace(t *testing.T) {
	// Archived at Gmail: only in „Alle Nachrichten“. With a label it is in a folder again
	e := newDraftEnv(t, "Kunden", "Papierkorb")
	e.state = t.TempDir()
	e.srv.CreateMarked(t, "Alle Nachrichten", imap.MailboxAttrAll)
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "Alle Nachrichten", mailOf("a@x"))
	e.srv.Add(t, "Alle Nachrichten", mailOf("b@x"))
	e.follows(0)
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{1}))
	e.srv.Add(t, "Kunden", mailOf("b@x"))
	e.follows(1)
	e.lies(map[string]string{"a@x": "INBOX", "b@x": "Kunden"})

	// Restored: the mail keeps its folder, also while it still lies in the trash, until the owner moves it on
	e = newLookEnv(t, []string{"Kunden", "Papierkorb", "Rechnungen"}, "r@x")
	e.byHand("INBOX", "Rechnungen", "r@x")
	e.follows(1)
	c = e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Rechnungen", []uint32{1}))
	if _, err := e.restore(context.Background(), e.plan("Rechnungen"), nil); err != nil {
		t.Fatal(err)
	}
	e.follows(0)
	e.srv.Add(t, "Papierkorb", mailOf("r@x"))
	e.follows(0)
	e.lies(map[string]string{"r@x": "Rechnungen"})
	e.byHand(restoreFolder, "Kunden", "r@x")
	e.follows(1)
	e.lies(map[string]string{"r@x": "Kunden"})
	eq(t, len(emlUnter(t, e.root())), 1)
}

// sync runs a backup as the schedule does: only at what is new in a folder.
func (e *restoreEnv) sync(ctx context.Context, o imapx.Options, ev Events) Run {
	s := New(Config{
		DataDir:  func() (home.DataDir, error) { return home.DataDir{Path: e.dir}, nil },
		StateDir: e.state,
		IMAP:     o,
		Now:      time.Now,
		Images:   func(context.Context, string) ([]byte, error) { return nil, fmt.Errorf("aus") },
	})
	k := accounts.Account{Name: restoreAccount, Imap: accounts.Imap{Host: e.srv.Host, Port: e.srv.Port, User: e.srv.User}}
	return s.BackupAccount(ctx, k, AccountOptions{Password: imaptest.Password, Events: ev})
}

// The mail lies in its old folder as well, but is not new there.
func TestLookAsksTheOldFolder(t *testing.T) {
	for _, n := range []int{1, searchedKeys + 1} { // searched for, or found by reading the folder
		e := newLookEnv(t, []string{"Archiv", "Kunden"})
		for i := range n {
			e.srv.Add(t, "Archiv", mailOf(fmt.Sprintf("kopie%d@x", i)))
		}
		e.srv.Add(t, "Archiv", mailOf("weiter@x"))
		e.follows(0)
		for i := range n {
			e.srv.Add(t, "Kunden", mailOf(fmt.Sprintf("kopie%d@x", i)))
		}
		c := e.client()
		must(c.DeleteByUID(context.Background(), "Archiv", []uint32{uint32(n + 1)}))
		c.Logout()
		e.srv.Add(t, "Kunden", mailOf("weiter@x"))
		r := e.sync(context.Background(), imapx.Options{Plain: true}, Events{})
		if r.Status != "ok" || r.Found != n+1 || r.Followed != 1 {
			t.Errorf("%+v", r)
		}
		e.lies(map[string]string{"kopie0@x": "Archiv", "weiter@x": "Kunden"})
	}
}

// Half a look counts for nothing: a folder that cannot be opened, now or when it is asked at the end, and a run that is cancelled.
func TestHalfALookMovesNothing(t *testing.T) {
	refuse, opened := "", map[string]int{}
	at := 1
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir()}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
		if opened[name]++; name == refuse && opened[name] >= at {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "gesperrt"}
		}
		return nil
	}})
	e.srv.Create(t, "Kunden")
	e.srv.Create(t, "Zuletzt")
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.follows(0)
	e.byHand("INBOX", "Kunden", "a@x")
	before := tree(t, e.root())
	try := func(folder string, from int, status string) {
		t.Helper()
		clear(opened)
		refuse, at = folder, from
		r := e.sync(context.Background(), imapx.Options{Plain: true}, Events{})
		if r.Status != status || r.Followed != 0 {
			t.Errorf("%s refused: %+v", folder, r)
		}
		sameTree(t, "the backup", tree(t, e.root()), before)
	}
	for _, folder := range []string{"INBOX", "Kunden", "Zuletzt"} {
		try(folder, 1, "fehler")
	}
	try("INBOX", 2, "ok") // the mails are saved all the same
	refuse = ""

	ctx, cancel := context.WithCancel(context.Background())
	r := e.sync(ctx, imapx.Options{Plain: true}, Events{Progress: func(int, int, string) { cancel() }})
	if r.Status != "abgebrochen" || r.Followed != 0 {
		t.Errorf("cancelled: %+v", r)
	}
	sameTree(t, "the backup", tree(t, e.root()), before)
	e.follows(1)
	e.lies(map[string]string{"a@x": "Kunden"})
}

// What the command line moved while the backup was reading is left to the log.
func TestLookLeavesTheMovesOfRuns(t *testing.T) {
	var reading func()
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir()}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(string) error {
		if reading != nil {
			reading()
			reading = nil
		}
		return nil
	}})
	for _, f := range []string{"Kunden", "Lesen"} {
		e.srv.Create(t, f)
	}
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "INBOX", mailOf("b@x"))
	e.follows(0)
	e.byHand("INBOX", "Kunden", "a@x", "b@x")
	reading = func() { serverLog{t, e.state, restoreAccount}.moved(run1, "Kunden", "Lesen", "a@x") }
	e.follows(1)
	e.lies(map[string]string{"a@x": "INBOX", "b@x": "Kunden"})
	if r, err := (Follow{DataDir: e.dir, StateDir: e.state, Account: restoreAccount}).Run(); err != nil || r.Moved != 1 {
		t.Errorf("%+v %v", r, err)
	}
	e.lies(map[string]string{"a@x": "Lesen"})
}

// Before the deletion period takes a mail off the server, the backup learns where it lay.
func TestLookBeforeADeletion(t *testing.T) {
	e := newLookEnv(t, []string{"Papierkorb"}, "alt@x")
	e.byHand("INBOX", "Papierkorb", "alt@x")
	r := e.backup("2026-12-01")
	if r.Clear.N != 1 || r.Followed != 1 || e.srv.Count(t, "Papierkorb") != 0 {
		t.Errorf("%+v %+v", r, r.Clear)
	}
	e.lies(map[string]string{"alt@x": "Papierkorb"})
}

// A run on the server, then the owner moves the mail on: undoing the run leaves it alone, here as there.
func TestLookAfterARun(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Lesen"}, "a@x")
	log := serverLog{t, e.state, restoreAccount}
	e.byHand("INBOX", "Lesen", "a@x")
	log.moved(run1, "INBOX", "Lesen", "a@x")
	e.follows(0) // by the log
	e.lies(map[string]string{"a@x": "Lesen"})
	e.byHand("Lesen", "Kunden", "a@x")
	e.follows(1)
	log.undone(run1, nil)
	e.follows(0)
	e.lies(map[string]string{"a@x": "Kunden"})
}

// In an account whose mailbox is not sorted, re-sorting takes the mails out of the inbox in the backup alone. They stay there until the owner
// moves them. A mail a run moved and the owner put back into the inbox is another matter.
func TestLookLeavesWhatReSortingDid(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Lesen"}, "a@x", "b@x", "lauf@x")
	resort := func(folder, run string) { // a@x and b@x
		t.Helper()
		rs := compile(t, `{"rules": [{"id": "`+folder+`", "folder": "`+folder+`", "when": {"subject": ["Mail a", "Mail b"]}}]}`)
		p := must(PlanAccount(context.Background(), PlanOptions{DataDir: e.dir, Account: restoreAccount, Rules: rs}))
		if r := must(ApplyAccount(context.Background(), e.dir, p, run, nil)); r.Moved != 2 {
			t.Fatalf("%s: %+v", run, r)
		}
	}
	resort("lesen", "lauf-1")
	for range 2 {
		e.follows(0)
		e.lies(map[string]string{"a@x": "5 Lesen", "b@x": "5 Lesen"})
	}
	resort("dev", "lauf-2") // the rules have changed
	e.byHand("INBOX", "Kunden", "a@x")
	e.follows(1)
	e.lies(map[string]string{"a@x": "Kunden", "b@x": dev})

	e.byHand("INBOX", "Lesen", "lauf@x")
	serverLog{t, e.state, restoreAccount}.moved(run1, "INBOX", "Lesen", "lauf@x")
	e.follows(0)
	e.lies(map[string]string{"lauf@x": "Lesen"})
	e.byHand("Lesen", "INBOX", "lauf@x")
	e.follows(1)
	e.lies(map[string]string{"lauf@x": "INBOX"})
}

// Sorted by a run while the mailbox was still sorted, then twice by other rules in the backup alone: the mail stays while it lies on the server
// where that run put it, and goes along once the owner moves it, also back to the inbox.
func TestLookLeavesWhatWasReSortedTwice(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Lesen"}, "a@x")
	e.byHand("INBOX", "Lesen", "a@x")
	serverLog{t, e.state, restoreAccount}.moved(run1, "INBOX", "Lesen", "a@x")
	e.follows(0)
	for i, folder := range []string{"Eins", "Zwei"} {
		e.ranBefore(fmt.Sprint("lauf-", i), folder, false, "a@x")
		e.follows(0)
		e.lies(map[string]string{"a@x": folder})
	}
	e.byHand("Lesen", "INBOX", "a@x")
	e.follows(1)
	e.lies(map[string]string{"a@x": "INBOX"})
}

// Where the mailbox is sorted it decides on the folders: the full match takes back what only re-sorting did, but not without asking.
func TestMatchTakesBackWhatReSortingDid(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "a@x", "b@x")
	e.ranBefore("lauf-1", "Lesen", false, "a@x")
	e.sorted = true
	e.follows(0)
	e.neverMatched() // since then the rules sorted the backup
	r := e.match()
	if r.Preview == nil || r.Preview.Moves != 1 || r.Preview.Resorted != 1 {
		t.Fatalf("%+v", r)
	}
	e.lies(map[string]string{"a@x": "Lesen", "b@x": "INBOX"})
	e.answerMoves()
	e.matches(MatchResult{Moved: 1})
	e.lies(map[string]string{"a@x": "INBOX", "b@x": "INBOX"})
	e.matches(MatchResult{})
}

func (e *followEnv) take(what string, want FollowCount, steps ...sorter.Step) {
	e.t.Helper()
	if n, err := (Follow{DataDir: e.data, StateDir: e.log.dir, Account: "a"}).take(steps); err != nil || n != want {
		e.t.Fatalf("%s: %+v %v, want %+v", what, n, err, want)
	}
}

func looked(id, at, dest string) sorter.Step {
	return sorter.Step{RunID: run1, MessageID: "<" + id + ">", Source: at, Dest: dest, Rule: LookRule}
}

// A mail whose file is open moves later, without another backup. One that is only in the second copy stays there.
func TestLookLater(t *testing.T) {
	e := newFollow(t)
	if runtime.GOOS == "windows" { // elsewhere an open file does not hold its folder
		f, err := os.Open(e.eml(e.root, e.neu))
		if err != nil {
			t.Fatal(err)
		}
		e.take("open", FollowCount{Open: 1}, looked("neu@x", "INBOX", "Kunden"))
		eq(t, e.in("neu@x"), "INBOX")
		f.Close()
		e.follow("closed", FollowCount{Moved: 1})
	} else {
		e.take("moved", FollowCount{Moved: 1}, looked("neu@x", "INBOX", "Kunden"))
	}
	eq(t, e.in("neu@x"), "Kunden")
	if st := e.keep(3); st.Copy.Cold != 1 {
		t.Fatalf("status: %+v", st.Copy)
	}
	e.take("cold", FollowCount{Cold: 1}, looked("alt@x", "Archiv", "Kunden"))
	e.follow("not again", FollowCount{})
}

// The steps are noted before the first mail moves, so a crash anywhere after that is made good the next time the backup follows.
func TestLookAfterACrash(t *testing.T) {
	for written := range 5 {
		t.Run(fmt.Sprintf("%d files written", written), func(t *testing.T) {
			e := newFollow(t)
			files := []string{SortlogFileFor(e.data, "a"), SortmapFileFor(e.data, "a"), StatesFileFor(e.data, "a"), IndexFileFor(e.data, "a")}
			before := map[string]string{}
			for _, f := range files {
				if exists(f) {
					before[f] = read(t, f)
				}
			}
			state := must(readFollow(e.data, "a"))
			step := looked("neu@x", "INBOX", "Kunden")
			e.take("moved", FollowCount{Moved: 1}, step)
			mails := tree(t, e.root)
			for _, f := range files[written:] {
				if was, ok := before[f]; ok {
					write(t, f, was)
				} else {
					os.Remove(f)
				}
			}
			state.Open = []sorter.Step{step}
			if err := writeJSON(FollowFileFor(e.data, "a"), state); err != nil {
				t.Fatal(err)
			}
			if r, err := (Follow{DataDir: e.data, StateDir: e.log.dir, Account: "a"}).Run(); err != nil || r.Open+r.Left+r.Cold != 0 {
				t.Fatalf("after the crash: %+v %v", r, err)
			}
			sameTree(t, "the backup", tree(t, e.root), mails)
			eq(t, e.in("neu@x"), "Kunden")
			for _, f := range files[:2] {
				if n := len(jsonl(t, f)); n != 1 {
					t.Errorf("%s has %d lines", path.Base(filepath.ToSlash(f)), n)
				}
			}
			if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Error != "" {
				t.Errorf("check and copy: %+v", st)
			}
		})
	}
}
