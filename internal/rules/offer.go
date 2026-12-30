package rules

import (
	"os"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// What a draft with newer supplied rules (newer.go) leaves to the user: where they changed or deleted something and Mail-Tools brings a better one, theirs
// counts, and the other one can be chosen instead, one by one. The choice is a change of the draft like any other, so nothing keeps it but the files.

// Offer is one of these.
type Offer struct {
	ID      string
	What    string // „Regel“, „Liste“, „Art von Mail“, „Ordner“, „Gruppe“
	File    string // of the supplied one
	Name    string // a folder and a group by the name the interface gives them
	Deleted bool   // the user has deleted this rule
	Taken   bool   // the draft has the supplied one

	Mine, New *Rule    // of a rule; Mine is nil if it is deleted
	Fields    []Differ // of a folder or a group: what both sides changed
	OnlyMine  Part     // of a list or a kind: what only one of the sides has
	OnlyNew   Part
	Users     []*Rule // the rules of the draft that go by the list or the kind

	key string
}

// Differ is a field of a folder or a group.
type Differ struct {
	Name      string // „Name“, „Symbol“ …
	Mine, New string
	field     string
}

// offerSides are the files an offer compares.
type offerSides struct{ base, fresh, began, now, draft memFS }

// Offers compares the draft with the supplied rules in the folder supplied. base: the version the draft began with.
func (t *Tried) Offers(supplied string, base versions.ID) ([]Offer, error) {
	if t.Problems != nil {
		return nil, nil
	}
	s, err := t.offerSides(supplied, base)
	if err != nil {
		return nil, err
	}
	out, err := t.offeredRules(s)
	if err != nil {
		return nil, err
	}
	more, err := t.offeredEntries(s)
	return append(out, more...), err
}

func (t *Tried) offerSides(supplied string, base versions.ID) (s offerSides, err error) {
	raw, err := readFolder(os.DirFS(supplied))
	if err != nil {
		return s, err
	}
	s = offerSides{fresh: raw.clean(), began: t.began, now: t.cur.files, draft: t.files}
	s.base, _, err = t.folder.suppliedSides(base, t.began)
	return s, err
}

func (t *Tried) offeredRules(s offerSides) (out []Offer, err error) {
	var by [5]map[string]*Rule
	for i, files := range []memFS{s.base, s.fresh, s.began, s.now, s.draft} {
		if by[i], err = t.folder.byID(files); err != nil {
			return nil, err
		}
	}
	was, err := s.base.placesOf()
	if err != nil {
		return nil, err
	}
	mine, err := s.began.placesOf()
	if err != nil {
		return nil, err
	}
	list, err := t.folder.sourceOf(s.fresh).Every()
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		old, began, now, draft := by[0][r.ID], by[2][r.ID], by[3][r.ID], by[4][r.ID]
		o := Offer{ID: "Regel|" + r.ID, What: "Regel", File: r.At, Name: r.ID, New: r, Mine: now, key: r.ID}
		switch {
		case !better(old, r) || began == nil && old == nil:
			continue
		case began == nil:
			o.Deleted, o.Taken, o.Mine = true, draft != nil, nil
		case draft == nil || now == nil: // taken out since
			continue
		case old != nil && began.At == old.At && same(withoutOff(was[r.ID][old.At]), withoutOff(mine[r.ID][began.At])):
			continue // the user has not changed it, so the draft has the new one
		case began.behaviour() == r.behaviour():
			continue
		default:
			o.Taken = draft.meaning() == r.meaning()
			off := *r // it stays switched off as theirs is (Take)
			off.Disabled = draft.Disabled
			o.New = &off
		}
		out = append(out, o)
	}
	return out, nil
}

// offeredEntries: the lists, kinds, folders and groups.
func (t *Tried) offeredEntries(s offerSides) (out []Offer, err error) {
	for _, n := range sortedNames(s.fresh) {
		if n == CasesFile {
			continue // they come and go with their rules
		}
		sides := [5]map[string]entry{}
		var order []string
		for i, files := range []memFS{s.base, s.fresh, s.began, s.now, s.draft} {
			list, ok := entries(n, files[n])
			if !ok {
				return nil, lang.Errorf("%s lässt sich nicht lesen.", n)
			}
			sides[i] = map[string]entry{}
			for _, e := range list {
				k := e.what + "|" + e.key
				if sides[i][k] = e; i == 1 {
					order = append(order, k)
				}
			}
		}
		for _, k := range order {
			b, d, w, now, draft := sides[0][k].v, sides[1][k], sides[2][k].v, sides[3][k], sides[4][k]
			if w == nil || now.v == nil || draft.v == nil {
				continue
			}
			o := Offer{ID: d.what + "|" + n + "|" + d.key, What: d.what, File: n, Name: draft.name, key: d.key}
			switch d.what {
			case "Liste", "Art von Mail":
				if _, settled := one(b, d.v, w); settled {
					continue
				}
				o.Taken = same(draft.v, d.v)
				o.OnlyMine, o.OnlyNew = differing(now.v, d.v)
				if o.Users, err = t.usersOf(n, d.what, d.key); err != nil {
					return nil, err
				}
				if len(o.Users) == 0 {
					continue // no rule of the draft goes by it
				}
			case "Ordner", "Gruppe":
				x, y, z, theirs, here := asObject(b), asObject(d.v), asObject(w), asObject(now.v), asObject(draft.v)
				o.Taken = true
				for _, f := range offeredFields[d.what] {
					if _, settled := one(get(x, f.field), get(y, f.field), get(z, f.field)); settled {
						continue
					}
					f.Mine, f.New = said1(get(theirs, f.field)), said1(get(y, f.field))
					o.Taken = o.Taken && same(get(here, f.field), get(y, f.field))
					o.Fields = append(o.Fields, f)
				}
				if o.Fields == nil {
					continue
				}
			default:
				continue
			}
			out = append(out, o)
		}
	}
	return out, nil
}

// offeredFields: what a folder or a group is made of, but which folders are in the group: those of both sides go together (merger.field).
var offeredFields = map[string][]Differ{
	"Ordner": {{Name: "Name", field: "path"}, {Name: "Symbol", field: "icon"}, {Name: "Farbe", field: "color"}, {Name: "übliche Namen", field: "usual"}, {Name: "kein Spam-Ordner", field: "notJunk"}},
	"Gruppe": {{Name: "Name", field: "name"}, {Name: "Text", field: "text"}, {Name: "von Anfang an eingeschaltet", field: "on"}},
}

func asObject(v any) *jsonx.Object {
	o, _ := v.(*jsonx.Object)
	return o
}

// said1 is the value of such a field in a word or two.
func said1(v any) string {
	if on, ok := v.(bool); ok || v == nil {
		if ok && !on {
			return lang.T("nein")
		} else if ok {
			return lang.T("ja")
		}
		return "–"
	}
	if s, ok := v.(string); ok {
		return s
	}
	return strings.Join(texts(v), " / ")
}

// differing: what only one of two lists looks for, read out as in the sentence of a rule; of kinds the lines of the file.
func differing(mine, fresh any) (onlyMine, onlyNew Part) {
	of := func(v any) (list []any) {
		if list, ok := get(asObject(v), "patterns").([]any); ok {
			return list
		}
		for l := range strings.SplitSeq(lines(v), "\n") {
			list = append(list, any(strings.Trim(l, " ,")))
		}
		return list
	}
	a, b := of(mine), of(fresh)
	only := func(a, b []any) Part {
		var out []Pattern
		for _, x := range a {
			if !slices.ContainsFunc(b, func(y any) bool { return same(x, y) }) {
				out = append(out, readable1(x))
			}
		}
		s := &sentence{}
		s.values(listPattern(out))
		return s.parts[0]
	}
	onlyMine, onlyNew = only(a, b), only(b, a)
	both := common(onlyMine.Values, onlyNew.Values) // two expressions that differ elsewhere
	for _, p := range []*Part{&onlyMine, &onlyNew} {
		if p.Values = slices.DeleteFunc(p.Values, func(v string) bool { return slices.Contains(both, v) }); len(p.Values) == 0 && p.Patterns == 0 && both != nil {
			p.Patterns = 1
		}
	}
	return onlyMine, onlyNew
}

// readable1: a pattern of a list, to be read out. The other list it may be is named.
func readable1(v any) Pattern {
	s, ok := v.(string)
	if !ok {
		s = asObject(v).Str("text")
	} else if m := regexForm.FindStringSubmatch(s); m != nil {
		if re, err := compileRegex(m[1], m[2]); err == nil {
			return regexPattern(re)
		}
	}
	return textPattern(s)
}

// usersOf: the rules of the draft that name this list or kind, also through others.
func (t *Tried) usersOf(file, what, key string) (out []*Rule, err error) {
	kinds := map[string]bool{}
	if what == "Art von Mail" {
		kinds[key] = true
	}
	src := t.folder.sourceOf(t.files)
	if file == KindsFile { // kinds that name it, and those that name them
		v, err := t.files.parsed(file)
		if err != nil {
			return nil, err
		}
		o := asObject(v)
		for _, x := range entriesOf(o) {
			named := map[string]bool{}
			kindsIn(asObject(x), named)
			if what == "Liste" && (&ruleFile{data: o, list: []any{x}}).used(nil)[key] || anyOf(named, kinds) {
				kinds[asObject(x).Str("key")] = true
			}
		}
	}
	for _, n := range sortedNames(t.files) {
		if !suppliedRules(n) && n != OwnFileName || file != KindsFile && file != ListsFile && n != file {
			continue
		}
		f, err := src.readRules(n, t.files[n])
		if err != nil {
			return nil, err
		}
		for i, x := range f.list {
			named := map[string]bool{}
			kindsIn(x, named)
			if file == n && f.used(x)[key] || file == ListsFile && f.usedShared(x)[key] || file == KindsFile && anyOf(named, kinds) {
				out = append(out, f.rules[i])
			}
		}
	}
	return out, nil
}

func anyOf(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

func sortedNames(m memFS) (out []string) {
	for n := range m {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Take chooses the supplied one of an offer (on), or that of the user again. changed: the draft had the other one.
func (t *Tried) Take(dir, supplied string, base versions.ID, id string, on bool) (o Offer, changed bool, err error) {
	list, err := t.Offers(supplied, base)
	if err != nil {
		return o, false, err
	}
	i := slices.IndexFunc(list, func(o Offer) bool { return o.ID == id })
	if i < 0 {
		return o, false, &InputError{"", lang.T("Das steht im Entwurf nicht mehr zur Wahl. Seite neu laden.")}
	}
	if o = list[i]; o.Taken == on {
		return o, false, nil
	}
	s, err := t.offerSides(supplied, base)
	if err != nil {
		return o, false, err
	}
	draft, err := t.folder.byID(t.files)
	if err != nil {
		return o, false, err
	}
	switch {
	case o.What == "Regel" && on:
		from := s.fresh
		if r := draft[o.Name]; r != nil && r.Disabled { // it stays switched off
			if from, err = from.edited(map[string]fileEdit{o.File: switchOff(o.Name)}); err != nil {
				return o, false, err
			}
		}
		_, err = t.bring(dir, from, o.File, o.Name)
	case o.What == "Regel" && o.Deleted:
		_, err = t.EditRule(dir, RuleEdit{At: draft[o.Name].At, ID: o.Name, Do: DeleteRule})
	case o.What == "Regel":
		_, err = t.bring(dir, s.now, o.Mine.At, o.Name)
	default:
		from := s.now
		if on {
			from = s.fresh
		}
		err = t.takeEntry(dir, o, from)
	}
	return o, err == nil, err
}

func switchOff(id string) fileEdit {
	return func(raw []byte) ([]byte, error) {
		v, err := jsonx.Parse(raw)
		if err != nil {
			return nil, err
		}
		list := entriesOf(asObject(v))
		for i, x := range list {
			if r := asObject(x); r.Str("id") == id {
				list[i] = switched(r, true)
			}
		}
		return Format(v), nil
	}
}

// takeEntry gives the draft the list, the kind, or the fields of the folder or group as they are in from.
func (t *Tried) takeEntry(dir string, o Offer, from memFS) error {
	s, err := t.editable()
	if err != nil {
		return err
	}
	p := Planned{edits: map[string]fileEdit{o.File: func(raw []byte) ([]byte, error) {
		v, err := memFS{o.File: raw}.parsed(o.File)
		if err != nil {
			return nil, err
		}
		w, err := from.parsed(o.File)
		if err != nil {
			return nil, err
		}
		file, other := asObject(v), asObject(w)
		switch o.What {
		case "Liste":
			lists := listsOf(file)
			if _, ok := lists.Get(o.key); !ok {
				return nil, ErrNoRule
			}
			lists.Set(o.key, get(listsOf(other), o.key))
			if o.File == ListsFile {
				lists, _ = withNamed(lists, sharedConditions(lists), nil, other)
				file.Set("lists", lists)
				break
			}
			shared, err := t.files.sharedOf()
			if err != nil {
				return nil, err
			}
			if o.File == KindsFile {
				shared = nil
			}
			file, _ = withLists(file, shared, other)
		case "Art von Mail":
			there, _ := listOf(get(other, "kinds"))
			list := entriesOf(file)
			for i, x := range list {
				if asObject(x).Str("key") == o.key {
					list[i] = there.at[o.key]
				}
			}
			file, _ = withLists(file, nil, other)
		case "Ordner":
			(&folderFile{list: objectsIn(file, "folders")}).takeFields(o, &folderFile{list: objectsIn(other, "folders")})
		case "Gruppe":
			(&folderFile{list: objectsIn(file, "groups")}).takeFields(o, &folderFile{list: objectsIn(other, "groups")})
		}
		return Format(file), nil
	}}}
	if p.Rules, _, err = s.after(p.edits); err != nil {
		return err
	}
	if err := s.settle(&p); err != nil {
		return err
	}
	return writeEdits(dir, p.edits)
}

// takeFields: those both sides changed. Folders under the same top one keep one colour, and those that are one mailbox folder one symbol.
func (f *folderFile) takeFields(o Offer, from *folderFile) {
	x, y := f.entry(o.key), from.entry(o.key)
	if x == nil || y == nil {
		return
	}
	was := texts(get(x, "path"))
	for _, d := range o.Fields {
		v := get(y, d.field)
		if v == nil {
			x.Delete(d.field)
		} else {
			x.Set(d.field, v)
		}
		for _, z := range f.list {
			path := texts(get(z, "path"))
			if was != nil && (d.field == "color" && path[0] == was[0] || d.field == "icon" && slices.Equal(path, was)) {
				z.Set(d.field, v)
			}
		}
	}
}
