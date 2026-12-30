package rules

import (
	"fmt"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"

	"mail-tools/internal/lang"
)

// Rules in words, for the interface: „Wenn der Absender „rewe“ und der Betreff „ebon“ oder „kassenzettel“ enthält“.
// Regular expressions are read out as the texts they stand for („/r[uü]cksendung/i“: „rücksendung“). That is close to
// the pattern, not the pattern itself: the interface shows the exact condition below it. One that has no such text
// („/^\[ \d+ \] \[/“) is only counted.

// Part is a piece of the sentence: words, or a list of texts of which one is enough. The interface puts the list
// together and folds long ones.
type Part struct {
	Text     string   `json:"text,omitempty"`
	Values   []string `json:"values,omitempty"`   // with their quotation marks
	Patterns int      `json:"patterns,omitempty"` // further ones that cannot be read out
}

// Sentence says when the rule applies, from „Wenn“ up to the target folder.
func (r *Rule) Sentence() []Part {
	s := &sentence{}
	s.text(lang.T("Wenn "))
	switch all := r.AllMails(); {
	case r.Sources == nil:
		s.cond(r.When, true)
		return s.parts
	case r.onlyInbox() && all:
		s.text(lang.T("die Mail im Posteingang liegt"))
		return s.parts
	case r.onlyInbox():
		s.text(lang.T("die Mail im Posteingang liegt und "))
	case all:
		s.text(lang.T("die Mail in %s liegt", r.places()))
		return s.parts
	default:
		s.text(lang.T("die Mail in %s liegt und ", r.places()))
	}
	s.cond(r.When, false)
	return s.parts
}

type sentence struct{ parts []Part }

func (s *sentence) text(t string) {
	if n := len(s.parts); n > 0 && s.parts[n-1].Values == nil && s.parts[n-1].Patterns == 0 {
		s.parts[n-1].Text += t
		return
	}
	s.parts = append(s.parts, Part{Text: t})
}

// cond: all clauses hold. top: nothing around it, so that „oder“ needs no brackets.
func (s *sentence) cond(c *Cond, top bool) {
	cs := c.Clauses
	if len(cs) == 1 && (cs[0].Key == "all" || cs[0].Key == "any") {
		s.join(cs[0], top)
		return
	}
	for i := range cs {
		if i > 0 {
			s.text(lang.T(" und "))
		}
		s.clause(&cs[i], false)
	}
}

func (s *sentence) join(cl Clause, top bool) {
	if len(cl.Conds) == 1 {
		s.cond(cl.Conds[0], top)
		return
	}
	word, brackets := lang.T(" und "), false
	if cl.Key == "any" {
		word, brackets = lang.T(" oder "), !top
	}
	if brackets {
		s.text("(")
	}
	for i, c := range cl.Conds {
		if i > 0 {
			s.text(word)
		}
		// „a und b“ inside of „oder“ reads as one with brackets only
		several := len(c.Clauses) > 1 || len(c.Clauses) == 1 && c.Clauses[0].Key == "all" && len(c.Clauses[0].Conds) > 1
		if cl.Key == "any" && several {
			s.text("(")
			s.cond(c, false)
			s.text(")")
		} else {
			s.cond(c, false)
		}
	}
	if brackets {
		s.text(")")
	}
}

var fieldNames = map[string]string{"from": "der Absender", "to": "der Empfänger", "subject": "der Betreff", "body": "der Text"}

func (s *sentence) clause(cl *Clause, not bool) {
	if a := exactAddress(cl.Pattern); cl.Key == "from" && a != "" {
		s.around(either(not, "der Absender genau %s ist", "der Absender nicht genau %s ist"), textPattern(a))
		return
	}
	if d := domainOf(cl.Pattern); cl.Key == "from" && d != "" {
		s.around(either(not, "die Domain des Absenders %s ist", "die Domain des Absenders nicht %s ist"), textPattern(d))
		return
	}
	switch cl.Key {
	case "from", "to", "subject", "body":
		s.contains(lang.Word(fieldNames[cl.Key]), cl.Pattern, not)
	case "listId":
		s.header("list-id", cl.Pattern, not)
	case "header":
		if not && len(cl.Headers) > 1 {
			s.text(lang.T("nicht zugleich ("))
		}
		for i, h := range cl.Headers {
			if i > 0 {
				s.text(lang.T(" und "))
			}
			s.header(lc(h.Name), h.Pattern, not && len(cl.Headers) == 1)
		}
		if not && len(cl.Headers) > 1 {
			s.text(")")
		}
	case "since":
		s.text(fmt.Sprintf(either(not, "die Mail vom %s oder neuer ist", "die Mail nicht vom %s oder neuer ist"), dayText(cl)))
	case "before":
		s.text(fmt.Sprintf(either(not, "die Mail älter als vom %s ist", "die Mail nicht älter als vom %s ist"), dayText(cl)))
	case "youngerThan":
		s.text(fmt.Sprintf(either(not, "die Mail jünger als %s ist", "die Mail älter als %s ist"), AgeText(cl.age)))
	case "datedAhead":
		s.text(fmt.Sprintf(either(not, "die Mail mehr als %s nach ihrer Zustellung datiert ist", "die Mail nicht mehr als %s nach ihrer Zustellung datiert ist"), AgeText(cl.age)))
	case "datedBack":
		s.text(fmt.Sprintf(either(not, "die Mail mehr als %s vor ihrer Zustellung datiert ist", "die Mail nicht mehr als %s vor ihrer Zustellung datiert ist"), AgeText(cl.age)))
	case "read":
		s.text(either(cl.Yes == not, "du die Mail gelesen hast", "du die Mail noch nicht gelesen hast"))
	case "bodyScore":
		if cl.Score.Min == 1 {
			s.contains(lang.Word(fieldNames["body"]), listPattern(cl.Score.Patterns), not)
			return
		}
		s.text(fmt.Sprintf(either(not, "der Text mindestens %d dieser Merkmale enthält: ", "der Text nicht mindestens %d dieser Merkmale enthält: "), cl.Score.Min))
		s.values(listPattern(cl.Score.Patterns))
	case "origin":
		if notConfirmed(cl.Values) && !not { // as the dialog for own rules offers it
			s.text(lang.T("der Absender nicht bestätigt ist"))
			return
		}
		if not && len(cl.Values) == 1 && cl.Values[0] == OriginFailed {
			s.text(lang.T("die Prüfung des Absenders nicht fehlgeschlagen ist"))
			return
		}
		s.oneOf(originTexts, cl.Values, not)
	case "replyTo":
		s.oneOf(replyTexts, cl.Values, not)
	case "links":
		s.oneOf(linkTexts, cl.Values, not)
	case "disguisedLink":
		s.oneOf(disguiseTexts, cl.Values, not)
	case "linkSpelling", "senderSpelling", "nameSpelling", "subjectSpelling":
		what := map[string]string{"linkSpelling": "die Domain eines Links", "senderSpelling": "die Domain des Absenders",
			"nameSpelling": "der Name des Absenders", "subjectSpelling": "der Betreff"}[cl.Key]
		texts := map[string]string{}
		for v, t := range spellingTexts {
			texts[v] = lang.Word(what) + " " + lang.Word(t)
		}
		s.oneOf(texts, cl.Values, not)
	case "senderInText":
		s.text(either(cl.Yes == not, "der Text die Domain des Absenders nennt", "der Text die Domain des Absenders nirgends nennt"))
	case "kind":
		names := make([]string, len(cl.Kinds))
		for i, k := range cl.Kinds {
			names[i] = k.Name
		}
		switch {
		case !not:
			s.text(lang.T("die Mail %s ist", strings.Join(names, lang.T(" oder "))))
		case len(names) == 1 && strings.HasPrefix(names[0], "ein"):
			s.text(lang.T("die Mail k%s ist", names[0]))
		case len(names) == 1:
			s.text(lang.T("die Mail nicht %s ist", names[0]))
		default:
			s.text(lang.T("die Mail weder %s ist", strings.Join(names, lang.T(" noch "))))
		}
	case "atLeast":
		if not {
			s.text(lang.T("nicht gilt: "))
		}
		s.text(lang.T("mindestens %d davon gelten: (", cl.Min))
		for i, c := range cl.Conds {
			if i > 0 {
				s.text("; ")
			}
			s.cond(c, false)
		}
		s.text(")")
	case "all", "any":
		if not {
			s.text(lang.T("nicht gilt: "))
		}
		s.join(*cl, false)
	case "not":
		if c := cl.Not.Clauses; len(c) == 1 && !not {
			s.clause(&c[0], true)
			return
		}
		s.text(lang.T("nicht gilt: ("))
		s.cond(cl.Not, false)
		s.text(")")
	}
}

var originTexts = map[string]string{
	OriginConfirmed:   "der Absender bestätigt ist",
	OriginUnconfirmed: "die Domain des Absenders nicht bestätigt ist",
	OriginUnsigned:    "die Mail keine gültige Unterschrift trägt",
	OriginForeign:     "die Mail nur von einer fremden Domain unterschrieben ist",
	OriginFailed:      "die Prüfung des Absenders fehlgeschlagen ist",
	OriginUnchecked:   "der Absender nicht geprüft wurde",
}

var replyTexts = map[string]string{
	replyNone:     "keine eigene Antwortadresse angegeben ist",
	replySame:     "Antworten an die Domain des Absenders gehen",
	replyOther:    "Antworten an eine fremde Domain gehen",
	replyFreemail: "Antworten an eine fremde Adresse bei einem Freemail-Anbieter gehen",
}

var linkTexts = map[string]string{
	linksNone:  "die Mail keinen Link ins Web enthält",
	linksSame:  "ein Link zur Domain des Absenders führt",
	linksOther: "alle Links zu fremden Domains führen",
}

var disguiseTexts = map[string]string{
	disguiseNone:       "alle Links dorthin führen, wohin es dransteht",
	disguiseFromSender: "ein Link die Adresse des Absenders zeigt, aber woandershin führt",
	disguiseToSender:   "ein Link eine fremde Adresse zeigt, aber zum Absender führt",
	disguiseOther:      "ein Link eine fremde Adresse zeigt, aber zu einer dritten führt",
}

var spellingTexts = map[string]string{ // after „die Domain …“, „der Betreff“
	spellingMixed:   "täuschend ähnliche Zeichen enthält",
	spellingCase:    "ein großes I statt eines kleinen L enthält (oder umgekehrt)",
	spellingForeign: "Buchstaben einer anderen Schrift enthält",
}

func (s *sentence) oneOf(texts map[string]string, values []string, not bool) {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = lang.Word(texts[v])
	}
	t := strings.Join(out, lang.T(" oder "))
	switch {
	case not:
		t = lang.T("nicht gilt: (") + t + ")"
	case len(out) > 1:
		t = "(" + t + ")"
	}
	s.text(t)
}

func dayText(cl *Clause) string { return lang.Day(cl.at) }

func (s *sentence) contains(what string, p Pattern, not bool) {
	s.around(fmt.Sprintf(either(not, "%s %%s enthält", "%s nicht %%s enthält"), what), p)
}

// around puts a pattern into a sentence, which stands before it and behind it as the language wants it.
func (s *sentence) around(text string, p Pattern) {
	before, after, _ := strings.Cut(text, "%s")
	s.text(before)
	s.values(p)
	s.text(after)
}

// either says one of two texts: without „nicht“ or with it.
func either(not bool, yes, no string) string {
	if not {
		return lang.Word(no)
	}
	return lang.Word(yes)
}

func (s *sentence) header(name string, p Pattern, not bool) {
	if p.Regex != nil && p.Regex.Source == "." { // the header is there
		texts := map[string][2]string{
			"list-unsubscribe": {"die Mail einen Abmeldelink hat", "die Mail keinen Abmeldelink hat"},
			"list-id":          {"die Mail aus einem Verteiler kommt", "die Mail nicht aus einem Verteiler kommt"},
		}
		t, ok := texts[name]
		if !ok {
			t = [2]string{lang.T("die Mail die Kopfzeile %s hat", name), lang.T("die Mail die Kopfzeile %s nicht hat", name)}
		}
		s.text(either(not, t[0], t[1]))
		return
	}
	what, ok := map[string]string{"list-unsubscribe": "der Abmeldelink", "list-id": "die Kennung des Verteilers",
		"x-spamd-result": "die Spam-Bewertung des Mailservers"}[name]
	if what = lang.Word(what); !ok {
		what = lang.T("die Kopfzeile %s", name)
	}
	s.contains(what, p, not)
}

func (s *sentence) values(p Pattern) {
	part := Part{}
	var add func(p Pattern)
	add = func(p Pattern) {
		switch {
		case p.isList:
			for _, x := range p.List {
				add(x)
			}
		case p.Regex != nil:
			texts := p.Regex.readOut()
			if texts == nil {
				part.Patterns++
			}
			for _, t := range texts {
				if !slices.Contains(part.Values, t) {
					part.Values = append(part.Values, t)
				}
			}
		default:
			if t := lang.T("„%s“", p.Text); !slices.Contains(part.Values, t) {
				part.Values = append(part.Values, t)
			}
		}
	}
	add(p)
	s.parts = append(s.parts, part)
}

// --- Regular expressions as texts

const (
	readOutMax = 8 // texts of one expression
	gap        = '…'
	atStart    = '\x01'
	atEnd      = '\x02'
)

// readOut: the texts the expression looks for, with quotation marks; nil if they cannot be told.
func (r *Regex) readOut() []string {
	re, err := syntax.Parse(r.Source, syntax.Perl) // knows no look-ahead, which has no simple text either
	if err != nil {
		return nil
	}
	texts, ok := expand(re)
	if !ok {
		return nil
	}
	var out []string
	for _, t := range texts {
		start, end := strings.HasPrefix(t, string(atStart)), strings.HasSuffix(t, string(atEnd))
		t = strings.Map(func(c rune) rune {
			if c == atStart || c == atEnd {
				return -1
			}
			return c
		}, t)
		t = strings.Join(strings.Fields(t), " ")
		for strings.Contains(t, "……") {
			t = strings.ReplaceAll(t, "……", "…")
		}
		if strings.HasPrefix(t, "…") {
			start = false
		}
		if strings.HasSuffix(t, "…") || strings.HasSuffix(t, ">") {
			end = false
		}
		t = strings.Trim(t, " …<>")
		letters := 0
		for _, c := range t {
			if unicode.IsLetter(c) {
				letters++
			}
		}
		if letters < 2 {
			return nil
		}
		switch q := lang.T("„%s“", t); {
		case start && end:
			out = append(out, lang.T("genau %s", q))
		case start:
			out = append(out, lang.T("%s am Anfang", q))
		case end:
			out = append(out, lang.T("%s am Ende", q))
		default:
			out = append(out, q)
		}
	}
	return out
}

func expand(re *syntax.Regexp) ([]string, bool) {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return []string{""}, true
	case syntax.OpBeginLine, syntax.OpBeginText:
		return []string{string(atStart)}, true
	case syntax.OpEndLine, syntax.OpEndText:
		return []string{string(atEnd)}, true
	case syntax.OpLiteral:
		return []string{string(re.Rune)}, true
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return []string{string(gap)}, true
	case syntax.OpCharClass:
		return expandClass(re.Rune), true
	case syntax.OpCapture:
		return expand(re.Sub[0])
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		t, ok := expand(re.Sub[0])
		if !ok {
			return nil, false
		}
		one := len(t) == 1 && len([]rune(t[0])) <= 1
		switch {
		case one && re.Op == syntax.OpRepeat && re.Min == re.Max && t[0] != string(gap):
			return []string{strings.Repeat(t[0], min(re.Min, 5))}, true
		case one:
			return t, true // „log-?in“: „log-in“
		case re.Op == syntax.OpPlus:
			return t, true
		}
		return []string{""}, true // „(ist )?“: without it
	case syntax.OpAlternate:
		var out []string
		for _, sub := range re.Sub {
			t, ok := expand(sub)
			if !ok || len(out)+len(t) > readOutMax {
				return nil, false
			}
			out = append(out, t...)
		}
		return out, true
	case syntax.OpConcat:
		out := []string{""}
		for i, sub := range re.Sub {
			if i > 0 && sub.Op == syntax.OpQuest && sub.Sub[0].Op == syntax.OpLiteral && string(sub.Sub[0].Rune) == "e" && isUmlaut(re.Sub[i-1]) {
				continue // „[üu]e?“: „ü“
			}
			t, ok := expand(sub)
			if !ok || len(out)*len(t) > readOutMax {
				return nil, false
			}
			var next []string
			for _, a := range out {
				for _, b := range t {
					next = append(next, a+b)
				}
			}
			out = next
		}
		return out, true
	}
	return nil, false
}

func isUmlaut(re *syntax.Regexp) bool {
	if re.Op != syntax.OpCharClass {
		return false
	}
	t := expandClass(re.Rune)
	return len(t) == 1 && strings.ContainsAny(t[0], "äöüß")
}

// expandClass: what stands for a character class. rs: pairs of the first and last rune.
func expandClass(rs []rune) []string {
	n := 0
	var all []rune
	for i := 0; i < len(rs); i += 2 {
		n += int(rs[i+1]-rs[i]) + 1
		for c := rs[i]; c <= rs[i+1] && len(all) < 20; c++ {
			all = append(all, c)
		}
	}
	has := func(c rune) bool { return slices.Contains(all, c) }
	if n > 20 {
		return []string{string(gap)}
	}
	for _, c := range "äöüß" { // „[aä]“: both spellings of one text
		if has(c) {
			return []string{string(c)}
		}
	}
	separators := true // spaces, dashes and the like
	for _, c := range all {
		separators = separators && !unicode.IsLetter(c) && !unicode.IsDigit(c)
	}
	switch {
	case separators && has('@') && has('.'):
		return []string{""} // „[@.]github\.com“: the domain
	case separators && has('-'):
		return []string{"-"}
	case separators && has(' '):
		return []string{" "}
	case n > 3 || separators:
		return []string{string(gap)}
	}
	var out []string
	for _, c := range all {
		out = append(out, string(c))
	}
	return out
}
