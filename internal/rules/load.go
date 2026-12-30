package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// Regeldateien (JSON, Format R4; Schema: rules/rules.schema.json), geprueft wie compileRuleFile in
// der frueheren Node-Fassung (engine.js), mit denselben Meldungen.

var (
	fileKeys        = []string{"$schema", "about", "lists", "rules"}
	ruleKeys        = []string{"id", "off", "folder", "suggest", "says", "note", "when", "sources"}
	patternMatchers = []string{"from", "to", "subject", "listId", "body"}
	matchers        = append(append([]string{}, patternMatchers...), "header", "since", "before", "youngerThan", "datedAhead", "datedBack", "read", "bodyScore", "origin", "replyTo", "senderInText", "links", "disguisedLink", "linkSpelling", "senderSpelling", "nameSpelling", "subjectSpelling", "kind", "all", "any", "atLeast", "not")
	listName        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	regexForm       = regexp.MustCompile(`(?s)^/(.*)/([a-z]*)$`)
	dateForm        = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

type compiler struct {
	file      string
	kinds     []*Kind
	lists     *jsonx.Object
	shared    map[string][]Pattern // those of lists.json (lists.go), for names that lists has not
	resolved  map[string][]Pattern
	resolving map[string]bool
}

// fileError: Meldung mit Datei und Stelle; wird als panic geworfen und in CompileFile aufgefangen.
type fileError struct{ msg string }

func (c *compiler) fail(where, msg string) {
	if where != "" {
		panic(fileError{c.file + ", " + where + ": " + msg})
	}
	panic(fileError{c.file + ": " + msg})
}

func (c *compiler) onlyKeys(o *jsonx.Object, allowed []string, where string) {
	for _, k := range o.Keys() {
		if !contains(allowed, k) {
			c.fail(where, lang.T("unbekannter Schluessel \"%s\" (erlaubt: %s)", k, strings.Join(allowed, ", ")))
		}
	}
}

// text: fehlt der Wert, ist das in Ordnung; sonst muss er Text sein.
func (c *compiler) text(o *jsonx.Object, key, where string) string {
	v, ok := o.Get(key)
	if !ok {
		return ""
	}
	s, isText := v.(string)
	if !isText {
		c.fail(where, lang.T("\"%s\" muss Text sein", key))
	}
	return s
}

func isObj(v any) bool {
	o, ok := v.(*jsonx.Object)
	return ok && o != nil
}

func (c *compiler) list(ref, where string) []Pattern {
	name := ref[1:]
	l, ok := c.lists.Get(name)
	if !ok {
		if v, ok := c.shared[name]; ok {
			return v
		}
		if c.file == ListsFile {
			c.fail(where, lang.T(`unbekannte Liste "%s": Eine gemeinsame Liste kann nur andere gemeinsame einbinden (Text, der mit @ beginnt, als { "text": "%s" } schreiben)`, ref, ref))
		}
		c.fail(where, lang.T(`unbekannte Liste "%s" (Text, der mit @ beginnt, als { "text": "%s" } schreiben)`, ref, ref))
	}
	if v, ok := c.resolved[name]; ok {
		return v
	}
	if c.resolving[name] {
		c.fail(where, lang.T("Liste \"%s\" bindet sich selbst ein", ref))
	}
	at := lang.T("Liste \"%s\"", name)
	if !listName.MatchString(name) {
		c.fail(at, lang.T("Name nur aus a-z, 0-9 und -"))
	}
	if !isObj(l) {
		c.fail(at, lang.T(`erwartet { "patterns": [...] }`))
	}
	lo := l.(*jsonx.Object)
	c.onlyKeys(lo, []string{"note", "patterns"}, at)
	c.text(lo, "note", at)
	ps, isArr := get(lo, "patterns").([]any)
	if !isArr {
		c.fail(at, lang.T(`"patterns" muss eine Liste sein`))
	}
	c.resolving[name] = true
	v := c.patternArray(ps, at+", patterns")
	delete(c.resolving, name)
	c.resolved[name] = v
	return v
}

func get(o *jsonx.Object, k string) any {
	v, _ := o.Get(k)
	return v
}

func (c *compiler) patternArray(arr []any, where string) []Pattern {
	if len(arr) == 0 {
		c.fail(where, lang.T("leere Liste"))
	}
	out := []Pattern{}
	for i, p := range arr {
		at := fmt.Sprintf("%s[%d]", where, i)
		if s, ok := p.(string); ok && strings.HasPrefix(s, "@") {
			out = append(out, c.list(s, at)...)
		} else {
			out = append(out, c.pattern(p, at))
		}
	}
	return out
}

func (c *compiler) pattern(p any, where string) Pattern {
	if a, ok := p.([]any); ok {
		return listPattern(c.patternArray(a, where))
	}
	if o, ok := p.(*jsonx.Object); ok && o != nil {
		c.onlyKeys(o, []string{"text"}, where)
		t, ok := get(o, "text").(string)
		if !ok || t == "" {
			c.fail(where, lang.T(`{ "text": ... } braucht einen nicht leeren Text`))
		}
		return textPattern(t)
	}
	s, ok := p.(string)
	if !ok || s == "" {
		c.fail(where, lang.T(`Muster muss nicht leerer Text, "/regex/flags", "@liste" oder eine Liste davon sein`))
	}
	if strings.HasPrefix(s, "@") {
		return listPattern(c.list(s, where))
	}
	m := regexForm.FindStringSubmatch(s)
	if m == nil {
		return textPattern(s)
	}
	source, flags := m[1], m[2]
	if source == "" {
		c.fail(where, lang.T("leere Regex ")+s)
	}
	if strings.Trim(flags, "ims") != "" || hasDuplicate(flags) {
		c.fail(where, lang.T(`Regex %s: erlaubte Flags sind i, m, s (Text, der so aussieht, als { "text": ... } schreiben)`, s))
	}
	re, err := compileRegex(source, flags)
	if err != nil {
		c.fail(where, lang.T("kaputte Regex %s: %v", s, err))
	}
	return regexPattern(re)
}

func hasDuplicate(s string) bool {
	for i := range s {
		if strings.IndexByte(s[i+1:], s[i]) >= 0 {
			return true
		}
	}
	return false
}

// parseDate wie Date.parse("JJJJ-MM-TTT00:00:00Z"): Monat 1-12, Tag 1-31 (der 30. Februar wird der 2. Maerz).
func parseDate(s string) (time.Time, bool) {
	if !dateForm.MatchString(s) {
		return time.Time{}, false
	}
	y, _ := strconv.Atoi(s[:4])
	mo, _ := strconv.Atoi(s[5:7])
	d, _ := strconv.Atoi(s[8:])
	if mo < 1 || mo > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC), true
}

func (c *compiler) when(w any, where string) *Cond {
	o, ok := w.(*jsonx.Object)
	if !ok || o == nil {
		c.fail(where, lang.T("Bedingung muss ein Objekt sein"))
	}
	if o.Len() == 0 {
		c.fail(where, lang.T("leere Bedingung"))
	}
	out := &Cond{}
	for _, k := range o.Keys() {
		v := get(o, k)
		at := where + "." + k
		cl := Clause{Key: k}
		switch {
		case contains(patternMatchers, k):
			cl.Pattern = c.pattern(v, at)
		case k == "header":
			h, ok := v.(*jsonx.Object)
			if !ok || h == nil || h.Len() == 0 {
				c.fail(at, lang.T(`erwartet { "kopfzeile": Muster }`))
			}
			for _, name := range h.Keys() {
				cl.Headers = append(cl.Headers, HeaderMatch{name, c.pattern(get(h, name), at+"."+name)})
			}
		case k == "since" || k == "before":
			s, _ := v.(string)
			t, ok := parseDate(s)
			if !ok {
				c.fail(at, lang.T(`Datum als "JJJJ-MM-TT"`))
			}
			cl.Date, cl.at = s, t
		case k == "youngerThan" || k == "datedAhead" || k == "datedBack":
			s, _ := v.(string)
			if cl.age, ok = parseAge(s); !ok {
				c.fail(at, lang.T(`Zeitspanne als "15m", "24h" oder "7d" (Minuten, Stunden, Tage)`))
			}
			cl.Date = s
		case k == "bodyScore":
			bo, ok := v.(*jsonx.Object)
			if !ok || bo == nil {
				c.fail(at, lang.T(`erwartet { "patterns": [...], "min": n }`))
			}
			c.onlyKeys(bo, []string{"patterns", "min"}, at)
			var patterns []Pattern
			switch ps := get(bo, "patterns").(type) {
			case string:
				if !strings.HasPrefix(ps, "@") {
					c.fail(at+".patterns", lang.T(`erwartet eine Liste von Mustern oder "@liste"`))
				}
				patterns = c.list(ps, at+".patterns")
			case []any:
				patterns = c.patternArray(ps, at+".patterns")
			default:
				c.fail(at+".patterns", lang.T(`erwartet eine Liste von Mustern oder "@liste"`))
			}
			cl.Score = &Score{patterns, c.min(get(bo, "min"), len(patterns), at+".min")}
		case k == "origin":
			cl.Values = c.values(v, originValues, at)
		case k == "replyTo":
			cl.Values = c.values(v, replyValues, at)
		case k == "links":
			cl.Values = c.values(v, linkValues, at)
		case k == "disguisedLink":
			cl.Values = c.values(v, disguiseValues, at)
		case k == "linkSpelling" || k == "senderSpelling":
			cl.Values = c.values(v, spellingValues, at)
		case k == "nameSpelling" || k == "subjectSpelling":
			cl.Values = c.values(v, wordValues, at)
		case k == "senderInText" || k == "read":
			if cl.Yes, ok = v.(bool); !ok {
				c.fail(at, lang.T("erwartet true oder false"))
			}
		case k == "kind":
			var known []string
			for _, x := range c.kinds {
				known = append(known, x.Key)
			}
			if known == nil && c.file == KindsFile {
				c.fail(at, lang.T("nur Arten, die in der Datei davor stehen"))
			} else if known == nil {
				c.fail(at, lang.T("die Regeln haben keine Mail-Arten (")+KindsFile+")")
			}
			for _, key := range c.values(v, known, at) {
				cl.Kinds = append(cl.Kinds, c.kinds[slices.Index(known, key)])
			}
		case k == "atLeast":
			o, ok := v.(*jsonx.Object)
			if !ok || o == nil {
				c.fail(at, lang.T(`erwartet { "min": n, "of": [...] }`))
			}
			c.onlyKeys(o, []string{"min", "of"}, at)
			cl.Conds = c.conds(get(o, "of"), at+".of")
			cl.Min = c.min(get(o, "min"), len(cl.Conds), at+".min")
		case k == "all" || k == "any":
			cl.Conds = c.conds(v, at)
		case k == "not":
			cl.Not = c.when(v, at)
		default:
			c.fail(at, lang.T("unbekannter Matcher \"%s\" (erlaubt: %s)", k, strings.Join(matchers, ", ")))
		}
		out.Clauses = append(out.Clauses, cl)
	}
	return out
}

func (c *compiler) conds(v any, at string) (out []*Cond) {
	a, ok := v.([]any)
	if !ok || len(a) == 0 {
		c.fail(at, lang.T("erwartet eine nicht leere Liste von Bedingungen"))
	}
	for i, x := range a {
		out = append(out, c.when(x, fmt.Sprintf("%s[%d]", at, i)))
	}
	return out
}

func (c *compiler) min(v any, entries int, at string) int {
	min, ok := v.(float64)
	if !ok || min != math.Trunc(min) || math.IsInf(min, 0) || min < 1 {
		c.fail(at, lang.T("erwartet eine ganze Zahl ab 1"))
	}
	if min > float64(entries) {
		c.fail(at, lang.T("%s ist mehr als die %d Eintraege, die Bedingung traefe nie", jsonx.Number(min), entries))
	}
	return int(min)
}

// values: one of the known words, or a list of them (one is enough).
func (c *compiler) values(v any, known []string, at string) (out []string) {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	if len(list) == 0 {
		c.fail(at, lang.T("leere Liste"))
	}
	for _, x := range list {
		s, _ := x.(string)
		if !contains(known, s) {
			c.fail(at, lang.T("unbekannter Wert %s (erlaubt: %s)", flat(x), strings.Join(known, ", ")))
		}
		out = append(out, s)
	}
	return out
}

// CompileFile prueft eine Regeldatei (Wert von jsonx.Parse) und uebersetzt sie: "/regex/flags" -> Regex,
// { "text": ... } -> Text, "@liste" -> Muster der Liste (in einer Liste an dieser Stelle eingesetzt, sonst die
// Liste selbst). Prueft dasselbe wie rules.schema.json und zusaetzlich Ordner-Schluessel (folders), Regex, Listen und
// bodyScore.min. Die Meldung nennt Datei und Regel. file: Name fuer Meldungen und Rule.File.
// kinds: those of the set (kinds.go), for conditions with "kind".
func CompileFile(data any, file string, folders Folders, kinds ...*Kind) (rules []*Rule, err error) {
	return compileFile(data, file, folders, kinds, nil, false)
}

// compileFile: own is the file with the owner's rules (own.go). It has the format of the other files, but a rule there
// names its account itself, and its ID begins with OwnPrefix. shared: the lists of lists.json, nil: there are none.
func compileFile(data any, file string, folders Folders, kinds []*Kind, shared *sharedLists, own bool) (rules []*Rule, err error) {
	keys := ruleKeys
	if own {
		keys = append(append([]string{}, ruleKeys...), "account")
	}
	if file == "" {
		file = lang.T("Regeldatei")
	}
	c := &compiler{file: file, kinds: kinds, resolved: map[string][]Pattern{}, resolving: map[string]bool{}}
	if shared != nil {
		c.shared = shared.patterns
	}
	defer func() {
		if r := recover(); r != nil {
			rules, err = nil, failure(r)
		}
	}()
	o, ok := data.(*jsonx.Object)
	if !ok || o == nil {
		c.fail("", lang.T(`erwartet ein Objekt { "rules": [...] }`))
	}
	c.onlyKeys(o, fileKeys, "")
	c.text(o, "about", "")
	list, ok := get(o, "rules").([]any)
	if !ok {
		c.fail("", lang.T(`"rules" fehlt oder ist keine Liste`))
	}
	c.readLists(o)

	for i, x := range list {
		ro, isO := x.(*jsonx.Object)
		at := lang.T("Regel Nr. %d", i+1)
		if id, ok := get(ro, "id").(string); isO && ok && id != "" {
			at = lang.T("Regel \"%s\"", id)
		}
		if !isO || ro == nil {
			c.fail(at, lang.T("Regel muss ein Objekt sein"))
		}
		c.onlyKeys(ro, keys, at)
		id, ok := get(ro, "id").(string)
		if !ok || id == "" {
			c.fail(at, lang.T(`"id" fehlt`))
		}
		if strings.HasPrefix(id, OwnPrefix) != own {
			if own {
				c.fail(at, lang.T(`"id" muss mit "%s" beginnen`, OwnPrefix))
			}
			c.fail(at, lang.T(`"id" darf nicht mit "%s" beginnen, so heissen nur eigene Regeln (%s)`, OwnPrefix, OwnFileName))
		}
		account := c.text(ro, "account", at)
		if _, has := ro.Get("account"); has && account == "" {
			c.fail(at, lang.T(`"account" darf nicht leer sein (ohne "account" gilt die Regel fuer alle Postfaecher)`))
		}
		folder, ok := get(ro, "folder").(string)
		if !ok || folder == "" {
			c.fail(at, lang.T(`"folder" fehlt`))
		}
		target, known := folders.Get(folder)
		if !known && folder != InboxKey {
			if own {
				c.fail(at, lang.T(`den Ordner "%s" gibt es nicht`, folder)) // read by the owner, who does not know the keys
			}
			c.fail(at, lang.T("unbekannter Ordner-Schluessel \"%s\" (siehe src/folders.js)", folder))
		}
		note, says := c.text(ro, "note", at), c.says(ro, at)
		disabled, isBool := get(ro, "off").(bool)
		if _, has := ro.Get("off"); has && !isBool {
			c.fail(at, lang.T(`"off" ist true oder false`))
		}
		suggest, isBool := get(ro, "suggest").(bool)
		if _, has := ro.Get("suggest"); has && !isBool {
			c.fail(at, lang.T(`"suggest" ist true oder false`))
		}
		if suggest && folder == InboxKey {
			c.fail(at, lang.T(`"suggest" braucht einen Ordner, in den die Mails sollen: Mit "posteingang" bleiben sie ohnehin liegen`))
		}
		w, hasWhen := ro.Get("when")
		if !hasWhen {
			c.fail(at, `"when" fehlt`)
		}
		var sources []string
		if s, has := ro.Get("sources"); has {
			a, ok := s.([]any)
			if !ok || len(a) == 0 {
				c.fail(at, lang.T(`"sources" muss eine nicht leere Liste von Ordnernamen sein`))
			}
			for _, e := range a {
				t, ok := e.(string)
				if !ok || t == "" {
					c.fail(at, lang.T(`"sources" muss eine nicht leere Liste von Ordnernamen sein`))
				}
				sources = append(sources, t)
			}
		}
		when := &Cond{} // of all mails of a folder
		if x, isObject := w.(*jsonx.Object); sources == nil || !isObject || x == nil || x.Len() > 0 {
			when = c.when(w, at+", when")
		}
		r := &Rule{ID: id, Folder: folder, Path: target.Path, notJunk: target.NotJunk, Says: says, Note: note, Disabled: disabled, Suggest: suggest, When: when, Sources: sources, File: file, At: file, Own: own, Account: account}
		if r.elsewhere() && r.Stays() {
			c.fail(at, lang.T(`"posteingang" gibt es nicht mit einem Ordner in "sources"`))
		}
		if r.elsewhere() && r.Suggest {
			c.fail(at, lang.T(`"suggest" gibt es nicht mit einem Ordner in "sources"`))
		}
		if r.Stays() && !own && !r.Waits() {
			c.fail(at, lang.T(`"posteingang" gibt es hier nur auf Zeit: Die Bedingung braucht "youngerThan", etwa "24h", oder "read": false`))
		}
		r.usesBody, r.placeTargets = r.When.usesBody(), placeTargets(sources, folders)
		if own {
			r.hold = r.keeper()
		}
		rules = append(rules, r)
	}
	c.checkLists()
	return rules, nil
}

// CompileCondition reads a single condition, what stands under "when" in a rule, as a rule without ID and folder: to try one out before
// it becomes part of a set (backup.Measure). file: its name in messages. The lists of rule files ("@name") are not known here.
func CompileCondition(raw []byte, file string, kinds []*Kind) (r *Rule, err error) {
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil, lang.Errorf("%s: kein gueltiges JSON (%v)", file, err)
	}
	c := &compiler{file: file, kinds: kinds, lists: jsonx.NewObject(), resolved: map[string][]Pattern{}, resolving: map[string]bool{}}
	defer func() {
		if x := recover(); x != nil {
			r, err = nil, failure(x)
		}
	}()
	if o, ok := data.(*jsonx.Object); ok && o != nil {
		for _, k := range []string{"when", "rules"} {
			if _, has := o.Get(k); has {
				c.fail("", lang.T(`erwartet nur die Bedingung, also das Objekt, das in einer Regel unter "when" steht`))
			}
		}
	}
	r = &Rule{When: c.when(data, lang.T("Bedingung")), File: file}
	r.usesBody = r.When.usesBody()
	return r, nil
}

// failure: the message of fail; anything else that was thrown goes on.
func failure(r any) error {
	fe, ok := r.(fileError)
	if !ok {
		panic(r)
	}
	return errors.New(fe.msg)
}

func (c *compiler) readLists(o *jsonx.Object) {
	c.lists = jsonx.NewObject()
	if l := get(o, "lists"); l != nil { // data.lists ?? {}
		lo, ok := l.(*jsonx.Object)
		if !ok {
			c.fail("", lang.T(`"lists" muss ein Objekt sein`))
		}
		c.lists = lo
	}
}

// checkLists: Auch ungenutzte Listen pruefen: eine kaputte Regex faellt sofort auf, nicht erst beim ersten Einbinden
func (c *compiler) checkLists() {
	for _, name := range c.lists.Keys() {
		c.list("@"+name, "")
	}
}

// ruleFileNames: die .json-Dateien eines Ordners, nach Namen sortiert (fehlt der Ordner: keine).
func ruleFileNames(fsys fs.FS, dir string) ([]string, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func loadDir(fsys fs.FS, dir string, folders Folders, kinds []*Kind, shared *sharedLists) ([]*Rule, error) {
	names, err := ruleFileNames(fsys, dir)
	if err != nil {
		return nil, err
	}
	var rules []*Rule
	for _, name := range names {
		file := path.Base(dir) + "/" + name
		raw, err := fs.ReadFile(fsys, path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		data, err := jsonx.Parse(raw)
		if err != nil {
			return nil, lang.Errorf("%s: kein gueltiges JSON (%v)", file, err)
		}
		r, err := compileFile(data, file, folders, kinds, shared, false)
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			x.At = dir + "/" + name
		}
		rules = append(rules, r...)
	}
	return rules, nil
}

// checkAccount verhindert, dass ein Kontoname aus einer Anfrage aus dem Regelordner herausfuehrt.
func checkAccount(account string) error {
	if account == "." || account == ".." || strings.ContainsAny(account, `/\`) {
		return lang.Errorf("Ungueltiger Postfachname \"%s\"", account)
	}
	return nil
}

// Source is where the rules come from: the rule folder (folders.json, lists.json, common/, accounts/<account>/) and the file with the
// owner's own rules. Everything that sorts, checks or shows rules loads them here (Load), so that they mean the same
// everywhere. Locate finds it for a data folder.
type Source struct {
	FS     fs.FS
	Path   string // the rule folder on disk, empty for the built-in rules
	Own    string // eigene-regeln.json, in the rule folder or beside it; empty: no own rules (tests)
	Choice string // rule-groups.json there too (groups.go); empty: the groups as the rules suggest (tests)

	// Of a folder with versions (folder.go). Then FS is the version that applies, not the files as they lie there
	folder  *folder
	version versions.ID
	beside  fs.FS               // where the own rules and the choice are read instead of from the files Own and Choice
	title   func(string) string // Titled

	General fs.FS // the rules built in, for the kinds of mail of a set that has none of its own (kinds.go); nil: then there are none (tests)

	err error // why there are no rules (Locate): everything here fails with it, nothing falls back to other rules
}

// Folders: the target folders the rules sort into.
func (s Source) Folders() (Folders, error) {
	f, _, err := s.folders()
	return f, err
}

func (s Source) folders() (Folders, []Group, error) {
	if s.err != nil {
		return nil, nil, s.err
	}
	f, g, err := readFolders(s.FS)
	if err != nil && s.Path != "" {
		err = fmt.Errorf("Regelordner %s: %w", s.Path, err)
	}
	return f, g, err
}

// Load laedt die eigenen Regeln, dann accounts/<account>/*.json und common/*.json aus dem Regelordner, bei jedem
// Aufruf frisch. Kontospezifische Regeln gelten vor den gemeinsamen (Catch-All zuerst). account "": nur, was fuer alle
// Konten gilt. A broken file is an error, never a set of rules without it. The rules of a group that is off are among them (Rule.Off);
// those that are switched off themselves are not (Rule.Disabled).
func (s Source) Load(account string) ([]*Rule, error) {
	rules, err := s.LoadAll(account)
	return Enabled(rules), err
}

// LoadAll is Load with the rules that are switched off, for whoever shows them.
func (s Source) LoadAll(account string) ([]*Rule, error) {
	folders, err := s.Folders()
	if err != nil {
		return nil, err
	}
	groups, err := s.Groups()
	if err != nil {
		return nil, err
	}
	kinds, err := s.Kinds()
	if err != nil {
		return nil, err
	}
	shared, err := s.lists()
	if err != nil {
		return nil, err
	}
	rules, err := s.AllOwn()
	if err != nil {
		return nil, err
	}
	rules = slices.DeleteFunc(rules, func(r *Rule) bool { return !r.appliesTo(account) })
	fsys := s.FS
	dirs := []string{"common"}
	if account != "" {
		if err := checkAccount(account); err != nil {
			return nil, err
		}
		dirs = []string{"accounts/" + account, "common"}
	}
	for _, dir := range dirs {
		r, err := loadDir(fsys, dir, folders, kinds, shared)
		if err != nil {
			return nil, err
		}
		assign(r, groups)
		rules = append(rules, r...)
	}
	seen := map[string]string{}
	for _, r := range rules {
		if f, ok := seen[r.ID]; ok {
			return nil, lang.Errorf("Doppelte Regel-ID \"%s\" (%s und %s)", r.ID, f, r.File)
		}
		seen[r.ID] = r.File
	}
	return rules, nil
}

// Files: Regeldateien eines Kontos in Ladereihenfolge ("accounts/<konto>/05-catchall.json", "common/..."), without the
// own rules.
func (s Source) Files(account string) ([]string, error) {
	if s.err != nil {
		return nil, s.err
	}
	var out []string
	dirs := []string{"common"}
	if account != "" {
		if err := checkAccount(account); err != nil {
			return nil, err
		}
		dirs = []string{"accounts/" + account, "common"}
	}
	for _, dir := range dirs {
		names, err := ruleFileNames(s.FS, dir)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			out = append(out, dir+"/"+n)
		}
	}
	return out, nil
}
