package rules

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// BodyMaxChars: hoechstens so viele Zeichen (UTF-16-Einheiten wie in JavaScript) vom Anfang des Mailtexts
// werden geprueft.
const BodyMaxChars = 20_000

// Unsichtbare Zeichen, mit denen Spam Wortfilter umgeht (weiches Trennzeichen, Nullbreiten, BOM)
func unsichtbar(r rune) bool {
	return r == 0xAD || (r >= 0x200B && r <= 0x200F) || (r >= 0x2060 && r <= 0x2064) || r == 0xFEFF
}

func strich(r rune) bool { return r == '-' || (r >= 0x2010 && r <= 0x2015) || r == 0x2212 }

// jsSpace ist \s in JavaScript (Leerraum und Zeilenende), wie es auch trim() entfernt.
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// collapse ersetzt jeden Lauf von Leerraum durch ein Leerzeichen und schneidet vorne und hinten ab
// (.replace(/\s+/g, ' ').trim()).
func collapse(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if jsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// sliceUTF16 wie s.slice(0, n) in JavaScript (n zaehlt UTF-16-Einheiten). Faellt der Schnitt mitten in ein
// Ersatzzeichenpaar, bleibt in JavaScript ein einzelnes Ersatzzeichen stehen; hier entfaellt es.
func sliceUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// BodyPlain ist der Text fuer Regex-Muster: Anfang des Mailtexts (BodyMaxChars), NFC, unsichtbare Zeichen und
// Markdown-Sternchen entfernt, jeder Leerraum (auch Zeilenumbruch, geschuetztes Leerzeichen) zu genau einem
// Leerzeichen. Wie bodyPlain in packages/sorter/src/engine.js.
func BodyPlain(text string) string {
	s := norm.NFC.String(sliceUTF16(text, BodyMaxChars))
	s = strings.Map(func(r rune) rune {
		if unsichtbar(r) || r == '*' {
			return -1
		}
		return r
	}, s)
	return collapse(s)
}

var umlaute = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// FoldText ist die Faltung fuer Text-Muster (gilt fuer Text UND Muster): klein, ä->ae ö->oe ü->ue ß->ss,
// Bindestriche wie Leerzeichen. Wie foldText in packages/sorter/src/engine.js.
func FoldText(text string) string {
	s := umlaute.Replace(jsLower(BodyPlain(text)))
	s = strings.Map(func(r rune) rune {
		if strich(r) {
			return ' '
		}
		return r
	}, s)
	return collapse(s)
}

// jsLower wie String.prototype.toLowerCase: Unicode-Kleinschreibung samt der Sonderfaelle, die JavaScript
// anders macht als unicode.ToLower (İ wird i + Punkt, Sigma am Wortende wird ς).
func jsLower(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range rs {
		switch r {
		case 0x130:
			b.WriteString("i̇")
		case 0x3A3:
			if finalSigma(rs, i) {
				b.WriteRune(0x3C2)
			} else {
				b.WriteRune(0x3C3)
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// finalSigma: vor dem Sigma ein Buchstabe mit Gross/Klein, danach keiner (Fuellzeichen dazwischen zaehlen nicht).
func finalSigma(rs []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if caseIgnorable(rs[j]) {
			continue
		}
		before = cased(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if caseIgnorable(rs[j]) {
			continue
		}
		return !cased(rs[j])
	}
	return true
}

func cased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

func caseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '^', '`', 0xB7, 0x387, 0x55F, 0x5F4, 0x2018, 0x2019, 0x2024, 0x2027, 0xFE13, 0xFE52, 0xFE55, 0xFF07, 0xFF0E, 0xFF1A:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// Cut kappt einen Mailtext auf BodyMaxChars (UTF-16-Einheiten wie s.slice(0, BODY_MAX_CHARS)).
func Cut(text string) string { return sliceUTF16(text, BodyMaxChars) }

// JSLower wie String.prototype.toLowerCase (auch fuer die Suche, internal/search).
func JSLower(s string) string { return jsLower(s) }
