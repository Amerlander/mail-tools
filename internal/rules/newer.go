package rules

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Newer supplied rules for an installation that has its own rule folder by now. Nothing of it applies by itself: it becomes a draft, which the user
// tries, changes, takes over or throws away like any other.
//
// Three states are compared: the supplied rules taken over last (supplied.go), those of this program, and what applies.
//
//	unchanged by the user, and there is a better one    renewed
//	new                                                 comes in, with its folder
//	only switched off                                   renewed, and stays off
//	changed by the user, and there is a better one      theirs stays, and the draft offers the other one (offer.go)
//	deleted by the user, and there is a better one      stays away, and is offered as well
//	does not come with Mail-Tools any more              unchanged it goes, changed it stays
//
// The same goes for folders, groups, lists, kinds and cases. Unlike in merge.go both sides may have changed one entry, and then the user's counts.

// News says what the supplied rules of this program have that the ones taken over last had not.
type News struct {
	New    int               // rules that were not there
	Better int               // that sort other mails now, or elsewhere. Those the user has deleted do not count, and neither do new words in a note
	Rules  map[string]string // these rules, ID -> what names the improvement
}

// Any: there is something to look at.
func (n News) Any() bool { return len(n.Rules) > 0 }

var newsOf = struct {
	sync.Mutex
	at map[string]knownNews // folder ->
}{at: map[string]knownNews{}}

type knownNews struct {
	key  string
	news News
}

// News is empty for rules that did not begin with the supplied ones.
func (s Source) News() (News, error) {
	if s.folder == nil || s.err != nil {
		return News{}, s.err
	}
	f := s.folder
	cur, err := f.now()
	if err != nil {
		return News{}, err
	}
	root, err := f.rootOf(cur.tip)
	if err != nil || root.supplied == nil {
		return News{}, err
	}
	fresh, err := f.program(cur.files)
	if err != nil {
		return News{}, err
	}
	key := strings.Join([]string{string(root.state.id), string(cur.applied), fresh.sum(nil)}, "|")
	newsOf.Lock()
	defer newsOf.Unlock()
	if known := newsOf.at[f.dir]; known.key == key {
		return known.news, nil
	}
	var sets [3]map[string]*Rule
	for i, files := range []memFS{root.state.files, fresh, cur.files} {
		if sets[i], err = f.byID(files); err != nil {
			return News{}, err
		}
	}
	last, now, out := sets[0], sets[2], News{Rules: map[string]string{}}
	for id, r := range sets[1] {
		switch was, mine := last[id], now[id]; {
		case was == nil && mine == nil:
			out.New++
		case mine != nil && better(was, r) && mine.behaviour() != r.behaviour():
			out.Better++
		default:
			continue
		}
		out.Rules[id] = TextSum([]byte(r.behaviour()))
	}
	newsOf.at[f.dir] = knownNews{key, out}
	return out, nil
}

// byID: the rules of these files but the own ones.
func (f *folder) byID(files memFS) (map[string]*Rule, error) {
	list, err := f.sourceOf(files).Every()
	if err != nil {
		return nil, err
	}
	out := map[string]*Rule{}
	for _, r := range list { // a common one comes last, and counts before one of an account with the same ID
		if !r.Own {
			out[r.ID] = r
		}
	}
	return out, nil
}

// Reasons gives the note of a rule as a reason for the user: empty where it came with Mail-Tools, whose notes are for whoever maintains the rules.
func (s Source) Reasons() (func(*Rule) string, error) {
	supplied := map[string]*Rule{}
	if s.folder != nil && s.err == nil {
		cur, err := s.folder.now()
		if err != nil {
			return nil, err
		}
		fresh, err := s.folder.program(cur.files)
		if err != nil {
			return nil, err
		}
		if supplied, err = s.folder.byID(fresh); err != nil {
			return nil, err
		}
	}
	return func(r *Rule) string {
		if x := supplied[r.ID]; x != nil && x.Note == r.Note {
			return ""
		}
		return r.Note
	}, nil
}

// better: the supplied rule does something else than the one taken over last. was = nil: there was none.
func better(was, now *Rule) bool { return was == nil || was.behaviour() != now.behaviour() }

// behaviour: everything of a rule that decides about a mail, with what its lists and kinds say, but whether it is switched on.
func (r *Rule) behaviour() string {
	bare := *r
	bare.Says, bare.Note = Says{}, ""
	out := []string{bare.meaning()}
	seen := map[*Kind]bool{}
	var add func(c *Cond)
	add = func(c *Cond) {
		for _, k := range c.kinds() {
			if !seen[k] {
				seen[k] = true
				out = append(out, k.Key, flat(k.When.JSON()))
				add(k.When)
			}
		}
	}
	add(r.When)
	return strings.Join(out, "\x02")
}

// Sorts: both rules do the same with every mail, whatever they and their notes say.
func (r *Rule) Sorts(o *Rule) bool {
	return r.Disabled == o.Disabled && r.Account == o.Account && r.behaviour() == o.behaviour()
}

// ForDraftNewer is ForDraft with the newer supplied rules put in.
func (s Source) ForDraftNewer() (*DraftFiles, error) {
	out, err := s.ForDraft()
	if err != nil {
		return nil, err
	}
	if len(out.Edited) > 0 {
		return nil, &InputError{"", lang.T("Im Regelordner liegen Änderungen von Hand, die noch nicht gelten. Bitte erst unter „Regeln“ übernehmen.")}
	}
	f := s.folder
	base, fresh, err := f.suppliedSides(out.Base, out.rules())
	if err != nil {
		return nil, err
	}
	files, err := f.newer(base, fresh, out.rules())
	if err != nil {
		return nil, err
	}
	if out.put(files, base, fresh); out.Supplied == nil {
		return nil, &InputError{"", lang.T("Mail-Tools bringt gerade keine neueren Regeln mit. Seite neu laden.")}
	}
	return out, nil
}

// newer puts what fresh has other than base into now.
func (f *folder) newer(base, fresh, now memFS) (memFS, error) {
	fresh, err := fresh.withoutMoved(base, now)
	if err != nil {
		return nil, err
	}
	out := memFS{}
	all := maps.Clone(fresh)
	maps.Copy(all, now)
	for _, n := range slices.Sorted(maps.Keys(all)) {
		d, inFresh := fresh[n]
		w, inNow := now[n]
		switch {
		case n == OwnFileName, n == ChoiceFileName, base.same(n, d, inFresh), now.same(n, d, inFresh):
			if inNow {
				out[n] = w
			}
			continue
		case base.same(n, w, inNow):
			if inFresh {
				out[n] = d
			}
			continue
		}
		var v [3]any
		for i, files := range []memFS{base, fresh, now} {
			if v[i], err = files.parsed(n); err != nil {
				return nil, err
			}
		}
		got := (&merger{file: n, settle: settleNewer}).doc(v[0], v[1], v[2])
		if o, ok := got.(*jsonx.Object); ok && n != FoldersFile {
			switch {
			case n == ListsFile && listsOf(o).Len() == 0, n != ListsFile && len(entriesOf(o)) == 0:
				got = nil
			case !inNow:
				got = headed(o, v[1].(*jsonx.Object))
			case !inFresh:
				got = headed(o, v[2].(*jsonx.Object))
			}
		}
		if got != nil {
			out[n] = keepText(w, Format(got))
		}
	}
	return out, f.mend(out, base, fresh, now)
}

// parsed: a file that is missing is an empty one, so that its entries can be compared.
func (m memFS) parsed(name string) (any, error) {
	raw, ok := m[name]
	if !ok {
		if name == CasesFile {
			return []any{}, nil
		}
		return jsonx.NewObject(), nil
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return nil, lang.Errorf("%s lässt sich nicht lesen.", name)
	}
	return v, nil
}

// headed gives o the fields of a file that are no entries ("$schema", "about"), in the order they have there.
func headed(o, file *jsonx.Object) *jsonx.Object {
	out := jsonx.NewObject()
	for _, k := range file.Keys() {
		if x, isText := get(file, k).(string); isText {
			out.Set(k, x)
		} else if v := get(o, k); v != nil {
			out.Set(k, v)
		}
	}
	for _, k := range o.Keys() {
		out.Set(k, get(o, k))
	}
	return out
}

// entriesOf: the rules of a file, or the kinds of kinds.json.
func entriesOf(o *jsonx.Object) []any {
	for _, k := range []string{"rules", "kinds"} {
		if l, ok := get(o, k).([]any); ok {
			return l
		}
	}
	return nil
}

// settleNewer: both sides made something else of an entry (merger.settle).
func settleNewer(what, name string, b, d, w any) any {
	switch {
	case w == nil:
		return nil
	case d == nil:
		if what == "Regel" && same(withoutOff(b), withoutOff(w)) {
			return nil
		}
	case what == "Regel" && same(withoutOff(b), withoutOff(w)):
		return switched(withoutOff(d).(*jsonx.Object), get(w.(*jsonx.Object), "off") == true)
	case what == "Ordner" && isObj(d) && isObj(w):
		return (&merger{}).object(b, d, w, func(k string, b, d, w any) any { return settleNewer("Feld", k, b, d, w) })
	}
	return w
}

// suppliedRules: the files with rules somebody writes, not the own ones of the interface.
func suppliedRules(name string) bool {
	return strings.HasPrefix(name, "common/") || strings.HasPrefix(name, "accounts/")
}

// placesOf: in which files the rules stand, ID -> file -> rule.
func (m memFS) placesOf() (map[string]map[string]*jsonx.Object, error) {
	out := map[string]map[string]*jsonx.Object{}
	for n := range m {
		if !suppliedRules(n) {
			continue
		}
		v, err := m.parsed(n)
		if err != nil {
			return nil, err
		}
		o, _ := v.(*jsonx.Object)
		for _, x := range entriesOf(o) {
			r, _ := x.(*jsonx.Object)
			id := r.Str("id")
			if out[id] == nil {
				out[id] = map[string]*jsonx.Object{}
			}
			out[id][n] = r
		}
	}
	return out, nil
}

// withoutMoved leaves out the rules of fresh that the user has in another file, because an ID is there once. One the supplied rules themselves
// moved comes in at its new place, unless the user changed it at the old one.
func (fresh memFS) withoutMoved(base, now memFS) (memFS, error) {
	was, err := base.placesOf()
	if err != nil {
		return nil, err
	}
	mine, err := now.placesOf()
	if err != nil {
		return nil, err
	}
	theirs, err := fresh.placesOf()
	if err != nil {
		return nil, err
	}
	out := maps.Clone(fresh)
	for n := range fresh {
		if !suppliedRules(n) {
			continue
		}
		v, _ := fresh.parsed(n) // placesOf has read it
		o, _ := v.(*jsonx.Object)
		left, touched := []any{}, false
		for _, x := range entriesOf(o) {
			r, _ := x.(*jsonx.Object)
			id, keep := r.Str("id"), true
			for p, there := range mine[id] {
				if mine[id][n] != nil {
					break
				}
				old := was[id][p]
				keep = old != nil && theirs[id][p] == nil && same(withoutOff(old), withoutOff(there))
				if touched = true; keep {
					x = switched(r, get(there, "off") == true)
				}
			}
			if keep {
				left = append(left, x)
			}
		}
		if touched {
			o.Set("rules", left)
			out[n] = Format(o)
		}
	}
	return out, nil
}

// --- What has to fit together

// mend: entries from two sides may name something only the other one has. It comes in then, from fresh rather than from now.
func (f *folder) mend(out, base, fresh, now memFS) error {
	from := []memFS{fresh, now, base}
	files := slices.Sorted(maps.Keys(out))
	if err := out.mendAllLists(files, from); err != nil {
		return err
	}
	if _, err := f.sourceOf(out).lists(); err != nil { // the lists of both sides do not go together (one names the other), and no file could be read then
		if delete(out, ListsFile); now[ListsFile] != nil {
			out[ListsFile] = now[ListsFile]
		}
		if err := out.mendAllLists(files, from); err != nil {
			return err
		}
	}
	if err := out.mendKinds(from); err != nil {
		return err
	}
	if err := out.mendFolders(base, fresh, now); err != nil {
		return err
	}
	// Should the two sides of a file not go together after all, it stays as it is: rather no news than rules that sort nothing.
	src := f.sourceOf(out)
	for _, n := range files {
		if !suppliedRules(n) {
			continue
		}
		if _, err := src.readRules(n, out[n]); err == nil {
			continue
		}
		if delete(out, n); now[n] != nil {
			out[n] = now[n]
		}
		if err := out.mendAllLists([]string{n}, from); err != nil {
			return err
		}
		if err := out.mendKinds(from); err != nil {
			return err
		}
		if err := out.mendFolders(base, fresh, now); err != nil {
			return err
		}
	}
	return f.mendCases(out, now)
}

func listsOf(o *jsonx.Object) *jsonx.Object {
	l, _ := get(o, "lists").(*jsonx.Object)
	if l == nil {
		return jsonx.NewObject()
	}
	return l
}

// mendAllLists: the lists that the rules of these files name and that are nowhere come in, into the file or into lists.json.
func (m memFS) mendAllLists(files []string, from []memFS) error {
	for _, n := range files {
		if suppliedRules(n) && m[n] != nil {
			if err := m.mendLists(n, from); err != nil {
				return err
			}
		}
	}
	return m.mendShared(from)
}

// conditionsOf: those of the rules, or kinds, of a file.
func conditionsOf(o *jsonx.Object) []any { return (&ruleFile{list: entriesOf(o)}).conditions(nil) }

// mendLists brings the lists the rules of a file name, and drops those only the supplied rules had for rules that are not there.
func (m memFS) mendLists(name string, from []memFS) error {
	v, err := m.parsed(name)
	if err != nil {
		return err
	}
	o, _ := v.(*jsonx.Object)
	sources, theirs := make([]*jsonx.Object, len(from)), make([]scope, len(from))
	var shared *jsonx.Object
	if name != KindsFile { // it has only its own
		if shared, err = m.sharedOf(); err != nil {
			return err
		}
	}
	for i, files := range from {
		v, err := files.parsed(name)
		if err != nil {
			return err
		}
		sources[i], _ = v.(*jsonx.Object)
		theirs[i].own = listsOf(sources[i])
		if name != KindsFile {
			if theirs[i].shared, err = files.sharedOf(); err != nil {
				return err
			}
		}
	}

	// A list of this file that is a shared one by now. The supplied rules go by that, and the user's beside them with them. But if none of the supplied
	// rules here names it and it says something else, it is only of the same name, and the user's rules keep theirs.
	fresh, mine, changed := theirs[0], theirs[1], false
	_, here, _ := scope{listsOf(o), shared}.named(conditionsOf(o))
	_, supplied, _ := fresh.named(conditionsOf(sources[0]))
	for _, k := range mine.own.Keys() {
		if here[k] && !supplied[k] && !sameList(k, mine, scope{shared: shared}) {
			lists := listsOf(o)
			o = put(o, "lists", inserted(lists, place(mine.own.Keys(), lists.Keys(), k), k, get(mine.own, k)), "about", "$schema")
			changed = true
		}
	}

	o, brought := withLists(o, shared, sources...)
	changed = changed || brought
	used, _, _ := scope{listsOf(o), shared}.named(conditionsOf(o))
	mineUsed, _, _ := mine.named(conditionsOf(sources[1]))
	lists := listsOf(o)
	for _, k := range lists.Keys() {
		if _, there := listsOf(sources[1]).Get(k); !used[k] && !(there && !mineUsed[k]) {
			lists.Delete(k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if lists.Len() == 0 {
		o.Delete("lists")
	}
	m[name] = Format(o)
	return nil
}

// mendShared brings the shared lists that rules of any file name, or other shared ones. None is dropped.
func (m memFS) mendShared(from []memFS) error {
	v, err := m.parsed(ListsFile)
	if err != nil {
		return err
	}
	o := asObject(v)
	lists := listsOf(o)
	need := sharedConditions(lists)
	for _, n := range sortedNames(m) {
		if !suppliedRules(n) && n != OwnFileName {
			continue
		}
		v, err := m.parsed(n)
		if err != nil {
			return err
		}
		_, _, missing := scope{listsOf(asObject(v)), lists}.named(conditionsOf(asObject(v)))
		for _, k := range slices.Sorted(maps.Keys(missing)) {
			need = append(need, "@"+k)
		}
	}
	sources, head := make([]*jsonx.Object, len(from)), o
	for i, files := range from {
		v, err := files.parsed(ListsFile)
		if err != nil {
			return err
		}
		if sources[i] = asObject(v); head.Len() == 0 {
			head = sources[i]
		}
	}
	lists, changed := withNamed(lists, need, nil, sources...)
	if changed {
		m[ListsFile] = Format(put(headed(o, head), "lists", lists, "about", "$schema"))
	}
	return nil
}

// sharedConditions: what these lists name, as conditionsOf for rules.
func sharedConditions(lists *jsonx.Object) (out []any) {
	for _, k := range lists.Keys() {
		out = append(out, get(asObject(get(lists, k)), "patterns"))
	}
	return out
}

// withLists: the file with the lists its entries name and it lacks, each from the first source that has it. shared: the lists it need not have.
func withLists(o, shared *jsonx.Object, sources ...*jsonx.Object) (out *jsonx.Object, changed bool) {
	lists, changed := withNamed(listsOf(o), conditionsOf(o), shared, sources...)
	if changed {
		o = put(o, "lists", lists, "about", "$schema")
	}
	return o, changed
}

// withNamed: these lists with those that v names, also through others.
func withNamed(lists *jsonx.Object, v any, shared *jsonx.Object, sources ...*jsonx.Object) (out *jsonx.Object, changed bool) {
	seen := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		eachRef(v, func(name string) {
			if seen[name] {
				return
			}
			seen[name] = true
			for _, s := range sources {
				if _, there := lists.Get(name); there || isObj(get(shared, name)) {
					break
				}
				if l, ok := listsOf(s).Get(name); ok {
					lists, changed = inserted(lists, place(listsOf(s).Keys(), lists.Keys(), name), name, l), true
				}
			}
			walk(get(asObject(get(lists, name)), "patterns"))
		})
	}
	walk(v)
	return lists, changed
}

// kindsIn: the kinds a condition names, as text.
func kindsIn(v any, into map[string]bool) {
	switch x := v.(type) {
	case []any:
		for _, y := range x {
			kindsIn(y, into)
		}
	case *jsonx.Object:
		for _, k := range x.Keys() {
			if v := get(x, k); k != "kind" {
				kindsIn(v, into)
			} else if name, ok := v.(string); ok {
				into[name] = true
			} else {
				for _, name := range texts(v) {
					into[name] = true
				}
			}
		}
	}
}

// mendKinds brings the kinds of mail that rules name.
func (m memFS) mendKinds(from []memFS) error {
	need := map[string]bool{}
	for n := range m {
		if !suppliedRules(n) && n != OwnFileName {
			continue
		}
		v, err := m.parsed(n)
		if err != nil {
			return err
		}
		o, _ := v.(*jsonx.Object)
		for _, r := range entriesOf(o) {
			kindsIn(r, need)
		}
	}
	v, err := m.parsed(KindsFile)
	if err != nil {
		return err
	}
	o, _ := v.(*jsonx.Object)
	there, ok := listOf(get(o, "kinds"))
	if !ok {
		return nil // Inspect says what is wrong with it
	}
	brought := false
	for _, files := range from {
		v, err := files.parsed(KindsFile)
		if err != nil {
			return err
		}
		s, _ := v.(*jsonx.Object)
		theirs, ok := listOf(get(s, "kinds"))
		for i := len(theirs.keys) - 1; ok && i >= 0; i-- { // from the last one, as a kind may name others before it
			k := theirs.keys[i]
			if !need[k] || there.at[k] != nil {
				continue
			}
			if brought = true; o.Len() == 0 {
				o = headed(jsonx.NewObject(), s)
			}
			there.keys = slices.Insert(there.keys, place(theirs.keys, there.keys, k), k)
			there.at[k] = theirs.at[k]
			kindsIn(theirs.at[k], need)
		}
	}
	if brought {
		var list []any
		for _, k := range there.keys {
			list = append(list, there.at[k])
		}
		m[KindsFile] = Format(o.Set("kinds", list))
	}
	if m[KindsFile] == nil {
		return nil
	}
	return m.mendLists(KindsFile, from)
}

func objectsIn(o *jsonx.Object, key string) (out []*jsonx.Object) {
	list, _ := get(o, key).([]any)
	for _, x := range list {
		if e, ok := x.(*jsonx.Object); ok && e != nil {
			out = append(out, e)
		}
	}
	return out
}

// mendFolders: every folder is in one group, one mailbox folder looks one way, and a folder that rules sort into is there.
func (m memFS) mendFolders(base, fresh, now memFS) error {
	if m.same(FoldersFile, now[FoldersFile], true) && m.sum(nil) == now.sum(nil) {
		return nil
	}
	var file [4]*jsonx.Object
	for i, files := range []memFS{m, base, fresh, now} {
		v, err := files.parsed(FoldersFile)
		if err != nil {
			return err
		}
		file[i], _ = v.(*jsonx.Object)
	}
	o := file[0]
	regroupNewer(o, file[1], file[2], file[3])
	recolourNewer(o, file[2], file[3])
	out := keepText(m[FoldersFile], Format(o))
	folders, err := readFolderFile(out)
	if err != nil {
		return err
	}
	for _, n := range slices.Sorted(maps.Keys(m)) {
		if !suppliedRules(n) && n != OwnFileName {
			continue
		}
		v, err := m.parsed(n)
		if err != nil {
			return err
		}
		rules, _ := v.(*jsonx.Object)
		for _, x := range entriesOf(rules) {
			r, _ := x.(*jsonx.Object)
			key := r.Str("folder")
			if key == InboxKey || key == UnconfirmedKey || folders.entry(key) != nil {
				continue
			}
			for _, files := range []memFS{fresh, now, base} {
				b, err := bringFolder(files[FoldersFile], out, key)
				if err != nil {
					continue
				}
				if folders, err = readFolderFile(b); err != nil {
					return err
				}
				out = b
				break
			}
		}
	}
	m[FoldersFile] = out
	return nil
}

// regroupNewer puts each folder into the group the user gave it, else into the supplied one.
func regroupNewer(o, base, fresh, now *jsonx.Object) {
	groups := objectsIn(o, "groups")
	if len(objectsIn(now, "groups")) == 0 || len(groups) == 0 { // the user has none
		o.Delete("groups")
		return
	}
	groupsOf := func(o *jsonx.Object) map[string]string {
		out := map[string]string{}
		for _, g := range objectsIn(o, "groups") {
			for _, k := range texts(get(g, "folders")) {
				out[k] = g.Str("key")
			}
		}
		return out
	}
	was, theirs, mine := groupsOf(base), groupsOf(fresh), groupsOf(now)
	there := func(key string) bool {
		return slices.ContainsFunc(groups, func(g *jsonx.Object) bool { return g.Str("key") == key })
	}
	in := map[string][]string{}
	for _, x := range objectsIn(o, "folders") {
		k := x.Str("key")
		first, second := theirs[k], mine[k]
		if second != "" && (second != was[k] || first == "") {
			first, second = second, first
		}
		if !there(first) && there(second) {
			first = second
		}
		if first == "" {
			if k == UnconfirmedKey {
				continue
			}
			first = groups[len(groups)-1].Str("key")
		}
		if !there(first) { // the user has taken the group apart, and here is a new folder for it
			for _, g := range objectsIn(fresh, "groups") {
				if g.Str("key") == first {
					groups = append(groups, g)
				}
			}
		}
		in[first] = append(in[first], k)
	}
	var list []any
	for _, g := range groups {
		keys := in[g.Str("key")]
		if len(keys) == 0 {
			continue
		}
		order := slices.DeleteFunc(slices.Compact(texts(get(g, "folders"))), func(k string) bool { return !slices.Contains(keys, k) })
		for _, k := range keys {
			if !slices.Contains(order, k) {
				order = append(order, k)
			}
		}
		list = append(list, g.Set("folders", values(order)))
	}
	o.Set("groups", list)
}

// recolourNewer: a folder that comes in, or that the user added, looks like those of the same top folder.
func recolourNewer(o, fresh, now *jsonx.Object) {
	entry := func(o *jsonx.Object, key string) *jsonx.Object {
		return (&folderFile{list: objectsIn(o, "folders")}).entry(key)
	}
	top := func(x *jsonx.Object) string { return texts(get(x, "path"))[0] }
	list := objectsIn(o, "folders")
	for _, x := range list {
		mine, supplied := entry(now, x.Str("key")), entry(fresh, x.Str("key")) != nil
		if mine != nil && supplied {
			continue
		}
		for _, y := range list {
			old := entry(now, y.Str("key"))
			if x == y || old == nil || top(x) != top(y) {
				continue
			}
			if mine == nil || mine.Str("color") == old.Str("color") {
				x.Set("color", y.Str("color"))
				break
			}
		}
	}
	for i, x := range list {
		for _, y := range list[:i] {
			if slices.Equal(texts(get(x, "path")), texts(get(y, "path"))) {
				x.Set("icon", y.Str("icon")).Set("color", y.Str("color"))
			}
		}
	}
}

// mendCases: a supplied case that fails because the user has another rule there, or none, says nothing to them. One of theirs that fails is shown,
// and adapted by taking the draft over.
func (f *folder) mendCases(out, now memFS) error {
	if out[CasesFile] == nil {
		return nil
	}
	report := Inspect(out, f.general, f.ui)
	if report.Problems != nil || report.Failed == nil {
		return nil // a problem stands in the draft
	}
	var mine []Case
	if now[CasesFile] != nil {
		if err := json.Unmarshal(now[CasesFile], &mine); err != nil {
			return err
		}
	}
	var back []int
	drop := slices.DeleteFunc(report.Failed, func(x FailedCase) bool {
		for i, c := range mine {
			if reflect.DeepEqual(c, x.Case) {
				return true
			}
			if c.From == x.From && c.Subject == x.Subject && c.To == x.To && c.Account == x.Account {
				back = append(back, i)
				return true
			}
		}
		return false
	})
	raw, err := casesEdit(nil, drop)(out[CasesFile])
	if err == nil && back != nil {
		raw, err = bringCases(now[CasesFile], raw, back)
	}
	if err == nil {
		out[CasesFile] = raw
	}
	return err
}
