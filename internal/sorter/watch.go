package sorter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// What the runs remember of the folders in which rules apply (folderrules.go), in rule-folders.json beside the logs:
//
//   - Of each rule for a folder the UID from which on it applies there. A rule applies to the mails that come in after it was saved, however old
//     they are; those that were there already stay, unless the owner wants them sorted, too. A rule that says something else is a new one.
//   - The mails of such a folder with which nothing can happen any more, so that no run loads their texts again.
//   - Of the default folder the mails that wait to get older or to be read. A run that looks only at the last days still sees them.
//
// UIDs are only valid with their UIDVALIDITY. When a server gives new ones, all of that begins anew, and no mail moves for it.

const watchFile = "rule-folders.json"

// ErrWatch: without that file nobody knows which mails a rule for a folder is meant for, so nothing is sorted.
var ErrWatch = lang.Error("Die Merkliste der Ordner mit eigenen Regeln (state/sorter/rule-folders.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// Watch is what is remembered of one account. The plan changes it, Save writes it.
type Watch struct {
	account string
	folders map[string]*folderWatch // by path on the server
	base    map[string]*folderWatch // as it was read
}

type folderWatch struct {
	UIDValidity string              `json:"uidValidity,omitempty"` // empty: the folder was not there yet
	Rules       map[string]ruleMark `json:"rules,omitempty"`       // by the ID of the rule
	Done        []uint32            `json:"done,omitempty"`        // mails with which nothing can happen any more
	DoneBy      string              `json:"doneBy,omitempty"`      // by these rules
	Open        []uint32            `json:"open,omitempty"`        // mails that wait
	From        uint32              `json:"from,omitempty"`        // a default folder is sorted from this UID on; 0: all of it
}

// ruleMark: from which UID on the rule applies, as long as it says the same (Terms).
type ruleMark struct {
	Terms string `json:"terms"`
	Next  uint32 `json:"next"`
}

func (f *folderWatch) clone() *folderWatch {
	c := *f
	c.Rules = maps.Clone(f.Rules)
	return &c
}

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func termsOf(r *rules.Rule) string { return digest(r.Terms()) }

var watchMu sync.Mutex

type watches map[string]map[string]*folderWatch // by account and folder

func readWatches(stateDir string) (watches, error) {
	b, err := os.ReadFile(filepath.Join(stateDir, watchFile))
	if errors.Is(err, fs.ErrNotExist) {
		return watches{}, nil
	}
	var d struct{ Accounts watches }
	if err != nil || json.Unmarshal(b, &d) != nil {
		return nil, ErrWatch
	}
	if d.Accounts == nil {
		d.Accounts = watches{}
	}
	return d.Accounts, nil
}

func writeWatches(stateDir string, all watches) error {
	b, err := json.MarshalIndent(map[string]any{"accounts": all}, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	file := filepath.Join(stateDir, watchFile)
	if err := os.WriteFile(file+".tmp", append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// ReadWatch reads what is remembered of an account.
func ReadWatch(stateDir, account string) (*Watch, error) {
	watchMu.Lock()
	defer watchMu.Unlock()
	all, err := readWatches(stateDir)
	if err != nil {
		return nil, err
	}
	w := &Watch{account: account, folders: map[string]*folderWatch{}, base: map[string]*folderWatch{}}
	for path, f := range all[account] {
		if f != nil {
			w.folders[path], w.base[path] = f.clone(), f
		}
	}
	return w, nil
}

// Save writes what the plan changed. What the owner set meanwhile (MarkRule, MarkDefault) stays.
func (w *Watch) Save(stateDir string) error {
	watchMu.Lock()
	defer watchMu.Unlock()
	all, err := readWatches(stateDir)
	if err != nil {
		return err
	}
	now, out := all[w.account], map[string]*folderWatch{}
	for path, f := range w.folders {
		out[path] = f.clone()
	}
	none := &folderWatch{}
	for path, f := range now {
		if f == nil {
			continue
		}
		was, mine := w.base[path], out[path]
		if was == nil {
			was = none
		}
		var set []string // rules marked meanwhile
		for id, m := range f.Rules {
			if was.Rules[id] != m {
				set = append(set, id)
			}
		}
		if len(set) == 0 && f.From == was.From {
			continue
		}
		if mine == nil || len(set) > 0 && f.UIDValidity != mine.UIDValidity || f.From != was.From {
			out[path] = f.clone()
			continue
		}
		if mine.Rules == nil {
			mine.Rules = map[string]ruleMark{}
		}
		for _, id := range set {
			mine.Rules[id] = f.Rules[id]
		}
		mine.Done, mine.DoneBy = nil, ""
	}
	all[w.account] = out
	if len(out) == 0 {
		delete(all, w.account)
		if len(now) == 0 {
			return nil // nothing to remember, as with most accounts
		}
	}
	return writeWatches(stateDir, all)
}

// State of a folder on the server: how many mails it holds, and the UID the next one gets. Exists: it is there.
type State struct {
	UIDValidity string
	Mails       int
	Next        uint32
	Exists      bool
}

// change reads, changes and writes what is remembered of one folder.
func changeWatch(stateDir, account, path string, change func(*folderWatch)) error {
	watchMu.Lock()
	defer watchMu.Unlock()
	all, err := readWatches(stateDir)
	if err != nil {
		return err
	}
	if all[account] == nil {
		all[account] = map[string]*folderWatch{}
	}
	f := all[account][path]
	if f == nil {
		f = &folderWatch{}
		all[account][path] = f
	}
	change(f)
	return writeWatches(stateDir, all)
}

// MarkRule: from now on the rule applies to the mails that come into the folder, or, with all, to those that are there as well.
func MarkRule(stateDir, account, path string, r *rules.Rule, s State, all bool) error {
	return changeWatch(stateDir, account, path, func(f *folderWatch) {
		if f.UIDValidity != s.UIDValidity {
			*f = folderWatch{UIDValidity: s.UIDValidity}
		}
		if f.Rules == nil {
			f.Rules = map[string]ruleMark{}
		}
		next := max(s.Next, 1)
		if all || !s.Exists {
			next = 1
		}
		f.Rules[r.ID] = ruleMark{termsOf(r), next}
		f.Done, f.DoneBy = nil, ""
	})
}

// MarkDefault: the folder is the default folder from now on. Without all its mails of today stay where they are.
func MarkDefault(stateDir, account, path string, s State, all bool) error {
	return changeWatch(stateDir, account, path, func(f *folderWatch) {
		*f = folderWatch{UIDValidity: s.UIDValidity}
		if !all && s.Exists {
			f.From = max(s.Next, 1)
		}
	})
}

// of: what is remembered of a folder with this UIDVALIDITY; newest is the highest UID in it.
func (w *Watch) of(path, uidValidity string, newest uint32) *folderWatch {
	f := w.folders[path]
	if f == nil {
		f = &folderWatch{}
		w.folders[path] = f
	}
	switch f.UIDValidity {
	case uidValidity:
	case "": // it was not there when the rules were saved: all its mails came later
		f.UIDValidity = uidValidity
	default:
		from := f.From
		*f = folderWatch{UIDValidity: uidValidity}
		if from > 0 {
			f.From = newest + 1
		}
	}
	return f
}

// marks: from which UID on each of these rules applies; one that is not known, or that said something else, from the next mail on.
func (f *folderWatch) marks(rs []*rules.Rule, newest uint32) map[string]uint32 {
	out, now := map[string]uint32{}, map[string]ruleMark{}
	for _, r := range rs {
		m, ok := f.Rules[r.ID]
		if terms := termsOf(r); !ok || m.Terms != terms {
			m = ruleMark{terms, newest + 1}
		}
		out[r.ID], now[r.ID] = m.Next, m
	}
	f.Rules = now
	return out
}

// expect: rules apply in a folder that is not there yet, so to all mails it will ever hold.
func (w *Watch) expect(path string, rs []*rules.Rule) {
	f := &folderWatch{Rules: map[string]ruleMark{}}
	for _, r := range rs {
		f.Rules[r.ID] = ruleMark{termsOf(r), 1}
	}
	w.folders[path] = f
}

// only forgets the folders in which no rule applies any more.
func (w *Watch) only(paths []string) {
	for path := range w.folders {
		if !slices.ContainsFunc(paths, func(p string) bool { return sameFolder(p, path) }) {
			delete(w.folders, path)
		}
	}
}

// doneFor: the mails with which nothing can happen any more by these rules.
func (f *folderWatch) doneFor(by string) map[uint32]bool {
	out := map[uint32]bool{}
	if f.DoneBy == by {
		for _, uid := range f.Done {
			out[uid] = true
		}
	}
	return out
}

func rulesDigest(rs []*rules.Rule, dest func(*rules.Rule) string, marks map[string]uint32) string {
	var parts []string
	for _, r := range rs {
		parts = append(parts, r.Effect(), dest(r), strconv.FormatUint(uint64(marks[r.ID]), 10))
	}
	return digest(parts...)
}
