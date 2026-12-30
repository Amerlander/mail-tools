package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Changing the target folders in the interface: a new one, another name, icon, colour or group, and deleting one, with what becomes of its
// rules. A place (Folders.Places) is changed as a whole, with all keys that lead there. A key is never renamed: rules, logs and the
// folders chosen for an account hold it.

// FolderEdit is one of these changes.
type FolderEdit struct {
	Do    string `json:"do"`    // NewFolder, ChangeFolder, DeleteFolder
	Key   string `json:"key"`   // one key of the place, not for a new one
	Name  string `json:"name"`  // „Verein / Rundbriefe“, a level each
	Icon  string `json:"icon"`  //
	Color string `json:"color"` // of all folders under the same top one
	Group string `json:"group"` // key of its group; empty with ChangeFolder: as it is
	To    string `json:"to"`    // DeleteFolder: where its rules sort from now on; empty: they are deleted, too
}

// What can be done with a folder.
const (
	NewFolder    = "new"
	ChangeFolder = "change"
	DeleteFolder = "delete"
)

// PlannedFolder is what a change of a folder would do.
type PlannedFolder struct {
	Planned
	Key      string  // of the folder
	Affected []*Rule // that sort into it now
}

// ListedFolder is a target folder as the page shows it.
type ListedFolder struct {
	Place
	Groups []string // keys of the groups of its keys, each once
	Rules  int      // how many sort there
	Fixed  bool     // the program sets it itself, the file does not name it
	Needed bool     // the program sorts into it, so it cannot be deleted
}

// ListFolders: every target folder once.
func (s Source) ListFolders() (out []ListedFolder, groups []Group, err error) {
	folders, err := s.Folders()
	if err != nil {
		return nil, nil, err
	}
	if groups, err = s.Groups(); err != nil {
		return nil, nil, err
	}
	rules, err := s.Every()
	if err != nil {
		return nil, nil, err
	}
	raw, err := fs.ReadFile(s.FS, FoldersFile)
	if err != nil {
		return nil, nil, err
	}
	f, err := readFolderFile(raw)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range folders.Places() {
		x := ListedFolder{Place: p, Fixed: f.entry(p.Keys[0]) == nil, Needed: needed(p.Keys)}
		for _, g := range groups {
			if slices.ContainsFunc(g.Folders, func(k string) bool { return slices.Contains(p.Keys, k) }) {
				x.Groups = append(x.Groups, g.Key)
			}
		}
		for _, r := range rules {
			if slices.Contains(p.Keys, r.Folder) {
				x.Rules++
			}
		}
		out = append(out, x)
	}
	return out, groups, nil
}

func needed(keys []string) bool {
	return slices.Contains(keys, SpamKey) || slices.Contains(keys, UnconfirmedKey)
}

// folderFile is folders.json as it is changed.
type folderFile struct {
	data   *jsonx.Object
	list   []*jsonx.Object
	groups []*jsonx.Object
}

func readFolderFile(raw []byte) (*folderFile, error) {
	if _, _, err := parseFolders(raw); err != nil {
		return nil, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return nil, err
	}
	f := &folderFile{data: v.(*jsonx.Object)} // checked by parseFolders, as all below
	objects := func(key string) (out []*jsonx.Object) {
		list, _ := get(f.data, key).([]any)
		for _, x := range list {
			out = append(out, x.(*jsonx.Object))
		}
		return out
	}
	f.list, f.groups = objects("folders"), objects("groups")
	return f, nil
}

func (f *folderFile) entry(key string) *jsonx.Object {
	for _, x := range f.list {
		if x.Str("key") == key {
			return x
		}
	}
	return nil
}

func texts(v any) (out []string) {
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

func values[T any](from []T) []any {
	out := []any{}
	for _, x := range from {
		out = append(out, x)
	}
	return out
}

// write: the file, without groups that have no folder left.
func (f *folderFile) write() []byte {
	f.data.Set("folders", values(f.list))
	f.groups = slices.DeleteFunc(f.groups, func(g *jsonx.Object) bool { return len(texts(get(g, "folders"))) == 0 })
	if len(f.groups) > 0 {
		f.data.Set("groups", values(f.groups))
	} else {
		f.data.Delete("groups")
	}
	return Format(f.data)
}

// regroup moves the keys into the group; empty: out of all.
func (f *folderFile) regroup(keys []string, group string) error {
	found := group == ""
	for _, g := range f.groups {
		now := slices.DeleteFunc(texts(get(g, "folders")), func(k string) bool { return slices.Contains(keys, k) })
		if group != "" && g.Str("key") == group {
			now, found = append(now, keys...), true
		}
		g.Set("folders", values(now))
	}
	if !found {
		return &InputError{"group", lang.T("Diese Regelgruppe gibt es nicht. Seite neu laden.")}
	}
	return nil
}

// folderPath: the levels of a name.
func folderPath(name string) ([]string, error) {
	var out []string
	for _, s := range strings.Split(name, "/") {
		if s = strings.TrimSpace(s); s == "" || strings.Contains(s, `\`) {
			return nil, &InputError{"name", lang.T("Bitte einen Namen für den Ordner eingeben. Ein „/“ trennt die Ebenen, zum Beispiel „Verein / Rundbriefe“.")}
		}
		out = append(out, s)
	}
	return out, nil
}

func samePath(a, b []string) bool { return slices.EqualFunc(a, b, strings.EqualFold) }

func below(path, top []string) bool { return len(path) > len(top) && samePath(path[:len(top)], top) }

// newKey: a key that says what the folder is („vereinRundbriefe“).
func newKey(path []string, folders Folders) string {
	var b strings.Builder
	for _, w := range strings.Fields(reNoSlug.ReplaceAllString(FoldText(strings.Join(path, " ")), " ")) {
		if b.Len() > 0 {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		b.WriteString(w)
	}
	key := b.String()
	if len(key) > 40 {
		key = key[:40]
	}
	if !folderKey.MatchString(key) {
		key = "ordner" + key
	}
	taken := func(k string) bool { _, ok := folders.Get(k); return ok || k == InboxKey }
	out := key
	for n := 2; taken(out); n++ {
		out = fmt.Sprintf("%s%d", key, n)
	}
	return out
}

// PlanFolder says what a change would do.
func (s Source) PlanFolder(e FolderEdit) (p PlannedFolder, err error) {
	if s.folder == nil {
		return p, errOnlyOwn
	}
	folders, err := s.Folders()
	if err != nil {
		return p, err
	}
	var place Place
	if e.Do != NewFolder {
		i := slices.IndexFunc(folders.Places(), func(x Place) bool { return slices.Contains(x.Keys, e.Key) })
		if i < 0 {
			return p, &InputError{"", lang.T("Diesen Ordner gibt es nicht mehr. Seite neu laden.")}
		}
		place = folders.Places()[i]
	}
	var path []string
	if e.Do != DeleteFolder {
		if path, err = folderPath(e.Name); err != nil {
			return p, err
		}
		if e.Icon == "" || e.Color == "" {
			return p, &InputError{"icon", lang.T("Bitte Symbol und Farbe wählen.")}
		}
		for _, x := range folders {
			if samePath(x.Path, path) && !slices.Contains(place.Keys, x.Key) {
				return p, &InputError{"name", lang.T("Den Ordner „%s“ gibt es schon.", x.Name())}
			}
		}
	}
	p.edits = map[string]fileEdit{}
	folderEdit := func(change func(*folderFile) error) {
		p.edits[FoldersFile] = func(raw []byte) ([]byte, error) {
			f, err := readFolderFile(raw)
			if err != nil {
				return nil, err
			}
			if err := change(f); err != nil {
				return nil, err
			}
			return f.write(), nil
		}
	}
	switch e.Do {
	case NewFolder:
		p.Key = newKey(path, folders)
		p.Title = lang.T("Neuer Ordner: ") + strings.Join(path, " / ")
		folderEdit(func(f *folderFile) error { return f.add(e, p.Key, path) })
	case ChangeFolder:
		p.Key = place.Keys[0]
		p.Title = lang.T("Ordner geändert: ") + place.Name()
		if now := strings.Join(path, " / "); now != place.Name() {
			p.Title += " → " + now
		}
		folderEdit(func(f *folderFile) error { return f.change(e, place, path) })
	case DeleteFolder:
		p.Key = place.Keys[0]
		p.Title = lang.T("Ordner gelöscht: ") + place.Name()
		if needed(place.Keys) {
			return p, &InputError{"", lang.T("Diesen Ordner braucht Mail-Tools selbst, er lässt sich umbenennen, aber nicht löschen.")}
		}
		if _, ok := folders.Get(e.To); e.To != "" && (!ok || slices.Contains(place.Keys, e.To)) {
			return p, &InputError{"to", lang.T("Bitte einen anderen Ordner wählen.")}
		}
		p.Gone = e.To == ""
		folderEdit(func(f *folderFile) error {
			f.list = slices.DeleteFunc(f.list, func(x *jsonx.Object) bool { return slices.Contains(place.Keys, x.Str("key")) })
			return f.regroup(place.Keys, "")
		})
	default:
		return p, &InputError{"", lang.T("Unbekannte Änderung: ") + e.Do}
	}
	every, err := s.Every()
	if err != nil {
		return p, err
	}
	for _, r := range every {
		if !slices.Contains(place.Keys, r.Folder) {
			continue
		}
		p.Affected = append(p.Affected, r)
		if e.Do == DeleteFolder && p.edits[r.At] == nil {
			p.edits[r.At] = s.leaveFolder(r.At, place.Keys, e.To)
		}
	}
	if _, err := fs.Stat(s.FS, CasesFile); err == nil && e.Do == DeleteFolder && e.To != "" {
		p.edits[CasesFile] = editCases(func(c Case, x *jsonx.Object) *jsonx.Object {
			if c.Expect != nil && slices.Contains(place.Keys, *c.Expect) {
				x.Set("expect", e.To)
			}
			return x
		})
	}
	if p.Rules, _, err = s.after(p.edits); err != nil {
		return p, err
	}
	if e.Do == ChangeFolder {
		moved, err := s.followPlaces(p.edits, folders, p.Rules, every)
		if err != nil {
			return p, err
		}
		if moved {
			if p.Rules, _, err = s.after(p.edits); err != nil {
				return p, err
			}
		}
	}
	return p, s.settle(&p.Planned)
}

// followPlaces: rules that apply in a folder (place.go) name it as it is called after the change, for from then on its mails go there.
func (s Source) followPlaces(edits map[string]fileEdit, was Folders, then Source, every []*Rule) (moved bool, err error) {
	now, err := then.Folders()
	if err != nil {
		return false, err
	}
	names := map[string]string{} // PlaceKey before -> name
	for _, f := range was {
		if x, ok := now.Get(f.Key); ok && !slices.Equal(x.Path, f.Path) {
			names[PlaceKey(strings.Join(f.Path, "/"))] = strings.Join(x.Path, "/")
		}
	}
	for _, r := range every {
		if edits[r.At] == nil && slices.ContainsFunc(r.Sources, func(name string) bool { return names[PlaceKey(name)] != "" }) {
			edits[r.At], moved = s.renamePlaces(r.At, names), true
		}
	}
	return moved, nil
}

func (s Source) renamePlaces(at string, names map[string]string) fileEdit {
	return func(raw []byte) ([]byte, error) {
		f, err := s.readRules(at, raw)
		if errors.Is(err, ErrNoRule) {
			return nil, nil // the file is gone
		}
		if err != nil {
			return nil, err
		}
		for _, x := range f.list {
			o := x.(*jsonx.Object) // compiled
			places := texts(get(o, "sources"))
			for i, name := range places {
				if to := names[PlaceKey(name)]; to != "" {
					places[i] = to
				}
			}
			if len(places) > 0 {
				o.Set("sources", values(places))
			}
		}
		f.data.Set("rules", f.list)
		return Format(f.data), nil
	}
}

// add puts a new folder behind the others under the same top one, whose colour it has.
func (f *folderFile) add(e FolderEdit, key string, path []string) error {
	at, color := len(f.list), e.Color
	for i, x := range f.list {
		if there := texts(get(x, "path")); strings.EqualFold(there[0], path[0]) {
			path = slices.Concat(there[:1], path[1:])
			at, color = i+1, x.Str("color")
		}
	}
	x := jsonx.NewObject().Set("key", key).Set("path", values(path)).Set("icon", e.Icon).Set("color", color)
	f.list = slices.Insert(f.list, at, x)
	if len(f.groups) == 0 {
		return nil
	}
	if e.Group == "" {
		return &InputError{"group", lang.T("Bitte eine Regelgruppe wählen.")}
	}
	return f.regroup([]string{key}, e.Group)
}

// change: the subfolders come along, and all under the same top folder get the colour. Moved under another one, it takes the colour there.
func (f *folderFile) change(e FolderEdit, place Place, path []string) error {
	color, found := e.Color, false
	for _, x := range f.list {
		there := texts(get(x, "path"))
		if slices.Contains(place.Keys, x.Str("key")) {
			found = true
		} else if !samePath(there[:1], place.Path[:1]) && samePath(there[:1], path[:1]) {
			color = x.Str("color")
			path = slices.Concat(there[:1], path[1:])
		}
	}
	if !found {
		return &InputError{"", lang.T("Diesen Ordner legt Mail-Tools selbst fest.")}
	}
	if below(path, place.Path) {
		return &InputError{"name", lang.T("Ein Ordner kann nicht in sich selbst liegen.")}
	}
	for _, x := range f.list {
		there := texts(get(x, "path"))
		switch {
		case slices.Contains(place.Keys, x.Str("key")):
			there = path
			x.Set("icon", e.Icon)
		case below(there, place.Path):
			there = slices.Concat(path, there[len(place.Path):])
		}
		x.Set("path", values(there))
	}
	for _, x := range f.list {
		if samePath(texts(get(x, "path"))[:1], path[:1]) {
			x.Set("color", color)
		}
	}
	if e.Group == "" || slices.Equal(place.Keys, []string{UnconfirmedKey}) {
		return nil
	}
	return f.regroup(place.Keys, e.Group)
}

// leaveFolder: the rules of a file that sort into one of these folders sort into another one, or go.
func (s Source) leaveFolder(at string, keys []string, to string) fileEdit {
	return func(raw []byte) ([]byte, error) {
		f, err := s.readRules(at, raw)
		if errors.Is(err, ErrNoRule) {
			return nil, nil // the file is gone
		}
		if err != nil {
			return nil, err
		}
		used := f.used(nil)
		f.list = slices.DeleteFunc(f.list, func(x any) bool {
			o := x.(*jsonx.Object) // compiled
			if !slices.Contains(keys, o.Str("folder")) {
				return false
			}
			if to != "" {
				o.Set("folder", to)
			}
			return to == ""
		})
		f.data.Set("rules", f.list)
		f.dropLists(used)
		return Format(f.data), nil
	}
}

// ApplyFolder carries out a change, like ApplyEdit.
func (s Source) ApplyFolder(e FolderEdit, token string) (p PlannedFolder, err error) {
	err = s.edit(func(s Source) error {
		if p, err = s.PlanFolder(e); err != nil {
			return err
		}
		return s.carryOut(&p.Planned, token)
	})
	return p, err
}
