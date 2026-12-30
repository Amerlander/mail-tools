package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// The backup follows every run on the server: what a sorting run, „Falscher Ordner“, „Unbestätigt“ or an undo moved there moves in the backup
// too, or the search would go on showing the mail in the wrong folder, and one taken for spam would stay hidden. Follow learns of it from the
// logs of the moves, in their order, whoever wrote them: also the command line, which does not touch the backup, and a run nobody could follow
// at once.
//
// <account>_follow.json in the backup folder says up to where the logs were followed, and which mails could not be moved yet:
//
//	{"moves": {"at": 1234, "sum": "…"}, "undone": {"at": 0}, "open": [{"runId", "messageId", "source", "dest", "rule", "undo", "inbox"}]}
//
// Without the file, or if a place is not in the log any more, following starts at the end of the log.
//
// What the owner moves in the mail program is in no log. A backup run sees it and lets the backup follow as well (look.go).
//
// The lines in the logs of the backup are those of re-sorting, with the ID of the run on the server, so index, search, file check and second
// copy follow as they do then. Only a mail that is backed up already has a folder to move; any other is saved from its new place. Nothing is
// ever deleted.

// FollowFileFor: <dataDir>/<account>_follow.json
func FollowFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_follow.json")
}

type followState struct {
	sorter.Places
	Open []sorter.Step `json:"open,omitempty"`
}

// readFollow: nil if nothing is known.
func readFollow(dataDir, account string) (*followState, error) {
	b, err := os.ReadFile(FollowFileFor(dataDir, account))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s followState
	if json.Unmarshal(b, &s) != nil {
		return nil, nil
	}
	return &s, nil
}

// Follow: whose backup is to follow, and how.
type Follow struct {
	DataDir, StateDir, Account string
	Layout                     sorter.Layout // of the paths, as just seen on the server (KeepLayout)
	// Wait: something else works on the backup. Nothing moves, but it is noted what is still to come.
	Wait bool

	index *Index // of the backup run that follows; nil: it is read
}

// FollowCount: what became of mails in the backup.
type FollowCount struct {
	Moved int // they are where they are on the server
	Cold  int // only in the second copy, where they keep their folder
	Open  int // still to come: a file is open in another program, or something else works on the backup
	Left  int // the folder is gone or holds another mail
}

func (c *FollowCount) add(d FollowCount) {
	c.Moved, c.Cold, c.Open, c.Left = c.Moved+d.Moved, c.Cold+d.Cold, c.Open+d.Open, c.Left+d.Left
}

// FollowResult: in all, for each run that moved mails, and for each that was undone.
type FollowResult struct {
	FollowCount
	Runs, Undone map[string]FollowCount
}

var followMu sync.Mutex // of several at once each would read the place of the other

// Run follows up to the end of the logs. An error leaves the place as it was; the next time goes on from there, and following twice changes
// nothing.
func (o Follow) Run() (*FollowResult, error) {
	followMu.Lock()
	defer followMu.Unlock()
	r := &FollowResult{Runs: map[string]FollowCount{}, Undone: map[string]FollowCount{}}
	root, err := AccountRoot(o.DataDir, o.Account)
	if err != nil || !istOrdner(root) {
		return r, err
	}
	if err := KeepLayout(o.DataDir, o.Account, o.Layout); err != nil {
		return r, err
	}
	was, err := readFollow(o.DataDir, o.Account)
	if err != nil {
		return r, err
	}
	var from *sorter.Places
	var open []sorter.Step
	if was != nil {
		from, open = &was.Places, was.Open
	}
	news, err := sorter.StepsSince(o.StateDir, o.Account, from)
	if err != nil {
		return r, err
	}
	// Undone before the backup followed: neither the way there nor the way back
	never := map[string]bool{}
	queue := slices.DeleteFunc(slices.Clone(open), func(s sorter.Step) bool {
		if s.Undo || !news.Undone(s.RunID, s.MessageID) {
			return false
		}
		never[stepKey(s.RunID, s.MessageID, true)] = true
		return true
	})
	queue = append(queue, slices.DeleteFunc(news.List, func(s sorter.Step) bool { return never[stepKey(s.RunID, s.MessageID, s.Undo)] })...)
	if len(queue) > 0 {
		if queue, err = o.follow(root, queue, r); err != nil {
			return r, err
		}
	}
	now := followState{news.To, queue}
	if was != nil && was.Places == now.Places && len(was.Open) == len(now.Open) && (len(now.Open) == 0 || reflect.DeepEqual(was.Open, now.Open)) {
		return r, nil
	}
	return r, writeJSON(FollowFileFor(o.DataDir, o.Account), now)
}

// Behind: is there anything the backup of the account has not followed yet?
func Behind(dataDir, stateDir, account string) bool {
	root, err := AccountRoot(dataDir, account)
	if err != nil || !istOrdner(root) {
		return false
	}
	s, err := readFollow(dataDir, account)
	return err == nil && (s == nil || len(s.Open) > 0 || s.Changed(stateDir))
}

// StillOpen: how many mails of each run could not follow yet, by its ID.
func StillOpen(dataDir, account string) map[string]int {
	s, err := readFollow(dataDir, account)
	if err != nil || s == nil {
		return nil
	}
	out := map[string]int{}
	for _, x := range s.Open {
		out[x.RunID]++
	}
	return out
}

// follow takes the steps in their order and returns those still to come. Once a mail waits, its later steps wait as well, or it would be
// moved back.
func (o Follow) follow(root string, steps []sorter.Step, r *FollowResult) (open []sorter.Step, err error) {
	f := &follower{dataDir: o.DataDir, account: o.Account, root: root, wait: o.Wait, index: o.index}
	if f.index == nil {
		if f.index = oeffneIndex(o.DataDir, o.Account, root); f.index == nil {
			return steps, nil // the next backup makes a new one
		}
	}
	if err := f.read(steps); err != nil {
		return nil, err
	}
	defer f.close()
	waits, seen := map[string]bool{}, map[string]bool{}
	for _, s := range steps {
		key := NormalizeMessageID(s.MessageID)
		id := stepKey(s.RunID, key, s.Undo)
		if key == "" || seen[id] { // copies of a mail share their Message-ID, and the backup has one
			continue
		}
		seen[id] = true
		done := stepLater
		if !waits[key] {
			if s.Undo {
				done, err = f.back(s, key)
			} else {
				done, err = f.there(s, key)
			}
			if err != nil {
				return nil, err
			}
		}
		if done.Open > 0 {
			waits[key], open = true, append(open, s)
		}
		r.add(done)
		by := r.Runs
		if s.Undo {
			by = r.Undone
		}
		c := by[s.RunID]
		c.add(done)
		by[s.RunID] = c
	}
	return open, nil
}

// What a step came to
var (
	stepNone  = FollowCount{} // nothing to do
	stepMoved = FollowCount{Moved: 1}
	stepCold  = FollowCount{Cold: 1}
	stepLater = FollowCount{Open: 1}
	stepLeft  = FollowCount{Left: 1}
)

// follower moves mails in the backup of one account. It opens logs, map and records once for all of them.
type follower struct {
	dataDir, account, root string
	wait                   bool
	index                  *Index
	names                  folderNames
	cold                   map[string]MailState
	sm                     *Sortmap
	now                    map[string]*jsonx.Object // changes to sm; nil: nothing lies there any more

	done map[string]*jsonx.Object // lines of the sortlog that say a step was taken, by stepKey
	by   map[string]*logged       // what a run that is undone moved in the backup, by stepKey

	sortlog, sortmap *anhaenger // nil: nothing moved yet
	states           *StateLog
	emptied, keep    []string // folders that may be empty now, and those that stay all the same
}

func stepKey(runID, key string, undo bool) string {
	if undo {
		return "undo|" + runID + "|" + key
	}
	return runID + "|" + key
}

func (f *follower) read(steps []sorter.Step) (err error) {
	if f.cold, err = loadCold(f.dataDir, f.account); err != nil {
		return err
	}
	if f.names, err = readFolders(f.dataDir, f.account); err != nil {
		return err
	}
	if f.sm, err = ReadSortmap(f.dataDir, f.account); err != nil {
		return err
	}
	lines, err := f.linesFor(steps)
	if err != nil {
		return err
	}
	undone := map[string]bool{}
	for _, s := range steps {
		if s.Undo {
			undone[s.RunID] = true
		}
	}
	f.done, f.by, f.now = map[string]*jsonx.Object{}, map[string]*logged{}, map[string]*jsonx.Object{}
	for _, z := range lines {
		if run := z.Str("undoOf"); run != "" {
			f.done[stepKey(run, z.Str("key"), true)] = z
		} else if isFollowed(z) {
			f.done[stepKey(z.Str("runId"), z.Str("key"), false)] = z
		}
	}
	for _, l := range f.names.linesOf(lines, f.root, f.cold, func(z *jsonx.Object) bool { return undone[z.Str("runId")] && isFollowed(z) }) {
		f.by[stepKey(l.line.Str("runId"), l.key, false)] = l
	}
	return nil
}

// linesFor: the lines of the sortlog since the first of the runs these steps are of. The log grows with every re-sorting, so only its end is
// read, with a day to spare for a clock that was set.
func (f *follower) linesFor(steps []sorter.Step) ([]*jsonx.Object, error) {
	first := time.Now()
	for _, s := range steps {
		t, err := time.Parse(isoMillis, s.RunID)
		if err != nil {
			return readJsonl(SortlogFileFor(f.dataDir, f.account))
		}
		if t.Before(first) {
			first = t
		}
	}
	since := first.AddDate(0, 0, -1).UTC().Format(isoMillis)
	raw, err := sorter.TailLines(SortlogFileFor(f.dataDir, f.account), func(line []byte) bool {
		var z struct{ At string }
		return json.Unmarshal(line, &z) == nil && z.At != "" && z.At < since
	})
	var out []*jsonx.Object
	for _, line := range raw {
		if v, err := jsonx.Parse(line); err == nil {
			if z, ok := v.(*jsonx.Object); ok {
				out = append(out, z)
			}
		}
	}
	return out, err
}

func (f *follower) close() {
	if f.sortlog != nil {
		f.sortlog.close()
		f.sortmap.close()
	}
	if f.states != nil {
		f.states.Close()
	}
	leereOrdnerEntfernen(f.root, f.emptied, append(f.keep, "INBOX"))
}

// there: a run moved the mail.
func (f *follower) there(s sorter.Step, key string) (FollowCount, error) {
	if z := f.done[stepKey(s.RunID, key, false)]; z != nil {
		return f.finish(z, key)
	}
	e, ok := f.index.Get(key)
	if !ok {
		return stepNone, nil // not backed up yet
	}
	at := path.Dir(e.Path)
	if f.names.holds(at, s.Dest) || s.Rule != LookRule && otherCopy(at, FolderPath(f.names.Layout, s.Source)) { // a look asked whether this copy is still there
		return stepNone, nil
	}
	m := followed{from: e.Path, mailbox: FolderPath(f.names.Layout, s.Dest), name: path.Base(e.Path), origin: f.origin(e.Path, f.names.now(at)), runID: s.RunID}
	if s.Rule != sorter.BackRule && s.Rule != sorter.NoSpamRule {
		m.rule = &s.Rule
	}
	return f.move(key, m)
}

// back: a run was undone, and the mail went back. So it does here, to where the run took it from; if it was not backed up then, or lay in the
// folder of the run already, to the folder it has on the server again.
func (f *follower) back(s sorter.Step, key string) (FollowCount, error) {
	if z := f.done[stepKey(s.RunID, key, true)]; z != nil {
		return f.finish(z, key)
	}
	e, known := f.index.Get(key)
	m := followed{undoOf: s.RunID, runID: isoNow()}
	if l := f.by[stepKey(s.RunID, key, false)]; l != nil {
		m.from, m.mailbox, m.name, m.origin = l.to, path.Dir(l.from), path.Base(l.from), l.origin
		if _, inCopy := f.cold[pfadSchluessel(l.to)]; !inCopy && !istOrdner(filepath.Join(f.root, filepath.FromSlash(l.to))) && !(known && samePath(e.Path, l.to)) {
			return stepNone, nil // it has gone elsewhere since
		}
	} else {
		if !known || s.Dest == "" || !f.names.holds(path.Dir(e.Path), s.Dest) || otherCopy(path.Dir(e.Path), FolderPath(f.names.Layout, s.Source)) {
			return stepNone, nil
		}
		m.from, m.mailbox, m.name = e.Path, FolderPath(f.names.Layout, s.Source), path.Base(e.Path)
		m.origin = f.origin(e.Path, m.mailbox)
	}
	if s.Inbox {
		m.mailbox = "INBOX"
	}
	if pfadGleich(m.mailbox, path.Dir(m.from)) {
		return stepNone, nil
	}
	f.keep = append(f.keep, m.origin)
	return f.move(key, m)
}

func (f *follower) origin(rel, otherwise string) string {
	if z := f.current(rel); z != nil {
		return z.Str("origin")
	}
	return otherwise
}

// current: the line of the sortmap for the mail at rel, nil without one.
func (f *follower) current(rel string) *jsonx.Object {
	if z, ok := f.now[pfadSchluessel(rel)]; ok {
		return z
	}
	z, _ := f.sm.Current(rel)
	return z
}

type followed struct {
	from          string // the mail folder
	mailbox, name string // where it goes
	origin        string
	rule          *string
	runID, undoOf string
}

func (f *follower) move(key string, m followed) (FollowCount, error) {
	if _, ok := f.cold[pfadSchluessel(m.from)]; ok {
		return stepCold, nil
	}
	fromAbs := SafeJoin(f.root, m.from)
	if fromAbs == "" || SafeJoin(f.root, m.mailbox) == "" {
		return stepLeft, nil
	}
	switch pruefeMail(fromAbs, key) {
	case "geaendert":
		return stepLeft, nil
	case "fehlt":
		if firstEml(fromAbs) != "" {
			return stepLater, nil // it is there, but cannot be read just now
		}
		to := f.crashed(key, m)
		if to == "" {
			return stepLeft, nil
		}
		if f.wait {
			return stepLater, nil
		}
		return stepMoved, f.write(key, m, to)
	}
	if f.wait {
		return stepLater, nil
	}
	_, to, _, err := verschiebe(f.root, fromAbs, m.mailbox, m.name, f.cold)
	if err != nil {
		f.emptied = append(f.emptied, SafeJoin(f.root, m.mailbox)) // it may have been made for this mail
		return stepLater, nil
	}
	return stepMoved, f.write(key, m, to)
}

// crashed: where the mail lies if the program ended after it was moved and before that was written down; "" if it does not.
func (f *follower) crashed(key string, m followed) string {
	name := m.name
	for n := 2; ; n++ {
		rel := m.mailbox + "/" + name
		_, taken := f.cold[pfadSchluessel(rel)]
		if abs := SafeJoin(f.root, rel); !taken && !exists(abs) {
			return ""
		} else if !taken && FolderHoldsKey(abs, key) {
			return rel
		}
		name = fmt.Sprintf("%s %d", m.name, n)
	}
}

// write notes a move in the logs, the map, the records and last in the index: once that has it, everything is written.
func (f *follower) write(key string, m followed, to string) error {
	if err := f.open(); err != nil {
		return err
	}
	z := jsonx.NewObject().Set("runId", m.runID).Set("account", f.account).Set("key", key).Set("from", m.from).
		Set("to", to).Set("rule", strVal(m.rule)).Set("origin", m.origin).Set("at", isoNow())
	if m.undoOf != "" {
		z.Set("undoOf", m.undoOf)
	} else {
		z.Set("follows", true)
	}
	if err := f.sortlog.write(z); err != nil {
		return err
	}
	return f.writeRest(z, false)
}

func (f *follower) open() (err error) {
	if f.sortlog != nil {
		return nil
	}
	log, err := oeffneAnhaenger(SortlogFileFor(f.dataDir, f.account))
	if err != nil {
		return err
	}
	if f.sortmap, err = oeffneAnhaenger(SortmapFileFor(f.dataDir, f.account)); err != nil {
		log.close()
		return err
	}
	f.sortlog, f.states = log, openStates(f.dataDir, f.account)
	return nil
}

// writeRest: what follows from a line of the sortlog. recorded: the records of the files have it already.
func (f *follower) writeRest(z *jsonx.Object, recorded bool) error {
	key, from, to := z.Str("key"), z.Str("from"), z.Str("to")
	if now := f.current(to); now.Str("runId") != z.Str("runId") || now.Str("key") != key {
		line := jsonx.NewObject().Set("key", key).Set("origin", z.Str("origin")).Set("current", to).Set("prev", from).
			Set("rule", get(z, "rule")).Set("at", z.Str("at")).Set("runId", z.Str("runId"))
		if run := z.Str("undoOf"); run != "" {
			line.Set("undoOf", run)
		}
		if err := f.sortmap.write(line); err != nil {
			return err
		}
		f.now[pfadSchluessel(from)], f.now[pfadSchluessel(to)] = nil, line
	}
	if f.states != nil && !recorded {
		f.states.Moved(from, to) // without this line the next check recognises the mail by its key
	}
	fromAbs := filepath.Join(f.root, filepath.FromSlash(from))
	f.emptied = append(f.emptied, filepath.Dir(fromAbs))
	_, err := f.index.Moved(key, fromAbs, filepath.Join(f.root, filepath.FromSlash(to)))
	return err
}

// finish: the step is in the sortlog already. If the program ended right after that, the rest is written.
func (f *follower) finish(z *jsonx.Object, key string) (FollowCount, error) {
	e, ok := f.index.Get(key)
	if !ok || !samePath(e.Path, z.Str("from")) || f.index.IsPresent(e) || !FolderHoldsKey(SafeJoin(f.root, z.Str("to")), key) {
		return stepNone, nil
	}
	if f.wait {
		return stepLater, nil
	}
	if err := f.open(); err != nil {
		return stepNone, err
	}
	recorded := false
	if f.states != nil {
		s, err := LoadStates(f.states.File) // at most for the one mail it ended at
		if err != nil {
			return stepNone, err
		}
		recorded = samePath(s.Now(z.Str("from")), z.Str("to"))
	}
	return stepMoved, f.writeRest(z, recorded)
}

// otherCopy, by folders of the backup: what is backed up in at is the draft or the sent copy of a mail that also lay in source, as with one the owner
// wrote to themselves. That is not the one that was moved.
func otherCopy(at, source string) bool {
	return isDrafts(at, nil) && !isDrafts(source, nil) || search.IsSentFolder(at) && !search.IsSentFolder(source)
}

// isFollowed: a line of the sortlog that belongs to a run on the server, undone there.
func isFollowed(z *jsonx.Object) bool {
	v, _ := z.Get("follows")
	return v == true || z.Str("rule") == sorter.ManualRule
}
