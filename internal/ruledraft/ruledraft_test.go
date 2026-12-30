package ruledraft

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
)

type home struct {
	*testing.T
	dir string
	*Box
}

func newHome(t *testing.T) home { return homeOf(t, mailtools.Rules) }

// homeOf is an installation that began with these supplied rules.
func homeOf(t *testing.T, supplied fs.FS) home {
	t.Helper()
	dir := t.TempDir()
	if _, err := rules.Create(dir, supplied, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	store := accounts.Open(dir)
	for _, user := range []string{"info@hof.example", "privat@hof.example"} {
		if _, err := store.Add(accounts.NewInput{User: user, Host: "imap.hof.example", Method: accounts.SortServer}); err != nil {
			t.Fatal(err)
		}
	}
	return home{t, dir, &Box{Dir: filepath.Join(dir, DirName), Accounts: store,
		Rules: func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }}}
}

const info = "info_hof.example"

func (h home) account(name string) accounts.Account {
	h.Helper()
	k, err := h.Accounts.Get(name)
	if err != nil {
		h.Fatal(err)
	}
	return k
}

func (h home) opened() *Draft {
	h.Helper()
	d, err := h.Open()
	if err != nil || d == nil {
		h.Fatalf("draft: %v %v", d, err)
	}
	return d
}

func (h home) tried() *Tried {
	h.Helper()
	list, _ := h.Accounts.List()
	t, err := h.opened().Try(list)
	if err != nil {
		h.Fatal(err)
	}
	return t
}

// begin starts a draft that sends the mails of kurse@hof.example to a new folder.
func (h home) begin() {
	h.Helper()
	if err := h.Start(); err != nil {
		h.Fatal(err)
	}
	h.replace(rules.FoldersFile, `"folders": [`, `"folders": [{ "key": "kurse", "path": ["Kurse"], "icon": "buch", "color": "tuerkis" },`)
	h.replace(rules.FoldersFile, `"folders": ["lesen"]`, `"folders": ["lesen", "kurse"]`)
	os.WriteFile(filepath.Join(h.Dir, "rules", "common", "05-kurse.json"),
		[]byte(`{ "rules": [{ "id": "kurse", "folder": "kurse", "when": { "from": "kurse@hof.example" } }] }`), 0o644)
}

func (h home) replace(name, old, new string) {
	h.Helper()
	file := filepath.Join(h.Dir, "rules", filepath.FromSlash(name))
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), old) {
		h.Fatalf("%s has no %q", name, old)
	}
	os.WriteFile(file, []byte(strings.Replace(string(b), old, new, 1)), 0o644)
}

// choose gives the account another folder in the draft; folder "" is the one the rules name.
func (h home) choose(name, key, folder string, isNew bool) {
	h.Helper()
	now := h.account(name)
	k := h.opened().With(now)
	k.Sorter.FolderPaths = clone(k.Sorter.FolderPaths, key)
	if folder != "" {
		k.Sorter.FolderPaths.Set(key, folder)
	}
	if isNew {
		k.Sorter.NewFolders = append(slices.Clone(k.Sorter.NewFolders), folder)
	}
	if err := h.Choose(now, choice{FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders}); err != nil {
		h.Fatal(err)
	}
}

func clone(o *jsonx.Object, without string) *jsonx.Object {
	out := jsonx.NewObject()
	for _, k := range o.Keys() {
		if v, _ := o.Get(k); k != without {
			out.Set(k, v)
		}
	}
	return out
}

func (h home) set(name, key, folder string) {
	h.Helper()
	paths := clone(h.account(name).Sorter.FolderPaths, key)
	paths.Set(key, folder)
	if _, err := h.Accounts.Update(name, accounts.Patch{Sorter: &accounts.SorterPatch{FolderPaths: paths}}); err != nil {
		h.Fatal(err)
	}
}

func (h home) goes() bool {
	h.Helper()
	rs, err := h.Rules().Load("")
	if err != nil {
		h.Fatal(err)
	}
	r := rules.Classify(rs, &rules.Message{From: "kurse@hof.example"}, "INBOX")
	return r != nil && r.Folder == "kurse"
}

// tree is everything in the data folder but the versions, to compare.
func (h home) tree() string {
	var out []string
	filepath.WalkDir(h.dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			out = append(out, p+rules.TextSum(b))
		}
		return err
	})
	return strings.Join(out, "\n")
}

// One at a time, it survives a restart, and thrown away it leaves no trace.
func TestDiscard(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	before := h.tree()
	h.begin()
	h.choose(info, "kurse", "Kurse und Termine", true)
	if err := h.Start(); !errors.Is(err, ErrOpen) {
		t.Errorf("a second one: %v", err)
	}
	h.Box = &Box{Dir: h.Dir, Rules: h.Rules, Accounts: h.Accounts} // as after a restart
	x := h.tried()
	if len(x.Folders) != 1 || x.Folders[0].Path != "Kurse und Termine" || !x.Folders[0].New || x.Problems != nil || len(x.Changes) != 3 {
		t.Fatalf("%+v", x)
	}
	if h.goes() || h.account(info).Sorter.FolderPaths.Len() != 0 {
		t.Error("it applies already")
	}
	if err := h.Discard(); err != nil {
		t.Fatal(err)
	}
	if d, err := h.Open(); d != nil || err != nil || h.tree() != before {
		t.Errorf("a trace is left: %v %v", d, err)
	}
	if err := h.Start(); err != nil {
		t.Errorf("another one: %v", err)
	}
}

// Rules and the folders of the accounts apply together.
func TestTakeOver(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.begin()
	h.choose(info, "kurse", "Kurse und Termine", true)
	h.set(info, "lesen", "Rundbriefe") // meanwhile, something else
	if _, err := h.TakeOver("old"); !errors.Is(err, rules.ErrDraftChanged) {
		t.Errorf("with an old token: %v", err)
	}
	title, err := h.TakeOver(h.tried().Token)
	if err != nil || !strings.HasPrefix(title, "Entwurf: Ordner „Kurse“ neu") {
		t.Fatalf("%q %v", title, err)
	}
	z := h.account(info).Sorter
	if !h.goes() || z.FolderPaths.Str("kurse") != "Kurse und Termine" || z.FolderPaths.Str("lesen") != "Rundbriefe" || !slices.Contains(z.NewFolders, "Kurse und Termine") {
		t.Errorf("after taking over: %v %+v", h.goes(), z)
	}
	if d, err := h.Open(); d != nil || err != nil {
		t.Errorf("the draft is still there: %v %v", d, err)
	}
}

// Only folders of accounts were chosen: no version, but they apply.
func TestTakeOverFoldersOnly(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.TakeOver(h.tried().Token); err == nil {
		t.Error("took over a draft that changes nothing")
	}
	h.choose(info, "lesen", "Rundbriefe", false)
	if title, err := h.TakeOver(h.tried().Token); err != nil || title != "" {
		t.Fatalf("%q %v", title, err)
	}
	if got := h.account(info).Sorter.FolderPaths.Str("lesen"); got != "Rundbriefe" {
		t.Errorf("folder %q", got)
	}
}

// The folder of an account was chosen in the draft and, meanwhile, another one in the settings.
func TestFolderConflict(t *testing.T) {
	t.Parallel()
	for take, want := range map[string]string{rules.TakeDraft: "Rundbriefe", rules.TakeNow: "Zeitung"} {
		h := newHome(t)
		h.begin()
		h.choose(info, "lesen", "Rundbriefe", false)
		h.set(info, "lesen", "Zeitung")
		h.choose(info, "kurse", "Termine", false) // another choice leaves the conflict alone
		x := h.tried()
		i := slices.IndexFunc(x.Folders, func(f FolderChange) bool { return f.Key == "lesen" })
		if i < 0 || x.Folders[i].Conflict == nil {
			t.Fatalf("no conflict: %+v", x.Folders)
		}
		if _, err := h.TakeOver(x.Token); err == nil {
			t.Fatal("taken over undecided")
		}
		if err := h.Decide(x.Folders[i].Conflict.ID, take); err != nil {
			t.Fatal(err)
		}
		if _, err := h.TakeOver(h.tried().Token); err != nil {
			t.Fatal(err)
		}
		if got := h.account(info).Sorter.FolderPaths.Str("lesen"); got != want {
			t.Errorf("%s: %q, want %q", take, got, want)
		}
	}
}

// The program ended in the middle of taking over: the next look puts everything back, or finishes.
func TestCutOff(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.begin()
	h.choose(info, "kurse", "Termine", true)
	d := h.opened()
	list, _ := h.Accounts.List()
	x, _ := d.Try(list)

	// everything written but the version
	j := taking{Tip: x.Tip(), Title: "Entwurf: Kurse", Accounts: map[string][2]choice{info: {
		{FolderPaths: h.account(info).Sorter.FolderPaths}, {FolderPaths: jsonx.NewObject().Set("kurse", "Termine"), NewFolders: []string{"Termine"}}}}}
	file := filepath.Join(h.dir, "rules", "common", "05-kurse.json")
	j.Files = []rules.Written{{File: "common/05-kurse.json", After: []byte("{}")}}
	os.WriteFile(file, []byte("{}"), 0o644)
	if err := h.accounts(j, 0, 1); err != nil || h.account(info).Sorter.FolderPaths.Str("kurse") != "Termine" {
		t.Fatalf("%v", err)
	}
	b, _ := json.Marshal(j)
	os.WriteFile(h.file(takingFile), b, 0o644)
	if h.opened(); h.account(info).Sorter.FolderPaths.Len() != 0 {
		t.Error("the folder of the account stays without its rule")
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the file stays")
	}

	// the version is there, only the draft is left
	if _, err := h.TakeOver(h.tried().Token); err != nil {
		t.Fatal(err)
	}
	history, _ := h.Rules().History()
	os.MkdirAll(filepath.Join(h.Dir, "rules"), 0o755)
	b, _ = json.Marshal(taking{Tip: x.Tip(), Title: history.Versions[0].Title, Accounts: map[string][2]choice{}})
	os.WriteFile(h.file(takingFile), b, 0o644)
	if d, err := h.Open(); d != nil || err != nil || !h.goes() || h.account(info).Sorter.FolderPaths.Str("kurse") != "Termine" {
		t.Errorf("not finished: %v %v", d, err)
	}
	if _, err := os.Stat(h.Dir); err == nil {
		t.Error("the folder of the draft is left")
	}
}
