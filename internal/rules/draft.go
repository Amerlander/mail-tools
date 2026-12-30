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
	"path/filepath"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// A draft is a copy of the rule folder, in a folder of its own, where rules can be changed and tried before they apply. What belongs to a
// draft beside its files, and when it comes and goes, is in internal/ruledraft; here is what it has to do with the rule folder and its versions.
//
// A draft knows the version it was copied from. Whatever applies by now is put together with it (merge.go) wherever it is looked at, checked or
// taken over, so a draft never takes back what somebody else changed meanwhile.

// DraftFiles is what a draft begins with.
type DraftFiles struct {
	Base   versions.ID // the version that applies
	Files  map[string][]byte
	Edited map[string]string // files that were edited by hand in the rule folder and not taken over: name -> what is there (TextSum)

	Supplied map[string][]byte // the supplied rules taking it over makes the supplied state (supplied.go); nil: that stays
}

// Versioned: the rules are a folder with versions, so there can be a draft of them.
func (s Source) Versioned() bool { return s.folder != nil }

// TextSum names the content of a file; empty: there is none.
func TextSum(b []byte) string {
	if b == nil {
		return ""
	}
	return hash(b)
}

// ForDraft copies the rule folder as it lies there, with what was edited by hand, but without its versions.
func (s Source) ForDraft() (*DraftFiles, error) {
	if s.folder == nil {
		return nil, errNoVersions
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
	files, err := repo.Files(cur.tip, func(p string) bool {
		return p == GuideFile || p == EnglishGuideFile || p == "CLAUDE.md" || p == "AGENTS.md" || strings.HasSuffix(p, ".schema.json") && !strings.Contains(p, "/")
	})
	if err != nil {
		return nil, err
	}
	out := &DraftFiles{Base: cur.applied, Files: files, Edited: map[string]string{}}
	there := cur.files
	if here, _ := repo.CheckedOut(); here {
		raw, err := readFolder(os.DirFS(f.dir))
		if err != nil {
			return nil, err
		}
		there = raw.clean()
		for _, e := range edits(cur.files, there) {
			out.Edited[e.File] = TextSum(there[e.File])
		}
	}
	maps.Copy(out.Files, there)
	return out, nil
}

// Tried is a draft put together with what applies.
type Tried struct {
	Source    Source   // these rules, to try them
	Changes   []Change // what taking it over changes
	Meanwhile []Change // what others changed since the draft began
	Conflicts []Conflict
	Problems  []error      // it cannot be used like this, and Source is not to be used
	Failed    []FailedCase // it can, but these cases go elsewhere than expected
	Token     string       // names all of this for TakeOverDraft

	files  memFS
	draft  memFS // the files of the draft alone, before they were put together with what applies
	began  memFS // the version the draft was copied from
	cur    *current
	folder *folder            // it goes into
	read   map[string][]*Rule // for Label
}

// Label says a rule of Changes or Conflicts in words: as the draft has it, else as it applies, else as it was when the draft began.
// Empty: it is new and cannot be read.
func (t *Tried) Label(file, id string) string { return t.label(file, id, "draft", "now", "began") }

// LabelNow says a rule of Meanwhile: the draft may have made something else of it.
func (t *Tried) LabelNow(file, id string) string { return t.label(file, id, "now", "began") }

func (t *Tried) label(file, id string, versions ...string) string {
	for _, v := range versions {
		files := map[string]memFS{"draft": t.files, "now": t.cur.files, "began": t.began}[v]
		if files[file] == nil {
			continue
		}
		key := v + "|" + file
		rs, ok := t.read[key]
		if !ok {
			rs = t.folder.readable(files, file)
			if t.read == nil {
				t.read = map[string][]*Rule{}
			}
			t.read[key] = rs
		}
		if i := slices.IndexFunc(rs, func(r *Rule) bool { return r.ID == id }); i >= 0 {
			return rs[i].Label()
		}
	}
	return ""
}

// readable: the rules of a file, without those that have a mistake.
func (f *folder) readable(files memFS, file string) (out []*Rule) {
	src := f.sourceOf(files)
	x, err := src.readRules(file, files[file])
	if err == nil {
		return x.rules
	}
	if x == nil || x.data == nil {
		return nil
	}
	for _, r := range x.list {
		if one := src.alone(file, x.data, r); one != nil {
			out = append(out, one)
		}
	}
	return out
}

// alone compiles one rule as if it were the only one of its file, whose lists it may use; nil: it has a mistake.
func (s Source) alone(file string, data *jsonx.Object, rule any) *Rule {
	one := &ruleFile{at: file, data: jsonx.NewObject()}
	for _, k := range data.Keys() {
		one.data.Set(k, get(data, k))
	}
	one.data.Set("rules", []any{rule})
	if s.compile(one) != nil || len(one.rules) != 1 {
		return nil
	}
	return one.rules[0]
}

// Sides are the two rules of a conflict about a rule. nil: it is gone on that side, or cannot be read.
func (t *Tried) Sides(c Conflict) (draft, now *Rule) {
	return t.side(c.File, c.Draft, t.draft), t.side(c.File, c.Now, t.cur.files)
}

// side reads a rule among the files as they are put together, so that a folder has the same name on both sides, else among those it comes from:
// a list it needs may be gone on the other side.
func (t *Tried) side(file, rule string, from memFS) *Rule {
	v, err := jsonx.Parse([]byte(rule))
	if rule == "" || err != nil {
		return nil
	}
	for _, files := range []memFS{t.files, from} {
		raw, err := jsonx.Parse(files[file])
		if data, ok := raw.(*jsonx.Object); err == nil && ok {
			if r := t.folder.sourceOf(files).alone(file, data, v); r != nil {
				return r
			}
		}
	}
	return nil
}

// TryDraft reads the draft in dir. decided: Conflict.ID -> TakeDraft or TakeNow.
func (s Source) TryDraft(dir string, base versions.ID, decided map[string]string) (*Tried, error) {
	if s.folder == nil {
		return nil, errNoVersions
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
	began, err := f.version(repo, base)
	if err != nil {
		return nil, lang.Errorf("Die Version, mit der der Entwurf begonnen hat, lässt sich nicht lesen: %w", err)
	}
	t := &Tried{began: began, cur: cur, folder: f}
	raw, err := readFolder(os.DirFS(dir))
	if err != nil {
		t.Problems = []error{err}
		return t, nil
	}
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		if err := readable(name, raw[name]); err != nil {
			t.Problems = append(t.Problems, err)
		}
	}
	files := raw.clean()
	t.draft = files
	if t.Problems == nil {
		for n, b := range files {
			if n != CasesFile && !began.same(n, b, true) { // so that a file somebody only laid out anew is no change
				files[n] = formatted(b)
			}
		}
		if t.files, t.Conflicts, err = merge(began, files, cur.files, decided); err != nil {
			return nil, err
		}
		report := Inspect(t.files, f.general, f.ui)
		t.Problems, t.Failed = report.Problems, report.Failed
	} else {
		t.files = files
	}
	t.Changes, t.Meanwhile = changes(cur.files, t.files), changes(began, cur.files)
	t.Source = Source{FS: t.files, Path: dir, Own: filepath.Join(dir, OwnFileName), Choice: filepath.Join(dir, ChoiceFileName), General: f.general, beside: t.files}
	t.Token = hash([]byte(string(cur.tip) + "|" + string(cur.applied) + "|" + t.files.sum(nil)))
	return t, nil
}

func (m memFS) sum(leaveOut func(name string) bool) string {
	h := sha256.New()
	for _, n := range slices.Sorted(maps.Keys(m)) {
		if leaveOut == nil || !leaveOut(n) {
			fmt.Fprintf(h, "%s\x00%d\x00%s", n, len(m[n]), m[n])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Sum names what these rules do with a mail: two sources with the same one sort alike. Empty: it cannot be told.
func (s Source) Sum() string {
	files, ok := s.FS.(memFS)
	if !ok || s.err != nil || len(files) == 0 {
		return ""
	}
	return files.sum(func(n string) bool { return n == CasesFile })
}

// Written is a file in the rule folder before and after a change; nil: there is none.
type Written struct {
	File          string
	Before, After []byte
}

// ErrDraftChanged: what is to be taken over is not what was looked at.
var ErrDraftChanged = lang.Error("Der Entwurf oder die geltenden Regeln haben sich gerade geändert. Bitte noch einmal ansehen, dann übernehmen.")

// TakeOverDraft makes the rules of a draft the ones that apply, as one version. token: Tried.Token of what was looked at; the cases that
// go elsewhere then are adapted. edited: DraftFiles.Edited.
//
// supplied is the folder with DraftFiles.Supplied, which the version makes the supplied state, also if the user chose to change no rule; empty: that
// stays.
//
// also does what belongs to the same step elsewhere: it hears which files are about to be written, and undo takes it back if the version cannot be
// made. title comes back empty if the rules stay as they are and only that was to do.
func (s Source) TakeOverDraft(dir string, base versions.ID, supplied string, decided, edited map[string]string, token string, also func(files []Written, title string) (undo func(), err error)) (title string, err error) {
	if s.folder == nil {
		return "", errNoVersions
	}
	editMu.Lock()
	defer editMu.Unlock()
	f := s.folder
	repo, err := versions.Open(f.dir)
	if err != nil {
		return "", err
	}
	if here, branch := repo.CheckedOut(); !here {
		return "", &InputError{"", lang.T("Im Regelordner ist gerade „%s“ ausgecheckt. Übernommen wird nur, solange dort „%s“ liegt.", branch, versions.Branch)}
	}
	t, err := s.TryDraft(dir, base, decided)
	if err != nil {
		return "", err
	}
	if t.Token != token {
		return "", ErrDraftChanged
	}
	if t.Problems != nil {
		return "", &InputError{"", lang.T("So lässt sich der Entwurf nicht übernehmen: ") + t.Problems[0].Error()}
	}
	if slices.ContainsFunc(t.Conflicts, func(c Conflict) bool { return c.Take == "" }) {
		return "", &InputError{"", lang.T("Der Entwurf und die geltenden Regeln widersprechen sich noch. Bitte erst entscheiden, was gelten soll.")}
	}
	files := t.files
	if t.Failed != nil {
		files = maps.Clone(files)
		if files[CasesFile], err = casesEdit(t.Failed, nil)(files[CasesFile]); err != nil {
			return "", err
		}
		if r := Inspect(files, f.general, f.ui); r.Problems != nil || r.Failed != nil {
			return "", &InputError{"", lang.T("Die Testfälle lassen sich nicht von selbst anpassen.")}
		}
	}
	changed := changes(t.cur.files, files)
	if changed != nil || t.cur.tip != t.cur.applied {
		title = draftTitle(slices.DeleteFunc(slices.Clone(changed), func(c Change) bool { // says nothing to the reader, unless it is all there is
			return c.Name == "$schema" && len(changed) > 1
		}), func(c Change) string {
			for _, version := range []memFS{files, t.cur.files} { // a deleted one is only in the second
				if r := f.ruleAt(version, c.File, c.Name); r != nil {
					return r.about()
				}
			}
			return ""
		})
	}
	var took versions.ID
	if supplied != "" {
		fresh, err := readFolder(os.DirFS(supplied))
		if err != nil {
			return "", err
		}
		if took, err = repo.Snapshot(fresh, firstTitle); err != nil {
			return "", err
		}
		if title == "" {
			title = lang.T("Neue mitgelieferte Regeln angesehen, nichts übernommen")
		} else if len(changed) > titleMost {
			title = suppliedTitle(changed)
		}
	}
	_, err = f.commitTaking(t.cur, took, files, nil, title, func(w *writer) error {
		todo, err := w.toWrite(t.cur.files, files, edited)
		if err != nil {
			return err
		}
		undo, err := also(todo, title)
		if err != nil {
			return err
		}
		w.undo = append(w.undo, undo)
		for _, x := range todo {
			if err := w.put(x.File, x.After); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if tip, e := repo.Tip(); e == nil && tip != t.cur.tip && s.TookDraft(t.cur.tip, title) {
			err = nil // the version is there; that it applies, now() writes down
		}
	}
	return title, err
}

// toWrite: what has to change in the folder, so that it is as the version to be made. A file that somebody edited there meanwhile keeps that.
func (w *writer) toWrite(applied, files memFS, edited map[string]string) (out []Written, err error) {
	all := maps.Clone(files)
	maps.Copy(all, applied)
	for n := range edited {
		all[n] = nil
	}
	for _, n := range slices.Sorted(maps.Keys(all)) {
		raw, ok, err := w.read(n)
		if err != nil {
			return nil, err
		}
		if !ok {
			raw = nil
		}
		there, want := raw, files[n]
		if ok {
			there = clean(raw)
		}
		sum, began := edited[n]
		if !applied.same(n, there, ok) && !(began && sum == TextSum(there)) {
			if !ok || want == nil || readable(n, there) != nil {
				continue
			}
			x, conflicts, err := merge(memFS{n: applied[n]}, memFS{n: there}, memFS{n: want}, nil)
			if err != nil || conflicts != nil {
				continue // it is the next edit by hand, and shows as one
			}
			want = x[n]
		}
		if _, will := files[n]; will == ok && bytes.Equal(raw, want) {
			continue
		}
		out = append(out, Written{n, raw, want})
	}
	return out, nil
}

// draftTitle: the title of the version in the history, with the first few changes. about says a rule in words, empty if it cannot be read.
func draftTitle(changed []Change, about func(Change) string) string {
	const most = titleMost
	if len(changed) == 0 {
		return lang.T("Zurück zur Version davor")
	}
	var out []string
	for i, c := range changed {
		if i == most {
			return lang.T("Entwurf: ") + strings.Join(out, ", ") + lang.T(" und %d weitere", len(changed)-most)
		}
		if c.What == "Regel" {
			if t := about(c); t != "" {
				out = append(out, lang.Word(c.What)+" "+lang.Word(c.How)+" ("+t+")")
				continue
			}
		}
		name := lang.T("%s „%s“", lang.Word(c.What), c.Said())
		if c.How != "geändert" {
			name += " " + lang.Word(c.How)
		}
		out = append(out, name)
	}
	return lang.T("Entwurf: ") + strings.Join(out, ", ")
}

// titleMost: so many changes the title of a version names.
const titleMost = 3

// suppliedTitle: newer supplied rules bring hundreds of cases and lists along, so the title only counts the rules.
func suppliedTitle(changed []Change) string {
	n := map[string]int{}
	for _, c := range changed {
		if c.What == "Regel" {
			n[c.How]++
		}
	}
	var out []string
	for _, how := range []string{"neu", "geändert", "gelöscht"} {
		if n[how] > 0 {
			out = append(out, fmt.Sprintf("%d %s", n[how], lang.Word(how)))
		}
	}
	title := lang.T("Entwurf mit neuen mitgelieferten Regeln")
	if out == nil {
		return title
	}
	return title + ": " + strings.Join(out, ", ")
}

// TookDraft: right after tip there is a version with this title. Asked after a take-over that was cut off.
func (s Source) TookDraft(tip versions.ID, title string) bool {
	if s.folder == nil {
		return false
	}
	repo, err := versions.Open(s.folder.dir)
	if err != nil {
		return false
	}
	now, err := repo.Tip()
	if err != nil {
		return false
	}
	log, _ := repo.Log(now, historyMax)
	i := slices.IndexFunc(log, func(v versions.Version) bool { return v.ID == tip })
	return i > 0 && log[i-1].Title == title
}

// Tip is the newest version, which a take-over goes on top of.
func (t *Tried) Tip() versions.ID { return t.cur.tip }

// PutBack undoes what a take-over that was cut off had written into the folder. A file that was changed since stays.
func (s Source) PutBack(files []Written) error {
	if s.folder == nil {
		return errNoVersions
	}
	editMu.Lock()
	defer editMu.Unlock()
	w := &writer{dir: s.folder.dir}
	var all []error
	for _, x := range files {
		b, ok, err := w.read(x.File)
		if err == nil && ok == (x.After != nil) && bytes.Equal(b, x.After) {
			err = w.set(x.File, x.Before)
		}
		all = append(all, err)
	}
	return errors.Join(all...)
}

// FolderName is what the interface calls a folder of these rules; the key if there is no such folder.
func (t *Tried) FolderName(key string) string {
	if t.files != nil {
		if folders, _, err := readFolders(fs.FS(t.files)); err == nil {
			if f, ok := folders.Get(key); ok {
				return f.Name()
			}
		}
	}
	return key
}
