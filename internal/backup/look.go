package backup

import (
	"context"
	"maps"
	"os"
	"path"
	"slices"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/sorter"
)

// The backup follows the mail program: a backup run sees which mails are new in their folder (sync.go), and moves those that lie elsewhere in
// the backup. What the runs of Mail-Tools moved is followed before that, by their log (follow.go). What is left is what the owner did in the
// mail program, or a filter of the provider.
//
// The mailbox decides on the folders, so a mail that only re-sorting took elsewhere comes back as well. In an account whose mailbox is not
// sorted the rules may sort the backup: there it stays, as long as it has not moved on the server (resorted).
//
// With „Backup sortieren“ (filing.go) nothing follows: where a mail was filed when it was saved, it stays.
//
// Only a clear place counts (place), and half a look for nothing: if a folder cannot be read, or the run is cancelled, no mail is moved. It
// is the last thing a run does with the mails it saved. The deletion period comes after it (clear.go), so what it deletes has its place already.
//
// The moves go the way of those that follow a run, as steps with LookRule. <account>_follow.json has them before the first mail moves: what a
// crash or an open file keeps from being done is done the next time the backup follows. Nobody can undo them, the mailbox would still
// say the same.

// A backup run follows only what is new in a folder. The comparison (reconcile.go) does the same for all of an account.

// LookRule is the rule ID in sortlog and sortmap for a mail that was moved because it lies there on the server. Re-sorting leaves it alone.
const LookRule = "wie-im-postfach"

// look: where the mails of a backup run lie on the server.
type look struct {
	dataDir, stateDir, account string
	index                      *Index
	from                       sorter.Places // in the logs of the moves, from before the first mail was read
	folders                    []*imap.ListData
	seen                       map[string][]sighting // by key
	unclear                    map[string]bool       // keys of mails that could not be saved
	left                       map[string]bool       // keys of mails left to the log of the moves
	unsorted                   bool                  // the mailbox of the account is not sorted, so what re-sorting did stays
	still                      bool                  // the rules sort the backup: nothing follows the mailbox, it is only noted what lies there
	there                      map[string]bool       // the key of every mail the server named, saved or not (there.go)

	// Only of a look at the whole account (readAll)
	absent     map[string][]uint32 // mails that are not in the backup, by the folder of the server
	absentKeys map[string]bool
	settled    bool // no mail was on its way from one folder to another
}

type sighting struct {
	mailbox string
	savedAt string // the mail folder with this version of the mail
	uid     imap.UID
	fresh   bool // new in this folder (folderLook.fresh); not of a comparison, which looks at all (reconcile.go)
}

// newLook begins where the backup got to in the logs of the moves; nil if that is not known. Before that it has to have followed them.
func newLook(dataDir, stateDir, account string, index *Index) *look {
	s, err := readFollow(dataDir, account)
	if err != nil || s == nil {
		return nil
	}
	return &look{dataDir: dataDir, stateDir: stateDir, account: account, index: index, from: s.Places, seen: map[string][]sighting{}, unclear: map[string]bool{}, left: map[string]bool{}, there: map[string]bool{},
		absent: map[string][]uint32{}, absentKeys: map[string]bool{}}
}

// saw notes a mail that was loaded and saved.
func (l *look) saw(m *Message, saved SaveStatus, fresh bool) {
	key := KeyForMail(m.Source, m.Mail.MessageID)
	l.there[key] = true
	if saved == NotSaved {
		l.unclear[key] = true
		return
	}
	// The trash may hold an old version of a draft, under the Message-ID of the mail that was sent. That does not mean that the mail was deleted
	if at := path.Dir(m.SavedAt); isTrash(FolderPath(m.Layout, m.Mailbox.Path), m.TrashFolders) && !isTrash(at, m.TrashFolders) &&
		!l.index.holds(m.SavedAt, versionOf(m, key, true)) {
		return
	}
	l.note(key, sighting{mailbox: m.Mailbox.Path, savedAt: m.SavedAt, uid: imap.UID(m.UID), fresh: fresh})
}

func (l *look) note(key string, s sighting) { l.seen[key] = append(l.seen[key], s) }

// fresh: did the mail come to a folder since the last run? If not, nobody moved it in the meantime.
func (l *look) fresh(key string) bool {
	return slices.ContainsFunc(l.seen[key], func(s sighting) bool { return s.fresh })
}

// unfinished: the mails, by their folder on the server, about which this run could not decide. They have no other new number, so the next run
// has to look at them again.
func (l *look) unfinished() map[string][]uint32 {
	out := map[string][]uint32{}
	for key, list := range l.seen {
		if !l.unclear[key] && !l.left[key] {
			continue
		}
		for _, s := range list {
			if s.fresh {
				out[s.mailbox] = append(out[s.mailbox], uint32(s.uid))
			}
		}
	}
	return out
}

// What a folder of the server says about the place of a mail
type folderKind int

const (
	kindOrdinary folderKind = iota
	kindAside               // trash or spam: only if the mail is nowhere else
	kindRestored            // made by restoring: no place, but the mail is not thrown away either
	kindNone                // a view over other folders, or drafts, of which one Message-ID may stand for several versions
)

func (l *look) kinds(restored *Restored) map[string]folderKind {
	layout := layoutOf(l.folders)
	drafts, aside := folderPaths(layout, draftFolders(l.folders)), trashAndSpam(l.folders)
	out := map[string]folderKind{}
	for _, mb := range mailboxOrder(l.folders) {
		switch {
		case restored.folders[mb.path]:
			out[mb.path] = kindRestored
		case aside[mb.path]:
			out[mb.path] = kindAside
		case mb.skip || mb.rang > 0 || isDrafts(FolderPath(layout, mb.path), drafts):
			out[mb.path] = kindNone
		}
	}
	return out
}

// place: the folder of the server in which the mail lies, "" if that is not clear. savedAt: the version the index names.
func (l *look) place(key, savedAt string, layout sorter.Layout, kinds map[string]folderKind) string {
	if at, kind := l.places(key, savedAt, layout, kinds); len(at) == 1 && (kind == kindOrdinary || kind == kindAside) {
		return at[0]
	}
	return ""
}

// places: the folders of the server that say where the mail lies, and of which kind they all are. Without any it was not seen.
func (l *look) places(key, savedAt string, layout sorter.Layout, kinds map[string]folderKind) ([]string, folderKind) {
	var at [kindNone + 1]map[string]string // by the folder of the backup
	for _, s := range l.seen[key] {
		if !samePath(s.savedAt, savedAt) {
			continue
		}
		kind := kinds[s.mailbox]
		if at[kind] == nil {
			at[kind] = map[string]string{}
		}
		at[kind][pfadSchluessel(FolderPath(layout, s.mailbox))] = s.mailbox
	}
	for _, kind := range []folderKind{kindOrdinary, kindRestored, kindAside, kindNone} {
		if len(at[kind]) > 0 {
			return slices.Sorted(maps.Values(at[kind])), kind
		}
	}
	return nil, kindNone
}

// follow moves the mails that lie elsewhere on the server. It asks there once more, so the connection has to be open still.
func (l *look) follow(ctx context.Context, client Client) (count FollowCount, err error) {
	if l.still {
		return count, nil
	}
	names, err := readFolders(l.dataDir, l.account)
	if err != nil {
		return count, err
	}
	restored, err := ReadRestored(l.dataDir, l.account)
	if err != nil {
		return count, err
	}
	own, err := l.ownMoves()
	if err != nil {
		return count, err
	}
	var resorted map[string][]string
	if l.unsorted {
		if resorted, err = l.resorted(); err != nil {
			return count, err
		}
	}
	kinds := l.kinds(restored)
	drafts := folderPaths(names.Layout, draftFolders(l.folders))
	run := isoNow()
	var steps []sorter.Step
	ask := map[string][]string{} // keys by the folder of the server that belongs to the one they have in the backup
	holding := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(l.seen)) {
		e, ok := l.index.Get(key)
		at := path.Dir(e.Path)
		if !ok || !l.fresh(key) || l.unclear[key] || isDrafts(at, drafts) {
			continue
		}
		if own[key] {
			l.left[key] = true
			continue
		}
		to := l.place(key, e.Path, names.Layout, kinds)
		if to == "" || names.holds(at, to) {
			continue
		}
		if was := resorted[pfadSchluessel(e.Path)]; slices.ContainsFunc(was, func(folder string) bool { return names.holds(folder, to) }) {
			continue
		}
		steps = append(steps, sorter.Step{RunID: run, MessageID: "<" + key + ">", Source: at, Dest: to, Rule: LookRule})
		// It may lie in its old folder as well, where it is not new. Beside an ordinary folder only another one of these counts
		if _, ok := holding[at]; !ok {
			holding[at] = []string{}
			for _, f := range mailboxOrder(l.folders) {
				if !f.skip && names.holds(at, f.path) {
					holding[at] = append(holding[at], f.path)
				}
			}
		}
		for _, mailbox := range holding[at] {
			if k := kinds[mailbox]; k == kindOrdinary || k != kindNone && kinds[to] == kindAside {
				ask[mailbox] = append(ask[mailbox], key)
			}
		}
		if kinds[to] == kindAside { // a restored mail is not thrown away, although it lies in the trash as well
			for mailbox, k := range kinds {
				if k == kindRestored && !slices.Contains(holding[at], mailbox) {
					ask[mailbox] = append(ask[mailbox], key)
				}
			}
		}
	}
	stays := map[string]bool{}
	for _, mailbox := range slices.Sorted(maps.Keys(ask)) {
		there, err := client.Holds(ctx, mailbox, ask[mailbox])
		if err != nil {
			return count, err
		}
		maps.Copy(stays, there)
	}
	steps = slices.DeleteFunc(steps, func(s sorter.Step) bool { return stays[NormalizeMessageID(s.MessageID)] })
	if len(steps) == 0 || ctx.Err() != nil {
		return count, ctx.Err()
	}
	return Follow{DataDir: l.dataDir, StateDir: l.stateDir, Account: l.account, index: l.index}.take(steps)
}

// resorted: the mails that lie where they do because re-sorting put them there, by their path, with the folders they had since the mailbox last
// said where they lie. On the server they are still in one of these if nobody moved them, and following would take back every time what the rules
// did. Once the owner moves such a mail, its new place counts, and so it does with „Backup und Postfach vergleichen“ (reconcile.go).
func (l *look) resorted() (map[string][]string, error) {
	sm, err := ReadSortmap(l.dataDir, l.account)
	if err != nil {
		return nil, err
	}
	at := map[string]string{} // by key
	for key := range l.seen {
		e, _ := l.index.Get(key)
		if z, ok := sm.Current(e.Path); ok && !byServer(z.Str("rule")) && z.Str("undoOf") == "" {
			at[key] = pfadSchluessel(e.Path)
		}
	}
	out := map[string][]string{}
	if len(at) == 0 {
		return out, nil
	}
	lines, err := readJsonl(SortlogFileFor(l.dataDir, l.account)) // the sortmap does not say whose move it was
	if err != nil {
		return nil, err
	}
	for _, z := range lines {
		rel, ok := at[z.Str("key")]
		switch {
		case !ok:
		case isFollowed(z) || byServer(z.Str("rule")):
			delete(out, rel)
		default:
			out[rel] = append(out[rel], path.Dir(z.Str("from")))
		}
	}
	return out, nil
}

// ownMoves: the mails that the backup still has to follow by the log of the moves, some of them moved while this run read. Theirs is the last
// word.
func (l *look) ownMoves() (map[string]bool, error) {
	news, err := sorter.StepsSince(l.stateDir, l.account, &l.from)
	if err != nil {
		return nil, err
	}
	was, err := readFollow(l.dataDir, l.account)
	if err != nil {
		return nil, err
	}
	if was != nil {
		news.List = append(news.List, was.Open...)
	}
	own := map[string]bool{}
	for _, s := range news.List {
		own[NormalizeMessageID(s.MessageID)] = true
	}
	return own, nil
}

// take follows steps that are in no log of the moves. They are noted before the first one, with those still to come.
func (o Follow) take(steps []sorter.Step) (count FollowCount, err error) {
	followMu.Lock()
	defer followMu.Unlock()
	root, err := AccountRoot(o.DataDir, o.Account)
	if err != nil {
		return count, err
	}
	s, err := readFollow(o.DataDir, o.Account)
	if err != nil {
		return count, err
	}
	if s == nil {
		return count, &os.PathError{Op: "read", Path: FollowFileFor(o.DataDir, o.Account), Err: os.ErrNotExist} // without its place all moves ever made would follow
	}
	before := s.Open
	s.Open = slices.Concat(before, steps)
	if err := writeJSON(FollowFileFor(o.DataDir, o.Account), s); err != nil {
		return count, err
	}
	r := &FollowResult{Runs: map[string]FollowCount{}, Undone: map[string]FollowCount{}}
	open, err := o.follow(root, steps, r)
	if err != nil {
		return r.FollowCount, err
	}
	s.Open = slices.Concat(before, open)
	return r.FollowCount, writeJSON(FollowFileFor(o.DataDir, o.Account), s)
}
