package rules

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Conditions on letters that are not what they look like in what a mail list shows of a mail. They need no text:
//
//	"nameSpelling": "mixed"    a word of the sender's displayed name mixes scripts (a Cyrillic "а" in „Bank“)
//	"subjectSpelling": "case"  a word of the subject has a capital I for a small l, or the other way round („MitteiIung“)
//
// The values are those for domains (links.go), but words need more care: units, science, abbreviations, product names and people
// have words of this kind too. In doubt a word counts as genuine.

var wordValues = []string{spellingMixed, spellingCase}

func (cl *Clause) matchesWords(text string) bool {
	text = norm.NFC.String(strings.Map(func(r rune) rune {
		if unsichtbar(r) { // fakes put them between the letters
			return -1
		}
		return r
	}, text))
	mixed, swapped := slices.Contains(cl.Values, spellingMixed), slices.Contains(cl.Values, spellingCase)
	return slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}), func(word string) bool {
		return mixed && slices.ContainsFunc(strings.FieldsFunc(word, unicode.IsDigit), mixedWord) || swapped && swappedWord(word)
	})
}

// shownName: the displayed name of the sender, without the address. A name that is itself an address stays: it is shown.
func shownName(from string) string {
	if !strings.Contains(from, "<") {
		return reAddress.ReplaceAllString(from, " ")
	}
	var out strings.Builder
	for rest := from; ; {
		name, after, ok := strings.Cut(rest, "<")
		out.WriteString(name + " ")
		if !ok {
			return out.String()
		}
		_, rest, _ = strings.Cut(after, ">")
	}
}

// Capitals of Cyrillic and Greek that look like Latin ones, while their small letters may not
const lookLatinCapitals = "АВЕКМНОРСТУХІЈЅԚԜҺӀѴ" + "ΑΒΕΖΗΙΚΜΝΟΡΤΥΧ"

var scripts = []*unicode.RangeTable{unicode.Latin, unicode.Cyrillic, unicode.Greek, unicode.Armenian, unicode.Coptic, unicode.Cherokee}

// mixedWord: letters of another script stand among Latin ones and pass for them. Two scripts one after the other are none of that
// where one can see it („QRкод“), nor are Greek signs („kΩ“, „TNFα“).
func mixedWord(word string) bool {
	if isASCII(word) {
		return false
	}
	rs := []rune(word)
	latin, foreign, odd, changes, last := false, false, false, 0, -2
	for i, r := range rs {
		if !unicode.IsLetter(r) || unicode.Is(unicode.Common, r) || isAsian(r) || greekSign(rs, i) {
			continue
		}
		script := slices.IndexFunc(scripts, func(t *unicode.RangeTable) bool { return unicode.Is(t, r) })
		if last != -2 && script != last {
			changes++
		}
		last = script
		if script == 0 {
			latin = true
			continue
		}
		foreign = true
		odd = odd || !strings.ContainsRune(lookLatin+lookLatinCapitals, r)
	}
	return latin && foreign && (changes > 1 || !odd)
}

// greekSign: a Greek letter that stands for itself: a capital that looks like no Latin one („ΔT“), or a small one that is not amid
// small Latin letters („5 μm“, „NFκB“).
func greekSign(rs []rune, i int) bool {
	r := rs[i]
	switch {
	case !unicode.Is(unicode.Greek, r):
		return false
	case unicode.IsUpper(r):
		return !strings.ContainsRune(lookLatinCapitals, r)
	case i == 0 || i == len(rs)-1:
		return true
	}
	small := func(r rune) bool { return unicode.Is(unicode.Latin, r) && unicode.IsLower(r) }
	return !small(rs[i-1]) && !small(rs[i+1])
}

// swappedWord is swappedCase for words that are no domains. There an I after a small letter often begins a word („parseInt“,
// „LehrerInnen“, „SmartIoT“), so it counts only where hardly any word would begin like that.
func swappedWord(word string) bool {
	rs := []rune(word)
	capitals := 0
	for _, r := range rs {
		if unicode.IsDigit(r) { // a number or a token
			return false
		}
		if unicode.IsUpper(r) && r != 'I' {
			capitals++
		}
	}
	if smallAmongCapitals(rs) {
		return !strings.HasSuffix(word, "Bl") && !strings.HasSuffix(word, "Cl") // „BGBl“ (a gazette), „HCl“
	}
	if capitals > 2 { // tokens and names like „YoTiRvIa“
		return false
	}
	for i := 1; i < len(rs); i++ {
		if rs[i] != 'I' || !unicode.IsLower(rs[i-1]) {
			continue
		}
		before, after := string(rs[:i]), rs[i+1:]
		switch {
		case len(after) == 0:
			return len(rs) > 3 && strings.ContainsRune("aeiouyäöü", unicode.ToLower(rs[i-1])) // „PayPaI“; „MarcI“ has an initial
		case after[0] == 'I': // „WaIIet“, not „TeilII“ or „KlasseIIb“
			if len(after) > 2 && unicode.IsLower(after[1]) && unicode.IsLower(after[2]) {
				return true
			}
		case !strings.ContainsRune("aeiouyäöük", after[0]): // k: „VoIksbank“
		case strings.HasPrefix(string(after), "oT"):
		case slices.Contains([]string{"Mc", "Mac"}, before):
		case slices.Contains([]string{"De", "Di", "Da", "La", "Van"}, before) && strings.ContainsRune("aou", after[0]): // „DeIuliis“, „DiIorio“
		default:
			return true
		}
	}
	return false
}
