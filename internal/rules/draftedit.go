package rules

import (
	"errors"
	"maps"
	"slices"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Changing the draft in the interface (draft.go): the changes of change.go, folderedit.go and groups.go, planned with the draft as it would apply and
// written into its files. A case that goes elsewhere then is adapted at once: nothing applies yet, and taking over shows what the draft changes.

// editable: the rules of the draft, as if they were the ones of the rule folder.
func (t *Tried) editable() (Source, error) {
	if t.Problems != nil {
		return Source{}, &InputError{"", lang.T("Der Entwurf hat noch einen Fehler: ") + t.Problems[0].Error()}
	}
	s := t.Source
	s.folder = t.folder
	return s, nil
}

// EditFolder changes a target folder of the draft in dir.
func (t *Tried) EditFolder(dir string, e FolderEdit) (p PlannedFolder, err error) {
	s, err := t.editable()
	if err == nil {
		p, err = s.PlanFolder(e)
	}
	if err != nil {
		return p, err
	}
	return p, writeEdits(dir, p.edits)
}

// EditRule changes a rule of the draft in dir.
func (t *Tried) EditRule(dir string, e RuleEdit) (p Planned, err error) {
	s, err := t.editable()
	if err == nil {
		p, err = s.PlanEdit(e)
	}
	if err != nil {
		return p, err
	}
	return p, writeEdits(dir, p.edits)
}

// SwitchGroup switches a group of the draft in dir. What the file does not say of others stays unsaid.
func (t *Tried) SwitchGroup(dir, key string, on bool) (g Group, err error) {
	s, err := t.editable()
	if err != nil {
		return g, err
	}
	groups, err := s.Switches()
	if err != nil {
		return g, err
	}
	i := slices.IndexFunc(groups, func(g Group) bool { return g.Key == key })
	if i < 0 {
		return g, &InputError{"", lang.T("Die Regelgruppe „%s“ gibt es nicht. Seite neu laden.", key)}
	}
	groups[i].On = on
	return groups[i], writeEdits(dir, map[string]fileEdit{ChoiceFileName: func(raw []byte) ([]byte, error) {
		data := jsonx.NewObject()
		if raw != nil {
			v, err := jsonx.Parse(raw)
			if err != nil {
				return nil, err
			}
			data, _ = v.(*jsonx.Object) // it loads, so it is one
		}
		chosen, _ := get(data, "groups").(*jsonx.Object)
		if chosen == nil {
			chosen = jsonx.NewObject()
		}
		data.Set("groups", chosen.Set(key, on))
		return Format(data), nil
	}})
}

// writeEdits makes the changes in the files of dir, all of them or none.
func writeEdits(dir string, edits map[string]fileEdit) (err error) {
	w, after := &writer{dir: dir}, map[string][]byte{}
	for _, name := range slices.Sorted(maps.Keys(edits)) {
		raw, ok, err := w.read(name)
		if err != nil {
			return err
		}
		if raw = clean(raw); !ok {
			raw = nil
		}
		if after[name], err = edits[name](raw); errors.Is(err, ErrNoRule) {
			return &InputError{"", lang.T("Diese Regel kam erst nach Beginn des Entwurfs dazu und lässt sich nur unter „Regeln“ ändern.")}
		} else if err != nil {
			return err
		}
	}
	defer func() {
		if err != nil {
			w.back()
		}
	}()
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if err = w.put(name, after[name]); err != nil {
			return err
		}
	}
	return nil
}

// Changed: the rules of now that are not in before, or say something else there; and those of before that are gone.
func Changed(before, now []*Rule) (neu, other, gone []*Rule) {
	type key struct{ at, id string }
	was := map[key]*Rule{}
	for _, r := range before {
		was[key{r.At, r.ID}] = r
	}
	for _, r := range now {
		k := key{r.At, r.ID}
		switch old := was[k]; {
		case old == nil:
			neu = append(neu, r)
		case !old.Same(r):
			other = append(other, r)
		}
		delete(was, k)
	}
	for _, r := range before {
		if was[key{r.At, r.ID}] != nil {
			gone = append(gone, r)
		}
	}
	return neu, other, gone
}
