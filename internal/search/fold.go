package search

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"mail-tools/internal/rules"
)

// Deutsche Normalisierung fuer Index UND Suche (immer dieselbe Funktion verwenden), wie packages/search/src/fold.js:
// klein, ä->ae, ö->oe, ü->ue, ß->ss, danach NFKD und Diakritika entfernen.
// Zusaetzlich gibt es die "einfache" Form (ae/oe/ue -> a/o/u), damit "munchen" auch "München" findet.

var umlautFold = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// removeMarks: Zeichen der Klasse \p{M} entfernen (wie in fold.js)
func removeMarks(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.M, r) {
			return -1
		}
		return r
	}, s)
}

// Fold: Text fuer Index und Suche normalisieren (fold).
func Fold(s string) string {
	lower := umlautFold.Replace(rules.JSLower(s))
	if isASCII(lower) {
		return lower
	}
	return removeMarks(norm.NFKD.String(lower))
}

var collapser = [3]*strings.Replacer{strings.NewReplacer("ae", "a"), strings.NewReplacer("oe", "o"), strings.NewReplacer("ue", "u")}

// Collapse: einfache Form eines bereits gefalteten Wortes, ae/oe/ue -> a/o/u ("muenchen" -> "munchen").
func Collapse(folded string) string {
	for _, r := range collapser {
		folded = r.Replace(folded)
	}
	return folded
}

// HasUmlaut: enthaelt der (ungefaltete) Text einen echten Umlaut?
func HasUmlaut(s string) bool { return strings.ContainsAny(s, "äöüÄÖÜ") }

// wordRE: Woerter (Buchstaben/Ziffern), wie sie auch der FTS5-Tokenizer unicode61 trennt (WORD_RE).
var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// Words wie words(s)
func Words(s string) []string { return wordRE.FindAllString(s, -1) }

var reAeOeUe = regexp.MustCompile(`ae|oe|ue`)

// AltForms: zusaetzliche Suchformen fuer die Index-Spalte "alt": fuer jedes Wort mit Umlaut oder ae/oe/ue die
// einfache Form ("München"/"Muenchen" -> "munchen"), jeweils nur einmal.
func AltForms(texts ...string) string {
	seen := map[string]bool{}
	var out []string
	for _, t := range texts {
		for _, w := range Words(t) {
			if jsLen(w) < 2 {
				continue
			}
			f := Fold(w)
			if !reAeOeUe.MatchString(f) {
				continue
			}
			if c := Collapse(f); c != f && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return strings.Join(out, " ")
}

var umlautMap = map[rune]string{'ä': "ae", 'ö': "oe", 'ü': "ue", 'ß': "ss"}

// foldChar: ein Zeichen falten (wie Fold, aber zeichenweise, fuer die Rueckabbildung auf den Originaltext).
func foldChar(r rune) string {
	if r < 128 {
		if r >= 'A' && r <= 'Z' {
			r += 32
		}
		return string(r)
	}
	var b strings.Builder
	for _, c := range rules.JSLower(string(r)) {
		if u, ok := umlautMap[c]; ok {
			b.WriteString(u)
		} else {
			b.WriteString(removeMarks(norm.NFKD.String(string(c))))
		}
	}
	return b.String()
}

// FoldWithMap: Falten mit Rueckabbildung wie foldWithMap. Start[i] ist der Index (UTF-16-Einheiten wie in
// JavaScript) im Original, aus dem die UTF-16-Einheit i des gefalteten Texts stammt; mit einer Zusatzposition am
// Ende (Laenge des Originals).
func FoldWithMap(s string) (text string, start []int) {
	var b strings.Builder
	i := 0
	for _, r := range s {
		f := foldChar(r)
		for k, n := 0, jsLen(f); k < n; k++ {
			start = append(start, i)
		}
		b.WriteString(f)
		i += runeLen16(r)
	}
	return b.String(), append(start, i)
}

// --- Laengen wie in JavaScript (UTF-16-Einheiten)

func runeLen16(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// jsLen wie s.length
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		n += runeLen16(r)
	}
	return n
}
