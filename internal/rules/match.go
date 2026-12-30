package rules

import (
	"slices"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Message ist eine Mail fuer die Regeln (wie msg in packages/sorter/src/engine.js).
type Message struct {
	From    string            // Volltext inkl. Name und Adresse ("Name <a@b.c>")
	To      string            // To, Cc und urspruenglicher Empfaenger
	Subject string            //
	Date    time.Time         // Null: since/before treffen nie
	Headers map[string]string // Namen klein geschrieben
	Body    *string           // Reintext vom Anfang der Mail (nur im zweiten Durchgang); nil: Inhaltsregeln treffen nie
	Origin  string            // what is known about the sender (meta.go); empty: not read, then no "origin" matches
	Links   []Link            // web links of the text (links.go), read along with Body
	Arrived time.Time         // when the mail server took it in (age.go); zero: not known, then youngerThan never matches
	Ahead   time.Duration     // so long after its delivery the sender dated it (dated.go); zero: not so, or not known
	Back    time.Duration     // so long before it set out; zero likewise
	Now     time.Time         // the moment its age is meant for; zero: now
	Unread  bool              // the owner has not read it yet; false also where nobody can tell, as in the backup

	LinksCut bool // Links are only those from the beginning of the mail, there may be more: then only what they show for certain matches

	views      *bodyViews
	asked      bool // a condition wanted to know the origin, which was not read
	askedLinks bool // a condition depends on links that were not read
	anyOrigin  bool // an origin that was not read fits every condition (AsksLinks)
}

type bodyViews struct {
	raw, plain, folded string
}

func (m *Message) bodyViews() *bodyViews {
	if m.views == nil || m.views.raw != *m.Body {
		m.views = &bodyViews{raw: *m.Body, plain: BodyPlain(*m.Body), folded: FoldText(*m.Body)}
	}
	return m.views
}

// Cond ist eine Bedingung (when): alle Schluessel einer Ebene sind UND-verknuepft, in der Reihenfolge der Datei.
type Cond struct {
	Clauses []Clause
}

// Clause ist ein Schluessel einer Bedingung.
type Clause struct {
	Key     string        // from, to, subject, listId, body, header, since, before, youngerThan, datedAhead, datedBack, read, bodyScore, origin, replyTo, senderInText, links, disguisedLink, linkSpelling, senderSpelling, nameSpelling, subjectSpelling, kind, all, any, atLeast, not
	Pattern Pattern       // from, to, subject, listId, body
	Headers []HeaderMatch // header
	Date    string        // since, before ("JJJJ-MM-TT"), youngerThan, datedAhead, datedBack ("15m")
	Score   *Score        // bodyScore
	Conds   []*Cond       // all, any, atLeast
	Min     int           // atLeast
	Values  []string      // origin, replyTo, links, disguisedLink, linkSpelling, senderSpelling, nameSpelling, subjectSpelling
	Yes     bool          // senderInText, read
	Kinds   []*Kind       // kind: one of them
	Not     *Cond         // not

	at  time.Time     // since, before: Mitternacht UTC
	age time.Duration // youngerThan, datedAhead, datedBack
}

// HeaderMatch: Kopfzeile (Name wie in der Datei) und Muster.
type HeaderMatch struct {
	Name    string
	Pattern Pattern
}

// Score: mindestens Min verschiedene Eintraege von Patterns treffen im Mailtext.
type Score struct {
	Patterns []Pattern
	Min      int
}

func lc(s string) string { return jsLower(s) }

// testPattern: Text = Teilstring (ohne Gross/Klein), Regex = Test, Liste = eines davon.
func testPattern(p Pattern, text string) bool {
	switch {
	case p.isList:
		for _, x := range p.List {
			if testPattern(x, text) {
				return true
			}
		}
		return false
	case p.Regex != nil:
		return p.Regex.Test(text)
	}
	return strings.Contains(lc(text), lc(p.Text))
}

// testBody: Text-Muster gegen den gefalteten Text, Regex gegen den bereinigten Text (mit Umlauten).
func testBody(p Pattern, v *bodyViews) bool {
	switch {
	case p.isList:
		for _, x := range p.List {
			if testBody(x, v) {
				return true
			}
		}
		return false
	case p.Regex != nil:
		return p.Regex.Test(v.plain)
	}
	return p.folded != "" && strings.Contains(v.folded, p.folded)
}

// Matches wie matches in packages/sorter/src/engine.js.
func (c *Cond) Matches(m *Message) bool {
	for _, cl := range c.Clauses {
		if !cl.matches(m) {
			return false
		}
	}
	return true
}

func (cl *Clause) matches(m *Message) bool {
	switch cl.Key {
	case "from":
		return testPattern(cl.Pattern, m.From)
	case "to":
		return testPattern(cl.Pattern, m.To)
	case "subject":
		return testPattern(cl.Pattern, m.Subject)
	case "listId":
		return testPattern(cl.Pattern, m.Headers["list-id"])
	case "header":
		for _, h := range cl.Headers {
			if !testPattern(h.Pattern, m.Headers[lc(h.Name)]) {
				return false
			}
		}
		return true
	case "since":
		return !m.Date.IsZero() && !m.Date.Before(cl.at)
	case "before":
		return !m.Date.IsZero() && m.Date.Before(cl.at)
	case "youngerThan":
		return cl.matchesAge(m)
	case "datedAhead", "datedBack":
		return cl.matchesDated(m)
	case "read":
		return m.Unread != cl.Yes
	case "body":
		return m.Body != nil && testBody(cl.Pattern, m.bodyViews())
	case "bodyScore":
		if m.Body == nil {
			return false
		}
		v := m.bodyViews()
		hits := 0
		for _, p := range cl.Score.Patterns {
			if testBody(p, v) {
				if hits++; hits >= cl.Score.Min {
					break
				}
			}
		}
		return hits >= cl.Score.Min
	case "origin":
		return cl.matchesOrigin(m)
	case "replyTo":
		return cl.matchesReplyTo(m)
	case "senderInText":
		return m.Body != nil && senderInText(m) == cl.Yes
	case "links":
		return m.Body != nil && cl.matchesLinks(m)
	case "disguisedLink":
		return m.Body != nil && cl.matchesDisguise(m)
	case "linkSpelling":
		return m.Body != nil && cl.matchesLinkSpelling(m)
	case "senderSpelling":
		return cl.matchesSenderSpelling(m)
	case "nameSpelling":
		return cl.matchesWords(shownName(m.From))
	case "subjectSpelling":
		return cl.matchesWords(m.Subject)
	case "kind":
		return slices.ContainsFunc(cl.Kinds, func(k *Kind) bool { return k.When.Matches(m) })
	case "atLeast":
		return cl.atLeast(m)
	case "all":
		for _, c := range cl.Conds {
			if !c.Matches(m) {
				return false
			}
		}
		return true
	case "any":
		for _, c := range cl.Conds {
			if c.Matches(m) {
				return true
			}
		}
		return false
	case "not":
		return !cl.Not.Matches(m)
	}
	panic(lang.T("unbekannter Matcher ") + cl.Key) // kann nach compileFile nicht vorkommen
}

// usesBody: nutzt die Bedingung irgendwo body oder bodyScore?
func (c *Cond) usesBody() bool {
	for _, cl := range c.Clauses {
		switch cl.Key {
		case "body", "bodyScore", "senderInText", "links", "disguisedLink", "linkSpelling":
			return true
		case "all", "any", "atLeast":
			for _, x := range cl.Conds {
				if x.usesBody() {
					return true
				}
			}
		case "kind":
			if slices.ContainsFunc(cl.Kinds, func(k *Kind) bool { return k.When.usesBody() }) {
				return true
			}
		case "not":
			if cl.Not.usesBody() {
				return true
			}
		}
	}
	return false
}

// JSON ist die Bedingung so, wie JSON.stringify sie in Node nach dem Uebersetzen schreibt: Listen eingesetzt,
// { "text": ... } als Text, Regex als "/source/flags" (Anzeige in der Oberflaeche).
func (c *Cond) JSON() *jsonx.Object {
	o := jsonx.NewObject()
	for _, cl := range c.Clauses {
		switch cl.Key {
		case "header":
			h := jsonx.NewObject()
			for _, x := range cl.Headers {
				h.Set(x.Name, x.Pattern.json())
			}
			o.Set(cl.Key, h)
		case "since", "before", "youngerThan", "datedAhead", "datedBack":
			o.Set(cl.Key, cl.Date)
		case "bodyScore":
			ps := make([]any, len(cl.Score.Patterns))
			for i, p := range cl.Score.Patterns {
				ps[i] = p.json()
			}
			o.Set(cl.Key, jsonx.NewObject().Set("patterns", ps).Set("min", float64(cl.Score.Min)))
		case "origin", "replyTo", "links", "disguisedLink", "linkSpelling", "senderSpelling", "nameSpelling", "subjectSpelling":
			o.Set(cl.Key, oneOrList(cl.Values))
		case "senderInText", "read":
			o.Set(cl.Key, cl.Yes)
		case "kind":
			keys := make([]string, len(cl.Kinds))
			for i, k := range cl.Kinds {
				keys[i] = k.Key
			}
			o.Set(cl.Key, oneOrList(keys))
		case "all", "any", "atLeast":
			a := make([]any, len(cl.Conds))
			for i, x := range cl.Conds {
				a[i] = x.JSON()
			}
			if cl.Key == "atLeast" {
				o.Set(cl.Key, jsonx.NewObject().Set("min", float64(cl.Min)).Set("of", a))
				continue
			}
			o.Set(cl.Key, a)
		case "not":
			o.Set(cl.Key, cl.Not.JSON())
		default:
			o.Set(cl.Key, cl.Pattern.json())
		}
	}
	return o
}

// Rule ist eine uebersetzte Regel.
type Rule struct {
	ID      string
	Folder  string   // key of Folders; InboxKey in an own rule, and in any rule that Waits
	Path    []string // of that folder, nil for the inbox
	notJunk []string // Folder.NotJunk of it
	Says    Says     // what stands out about a mail it matches, for whoever reads the mail (says.go)
	Note    string   // leer: keine
	When    *Cond
	Sources []string // the folders it applies in (place.go); nil: the default folder of the account
	File    string   // "common/10-server.json"
	At      string   // the same file as its path in the rule folder: "accounts/<account>/10-server.json"
	Own     bool     // one of the owner's own rules (own.go)
	Account string   // own rules only: the one account it applies to, empty: all
	Group   string   // name of its group (groups.go), empty: none
	Off     bool     // that group is switched off: the rule matches and moves nothing, its mails stay where they are

	Disabled bool // the rule itself is switched off ("off": true): it counts as not there, so a later one may take its mails
	Suggest  bool // the rule moves nothing by itself on the mail server ("suggest": true): its mails stay in the inbox until the owner has gone through them

	placeTargets Folders // the target folders among Sources (PlaceTarget)

	usesBody bool
	hold     *Rule // own rules for read mails: what keeps their unread ones in the inbox (hold.go)
	isKeeper bool  // this is such a hold (Keeps)
}

// Enabled: the rules without those that are switched off themselves.
func Enabled(rules []*Rule) []*Rule {
	var out []*Rule
	for _, r := range rules {
		if !r.Disabled {
			out = append(out, r)
		}
	}
	return out
}

// UsesBody: Inhaltsregel (when nutzt irgendwo body oder bodyScore)?
func (r *Rule) UsesBody() bool { return r.usesBody }

// Stays: the rule moves nothing, its mails stay in the inbox. For good only with own rules, else for a time (Waits).
func (r *Rule) Stays() bool { return r.Folder == InboxKey }

// FolderName is how the interface names the target: „Spam / Phishing & Betrug“, „Posteingang“.
func (r *Rule) FolderName() string {
	if r.Stays() {
		return lang.Word(inboxName)
	}
	return Folder{Path: r.Path}.Name()
}

// FoldersOf: the target folders these rules sort into, each key once.
func FoldersOf(rules []*Rule) Folders {
	var out Folders
	for _, r := range rules {
		if _, ok := out.Get(r.Folder); !ok && !r.Stays() && !r.Off {
			out = append(out, Folder{Key: r.Folder, Path: r.Path, NotJunk: r.notJunk})
		}
	}
	return out
}

// HasContentRules: lohnt es sich, Mailtexte zu laden?
func HasContentRules(rules []*Rule) bool {
	for _, r := range rules {
		if r.usesBody {
			return true
		}
	}
	return false
}

// sourceAllowed: source is empty where the rules are those of one folder already (AtPlace).
func (r *Rule) sourceAllowed(source string) bool {
	return r.Sources == nil || source == "" || slices.ContainsFunc(r.Sources, func(s string) bool { return PlaceKey(s) == PlaceKey(source) })
}

// ClassifyFirstPass: erster Durchgang, nur Regeln OHNE Mailtext (Absender, Empfaenger, Betreff, Kopfzeilen).
func ClassifyFirstPass(rules []*Rule, m *Message, source string) *Rule {
	return inPass(rules, m, source, false, (*Rule).matches)
}

func (r *Rule) matches(m *Message) bool { return r.When.Matches(m) }

// inPass: the rule for the mail among those with (byText) or without the text.
func inPass(rules []*Rule, m *Message, source string, byText bool, matches func(*Rule, *Message) bool) *Rule {
	first := func(rules ...*Rule) *Rule {
		for _, r := range rules {
			if r.usesBody == byText && r.sourceAllowed(source) && matches(r, m) {
				return r
			}
		}
		return nil
	}
	if r := keptBy(rules, m, first); r != nil {
		return r
	}
	return first(rules...)
}

// ClassifySecondPass: zweiter Durchgang, nur Inhaltsregeln und nur mit m.Body, sonst nil.
// Gedacht fuer Mails, auf die im ersten Durchgang keine Regel zutraf (das prueft der Aufrufer).
func ClassifySecondPass(rules []*Rule, m *Message, source string) *Rule {
	return secondPass(rules, m, source, (*Rule).matches)
}

func secondPass(rules []*Rule, m *Message, source string, matches func(*Rule, *Message) bool) *Rule {
	if m.Body == nil {
		return nil
	}
	return inPass(rules, m, source, true, matches)
}

// Classify: passende Regel (Reihenfolge = Dateiname, dann Position in der Datei), in zwei Durchgaengen. Ohne
// m.Body werden Inhaltsregeln uebersprungen. An unread mail may be kept for an own rule instead (hold.go): then the result Keeps.
func Classify(rules []*Rule, m *Message, source string) *Rule {
	return classify(rules, m, source, (*Rule).matches)
}

// classify asks with matches whether a rule matches the mail.
func classify(rules []*Rule, m *Message, source string, matches func(*Rule, *Message) bool) *Rule {
	if r := inPass(rules, m, source, false, matches); r != nil {
		return r
	}
	return secondPass(rules, m, source, matches)
}

// RuleView ist eine Regel, wie GET /api/sorter/rules sie zeigt.
type RuleView struct {
	ID         string `json:"id"`
	File       string `json:"file"`
	At         string `json:"at"` // to change it (RuleEdit)
	Folder     string `json:"folder"`
	FolderPath string `json:"folderPath"`
	When       string `json:"when"` // JSON der uebersetzten Bedingung
	Content    bool   `json:"content"`

	Sentence   []Part      `json:"sentence"` // the condition in words (sentence.go)
	Note       string      `json:"note,omitempty"`
	Kinds      []KindView  `json:"kinds,omitempty"` // the kinds of mail the condition names
	Own        bool        `json:"own,omitempty"`
	Group      string      `json:"group,omitempty"`     // name of its group
	Off        bool        `json:"off,omitempty"`       // that group is switched off
	Account    string      `json:"account,omitempty"`   // own rules: the one account it applies to
	Disabled   bool        `json:"disabled,omitempty"`  // the rule itself is switched off
	Suggest    bool        `json:"suggest,omitempty"`   // it only suggests to move its mails
	In         string      `json:"in,omitempty"`        // the one folder it applies in (Rule.In)
	Conditions []Condition `json:"conditions,omitzero"` // of a rule the dialog can express, empty for all mails of a folder; without them it is edited as text
}

// KindView says what a kind of mail means.
type KindView struct {
	Name     string `json:"name"`
	Sentence []Part `json:"sentence"`
	Note     string `json:"note,omitempty"`
}

// kinds: those the condition names, each once.
func (c *Cond) kinds() (out []*Kind) {
	add := func(ks []*Kind) {
		for _, k := range ks {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	for _, cl := range c.Clauses {
		add(cl.Kinds)
		for _, x := range cl.Conds {
			add(x.kinds())
		}
		if cl.Not != nil {
			add(cl.Not.kinds())
		}
	}
	return out
}

// View: die Regeln fuer die Oberflaeche.
func View(rules []*Rule) []RuleView {
	out := []RuleView{}
	for _, r := range rules {
		when, _ := jsonx.Marshal(r.When.JSON(), "")
		v := RuleView{ID: r.ID, File: r.File, At: r.At, Folder: r.Folder, FolderPath: r.FolderName(), When: string(when), Content: r.usesBody,
			Sentence: r.Sentence(), Note: r.Note, Own: r.Own, Account: r.Account, Group: r.Group, Off: r.Off, Disabled: r.Disabled, Suggest: r.Suggest, In: r.In(), Conditions: r.Simple()}
		for _, k := range r.When.kinds() {
			v.Kinds = append(v.Kinds, KindView{k.Name, (&Rule{When: k.When}).Sentence(), k.Note})
		}
		out = append(out, v)
	}
	return out
}

// NamesSender: the rule matches the mail because of the address of its sender, whatever name stands before it. A rule that goes by the
// displayed name, the subject or the text does not name the sender, nor does one for a brand in the name of a foreign address.
func (r *Rule) NamesSender(m *Message) bool {
	i := strings.LastIndexByte(m.From, '<')
	if i < 0 {
		return false
	}
	nameless, other := *m, *m
	nameless.From, other.From = m.From[i:], "<x@x.invalid>"
	return r.When.Matches(&nameless) && !r.When.Matches(&other)
}
