package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// The rule folder of the user: <data folder>/rules, filled once with the rules built in (Create) and theirs from then on. No
// update of the program touches it, so every later version has to go on reading the rules of today (TestOldFolders).
//
//	folders.json, kinds.json, lists.json, common/, accounts/<account>/
//	                                                         the rules
//	eigene-regeln.json, rule-groups.json                     what the interface writes: own rules (own.go), groups (groups.go)
//	fixtures.json                                            the cases (check.go)
//	ANLEITUNG.md or GUIDE.md, CLAUDE.md, AGENTS.md,
//	*.schema.json                                            for whoever edits the files
//	.git                                                     the versions (internal/versions)
//
// Rules are read from the version that applies, never from the files as they lie there: whoever edits them has them checked and
// taken over (TakeOver), and until then a typo stops nothing. Everything that changes rules makes a version. Such a change is made on
// top of the version that applies and takes only itself over; if somebody has edited the same file meanwhile, it is made there as
// well, so that their edit does not take it back later.
//
// A commit made with ordinary Git counts too, once it passes the check. Until then the version before it applies.
//
// Line endings are LF whatever Git is set to: the fingerprint of the rules (backup.RulesFingerprint) depends on every byte.

type folder struct {
	dir         string
	general, ui fs.FS
}

// current is what a folder stands at.
type current struct {
	state        string // versions.State when this was read
	tip, applied versions.ID
	files        memFS   // of the version that applies
	refused      *Report // why tip does not apply; nil: it does
}

// known keeps what was read last, by folder: Locate is asked at every request.
var known = struct {
	sync.Mutex
	at map[string]*current
}{at: map[string]*current{}}

// now reads what applies. A new commit on the branch is checked here, once.
func (f *folder) now() (*current, error) {
	known.Lock()
	defer known.Unlock()
	state := versions.State(f.dir)
	if c := known.at[f.dir]; c != nil && state != "" && c.state == state {
		return c, nil
	}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return nil, err
	}
	repo.CatchUp()
	tip, err := repo.Tip()
	if err != nil {
		return nil, err
	}
	applied, err := repo.Applied()
	if err != nil {
		return nil, err
	}
	if c := known.at[f.dir]; c != nil && c.tip == tip && c.applied == applied {
		if c.state != state {
			again := *c // others hold c
			again.state = state
			known.at[f.dir] = &again
		}
		return c, nil
	}
	c := &current{state: state, tip: tip, applied: applied}
	if tip != applied {
		files, err := f.version(repo, tip)
		if err != nil {
			return nil, err
		}
		if report := Inspect(files, f.general, f.ui); report.Problems == nil && report.Failed == nil {
			c.applied, c.files = tip, files
		} else if c.refused = &report; applied == "" {
			// a folder that comes from somewhere else (a clone): the newest version before that passes
			if c.applied, err = f.newestGood(repo, tip); err != nil {
				return nil, err
			}
		}
		if c.applied != applied {
			repo.SetApplied(c.applied) // if it fails, the next start checks again
		}
	}
	if c.files == nil {
		if c.files, err = f.version(repo, c.applied); err != nil {
			return nil, err
		}
	}
	known.at[f.dir] = c
	return c, nil
}

func (f *folder) newestGood(repo *versions.Repo, tip versions.ID) (versions.ID, error) {
	log, err := repo.Log(tip, 200)
	if err != nil {
		return "", err
	}
	for _, v := range log {
		files, err := f.version(repo, v.ID)
		if err != nil {
			return "", err
		}
		if report := Inspect(files, f.general, f.ui); report.Problems == nil && report.Failed == nil {
			return v.ID, nil
		}
	}
	return "", lang.Error("keine davon besteht die Prüfung")
}

func (f *folder) version(repo *versions.Repo, id versions.ID) (memFS, error) {
	files, err := repo.Files(id, inFolder)
	return memFS(files).clean(), err
}

func (f *folder) source(c *current) Source {
	return Source{FS: c.files, Path: f.dir, Own: filepath.Join(f.dir, OwnFileName), Choice: filepath.Join(f.dir, ChoiceFileName),
		General: f.general, folder: f, version: c.applied, beside: c.files}
}

// locate: the rules as they are now. Whether the folder itself is there, Locate has found out.
func (f *folder) locate() Source {
	c, err := f.now()
	if err != nil {
		s := f.source(&current{})
		s.err = lang.Errorf("Die Versionen der Regeln in %s lassen sich nicht lesen: %w", f.dir, err)
		return s
	}
	return f.source(c)
}

// inFolder: the files of a rule folder that count. Everything else in it is the user's, Mail-Tools leaves it alone.
func inFolder(name string) bool {
	switch name {
	case FoldersFile, KindsFile, ListsFile, CasesFile, OwnFileName, ChoiceFileName:
		return true
	}
	part := strings.Split(name, "/")
	return strings.HasSuffix(name, ".json") && (len(part) == 2 && part[0] == "common" || len(part) == 3 && part[0] == "accounts")
}

// readFolder reads these files, as they are.
func readFolder(fsys fs.FS) (memFS, error) {
	out, err := readSet(fsys)
	if err != nil {
		return nil, err
	}
	for _, n := range []string{CasesFile, OwnFileName, ChoiceFileName} {
		b, err := fs.ReadFile(fsys, n)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[n] = b
	}
	return out, nil
}

// clean: the text as versions have it, with LF and without the mark some editors put in front.
func clean(b []byte) []byte {
	return bytes.ReplaceAll(bytes.TrimPrefix(b, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
}

func (m memFS) clean() memFS {
	out := memFS{}
	for n, b := range m {
		out[n] = clean(b)
	}
	return out
}

func (m memFS) same(name string, b []byte, there bool) bool {
	x, ok := m[name]
	return ok == there && bytes.Equal(x, b)
}

// --- Changes

// commit makes the version after cur.tip, with these files. beside: changed files of the folder that are no rules (nil: gone). write puts
// them all into the folder.
func (f *folder) commit(cur *current, files memFS, beside map[string][]byte, title string, write func(*writer) error) (versions.ID, error) {
	return f.commitTaking(cur, "", files, beside, title, write)
}

// commitTaking: took is the commit of the supplied state the version moves on to (supplied.go), empty: that stays.
func (f *folder) commitTaking(cur *current, took versions.ID, files memFS, beside map[string][]byte, title string, write func(*writer) error) (versions.ID, error) {
	repo, err := versions.Open(f.dir)
	if err != nil {
		return "", err
	}
	before, err := repo.Files(cur.tip, inFolder)
	if err != nil {
		return "", err
	}
	change := map[string][]byte{}
	maps.Copy(change, beside)
	for n, b := range files {
		if old, ok := before[n]; !ok || !bytes.Equal(old, b) {
			change[n] = b
		}
	}
	for n := range before {
		if _, ok := files[n]; !ok {
			change[n] = nil
		}
	}
	return repo.CommitTaking(cur.tip, took, change, title, func() (func(), error) {
		w := &writer{dir: f.dir}
		if err := write(w); err != nil {
			w.back()
			return nil, err
		}
		return w.back, nil
	})
}

// fileEdit changes one file: from its text (nil: there is none) to the new one.
type fileEdit func(raw []byte) ([]byte, error)

// edited: the files after these changes, by name.
func (m memFS) edited(edits map[string]fileEdit) (memFS, error) {
	out := maps.Clone(m)
	for _, name := range slices.Sorted(maps.Keys(edits)) {
		b, err := edits[name](m[name])
		if err != nil {
			return nil, err
		}
		if b == nil {
			delete(out, name)
			continue
		}
		out[name] = b
	}
	return out, nil
}

// change makes one version of what the interface changes in some files, on top of s. A file that was edited by hand and not taken over
// yet gets the same change. beside: as in commit.
func (f *folder) change(s Source, edits map[string]fileEdit, beside map[string][]byte, title string) error {
	cur, err := f.now()
	if err != nil {
		return err
	}
	if cur.applied != s.version {
		return versions.ErrMoved
	}
	files, err := cur.files.edited(edits)
	if err != nil {
		return err
	}
	if maps.EqualFunc(files, cur.files, bytes.Equal) && len(beside) == 0 {
		return nil
	}
	_, err = f.commit(cur, files, beside, title, func(w *writer) error {
		for name, b := range beside {
			if err := w.put(name, b); err != nil {
				return err
			}
		}
		for _, name := range slices.Sorted(maps.Keys(edits)) {
			there, ok, err := w.read(name)
			if err != nil {
				return err
			}
			data := files[name]
			if there = clean(there); !cur.files.same(name, there, ok) { // edited by hand
				if ok && there == nil {
					there = []byte{}
				}
				if data, err = edits[name](there); err != nil {
					continue // with a mistake in it, or this very rule is another one there: the file stays as it is
				}
			}
			if err := w.put(name, data); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

// writer writes files in the folder, each as a whole, and can take that back.
type writer struct {
	dir  string
	undo []func()
}

func (w *writer) read(name string) (b []byte, ok bool, err error) {
	b, err = os.ReadFile(filepath.Join(w.dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// put writes a file; nil: it goes.
func (w *writer) put(name string, b []byte) error {
	old, ok, err := w.read(name)
	if err != nil {
		return err
	}
	if !ok {
		old = nil
	}
	if err := w.set(name, b); err != nil {
		return lang.Errorf("%s lässt sich nicht schreiben: %w", name, err)
	}
	w.undo = append(w.undo, func() { w.set(name, old) })
	return nil
}

func (w *writer) set(name string, b []byte) error {
	file := filepath.Join(w.dir, filepath.FromSlash(name))
	if b == nil {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if strings.HasPrefix(name, "accounts/") {
			os.Remove(filepath.Dir(file)) // only if it is empty
			os.Remove(filepath.Join(w.dir, "accounts"))
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".regeln-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return versions.Rename(tmp.Name(), file)
}

func (w *writer) back() {
	for _, f := range slices.Backward(w.undo) {
		f()
	}
	w.undo = nil
}

// --- For the page „Regeln“

// Edit is a file that is not as the version that applies has it.
type Edit struct{ File, What string } // „neu“, „geändert“, „gelöscht“

// History is what the page shows of the folder.
type History struct {
	Dir      string
	Edits    []Edit
	Branch   string  // another branch is checked out, so the files belong to that: there is nothing to take over
	Refused  *Report // the newest commit does not apply, for these reasons
	Applied  versions.ID
	Versions []versions.Version // newest first
}

const historyMax = 200

// History: nil without a folder that has versions.
func (s Source) History() (*History, error) {
	if s.folder == nil {
		return nil, nil
	}
	if s.err != nil {
		return nil, s.err
	}
	f := s.folder
	cur, err := f.now()
	if err != nil {
		return nil, err
	}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return nil, err
	}
	h := &History{Dir: f.dir, Refused: cur.refused, Applied: cur.applied}
	if h.Versions, err = repo.Log(cur.tip, historyMax); err != nil {
		return nil, err
	}
	f.titlesInWords(repo, h.Versions)
	here, branch := repo.CheckedOut()
	if !here {
		h.Branch = branch
		return h, nil
	}
	there, err := readFolder(os.DirFS(f.dir))
	if err != nil {
		return nil, err
	}
	h.Edits = edits(cur.files, there.clean())
	return h, nil
}

func edits(from, to memFS) (out []Edit) {
	for n, b := range to {
		if old, ok := from[n]; !ok {
			out = append(out, Edit{n, "neu"})
		} else if !bytes.Equal(old, b) {
			out = append(out, Edit{n, "geändert"})
		}
	}
	for n := range from {
		if _, ok := to[n]; !ok {
			out = append(out, Edit{n, "gelöscht"})
		}
	}
	slices.SortFunc(out, func(a, b Edit) int { return strings.Compare(a.File, b.File) })
	return out
}

// TakenOver is what became of edited files.
type TakenOver struct {
	Title    string       // of the version, empty if there is none
	Problems []error      // so nothing was taken over
	Failed   []FailedCase // nor here, unless Token comes back: then the cases are adapted
	Token    string
}

var errNoVersions = lang.Error("Dieser Regelordner hat keine Versionen.")

// TakeOver checks the files as they lie in the folder and makes them the version that applies, in the house style.
//
// If cases go elsewhere than they should, nothing happens at first. With the Token of that answer the cases are adapted to what the rules do
// now; should the files have changed since, it asks again.
func (s Source) TakeOver(token string) (TakenOver, error) {
	none := TakenOver{}
	if s.folder == nil {
		return none, errNoVersions
	}
	editMu.Lock()
	defer editMu.Unlock()
	f := s.folder
	cur, err := f.now()
	if err != nil {
		return none, err
	}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return none, err
	}
	if here, branch := repo.CheckedOut(); !here {
		return none, lang.Errorf("Im Regelordner ist gerade „%s“ ausgecheckt. Übernommen wird nur, was auf „%s“ liegt.", branch, versions.Branch)
	}
	raw, err := readFolder(os.DirFS(f.dir))
	if err != nil {
		return none, err
	}
	report := Inspect(raw, f.general, f.ui)
	if report.Problems != nil {
		return TakenOver{Problems: report.Problems}, nil
	}
	files := raw.clean()
	changed := edits(cur.files, files)
	if changed == nil && cur.refused == nil {
		return none, nil
	}
	for _, e := range changed {
		if e.What == "gelöscht" || e.File == CasesFile {
			continue
		}
		data, err := jsonx.Parse(files[e.File])
		if err != nil {
			return none, err
		}
		files[e.File] = Format(data)
	}
	if report.Failed != nil {
		h := sha256.New()
		for _, n := range slices.Sorted(maps.Keys(files)) {
			fmt.Fprintf(h, "%s\x00%d\x00%s", n, len(files[n]), files[n])
		}
		if want := hex.EncodeToString(h.Sum([]byte(cur.applied))); token != want {
			return TakenOver{Failed: report.Failed, Token: want}, nil
		}
		if files[CasesFile], err = casesEdit(report.Failed, nil)(files[CasesFile]); err != nil {
			return none, err
		}
		if report := Inspect(files, f.general, f.ui); report.Problems != nil || report.Failed != nil {
			return TakenOver{Problems: append(report.Problems, lang.Error("Die Testfälle lassen sich nicht von selbst anpassen."))}, nil
		}
	}
	title := lang.T("Von Hand geändert: ") + names(changed)
	if changed == nil {
		title = lang.T("Zurück zur Version davor") // the newest commit does not apply, and its changes are gone from the files
	}
	_, err = f.commit(cur, files, nil, title, func(w *writer) error {
		for n, b := range files {
			if bytes.Equal(raw[n], b) {
				continue
			}
			if there, _, err := w.read(n); err != nil || !bytes.Equal(there, raw[n]) {
				continue // edited again since: that is the next change
			}
			if err := w.put(n, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return none, err
	}
	return TakenOver{Title: title}, nil
}

// names: the files of a title, the first few.
func names(changed []Edit) string {
	const most = 3
	var out []string
	for i, e := range changed {
		if i == most {
			return strings.Join(out, ", ") + lang.T(" und %d weitere", len(changed)-most)
		}
		out = append(out, strings.TrimPrefix(e.File, "common/"))
	}
	return strings.Join(out, ", ")
}

// BringBack makes a new version with the files of an earlier one. What was edited by hand and not taken over stays as it is.
func (s Source) BringBack(id versions.ID) error {
	if s.folder == nil {
		return errNoVersions
	}
	editMu.Lock()
	defer editMu.Unlock()
	f := s.folder
	cur, err := f.now()
	if err != nil {
		return err
	}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return err
	}
	log, err := repo.Log(cur.tip, historyMax)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(log, func(v versions.Version) bool { return v.ID == id })
	if i < 0 {
		return &InputError{"", lang.T("Diese Version gibt es nicht. Seite neu laden.")}
	}
	files, err := f.version(repo, id)
	if err != nil {
		return err
	}
	if report := Inspect(files, f.general, f.ui); report.Problems != nil {
		return &InputError{"", lang.T("Diese Version lässt sich nicht zurückholen: ") + report.Problems[0].Error()}
	}
	// Its supplied state comes back with it: what was taken over since is news again.
	var took versions.ID
	was, err := f.suppliedStates(repo, id, false)
	if err != nil && !errors.Is(err, errNotSupplied) {
		return err
	}
	if root, err := f.rootOf(cur.tip); err != nil {
		return err
	} else if was != nil && (root.state == nil || root.state.id != was[0].id) {
		took = was[0].id
	}
	_, err = f.commitTaking(cur, took, files, nil, lang.T("Zurückgeholt: Stand vom %s (%s)", log[i].At.Local().Format(lang.T("02.01.2006 15:04")), log[i].Title), func(w *writer) error {
		for _, e := range edits(cur.files, files) {
			there, ok, err := w.read(e.File)
			if err != nil {
				return err
			}
			if !cur.files.same(e.File, clean(there), ok) {
				continue
			}
			if err := w.put(e.File, files[e.File]); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

// --- Creating it

// The instructions for the user and their agents. Both are built in; a folder has the one in the language it was set up in.
const (
	GuideFile        = "ANLEITUNG.md"
	EnglishGuideFile = "GUIDE.md"
)

const (
	agentsNote        = "# Regeln von Mail-Tools\n\nIn diesem Ordner liegen die Regeln, nach denen Mail-Tools die Mails des Nutzers sortiert. Vor jeder Änderung `" + GuideFile + "` lesen: Aufbau, Format, Prüfung und Grenzen.\n"
	englishAgentsNote = "# Rules of Mail-Tools\n\nThis folder holds the rules by which Mail-Tools sorts the user's mails. Read `" + EnglishGuideFile + "` before any change: layout, format, check and limits.\n"
)

// instructions: what a folder set up in this language has for whoever edits its files, beside the schemas.
func instructions(embedded fs.FS, l lang.Language) (map[string][]byte, error) {
	guide, note, endings := GuideFile, agentsNote, "# Zeilenenden immer LF, gleich wie Git eingestellt ist.\n"
	if l == lang.English {
		guide, note, endings = EnglishGuideFile, englishAgentsNote, "# Line endings are always LF, whatever Git is set to.\n"
	}
	b, err := fs.ReadFile(embedded, guide)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{guide: clean(b), "CLAUDE.md": []byte(note), "AGENTS.md": []byte(note), ".gitattributes": []byte(endings + "* text=auto eol=lf\n")}, nil
}

// instructionsTo: what has to change (nil: goes) so that the folder has the instructions in this language. What the user made of one stays.
func (f *folder) instructionsTo(l lang.Language) (map[string][]byte, error) {
	other := lang.English
	if l == lang.English {
		other = lang.German
	}
	want, err := instructions(f.general, l)
	if err != nil {
		return nil, err
	}
	had, err := instructions(f.general, other)
	if err != nil {
		return nil, err
	}
	w, out := &writer{dir: f.dir}, map[string][]byte{}
	for n, b := range had {
		there, ok, err := w.read(n)
		if err != nil {
			return nil, err
		}
		if ok && bytes.Equal(clean(there), b) {
			out[n] = want[n]
		}
	}
	for n, b := range want {
		if _, ok, err := w.read(n); err != nil {
			return nil, err
		} else if !ok {
			out[n] = b
		}
	}
	return out, nil
}

const (
	firstTitle = "Mitgelieferte Regeln"
	movedTitle = "Eigene Regeln und Schalter übernommen"
)

// Create gives a data folder its rule folder, unless it has rules of its own already: the ones built in as the first version, and as the
// second the own rules and the choice of groups that were beside it. Whatever it cannot do: the rules that applied before still apply, and the
// next start tries again.
func Create(homeDir string, embedded, ui fs.FS) (created bool, err error) {
	return CreateFor(false, homeDir, embedded, ui)
}

// newChoice is the choice of a new installation: new senders are not set aside, because missing a customer's first mail costs more than
// an unwanted one in the inbox. The groups are as the rules suggest.
var newChoice = jsonx.NewObject().Set("groups", jsonx.NewObject().Set(NewSendersKey, false))

// CreateFor is Create; first: for a new installation, which has not sorted anything yet. Its first version has newChoice, so that every
// version of it says so, and its folders have their names in the language of the interface (foldernames.go). The folder of an older one goes on
// as before (Source.SetsNewAside), with the German names. The instructions are in the language of the interface in both.
func CreateFor(first bool, homeDir string, embedded, ui fs.FS) (created bool, err error) {
	dir := filepath.Join(homeDir, rulesDir)
	mark, marked := readMarker(homeDir)
	if versions.Exists(dir) {
		if !mark.Versions { // interrupted right after it had its name
			err = writeMarker(homeDir, marker{Versions: true})
		}
		tidy(homeDir, dir)
		return false, err
	}
	if _, err := os.Lstat(dir); marked || err == nil {
		return false, nil
	}
	defer func() {
		if err != nil {
			err = lang.Errorf("Der Regelordner %s ließ sich nicht anlegen: %w", dir, err)
		}
	}()
	old := Locate(homeDir, embedded, ui)
	if _, err := old.AllOwn(); err != nil {
		return false, err
	}
	if _, err := old.Switches(); err != nil {
		return false, err
	}

	supplied, err := instructions(embedded, lang.Current())
	if err != nil {
		return false, err
	}
	if first {
		supplied[ChoiceFileName] = Format(newChoice)
	}
	err = fs.WalkDir(embedded, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !inFolder(p) && !strings.HasSuffix(p, ".schema.json") {
			return err
		}
		b, err := fs.ReadFile(embedded, p)
		if err != nil {
			return err
		}
		supplied[p] = clean(b)
		if p == FoldersFile && first {
			supplied[p], err = named(supplied[p], supplied[p], lang.Current())
			return err
		}
		if p == CasesFile { // in the house style like the others, whatever layout the built-in one has
			data, err := jsonx.Parse(supplied[p])
			if err != nil {
				return err
			}
			supplied[p] = Format(data)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	moved := map[string][]byte{}
	for _, n := range []string{OwnFileName, ChoiceFileName} {
		b, err := os.ReadFile(filepath.Join(homeDir, n))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		data, err := jsonx.Parse(b)
		if err != nil {
			return false, err
		}
		moved[n] = Format(data)
	}

	fresh := dir + ".neu-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	defer os.RemoveAll(fresh)
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		return false, err
	}
	repo, err := versions.Init(fresh)
	if err != nil {
		return false, err
	}
	var id versions.ID
	for _, v := range []struct {
		title string
		files map[string][]byte
	}{{firstTitle, supplied}, {movedTitle, moved}} {
		if len(v.files) == 0 {
			continue
		}
		w := &writer{dir: fresh}
		if id, err = repo.Commit(id, v.files, v.title, func() (func(), error) {
			for n, b := range v.files {
				if err := w.put(n, b); err != nil {
					return nil, err
				}
			}
			return func() {}, nil
		}); err != nil {
			return false, err
		}
	}
	_, err = (&folder{fresh, embedded, ui}).now() // it can be read, before anything goes by it
	known.Lock()
	delete(known.at, fresh)
	known.Unlock()
	if err != nil {
		return false, err
	}
	if err := versions.Rename(fresh, dir); err != nil {
		return false, err
	}
	err = writeMarker(homeDir, marker{Versions: true})
	tidy(homeDir, dir)
	return true, err
}

// tidy removes the own rules and the choice beside the folder once one of its versions has them, and what a creation left that was cut off;
// a younger one may still be under way.
func tidy(homeDir, dir string) {
	entries, _ := os.ReadDir(homeDir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), rulesDir+".neu-") {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour {
			os.RemoveAll(filepath.Join(homeDir, e.Name()))
		}
	}
	for _, n := range []string{OwnFileName, ChoiceFileName} {
		file := filepath.Join(homeDir, n)
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		data, err := jsonx.Parse(b)
		if err != nil {
			continue
		}
		repo, err := versions.Open(dir)
		if err != nil {
			return
		}
		tip, _ := repo.Tip()
		log, _ := repo.Log(tip, historyMax)
		for _, v := range slices.Backward(log) { // it is in one of the first
			files, err := repo.Files(v.ID, func(p string) bool { return p == n })
			if err == nil && bytes.Equal(clean(files[n]), Format(data)) {
				os.Remove(file)
				break
			}
		}
	}
}

// FingerprintText: a file of the rules as it counts for the fingerprint of the rules (backup.RulesFingerprint). The schemas used to lie
// outside the folder, and moving them there must not make every backup look as if it had been sorted by other rules.
func (s Source) FingerprintText(name string) ([]byte, error) {
	b, err := fs.ReadFile(s.FS, name)
	return schemaAsBefore(name, b), err
}

func schemaAsBefore(name string, b []byte) []byte {
	up := strings.Repeat("../", strings.Count(name, "/"))
	schema := "rules.schema.json"
	if path.Base(name) == KindsFile && up == "" {
		schema = "kinds.schema.json"
	}
	return bytes.Replace(b, []byte(`"$schema": "`+up+schema+`"`), []byte(`"$schema": "../`+up+schema+`"`), 1)
}
