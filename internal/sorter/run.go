package sorter

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/vault"
)

// Stamp wie new Date().toISOString(): Zeitstempel im Protokoll.
func Stamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

var lastRunID struct {
	sync.Mutex
	id string
}

// NewRunID: the time as the key of a run or a correction. Two within the same millisecond would be undone together, so
// the second one waits for the next.
func NewRunID() string {
	lastRunID.Lock()
	defer lastRunID.Unlock()
	id := Stamp()
	for ; id == lastRunID.id; id = Stamp() {
		time.Sleep(100 * time.Microsecond)
	}
	lastRunID.id = id
	return id
}

// ConfOf: die Sortier-Einstellung eines Kontos (sorterConf in packages/sorter/src/accounts.js).
func ConfOf(k accounts.Account) Conf {
	return Conf{Sources: k.Sorter.Sources, Since: k.Sorter.Since, FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders}
}

// NotSortedError: the method of the account does not let Mail-Tools move anything on its server.
type NotSortedError struct {
	Account string // as the interface calls it
	Method  string // the same
}

func (e *NotSortedError) Error() string {
	return lang.T("„%s“ steht auf „%s“. Auf dem Server verschiebt Mail-Tools nur mit „Postfach sortieren“. Umstellen kannst du das unter „Postfächer“.", e.Account, e.Method)
}

// MayMove: nil if every one of these accounts is sorted on the server (accounts.SortServer), as the file says right now.
func MayMove(store *accounts.Store, names ...string) error {
	for _, name := range names {
		k, err := store.Get(name)
		if err != nil {
			return err
		}
		if !k.Sorter.Enabled {
			return &NotSortedError{k.Display, k.MethodText()}
		}
	}
	return nil
}

// ConnectToSort is the only way to a connection that moves mails: running a plan, undoing it, and the single mails the owner moves. It looks at the method
// itself, whatever the caller has checked before. Everything else uses Connect, and reads.
func ConnectToSort(ctx context.Context, store *accounts.Store, name string, cred imapx.Credentials, o imapx.Options) (*IMAP, error) {
	if err := MayMove(store, name); err != nil {
		return nil, err
	}
	o.Access = imapx.Add | imapx.Move
	return Connect(ctx, cred, o)
}

// SortAccounts: the accounts sorted on the server, in the order of accounts.json (readAccounts).
func SortAccounts(store *accounts.Store) ([]accounts.Account, error) {
	list, err := store.List()
	if err != nil {
		return nil, err
	}
	var out []accounts.Account
	for _, k := range list {
		if k.Sorter.Enabled {
			out = append(out, k)
		}
	}
	return out, nil
}

// AccountNames wie accountNames: "all" sind alle Sortier-Konten, sonst das eine.
func AccountNames(store *accounts.Store, account string) ([]string, error) {
	if account != "all" {
		return []string{account}, nil
	}
	list, err := SortAccounts(store)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, k := range list {
		names = append(names, k.Name)
	}
	return names, nil
}

// LoadAccount wie loadAccount: Einstellung und Zugangsdaten. Passwort aus IMAP_PASSWORD, sonst aus dem Tresor
// (Windows Hello kann erscheinen), sonst ask(user) (nur die Kommandozeile fragt). It goes for every account: whether anything may be moved there is up to
// ConnectToSort.
func LoadAccount(store *accounts.Store, v *vault.Vault, name string, ask func(user string) (string, error)) (Conf, imapx.Credentials, error) {
	k, err := store.Get(name)
	if err != nil {
		return Conf{}, imapx.Credentials{}, err
	}
	password := os.Getenv("IMAP_PASSWORD")
	if password == "" {
		if password, _, err = v.Get(name); err != nil {
			return Conf{}, imapx.Credentials{}, err
		}
	}
	if password == "" && ask != nil {
		if password, err = ask(k.Imap.User); err != nil {
			return Conf{}, imapx.Credentials{}, err
		}
	}
	if password == "" {
		return Conf{}, imapx.Credentials{}, errors.New(lang.T("Kein Passwort fuer ") + name + lang.T(" im Tresor"))
	}
	return ConfOf(k), imapx.Credentials{Host: k.Imap.Host, Port: k.Imap.Port, User: k.Imap.User, Password: password}, nil
}

// SortResult ist das Ergebnis von SortAccount (fuer die Kommandozeile).
type SortResult struct {
	RunID          string
	Summary        Counts
	Moved          int
	Unmatched      []Mail
	Applied        bool
	Limited        bool
	CreatedFolders []string
	BodyChecked    int
	BodyLimited    bool
	Skipped        int
	Plan           *Plan
}

// SortAccount wie sortAccount: Plan und, bei apply, sofortige Ausfuehrung auf derselben Verbindung. confirm (or nil)
// sees the plan before anything moves; false leaves it at the dry run.
func SortAccount(ctx context.Context, o PlanOptions, apply bool, stateDir string, confirm func(*SortResult) bool) (*SortResult, error) {
	runID := NewRunID()
	p, err := PlanAccount(ctx, o)
	if err != nil {
		return nil, err
	}
	r := &SortResult{RunID: runID, Summary: p.Summary, Moved: p.Moved, Unmatched: p.Unmatched, Limited: p.Limited,
		CreatedFolders: p.ToCreate, BodyChecked: p.BodyChecked, BodyLimited: p.BodyLimited, Plan: p}
	if !apply || (confirm != nil && !confirm(r)) {
		return r, nil
	}
	r.Applied = true
	a, err := Apply(ctx, p, o.Client, stateDir, runID)
	if a != nil {
		r.Moved, r.Skipped, p.Found = a.Moved, a.Skipped, append(p.Found, a.CreatedFolders...)
	}
	return r, err
}

// UndoResult: how many mails the run had, how many went back, and how many cannot be found again because they have no
// Message-ID. The rest lies elsewhere by now. Mails: the Message-IDs of those that went back. Inbox: of these the ones that are in the
// inbox because the folder they came from is gone.
type UndoResult struct {
	Total    int
	Restored int
	NoID     int
	Mails    []string
	Inbox    []string
}

// UndoRun macht einen Lauf (runId aus moves.jsonl) rueckgaengig und vermerkt das in undone.jsonl, wie undoRun.
// Mails, die nicht mehr im Zielordner liegen, bleiben, wo sie sind; so do all mails of a target folder that
// is gone from the server (deleted or renamed). If the folder a mail came from is gone, it goes into the inbox; the folder is not
// created again. The mails go back in packages of moveBatch per target
// folder. Ein abgebrochener ctx wirkt nach dem laufenden Paket. The run then is not undone, and another attempt brings back the rest; undone.jsonl
// only gets a line with "partial" that names the mails that went back, for the backup (StepsSince). So it is after any error.
// onProgress (or nil) hears at the start and after each package how many mails of the run are dealt with, back or no longer there.
// In undone.jsonl, total stays what it always was, the mails with a Message-ID; ListRuns counts the others from moves.jsonl.
func UndoRun(ctx context.Context, c Client, stateDir, account, runID string, onProgress func(done, total int)) (UndoResult, error) {
	entries, noID, err := undoEntries(stateDir, account, runID)
	if err != nil {
		return UndoResult{}, err
	}
	r, broken := undoMoves(ctx, c, entries, noID, onProgress)
	if broken != nil && r.Restored == 0 {
		return r, broken
	}
	line := jsonx.NewObject().Set("account", account).Set("runId", runID).Set("at", Stamp()).
		Set("total", float64(len(entries))).Set("restored", float64(r.Restored))
	if len(r.Inbox) > 0 {
		line.Set("inbox", float64(len(r.Inbox)))
	}
	line.Set("mails", append([]string{}, r.Mails...))
	if len(r.Inbox) > 0 {
		line.Set("toInbox", r.Inbox)
	}
	if broken != nil {
		line.Set("partial", true)
	}
	err = appendLines(stateDir, undoneFile, []*jsonx.Object{line})
	return r, cmp.Or(broken, err)
}

func undoMoves(ctx context.Context, c Client, entries []*jsonx.Object, noID int, onProgress func(done, total int)) (UndoResult, error) {
	r := UndoResult{Total: len(entries) + noID, NoID: noID}
	done := 0
	progress := func(n int) {
		done += n
		if onProgress != nil {
			onProgress(done, len(entries))
		}
	}
	progress(0)
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return r, err
	}
	dests, byDest := groupBy(entries, "dest")
	for _, dest := range dests {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		if !hasFolder(folders, dest) {
			progress(len(byDest[dest]))
			continue
		}
		ids, byID := groupBy(byDest[dest], "messageId")
		found, err := c.FindIDs(ctx, dest, ids)
		if err != nil {
			return r, err
		}
		sources, back, gone := goingBack(ids, byID, found)
		if gone > 0 {
			progress(gone)
		}
		for _, source := range sources {
			to := source
			lost := !sameFolder(source, inbox) && !hasFolder(folders, source)
			if lost {
				to = inbox
			}
			for list := range slices.Chunk(back[source], moveBatch) {
				if err := ctx.Err(); err != nil {
					return r, err
				}
				uids := make([]uint32, len(list))
				var ids []string
				var unread []uint32
				for i, m := range list {
					uids[i] = m.uid
					if m.unread {
						unread = append(unread, m.uid)
					}
					if !m.extra {
						ids = append(ids, m.id)
					}
				}
				if len(unread) > 0 { // before they go: in the inbox a mail that is read may be sorted again
					if err := c.MarkUnread(ctx, dest, unread); err != nil {
						return r, err
					}
				}
				if !sameFolder(dest, to) { // the run took them out of the lost folder into the inbox: they are there already
					if err := c.Move(ctx, dest, uids, to); err != nil {
						return r, err
					}
				}
				r.Restored += len(ids)
				r.Mails = append(r.Mails, ids...)
				if lost {
					r.Inbox = append(r.Inbox, ids...)
				}
				progress(len(ids))
			}
		}
	}
	return r, nil
}

// backMail is a mail in the target folder that goes back. extra: a further copy of a mail, more than the run moved there. unread: it was, until
// it was marked as read to be moved (MoveSuggested).
type backMail struct {
	id     string
	uid    uint32
	extra  bool
	unread bool
}

// goingBack: what goes back from one target folder, by the folder it came from; gone counts the mails no longer there. Copies
// share one Message-ID and cannot be told apart, so all of them go back, but only as many count as the run moved.
func goingBack(ids []string, byID map[string][]*jsonx.Object, found map[string][]uint32) (sources []string, back map[string][]backMail, gone int) {
	back = map[string][]backMail{}
	taken := map[uint32]bool{} // a search may find a mail under two IDs, if one contains the other
	for _, id := range ids {
		moved, n := byID[id], 0
		for _, uid := range found[id] {
			if taken[uid] {
				continue
			}
			taken[uid] = true
			line := moved[min(n, len(moved)-1)]
			source := line.Str("source")
			if _, ok := back[source]; !ok {
				sources = append(sources, source)
			}
			back[source] = append(back[source], backMail{id, uid, n >= len(moved), get(line, "markedRead") == true})
			n++
		}
		gone += max(0, len(moved)-n)
	}
	return sources, back, gone
}

// groupBy: the lines by one of their fields, and its values in the order of the log.
func groupBy(lines []*jsonx.Object, field string) (keys []string, by map[string][]*jsonx.Object) {
	by = map[string][]*jsonx.Object{}
	for _, l := range lines {
		k := l.Str(field)
		if _, ok := by[k]; !ok {
			keys = append(keys, k)
		}
		by[k] = append(by[k], l)
	}
	return keys, by
}

// undoEntries: the lines of the run with a Message-ID, and how many have none (such a mail cannot be found again).
func undoEntries(stateDir, account, runID string) (out []*jsonx.Object, noID int, err error) {
	file := filepath.Join(stateDir, movesFile)
	if _, err := os.Stat(file); err != nil {
		return nil, 0, err // wie readFile(LOG) in Node: ohne Protokoll ein Fehler
	}
	all, err := readJSONL(file)
	if err != nil {
		return nil, 0, err
	}
	for _, e := range all {
		if get(e, "account") != account || get(e, "runId") != runID {
			continue
		}
		if jsonx.Truthy(get(e, "messageId")) {
			out = append(out, e)
		} else {
			noID++
		}
	}
	return out, noID, nil
}
