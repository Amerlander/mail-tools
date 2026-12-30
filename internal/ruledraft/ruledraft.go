// Package ruledraft is the draft of the rules: a copy of the rule folder that somebody changes, checks and tries before it applies, and then takes over
// or throws away. There is at most one, and it survives a restart. What it has to do with the rules is in internal/rules/draft.go.
//
//	<data folder>/rules-draft/rules/        the copy, without the versions; rules are changed here
//	<data folder>/rules-draft/draft.json    what it began with, the folders chosen for accounts, what was decided about conflicts
//	<data folder>/rules-draft/page.json     a page the assistant built about it, if the user asked for one
//	<data folder>/rules-draft/taking.json   only while it is taken over
//	<data folder>/rules-draft/supplied/     the newer supplied rules it puts in, which taking it over makes the supplied state (rules/supplied.go)
//
// Which folder of an account stands for a target is in accounts.json, not in the rules. The draft keeps its choices to itself and writes them there
// when it is taken over. Rules, cases and choices are one step then: taking.json holds how everything was, so that a program that ended in the middle
// puts it back, or finishes, when somebody next looks (Box.Open).
package ruledraft

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/versions"
)

// DirName is the folder in the data folder.
const DirName = "rules-draft"

const (
	stateFile   = "draft.json"
	takingFile  = "taking.json"
	pageFile    = "page.json"
	rulesDir    = "rules"
	suppliedDir = "supplied"
)

// Box holds the draft of a data folder.
type Box struct {
	Dir      string // <data folder>/rules-draft
	Rules    func() rules.Source
	Accounts *accounts.Store

	mu sync.Mutex
}

// Choice is the folder an account gets for a target.
type Choice struct {
	Path string `json:"path"`          // empty: the one the rules name
	New  bool   `json:"new,omitempty"` // created with the first mail
	Was  string `json:"was"`           // what the account had when this was chosen
}

type state struct {
	Base      versions.ID                  `json:"base"`
	CreatedAt time.Time                    `json:"createdAt"`
	Edited    map[string]string            `json:"edited,omitempty"`    // rules.DraftFiles
	Folders   map[string]map[string]Choice `json:"folders,omitempty"`   // account -> key of the target
	Decided   map[string]string            `json:"decided,omitempty"`   // rules.Conflict.ID -> which side
	Answered  map[string]string            `json:"answered,omitempty"`  // questions of Mail-Tools about the accounts -> the answer
	ByHand    []string                     `json:"byHand,omitempty"`    // what the user changed in the interface since the assistant last worked, for it
	Suggested map[string][]string          `json:"suggested,omitempty"` // account -> keys of the targets Mail-Tools has looked for a folder for (Suggest)
	Newer     bool                         `json:"newer,omitempty"`     // it was begun to look at newer supplied rules (StartNewer)
}

// Draft is the draft as it was when it was opened.
type Draft struct {
	state
	Dir      string // the copy of the rules
	Supplied string // the folder with the supplied rules that taking it over makes the supplied state; empty: that stays

	source rules.Source
}

// taking is the journal of a take-over.
type taking struct {
	Tip      versions.ID          `json:"tip"`
	Title    string               `json:"title"`
	Files    []rules.Written      `json:"files"`
	Accounts map[string][2]choice `json:"accounts"` // before and after
	Done     bool                 `json:"done"`
}

type choice = accounts.FolderChoice

// ErrNone: there is no draft (any more).
var ErrNone = lang.Error("Den Entwurf gibt es nicht mehr. Seite neu laden.")

// ErrOpen: there is one already.
var ErrOpen = lang.Error("Es gibt schon einen Entwurf. Erst übernehmen oder verwerfen, dann lässt sich ein neuer beginnen.")

func (b *Box) file(name string) string { return filepath.Join(b.Dir, name) }

// Start makes a draft from the rule folder as it lies there.
func (b *Box) Start() error { return b.start(rules.Source.ForDraft, false) }

// StartSupplied makes one from the supplied rules, with everything the user added to them.
func (b *Box) StartSupplied() error { return b.start(rules.Source.ForDraftSupplied, false) }

// StartNewer makes one that puts the newer supplied rules in.
func (b *Box) StartNewer() error { return b.start(rules.Source.ForDraftNewer, true) }

func (b *Box) start(files func(rules.Source) (*rules.DraftFiles, error), newer bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d, err := b.open(); err != nil || d != nil {
		if err == nil {
			err = ErrOpen
		}
		return err
	}
	from, err := files(b.Rules())
	if err != nil {
		return err
	}
	fresh := b.Dir + ".neu-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	defer os.RemoveAll(fresh)
	for dir, files := range map[string]map[string][]byte{rulesDir: from.Files, suppliedDir: from.Supplied} {
		for name, text := range files {
			file := filepath.Join(fresh, dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(file, text, 0o644); err != nil {
				return err
			}
		}
	}
	if err := writeJSON(filepath.Join(fresh, stateFile), state{Base: from.Base, CreatedAt: time.Now().UTC(), Edited: from.Edited, Newer: newer}); err != nil {
		return err
	}
	return versions.Rename(fresh, b.Dir)
}

// Open gives the draft; nil: there is none.
func (b *Box) Open() (*Draft, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.open()
}

func (b *Box) open() (*Draft, error) {
	if done, err := b.recover(); err != nil || done {
		return nil, err
	}
	raw, err := os.ReadFile(b.file(stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	d := &Draft{Dir: b.file(rulesDir), source: b.Rules()}
	if err == nil {
		err = json.Unmarshal(raw, &d.state)
	}
	if err != nil {
		return nil, lang.Errorf("Der Entwurf in %s lässt sich nicht lesen: %w", b.Dir, err)
	}
	if _, err := os.Lstat(b.file(suppliedDir)); err == nil {
		d.Supplied = b.file(suppliedDir)
	}
	return d, nil
}

// Discard throws the draft away.
func (b *Box) Discard() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.recover() // whatever it says, the draft is to go
	return b.remove()
}

// remove gives the folder another name first, so that there is never half a draft.
func (b *Box) remove() error {
	if _, err := os.Lstat(b.Dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	gone := b.Dir + ".weg-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := versions.Rename(b.Dir, gone); err != nil {
		return lang.Errorf("Der Ordner %s lässt sich nicht löschen, vermutlich hat ein Programm noch etwas daraus offen: %w", b.Dir, err)
	}
	old, _ := filepath.Glob(b.Dir + ".*-*") // also what an earlier time left
	for _, dir := range append(old, gone) {
		os.RemoveAll(dir)
	}
	return nil
}

// change alters draft.json.
func (b *Box) change(fn func(*Draft) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, err := b.open()
	if err == nil && d == nil {
		err = ErrNone
	}
	if err != nil {
		return err
	}
	if err := fn(d); err != nil {
		return err
	}
	return writeJSON(b.file(stateFile), d.state)
}

// Decide says which side of a conflict counts, rules.TakeDraft or rules.TakeNow.
func (b *Box) Decide(id, take string) error {
	if take != rules.TakeDraft && take != rules.TakeNow {
		return lang.Errorf("Unbekannte Entscheidung „%s“.", take)
	}
	return b.change(func(d *Draft) error {
		d.Decided = put(d.Decided, id, take)
		return nil
	})
}

// Answer notes the answer to a question, so that it is not asked again.
func (b *Box) Answer(id, take string) error {
	return b.change(func(d *Draft) error {
		d.Answered = put(d.Answered, id, take)
		return nil
	})
}

// Note keeps what the user changed by hand until the assistant has read it (NotesRead).
func (b *Box) Note(text string) error {
	return b.change(func(d *Draft) error {
		d.ByHand = append(d.ByHand, text)
		return nil
	})
}

// NotesRead drops the first n notes.
func (b *Box) NotesRead(n int) error {
	return b.change(func(d *Draft) error {
		d.ByHand = d.ByHand[min(n, len(d.ByHand)):]
		return nil
	})
}

// PutPage keeps a page about the draft beside it; it goes with the draft. created: CreatedAt of the one it is about.
func (b *Box) PutPage(created time.Time, page any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, err := b.open()
	if err != nil {
		return err
	}
	if d == nil || !d.CreatedAt.Equal(created) {
		return ErrNone
	}
	return writeJSON(b.file(pageFile), page)
}

// Page reads it; false: there is none. One that cannot be read counts as none, it can be built anew.
func (b *Box) Page(page any) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, err := os.ReadFile(b.file(pageFile))
	return err == nil && json.Unmarshal(raw, page) == nil
}

// Edit changes the files of the draft. fn gets the rules as they would apply and says in a sentence what it did, for the assistant.
func (b *Box) Edit(fn func(t *rules.Tried, dir string) (note string, err error)) error {
	return b.change(func(d *Draft) error {
		t, err := d.source.TryDraft(d.Dir, d.Base, d.Decided)
		if err != nil {
			return err
		}
		note, err := fn(t, d.Dir)
		if err != nil {
			return err
		}
		if note != "" { // empty: the assistant itself did it
			d.ByHand = append(d.ByHand, note)
		}
		// The folders chosen for a target that is gone go with it
		if t, err = d.source.TryDraft(d.Dir, d.Base, d.Decided); err != nil || t.Problems != nil {
			return err
		}
		folders, err := t.Source.Folders()
		if err != nil {
			return err
		}
		for _, mine := range d.Folders {
			maps.DeleteFunc(mine, func(key string, _ Choice) bool { _, ok := folders.Get(key); return !ok })
		}
		for name, keys := range d.Suggested {
			d.Suggested[name] = slices.DeleteFunc(keys, func(key string) bool { _, ok := folders.Get(key); return !ok })
		}
		return nil
	})
}

func put[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = map[string]V{}
	}
	m[k] = v
	return m
}

// Choose keeps the folders chosen for an account. now: its settings, wanted: With(now) with the new choice.
func (b *Box) Choose(now accounts.Account, wanted choice) error {
	return b.change(func(d *Draft) error { d.choose(now, wanted); return nil })
}

// Suggest is Choose for what Mail-Tools found itself. keys: the targets it has looked for, with or without a folder that fits, so that it does so only once
// and what the user chooses instead stays.
func (b *Box) Suggest(now accounts.Account, wanted choice, keys []string) error {
	return b.change(func(d *Draft) error {
		d.choose(now, wanted)
		d.Suggested = put(d.Suggested, now.Name, append(slices.Clone(d.Suggested[now.Name]), keys...))
		return nil
	})
}

func (d *Draft) choose(now accounts.Account, wanted choice) {
	before := d.With(now).Sorter.FolderPaths
	mine := maps.Clone(d.Folders[now.Name])
	for _, key := range keysOf(before, wanted.FolderPaths, now.Sorter.FolderPaths) {
		path, was := wanted.FolderPaths.Str(key), now.Sorter.FolderPaths.Str(key)
		switch {
		case path == before.Str(key): // not touched now, so what is known about it stays
		case path == was:
			delete(mine, key)
		default:
			mine = put(mine, key, Choice{path, slices.Contains(wanted.NewFolders, path), was})
		}
	}
	d.Folders = put(d.Folders, now.Name, mine)
	if len(mine) == 0 {
		delete(d.Folders, now.Name)
	}
}

func keysOf(all ...*jsonx.Object) (out []string) {
	for _, o := range all {
		for _, k := range o.Keys() {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// FolderChange is a choice of the draft that is not what the account has.
type FolderChange struct {
	Account   string
	Key       string
	Path, Now string // empty: as the rules say
	New       bool
	Conflict  *rules.Conflict // the account was changed meanwhile, to Now; the paths are its sides
}

// folders: the choices of the draft for this account that change something.
func (d *Draft) folders(k accounts.Account) (out []FolderChange) {
	mine := d.Folders[k.Name]
	for _, key := range slices.Sorted(maps.Keys(mine)) {
		c := mine[key]
		x := FolderChange{Account: k.Name, Key: key, Path: c.Path, Now: k.Sorter.FolderPaths.Str(key), New: c.New}
		if x.Now == x.Path {
			continue
		}
		if x.Now != c.Was {
			id := rules.ConflictID("folder|"+k.Name, x.Path, x.Now)
			x.Conflict = &rules.Conflict{ID: id, File: "accounts.json", What: lang.T("Ordner im Postfach"), Name: key, Draft: x.Path, Now: x.Now, Take: d.Decided[id]}
		}
		out = append(out, x)
	}
	return out
}

// With is the account with the folders of the draft.
func (d *Draft) With(k accounts.Account) accounts.Account {
	c := choice{FolderPaths: jsonx.NewObject(), NewFolders: slices.Clone(k.Sorter.NewFolders)}
	set := map[string]FolderChange{}
	for _, x := range d.folders(k) {
		if x.Conflict == nil || x.Conflict.Take != rules.TakeNow {
			set[x.Key] = x
		}
	}
	for _, key := range k.Sorter.FolderPaths.Keys() {
		if _, ok := set[key]; !ok {
			v, _ := k.Sorter.FolderPaths.Get(key)
			c.FolderPaths.Set(key, v)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(set)) {
		if x := set[key]; x.Path != "" {
			c.FolderPaths.Set(key, x.Path)
			if x.New && !slices.Contains(c.NewFolders, x.Path) {
				c.NewFolders = append(c.NewFolders, x.Path)
			}
		}
	}
	c.NewFolders = slices.DeleteFunc(c.NewFolders, func(path string) bool {
		return !slices.ContainsFunc(c.FolderPaths.Keys(), func(key string) bool { return c.FolderPaths.Str(key) == path })
	})
	k.Sorter.FolderPaths, k.Sorter.NewFolders = c.FolderPaths, c.NewFolders
	return k
}

// Tried is the draft put together with what applies.
type Tried struct {
	*rules.Tried
	Folders []FolderChange
	Token   string // names what this shows, for TakeOver
}

// Try checks the draft as it is now.
func (d *Draft) Try(list []accounts.Account) (*Tried, error) {
	t, err := d.source.TryDraft(d.Dir, d.Base, d.Decided)
	if err != nil {
		return nil, err
	}
	out := &Tried{Tried: t}
	for _, k := range list {
		out.Folders = append(out.Folders, d.folders(k)...)
	}
	all, err := json.Marshal([]any{t.Token, out.Folders})
	if err != nil {
		return nil, err
	}
	out.Token = rules.TextSum(all)
	return out, nil
}

// Any: taking the draft over would change something.
func (t *Tried) Any() bool { return len(t.Changes) > 0 || len(t.Folders) > 0 }

// Offers: where the newer supplied rules have something better than what the user changed or deleted. None for a draft that began otherwise.
func (d *Draft) Offers(t *Tried) ([]rules.Offer, error) {
	if !d.Newer || d.Supplied == "" {
		return nil, nil
	}
	return t.Tried.Offers(d.Supplied, d.Base)
}

// Take chooses between the two sides of an offer. note says what was done, empty: nothing was to do.
func (b *Box) Take(id string, on bool, note func(rules.Offer) string) error {
	d, err := b.Open()
	if err == nil && (d == nil || !d.Newer || d.Supplied == "") {
		err = ErrNone
	}
	if err != nil {
		return err
	}
	return b.Edit(func(t *rules.Tried, dir string) (string, error) {
		o, changed, err := t.Take(dir, d.Supplied, d.Base, id, on)
		if err != nil || !changed {
			return "", err
		}
		return note(o), nil
	})
}

// TakeOver makes the draft apply, all of it or nothing, and it is gone then. token: Tried.Token of what was looked at. title is that of the
// new version; empty: only folders of accounts were to change.
func (b *Box) TakeOver(token string) (title string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, err := b.open()
	if err == nil && d == nil {
		err = ErrNone
	}
	if err != nil {
		return "", err
	}
	list, err := b.Accounts.List()
	if err != nil {
		return "", err
	}
	t, err := d.Try(list)
	if err != nil {
		return "", err
	}
	if t.Token != token {
		return "", rules.ErrDraftChanged
	}
	if !t.Any() && d.Supplied == "" { // else the user has looked at newer supplied rules and keeps their own, which is worth remembering
		return "", &rules.InputError{Msg: lang.T("Der Entwurf ändert nichts.")}
	}
	if slices.ContainsFunc(t.Folders, func(x FolderChange) bool { return x.Conflict != nil && x.Conflict.Take == "" }) {
		return "", &rules.InputError{Msg: lang.T("Ein Postfach hat inzwischen einen anderen Ordner bekommen als im Entwurf. Bitte erst entscheiden, was gelten soll.")}
	}
	j := taking{Tip: t.Tip(), Accounts: map[string][2]choice{}}
	title, err = d.source.TakeOverDraft(d.Dir, d.Base, d.Supplied, d.Decided, d.Edited, t.Tried.Token, func(files []rules.Written, title string) (func(), error) {
		j.Files, j.Title = files, title
		for _, k := range list {
			if len(d.folders(k)) > 0 {
				after := d.With(k).Sorter
				j.Accounts[k.Name] = [2]choice{{FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders}, {FolderPaths: after.FolderPaths, NewFolders: after.NewFolders}}
			}
		}
		if err := writeJSON(b.file(takingFile), j); err != nil {
			return nil, err
		}
		back := func() {
			if b.accounts(j, 1, 0) == nil {
				os.Remove(b.file(takingFile))
			}
		}
		if err := b.accounts(j, 0, 1); err != nil {
			back()
			return nil, err
		}
		return back, nil
	})
	if err != nil {
		return "", err
	}
	j.Done = true
	if err := b.remove(); err != nil { // it applies already, so this is no failure: the next look tries again
		writeJSON(b.file(takingFile), j)
	}
	return title, nil
}

// accounts takes the folders of the accounts from one side of the journal to the other. One that somebody changed since keeps that.
func (b *Box) accounts(j taking, from, to int) error {
	if len(j.Accounts) == 0 {
		return nil
	}
	var changed string
	err := b.Accounts.Choose(func(k accounts.Account) (choice, bool) {
		c, ok := j.Accounts[k.Name]
		if !ok || equal(c[to], choice{FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders}) {
			return choice{}, false
		}
		if !equal(c[from], choice{FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders}) {
			changed = k.Display
			return choice{}, false
		}
		return c[to], true
	})
	if err == nil && changed != "" && to == 1 {
		err = rules.ErrDraftChanged
	}
	return err
}

func equal(a, b choice) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// recover finishes or takes back a take-over that was cut off. done: the draft applies, so there is none any more.
func (b *Box) recover() (done bool, err error) {
	raw, err := os.ReadFile(b.file(takingFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	var j taking
	if err != nil || json.Unmarshal(raw, &j) != nil { // cut off while it was written, before anything else was
		return false, os.Remove(b.file(takingFile))
	}
	if j.Done || j.Title != "" && b.Rules().TookDraft(j.Tip, j.Title) {
		b.remove()
		return true, nil
	}
	if err := errors.Join(b.accounts(j, 1, 0), b.Rules().PutBack(j.Files)); err != nil {
		return false, lang.Errorf("Das Übernehmen des Entwurfs wurde unterbrochen und lässt sich nicht zurücknehmen: %w", err)
	}
	return false, os.Remove(b.file(takingFile))
}

func writeJSON(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return versions.Rename(tmp, file)
}
