package mailparse

import (
	"strings"
	"unicode/utf8"
)

// Hilfen, um Zeichenketten so zu behandeln wie Node: Buffer#toString('utf8') mit Ersatzzeichen nach WHATWG,
// "binary"-Zeichenketten (ein Zeichen je Byte, hier als Runen 0..255 in UTF-8) und String#trim.

// decodeUTF8 wie buf.toString('utf8'): jede ungueltige Teilfolge (maximaler Teil nach WHATWG) wird zu U+FFFD.
func decodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 16)
	i := 0
	for i < len(b) {
		c := b[i]
		if c < 0x80 {
			sb.WriteByte(c)
			i++
			continue
		}
		need, lo, hi := 0, byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
			need = 2
		case c == 0xED:
			need, hi = 2, 0x9F
		case c == 0xF0:
			need, lo = 3, 0x90
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		case c == 0xF4:
			need, hi = 3, 0x8F
		default:
			sb.WriteRune(utf8.RuneError)
			i++
			continue
		}
		j := i + 1
		ok := true
		for k := 0; k < need; k++ {
			if j >= len(b) {
				ok = false
				break
			}
			cc := b[j]
			if k == 0 {
				if cc < lo || cc > hi {
					ok = false
					break
				}
			} else if cc < 0x80 || cc > 0xBF {
				ok = false
				break
			}
			j++
		}
		if ok {
			sb.Write(b[i:j])
		} else {
			sb.WriteRune(utf8.RuneError)
		}
		i = j
	}
	return sb.String()
}

// binaryString wie buf.toString('binary'): je Byte ein Zeichen (U+0000..U+00FF)
func binaryString(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) * 2)
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

// binaryBytes wie Buffer.from(s, 'binary'): je UTF-16-Einheit das untere Byte
func binaryBytes(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, byte(0xD800+(r>>10)), byte(0xDC00+(r&0x3FF)))
			continue
		}
		out = append(out, byte(r))
	}
	return out
}

// isJSSpace: \s in JavaScript, auch das, was trim() entfernt
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// jsLower wie toLowerCase fuer die Faelle, die in Kopfzeilen vorkommen (ASCII und Latin-1)
func jsLower(s string) string { return strings.ToLower(s) }

// utf16Len ist String.length
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
