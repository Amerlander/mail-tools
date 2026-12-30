// Package versions keeps the history of a folder as an ordinary Git repository, without Git being installed (go-git). It knows
// nothing about what the files mean.
//
// Only one branch counts (Branch). Whoever has Git can work in the folder beside it: a commit there is a version like any
// other. So this package keeps to Git's own way of locking (<file>.lock, then rename), never runs a hook, never
// rewrites the history and leaves alone what somebody has staged.
//
// Which version applies is a reference of its own (Applied), because the newest commit need not be the one: it may not have
// passed the check of whoever uses the folder.
package versions

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

const (
	// Branch is the only branch whose commits count.
	Branch = "main"

	branchRef  = "refs/heads/" + Branch
	appliedRef = "refs/mail-tools/applied"
	indexTodo  = "mail-tools-index.json" // in .git: what could not be entered into the index yet, because Git was busy
)

// ID names a version: the hash of its commit. Empty: none.
type ID string

func (id ID) hash() plumbing.Hash { return plumbing.NewHash(string(id)) }

func idOf(h plumbing.Hash) ID {
	if h.IsZero() {
		return ""
	}
	return ID(h.String())
}

// ErrMoved: somebody else made a version meanwhile. Look again and repeat.
var ErrMoved = lang.Error("In dem Ordner ist inzwischen eine neue Version entstanden.")

// Repo is the history of one folder.
type Repo struct {
	dir string // the folder
	git string // its .git
	st  *filesystem.Storage
}

// Exists: the folder has a history.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// Open opens the history of a folder.
func Open(dir string) (*Repo, error) {
	git := filepath.Join(dir, ".git")
	fi, err := os.Stat(git)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() { // of a worktree or a submodule: the history is somewhere else
		return nil, lang.Errorf("%s ist kein eigenes Git-Repository", dir)
	}
	return &Repo{dir, git, filesystem.NewStorage(osfs.New(git), cache.NewObjectLRU(8*cache.MiByte))}, nil
}

// Init starts the history of a folder that has none. There is no version yet.
func Init(dir string) (*Repo, error) {
	git := filepath.Join(dir, ".git")
	if _, err := os.Stat(git); err == nil {
		return nil, lang.Errorf("%s gibt es schon", git)
	}
	for _, d := range []string{"objects/info", "objects/pack", "refs/heads", "refs/tags", "hooks", "info"} {
		if err := os.MkdirAll(filepath.Join(git, filepath.FromSlash(d)), 0o755); err != nil {
			return nil, err
		}
	}
	config := "[core]\n\trepositoryformatversion = 0\n\tfilemode = false\n\tbare = false\n\tlogallrefupdates = true\n\tautocrlf = false\n"
	if runtime.GOOS != "linux" {
		config += "\tignorecase = true\n"
	}
	if err := os.WriteFile(filepath.Join(git, "config"), []byte(config), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: "+branchRef+"\n"), 0o644); err != nil {
		return nil, err
	}
	return Open(dir)
}

// ref reads a reference, empty if there is none.
func (r *Repo) ref(name string) (ID, error) {
	x, err := r.st.Reference(plumbing.ReferenceName(name))
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if x.Type() != plumbing.HashReference {
		return "", lang.Errorf("%s verweist auf %s", name, x.Target())
	}
	return idOf(x.Hash()), nil
}

// Tip is the newest version, on Branch.
func (r *Repo) Tip() (ID, error) {
	id, err := r.ref(branchRef)
	if err == nil && id == "" {
		err = lang.Errorf("der Zweig „%s“ fehlt", Branch)
	}
	return id, err
}

// State changes whenever Tip or Applied may have: a look at a few small files, where opening the folder costs several
// milliseconds. Empty: open it.
func State(dir string) string {
	git := filepath.Join(dir, ".git")
	if _, err := os.Lstat(filepath.Join(git, indexTodo)); !errors.Is(err, fs.ErrNotExist) {
		return "" // CatchUp has something to do
	}
	var s strings.Builder
	for _, ref := range []string{branchRef, appliedRef} {
		b, err := os.ReadFile(filepath.Join(git, filepath.FromSlash(ref)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		fmt.Fprintf(&s, "%s\x00", b)
	}
	if fi, err := os.Stat(filepath.Join(git, "packed-refs")); err == nil {
		fmt.Fprintf(&s, "%d %d", fi.Size(), fi.ModTime().UnixNano())
	} else if !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return s.String()
}

// Applied is the version that applies, empty if nobody has said so yet.
func (r *Repo) Applied() (ID, error) { return r.ref(appliedRef) }

// SetApplied says which version applies.
func (r *Repo) SetApplied(id ID) error {
	unlock, err := r.lock(appliedRef)
	if err != nil {
		return err
	}
	return unlock(id)
}

// CheckedOut: what the files in the folder belong to. here: to Branch; else name says to what instead.
func (r *Repo) CheckedOut() (here bool, name string) {
	x, err := r.st.Reference(plumbing.HEAD)
	switch {
	case err != nil:
		return false, "?"
	case x.Type() == plumbing.SymbolicReference:
		return x.Target() == branchRef, x.Target().Short()
	}
	return false, x.Hash().String()[:7]
}

type blob struct {
	mode filemode.FileMode
	hash plumbing.Hash
}

// tree lists everything in a version: path -> blob, or what else can stand in a tree (a submodule).
func (r *Repo) tree(id ID) (map[string]blob, error) {
	c, err := object.GetCommit(r.st, id.hash())
	if err != nil {
		return nil, fmt.Errorf("Version %.7s: %w", id, err)
	}
	out := map[string]blob{}
	var walk func(h plumbing.Hash, dir string) error
	walk = func(h plumbing.Hash, dir string) error {
		t, err := object.GetTree(r.st, h)
		if err != nil {
			return fmt.Errorf("Version %.7s: %w", id, err)
		}
		for _, e := range t.Entries {
			p := path.Join(dir, e.Name)
			if e.Mode == filemode.Dir {
				if err := walk(e.Hash, p); err != nil {
					return err
				}
				continue
			}
			out[p] = blob{e.Mode, e.Hash}
		}
		return nil
	}
	return out, walk(c.TreeHash, "")
}

func (r *Repo) read(h plumbing.Hash) ([]byte, error) {
	o, err := r.st.EncodedObject(plumbing.BlobObject, h)
	if err != nil {
		return nil, err
	}
	rd, err := o.Reader()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	return io.ReadAll(rd)
}

// Files are the files of a version that want takes, as they were committed.
func (r *Repo) Files(id ID, want func(path string) bool) (map[string][]byte, error) {
	tree, err := r.tree(id)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for p, b := range tree {
		if !want(p) || b.mode == filemode.Submodule {
			continue
		}
		if out[p], err = r.read(b.hash); err != nil {
			return nil, lang.Errorf("%s in Version %.7s: %w", p, id, err)
		}
	}
	return out, nil
}

// Version is one entry of the history.
type Version struct {
	ID    ID
	At    time.Time
	Title string // first line of the message
	Took  ID     // what was merged into it (its second parent), empty: nothing
}

// Log lists the versions from id back, newest first, at most max of them. Where branches were merged it follows Branch.
func (r *Repo) Log(id ID, max int) ([]Version, error) {
	var out []Version
	for id != "" && len(out) < max {
		c, err := object.GetCommit(r.st, id.hash())
		if err != nil {
			return out, fmt.Errorf("Version %.7s: %w", id, err)
		}
		title, _, _ := strings.Cut(strings.TrimSpace(c.Message), "\n")
		v := Version{ID: id, At: c.Committer.When, Title: strings.TrimSpace(title)}
		id = ""
		if len(c.ParentHashes) > 0 {
			id = idOf(c.ParentHashes[0])
		}
		if len(c.ParentHashes) > 1 {
			v.Took = idOf(c.ParentHashes[1])
		}
		out = append(out, v)
	}
	return out, nil
}

// Snapshot keeps files as a commit of their own, beside Branch and without anything before it. Only a version that takes it (CommitTaking)
// keeps it from being cleaned up by Git one day.
func (r *Repo) Snapshot(files map[string][]byte, title string) (ID, error) {
	tree := map[string]blob{}
	for p, b := range files {
		h, err := r.write(plumbing.BlobObject, func(w io.Writer) error { _, err := w.Write(b); return err })
		if err != nil {
			return "", err
		}
		tree[p] = blob{filemode.Regular, h}
	}
	return r.record(tree, title)
}

// record writes a commit with these files.
func (r *Repo) record(tree map[string]blob, title string, parents ...ID) (ID, error) {
	root, err := r.writeTree(tree, "")
	if err != nil {
		return "", err
	}
	who := object.Signature{Name: "Mail-Tools", Email: "mail-tools@localhost", When: time.Now()} // never the user's name
	c := &object.Commit{Author: who, Committer: who, Message: title + "\n", TreeHash: root}
	for _, p := range parents {
		if p != "" {
			c.ParentHashes = append(c.ParentHashes, p.hash())
		}
	}
	h, err := r.encode(c)
	return idOf(h), err
}

// Commit makes the version after tip and says that it applies: the files of tip with those of change instead (nil: gone). If tip
// is not the newest any more, nothing happens (ErrMoved). Without a difference there is no new version, tip applies then.
//
// work writes the files in the folder; it is called once nothing can come in between any more, and only if they belong to
// Branch (CheckedOut). undo takes it back if the version could not be made after all.
func (r *Repo) Commit(tip ID, change map[string][]byte, title string, work func() (undo func(), err error)) (ID, error) {
	return r.CommitTaking(tip, "", change, title, work)
}

// CommitTaking is Commit for a version that also says that it took another commit in (Version.Took), as a merge does in Git. Then there is a new version
// even if no file differs. took empty: nothing.
func (r *Repo) CommitTaking(tip, took ID, change map[string][]byte, title string, work func() (undo func(), err error)) (ID, error) {
	var tree map[string]blob
	if tip != "" {
		var err error
		if tree, err = r.tree(tip); err != nil {
			return "", err
		}
	} else {
		tree = map[string]blob{}
	}
	next := maps.Clone(tree)
	for p, b := range change {
		if b == nil {
			delete(next, p)
			continue
		}
		h, err := r.write(plumbing.BlobObject, func(w io.Writer) error { _, err := w.Write(b); return err })
		if err != nil {
			return "", err
		}
		mode := filemode.Regular
		if old, ok := tree[p]; ok && old.mode == filemode.Executable {
			mode = old.mode
		}
		next[p] = blob{mode, h}
	}
	id := tip
	if tip == "" || took != "" || !maps.Equal(tree, next) {
		var err error
		if id, err = r.record(next, title, tip, took); err != nil {
			return "", err
		}
	}

	unlock, err := r.lock(branchRef)
	if err != nil {
		return "", err
	}
	now, err := r.ref(branchRef)
	if err == nil && now != tip {
		err = ErrMoved
	}
	if err != nil {
		unlock("")
		return "", err
	}
	here, _ := r.CheckedOut()
	undo := func() {}
	if here && work != nil {
		if undo, err = work(); err != nil {
			unlock("")
			return "", err
		}
	}
	if err := unlock(id); err != nil {
		undo()
		return "", err
	}
	if here {
		todo := map[string][2]string{}
		for p := range change {
			if was, is := tree[p], next[p]; was != is {
				todo[p] = [2]string{hashText(was), hashText(is)}
			}
		}
		r.enter(todo)
	}
	return id, r.SetApplied(id)
}

func hashText(b blob) string {
	if b.hash.IsZero() {
		return ""
	}
	return b.hash.String()
}

func (r *Repo) write(typ plumbing.ObjectType, fill func(io.Writer) error) (plumbing.Hash, error) {
	o := r.st.NewEncodedObject()
	o.SetType(typ)
	w, err := o.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if err := errors.Join(fill(w), w.Close()); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.st.SetEncodedObject(o)
}

func (r *Repo) encode(x interface {
	Encode(plumbing.EncodedObject) error
}) (plumbing.Hash, error) {
	o := r.st.NewEncodedObject()
	if err := x.Encode(o); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.st.SetEncodedObject(o)
}

// writeTree writes the tree of the files below dir („common/“, empty for the root).
func (r *Repo) writeTree(files map[string]blob, dir string) (plumbing.Hash, error) {
	t, done := &object.Tree{}, map[string]bool{}
	for p, b := range files {
		rest, ok := strings.CutPrefix(p, dir)
		if !ok {
			continue
		}
		name, _, deeper := strings.Cut(rest, "/")
		if done[name] {
			continue
		}
		done[name] = true
		if deeper {
			h, err := r.writeTree(files, dir+name+"/")
			if err != nil {
				return h, err
			}
			b = blob{filemode.Dir, h}
		}
		t.Entries = append(t.Entries, object.TreeEntry{Name: name, Mode: b.mode, Hash: b.hash})
	}
	slices.SortFunc(t.Entries, func(a, b object.TreeEntry) int { return strings.Compare(sortName(a), sortName(b)) })
	return r.encode(t)
}

// sortName: Git sorts a folder as if its name ended with a slash.
func sortName(e object.TreeEntry) string {
	if e.Mode == filemode.Dir {
		return e.Name + "/"
	}
	return e.Name
}

// How long to wait for Git. It holds a reference for a moment only; the index as long as somebody writes a commit message.
var (
	refPatience   = 3 * time.Second
	indexPatience = 300 * time.Millisecond
)

// ErrBusy: Git, or another Mail-Tools, holds the lock.
var ErrBusy = lang.Error("Git arbeitet gerade in diesem Ordner. Bitte gleich noch einmal versuchen.")

// lockFile takes the lock as Git does. commit writes the content and lets go; with nil it only lets go.
func lockFile(file string, patience time.Duration) (commit func([]byte) error, err error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	lock := file + ".lock"
	var f *os.File
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		if f, err = os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
			break
		}
		if time.Now().After(end) {
			if _, there := os.Stat(lock); there == nil {
				err = lang.Errorf("%w (Sperre: %s)", ErrBusy, lock)
			}
			return nil, err
		}
	}
	return func(content []byte) error {
		if content == nil {
			return errors.Join(f.Close(), os.Remove(lock))
		}
		_, err := f.Write(content)
		if err = errors.Join(err, f.Close()); err == nil {
			err = Rename(lock, file)
		}
		if err != nil {
			os.Remove(lock)
		}
		return err
	}, nil
}

// Rename also where another program (a virus scanner, Git, an editor) has the old file open for a moment, which Windows refuses.
func Rename(from, to string) (err error) {
	for range 40 {
		if err = os.Rename(from, to); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// lock takes a reference. unlock sets it and lets go; with an empty ID it only lets go.
func (r *Repo) lock(ref string) (unlock func(ID) error, err error) {
	commit, err := lockFile(filepath.Join(r.git, filepath.FromSlash(ref)), refPatience)
	if err != nil {
		return nil, err
	}
	return func(id ID) error {
		if id == "" {
			return commit(nil)
		}
		return commit([]byte(string(id) + "\n"))
	}, nil
}

// --- The index. Without its new entries ordinary Git would take every change made here for one that somebody staged the other
// way round, and the next commit there would undo it.

// enter puts changes (path -> hash before and after, empty: not there) into the index, together with those left over. If
// Git is busy with it, they wait for the next time (CatchUp).
func (r *Repo) enter(todo map[string][2]string) {
	file := filepath.Join(r.git, indexTodo)
	left := map[string][2]string{}
	if b, err := os.ReadFile(file); err == nil {
		json.Unmarshal(b, &left)
	}
	for p, x := range todo {
		if before, ok := left[p]; ok {
			x[0] = before[0]
		}
		left[p] = x
	}
	if len(left) == 0 {
		return
	}
	if err := r.updateIndex(left); err != nil && errors.Is(err, ErrBusy) {
		b, _ := json.Marshal(left)
		os.WriteFile(file, b, 0o644)
		return
	}
	os.Remove(file)
}

// CatchUp enters what had to wait because Git was busy.
func (r *Repo) CatchUp() {
	if _, err := os.Stat(filepath.Join(r.git, indexTodo)); err == nil {
		r.enter(nil)
	}
}

func (r *Repo) updateIndex(todo map[string][2]string) error {
	file := filepath.Join(r.git, "index")
	commit, err := lockFile(file, indexPatience)
	if err != nil {
		return err
	}
	idx := &index.Index{Version: 2}
	raw, err := os.ReadFile(file)
	if err == nil {
		err = index.NewDecoder(bytes.NewReader(raw)).Decode(idx)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // in a form go-git cannot read: Git then shows the files as staged
		commit(nil)
		return err
	}
	for p, x := range todo {
		i := slices.IndexFunc(idx.Entries, func(e *index.Entry) bool { return e.Name == p })
		if i >= 0 && (idx.Entries[i].Stage != 0 || idx.Entries[i].Hash.String() != x[0]) || i < 0 && x[0] != "" {
			continue // somebody has staged something else, or is merging
		}
		if x[1] == "" {
			if i >= 0 {
				idx.Entries = slices.Delete(idx.Entries, i, i+1)
			}
			continue
		}
		if i < 0 {
			idx.Entries = append(idx.Entries, &index.Entry{Name: p, Mode: filemode.Regular})
			i = len(idx.Entries) - 1
		}
		e := idx.Entries[i]
		e.Hash = plumbing.NewHash(x[1])
		// Zero times and sizes would do as well, Git then looks into the file itself.
		e.Size, e.ModifiedAt, e.CreatedAt = 0, time.Time{}, time.Time{}
		if fi, err := os.Stat(filepath.Join(r.dir, filepath.FromSlash(p))); err == nil {
			if h, err := fileHash(filepath.Join(r.dir, filepath.FromSlash(p))); err == nil && h == x[1] {
				e.Size, e.ModifiedAt = uint32(fi.Size()), fi.ModTime()
			}
		}
	}
	var out bytes.Buffer
	if err := index.NewEncoder(&out).Encode(idx); err != nil {
		commit(nil)
		return err
	}
	return commit(out.Bytes())
}

func fileHash(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	h := plumbing.ComputeHash(plumbing.BlobObject, b)
	return hex.EncodeToString(h[:]), nil
}
