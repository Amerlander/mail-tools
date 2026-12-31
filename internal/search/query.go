package search

import (
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Suchanfrage aus Nutzereingabe: sicher zu FTS5 uebersetzen (nie rohe FTS-Syntax), Hervorhebung als Segmente.
// Wie packages/search/src/query.js.

const (
	QMax     = 500 // Q_MAX
	TermsMax = 32  // TERMS_MAX
)

// Term ist ein Begriff der Anfrage: gefaltete Woerter, Phrase (auch offen beim Tippen), ausgeschlossen (-wort),
// mit echtem Umlaut in der Eingabe.
type Term struct {
	Toks   []string `json:"toks"`
	Phrase bool     `json:"phrase"`
	Open   bool     `json:"open"`
	Neg    bool     `json:"neg"`
	Umlaut bool     `json:"umlaut"`
}

// Parsed wie das Ergebnis von parseQuery
type Parsed struct {
	Terms []Term `json:"terms"`
}

// jsSpaceClass ist \s in JavaScript
const jsSpaceClass = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var reQueryPart = regexp.MustCompile(`(-?)"([^"]*)("?)|([^` + jsSpaceClass + `]+)`)

// ParseQuery: Eingabe zerlegen. Woerter (Praefixsuche), "Phrase" (auch noch offen), -wort (ausschliessen).
// Alles andere (Sonderzeichen, OR, NEAR, *, :, Klammern) wird zu gewoehnlichen Woertern oder entfaellt.
func ParseQuery(q string) Parsed {
	s := cutUTF16(q, QMax)
	terms := []Term{}
	for _, m := range reQueryPart.FindAllStringSubmatchIndex(s, -1) {
		if len(terms) >= TermsMax {
			break
		}
		if m[4] >= 0 { // "Phrase"
			toks := Words(Fold(s[m[4]:m[5]]))
			if len(toks) == 0 {
				continue
			}
			terms = append(terms, Term{Toks: toks, Phrase: true, Open: m[6] == m[7], Neg: m[2] < m[3]})
			continue
		}
		raw := s[m[8]:m[9]]
		neg := false
		if jsLen(raw) > 1 && strings.HasPrefix(raw, "-") {
			neg, raw = true, raw[1:]
		}
		orig := Words(raw)
		switch {
		case len(orig) == 0:
		case len(orig) == 1:
			toks := Words(Fold(orig[0]))
			if len(toks) == 1 {
				terms = append(terms, Term{Toks: toks, Open: true, Neg: neg, Umlaut: HasUmlaut(orig[0])})
			} else if len(toks) > 1 {
				terms = append(terms, Term{Toks: toks, Phrase: true, Open: true, Neg: neg})
			}
		default: // "e-mail", "foo.bar": zusammenhaengend als Phrase
			terms = append(terms, Term{Toks: Words(Fold(strings.Join(orig, " "))), Phrase: true, Open: true, Neg: neg})
		}
	}
	return Parsed{terms}
}

// Token enthalten nur Buchstaben/Ziffern, also nie ein Anfuehrungszeichen
func quote(t string) string { return `"` + t + `"` }

func termExpr(t Term) string {
	if t.Phrase {
		e := quote(strings.Join(t.Toks, " "))
		if t.Open && jsLen(t.Toks[len(t.Toks)-1]) > 1 {
			e += "*"
		}
		return e
	}
	tok := t.Toks[0]
	basis := quote(tok)
	if jsLen(tok) > 1 { // Ein-Zeichen-Praefixe waeren teuer und nutzlos
		basis += "*"
	}
	if t.Umlaut {
		if c := Collapse(tok); c != tok {
			alt := quote(c)
			if jsLen(c) > 1 {
				alt += "*"
			}
			return "(" + basis + " OR " + alt + ")"
		}
	}
	return basis
}

// BuildMatch: FTS5-MATCH-Ausdruck oder "" (keine verwertbaren Woerter = leere Suche).
func BuildMatch(p Parsed) string {
	var pos, neg []string
	for _, t := range p.Terms {
		if t.Neg {
			t.Umlaut = false
			neg = append(neg, termExpr(t))
		} else {
			pos = append(pos, termExpr(t))
		}
	}
	if len(pos) == 0 {
		return ""
	}
	expr := strings.Join(pos, " AND ") // explizit: FTS5 kennt kein implizites UND vor Klammern
	if len(neg) > 0 {
		expr = "(" + expr + ") NOT (" + strings.Join(neg, " OR ") + ")"
	}
	return expr
}

// oneOf is one of the searches of parseAny.
type oneOf struct {
	Parsed
	similar bool // long enough to look for similar words as well
}

// parseAny parses several searches, of which a mail has to fit one: each that has words to find, all their terms together (for the
// highlighting) and the FTS5 expression. One search alone gives what ParseQuery and BuildMatch give.
func parseAny(queries []string) (each []oneOf, all Parsed, match string) {
	var exprs []string
	for _, q := range queries {
		p := ParseQuery(q)
		if m := BuildMatch(p); m != "" {
			each, exprs = append(each, oneOf{p, jsLen(jsTrim(q)) >= 3}), append(exprs, m)
			all.Terms = append(all.Terms, p.Terms...)
		}
	}
	if len(exprs) == 1 {
		return each, all, exprs[0]
	}
	for i, m := range exprs {
		exprs[i] = "(" + m + ")"
	}
	return each, all, strings.Join(exprs, " OR ")
}

// Matcher prueft ein Wort des Originaltexts (Hervorhebung); nil = keine Hervorhebung.
type Matcher func(word string) bool

// firstUnit wie s[0] in JavaScript (erste UTF-16-Einheit)
func firstUnit(s string) (uint16, bool) {
	r, _ := utf8.DecodeRuneInString(s)
	if s == "" {
		return 0, false
	}
	if r >= 0x10000 {
		hi, _ := utf16.EncodeRune(r)
		return uint16(hi), true
	}
	return uint16(r), true
}

// firstFolded wie fold(word[0])[0]: ein Ersatzzeichen allein bleibt beim Falten, wie es ist.
func firstFolded(word string) (uint16, bool) {
	r, _ := utf8.DecodeRuneInString(word)
	if word == "" {
		return 0, false
	}
	if r >= 0x10000 {
		return firstUnit(word)
	}
	return firstUnit(Fold(string(r)))
}

// MakeMatcher: Wort-Matcher fuer die Hervorhebung, passend zur FTS-Anfrage (gleiche Faltung, Praefix, einfache Form).
func MakeMatcher(p Parsed) Matcher {
	type variant struct {
		q      string
		prefix bool
	}
	var vars []variant
	for _, t := range p.Terms {
		if t.Neg {
			continue
		}
		for i, tok := range t.Toks {
			prefix := (!t.Phrase || (t.Open && i == len(t.Toks)-1)) && jsLen(tok) > 1
			vars = append(vars, variant{tok, prefix})
			if t.Umlaut {
				vars = append(vars, variant{Collapse(tok), prefix})
			}
		}
	}
	if len(vars) == 0 {
		return nil
	}
	first := map[uint16]bool{}
	for _, v := range vars {
		if u, ok := firstUnit(v.q); ok {
			first[u] = true
		}
	}
	cache := map[string]bool{}
	return func(word string) bool {
		c0, ok := firstFolded(word)
		if !ok || !first[c0] {
			return false
		}
		if r, ok := cache[word]; ok {
			return r
		}
		f := Fold(word)
		c := Collapse(f)
		r := false
		for _, v := range vars {
			if v.prefix && (strings.HasPrefix(f, v.q) || strings.HasPrefix(c, v.q)) || !v.prefix && (f == v.q || c == v.q) {
				r = true
				break
			}
		}
		if len(cache) < 5000 {
			cache[word] = r
		}
		return r
	}
}

// Segment ist ein Stueck Text, Hit = hervorgehoben. Nie HTML.
type Segment struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit"`
}

// Segments: Text in Segmente zerlegen (segments).
func Segments(text string, m Matcher) []Segment {
	out := []Segment{}
	if m == nil || text == "" {
		if text != "" {
			out = append(out, Segment{text, false})
		}
		return out
	}
	last := 0
	for _, loc := range wordRE.FindAllStringIndex(text, -1) {
		if !m(text[loc[0]:loc[1]]) {
			continue
		}
		if loc[0] > last {
			out = append(out, Segment{text[last:loc[0]], false})
		}
		out = append(out, Segment{text[loc[0]:loc[1]], true})
		last = loc[1]
	}
	if last < len(text) {
		out = append(out, Segment{text[last:], false})
	}
	return out
}

// Snippet: Ausschnitt um die besten Treffer im Text, als Segmente (snippet mit max 200, lead 50; Positionen in
// UTF-16-Einheiten wie in JavaScript).
func Snippet(text string, m Matcher) []Segment {
	const max, lead = 200, 50
	if text == "" {
		return []Segment{}
	}
	u := utf16.Encode([]rune(text))
	// Byte-Position -> UTF-16-Position
	pos16 := func() func(int) int {
		idx := make([]int, len(text)+1)
		n := 0
		for i, r := range text {
			idx[i] = n
			n += runeLen16(r)
		}
		idx[len(text)] = n
		return func(b int) int { return idx[b] }
	}()
	start := 0
	if m != nil {
		type hit struct {
			i int
			w string
		}
		var hits []hit
		for _, loc := range wordRE.FindAllStringIndex(text, -1) {
			w := text[loc[0]:loc[1]]
			if m(w) {
				hits = append(hits, hit{pos16(loc[0]), Fold(w)})
				if len(hits) >= 200 {
					break
				}
			}
		}
		if len(hits) > 0 {
			// Fenster mit den meisten verschiedenen Treffern, bei Gleichstand das frueheste
			best, bestScore := 0, -1
			for a := range hits {
				set := map[string]bool{}
				for b := a; b < len(hits) && hits[b].i-hits[a].i < max-lead; b++ {
					set[hits[b].w] = true
				}
				if len(set) > bestScore {
					bestScore, best = len(set), a
				}
			}
			start = hits[best].i - lead
			if start < 0 {
				start = 0
			}
			if start > 0 {
				if sp := indexOf16(u, ' ', start); sp >= 0 && sp < hits[best].i {
					start = sp + 1
				}
			}
		}
	}
	end := start + max
	if end > len(u) {
		end = len(u)
	}
	if end < len(u) {
		if sp := lastIndexOf16(u, ' ', end); sp > start+max/2 {
			end = sp
		}
	}
	segs := Segments(string(utf16.Decode(u[start:end])), m)
	if start > 0 {
		segs = append([]Segment{{"… ", false}}, segs...)
	}
	if end < len(u) {
		segs = append(segs, Segment{" …", false})
	}
	return segs
}

func indexOf16(u []uint16, c uint16, from int) int {
	for i := from; i < len(u); i++ {
		if u[i] == c {
			return i
		}
	}
	return -1
}

// lastIndexOf16 wie s.lastIndexOf(c, from)
func lastIndexOf16(u []uint16, c uint16, from int) int {
	if from >= len(u) {
		from = len(u) - 1
	}
	for i := from; i >= 0; i-- {
		if u[i] == c {
			return i
		}
	}
	return -1
}
