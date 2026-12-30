package rules

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Lists of patterns that several rule files need stand once, in lists.json beside folders.json, and every rule file names them with "@name" like
// its own. A set without the file has none.
//
//	{ "lists": { "name": { "note": "…", "patterns": […] }, … } }
//
// If a rule file has a list of the same name, its own counts there: otherwise newer supplied rules could make a file of the user's unreadable
// (Shadows names such lists). A shared list sees shared ones only, so it means the same in every file. The kinds of mail (kinds.json) keep lists of
// their own, because they also apply to sets that have no lists.json, or another one.

// ListsFile lies in the rule folder, next to common/.
const ListsFile = "lists.json"

// sharedLists is this file, read. It is never nil where a Source gives it; its objects are not to be changed.
type sharedLists struct {
	lists    *jsonx.Object
	patterns map[string][]Pattern
}

func parseLists(raw []byte) (*sharedLists, error) {
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil, lang.Errorf("%s: kein gueltiges JSON (%v)", ListsFile, err)
	}
	return compileLists(data)
}

func compileLists(data any) (out *sharedLists, err error) {
	c := &compiler{file: ListsFile, resolved: map[string][]Pattern{}, resolving: map[string]bool{}}
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, failure(r)
		}
	}()
	o, ok := data.(*jsonx.Object)
	if !ok || o == nil || get(o, "lists") == nil {
		c.fail("", lang.T(`erwartet ein Objekt { "lists": {...} }`))
	}
	c.onlyKeys(o, []string{"$schema", "about", "lists"}, "")
	c.text(o, "about", "")
	c.readLists(o)
	c.checkLists()
	return &sharedLists{c.lists, c.resolved}, nil
}

// with: the lists with these instead of what they were, or added.
func (l *sharedLists) with(changed map[string]any) (*sharedLists, error) {
	lists := jsonx.NewObject()
	for _, k := range l.lists.Keys() {
		lists.Set(k, get(l.lists, k))
	}
	for _, k := range slices.Sorted(maps.Keys(changed)) {
		lists.Set(k, changed[k])
	}
	return compileLists(jsonx.NewObject().Set("lists", lists))
}

// ListsText: the file as it counts for the fingerprint of the rules; nil: there is none.
func (s Source) ListsText() ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	raw, err := fs.ReadFile(s.FS, ListsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (s Source) lists() (*sharedLists, error) {
	raw, err := s.ListsText()
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return &sharedLists{lists: jsonx.NewObject()}, nil
	}
	l, err := parseLists(raw)
	if err != nil && s.Path != "" {
		err = lang.Errorf("Regelordner %s: %w", s.Path, err)
	}
	return l, err
}

// scope is where "@name" is looked up: in a rule file its own lists, then the shared ones; in a shared list only these (own is nil).
type scope struct{ own, shared *jsonx.Object }

// find: the list, and where the ones it names are looked up.
func (s scope) find(name string) (l *jsonx.Object, in scope) {
	if l, _ := get(s.own, name).(*jsonx.Object); l != nil {
		return l, s
	}
	l, _ = get(s.shared, name).(*jsonx.Object)
	return l, scope{shared: s.shared}
}

// isOwn: the name means a list of the file.
func (s scope) isOwn(name string) bool { return isObj(get(s.own, name)) }

// patterns: everything the list looks for, those of the lists it names in their place, so that two can be compared wherever they stand. nil: there
// is no such list.
func (s scope) patterns(name string) []any {
	open := map[*jsonx.Object]bool{}
	var list func(l *jsonx.Object, in scope) []any
	var spread func(v []any, in scope) []any
	list = func(l *jsonx.Object, in scope) []any {
		open[l] = true
		defer delete(open, l)
		ps, _ := get(l, "patterns").([]any)
		return spread(ps, in)
	}
	spread = func(v []any, in scope) []any {
		out := []any{}
		for _, x := range v {
			if a, ok := x.([]any); ok {
				out = append(out, spread(a, in))
				continue
			}
			if s, ok := x.(string); ok && strings.HasPrefix(s, "@") {
				if l, there := in.find(s[1:]); l != nil && !open[l] {
					out = append(out, list(l, there)...)
					continue
				}
			}
			out = append(out, x)
		}
		return out
	}
	l, in := s.find(name)
	if l == nil {
		return nil
	}
	return list(l, in)
}

// sameList: the name means the same in both.
func sameList(name string, a, b scope) bool {
	x, y := a.patterns(name), b.patterns(name)
	return x != nil && y != nil && same(x, y)
}

// eachRef calls fn with every list a condition or the patterns of a list name.
func eachRef(v any, fn func(name string)) {
	switch x := v.(type) {
	case string:
		if name, ok := strings.CutPrefix(x, "@"); ok {
			fn(name)
		}
	case []any:
		for _, y := range x {
			eachRef(y, fn)
		}
	case *jsonx.Object:
		for _, k := range x.Keys() {
			if k != "text" { // { "text": "@x" } is that text
				eachRef(get(x, k), fn)
			}
		}
	}
}

// named: the lists v names, also through others, those of the file and the shared ones. missing: names of no list.
func (s scope) named(v any) (own, shared, missing map[string]bool) {
	own, shared, missing = map[string]bool{}, map[string]bool{}, map[string]bool{}
	var walk func(v any, in scope)
	walk = func(v any, in scope) {
		eachRef(v, func(name string) {
			l, there := in.find(name)
			seen := shared
			if in.isOwn(name) {
				seen = own
			} else if l == nil {
				seen = missing
			}
			if !seen[name] {
				seen[name] = true
				walk(get(l, "patterns"), there)
			}
		})
	}
	walk(v, s)
	return own, shared, missing
}

// Shadow is a list of a rule file with the name of a shared one, which therefore does not count in that file.
type Shadow struct {
	File, Name string
	Same       bool // both look for the same, so the one of the file is not needed
}

func (x Shadow) String() string {
	if x.Same {
		return lang.T("%s hat eine eigene Liste „%s“, die genauso in %s steht. Sie ist überflüssig.", x.File, x.Name, ListsFile)
	}
	return lang.T("%s hat eine eigene Liste „%s“, die von der in %s abweicht. In dieser Datei gilt die eigene.", x.File, x.Name, ListsFile)
}

// Shadows names these lists in the set of rules in fsys. They are no mistake, but easily overlooked.
func Shadows(fsys fs.FS) (out []Shadow, err error) {
	raw, err := readFolder(fsys)
	if err != nil {
		return nil, err
	}
	files := raw.clean()
	shared, err := files.sharedOf()
	if err != nil {
		return nil, err
	}
	for _, n := range sortedNames(files) {
		if !suppliedRules(n) && n != OwnFileName {
			continue
		}
		v, err := files.parsed(n)
		if err != nil {
			return nil, err
		}
		own := listsOf(asObject(v))
		for _, name := range own.Keys() {
			if _, ok := shared.Get(name); ok {
				out = append(out, Shadow{n, name, sameList(name, scope{own, shared}, scope{shared: shared})})
			}
		}
	}
	return out, nil
}

// sharedOf: the shared lists of these files, as they stand there.
func (m memFS) sharedOf() (*jsonx.Object, error) {
	v, err := m.parsed(ListsFile)
	if err != nil {
		return nil, err
	}
	return listsOf(asObject(v)), nil
}

// changeShared puts these lists into lists.json, where each of them is already.
func changeShared(changed map[string]any) fileEdit {
	return func(raw []byte) ([]byte, error) {
		files := memFS{}
		if raw != nil {
			files[ListsFile] = raw
		}
		v, err := files.parsed(ListsFile)
		if err != nil {
			return nil, err
		}
		lists := listsOf(asObject(v))
		for _, name := range slices.Sorted(maps.Keys(changed)) {
			if _, ok := lists.Get(name); !ok {
				return nil, &InputError{"lists", lang.T("Die gemeinsame Liste „%s“ kam erst nach Beginn des Entwurfs dazu und lässt sich nur unter „Regeln“ ändern.", name)}
			}
			lists.Set(name, changed[name])
		}
		return Format(v), nil
	}
}

// addShared puts lists that lists.json has not into it, at the place they have in from, which is another state of that file.
func addShared(from *jsonx.Object, names map[string]bool) fileEdit {
	return func(raw []byte) ([]byte, error) {
		if raw == nil {
			raw = Format(headed(jsonx.NewObject(), from))
		}
		v, err := memFS{ListsFile: raw}.parsed(ListsFile)
		if err != nil {
			return nil, err
		}
		o := asObject(v)
		lists, order := listsOf(o), listsOf(from).Keys()
		for _, name := range order {
			if _, ok := lists.Get(name); names[name] && !ok {
				lists = inserted(lists, place(order, lists.Keys(), name), name, get(listsOf(from), name))
			}
		}
		return Format(put(o, "lists", lists, "about", "$schema")), nil
	}
}
