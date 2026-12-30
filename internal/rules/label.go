package rules

import (
	"strings"

	"mail-tools/internal/lang"
)

// A rule in a few words, where a sentence is too long and the ID says nothing to the reader: „Absender „rewe“ und Betreff „ebon“ oder
// „kassenzettel““. For the history, the dialogs and beside a mail in a list. It names the texts a rule looks for and leaves out
// exceptions and signs, so it is a name, not the condition.

const labelMax = 100 // characters

// Label names the rule in words. One without a text to look for is called by its sentence.
func (r *Rule) Label() string {
	if r.AllMails() && r.onlyInbox() {
		return lang.T("alle Mails im Posteingang")
	} else if r.AllMails() && r.Sources != nil {
		return lang.T("alle Mails in %s", r.places())
	}
	var t string
	for _, l := range []label{{conds: 2, values: 2}, {conds: 2, values: 1}, {conds: 1, values: 2}} { // the fullest one that is short enough
		if t, _ = l.cond(r.When); t == "" {
			t = l.sentence(r)
		} else if r.elsewhere() {
			t = lang.T("in %s: ", r.places()) + t
		}
		if l.cut {
			t += " …"
		}
		if len([]rune(t)) <= labelMax {
			return t
		}
	}
	t = string([]rune(t)[:labelMax])
	if i := strings.LastIndex(t, " "); i > 0 {
		t = t[:i]
	}
	return strings.TrimRight(t, " ,;(…") + " …"
}

type label struct {
	conds, values int  // so many at most
	cut           bool // conditions with a text were left out
}

// cond: or says that the text is several of which one is enough.
func (l *label) cond(c *Cond) (t string, or bool) {
	if len(c.Clauses) == 1 {
		return l.clause(&c.Clauses[0])
	}
	return l.join(len(c.Clauses), false, func(i int) (string, bool) { return l.clause(&c.Clauses[i]) })
}

func (l *label) join(n int, any bool, part func(int) (string, bool)) (t string, or bool) {
	var parts []string
	var ors []bool
	for i := range n {
		if t, or := part(i); t != "" {
			parts, ors = append(parts, t), append(ors, or)
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	if len(parts) > l.conds {
		parts, l.cut = parts[:l.conds], true
	}
	if len(parts) == 1 {
		return parts[0], ors[0]
	}
	if any {
		return strings.Join(parts, lang.T(" oder ")), true
	}
	for i := range parts {
		if ors[i] {
			parts[i] = "(" + parts[i] + ")"
		}
	}
	return strings.Join(parts, lang.T(" und ")), false
}

// clause: empty for what a name can do without: exceptions, and signs of the sender and the links.
func (l *label) clause(cl *Clause) (t string, or bool) {
	switch cl.Key {
	case "from":
		return l.texts(lang.Word("Absender %s"), cl.Pattern), false
	case "to":
		return l.texts(lang.Word("Empfänger %s"), cl.Pattern), false
	case "subject":
		return l.texts(lang.Word("Betreff %s"), cl.Pattern), false
	case "body":
		return l.texts(lang.Word("Text %s"), cl.Pattern), false
	case "bodyScore":
		return l.texts(lang.Word("Text %s"), listPattern(cl.Score.Patterns)), false
	case "listId":
		return l.texts(lang.Word("Verteiler %s"), cl.Pattern), false
	case "header":
		return l.join(len(cl.Headers), false, func(i int) (string, bool) {
			h := cl.Headers[i]
			there := h.Pattern.Regex != nil && h.Pattern.Regex.Source == "."
			switch name := lc(h.Name); {
			case name == "list-unsubscribe" && there:
				return lang.T("Mail mit Abmeldelink"), false
			case name == "list-unsubscribe":
				return l.texts(lang.Word("Abmeldelink %s"), h.Pattern), false
			case name == "list-id" && there:
				return lang.T("Mail aus einem Verteiler"), false
			case name == "list-id":
				return l.texts(lang.Word("Verteiler %s"), h.Pattern), false
			}
			return "", false
		})
	case "since":
		return lang.T("vom %s oder neuer", dayText(cl)), false
	case "before":
		return lang.T("älter als vom %s", dayText(cl)), false
	case "youngerThan":
		return lang.T("jünger als %s", AgeText(cl.age)), false
	case "not":
		if d, ok := cl.older(); ok {
			return lang.T("älter als %s", AgeText(d)), false
		}
	case "datedAhead":
		return lang.T("in die Zukunft datiert"), false
	case "datedBack":
		return lang.T("weit zurückdatiert"), false
	case "kind":
		names := make([]string, len(cl.Kinds))
		for i, k := range cl.Kinds {
			names[i] = k.Name
		}
		return strings.Join(names, lang.T(" oder ")), false
	case "all", "any":
		return l.join(len(cl.Conds), cl.Key == "any", func(i int) (string, bool) { return l.cond(cl.Conds[i]) })
	}
	return "", false
}

func (l *label) texts(text string, p Pattern) string {
	s := &sentence{}
	s.values(p)
	if t := l.short(s.parts[0]); t != "" {
		return strings.Replace(text, "%s", t, 1)
	}
	return ""
}

// short: the first values without what the sentence says about them („am Anfang“), and how many more there are; empty if none can be
// read out.
func (l *label) short(p Part) string {
	left, right, _ := strings.Cut(lang.T("„%s“", "\x00"), "\x00")
	var out []string
	for _, v := range p.Values {
		i, j := strings.Index(v, left), strings.LastIndex(v, right)
		if i < 0 || j <= i {
			continue
		}
		if len(out) == l.values {
			break
		}
		out = append(out, left+strings.Trim(v[i+len(left):j], `" `)+right)
	}
	if len(out) == 0 {
		return ""
	}
	if rest := len(p.Values) + p.Patterns - len(out); rest > 0 {
		return strings.Join(out, ", ") + lang.T(" und %d mehr", rest)
	}
	return strings.Join(out, lang.T(" oder "))
}

func (l *label) sentence(r *Rule) string {
	var b strings.Builder
	for _, p := range r.Sentence() {
		if p.Values != nil || p.Patterns > 0 {
			if t := l.short(p); t != "" {
				b.WriteString(t)
			} else {
				b.WriteString(lang.T("ein Suchmuster"))
			}
		}
		b.WriteString(p.Text)
	}
	return b.String()
}
