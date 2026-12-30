package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// Changing one rule of the rule folder in the interface, a supplied one like any other: in the dialog if that can say it, else as text in
// the format of the files; switching it off and on, deleting it. The rule keeps its place, and the rest of its file its text.
//
// Every change can be looked at before (PlanEdit): the rules as they would be then, and the cases (check.go) that would go elsewhere.
// Those of a deleted rule go with it, the others are adapted, once somebody has seen them (Planned.Token).

// What can be done with a rule.
const (
	SwitchOff  = "off"
	SwitchOn   = "on"
	DeleteRule = "delete"
	SetSimple  = "change" // as the dialog says it
	SetText    = "text"   // as in the file
)

// RuleEdit is one of these changes. The same ID may stand in the files of two accounts, so the file belongs to it.
type RuleEdit struct {
	At string `json:"at"` // Rule.At
	ID string `json:"id"`
	Do string `json:"do"`

	Rule  OwnRule `json:"rule"`  // SetSimple. The account counts for own rules only, the others have it from their folder
	Text  string  `json:"text"`  // SetText: the rule
	Lists string  `json:"lists"` // SetText: the lists it names (RuleText.Lists); empty: they stay as they are
}

// Planned is what a change would do, or has done.
type Planned struct {
	Title  string // in the history
	Before *Rule
	After  *Rule        // nil: it is deleted
	Rules  Source       // the rules as they are then
	Cases  []FailedCase // that go elsewhere then
	Gone   bool         // these cases are deleted; else adapted
	Token  string       // to carry it out although there are Cases
	Done   bool

	edits map[string]fileEdit
}

// ErrNoRule: the rule to change is not (or no longer) there.
var ErrNoRule = lang.Error("Diese Regel gibt es nicht mehr. Seite neu laden.")

var errOnlyOwn = &InputError{"", "Diese Regeln lassen sich hier nicht ändern: Ihr Ordner hat keine Versionen."}

// put sets a key; one that is not there yet comes after the first of behind that is, else to the front.
func put(o *jsonx.Object, key string, v any, behind ...string) *jsonx.Object {
	if _, ok := o.Get(key); ok {
		return o.Set(key, v)
	}
	out, placed := jsonx.NewObject(), false
	after := slices.IndexFunc(behind, func(k string) bool { _, ok := o.Get(k); return ok })
	if after < 0 {
		out.Set(key, v)
		placed = true
	}
	for _, k := range o.Keys() {
		out.Set(k, get(o, k))
		if !placed && k == behind[after] {
			out.Set(key, v)
			placed = true
		}
	}
	return out
}

// switched is the rule, switched off or on.
func switched(rule *jsonx.Object, off bool) *jsonx.Object {
	if !off {
		rule.Delete("off")
		return rule
	}
	return put(rule, "off", true, "id")
}

// Every: all rules there are, of every account and with those that are switched off: the own ones, then the files of the accounts, then the
// common ones.
func (s Source) Every() ([]*Rule, error) {
	out, err := s.AllOwn()
	if err != nil {
		return nil, err
	}
	accounts, err := s.Accounts()
	if err != nil {
		return nil, err
	}
	common, err := s.LoadAll("")
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		rs, err := s.LoadAll(a)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			if !r.Own && r.FileAccount() != "" {
				out = append(out, r)
			}
		}
	}
	for _, r := range common {
		if !r.Own {
			out = append(out, r)
		}
	}
	return out, nil
}

// FileAccount: the account whose folder the rule is in, empty for the common and the own ones.
func (r *Rule) FileAccount() string {
	if rest, ok := strings.CutPrefix(r.At, "accounts/"); ok {
		a, _, _ := strings.Cut(rest, "/")
		return a
	}
	return ""
}

// Editable: rules in files can be changed here, not only the own ones.
func (s Source) Editable() bool { return s.folder != nil && s.err == nil }

// ruleFile reads one file with rules as somebody else might have it (raw).
type ruleFile struct {
	at    string
	data  *jsonx.Object
	list  []any
	rules []*Rule

	shared  *sharedLists   // those of lists.json, as they are with the change under way; nil: none, or not read yet
	changed map[string]any // of these: what the change made of them
}

func (s Source) readRules(at string, raw []byte) (*ruleFile, error) {
	f, err := parseRules(at, raw)
	if err != nil {
		return nil, err
	}
	return f, s.compile(f)
}

// parseRules reads the file without a look at what its rules say.
func parseRules(at string, raw []byte) (*ruleFile, error) {
	if raw == nil {
		return nil, ErrNoRule
	}
	v, err := jsonx.Parse(clean(raw))
	if err != nil {
		return nil, err
	}
	data, _ := v.(*jsonx.Object)
	f := &ruleFile{at: at, data: data}
	f.list, _ = get(data, "rules").([]any)
	f.list = slices.Clone(f.list)
	return f, nil
}

func (s Source) compile(f *ruleFile) error {
	if f.shared == nil {
		var err error
		if f.shared, err = s.lists(); err != nil {
			return err
		}
	}
	folders, err := s.Folders()
	if err != nil {
		return err
	}
	kinds, err := s.Kinds()
	if err != nil {
		return err
	}
	f.rules, err = compileFile(f.data, f.at, folders, kinds, f.shared, f.at == OwnFileName)
	return err
}

// scope: where the rules of the file look up a list.
func (f *ruleFile) scope() scope {
	s := scope{own: asObject(get(f.data, "lists"))}
	if f.shared != nil {
		s.shared = f.shared.lists
	}
	return s
}

func (f *ruleFile) index(id string) int {
	return slices.IndexFunc(f.rules, func(r *Rule) bool { return r.ID == id })
}

func (f *ruleFile) object(i int) *jsonx.Object { return f.list[i].(*jsonx.Object) } // compiled, so it is one

// rawFile: the file the rule is in, as it applies.
func (s Source) rawFile(at string) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	var b []byte
	var err error
	switch {
	case at == OwnFileName:
		b, err = s.readBeside(OwnFileName, s.Own)
	case !inFolder(at) || at == FoldersFile || at == KindsFile || at == ListsFile || at == CasesFile || at == ChoiceFileName:
		return nil, ErrNoRule
	default:
		b, err = fs.ReadFile(s.FS, at)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoRule
	}
	return b, err
}

// change carries out the edit in the file. The rule has to be the one it was made for (was).
func (e RuleEdit) change(s Source, f *ruleFile, was string) error {
	i := f.index(e.ID)
	if i < 0 {
		return ErrNoRule
	}
	x := f.object(i)
	if was != "" && was != flat(x) {
		return ErrOwnChanged
	}
	used := f.used(nil)
	switch e.Do {
	case SwitchOff, SwitchOn:
		f.list[i] = switched(x, e.Do == SwitchOff)
	case DeleteRule:
		f.list = slices.Delete(f.list, i, i+1)
	case SetSimple:
		neu, err := e.simple(s, f, i)
		if err != nil {
			return err
		}
		f.list[i] = neu
	case SetText:
		neu, err := e.text(s, f, i)
		if err != nil {
			return err
		}
		f.list[i] = neu
	default:
		return &InputError{"", lang.T("Unbekannte Änderung: ") + e.Do}
	}
	f.data.Set("rules", f.list)
	if e.Do == DeleteRule {
		f.dropLists(used)
	}
	if err := s.compile(f); err != nil {
		return e.explain(f, err)
	}
	if f.at == OwnFileName && e.Do != DeleteRule && e.Do != SwitchOff {
		return noTwin(f.rules, f.rules[i])
	}
	return nil
}

// simple: the rule as the dialog says it. What the dialog does not show stays.
func (e RuleEdit) simple(s Source, f *ruleFile, i int) (*jsonx.Object, error) {
	was := f.rules[i].Simple()
	if was == nil {
		return nil, &InputError{"", lang.T("Diese Regel sagt mehr, als sich im Dialog bearbeiten lässt.")}
	}
	folders, err := s.Folders()
	if err != nil {
		return nil, err
	}
	kinds, err := s.Kinds()
	if err != nil {
		return nil, err
	}
	o, err := e.Rule.normalize(folders, kinds)
	if err != nil {
		return nil, err
	}
	own := f.at == OwnFileName
	if !own && o.Folder == InboxKey {
		return nil, &InputError{"folder", lang.T("Bitte einen Ordner wählen.")}
	}
	x := f.object(i).Set("folder", o.Folder)
	if own && o.Account == "" {
		x.Delete("account")
	} else if own {
		x = put(x, "account", o.Account, "folder")
	}
	if o.Suggest {
		x = put(x, "suggest", true, "account", "folder")
	} else {
		x.Delete("suggest")
	}
	if !slices.Equal(was, o.Conditions) {
		x.Set("when", o.when())
		x.Delete("says") // it was about the old condition, and the dialog does not show it
	}
	if o.In == "" {
		x.Delete("sources")
	} else if o.In != f.rules[i].In() {
		x = put(x, "sources", []any{o.In}, "when")
	}
	return x, nil
}

// parseText reads what somebody typed: an object, and else in which line it stops being JSON.
func parseText(field, s string) (*jsonx.Object, error) {
	var x any
	var at *json.SyntaxError
	if err := json.Unmarshal([]byte(s), &x); errors.As(err, &at) {
		line := 1 + strings.Count(strings.TrimRight(s[:min(int(at.Offset), len(s))], "\n"), "\n")
		return nil, &InputError{field, lang.T("Zeile %d: Hier oder kurz davor fehlt ein Komma, ein Anführungszeichen oder eine Klammer, oder etwas davon steht zu viel da.", line)}
	}
	v, err := jsonx.Parse([]byte(s))
	o, ok := v.(*jsonx.Object)
	if err != nil || !ok || o == nil {
		return nil, &InputError{field, lang.T("Erwartet wird ein Objekt in geschweiften Klammern: { … }")}
	}
	return o, nil
}

// text: the rule and its lists as they were typed. A shared one is changed where it stands, for all rules (ruleFile.changed), and never deleted.
func (e RuleEdit) text(s Source, f *ruleFile, i int) (*jsonx.Object, error) {
	x, err := parseText("text", e.Text)
	if err != nil {
		return nil, err
	}
	if id := x.Str("id"); id != e.ID {
		return nil, &InputError{"text", lang.T("Der Name der Regel (\"id\") bleibt „%s“: Er steht im Protokoll bei jeder Mail, die sie sortiert hat.", e.ID)}
	}
	folders, err := s.Folders()
	if err != nil {
		return nil, err
	}
	if key, ok := get(x, "folder").(string); ok && key != InboxKey {
		if _, ok := folders.Get(key); !ok {
			var keys []string
			for _, x := range folders {
				keys = append(keys, x.Key)
			}
			return nil, &InputError{"text", lang.T("Den Ordner „%s“ gibt es nicht. Es gibt: %s.", key, strings.Join(keys, ", "))}
		}
	}
	if strings.TrimSpace(e.Lists) == "" {
		return x, nil
	}
	typed, err := parseText("lists", e.Lists)
	if err != nil {
		return nil, err
	}
	lists, _ := get(f.data, "lists").(*jsonx.Object)
	if lists == nil {
		lists = jsonx.NewObject()
	}
	shown, shared := f.shown(f.list[i])
	f.changed = map[string]any{}
	for _, name := range typed.Keys() {
		v := get(typed, name)
		_, there := lists.Get(name)
		was, all := f.shared.lists.Get(name)
		switch {
		case shown[name]:
		case shared[name]:
			if !same(was, v) {
				f.changed[name] = v
			}
			continue
		case there:
			return nil, &InputError{"lists", lang.T("Eine Liste „%s“ hat diese Datei schon, für andere Regeln. Bitte einen anderen Namen nehmen, oder sie mit \"@%s\" einbinden.", name, name)}
		case all:
			return nil, &InputError{"lists", lang.T("Eine Liste „%s“ gibt es schon gemeinsam für alle Regeln. Bitte einen anderen Namen nehmen, oder sie mit \"@%s\" einbinden.", name, name)}
		}
		lists.Set(name, v)
	}
	if len(f.changed) > 0 {
		if s.folder == nil {
			return nil, errOnlyOwn
		}
		if f.shared, err = f.shared.with(f.changed); err != nil {
			return nil, e.explain(f, err)
		}
	}
	f.list[i] = x
	f.data = put(f.data, "lists", lists, "about", "$schema")
	_, still := f.shown(x)
	for name := range shared {
		if _, ok := typed.Get(name); !ok && still[name] {
			return nil, &InputError{"lists", lang.T("Die Liste „%s“ fehlt, sie wird noch gebraucht.", name)}
		}
	}
	needed := f.used(nil)
	for name := range shown {
		if _, ok := typed.Get(name); ok {
			continue
		}
		if needed[name] {
			return nil, &InputError{"lists", lang.T("Die Liste „%s“ fehlt, sie wird noch gebraucht.", name)}
		}
		lists.Delete(name)
	}
	if lists.Len() == 0 {
		f.data.Delete("lists")
	}
	return x, nil
}

// explain: what is wrong with a rule that was typed, without the file and the rule everybody sees.
func (e RuleEdit) explain(f *ruleFile, err error) error {
	if e.Do != SetText {
		return err
	}
	msg := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(err.Error(), f.at), ListsFile), ", ")
	field := "text"
	if strings.HasPrefix(msg, lang.T("Liste \"")) && strings.TrimSpace(e.Lists) != "" {
		field = "lists"
	}
	msg = strings.TrimPrefix(strings.TrimPrefix(msg, lang.T("Regel \"%s\"", e.ID)), ": ")
	return &InputError{field, strings.TrimPrefix(msg, ", ")}
}

// used: the lists of the file these rules name, also through other lists; nil: all rules.
func (f *ruleFile) used(rule any) map[string]bool {
	own, _, _ := f.scope().named(f.conditions(rule))
	return own
}

// usedShared: the same for the shared lists.
func (f *ruleFile) usedShared(rule any) map[string]bool {
	_, shared, _ := f.scope().named(f.conditions(rule))
	return shared
}

// conditions of this rule, or of all; one after the other in a list.
func (f *ruleFile) conditions(rule any) (out []any) {
	rules := f.list
	if rule != nil {
		rules = []any{rule}
	}
	for _, r := range rules {
		out = append(out, get(asObject(r), "when"))
	}
	return out
}

// shown: the lists the dialog gives with a rule, those of the file and the shared ones. Should it need two of the same name, one of the file and
// through others the shared one, that of the file is meant.
func (f *ruleFile) shown(rule any) (own, shared map[string]bool) {
	own, shared = f.used(rule), f.usedShared(rule)
	maps.DeleteFunc(shared, func(name string, _ bool) bool { return own[name] })
	return own, shared
}

// dropLists removes the lists only deleted rules named: those that were used before and are not any more. The shared ones stay, also if nobody
// names them now.
func (f *ruleFile) dropLists(before map[string]bool) {
	now := f.used(nil)
	lists, _ := get(f.data, "lists").(*jsonx.Object)
	for name := range before {
		if !now[name] {
			lists.Delete(name)
		}
	}
	if lists != nil && lists.Len() == 0 {
		f.data.Delete("lists")
	}
}

// RuleText is a rule as it stands in its file, in the house style.
type RuleText struct {
	Text   string
	Lists  string // the lists it names, those of its file and then those of lists.json, in the same form as there; empty: none
	Shared []SharedList
}

// SharedList is one of these lists that other rules name, too.
type SharedList struct {
	Name  string
	Rules int // how many others, for one of lists.json in all files
}

// Text gives a rule to edit as text.
func (s Source) Text(at, id string) (t RuleText, err error) {
	raw, err := s.rawFile(at)
	if err != nil {
		return t, err
	}
	f, err := s.readRules(at, raw)
	if err != nil {
		return t, err
	}
	i := f.index(id)
	if i < 0 {
		return t, ErrNoRule
	}
	t.Text = strings.TrimSpace(string(Format(f.list[i])))
	own, shared := f.shown(f.list[i])
	if len(own)+len(shared) == 0 {
		return t, nil
	}
	others := map[string]int{}
	for j, x := range f.list {
		if j == i {
			continue
		}
		for name := range f.used(x) {
			if own[name] {
				others[name]++
			}
		}
	}
	if len(shared) > 0 {
		files, err := s.everyFile()
		if err != nil {
			return t, err
		}
		for _, g := range files {
			for j, x := range g.list {
				if g.at == at && j == i {
					continue
				}
				for name := range g.usedShared(x) {
					if shared[name] {
						others[name]++
					}
				}
			}
		}
	}
	lists := jsonx.NewObject()
	add := func(from *jsonx.Object, used map[string]bool) {
		for _, name := range from.Keys() {
			if !used[name] {
				continue
			}
			lists.Set(name, get(from, name))
			if others[name] > 0 {
				t.Shared = append(t.Shared, SharedList{name, others[name]})
			}
		}
	}
	add(listsOf(f.data), own)
	add(f.shared.lists, shared)
	var b bytes.Buffer
	writeBroken(&b, lists, "", []string{"lists"})
	t.Lists = b.String()
	return t, nil
}

// everyFile: all files with rules, those of the accounts and the own ones as well, not compiled.
func (s Source) everyFile() (out []*ruleFile, err error) {
	shared, err := s.lists()
	if err != nil {
		return nil, err
	}
	accounts, err := s.Accounts()
	if err != nil {
		return nil, err
	}
	names := []string{OwnFileName}
	for _, a := range append(accounts, "") {
		files, err := s.Files(a)
		if err != nil {
			return nil, err
		}
		for _, n := range files {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	for _, n := range names {
		raw, err := s.rawFile(n)
		if errors.Is(err, ErrNoRule) {
			continue
		} else if err != nil {
			return nil, err
		}
		f, err := parseRules(n, raw)
		if err != nil {
			return nil, err
		}
		f.shared = shared
		out = append(out, f)
	}
	return out, nil
}

// after: the rules as they are once these changes are made.
func (s Source) after(edits map[string]fileEdit) (Source, memFS, error) {
	files := memFS{}
	if s.folder != nil {
		files = s.FS.(memFS)
	} else {
		for name, file := range map[string]string{OwnFileName: s.Own, ChoiceFileName: s.Choice} {
			if b, err := s.readBeside(name, file); err == nil {
				files[name] = b
			} else if file != "" && !errors.Is(err, fs.ErrNotExist) {
				return s, nil, err
			}
		}
	}
	files, err := files.edited(edits)
	if err != nil {
		return s, nil, err
	}
	s.beside = files
	if s.folder != nil {
		s.FS = files
	}
	return s, files, nil
}

// DraftEdit is PlanEdit without a look at the cases, for a preview while somebody types.
func (s Source) DraftEdit(e RuleEdit) (Planned, error) {
	p := Planned{Gone: e.Do == DeleteRule}
	if s.folder == nil && e.At != OwnFileName {
		return p, errOnlyOwn
	}
	raw, err := s.rawFile(e.At)
	if err != nil {
		return p, err
	}
	f, err := s.readRules(e.At, raw)
	if err != nil {
		return p, err
	}
	i := f.index(e.ID)
	if i < 0 {
		return p, ErrNoRule
	}
	p.Before = f.rules[i]
	was := flat(f.list[i])
	if err := e.change(s, f, was); err != nil {
		return p, err
	}
	if e.Do != DeleteRule {
		p.After = f.rules[i]
	}
	what := map[string]string{SwitchOff: lang.T("Regel ausgeschaltet"), SwitchOn: lang.T("Regel eingeschaltet"), DeleteRule: lang.T("Regel gelöscht")}[e.Do]
	if what == "" {
		what = lang.T("Regel geändert")
	}
	p.Title = what + ": " + p.Before.about()
	p.edits = map[string]fileEdit{e.At: func(raw []byte) ([]byte, error) {
		f, err := s.readRules(e.At, raw)
		if err != nil {
			return nil, err
		}
		if err := e.change(s, f, was); err != nil {
			return nil, err
		}
		return Format(f.data), nil
	}}
	if len(f.changed) > 0 {
		p.edits[ListsFile] = changeShared(f.changed)
	}
	p.Rules, _, err = s.after(p.edits)
	return p, err
}

// about names a rule in the history: an own one by what it looks for, the others by their label.
func (r *Rule) about() string {
	if r.Own {
		for _, x := range r.Simple() {
			if x.named() {
				return strings.Trim(x.Value, "<>")
			}
		}
	}
	return r.Label()
}

// PlanEdit says what a change would do.
func (s Source) PlanEdit(e RuleEdit) (Planned, error) {
	p, err := s.DraftEdit(e)
	if err != nil {
		return p, err
	}
	return p, s.settle(&p)
}

// settle checks the rules as they would be, and finds the cases that go elsewhere then.
func (s Source) settle(p *Planned) error {
	if s.folder == nil {
		_, err := p.Rules.AllOwn()
		return err
	}
	files := p.Rules.FS.(memFS)
	now := Inspect(files, s.General, s.folder.ui)
	if now.Problems != nil {
		return &InputError{"", now.Problems[0].Error()}
	}
	if now.Failed == nil {
		return nil
	}
	before := Inspect(s.FS, s.General, s.folder.ui) // an older version that was brought back may fail some already
	p.Cases = slices.DeleteFunc(now.Failed, func(f FailedCase) bool {
		return slices.ContainsFunc(before.Failed, func(b FailedCase) bool { return reflect.DeepEqual(b.Case, f.Case) })
	})
	if len(p.Cases) == 0 {
		p.Cases = nil
		return nil
	}
	h := sha256.New()
	for _, n := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00%s", n, len(files[n]), files[n])
	}
	p.Token = hex.EncodeToString(h.Sum([]byte(s.version)))
	cases := casesEdit(p.Cases, nil)
	if p.Gone {
		cases = casesEdit(nil, p.Cases)
	}
	if first := p.edits[CasesFile]; first != nil {
		p.edits[CasesFile] = func(raw []byte) ([]byte, error) {
			raw, err := first(raw)
			if err != nil {
				return nil, err
			}
			return cases(raw)
		}
	} else {
		p.edits[CasesFile] = cases
	}
	return nil
}

// ApplyEdit carries out a change. If cases go elsewhere then, nothing happens at first (Planned.Done), only with the token of that
// answer. Should the rules have changed since, it asks again.
func (s Source) ApplyEdit(e RuleEdit, token string) (p Planned, err error) {
	err = s.edit(func(s Source) error {
		if p, err = s.PlanEdit(e); err != nil {
			return err
		}
		return s.carryOut(&p, token)
	})
	return p, err
}

func (s Source) carryOut(p *Planned, token string) error {
	if p.Cases != nil && token != p.Token {
		return nil
	}
	var err error
	if s.folder == nil {
		var data any
		if data, err = jsonx.Parse(p.Rules.beside.(memFS)[OwnFileName]); err == nil {
			err = writeFormatted(s.Own, data.(*jsonx.Object))
		}
	} else {
		err = s.commit(p.edits, p.Title)
	}
	if err == nil {
		p.Done, p.Token = true, ""
		return nil
	}
	if errors.Is(err, versions.ErrMoved) || errors.Is(err, versions.ErrBusy) {
		return err
	}
	return lang.Errorf("Die Änderung wurde nicht gespeichert: %w", err)
}
