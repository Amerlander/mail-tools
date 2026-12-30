package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The fast sync by the numbers of the server (sync.go).

var longAgo = time.Date(2015, 3, 4, 5, 6, 7, 0, time.UTC)

// runs a sync that has to look at, load and follow so many mails.
func (e *restoreEnv) syncs(found, loaded, followed int) Run {
	e.Helper()
	r := e.sync(context.Background(), imapx.Options{Plain: true}, Events{})
	if r.Status != "ok" || r.Found != found || r.Saved != found || r.Loaded != loaded || r.Followed != followed {
		e.Errorf("%s %s: %d found, %d saved, %d loaded, %d followed; want %d, %d, %d", r.Status, strOr(r.Error), r.Found, r.Saved, r.Loaded, r.Followed, found, loaded, followed)
	}
	return r
}

func (e *restoreEnv) marks() map[string]SyncMark {
	e.Helper()
	var s syncState
	if err := json.Unmarshal(must(os.ReadFile(SyncFileFor(e.dir, restoreAccount))), &s); err != nil {
		e.Fatal(err)
	}
	return s.Folders
}

// saved: how many mail folders the backup has
func (e *restoreEnv) saved(want int) {
	e.Helper()
	if n := len(emlUnter(e, e.root())); n != want {
		e.Errorf("%d mails in the backup, want %d", n, want)
	}
}

// newSyncEnv: old mails in the inbox, saved and followed.
func newSyncEnv(t *testing.T, o imaptest.Options, folders []string, ids ...string) *restoreEnv {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, o), dir: t.TempDir(), state: t.TempDir()}
	for _, f := range folders {
		e.srv.Create(t, f)
	}
	for _, id := range ids {
		e.srv.AddAt(t, "INBOX", mailOf(id), longAgo)
	}
	e.syncs(len(ids), len(ids), 0)
	return e
}

func TestSyncByTheNumbers(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, []string{"Kunden", "Archiv", "Papierkorb"}, "alt@x", "weg@x", "bleibt@x")
	e.byHand("INBOX", "Papierkorb", "weg@x")
	isNew := func(r Run, want int) {
		t.Helper()
		if r.New != want {
			t.Errorf("%d new mails, want %d: what only moved is not new", r.New, want)
		}
	}
	isNew(e.syncs(1, 1, 1), 0) // what comes to the trash is loaded: is it the mail itself, or a draft of it?
	e.saved(3)

	e.byHand("INBOX", "Kunden", "alt@x")                   // moved, however old
	e.srv.AddAt(t, "Archiv", mailOf("kopiert@x"), longAgo) // copied in from another account, with its old date
	e.byHand("Papierkorb", "INBOX", "weg@x")               // brought back from the trash
	e.srv.AddAt(t, "Archiv", mailOf("bleibt@x"), longAgo)  // a copy is not a move
	isNew(e.syncs(4, 2, 2), 1)
	want := map[string]string{"alt@x": "Kunden", "kopiert@x": "Archiv", "weg@x": "INBOX", "bleibt@x": "INBOX"}
	e.lies(want)
	e.saved(4)
	before := tree(t, e.dir)
	for range 2 {
		e.syncs(0, 0, 0)
	}
	after := tree(t, e.dir)
	delete(before, restoreAccount+"_state.json")
	delete(after, restoreAccount+"_state.json")
	sameTree(t, "the backup", after, before)
	e.lies(want)
	if moving := e.srv.Moving(); slices.ContainsFunc(moving, func(c string) bool { return !strings.HasPrefix(c, "MOVE") }) {
		t.Errorf("it only reads, but the server got %v", moving) // the moves are those of byHand
	}
}

// The first run with the numbers reads the header lines of all mails. It saves what the version before missed, and follows what that one would
// have followed. What lies elsewhere for longer stays: that is for the comparison with its preview.
func TestFirstSyncOfAnOldBackup(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, []string{"Kunden"}, "laengst@x", "alt@x")
	e.srv.Add(t, "INBOX", mailOf("neu@x"))
	e.syncs(1, 1, 0)
	os.Remove(SyncFileFor(e.dir, restoreAccount))
	e.byHand("INBOX", "Kunden", "laengst@x", "neu@x")
	e.srv.AddAt(t, "Kunden", mailOf("verpasst@x"), longAgo)
	e.syncs(4, 1, 1)
	e.lies(map[string]string{"laengst@x": "INBOX", "neu@x": "Kunden", "verpasst@x": "Kunden", "alt@x": "INBOX"})
	e.saved(4)
	e.syncs(0, 0, 0)
	// From now on it follows an old mail as well, also one that lay elsewhere all the time
	e.byHand("Kunden", "INBOX", "laengst@x")
	e.byHand("INBOX", "Kunden", "laengst@x", "alt@x")
	e.syncs(2, 0, 2)
	e.lies(map[string]string{"laengst@x": "Kunden", "alt@x": "Kunden"})
}

// The server numbers a folder anew: it is read whole once, and nothing is missing or there twice.
func TestSyncAfterANewUIDValidity(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, []string{"Kunden"}, "a@x")
	for _, id := range []string{"b@x", "c@x"} {
		e.srv.AddAt(t, "Kunden", mailOf(id), longAgo)
	}
	e.syncs(2, 2, 0)
	was := e.marks()["Kunden"]
	e.srv.Delete(t, "Kunden")
	e.srv.Create(t, "Kunden")
	for _, id := range []string{"c@x", "neu@x", "b@x"} {
		e.srv.AddAt(t, "Kunden", mailOf(id), longAgo)
	}
	e.syncs(3, 1, 0)
	e.saved(4)
	if is := e.marks()["Kunden"]; is.UIDValidity == was.UIDValidity || is.Next != 4 {
		t.Errorf("%+v, was %+v", is, was)
	}
	e.syncs(0, 0, 0)

	// A new folder has only new mails, so a renamed one takes its mails along
	e.srv.Rename(t, "Kunden", "Kundschaft")
	e.syncs(3, 0, 3)
	e.lies(map[string]string{"a@x": "INBOX", "b@x": "Kundschaft", "c@x": "Kundschaft", "neu@x": "Kundschaft"})
	if _, ok := e.marks()["Kunden"]; ok {
		t.Error("a folder that is gone keeps its mark")
	}
}

// A run cancelled half way: the next one makes up for it, also for a mail that was seen to have moved.
func TestSyncAfterACancelledRun(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, []string{"Kunden", "Zuletzt"}, "a@x", "b@x")
	e.byHand("INBOX", "Kunden", "a@x")
	const n = 2 * fetchBatch
	for i := range n {
		e.srv.AddAt(t, "Zuletzt", mailOf(fmt.Sprintf("m%d@x", i)), longAgo)
	}
	before := e.marks()
	ctx, cancel := context.WithCancel(context.Background())
	r := e.sync(ctx, imapx.Options{Plain: true}, Events{Progress: func(done, _ int, _ string) {
		if done > fetchBatch/2 {
			cancel()
		}
	}})
	if r.Status != "abgebrochen" || r.Saved < 2 || r.Saved > n/2 || r.Followed != 0 {
		t.Fatalf("%+v", r)
	}
	eq(t, fmt.Sprint(e.marks()), fmt.Sprint(before))
	e.syncs(n+1, n+1-r.Saved, 1) // a@x is among the saved ones, and needs no loading
	e.lies(map[string]string{"a@x": "Kunden", "b@x": "INBOX"})
	e.saved(n + 2)
	e.syncs(0, 0, 0)
}

// A mail that cannot be saved is looked at again until it can, without holding up the others.
func TestSyncComesBackToAnUnsavedMail(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, []string{"Kunden"}, "a@x")
	block := filepath.Join(e.root(), "Kunden")
	write(t, block, "")
	e.srv.AddAt(t, "Kunden", mailOf("offen@x"), longAgo)
	for range 2 {
		r := e.sync(context.Background(), imapx.Options{Plain: true}, Events{})
		if r.Status != "ok" || r.Found != 1 || r.Saved != 0 {
			t.Errorf("%+v", r)
		}
		eq(t, fmt.Sprint(e.marks()["Kunden"].Next, e.marks()["Kunden"].Open), "2 [1]")
	}
	os.Remove(block)
	e.srv.AddAt(t, "Kunden", mailOf("neu@x"), longAgo)
	e.syncs(2, 2, 0)
	eq(t, fmt.Sprint(e.marks()["Kunden"].Next, e.marks()["Kunden"].Open), "3 []")
	e.saved(3)

	// Gone from the server before it could be saved: nothing is left to do
	marks := e.marks()
	again(marks, "Kunden", 99)
	if err := writeSync(e.dir, restoreAccount, e.imap(), marks); err != nil {
		t.Fatal(err)
	}
	e.syncs(0, 0, 0)
	eq(t, len(e.marks()["Kunden"].Open), 0)
}

func (e *restoreEnv) imap() accounts.Imap {
	return accounts.Imap{Host: e.srv.Host, Port: e.srv.Port, User: e.srv.User}
}

// What the command line moves while the backup reads is left to the log, and the next run looks at the mail once more: by then the owner may have
// moved it on.
func TestSyncLooksAgainAtWhatTheLogHas(t *testing.T) {
	var reading func()
	e := newSyncEnv(t, imaptest.Options{OnSelect: func(string) error {
		if reading != nil {
			reading()
			reading = nil
		}
		return nil
	}}, []string{"Kunden", "Lesen"}, "a@x")
	log := serverLog{t, e.state, restoreAccount}
	e.byHand("INBOX", "Lesen", "a@x")
	e.byHand("Lesen", "Kunden", "a@x")
	reading = func() { log.moved(run1, "INBOX", "Lesen", "a@x") }
	e.syncs(1, 0, 0)
	eq(t, fmt.Sprint(e.marks()["Kunden"].Open), "[1]")
	e.syncs(1, 0, 1)
	e.lies(map[string]string{"a@x": "Kunden"})
	eq(t, len(e.marks()["Kunden"].Open), 0)
	// What Mail-Tools sorted has a new number in its folder. The backup followed the log, so the header lines are all it takes
	e.byHand("Kunden", "Lesen", "a@x")
	log.moved(run2, "Kunden", "Lesen", "a@x")
	e.syncs(1, 0, 0)
	e.lies(map[string]string{"a@x": "Lesen"})
	e.syncs(0, 0, 0)
}

// If the backup cannot follow, the numbers stay where they were.
func TestSyncStaysWhereItCouldNotFollow(t *testing.T) {
	refuse, opened := false, 0
	e := newSyncEnv(t, imaptest.Options{OnSelect: func(name string) error {
		if refuse && name == "INBOX" {
			if opened++; opened == 2 { // the first time it is read, the second time asked whether the mail is still there
				return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "gesperrt"}
			}
		}
		return nil
	}}, []string{"Kunden"}, "a@x")
	e.byHand("INBOX", "Kunden", "a@x")
	refuse = true
	e.syncs(1, 0, 0)
	refuse = false
	e.syncs(1, 0, 1)
	e.lies(map[string]string{"a@x": "Kunden"})
}

// Some servers name only part of the mails when searched. All are read, and those that came later too.
func TestSyncWithACappedSearch(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{SearchLimit: 2}, nil, "a@x", "b@x", "c@x", "d@x", "e@x")
	for i := range 4 {
		e.srv.AddAt(t, "INBOX", mailOf(fmt.Sprintf("neu%d@x", i)), longAgo)
	}
	e.syncs(4, 4, 0)
	e.syncs(0, 0, 0)
	e.saved(9)
}

// As at Gmail: every mail lies in „Alle Nachrichten“ as well, and a star puts it into a view.
func TestSyncWithViews(t *testing.T) {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{}), dir: t.TempDir(), state: t.TempDir()}
	e.srv.CreateMarked(t, "Alle Nachrichten", imap.MailboxAttrAll)
	e.srv.CreateMarked(t, "Markiert", imap.MailboxAttrFlagged)
	e.srv.Create(t, "Kunden")
	for _, folder := range []string{"INBOX", "Alle Nachrichten"} {
		for _, id := range []string{"a@x", "b@x"} {
			e.srv.AddAt(t, folder, mailOf(id), longAgo)
		}
	}
	e.syncs(4, 2, 0) // the second time the header lines are enough
	// Archived: it leaves the inbox and gets no new number, so nobody sees it. A star gives one, but says nothing about its place
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{1}))
	e.syncs(0, 0, 0)
	e.srv.AddAt(t, "Markiert", mailOf("a@x"), longAgo)
	e.syncs(1, 0, 0)
	e.lies(map[string]string{"a@x": "INBOX"})
	// Archived and given a label
	must(c.DeleteByUID(context.Background(), "INBOX", []uint32{2}))
	e.srv.AddAt(t, "Kunden", mailOf("b@x"), longAgo)
	e.syncs(1, 0, 1)
	e.lies(map[string]string{"b@x": "Kunden"})
	e.saved(2)
}

// When the marks say nothing about this mailbox.
func TestMarksThatDoNotHold(t *testing.T) {
	marks := map[string]SyncMark{"INBOX": {UIDValidity: 7, Next: 10, Open: []uint32{3}}}
	o := Looks{Marks: marks, Since: longAgo}
	first := func(f folderLook) uint32 { return f.query().First }
	eq(t, first(o.at("INBOX", 7, 12)), 10)
	eq(t, first(o.at("INBOX", 7, 0)), 10) // the server does not say which number comes next
	eq(t, first(o.at("INBOX", 8, 12)), 1)
	eq(t, first(o.at("INBOX", 7, 9)), 1) // it counts from further down than before
	eq(t, first(o.at("Kunden", 7, 12)), 1)
	eq(t, o.at("Kunden", 7, 12).fresh(Head{UID: 1}), true)
	eq(t, o.at("INBOX", 8, 12).fresh(Head{UID: 11}), false)
	eq(t, o.at("INBOX", 7, 12).fresh(Head{UID: 3}), true)
	eq(t, o.at("INBOX", 7, 12).fresh(Head{UID: 4}), false)

	dir := t.TempDir()
	k := accounts.Imap{Host: "imap.a.example", User: "a@a.example"}
	if err := writeSync(dir, "a", k, marks); err != nil {
		t.Fatal(err)
	}
	eq(t, len(readSync(dir, "a", k)), 1)
	k.Host = "imap.b.example" // the account moved to another provider
	eq(t, len(readSync(dir, "a", k)), 0)
	write(t, SyncFileFor(dir, "a"), "{")
	eq(t, len(readSync(dir, "a", k)), 0)
}

// The index is built anew from the files, so mails may be missing: everything is looked at.
func TestSyncAfterTheIndexWasBuiltAnew(t *testing.T) {
	e := newSyncEnv(t, imaptest.Options{}, nil, "a@x", "b@x")
	x := NewIndex(IndexFileFor(e.dir, restoreAccount), e.root())
	must(x.Load())
	en, _ := x.Get("a@x")
	os.RemoveAll(x.Abs(en))
	os.Remove(x.File)
	e.syncs(2, 1, 0)
	e.saved(2)
}
