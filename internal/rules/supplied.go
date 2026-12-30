package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// The rule folder and the rules that came with Mail-Tools. An installation remembers the supplied rules it took over last, its supplied state: at
// first that is its first version. A draft that puts newer ones in (newer.go), or begins with the supplied rules again (here), moves it on once
// it is taken over: the version made then has the new state as its second parent, a commit of its own with only the supplied files, like a branch
// of a vendor in Git. So the state is written in the same step as the rules, and an earlier version still knows its own.
//
// A draft that begins with the supplied rules again is for „Neu einrichten“: what came with Mail-Tools is as this program brings it, also where
// it was changed or deleted since, and what the user added stays: rules, folders, groups, cases, the own rules, and which groups are on.

var errNotSupplied = lang.Error("Diese Regeln haben nicht mit den mitgelieferten begonnen.")

// suppliedState are supplied rules that were taken over.
type suppliedState struct {
	id    versions.ID // of the commit that has them
	files memFS
}

// suppliedStates: the last one at this version, or with all every one before it as well, newest first.
func (f *folder) suppliedStates(repo *versions.Repo, at versions.ID, all bool) (out []suppliedState, err error) {
	log, err := repo.Log(at, 1<<20)
	if err != nil {
		return nil, err
	}
	for i, v := range log {
		id := v.Took
		if id == "" && i == len(log)-1 {
			id = v.ID
		}
		if id == "" {
			continue
		}
		if own, err := repo.Log(id, 2); err != nil || len(own) != 1 || own[0].Title != firstTitle {
			continue // somebody merged a branch of theirs, or brought rules of their own
		}
		files, err := f.version(repo, id)
		if err != nil {
			continue
		}
		if out = append(out, suppliedState{id, files.supplied()}); !all {
			break
		}
	}
	if out == nil {
		return nil, errNotSupplied
	}
	return out, nil
}

// supplied: these files without what the user has beside them, the own rules and the choice of groups.
func (m memFS) supplied() memFS {
	out := maps.Clone(m)
	delete(out, OwnFileName)
	delete(out, ChoiceFileName)
	return out
}

// BeganSupplied: the rule folder began with the supplied rules, so there is something to go back to.
func (s Source) BeganSupplied() bool {
	if s.folder == nil || s.err != nil {
		return false
	}
	cur, err := s.folder.now()
	if err != nil {
		return false
	}
	root, err := s.folder.rootOf(cur.tip)
	return err == nil && root.state != nil
}

// program: the supplied rules of this program as they would stand in the folder, with the folders named in the language of now.
func (f *folder) program(now memFS) (memFS, error) {
	raw, err := readFolder(f.general)
	if err != nil {
		return nil, err
	}
	out := raw.clean().supplied()
	if out[CasesFile] != nil {
		out[CasesFile] = formatted(out[CasesFile])
	}
	out[FoldersFile], err = named(out[FoldersFile], out[FoldersFile], namesOf(now[FoldersFile]))
	return out, err
}

// inLanguageOf: a supplied state with the folders named as in now, so that a name in the other language is no change of the user's.
func (f *folder) inLanguageOf(now, state memFS) (memFS, error) {
	general := state[FoldersFile]
	if namesOf(general) != lang.German {
		var err error
		if general, err = fs.ReadFile(f.general, FoldersFile); err != nil {
			return nil, err
		}
	}
	out := maps.Clone(state)
	var err error
	out[FoldersFile], err = named(state[FoldersFile], general, namesOf(now[FoldersFile]))
	return out, err
}

// suppliedSides: the supplied state at this version and the supplied rules of this program, both with the folders named as in now.
func (f *folder) suppliedSides(at versions.ID, now memFS) (base, fresh memFS, err error) {
	repo, err := versions.Open(f.dir)
	if err != nil {
		return nil, nil, err
	}
	last, err := f.suppliedStates(repo, at, false)
	if err != nil {
		return nil, nil, err
	}
	if base, err = f.inLanguageOf(now, last[0].files); err != nil {
		return nil, nil, err
	}
	fresh, err = f.program(now)
	return base, fresh, err
}

// ForDraftSupplied is ForDraft with the supplied rules of this program instead of what became of them.
func (s Source) ForDraftSupplied() (*DraftFiles, error) {
	out, err := s.ForDraft()
	if err != nil {
		return nil, err
	}
	f := s.folder
	repo, err := versions.Open(f.dir)
	if err != nil {
		return nil, err
	}
	before, err := f.suppliedStates(repo, out.Base, true)
	if err != nil {
		return nil, err
	}
	now := out.rules()
	fresh, err := f.program(now)
	if err != nil {
		return nil, err
	}
	files, err := resupply(before, fresh, now)
	if err == nil {
		if r := Inspect(files, f.general, f.ui); r.Problems != nil {
			err = r.Problems[0]
		}
	}
	if err != nil {
		return nil, lang.Errorf("Deine eigenen Regeln passen nicht mit den mitgelieferten zusammen: %w", err)
	}
	last, err := f.inLanguageOf(now, before[0].files)
	if err != nil {
		return nil, err
	}
	out.put(files, last, fresh)
	return out, nil
}

// rules: the files that count, without the instructions beside them.
func (d *DraftFiles) rules() memFS {
	out := maps.Clone(memFS(d.Files))
	maps.DeleteFunc(out, func(n string, _ []byte) bool { return !inFolder(n) })
	return out
}

// put: the draft begins with these rules instead, and moves the supplied state from last to fresh.
func (d *DraftFiles) put(files, last, fresh memFS) {
	maps.DeleteFunc(d.Files, func(n string, _ []byte) bool { return inFolder(n) })
	maps.Copy(d.Files, files)
	if last.sum(nil) != fresh.sum(nil) {
		d.Supplied = fresh
	}
}

// cameWith: the entries that came with Mail-Tools, then or now. Rules and cases count wherever they stand by now, everything else in its file.
type cameWith map[string]bool

func (k cameWith) key(file, what, name string) string {
	if what == "Regel" || what == "Testfall" {
		file = ""
	}
	return file + "|" + what + "|" + name
}

func (k cameWith) add(files memFS) error {
	for n, b := range files {
		list, ok := entries(n, b)
		if !ok {
			return lang.Errorf("%s lässt sich nicht lesen.", n)
		}
		for _, e := range list {
			k[k.key(n, e.what, e.key)] = true
		}
	}
	return nil
}

// resupply puts the supplied rules and what the user added to them together.
func resupply(before []suppliedState, supplied, now memFS) (memFS, error) {
	came := cameWith{}
	err := came.add(supplied)
	for _, state := range before {
		err = errors.Join(err, came.add(state.files))
	}
	if err != nil {
		return nil, err
	}
	out := memFS{}
	all := maps.Clone(supplied)
	maps.Copy(all, now)
	for _, n := range slices.Sorted(maps.Keys(all)) {
		s, isSupplied := supplied[n]
		w, isNow := now[n]
		if !isNow || !isSupplied && (n == OwnFileName || n == ChoiceFileName) {
			out[n] = all[n]
			continue
		}
		there, err := jsonx.Parse(w)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if !isSupplied {
			mine, some, err := came.part(n, there, false)
			if err != nil {
				return nil, err
			}
			if some {
				out[n] = keepText(w, Format(mine))
			}
			continue
		}
		fresh, err := jsonx.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		// What came with Mail-Tools counts as unchanged since, so that the supplied side wins there; everything else only the user has.
		base, _, err := came.part(n, there, true)
		if err != nil {
			return nil, err
		}
		m := &merger{file: n}
		got := m.doc(base, fresh, there)
		if len(m.conflicts) > 0 {
			return nil, lang.Errorf("%s: %s „%s“", n, lang.Word(m.conflicts[0].What), m.conflicts[0].Name)
		}
		out[n] = keepText(w, Format(got))
	}
	return out, nil
}

// keepText: a file that says the same stays as it is laid out.
func keepText(old, neu []byte) []byte {
	if string(formatted(old)) == string(neu) {
		return old
	}
	return neu
}

// part is the file with only the entries that came with Mail-Tools, or only the others. some: there is an entry left, not only fields.
func (k cameWith) part(file string, v any, came bool) (out any, some bool, err error) {
	list := func(what string, l []any) ([]any, error) {
		x, ok := listOf(l)
		if !ok {
			return nil, lang.Errorf("%s: zwei Einträge heißen gleich.", file)
		}
		left := []any{}
		for _, name := range x.keys {
			if k[k.key(file, what, name)] != came {
				continue
			}
			e := x.at[name]
			if g, ok := e.(*jsonx.Object); ok && what == "Gruppe" && came { // a folder the user added to a supplied group
				e = k.group(file, g)
			}
			left = append(left, e)
		}
		some = some || len(left) > 0
		return left, nil
	}
	o, isObject := v.(*jsonx.Object)
	if !isObject {
		l, ok := v.([]any)
		if !ok {
			return v, true, nil
		}
		out, err := list(entryName(file, ""), l)
		return out, some, err
	}
	left := jsonx.NewObject()
	for _, key := range o.Keys() {
		what, x := entryName(file, key), get(o, key)
		switch x := x.(type) {
		case []any:
			l, err := list(what, x)
			if err != nil {
				return nil, false, err
			}
			left.Set(key, l)
		case *jsonx.Object:
			sub := jsonx.NewObject()
			for _, name := range x.Keys() {
				if k[k.key(file, what, name)] == came {
					sub.Set(name, get(x, name))
					some = true
				}
			}
			left.Set(key, sub)
		default:
			left.Set(key, x)
		}
	}
	return left, some, nil
}

func (k cameWith) group(file string, g *jsonx.Object) *jsonx.Object {
	out := jsonx.NewObject()
	for _, f := range g.Keys() {
		v := get(g, f)
		if l, ok := v.([]any); ok && f == "folders" {
			v = slices.DeleteFunc(slices.Clone(l), func(x any) bool {
				name, _ := x.(string)
				return !k[k.key(file, "Ordner", name)]
			})
		}
		out.Set(f, v)
	}
	return out
}
