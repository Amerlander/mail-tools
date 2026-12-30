package rules

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// The owner's own rules, made in the interface: one file in the rule folder (without versions, beside it: folder.go), in the
// format of the other rule files (rules.schema.json). They apply before all others, in the order of the file; a new one goes to the front.
//
// Two things differ, because there is only this one file: a rule names its account itself ("account", none: all
// accounts), where the repository says it with the folder. And IDs begin with OwnPrefix, which the loader refuses in
// the rule files of the repository: so an own ID never meets one that Claude gives a new rule later.
//
// A third, because there is a rule to overrule: "folder" may be InboxKey, then the mails stay in the inbox. In the other files that is
// possible for a time only (age.go). And one for mails that were read keeps the unread ones in the inbox until then (hold.go).

const (
	OwnFileName = "eigene-regeln.json"
	OwnPrefix   = "eigene:"
)

// Condition is a condition of the simple kind the interface edits: the field contains the text, the sender is from a domain, the mail
// is (not) of a kind, its sender is confirmed or not, its date does not fit its delivery, it is older than so many days, or the owner has
// read it or not.
type Condition struct {
	Field string `json:"field"` // one of Fields
	Value string `json:"value"` // the text; the domain; the key of the kind; OriginConfirmed or OriginUnconfirmed; DatedAhead or DatedBack; the number of days; Read or Unread
	Not   bool   `json:"not,omitempty"`
}

// Fields of a Condition beside those with a text. Only signs that mean something to the owner without the text of the mail; the
// others (meta.go) are for rule files.
const (
	FieldDomain = "domain" // the sender's domain with all its subdomains; in the file "from" with the expression of domainRegex
	FieldKind   = "kind"
	FieldOrigin = "origin"
	FieldDated  = "dated" // in the file "datedAhead" or "datedBack" with the limits of dated.go
	FieldOlder  = "older" // in the file "not": { "youngerThan": "30d" } (age.go)
	FieldRead   = "read"
)

// Fields are all there are, in the order of the dialog. Agents and the assistant are told of the same ones (internal/server).
var Fields = []string{"from", FieldDomain, "to", "subject", FieldKind, FieldOrigin, FieldDated, FieldOlder, FieldRead}

// What FieldRead can be: "read": true or false in the file.
const (
	Read   = "read"
	Unread = "unread"
)

// OwnRule is what the interface edits; all conditions have to hold.
type OwnRule struct {
	Folder     string      `json:"folder"`     // key of Folders or InboxKey
	Account    string      `json:"account"`    // empty: all accounts
	In         string      `json:"in"`         // the folder it applies in, its levels with „/“ (place.go); empty: the default folder
	Conditions []Condition `json:"conditions"` // none: all mails, only with In
	Suggest    bool        `json:"suggest"`    // the mails stay in the inbox until the owner has gone through them (Rule.Suggest)

	New *FolderEdit `json:"-"` // instead of Folder: a target folder that is made together with the rule (ownfolder.go)
}

// InputError: a rule that cannot be saved like this. Field: folder, in, conditions or conditions.<n>, empty for the rest.
type InputError struct{ Field, Msg string }

func (e *InputError) Error() string { return lang.Word(e.Msg) }

// ErrNoOwnRule: the rule to change is not (or no longer) in the file.
var ErrNoOwnRule = lang.Error("Diese eigene Regel gibt es nicht mehr. Seite neu laden.")

const (
	simpleMax     = 10  // conditions of a rule
	simpleTextMin = 2   // a single letter would match nearly everything
	simpleTextMax = 200 // characters of a condition
)

var simpleFields = []string{"from", "to", "subject"} // these contain a text

// named: the condition says whom or what the mails are about, so a rule can be called by its value.
func (c Condition) named() bool { return c.Field == FieldDomain || contains(simpleFields, c.Field) }

var reDomain = regexp.MustCompile(`^[\pL\pM\pN_-]+(\.[\pL\pM\pN_-]+)+$`)

const domainStart, domainEnd = `@([^>]*\.)?`, `>` // around the domain in an expression

// domainRegex: everything from this domain and its subdomains, written as in the guide and the assistant's instructions.
func domainRegex(domain string) string {
	return "/" + domainStart + strings.ReplaceAll(domain, ".", `\.`) + domainEnd + "/i"
}

// domainOf: the domain of an expression that domainRegex would write exactly like this; empty for any other pattern.
func domainOf(p Pattern) string {
	if p.Regex == nil {
		return ""
	}
	d := strings.TrimSuffix(strings.TrimPrefix(p.Regex.Source, domainStart), domainEnd)
	d = strings.ReplaceAll(d, `\.`, ".")
	if !reDomain.MatchString(d) || domainRegex(d) != "/"+p.Regex.Source+"/"+p.Regex.Flags {
		return ""
	}
	return d
}

var editMu sync.Mutex // reading, changing and writing the own rules or the choice of groups is one step

// edit runs fn with the rules as they are now. Where a change makes a version, it starts over if another program made one meanwhile.
func (s Source) edit(fn func(Source) error) error {
	editMu.Lock()
	defer editMu.Unlock()
	if s.folder == nil {
		return fn(s)
	}
	for try := 1; ; try++ {
		now := s.folder.locate()
		now.title = s.title
		if err := fn(now); try == 5 || !errors.Is(err, versions.ErrMoved) {
			return err
		}
	}
}

// Titled: changes get this title in the history, made from the one they would have.
func (s Source) Titled(title func(string) string) Source { s.title = title; return s }

// readBeside reads the own rules or the choice of groups: from the version that applies, or from the file in the data folder.
func (s Source) readBeside(name, file string) ([]byte, error) {
	if s.beside != nil {
		return fs.ReadFile(s.beside, name)
	}
	return os.ReadFile(file)
}

// saveBeside writes one of the two, as change makes it out of what it is now.
func (s Source) saveBeside(name, file, title string, change func(Source) (*jsonx.Object, error)) error {
	if s.folder == nil {
		data, err := change(s)
		if err != nil {
			return err
		}
		return writeFormatted(file, data)
	}
	return s.commit(map[string]fileEdit{name: func(raw []byte) ([]byte, error) {
		data, err := change(s.with(name, raw))
		if err != nil {
			return nil, err
		}
		return Format(data), nil
	}}, title)
}

// with: s with another text of the own rules or of the choice.
func (s Source) with(name string, raw []byte) Source {
	files := memFS{}
	if raw != nil {
		files[name] = raw
	}
	s.beside = files
	return s
}

// commit makes these changes one version of the rule folder.
func (s Source) commit(edits map[string]fileEdit, title string) error {
	if s.title != nil {
		title = s.title(title)
	}
	return s.folder.change(s, edits, nil, title)
}

// readOwn reads and checks the file. Without one there are no own rules; anything else that keeps it from being read
// is an error, so that nothing is ever sorted without them.
func (s Source) readOwn() (*jsonx.Object, []*Rule, error) {
	folders, err := s.Folders() // without them nothing can be said about a rule, so this comes first
	if err != nil {
		return nil, nil, err
	}
	empty := jsonx.NewObject().Set("rules", []any{})
	if s.Own == "" {
		return empty, nil, nil
	}
	fail := func(err error) error {
		return lang.Errorf("Eigene Regeln fehlerhaft, ohne sie wird nichts sortiert. %w (Datei: %s).", err, s.Own)
	}
	raw, err := s.readBeside(OwnFileName, s.Own)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil, nil
	}
	if err != nil {
		return nil, nil, fail(err)
	}
	data, err := jsonx.Parse(bytes.TrimPrefix(raw, []byte("\ufeff"))) // some editors put a BOM in front
	if err != nil {
		return nil, nil, fail(lang.Errorf("%s: kein gueltiges JSON (%v)", OwnFileName, err))
	}
	kinds, err := s.Kinds() // what is wrong with these files is no mistake in the own rules
	if err != nil {
		return nil, nil, err
	}
	shared, err := s.lists()
	if err != nil {
		return nil, nil, err
	}
	rules, err := compileFile(data, OwnFileName, folders, kinds, shared, true)
	if err != nil {
		return nil, nil, fail(err)
	}
	seen := map[string]bool{}
	for _, r := range rules {
		if seen[r.ID] {
			return nil, nil, fail(lang.Errorf("Doppelte Regel-ID \"%s\"", r.ID))
		}
		seen[r.ID] = true
	}
	return data.(*jsonx.Object), rules, nil
}

// AllOwn: the own rules of all accounts, in the order in which they apply, with those that are switched off (Enabled).
func (s Source) AllOwn() ([]*Rule, error) {
	_, rules, err := s.readOwn()
	return rules, err
}

func (r *Rule) appliesTo(account string) bool { return r.Account == "" || r.Account == account }

// LoadOwn: the own rules that apply to an account.
func (s Source) LoadOwn(account string) ([]*Rule, error) {
	all, err := s.AllOwn()
	if err != nil {
		return nil, err
	}
	var out []*Rule
	for _, r := range all {
		if r.appliesTo(account) && !r.Disabled {
			out = append(out, r)
		}
	}
	return out, nil
}

// OwnText: the own rules that apply to an account as text, for the fingerprint of the rules; nil without any.
func (s Source) OwnText(account string) ([]byte, error) {
	data, rules, err := s.readOwn()
	if err != nil {
		return nil, err
	}
	list, _ := get(data, "rules").([]any)
	var out []any
	for i, r := range rules {
		if r.appliesTo(account) && !r.Disabled {
			out = append(out, list[i])
		}
	}
	if out == nil {
		return nil, nil
	}
	o := jsonx.NewObject()
	if l, ok := data.Get("lists"); ok { // lists of patterns, for rules written by hand
		o.Set("lists", l)
	}
	return jsonx.Marshal(o.Set("rules", out), "")
}

// Simple: the conditions as the interface edits them, empty for a rule for all mails of a folder; nil if the rule says more than that.
func (r *Rule) Simple() []Condition {
	if len(r.Sources) > 1 {
		return nil
	}
	out := []Condition{}
	add := func(c *Cond) bool {
		for i := range c.Clauses {
			x, ok := c.Clauses[i].simple()
			if !ok {
				return false
			}
			out = append(out, x)
		}
		return true
	}
	if cl := r.When.Clauses; len(cl) == 1 && cl[0].Key == "all" {
		for _, c := range cl[0].Conds {
			if !add(c) {
				return nil
			}
		}
	} else if !add(r.When) {
		return nil
	}
	return out
}

func (cl *Clause) simple() (c Condition, ok bool) {
	switch domain := domainOf(cl.Pattern); {
	case cl.Key == "from" && domain != "":
		return Condition{Field: FieldDomain, Value: domain}, true
	case contains(simpleFields, cl.Key):
		return Condition{Field: cl.Key, Value: cl.Pattern.Text}, !cl.Pattern.IsList() && cl.Pattern.Regex == nil
	case cl.Key == "kind" && len(cl.Kinds) == 1:
		return Condition{Field: FieldKind, Value: cl.Kinds[0].Key}, true
	case cl.Key == "not" && len(cl.Not.Clauses) == 1 && cl.Not.Clauses[0].Key == "kind":
		c, ok = cl.Not.Clauses[0].simple()
		c.Not = true
		return c, ok
	case cl.olderDays() > 0:
		return Condition{Field: FieldOlder, Value: strconv.Itoa(cl.olderDays())}, true
	case cl.Key == "origin" && len(cl.Values) == 1 && cl.Values[0] == OriginConfirmed:
		return Condition{Field: FieldOrigin, Value: OriginConfirmed}, true
	case cl.Key == "origin" && notConfirmed(cl.Values):
		return Condition{Field: FieldOrigin, Value: OriginUnconfirmed}, true
	case cl.datedSimple() != "":
		return Condition{Field: FieldDated, Value: cl.datedSimple()}, true
	case cl.Key == "read" && cl.Yes:
		return Condition{Field: FieldRead, Value: Read}, true
	case cl.Key == "read":
		return Condition{Field: FieldRead, Value: Unread}, true
	}
	return c, false
}

// notConfirmed: the values of "origin" for „nicht bestätigt“ in the interface: nothing confirms the sender, or a check failed.
// Not „nicht geprüft“, which says nothing about a mail.
func notConfirmed(values []string) bool {
	return len(values) == 2 && slices.Contains(values, OriginUnconfirmed) && slices.Contains(values, OriginFailed)
}

// check: what is wrong with a condition.
func (c Condition) check(kinds []*Kind) string {
	n := utf8.RuneCountInString(c.Value)
	switch {
	case c.Field == FieldKind && n == 0:
		return lang.T("Bitte eine Art wählen.")
	case c.Field == FieldKind && !slices.ContainsFunc(kinds, func(k *Kind) bool { return k.Key == c.Value }):
		return lang.T("Diese Art von Mail gibt es nicht: ") + c.Value
	case c.Field == FieldKind:
		return ""
	case c.Not:
		return lang.T("„Nicht“ gibt es nur bei der Art der Mail.")
	case c.Field == FieldOrigin && c.Value != OriginConfirmed && c.Value != OriginUnconfirmed:
		return lang.T("Bitte „bestätigt“ oder „nicht bestätigt“ wählen.")
	case c.Field == FieldDated && datedKeys[c.Value] == "":
		return lang.T("Bitte „in der Zukunft“ oder „weit zurück“ wählen.")
	case c.Field == FieldOlder && c.days() == 0:
		return lang.T("Bitte eine Zahl von 1 bis %d eingeben.", olderMax)
	case c.Field == FieldRead && c.Value != Read && c.Value != Unread:
		return lang.T("Bitte „gelesen“ oder „ungelesen“ wählen.")
	case c.Field == FieldOrigin || c.Field == FieldDated || c.Field == FieldOlder || c.Field == FieldRead:
		return ""
	case c.Field == FieldDomain && (n > simpleTextMax || !reDomain.MatchString(c.Value)):
		return lang.T("Bitte nur eine Domain eingeben, etwa hof.example.")
	case c.Field == FieldDomain:
		return ""
	case !contains(simpleFields, c.Field):
		return lang.T("Unbekanntes Feld: ") + c.Field
	case n == 0:
		return lang.T("Bitte einen Text eingeben.")
	case n < simpleTextMin:
		return lang.T("Ein einzelnes Zeichen passt auf fast jede Mail. Bitte mehr eingeben.")
	case n > simpleTextMax:
		return lang.T("Höchstens %d Zeichen.", simpleTextMax)
	}
	return ""
}

// excludes: no mail meets both.
func (c Condition) excludes(d Condition) bool {
	switch c.Field {
	case FieldKind:
		return d.Field == FieldKind && d.Value == c.Value && d.Not != c.Not
	case FieldOrigin, FieldDated, FieldRead:
		return d.Field == c.Field && d.Value != c.Value
	}
	return false
}

// normalize trims the rule and says what is wrong with it. The origin comes last: only for a mail that meets the conditions
// before it does sorting have to read the whole header from the server.
func (o OwnRule) normalize(folders Folders, kinds []*Kind) (OwnRule, error) {
	if _, ok := folders.Get(o.Folder); !ok && o.Folder != InboxKey {
		return o, &InputError{"folder", lang.T("Bitte einen Ordner wählen.")}
	}
	if err := checkAccount(o.Account); err != nil {
		return o, &InputError{"", err.Error()}
	}
	o.In = strings.TrimSpace(o.In)
	if err := o.checkPlace(folders); err != nil {
		return o, err
	}
	conditions := []Condition{}
	for i, c := range o.Conditions {
		at := fmt.Sprintf("conditions.%d", i)
		c.Value = strings.TrimSpace(c.Value)
		if c.Field == FieldDomain {
			c.Value = strings.TrimPrefix(c.Value, "@")
		}
		if msg := c.check(kinds); msg != "" {
			return o, &InputError{at, msg}
		}
		if c.Field == FieldOlder {
			c.Value = strconv.Itoa(c.days()) // „030“
		}
		if slices.ContainsFunc(conditions, c.excludes) {
			return o, &InputError{at, lang.T("Das widerspricht einer Bedingung darüber: Die Regel träfe nie.")}
		}
		if !slices.Contains(conditions, c) {
			conditions = append(conditions, c)
		}
	}
	if len(conditions) == 0 && o.In == "" {
		return o, &InputError{"conditions", lang.T("Eine Regel braucht mindestens eine Bedingung.")}
	}
	if len(conditions) > simpleMax {
		return o, &InputError{"conditions", lang.T("Höchstens %d Bedingungen.", simpleMax)}
	}
	slices.SortStableFunc(conditions, func(a, b Condition) int {
		return cmp.Compare(btoi(a.Field == FieldOrigin), btoi(b.Field == FieldOrigin))
	})
	o.Conditions = conditions
	o.Suggest = o.Suggest && o.Folder != InboxKey // nowhere to move them to
	return o, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// when writes the conditions as in a rule file. Text that would be read as a regex or a list becomes { "text": … }.
func (o OwnRule) when() *jsonx.Object {
	written := func(c Condition) (key string, value any) {
		switch s := c.Value; {
		case c.Not:
			return "not", jsonx.NewObject().Set(c.Field, s)
		case c.Field == FieldDomain:
			return "from", domainRegex(s)
		case c.Field == FieldOrigin && s == OriginUnconfirmed:
			return c.Field, []any{OriginUnconfirmed, OriginFailed}
		case c.Field == FieldDated:
			return datedKeys[s], datedLimits[s]
		case c.Field == FieldOlder:
			return "not", jsonx.NewObject().Set("youngerThan", s+"d")
		case c.Field == FieldRead:
			return c.Field, s == Read
		case contains(simpleFields, c.Field) && (s[0] == '/' || s[0] == '@'):
			return c.Field, jsonx.NewObject().Set("text", s)
		default:
			return c.Field, s
		}
	}
	flat, twice := jsonx.NewObject(), false
	all := []any{}
	for _, c := range o.Conditions {
		key, value := written(c)
		if _, ok := flat.Get(key); ok {
			twice = true
		}
		flat.Set(key, value)
		all = append(all, jsonx.NewObject().Set(key, value))
	}
	if twice {
		return jsonx.NewObject().Set("all", all)
	}
	return flat
}

func (o OwnRule) object(id string) *jsonx.Object {
	out := jsonx.NewObject().Set("id", id).Set("folder", o.Folder)
	if o.Account != "" {
		out.Set("account", o.Account)
	}
	if o.Suggest {
		out.Set("suggest", true)
	}
	out.Set("when", o.when())
	if o.In != "" {
		out.Set("sources", []any{o.In})
	}
	return out
}

// SenderText is a sender as the sorter reads it, „Name <address>“: an address typed on its own gets its brackets.
func SenderText(from string) string {
	if s := strings.TrimSpace(from); strings.Contains(s, "@") && !strings.ContainsAny(s, "<> \t") {
		return " <" + s + ">"
	}
	return from
}

// FromAddress is a rule for the mails of exactly this address, in all accounts. With its brackets the text fits neither
// a longer address nor another domain („<a@x.de>“ is not in „<aa@x.de>“), and the interface can edit it like any other.
func FromAddress(address, folder string) OwnRule {
	return OwnRule{Folder: folder, Conditions: []Condition{{Field: "from", Value: "<" + strings.TrimSpace(address) + ">"}}}
}

// exactAddress: the address in a condition of FromAddress, empty for any other text.
func exactAddress(p Pattern) string {
	s, ok := strings.CutPrefix(p.Text, "<")
	if !ok {
		return ""
	}
	if s, ok = strings.CutSuffix(s, ">"); !ok || strings.ContainsAny(s, "<>") {
		return ""
	}
	return s
}

// Compile checks the rule and gives it as the loader would, for the preview before saving. kinds: those of the set (Source.Kinds).
func (o OwnRule) Compile(id string, folders Folders, kinds ...*Kind) (*Rule, error) {
	o, err := o.normalize(folders, kinds)
	if err != nil {
		return nil, err
	}
	if id == "" {
		id = OwnPrefix + "neu"
	}
	rules, err := compileFile(jsonx.NewObject().Set("rules", []any{o.object(id)}), OwnFileName, folders, kinds, nil, true)
	if err != nil {
		return nil, err
	}
	return rules[0], nil
}

// sameConditions: both rules match the same mails; the second of them would never have an effect.
func sameConditions(a, b *Rule) bool {
	key := func(r *Rule) string {
		var s []string
		for _, c := range r.Simple() {
			s = append(s, fmt.Sprintf("%s\x00%v\x00%s", c.Field, c.Not, lc(c.Value)))
		}
		slices.Sort(s)
		return strings.Join(s, "\x01")
	}
	return a.Account == b.Account && a.Simple() != nil && b.Simple() != nil && PlaceKey(a.In()) == PlaceKey(b.In()) && key(a) == key(b)
}

var reNoSlug = regexp.MustCompile(`[^a-z0-9]+`)

// newID: an ID that says what the rule is about („eigene:kurse-toepferhof-example“), as it stands in the log of moves.
func newID(o OwnRule, taken []*Rule) string {
	about := o.In
	aged := func(c Condition) bool { return c.Field == FieldOlder } // a number names nothing
	if i := slices.IndexFunc(o.Conditions, Condition.named); i >= 0 {
		about = o.Conditions[i].Value
	} else if i := slices.IndexFunc(o.Conditions, func(c Condition) bool { return !aged(c) }); i >= 0 {
		about = o.Conditions[i].Value
	} else if i := slices.IndexFunc(o.Conditions, aged); i >= 0 && about == "" {
		about = lang.T("älter als %s", AgeText(time.Duration(o.Conditions[i].days())*24*time.Hour))
	}
	slug := strings.Trim(reNoSlug.ReplaceAllString(FoldText(about), "-"), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	if slug == "" {
		slug = "regel"
	}
	id := OwnPrefix + slug
	for n := 2; slices.ContainsFunc(taken, func(r *Rule) bool { return r.ID == id }); n++ {
		id = fmt.Sprintf("%s%s-%d", OwnPrefix, slug, n)
	}
	return id
}

// OwnChange is what becomes of one own rule, before and after as the file has it (nil: it is not there). It can be shown
// before it is carried out (ApplyOwn), and taken back later (Back).
type OwnChange struct {
	ID     string          `json:"id"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
	Behind int             `json:"behind,omitempty"` // how many rules come after it: where it goes, should it have to go back
	Folder *FolderEdit     `json:"folder,omitempty"` // the target folder that is made with it (NewFolder), or goes with it (DeleteFolder)
}

// Back is the change that takes this one back.
func (c OwnChange) Back() OwnChange {
	c.Before, c.After = c.After, c.Before
	if c.Folder != nil {
		f := *c.Folder
		if f.Do = DeleteFolder; c.Folder.Do == DeleteFolder {
			f.Do = NewFolder
		}
		c.Folder = &f
	}
	return c
}

// ErrOwnChanged: the rule is not (any more) as the change expects it.
var ErrOwnChanged = lang.Error("Die Regel wurde inzwischen geändert oder gelöscht.")

func rawRule(x any) (json.RawMessage, error) { return jsonx.Marshal(x, "") }

// planOwn says what saving would do, without doing it. In edit, if it is to be carried out.
func (s Source) planOwn(id string, o OwnRule) (*Rule, OwnChange, error) {
	none := OwnChange{}
	if o.New != nil {
		f, p, err := s.planNew(*o.New)
		if err != nil {
			return nil, none, err
		}
		o.Folder, o.New = f.Key, nil
		rule, c, err := p.Rules.planOwn(id, o)
		c.Folder = &f
		return rule, c, err
	}
	folders, err := s.Folders()
	if err != nil {
		return nil, none, err
	}
	kinds, err := s.Kinds()
	if err != nil {
		return nil, none, err
	}
	if o, err = o.normalize(folders, kinds); err != nil {
		return nil, none, err
	}
	data, rules, err := s.readOwn()
	if err != nil {
		return nil, none, err
	}
	i := -1
	if id != "" {
		if i = slices.IndexFunc(rules, func(r *Rule) bool { return r.ID == id }); i < 0 {
			return nil, none, ErrNoOwnRule
		}
		if rules[i].Simple() == nil {
			return nil, none, &InputError{"", lang.T("Diese Regel ist von Hand geschrieben und sagt mehr, als sich hier bearbeiten lässt.")}
		}
	} else {
		id = newID(o, rules)
	}
	rule, err := o.Compile(id, folders, kinds...)
	if err != nil {
		return nil, none, err
	}
	rule.Disabled = i >= 0 && rules[i].Disabled
	if err := noTwin(rules, rule); err != nil {
		return nil, none, err
	}
	c := OwnChange{ID: id, Behind: len(rules)}
	neu := o.object(id)
	if i >= 0 {
		list, _ := get(data, "rules").([]any)
		if says, ok := list[i].(*jsonx.Object).Get("says"); ok && slices.Equal(rules[i].Simple(), rule.Simple()) { // else it was about the old condition
			neu.Set("says", says)
		}
		if note, ok := list[i].(*jsonx.Object).Get("note"); ok {
			neu.Set("note", note)
		}
		neu = switched(neu, rule.Disabled)
		if c.Before, err = rawRule(list[i]); err != nil {
			return nil, none, err
		}
		c.Behind = len(rules) - 1 - i
	}
	c.After, err = rawRule(neu)
	return rule, c, err
}

// noTwin: of two rules with the same conditions the second would never have an effect. One that is switched off is in nobody's way.
func noTwin(rules []*Rule, rule *Rule) error {
	for _, r := range rules {
		if r.ID != rule.ID && !r.Disabled && !rule.Disabled && sameConditions(r, rule) {
			return &InputError{"", lang.T("Für diese Bedingungen gibt es schon eine eigene Regel nach „%s“.", r.FolderName())}
		}
	}
	return nil
}

// PlanOwn checks a new rule (id "") or a change and says what saving it would do.
func (s Source) PlanOwn(id string, o OwnRule) (OwnChange, error) {
	_, c, err := s.planOwn(id, o)
	return c, err
}

// PlanDelete says what deleting a rule would do.
func (s Source) PlanDelete(id string) (OwnChange, error) {
	data, rules, err := s.readOwn()
	if err != nil {
		return OwnChange{}, err
	}
	i := slices.IndexFunc(rules, func(r *Rule) bool { return r.ID == id })
	if i < 0 {
		return OwnChange{}, ErrNoOwnRule
	}
	list, _ := get(data, "rules").([]any)
	raw, err := rawRule(list[i])
	return OwnChange{ID: id, Before: raw, Behind: len(rules) - 1 - i}, err
}

// CreateOwn puts a new rule in front of the others.
func (s Source) CreateOwn(o OwnRule) (rule *Rule, c OwnChange, err error) {
	err = s.edit(func(s Source) error {
		if rule, c, err = s.planOwn("", o); err != nil {
			return err
		}
		return s.applyOwn(c)
	})
	if err != nil {
		return nil, c, err
	}
	return rule, c, nil
}

// SaveOwn puts a new rule in front of the others (id "") or changes the one with this ID, which keeps its place.
func (s Source) SaveOwn(id string, o OwnRule) (rule *Rule, err error) {
	err = s.edit(func(s Source) error {
		var c OwnChange
		if rule, c, err = s.planOwn(id, o); err != nil {
			return err
		}
		return s.applyOwn(c)
	})
	if err != nil {
		return nil, err
	}
	return rule, nil
}

// DeleteOwn removes a rule.
func (s Source) DeleteOwn(id string) error {
	return s.edit(func(s Source) error {
		c, err := s.PlanDelete(id)
		if err != nil {
			return err
		}
		return s.applyOwn(c)
	})
}

// ApplyOwn carries out exactly this change. If the rule is not as it was then, nothing happens (ErrOwnChanged).
func (s Source) ApplyOwn(c OwnChange) error {
	return s.edit(func(s Source) error { return s.applyOwn(c) })
}

func (s Source) applyOwn(c OwnChange) error {
	if s.Own == "" {
		return lang.Error("Hier lassen sich keine eigenen Regeln speichern.")
	}
	if c.Folder != nil {
		return s.applyBoth(c)
	}
	var refused error // for what is in the file, no failure to write it
	err := s.saveBeside(OwnFileName, s.Own, s.changeTitle(c), func(s Source) (data *jsonx.Object, err error) {
		data, refused = s.withChange(c)
		return data, refused
	})
	if err == nil || errors.Is(err, versions.ErrMoved) || err == refused {
		return err
	}
	return lang.Errorf("Die Regel wurde nicht gespeichert (%s): %w", OwnFileName, err)
}

// changeTitle names a change in the history: „Neue Regel: Töpferhof“.
func (s Source) changeTitle(c OwnChange) string {
	what, raw := lang.T("Regel geändert"), c.After
	switch {
	case c.Before == nil:
		what = lang.T("Neue Regel")
	case c.After == nil:
		what, raw = lang.T("Regel gelöscht"), c.Before
	}
	about := strings.TrimPrefix(c.ID, OwnPrefix)
	if r, err := s.OwnVersion(raw); err == nil {
		about = r.about()
	}
	return what + ": " + about
}

// withChange: the file with the own rules after this change.
func (s Source) withChange(c OwnChange) (*jsonx.Object, error) {
	data, rules, err := s.readOwn()
	if err != nil {
		return nil, err
	}
	folders, err := s.Folders()
	if err != nil {
		return nil, err
	}
	list, _ := get(data, "rules").([]any)
	list = slices.Clone(list)
	i := slices.IndexFunc(rules, func(r *Rule) bool { return r.ID == c.ID })
	var now json.RawMessage
	if i >= 0 {
		if now, err = rawRule(list[i]); err != nil {
			return nil, err
		}
	}
	if !bytes.Equal(now, c.Before) {
		return nil, ErrOwnChanged
	}
	switch {
	case c.After == nil && i < 0:
		return nil, ErrNoOwnRule
	case c.After == nil:
		list = slices.Delete(list, i, i+1)
	default:
		rule, err := s.compileVersion(c.After, data, folders)
		if err != nil {
			return nil, err
		}
		if err := noTwin(rules, rule); err != nil {
			return nil, err
		}
		neu, err := jsonx.Parse(c.After)
		if err != nil {
			return nil, err
		}
		if i >= 0 {
			list[i] = neu
		} else {
			list = slices.Insert(list, max(0, len(list)-c.Behind), neu)
		}
	}
	data.Set("rules", list)
	_, err = s.compileOwn(data, folders)
	return data, err
}

// compileOwn: these own rules, with the kinds of mail and the shared lists there are.
func (s Source) compileOwn(data any, folders Folders) ([]*Rule, error) {
	kinds, err := s.Kinds()
	if err != nil {
		return nil, err
	}
	shared, err := s.lists()
	if err != nil {
		return nil, err
	}
	return compileFile(data, OwnFileName, folders, kinds, shared, true)
}

// compileVersion reads one rule, with the lists of the file it is from.
func (s Source) compileVersion(raw json.RawMessage, data *jsonx.Object, folders Folders) (*Rule, error) {
	x, err := jsonx.Parse(raw)
	if err != nil {
		return nil, err
	}
	o := jsonx.NewObject()
	if l, ok := data.Get("lists"); ok {
		o.Set("lists", l)
	}
	rules, err := s.compileOwn(o.Set("rules", []any{x}), folders)
	if err != nil {
		return nil, err
	}
	return rules[0], nil
}

// OwnVersion reads a rule out of an OwnChange.
func (s Source) OwnVersion(raw json.RawMessage) (*Rule, error) {
	data, _, err := s.readOwn()
	if err != nil {
		return nil, err
	}
	folders, err := s.Folders()
	if err != nil {
		return nil, err
	}
	return s.compileVersion(raw, data, folders)
}

// OwnNow: all own rules by ID, as the file has them now.
func (s Source) OwnNow() (map[string]json.RawMessage, error) {
	data, rules, err := s.readOwn()
	if err != nil {
		return nil, err
	}
	list, _ := get(data, "rules").([]any)
	out := map[string]json.RawMessage{}
	for i, r := range rules {
		if out[r.ID], err = rawRule(list[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}
