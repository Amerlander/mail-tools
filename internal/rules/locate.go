package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// Which rules apply to a data folder. Sorting by the wrong set would move mails to places nobody expects, so once a data folder
// had rules of its own, the ones built in never apply there again: if they cannot be read, everything that needs rules fails and says so.
//
//	<data folder>/rules/             the user's rule folder with its versions (.git): folder.go
//	<data folder>/rules-folder.json  marker: this data folder has rules of its own
//
// A folder put there by hand, without versions, goes on working too, with eigene-regeln.json and rule-groups.json beside it in the data
// folder. It is read as it is.
//
// Without any folder the rules built in apply, until Create makes one.

const (
	rulesDir   = "rules"
	markerFile = "rules-folder.json"
)

type marker struct {
	Versions bool `json:"versions,omitempty"` // it has versions
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Locate finds the rules of a data folder: <data folder>/rules, else the ones built in. The rules of a folder with versions are
// read at once, so a source stays what it is while the folder changes; ask again for each run. If the folder is missing, or its
// versions cannot be read, everything the source is asked for fails.
// embedded: the rules built in (mailtools.Rules). ui: the interface (mailtools.UI), which has to know the icons and colours of the
// folders; nil: not checked.
func Locate(homeDir string, embedded, ui fs.FS) Source {
	dir := filepath.Join(homeDir, rulesDir)
	var s Source
	for try := range 20 {
		if try > 0 {
			time.Sleep(25 * time.Millisecond) // another program may be busy with the folder at this moment
		}
		s = Source{Own: filepath.Join(homeDir, OwnFileName), Choice: filepath.Join(homeDir, ChoiceFileName), General: embedded}
		mark, marked := readMarker(homeDir)
		if mark.Versions || versions.Exists(dir) {
			f := &folder{dir, embedded, ui}
			var cur *current
			err := lang.Error("der Ordner oder seine Versionen (.git) fehlen")
			if versions.Exists(dir) {
				cur, err = f.now()
			}
			if err == nil {
				return f.source(cur)
			}
			s = f.source(&current{})
			s.err = lang.Errorf("Die Versionen der Regeln in %s lassen sich nicht lesen: %w. Bis das behoben ist, wird nichts sortiert, denn die mitgelieferten Regeln sind andere. "+
				"Ist der Ordner verloren, hilft eine Sicherung davon. Für einen neuen mit den mitgelieferten Regeln den Rest von „%s“ und die Datei „%s“ wegräumen und Mail-Tools neu starten.", dir, err, rulesDir, markerFile)
			continue
		}
		if !isDir(dir) {
			if !marked {
				s.FS = embedded
				return s
			}
			s.Path = dir
			s.err = lang.Errorf("Den Regelordner %s gibt es nicht mehr. Bis das behoben ist, wird nichts sortiert, denn die mitgelieferten Regeln sind andere. "+
				"Ist er verloren, hilft eine Sicherung davon. Für einen neuen mit den mitgelieferten Regeln die Datei „%s“ wegräumen und Mail-Tools neu starten.", dir, markerFile)
			continue
		}
		if !marked {
			writeMarker(homeDir, marker{}) // if it fails, the next start tries again
		}
		s.FS, s.Path = os.DirFS(dir), dir
		return s
	}
	return s
}

// With takes the rules from another folder, to try it. The own rules and the choice of groups stay those of the data folder, unless
// the other folder has some itself.
func (s Source) With(folder string) Source {
	out := Source{FS: os.DirFS(folder), Path: folder, Own: s.Own, Choice: s.Choice, General: s.General, beside: s.beside}
	if s.folder != nil {
		out.err = s.err // without it the own rules are not known
	}
	for _, n := range []string{OwnFileName, ChoiceFileName} {
		if _, err := os.Stat(filepath.Join(folder, n)); err == nil {
			out.beside, out.err = out.FS, nil
		}
	}
	return out
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// readMarker: a marker that is there but cannot be read counts as one of a folder with versions, the stricter case.
func readMarker(homeDir string) (m marker, ok bool) {
	raw, err := os.ReadFile(filepath.Join(homeDir, markerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return m, false
	}
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return marker{Versions: true}, true
	}
	return m, true
}

func writeMarker(homeDir string, m marker) error {
	b, _ := json.Marshal(m)
	return os.WriteFile(filepath.Join(homeDir, markerFile), append(b, '\n'), 0o644)
}

// readSet reads the files of a rule folder that count: folders.json, kinds.json, lists.json, common/*.json, accounts/<account>/*.json.
func readSet(fsys fs.FS) (memFS, error) {
	names := []string{}
	for _, n := range []string{FoldersFile, KindsFile, ListsFile} {
		if _, err := fs.Stat(fsys, n); err == nil {
			names = append(names, n)
		}
	}
	accounts, err := accountDirs(fsys)
	if err != nil {
		return nil, err
	}
	for _, dir := range append([]string{"common"}, accounts...) {
		list, err := ruleFileNames(fsys, dir)
		if err != nil {
			return nil, err
		}
		for _, n := range list {
			names = append(names, dir+"/"+n)
		}
	}
	out := memFS{}
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		out[n] = b
	}
	return out, nil
}

// accountDirs: the folders with rules for one account („accounts/<account>“).
func accountDirs(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, "accounts")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, "accounts/"+e.Name())
		}
	}
	return out, nil
}

// Accounts: the accounts that have rules of their own in the rule folder.
func (s Source) Accounts() ([]string, error) {
	if s.err != nil {
		return nil, s.err
	}
	dirs, err := accountDirs(s.FS)
	for i, d := range dirs {
		dirs[i] = path.Base(d)
	}
	return dirs, err
}

// memFS is a file system in memory, path -> content; just enough for a rule folder.
type memFS map[string][]byte

type memFile struct {
	name string
	size int64
	dir  bool
	*bytes.Reader
}

func (m memFS) Open(name string) (fs.File, error) {
	if b, ok := m[name]; ok {
		return &memFile{path.Base(name), int64(len(b)), false, bytes.NewReader(b)}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (m memFS) ReadDir(name string) ([]fs.DirEntry, error) {
	var out []fs.DirEntry
	for p, b := range m {
		rest, ok := strings.CutPrefix(p, name+"/")
		if !ok {
			continue
		}
		e := &memFile{name: rest, size: int64(len(b))}
		if first, _, deeper := strings.Cut(rest, "/"); deeper {
			e = &memFile{name: first, dir: true}
		}
		if !slices.ContainsFunc(out, func(x fs.DirEntry) bool { return x.Name() == e.name }) {
			out = append(out, e)
		}
	}
	if out == nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return out, nil
}

func (f *memFile) Close() error               { return nil }
func (f *memFile) Stat() (fs.FileInfo, error) { return f, nil }
func (f *memFile) Info() (fs.FileInfo, error) { return f, nil }
func (f *memFile) Name() string               { return f.name }
func (f *memFile) Size() int64                { return f.size }
func (f *memFile) IsDir() bool                { return f.dir }
func (f *memFile) Type() fs.FileMode          { return f.Mode().Type() }
func (f *memFile) ModTime() time.Time         { return time.Time{} }
func (f *memFile) Sys() any                   { return nil }
func (f *memFile) Mode() fs.FileMode {
	if f.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
