package backup

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/sorter"
)

// IDs of runs on the server, one after the other
const (
	run1 = "2026-12-01T08:00:00.000Z"
	run2 = "2026-12-02T08:00:00.000Z"
	run3 = "2026-12-03T08:00:00.000Z"
	run4 = "2026-12-04T08:00:00.000Z"
)

// serverLog writes the logs of the moves on the server, as sorter.Apply, Correct and UndoRun do.
type serverLog struct {
	*testing.T
	dir, account string
}

func (l serverLog) add(file string, line map[string]any) {
	l.Helper()
	f, err := os.OpenFile(filepath.Join(l.dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		l.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(must(json.Marshal(line)), '\n')); err != nil {
		l.Fatal(err)
	}
}

func (l serverLog) moved(run, source, dest string, ids ...string) {
	l.Helper()
	for _, id := range ids {
		l.add("moves.jsonl", map[string]any{"runId": run, "account": l.account, "source": source, "dest": dest, "rule": "news", "messageId": "<" + id + ">"})
	}
}

// undone: these mails went back, of them the ones in toInbox into the inbox.
func (l serverLog) undone(run string, toInbox []string, ids ...string) {
	l.Helper()
	in := func(ids []string) []string {
		out := []string{}
		for _, id := range ids {
			out = append(out, "<"+id+">")
		}
		return out
	}
	l.add("undone.jsonl", map[string]any{"account": l.account, "runId": run, "at": strings.Replace(run, "T08", "T09", 1), "total": len(ids), "restored": len(ids),
		"mails": in(ids), "toInbox": in(toInbox)})
}

// followEnv: a backup whose place in the log is known, with a mail of today and one from 200 days ago (newCold).
type followEnv struct {
	*upkeepEnv
	log      serverLog
	neu, alt string
}

func newFollow(t *testing.T) *followEnv {
	e, neu, alt := newCold(t)
	f := &followEnv{upkeepEnv: e, log: serverLog{t, t.TempDir(), "a"}, neu: neu, alt: alt}
	f.follow("the place in the log", FollowCount{})
	return f
}

func (e *followEnv) follow(what string, want FollowCount) *FollowResult {
	e.t.Helper()
	r, err := Follow{DataDir: e.data, StateDir: e.log.dir, Account: "a"}.Run()
	if err != nil || r.FollowCount != want {
		e.t.Fatalf("%s: %+v %v, want %+v", what, r.FollowCount, err, want)
	}
	return r
}

// in: the folder the index names for a mail; it lies there, unless only the copy has it.
func (e *followEnv) in(id string) string {
	e.t.Helper()
	en, ok := open(e.t, IndexFileFor(e.data, "a"), e.root).Get(id)
	if !ok || !e.isHere(en.Path) {
		e.t.Errorf("%s is not where the index says: %+v", id, en)
	}
	return path.Dir(en.Path)
}

// The backup follows a sorting run on the server, and goes back with it.
func TestFollowAndBack(t *testing.T) {
	e := newFollow(t)
	sent := e.saveFrom("Gesendet", "selbst@x", 1)
	logs := []string{SortlogFileFor(e.data, "a"), SortmapFileFor(e.data, "a"), FollowFileFor(e.data, "a"), IndexFileFor(e.data, "a")}
	before := tree(t, e.root)
	e.log.moved(run1, "INBOX", "Lesen", "neu@x", "neu@x", "selbst@x", "fehlt@x") // two copies on the server; a mail to oneself; one not saved yet
	r := e.follow("moved", FollowCount{Moved: 1})
	if r.Runs[run1] != (FollowCount{Moved: 1}) || len(r.Undone) != 0 {
		t.Errorf("by run: %+v %+v", r.Runs, r.Undone)
	}
	eq(t, e.in("neu@x"), "Lesen")
	if !e.isHere(sent) || e.isHere(e.neu) {
		t.Error("the sent copy moved, or the mail is still there")
	}

	// Another time changes nothing, not even a file
	was := make([]string, len(logs))
	for i, f := range logs {
		was[i] = read(t, f)
	}
	if Behind(e.data, e.log.dir, "a") {
		t.Error("still behind")
	}
	e.follow("again", FollowCount{})
	os.Remove(FollowFileFor(e.data, "a")) // and without its place it starts at the end of the log
	if !Behind(e.data, e.log.dir, "a") {
		t.Error("not behind without a place")
	}
	e.follow("without its place", FollowCount{})
	for i, f := range logs {
		eq(t, read(t, f), was[i])
	}

	// It belongs to the run on the server: not among those of re-sorting the backup, and no word on which rules that was done with
	if runs, err := ListResortRuns(e.data, []string{"a"}, 10); err != nil || len(runs) != 0 {
		t.Errorf("runs: %+v %v", runs, err)
	}
	for _, z := range jsonl(t, SortmapFileFor(e.data, "a")) {
		if z.Str("meta") != "" {
			t.Errorf("fingerprint: %v", z)
		}
	}

	e.log.undone(run1, nil, "neu@x", "selbst@x", "fehlt@x")
	if r := e.follow("undone", FollowCount{Moved: 1}); r.Undone[run1] != (FollowCount{Moved: 1}) || len(r.Runs) != 0 {
		t.Errorf("by run: %+v %+v", r.Runs, r.Undone)
	}
	sameTree(t, "the backup", tree(t, e.root), before)
	e.follow("undone again", FollowCount{})
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Error != "" {
		t.Errorf("check and copy: %+v", st)
	}
}

// Several runs one after the other: every mail ends where the last one put it, and only mails that went back on the server do so here.
func TestFollowInTheOrderOfTheLog(t *testing.T) {
	e := newFollow(t)
	e.log.moved(run1, "INBOX", "Lesen", "neu@x")
	e.log.moved(run1, "Archiv", "Lesen", "alt@x")
	e.follow("the first", FollowCount{Moved: 2})
	e.log.moved(run2, "Lesen", "Belege", "neu@x")
	e.log.undone(run2, nil, "neu@x")
	e.log.moved(run3, "Lesen", "Projekte", "neu@x")
	r := e.follow("undone before it was followed, and then on", FollowCount{Moved: 1})
	if len(r.Runs) != 1 && r.Runs[run2] != (FollowCount{}) {
		t.Errorf("by run: %+v", r.Runs)
	}
	eq(t, e.in("neu@x"), "Projekte")

	// Of the first run only one went back: the other had gone on to Projekte
	e.log.undone(run1, nil, "alt@x")
	e.follow("one of two went back", FollowCount{Moved: 1})
	eq(t, e.in("alt@x"), "Archiv")
	eq(t, e.in("neu@x"), "Projekte")
	if exists(filepath.Join(e.root, "Lesen")) {
		t.Error("an empty folder is left")
	}
}

// A mail that is only in the second copy stays in its folder there, on the way there and back, and is counted.
func TestFollowLeavesColdMails(t *testing.T) {
	e := newFollow(t)
	e.log.moved(run1, "Archiv", "Lesen", "alt@x")
	e.follow("still here", FollowCount{Moved: 1})
	if st := e.keep(3); st.Copy.Cold != 1 || !e.isHere(e.neu) || e.isHere(e.alt) {
		t.Fatalf("status: %+v", st.Copy)
	}
	before := tree(t, e.root)
	en, _ := open(t, IndexFileFor(e.data, "a"), e.root).Get("alt@x")
	e.log.undone(run1, nil, "alt@x")
	e.follow("undone when cold", FollowCount{Cold: 1})
	e.log.moved(run2, "Archiv", "Projekte", "alt@x")
	e.log.moved(run2, "INBOX", "Projekte", "neu@x")
	e.follow("moved when cold", FollowCount{Cold: 1, Moved: 1})
	e.follow("not again", FollowCount{})
	e.log.undone(run2, nil, "neu@x")
	e.follow("the other back", FollowCount{Moved: 1})
	sameTree(t, "the backup", tree(t, e.root), before)
	if now, ok := open(t, IndexFileFor(e.data, "a"), e.root).Get("alt@x"); !ok || now.Path != en.Path {
		t.Errorf("index: %+v, before %+v", now, en)
	}
}

// On the server the mail went into the inbox, because its old folder is gone: so it does here. One the run took out of that folder into the
// inbox stays there.
func TestFollowBackIntoTheInbox(t *testing.T) {
	e := newFollow(t)
	e.log.moved(run1, "INBOX", "Weg", "neu@x")
	e.log.moved(run2, "Weg", "Projekte", "neu@x")
	e.follow("there", FollowCount{Moved: 2})
	e.log.undone(run2, []string{"neu@x"}, "neu@x")
	e.follow("back", FollowCount{Moved: 1})
	eq(t, e.in("neu@x"), "INBOX")

	e.log.moved(run3, "INBOX", "Weg", "neu@x")
	e.log.moved(run4, "Weg", "INBOX", "neu@x")
	e.follow("into the inbox", FollowCount{Moved: 2})
	e.log.undone(run4, []string{"neu@x"}, "neu@x")
	e.follow("there already", FollowCount{})
	eq(t, e.in("neu@x"), "INBOX")
}

// A mail saved after the run lies in the folder of the run from the start. Undone, it goes to where it lies on the server again.
func TestFollowBackOfAMailSavedLater(t *testing.T) {
	e := newFollow(t)
	e.log.moved(run1, "INBOX", "Lesen", "spaet@x", "anders@x")
	e.follow("not saved yet", FollowCount{})
	e.saveFrom("Lesen", "spaet@x", 1)
	e.saveFrom("Projekte", "anders@x", 1) // the owner had moved it on before the backup saw it
	e.log.undone(run1, nil, "spaet@x", "anders@x")
	e.follow("back", FollowCount{Moved: 1})
	eq(t, e.in("spaet@x"), "INBOX")
	eq(t, e.in("anders@x"), "Projekte")
}

// While something else works on the backup, nothing moves in it, but nothing is forgotten either.
func TestFollowWaits(t *testing.T) {
	e := newFollow(t)
	wait := func(want FollowCount) {
		t.Helper()
		r, err := Follow{DataDir: e.data, StateDir: e.log.dir, Account: "a", Wait: true}.Run()
		if err != nil || r.FollowCount != want {
			t.Fatalf("waiting: %+v %v, want %+v", r.FollowCount, err, want)
		}
	}
	before := tree(t, e.root)
	e.log.moved(run1, "INBOX", "Lesen", "neu@x")
	e.log.moved(run1, "Archiv", "Lesen", "alt@x")
	wait(FollowCount{Open: 2})
	wait(FollowCount{Open: 2})
	sameTree(t, "the backup", tree(t, e.root), before)
	if got := StillOpen(e.data, "a"); len(got) != 1 || got[run1] != 2 || !Behind(e.data, e.log.dir, "a") {
		t.Errorf("open: %v", got)
	}
	e.log.moved(run2, "Lesen", "Projekte", "neu@x")
	e.log.moved(run2, "Lesen", "Projekte", "alt@x")
	wait(FollowCount{Open: 4})
	e.log.undone(run2, nil, "alt@x") // of the two only one was still there
	wait(FollowCount{Open: 2})
	r := e.follow("free again", FollowCount{Moved: 2})
	if r.Runs[run1] != (FollowCount{Moved: 2}) {
		t.Errorf("by run: %+v", r.Runs)
	}
	eq(t, e.in("neu@x"), "Lesen")
	eq(t, e.in("alt@x"), "Lesen")
	if got := StillOpen(e.data, "a"); len(got) != 0 {
		t.Errorf("open: %v", got)
	}
}

// Windows moves no folder in which a file is open. The mail comes later, and with it what happened to it after that.
func TestFollowLaterWhenAFileIsOpen(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere an open file does not hold its folder")
	}
	e := newFollow(t)
	f, err := os.Open(e.eml(e.root, e.neu))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	e.log.moved(run1, "INBOX", "Lesen", "neu@x")
	e.log.moved(run1, "Archiv", "Lesen", "alt@x")
	e.follow("open", FollowCount{Moved: 1, Open: 1})
	eq(t, e.in("neu@x"), "INBOX")
	e.log.moved(run2, "Lesen", "Projekte", "neu@x", "alt@x")
	e.follow("still open", FollowCount{Moved: 1, Open: 2})
	eq(t, e.in("alt@x"), "Projekte")
	if got := StillOpen(e.data, "a"); got[run1] != 1 || got[run2] != 1 {
		t.Errorf("open: %v", got)
	}
	f.Close()
	e.follow("closed", FollowCount{Moved: 2})
	eq(t, e.in("neu@x"), "Projekte")
	if exists(filepath.Join(e.root, "Lesen")) {
		t.Error("an empty folder is left")
	}
}

var reTimes = regexp.MustCompile(`"(at|runId)":"[^"]*"`)

// Whenever the program ends between moving a mail and noting the last of it, the next time writes what is missing, and only that.
func TestFollowAfterACrash(t *testing.T) {
	for _, way := range []string{"there", "back"} {
		for written := range 6 { // so many files were written; the folder was moved before the first
			t.Run(fmt.Sprintf("%s, %d files written", way, written), func(t *testing.T) {
				e := newFollow(t)
				e.log.moved(run1, "INBOX", "Lesen", "neu@x")
				if way == "back" {
					e.follow("there", FollowCount{Moved: 1})
					e.log.undone(run1, nil, "neu@x")
				}
				// In the order in which they are written
				files := []string{SortlogFileFor(e.data, "a"), SortmapFileFor(e.data, "a"), StatesFileFor(e.data, "a"), IndexFileFor(e.data, "a"), FollowFileFor(e.data, "a")}
				before, after := map[string]string{}, map[string]string{}
				content := func(to map[string]string) {
					for _, f := range files {
						if to[f] = ""; exists(f) {
							to[f] = read(t, f)
						}
					}
				}
				content(before)
				e.follow("moved", FollowCount{Moved: 1})
				content(after)
				mails := tree(t, e.root)

				for _, f := range files[written:] {
					if before[f] == "" {
						os.Remove(f)
					} else {
						write(t, f, before[f])
					}
				}
				r, err := Follow{DataDir: e.data, StateDir: e.log.dir, Account: "a"}.Run()
				if err != nil || r.Open+r.Left+r.Cold != 0 {
					t.Fatalf("after the crash: %+v %v", r, err)
				}
				sameTree(t, "the backup", tree(t, e.root), mails)
				for _, f := range files {
					eq(t, reTimes.ReplaceAllString(read(t, f), ""), reTimes.ReplaceAllString(after[f], ""))
				}
				eq(t, e.in("neu@x"), map[string]string{"there": "Lesen", "back": "INBOX"}[way])
				content(after)
				e.follow("once more", FollowCount{})
				for _, f := range files {
					eq(t, read(t, f), after[f])
				}
			})
		}
	}
}

// A mail whose folder is gone from the backup, or holds another mail by now, is left alone and does not come again.
func TestFollowLeavesWhatIsNotThere(t *testing.T) {
	e := newFollow(t)
	if err := os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(e.neu))); err != nil {
		t.Fatal(err)
	}
	e.log.moved(run1, "INBOX", "Lesen", "neu@x")
	e.follow("gone", FollowCount{Left: 1})
	e.follow("not again", FollowCount{})
}

// A large run, there and back.
func TestFollowMany(t *testing.T) {
	e := newFollow(t)
	const n = 300
	x := open(t, IndexFileFor(e.data, "a"), e.root)
	ids := make([]string, n)
	for i := range n {
		ids[i] = fmt.Sprintf("viel-%d@x", i)
		m := testMail(t, mailOpts{id: ids[i], subject: fmt.Sprintf("Mail %d", i), mailbox: "INBOX"})
		if s := save(t, m, e.root, x); s != Saved {
			t.Fatalf("%s: %q", ids[i], s)
		}
	}
	e.log.moved(run1, "INBOX", "Lesen", ids...)
	e.follow("there", FollowCount{Moved: n})
	e.log.undone(run1, nil, ids...)
	e.follow("back", FollowCount{Moved: n})
	if got := len(jsonl(t, SortlogFileFor(e.data, "a"))); got != 2*n {
		t.Errorf("%d lines in the log", got)
	}
	y := open(t, IndexFileFor(e.data, "a"), e.root)
	if i := slices.IndexFunc(ids, func(id string) bool { en, ok := y.Get(id); return !ok || path.Dir(en.Path) != "INBOX" }); i >= 0 {
		t.Errorf("%s is not back", ids[i])
	}
}

// Without a backup of the account there is nothing to follow, and no file is made.
func TestFollowWithoutABackup(t *testing.T) {
	data, state := t.TempDir(), t.TempDir()
	serverLog{t, state, "a"}.moved(run1, "INBOX", "Lesen", "neu@x")
	r, err := Follow{DataDir: data, StateDir: state, Account: "a", Layout: sorter.Layout{}}.Run()
	if err != nil || r.FollowCount != (FollowCount{}) || Behind(data, state, "a") || exists(FollowFileFor(data, "a")) {
		t.Errorf("%+v %v", r, err)
	}
}
