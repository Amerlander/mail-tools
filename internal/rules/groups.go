package rules

import (
	"bytes"
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// Rule groups: what somebody can switch on and off without knowing a single rule. They come with the rules, in folders.json
// beside the folders, because a group is what fills certain folders. A set without groups has nothing to switch, all its rules apply.
//
//	"groups": [{ "key": "newsletter", "name": "Newsletter", "text": "…", "folders": ["lesen"] }, … { …, "on": false }]
//
// Every folder belongs to exactly one group, and so does every rule. A rule of a group that is off still matches, but moves nothing
// (Rule.Off): otherwise its mails would slide to the next rule, a forged bank mail to the folder for money. So the
// groups do not change each other's numbers.
//
// The choice is a file of its own in the rule folder (without versions, beside it: folder.go), the same for all accounts. Own rules
// (own.go) belong to no group, they always apply.
//
//	rule-groups.json  { "groups": { "newsletter": true, "spam": false, "neueAbsender": false } }
//
// NewSendersKey stands among them, but is no group: it says whether sorting sets new senders aside that nothing confirms
// (sorter/unconfirmed.go), whatever set of rules applies.

// ChoiceFileName is the file with the choice.
const ChoiceFileName = "rule-groups.json"

// NewSendersKey is the key of that switch. With its capital letter it can never be the key of a group (groupKey).
const NewSendersKey = "neueAbsender"

const (
	newSendersName = "Neue Absender ohne Bestätigung"
	newSendersText = "Legt Mails neuer Absender beiseite, wenn nichts bestätigt, woher sie kommen. Das kann auch echte treffen, etwa die erste Anfrage eines Kunden. " +
		"Fallen sie durch die Prüfung oder fälscht jemand deine Adresse, geschieht es immer."
)

// Group is a group of rules.
type Group struct {
	Key     string
	Name    string   // as the interface names it
	Text    string   // what it does, a sentence or two
	Folders []string // keys of the folders its rules fill
	On      bool     // from Source.Groups as chosen, before that as the rules suggest
}

var groupKey = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// parseGroups reads "groups" of folders.json.
func parseGroups(v any, folders Folders) ([]Group, error) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, lang.Error(`"groups" ist keine nicht leere Liste (ohne Gruppen den Schluessel weglassen)`)
	}
	var out []Group
	in := map[string]string{} // folder -> its group
	for i, x := range list {
		e, ok := x.(*jsonx.Object)
		if !ok || e == nil {
			return nil, lang.Errorf("Gruppe Nr. %d muss ein Objekt sein", i+1)
		}
		g := Group{Key: e.Str("key"), Name: lang.Word(e.Str("name")), Text: lang.Word(e.Str("text")), On: true}
		at := lang.T("Gruppe Nr. %d", i+1)
		if g.Key != "" {
			at = lang.T("Gruppe \"%s\"", g.Key)
		}
		for _, k := range e.Keys() {
			if !contains([]string{"key", "name", "text", "folders", "on"}, k) {
				return nil, lang.Errorf("%s: unbekannter Schluessel \"%s\" (erlaubt: key, name, text, folders, on)", at, k)
			}
		}
		if !groupKey.MatchString(g.Key) {
			return nil, lang.Errorf(`%s: "key" aus a-z, 0-9 und -`, at)
		}
		if slices.ContainsFunc(out, func(x Group) bool { return x.Key == g.Key }) {
			return nil, lang.Errorf("%s gibt es doppelt", at)
		}
		if g.Name == "" || g.Text == "" {
			return nil, lang.Errorf(`%s: "name" und "text" fehlen`, at)
		}
		if on, has := e.Get("on"); has {
			if g.On, ok = on.(bool); !ok {
				return nil, lang.Errorf(`%s: "on" ist true oder false`, at)
			}
		}
		keys, _ := get(e, "folders").([]any)
		for _, k := range keys {
			key, _ := k.(string)
			if _, ok := folders.Get(key); !ok {
				return nil, lang.Errorf(`%s: den Ordner "%v" gibt es nicht`, at, k)
			}
			if other, ok := in[key]; ok {
				return nil, lang.Errorf(`%s: der Ordner "%s" gehoert schon zu "%s"`, at, key, other)
			}
			in[key] = g.Key
			g.Folders = append(g.Folders, key)
		}
		if g.Folders == nil {
			return nil, lang.Errorf(`%s: "folders" fehlt`, at)
		}
		out = append(out, g)
	}
	for _, f := range folders {
		if in[f.Key] == "" && f.Key != UnconfirmedKey { // no rule leads there
			return nil, lang.Errorf(`der Ordner "%s" gehoert zu keiner Gruppe`, f.Key)
		}
	}
	return out, nil
}

// Groups: the groups of the rules, in the order of the file, On as chosen; none if the set has no groups. A choice that cannot be
// read is an error, so that nothing is ever moved that somebody switched off.
func (s Source) Groups() ([]Group, error) {
	_, groups, err := s.folders()
	if err != nil || groups == nil {
		return nil, err
	}
	data, err := s.readChoice()
	if err != nil {
		return nil, err
	}
	chosen, _ := get(data, "groups").(*jsonx.Object)
	for i, g := range groups {
		if on, ok := get(chosen, g.Key).(bool); ok {
			groups[i].On = on
		}
	}
	return groups, nil
}

// SetsNewAside: whether new senders whom nothing confirms are set aside. A choice that does not say it is from before there was this
// switch, and then they always were; a new installation begins with one that says no (CreateFor).
func (s Source) SetsNewAside() (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	data, err := s.readChoice()
	if err != nil {
		return false, err
	}
	return newSendersOn(data), nil
}

func newSendersOn(choice *jsonx.Object) bool {
	groups, _ := get(choice, "groups").(*jsonx.Object)
	return get(groups, NewSendersKey) != false
}

// Switches: everything there is to switch, the groups and then the one for new senders.
func (s Source) Switches() ([]Group, error) {
	groups, err := s.Groups()
	if err != nil {
		return nil, err
	}
	on, err := s.SetsNewAside()
	if err != nil {
		return nil, err
	}
	return append(groups, Group{Key: NewSendersKey, Name: lang.Word(newSendersName), Text: lang.Word(newSendersText), Folders: []string{UnconfirmedKey}, On: on}), nil
}

// OffFolders: the folders of the groups that are off, for the fingerprint of the rules; nil where everything applies.
func (s Source) OffFolders() ([]string, error) {
	groups, err := s.Groups()
	var out []string
	for _, g := range groups {
		if !g.On {
			out = append(out, g.Folders...)
		}
	}
	return out, err
}

// readChoice reads the file with the choice; without one it is empty.
func (s Source) readChoice() (*jsonx.Object, error) {
	empty := jsonx.NewObject().Set("groups", jsonx.NewObject())
	if s.Choice == "" {
		return empty, nil
	}
	raw, err := s.readBeside(ChoiceFileName, s.Choice)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	fail := func(why any) (*jsonx.Object, error) {
		return nil, lang.Errorf("Die Auswahl der Regelgruppen ist nicht lesbar, bis dahin wird nichts sortiert: %v. Die Datei %s reparieren, oder löschen und neu auswählen.", why, s.Choice)
	}
	if err != nil {
		return fail(err)
	}
	data, err := jsonx.Parse(bytes.TrimPrefix(raw, []byte("\ufeff")))
	if err != nil {
		return fail(lang.T("kein gueltiges JSON (%v)", err))
	}
	o, _ := data.(*jsonx.Object)
	groups, ok := get(o, "groups").(*jsonx.Object)
	if !ok || groups == nil {
		return fail(lang.T(`erwartet { "groups": { … } }`))
	}
	for _, k := range groups.Keys() {
		if _, ok := get(groups, k).(bool); !ok {
			return fail(lang.T(`"%s" ist weder true noch false`, k))
		}
	}
	return o, nil
}

// SetGroups switches those of Switches that are in on (key -> on or off), the others stay as they are, and returns all of them. The
// file then says it for each, so that a later version of the rules with other suggestions changes nothing by itself.
func (s Source) SetGroups(on map[string]bool) (groups []Group, err error) {
	err = s.edit(func(s Source) error {
		groups, err = s.setGroups(on)
		return err
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

func (s Source) setGroups(on map[string]bool) ([]Group, error) {
	groups, err := s.Switches()
	if err != nil {
		return nil, err
	}
	for key := range on {
		if !slices.ContainsFunc(groups, func(g Group) bool { return g.Key == key }) {
			return nil, &InputError{"", lang.T("Die Regelgruppe „%s“ gibt es nicht. Seite neu laden.", key)}
		}
	}
	if s.Choice == "" {
		return nil, lang.Error("Hier lässt sich keine Auswahl speichern.")
	}
	switched := map[bool][]string{}
	for i, g := range groups {
		if v, ok := on[g.Key]; ok && v != g.On {
			groups[i].On = v
			switched[v] = append(switched[v], g.Name)
		}
	}
	var title []string
	for _, v := range []bool{true, false} {
		if names := switched[v]; names != nil {
			title = append(title, map[bool]string{true: lang.T("Eingeschaltet: "), false: lang.T("Ausgeschaltet: ")}[v]+strings.Join(names, ", "))
		}
	}
	if title == nil {
		title = []string{lang.T("Regelgruppen gewählt")}
	}
	var unreadable error // as it says itself
	err = s.saveBeside(ChoiceFileName, s.Choice, strings.Join(title, " · "), func(s Source) (*jsonx.Object, error) {
		data, err := s.readChoice()
		if err != nil {
			unreadable = err
			return nil, err
		}
		chosen := get(data, "groups").(*jsonx.Object) // checked by readChoice
		for _, g := range groups {
			chosen.Set(g.Key, g.On)
		}
		return data, nil
	})
	if err != nil && err != unreadable && !errors.Is(err, versions.ErrMoved) {
		err = lang.Errorf("Die Auswahl wurde nicht gespeichert (%s): %w", ChoiceFileName, err)
	}
	return groups, err
}

// assign says of the rules of the set to which group each belongs, and whether that is off.
func assign(rules []*Rule, groups []Group) {
	for _, r := range rules {
		for _, g := range groups {
			if slices.Contains(g.Folders, r.Folder) {
				r.Group, r.Off = g.Name, !g.On
			}
		}
	}
}
