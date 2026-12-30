package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Two sets of rules that began as the same one, put together: a draft (draft.go) and what applies by now. What only one side changed
// comes from that side, down to the single rule, folder, group, switch or case. Such an entry is never taken apart: half of a rule from here and
// half from there would be a rule nobody wrote. So if both sides changed the same entry differently, somebody has to say which one
// counts (Conflict).

// Conflict is an entry that both sides changed, each in its own way.
type Conflict struct {
	ID         string // names it together with what both sides made of it: once one of them changes again, it is another conflict
	File       string
	What, Name string // „Regel“, „kurse-anmeldung“
	Draft, Now string // as it is on either side, empty: gone
	Take       string // which side was chosen, empty: nobody has yet, and until then the draft counts
}

// Conflict.Take
const (
	TakeDraft = "draft"
	TakeNow   = "now"
)

// ConflictID names a conflict by the place and what is there on either side.
func ConflictID(place, draft, now string) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%d %d %s%s%s", len(place), len(draft), place, draft, now))
	return hex.EncodeToString(h[:8])
}

type merger struct {
	file      string
	decided   map[string]string // Conflict.ID -> Take
	conflicts []Conflict
	settle    func(what, name string, b, d, w any) any // says itself what counts instead of a conflict (newer.go)
}

// merge puts draft and now together, both made from base. Every file has to be JSON.
func merge(base, draft, now memFS, decided map[string]string) (memFS, []Conflict, error) {
	out, m := memFS{}, &merger{decided: decided}
	all := maps.Clone(draft)
	maps.Copy(all, now)
	for _, n := range slices.Sorted(maps.Keys(all)) {
		b, inBase := base[n]
		d, inDraft := draft[n]
		w, inNow := now[n]
		switch {
		case now.same(n, d, inDraft), base.same(n, d, inDraft):
			if inNow {
				out[n] = w
			}
			continue
		case base.same(n, w, inNow):
			if inDraft {
				out[n] = d
			}
			continue
		}
		var v [3]any
		for i, raw := range [][]byte{b, d, w} {
			if raw == nil {
				continue
			}
			var err error
			if v[i], err = jsonx.Parse(raw); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", n, err)
			}
		}
		if !inBase {
			v[0] = nil
		}
		m.file = n
		var got any
		if inDraft && inNow {
			got = m.doc(v[0], v[1], v[2])
		} else {
			got = m.pick("Datei", n, v[0], v[1], v[2])
		}
		if got != nil {
			out[n] = Format(got)
		}
	}
	return out, m.conflicts, nil
}

func text(v any) string {
	if v == nil {
		return ""
	}
	if on, ok := v.(bool); ok {
		return map[bool]string{true: "ein", false: "aus"}[on]
	}
	return strings.TrimSuffix(string(Format(v)), "\n")
}

func same(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	x, err1 := jsonx.Marshal(a, "")
	y, err2 := jsonx.Marshal(b, "")
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// one: the side that alone changed something, or both if they agree. nil: there is nothing.
func one(b, d, w any) (v any, ok bool) {
	switch {
	case same(d, w), same(b, d):
		return w, true
	case same(b, w):
		return d, true
	}
	return nil, false
}

func (m *merger) pick(what, name string, b, d, w any) any {
	if m.settle != nil {
		return m.settle(what, name, b, d, w)
	}
	c := Conflict{File: m.file, What: what, Name: name, Draft: text(d), Now: text(w)}
	c.ID = ConflictID(m.file+"|"+what+"|"+name, c.Draft, c.Now)
	c.Take = m.decided[c.ID]
	m.conflicts = append(m.conflicts, c)
	if c.Take == TakeNow {
		return w
	}
	return d
}

// doc merges a file.
func (m *merger) doc(b, d, w any) any {
	if isObj(d) && isObj(w) {
		return m.object(b, d, w, m.field)
	}
	if m.file == CasesFile {
		return m.field("", b, d, w)
	}
	return m.pick("Datei", m.file, b, d, w)
}

// object merges key by key, in the order of the side that applies.
func (m *merger) object(b, d, w any, each func(key string, b, d, w any) any) any {
	bo, _ := b.(*jsonx.Object)
	do, wo := d.(*jsonx.Object), w.(*jsonx.Object)
	keys := wo.Keys()
	for _, k := range do.Keys() {
		if _, ok := wo.Get(k); !ok {
			keys = append(keys, k)
		}
	}
	out := jsonx.NewObject()
	for _, k := range keys {
		v, ok := one(get(bo, k), get(do, k), get(wo, k))
		if !ok {
			v = each(k, get(bo, k), get(do, k), get(wo, k))
		}
		if v != nil {
			out.Set(k, v)
		}
	}
	return out
}

// field merges what stands under a key of the file: its rules, its folders, its lists.
func (m *merger) field(key string, b, d, w any) any {
	what := entryName(m.file, key)
	if key == "lists" && isObj(d) != isObj(w) && (d == nil || w == nil) { // the last list of a file takes the key along, as when they all move to lists.json
		if d == nil {
			d = jsonx.NewObject()
		} else {
			w = jsonx.NewObject()
		}
		if out := m.field(key, b, d, w).(*jsonx.Object); out.Len() > 0 || m.file == ListsFile {
			return out
		}
		return nil
	}
	if isObj(d) && isObj(w) {
		return m.object(b, d, w, func(k string, b, d, w any) any { return m.pick(what, k, b, d, w) })
	}
	bl, ok1 := listOf(b)
	dl, ok2 := listOf(d)
	wl, ok3 := listOf(w)
	if !ok1 || !ok2 || !ok3 {
		return m.pick("Feld", key, b, d, w)
	}
	out := []any{}
	for _, k := range m.order(what, bl.keys, dl.keys, wl.keys) {
		v, ok := one(bl.at[k], dl.at[k], wl.at[k])
		if !ok && what == "Gruppe" && isObj(dl.at[k]) && isObj(wl.at[k]) {
			v = m.object(bl.at[k], dl.at[k], wl.at[k], func(f string, b, d, w any) any {
				if f == "folders" {
					if v, ok := union(b, d, w); ok { // two new folders, one from each side
						return v
					}
				}
				return m.pick(what, k+", "+f, b, d, w)
			})
		} else if !ok {
			v = m.pick(what, k, bl.at[k], dl.at[k], wl.at[k])
		}
		if v != nil {
			out = append(out, v)
		}
	}
	return out
}

// order: the order counts, the first rule that matches takes the mail. It is that of the side that changed it; what only the other one has
// comes after the entry it follows there.
func (m *merger) order(what string, b, d, w []string) []string {
	moved := func(x []string) bool {
		return !slices.Equal(common(b, x), common(x, b))
	}
	first, second := w, d
	if moved(d) {
		first, second = d, w
		if moved(w) && !slices.Equal(common(d, w), common(w, d)) {
			listed := func(l []string) any {
				var out []any
				for _, k := range l {
					out = append(out, k)
				}
				return out
			}
			if x := m.pick("Reihenfolge", what, listed(b), listed(d), listed(w)); same(x, listed(w)) {
				first, second = w, d
			}
		}
	}
	out := slices.Clone(first)
	for i, k := range second {
		if slices.Contains(out, k) {
			continue
		}
		at := 0
		if i > 0 {
			at = slices.Index(out, second[i-1]) + 1 // it is there: either it was, or it came in just now
		}
		out = slices.Insert(out, at, k)
	}
	return out
}

func common(a, b []string) (out []string) {
	for _, k := range a {
		if slices.Contains(b, k) {
			out = append(out, k)
		}
	}
	return out
}

// union merges two lists of texts whose order says nothing.
func union(b, d, w any) (any, bool) {
	bl, _ := b.([]any)
	dl, ok1 := d.([]any)
	wl, ok2 := w.([]any)
	if !ok1 || !ok2 {
		return nil, false
	}
	has := func(l []any, x any) bool { return slices.ContainsFunc(l, func(y any) bool { return same(x, y) }) }
	out := []any{}
	for _, x := range wl {
		if has(dl, x) || !has(bl, x) {
			out = append(out, x)
		}
	}
	for _, x := range dl {
		if !has(wl, x) && !has(bl, x) {
			out = append(out, x)
		}
	}
	return out, true
}

// keyed is a list whose entries have names.
type keyed struct {
	keys []string
	at   map[string]any
}

// listOf: ok = false: it is no list, or an entry has no name, or two have the same one.
func listOf(v any) (l keyed, ok bool) {
	l.at = map[string]any{}
	if v == nil {
		return l, true
	}
	list, ok := v.([]any)
	if !ok {
		return l, false
	}
	for _, x := range list {
		o, _ := x.(*jsonx.Object)
		k := o.Str("id") + o.Str("key")
		if k == "" && o.Str("from") != "" { // a case, and there can be two for the same mail
			k = caseName(o)
			for n := 2; l.at[k] != nil; n++ {
				k = caseName(o) + " (" + strconv.Itoa(n) + ")"
			}
		}
		if k == "" || l.at[k] != nil {
			return l, false
		}
		l.keys, l.at[k] = append(l.keys, k), x
	}
	return l, true
}

func caseName(o *jsonx.Object) string {
	name := o.Str("from") + " | " + o.Str("subject")
	if to := o.Str("to"); to != "" {
		name += " | an " + to
	}
	if a := o.Str("account"); a != "" {
		name += " | " + a
	}
	return name
}

// entryName: what an entry under this key of a file is called.
func entryName(file, key string) string {
	switch {
	case file == CasesFile:
		return "Testfall"
	case file == ChoiceFileName:
		return "Schalter der Gruppe"
	case key == "rules":
		return "Regel"
	case key == "folders":
		return "Ordner"
	case key == "groups":
		return "Gruppe"
	case key == "kinds":
		return "Art von Mail"
	case key == "lists":
		return "Liste"
	}
	return "Feld"
}

// Change is an entry that one set of rules has other than the one before.
type Change struct {
	File       string
	What, Name string // „Regel“, „kurse-anmeldung“; a folder and a group by the name the interface gives them
	How        string // „neu“, „geändert“, „gelöscht“, „eingeschaltet“, „ausgeschaltet“
}

// Said is the name in the language of the interface. A folder is called what it is called on the server.
func (c Change) Said() string {
	if c.What == "Ordner" {
		return c.Name
	}
	return lang.Word(c.Name)
}

// changes lists what is different, folders first, because rules name them. A file that cannot be read this way counts as a whole.
func changes(from, to memFS) (out []Change) {
	all := maps.Clone(from)
	maps.Copy(all, to)
	names := slices.Sorted(maps.Keys(all))
	slices.SortStableFunc(names, func(a, b string) int { return btoi(b == FoldersFile) - btoi(a == FoldersFile) })
	for _, n := range names {
		old, was := from[n]
		if b, is := to[n]; from.same(n, b, is) {
			continue
		}
		if n == ChoiceFileName {
			if s := switchedGroups(n, from, to); s != nil {
				out = append(out, s...)
				continue
			}
		}
		a, ok1 := entries(n, old)
		b, ok2 := entries(n, to[n])
		if !ok1 || !ok2 {
			how := "geändert"
			if !was {
				how = "neu"
			} else if to[n] == nil {
				how = "gelöscht"
			}
			out = append(out, Change{n, "Datei", n, how})
			continue
		}
		found := len(out)
		for _, e := range b {
			i := slices.IndexFunc(a, func(x entry) bool { return x.what == e.what && x.key == e.key })
			switch {
			case i < 0:
				out = append(out, Change{n, e.what, e.name, "neu"})
			case !same(a[i].v, e.v):
				out = append(out, Change{n, e.what, e.name, howChanged(a[i].v, e.v)})
			}
		}
		for _, e := range a {
			if !slices.ContainsFunc(b, func(x entry) bool { return x.what == e.what && x.key == e.key }) {
				out = append(out, Change{n, e.what, e.name, "gelöscht"})
			}
		}
		if len(out) == found && !bytes.Equal(formatted(old), formatted(to[n])) {
			out = append(out, Change{n, "Reihenfolge", n, "geändert"})
		}
	}
	return out
}

// howChanged: a rule that was only switched off or on says so.
func howChanged(from, to any) string {
	a, ok1 := from.(*jsonx.Object)
	b, ok2 := to.(*jsonx.Object)
	if !ok1 || !ok2 {
		return "geändert"
	}
	switch off := get(b, "off") == true; {
	case off == (get(a, "off") == true) || !same(withoutOff(a), withoutOff(b)):
		return "geändert"
	case off:
		return "ausgeschaltet"
	}
	return "eingeschaltet"
}

// withoutOff is the rule without what says whether it is switched off, a copy.
func withoutOff(v any) any {
	o, ok := v.(*jsonx.Object)
	if !ok || o == nil {
		return v
	}
	out := jsonx.NewObject()
	for _, k := range o.Keys() {
		if k != "off" {
			out.Set(k, get(o, k))
		}
	}
	return out
}

// switchedGroups: the groups somebody switched. The first switch writes the file with all of them, so only what differs from before is meant.
func switchedGroups(file string, from, to memFS) (out []Change) {
	type group struct {
		key, name string
		on        bool
	}
	groups := func(files memFS) (list []group) {
		v, err := jsonx.Parse(files[FoldersFile])
		o, _ := v.(*jsonx.Object)
		if err != nil {
			return nil
		}
		l, _ := get(o, "groups").([]any)
		c, _ := jsonx.Parse(files[file])
		co, _ := c.(*jsonx.Object)
		choice, _ := get(co, "groups").(*jsonx.Object)
		for _, x := range l {
			g, _ := x.(*jsonx.Object)
			on := get(g, "on") != false
			if v, ok := get(choice, g.Str("key")).(bool); ok {
				on = v
			}
			list = append(list, group{g.Str("key"), title("Gruppe", g.Str("key"), g), on})
		}
		return append(list, group{NewSendersKey, newSendersName, newSendersOn(co)})
	}
	before := groups(from)
	for _, g := range groups(to) {
		if i := slices.IndexFunc(before, func(x group) bool { return x.key == g.key }); i >= 0 && before[i].on != g.on {
			how := "ausgeschaltet"
			if g.on {
				how = "eingeschaltet"
			}
			out = append(out, Change{file, "Gruppe", g.name, how})
		}
	}
	return out
}

func formatted(b []byte) []byte {
	if v, err := jsonx.Parse(b); err == nil {
		return Format(v)
	}
	return b
}

type entry struct {
	what, key, name string
	v               any
}

// entries takes a file apart; a missing one has none.
func entries(file string, b []byte) (out []entry, ok bool) {
	if b == nil {
		return nil, true
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		return nil, false
	}
	add := func(field string, v any) bool {
		what := entryName(file, field)
		if o, isObject := v.(*jsonx.Object); isObject && o != nil {
			for _, k := range o.Keys() {
				out = append(out, entry{what, k, k, get(o, k)})
			}
			return true
		}
		if l, isList := v.([]any); isList && l != nil {
			x, ok := listOf(v)
			for _, k := range x.keys {
				out = append(out, entry{what, k, title(what, k, x.at[k]), x.at[k]})
			}
			return ok
		}
		out = append(out, entry{"Feld", field, field, v})
		return true
	}
	if o, isObject := v.(*jsonx.Object); isObject && o != nil {
		for _, k := range o.Keys() {
			if !add(k, get(o, k)) {
				return nil, false
			}
		}
		return out, true
	}
	return out, add("", v)
}

// title: a folder or group as the interface calls it.
func title(what, key string, v any) string {
	o, _ := v.(*jsonx.Object)
	switch what {
	case "Gruppe":
		if n := o.Str("name"); n != "" {
			return n
		}
	case "Ordner":
		var path []string
		list, _ := get(o, "path").([]any)
		for _, p := range list {
			if s, ok := p.(string); ok {
				path = append(path, s)
			}
		}
		if path != nil {
			return strings.Join(path, " / ")
		}
	}
	return key
}
