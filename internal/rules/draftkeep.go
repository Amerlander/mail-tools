package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Keeping a rule of today that the draft takes out, switches off or changes: it comes back into the draft word for word, at the place where it stands
// today, with all it needs (the lists it names, its target folder) and the cases that went with it. The rest of the draft stays.

// KeepRule puts the rule of today back into the draft in dir. changed: it was not as today there.
func (t *Tried) KeepRule(dir, at, id string) (changed bool, err error) {
	return t.bring(dir, t.cur.files, at, id)
}

// bring does it with a rule of these files, called today here: they may also be the supplied ones (offer.go).
func (t *Tried) bring(dir string, from memFS, at, id string) (changed bool, err error) {
	s, err := t.editable()
	if err != nil {
		return false, err
	}
	now := t.folder.sourceOf(from)
	today, i, err := now.ruleAt(at, id)
	if errors.Is(err, ErrNoRule) {
		return false, &InputError{"", err.Error()}
	} else if err != nil {
		return false, err
	}
	rule := today.rules[i]
	there, err := s.Every()
	if err != nil {
		return false, err
	}
	for _, r := range there {
		if r.At == at && r.ID == id && r.Same(rule) {
			return false, nil
		}
	}

	p, with := Planned{edits: map[string]fileEdit{}}, s
	folders, err := s.Folders()
	if err != nil {
		return false, err
	}
	if _, ok := folders.Get(rule.Folder); !ok && !rule.Stays() {
		p.edits[FoldersFile] = func(raw []byte) ([]byte, error) { return bringFolder(from[FoldersFile], raw, rule.Folder) }
		if with, _, err = s.after(p.edits); err != nil {
			return false, err
		}
	}
	for _, r := range there { // the draft has moved it to another file, and an ID is there once
		a, b := r.FileAccount(), rule.FileAccount()
		if r.ID != id || r.At == at || a != b && a != "" && b != "" {
			continue
		}
		if _, _, err := now.ruleAt(r.At, id); err == nil {
			continue
		}
		p.edits[r.At] = func(raw []byte) ([]byte, error) {
			f, err := with.readRules(r.At, raw)
			if err != nil {
				return nil, err
			}
			if err := (RuleEdit{At: r.At, ID: id, Do: DeleteRule}).change(with, f, ""); err != nil {
				return nil, err
			}
			return Format(f.data), nil
		}
	}
	keep := func(raw []byte) (f *ruleFile, back map[string]bool, err error) {
		today, i, err := now.ruleAt(at, id) // read anew, it becomes part of the draft
		if err != nil {
			return nil, nil, err
		}
		if raw != nil {
			f, err = with.readRules(at, raw)
		} else { // the file is gone with its rules
			f = &ruleFile{at: at, data: jsonx.NewObject()}
			for _, k := range today.data.Keys() {
				if k != "lists" {
					f.data.Set(k, get(today.data, k))
				}
			}
			f.shared, err = with.lists()
		}
		if err != nil {
			return nil, nil, err
		}
		back, err = f.keep(today, i)
		if err == nil {
			err = with.compile(f)
		}
		if err != nil {
			return nil, nil, &InputError{"", lang.T("Mit dem Rest des Entwurfs geht diese Regel nicht mehr: ") + err.Error()}
		}
		return f, back, nil
	}
	raw, err := s.rawFile(at)
	if err != nil && !errors.Is(err, ErrNoRule) {
		return false, err
	}
	_, back, err := keep(raw)
	if err != nil {
		return false, err
	}
	if len(back) > 0 {
		lists, err := from.parsed(ListsFile)
		if err != nil {
			return false, err
		}
		p.edits[ListsFile] = addShared(asObject(lists), back)
	}
	p.edits[at] = func(raw []byte) ([]byte, error) {
		f, _, err := keep(raw)
		if err != nil {
			return nil, err
		}
		return Format(f.data), nil
	}
	if at != OwnFileName { // the cases leave out the own rules
		mine, err := t.folder.casesOf(from, at, id)
		if err != nil {
			return false, err
		}
		if len(mine) > 0 {
			p.edits[CasesFile] = func(raw []byte) ([]byte, error) { return bringCases(from[CasesFile], raw, mine) }
		}
	}
	if p.Rules, _, err = s.after(p.edits); err != nil {
		return false, err
	}
	if err := s.settle(&p); err != nil {
		return false, err
	}
	return true, writeEdits(dir, p.edits)
}

// ruleAt reads the file of a rule, and says where in it the rule is.
func (s Source) ruleAt(at, id string) (*ruleFile, int, error) {
	raw, err := s.rawFile(at)
	if err != nil {
		return nil, 0, err
	}
	f, err := s.readRules(at, raw)
	if err != nil {
		return nil, 0, err
	}
	i := f.index(id)
	if i < 0 {
		return nil, 0, ErrNoRule
	}
	return f, i, nil
}

// place: where key comes into list if it is to stand as in order: after the nearest one before it there that list has, too, else to the front.
func place(order, list []string, key string) int {
	for i := slices.Index(order, key) - 1; i >= 0; i-- {
		if j := slices.Index(list, order[i]); j >= 0 {
			return j + 1
		}
	}
	return 0
}

// both: those of a that b has, too, by name, so that the order does not count.
func both(a, b []string) []string { return slices.Sorted(slices.Values(common(a, b))) }

// keep puts rule i of today into f, instead of what f has of it. If it stands between the same rules as today, it stays where it is. back: the shared
// lists it needs that are gone from lists.json. They have to come back there; f counts with them already.
func (f *ruleFile) keep(today *ruleFile, i int) (back map[string]bool, err error) {
	ids := func(f *ruleFile) (out []string) {
		for _, r := range f.rules {
			out = append(out, r.ID)
		}
		return out
	}
	order, list, id := ids(today), ids(f), today.rules[i].ID
	j, used := slices.Index(list, id), f.used(nil)
	if j >= 0 {
		list, f.list = slices.Delete(list, j, j+1), slices.Delete(f.list, j, j+1)
	}
	if j < 0 || !slices.Equal(both(order[:i], list), both(list[:j], order)) {
		j = place(order, list, id)
	}
	others := f.used(nil)
	x := today.object(i)
	when, back := f.bringLists(today, get(x, "when"), others)
	if len(back) > 0 {
		changed := map[string]any{}
		for name := range back {
			changed[name] = get(today.shared.lists, name)
		}
		if f.shared, err = f.shared.with(changed); err != nil {
			return nil, err
		}
	}
	f.list = slices.Insert(f.list, j, any(x.Set("when", when)))
	f.data.Set("rules", f.list)
	f.dropLists(used)
	return back, nil
}

// bringLists gives f the lists of today that when names, and when with their names there. One that f has changed and others of its rules name keeps
// that; the one of today then comes in under another name.
//
// A shared list stays shared if it says there what it says today, or is gone: then it comes back (back). If it says something else now, every file goes by
// that, so the rule gets the one of today as a list of its file. Its name is never one of the shared lists: it would hide that one from the other
// rules of the file.
func (f *ruleFile) bringLists(today *ruleFile, when any, others map[string]bool) (renamed any, back map[string]bool) {
	from, to := today.scope(), f.scope()
	into := listsOf(f.data)
	back = map[string]bool{}
	brought := map[*jsonx.Object]string{}

	// lost: the shared list of today is gone, and with it at most others it names.
	var lost func(name string) bool
	lost = func(name string) bool {
		if isObj(get(to.shared, name)) {
			return false
		}
		alike := true
		eachRef(get(asObject(get(from.shared, name)), "patterns"), func(ref string) {
			alike = alike && (sameList(ref, scope{shared: from.shared}, scope{shared: to.shared}) || lost(ref))
		})
		return alike
	}
	var rename func(v any, in scope) any
	bring := func(name string, in scope) string {
		list, there := in.find(name)
		if as, ok := brought[list]; ok {
			return as
		}
		if _, hidden := into.Get(name); !hidden {
			if sameList(name, in, scope{shared: to.shared}) {
				return name
			}
			if !in.isOwn(name) && lost(name) {
				_, shared, _ := in.named("@" + name)
				for ref := range shared {
					if !isObj(get(to.shared, ref)) {
						back[ref] = true
					}
				}
				return name
			}
		}
		mine, as := rename(list, there), name
		for n := 2; ; n++ {
			if x, ok := into.Get(as); ok && same(x, mine) {
				break
			} else if ok && as == name && !others[name] {
				into.Set(as, mine)
				break
			} else if !ok && !isObj(get(to.shared, as)) && !back[as] {
				at := slices.Index(into.Keys(), name) + 1
				if as == name {
					at = place(from.own.Keys(), into.Keys(), name)
				}
				into = inserted(into, at, as, mine)
				break
			}
			as = fmt.Sprintf("%s-%d", name, n)
		}
		brought[list], others[as] = as, true
		return as
	}
	rename = func(v any, in scope) any { // finds them as eachRef does
		switch x := v.(type) {
		case string:
			if name, ok := strings.CutPrefix(x, "@"); ok {
				if l, _ := in.find(name); l != nil {
					return "@" + bring(name, in)
				}
			}
		case []any:
			out := make([]any, len(x))
			for i, y := range x {
				out[i] = rename(y, in)
			}
			return out
		case *jsonx.Object:
			out := jsonx.NewObject()
			for _, k := range x.Keys() {
				if y := get(x, k); k == "text" {
					out.Set(k, y)
				} else {
					out.Set(k, rename(y, in))
				}
			}
			return out
		}
		return v
	}
	renamed = rename(when, from)
	if into.Len() > 0 {
		f.data = put(f.data, "lists", into, "about", "$schema")
	}
	return renamed, back
}

// inserted: the object with a new key at this place.
func inserted(o *jsonx.Object, at int, key string, v any) *jsonx.Object {
	out := jsonx.NewObject()
	for _, k := range slices.Insert(o.Keys(), at, key) {
		if k == key {
			out.Set(k, v)
		} else {
			out.Set(k, get(o, k))
		}
	}
	return out
}

// bringFolder puts a target folder of today back, into its group.
func bringFolder(today, raw []byte, key string) ([]byte, error) {
	was, err := readFolderFile(today)
	if err != nil {
		return nil, err
	}
	f, err := readFolderFile(raw)
	if err != nil {
		return nil, err
	}
	x := was.entry(key)
	if x == nil {
		return nil, ErrNoRule
	}
	keys := func(list []*jsonx.Object) (out []string) {
		for _, x := range list {
			out = append(out, x.Str("key"))
		}
		return out
	}
	path := texts(get(x, "path"))
	for _, y := range f.list {
		there := texts(get(y, "path"))
		if there[0] == path[0] { // all under the same top folder have one colour
			x.Set("color", y.Str("color"))
		}
		if slices.Equal(there, path) {
			x.Set("icon", y.Str("icon"))
		}
	}
	f.list = slices.Insert(f.list, place(keys(was.list), keys(f.list), key), x)
	for _, g := range was.groups {
		folders := texts(get(g, "folders"))
		if len(f.groups) == 0 || !slices.Contains(folders, key) {
			continue
		}
		if i := slices.Index(keys(f.groups), g.Str("key")); i >= 0 {
			now := texts(get(f.groups[i], "folders"))
			f.groups[i].Set("folders", values(slices.Insert(now, place(folders, now, key), key)))
		} else {
			f.groups = slices.Insert(f.groups, place(keys(was.groups), keys(f.groups), g.Str("key")), g.Set("folders", []any{key}))
		}
	}
	return f.write(), nil
}

// casesOf: which cases of these files this rule takes, by their place in the file. Read as Inspect does.
func (f *folder) casesOf(files memFS, at, id string) (mine []int, err error) {
	raw := files[CasesFile]
	if raw == nil {
		return nil, nil
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("%s: %w", CasesFile, err)
	}
	s := Source{FS: files, General: f.general}
	usual, _ := s.OnlyAccount()
	accounts, err := s.Accounts()
	if err != nil {
		return nil, err
	}
	loaded, ask := map[string][]*Rule{}, newCaseCheck()
	for i, c := range cases {
		account := c.Account
		if account == "" {
			account = usual
		}
		if !slices.Contains(accounts, account) {
			account = ""
		}
		if loaded[account] == nil {
			if loaded[account], err = s.LoadAll(account); err != nil {
				return nil, err
			}
		}
		r, bad := ask.check(c, Enabled(loaded[account]))
		if bad != nil {
			r, _ = ask.check(c, loaded[account]) // it waits for a rule that is switched off
		}
		if r != nil && r.ID == id && r.At == at {
			mine = append(mine, i)
		}
	}
	return mine, nil
}

// bringCases puts these cases of today back where they stood, in the words they had. One the draft has with another folder is as today again.
func bringCases(today, raw []byte, mine []int) ([]byte, error) {
	was, head, tail, err := splitCases(today)
	if err != nil {
		return nil, err
	}
	var now []casePart
	if raw != nil {
		list, before, after, err := splitCases(raw)
		if err != nil {
			return nil, err
		}
		now = list
		if len(now) > 0 {
			head, tail = before, after
		}
	}
	if len(now) == 0 { // then the form of the file is that of today
		raw = today
	}
	names := func(list []casePart) (out []string) {
		for _, x := range list {
			name := caseName(x.v)
			for n := 2; slices.Contains(out, name); n++ {
				name = fmt.Sprintf("%s (%d)", caseName(x.v), n)
			}
			out = append(out, name)
		}
		return out
	}
	has := func(list []casePart, v *jsonx.Object) bool {
		return slices.ContainsFunc(list, func(x casePart) bool { return same(x.v, v) })
	}
	order := names(was)
	for _, i := range mine {
		if has(now, was[i].v) {
			continue
		}
		list := names(now)
		if j := slices.Index(list, order[i]); j >= 0 && !has(was, now[j].v) {
			now[j].text, now[j].v = was[i].text, was[i].v
			continue
		}
		now = slices.Insert(now, place(order, list, order[i]), was[i])
	}
	return joinCases(raw, head, now, tail), nil
}
