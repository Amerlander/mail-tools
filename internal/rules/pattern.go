package rules

import (
	"strings"
	"sync"

	"github.com/dlclark/regexp2"
)

// Pattern ist ein uebersetztes Muster: Text (Teilstring ohne Gross/Klein), Regex oder eine Liste davon (ODER).
type Pattern struct {
	Text   string
	Regex  *Regex
	List   []Pattern
	isList bool
	folded string // FoldText(Text), fuer body und bodyScore
}

func textPattern(s string) Pattern     { return Pattern{Text: s, folded: FoldText(s)} }
func listPattern(ps []Pattern) Pattern { return Pattern{List: ps, isList: true} }
func regexPattern(r *Regex) Pattern    { return Pattern{Regex: r} }

// IsList: eine Liste von Mustern (eines davon muss treffen).
func (p Pattern) IsList() bool { return p.isList }

// json wie das Muster in JSON.stringify: Text, "/source/flags" oder eine Liste.
func (p Pattern) json() any {
	switch {
	case p.isList:
		a := make([]any, len(p.List))
		for i, x := range p.List {
			a[i] = x.json()
		}
		return a
	case p.Regex != nil:
		return p.Regex.String()
	}
	return p.Text
}

// Regex ist eine Regex mit der Semantik von JavaScript (regexp2 im ECMAScript-Modus). Source und Flags wie
// RegExp.prototype.source und .flags.
type Regex struct {
	Source string // wie im Muster "/source/flags"
	Flags  string // i, m, s in dieser Reihenfolge
	re     *regexp2.Regexp
}

// compileRegex wie new RegExp(source, flags) mit den Flags i, m, s.
func compileRegex(source, flags string) (*Regex, error) {
	opts := regexp2.RegexOptions(regexp2.ECMAScript)
	canon := ""
	for _, f := range "ims" {
		if !strings.ContainsRune(flags, f) {
			continue
		}
		canon += string(f)
		switch f {
		case 'i':
			opts |= regexp2.IgnoreCase
		case 'm':
			opts |= regexp2.Multiline
		case 's':
			opts |= regexp2.Singleline
		}
	}
	key := canon + "/" + source
	if r := compiled.get(key); r != nil {
		return r, nil
	}
	re, err := regexp2.Compile(jsDollar(source, strings.ContainsRune(flags, 'm')), opts)
	if err != nil {
		return nil, err
	}
	r := &Regex{Source: source, Flags: canon, re: re}
	compiled.put(key, r)
	return r, nil
}

// The rules are read anew at every look at them, and to compile their expressions was most of the work. An expression never changes and may be
// asked by several at once, so all rules share it.
type regexes struct {
	mu    sync.RWMutex
	known map[string]*Regex
}

var compiled regexes

const regexesKept = 5000 // a set of rules has some hundred; then it begins anew

func (x *regexes) get(key string) *Regex {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.known[key]
}

func (x *regexes) put(key string, r *Regex) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.known == nil || len(x.known) >= regexesKept {
		x.known = map[string]*Regex{}
	}
	x.known[key] = r
}

// Test wie RegExp.prototype.test (ohne Flag g).
func (r *Regex) Test(text string) bool {
	ok, err := r.re.MatchString(text)
	return err == nil && ok
}

// String wie String(regex) in JavaScript: "/source/flags", die Quelle maskiert wie RegExp.prototype.source.
func (r *Regex) String() string { return "/" + escapeSource(r.Source) + "/" + r.Flags }

// jsDollar: Ohne Flag m passt $ in JavaScript nur am Textende, in regexp2 auch vor einem letzten Zeilenumbruch.
// Deshalb wird jedes $ ausserhalb von Zeichenklassen zu (?!\n)$.
func jsDollar(src string, multiline bool) string {
	if multiline || !strings.Contains(src, "$") {
		return src
	}
	var b strings.Builder
	inClass := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\\' && i+1 < len(src):
			b.WriteByte(c)
			i++
			c = src[i]
		case c == '[':
			inClass = true
		case c == ']':
			inClass = false
		case c == '$' && !inClass:
			b.WriteString(`(?!\n)$`)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// escapeSource wie EscapeRegExpSource in V8: / ausserhalb von Zeichenklassen und Zeilenenden werden maskiert.
func escapeSource(src string) string {
	if src == "" {
		return "(?:)"
	}
	var b strings.Builder
	inClass := false
	rs := []rune(src)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\':
			if i+1 < len(rs) && lineTerminator(rs[i+1]) {
				continue // das naechste Zeichen wird selbst maskiert
			}
			b.WriteRune(c)
			i++
			if i == len(rs) {
				return b.String()
			}
			c = rs[i]
		case c == '/' && !inClass:
			b.WriteByte('\\')
		case c == '[':
			inClass = true
		case c == ']':
			inClass = false
		case c == '\n':
			b.WriteString(`\n`)
			continue
		case c == '\r':
			b.WriteString(`\r`)
			continue
		case c == 0x2028:
			b.WriteString(` `)
			continue
		case c == 0x2029:
			b.WriteString(` `)
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func lineTerminator(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }
