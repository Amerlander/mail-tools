package mailparse

import (
	"bytes"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"
)

// Kopfzeilen wie mailsplit (Headers: Zeilen und Faltung) und libmime (decodeHeader, decodeWords, parseHeaderValue).

// headerLine: Schluessel (klein) und die rohe Zeile samt Faltung, Bytes wie im Original
type headerLine struct {
	key  string
	line []byte
}

// isBinSpace: \s auf einer binary-Zeichenkette (Bytes als U+0000..U+00FF)
func isBinSpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r') || c == 0xA0
}

func trimBin(b []byte) []byte {
	i, j := 0, len(b)
	for i < j && isBinSpace(b[i]) {
		i++
	}
	for j > i && isBinSpace(b[j-1]) {
		j--
	}
	return b[i:j]
}

// lowerBin wie toLowerCase auf einer binary-Zeichenkette (ASCII und Latin-1 A..Z, À..Þ ausser ×)
func lowerBin(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		switch {
		case c >= 'A' && c <= 'Z', c >= 0xC0 && c <= 0xDE && c != 0xD7:
			c += 0x20
		}
		out[i] = c
	}
	return string(out)
}

// parseHeaderBlock wie Headers#_parseHeaders (mailsplit 5.4.26): Zeilen trennen (\r?\n), gefaltete Zeilen
// (Leerzeichen/Tab am Anfang) an die vorige haengen, eine erste Zeile "From " (mbox) bzw. "POST " ueberspringen.
// Hat eine Zeile keinen Doppelpunkt, kommt ihr Schluessel aus der ersten Fortsetzung mit einem.
func parseHeaderBlock(block []byte) []headerLine {
	if len(block) == 0 {
		return nil
	}
	end := len(block)
	for end > 0 && (block[end-1] == '\r' || block[end-1] == '\n') {
		end--
	}
	raw := bytes.Split(block[:end], []byte("\n"))
	for i := 0; i < len(raw)-1; i++ {
		raw[i] = bytes.TrimSuffix(raw[i], []byte("\r"))
	}
	folding := func(l []byte) bool { return len(l) > 0 && (l[0] == ' ' || l[0] == '\t') }
	join := func(a, b []byte) []byte { return append(append(append([]byte(nil), a...), '\r', '\n'), b...) }
	keyOf := func(l []byte) string {
		k := bytes.IndexByte(l, ':')
		if k < 0 {
			return ""
		}
		return lowerBin(trimBin(l[:k]))
	}
	i := 1
	first := raw[0]
	for i < len(raw) && folding(raw[i]) {
		first = join(first, raw[i])
		i++
	}
	var lines []headerLine
	if !hasPrefixFold(first, "From ") && !hasPrefixFold(first, "POST ") {
		lines = append(lines, headerLine{key: keyOf(first), line: first})
	}
	keyPending := false
	for ; i < len(raw); i++ {
		cur := raw[i]
		if folding(cur) {
			e := &lines[len(lines)-1]
			if keyPending {
				if colon := bytes.IndexByte(cur, ':'); colon >= 0 {
					e.key = lowerBin(trimBin(join(e.line, cur[:colon])))
					keyPending = false
				}
			}
			e.line = join(e.line, cur)
			continue
		}
		lines = append(lines, headerLine{key: keyOf(cur), line: cur})
		keyPending = bytes.IndexByte(cur, ':') < 0
	}
	return lines
}

func hasPrefixFold(b []byte, p string) bool {
	return len(b) >= len(p) && strings.EqualFold(string(b[:len(p)]), p)
}

// unfold wie .replace(/(?:\r?\n|\r)[ \t]*/g, ' ')
func unfold(b []byte) []byte {
	if bytes.IndexAny(b, "\r\n") < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '\r' || c == '\n' {
			if c == '\r' && i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
			for i+1 < len(b) && (b[i+1] == ' ' || b[i+1] == '\t') {
				i++
			}
			out = append(out, ' ')
			continue
		}
		out = append(out, c)
	}
	return out
}

// decodeHeaderBin wie libmime.decodeHeader auf einer binary-Zeichenkette: Schluessel und Wert (Bytes)
func decodeHeaderBin(line []byte) (key string, value []byte) {
	l := trimBin(unfold(line))
	i := 0
	for i < len(l) && isBinSpace(l[i]) {
		i++
	}
	colon := bytes.IndexByte(l[i:], ':')
	if colon <= 0 {
		return "", nil
	}
	return lowerBin(trimBin(l[i : i+colon])), trimBin(l[i+colon+1:])
}

// headerValueUTF8 wie in processHeaders: Wert der Zeile, als UTF-8 gelesen
func headerValueUTF8(line []byte) (string, string) {
	key, v := decodeHeaderBin(line)
	return key, decodeUTF8(v)
}

// decodeHeaderValueStr wie Headers#_decodeHeaderValue + decodeHeader(...).value.trim() (getFirst)
func getFirstValue(lines []headerLine, key string) string {
	for _, l := range lines {
		if l.key == key {
			s := decodeUTF8(l.line)
			if strings.ContainsRune(s, 0xFFFD) {
				s = binaryString(l.line)
			}
			return jsTrim(decodeHeaderStr(s))
		}
	}
	return ""
}

func hasKey(lines []headerLine, key string) bool {
	for _, l := range lines {
		if l.key == key {
			return true
		}
	}
	return false
}

var reUnfoldStr = regexp.MustCompile(`(?:\r?\n|\r)[ \t]*`)

// decodeHeaderStr: Wert von libmime.decodeHeader fuer eine (Unicode-)Zeichenkette
func decodeHeaderStr(s string) string {
	l := jsTrim(reUnfoldStr.ReplaceAllString(s, " "))
	i := 0
	rs := []rune(l)
	for i < len(rs) && isJSSpace(rs[i]) {
		i++
	}
	rest := string(rs[i:])
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 {
		return ""
	}
	return jsTrim(rest[colon+1:])
}

// --- kodierte Woerter (RFC 2047)

// jsS ist \s in JavaScript (regexp2 kennt im ECMAScript-Modus nur ASCII-Leerraum)
var jsS = "[\t\n\v\f\r " + string([]rune{0x00a0, 0x1680, 0x2000}) + "-" +
	string([]rune{0x200a, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff}) + "]"

func mustRe2(p string) *regexp2.Regexp {
	return regexp2.MustCompile(p, regexp2.ECMAScript)
}

var (
	reJoinB      = mustRe2(`(=\?([^?]+)\?[Bb]\?[^?]*\?=)` + jsS + `*(?==\?([^?]+)\?[Bb]\?[^?]*\?=)`)
	reJoinQ      = mustRe2(`(=\?([^?]+)\?[Qq]\?[^?]*\?=)` + jsS + `*(?==\?([^?]+)\?[Qq]\?[^?]*\?=)`)
	reJoinMarker = mustRe2(`(\?=)?__\x00JOIN\x00__(=\?([^?]+)\?[QqBb]\?)?`)
	reWordSpace  = mustRe2(`(=\?[^?]+\?[QqBb]\?[^?]*\?=)` + jsS + `+(?==\?[^?]+\?[QqBb]\?[^?]*\?=)`)
	reWord       = mustRe2(`=\?([\w_\-*]+)\?([QqBb])\?([^?]*)\?=`)
	reQSpaceHex  = mustRe2(`=` + jsS + `+([0-9a-fA-F])`)
	reQUnderWS   = mustRe2(`[_` + jsS[1:len(jsS)-1] + `]`)
)

func replaceFunc(re *regexp2.Regexp, s string, fn func(m *regexp2.Match) string) string {
	out, err := re.ReplaceFunc(s, func(m regexp2.Match) string { return fn(&m) }, -1, -1)
	if err != nil {
		return s
	}
	return out
}

func group(m *regexp2.Match, i int) string {
	g := m.GroupByNumber(i)
	if g == nil || len(g.Captures) == 0 {
		return ""
	}
	return g.String()
}

// decodeWords wie libmime.decodeWords
func decodeWords(s string) string {
	if !strings.Contains(s, "=?") {
		return s
	}
	join := func(m *regexp2.Match) string {
		if normalizeCharset(group(m, 2)) == normalizeCharset(group(m, 3)) {
			return group(m, 1) + "__\x00JOIN\x00__"
		}
		return m.String()
	}
	s = replaceFunc(reJoinB, s, join)
	s = replaceFunc(reJoinQ, s, join)
	s = replaceFunc(reJoinMarker, s, func(*regexp2.Match) string { return "" })
	s = replaceFunc(reWordSpace, s, func(m *regexp2.Match) string { return group(m, 1) })
	return replaceFunc(reWord, s, func(m *regexp2.Match) string {
		return decodeWord(group(m, 1), group(m, 2), group(m, 3))
	})
}

func getHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// decodeWord wie libmime.decodeWord
func decodeWord(charset, enc, text string) string {
	if i := strings.IndexByte(charset, '*'); i >= 0 {
		charset = charset[:i]
	}
	charset = normalizeCharset(charset)
	var buf []byte
	switch strings.ToUpper(enc) {
	case "Q":
		text = replaceFunc(reQSpaceHex, text, func(m *regexp2.Match) string { return "=" + group(m, 1) })
		text = replaceFunc(reQUnderWS, text, func(*regexp2.Match) string { return " " })
		b := []byte(text)
		for i := 0; i < len(b); i++ {
			c := b[i]
			if i <= len(b)-2 && c == '=' && i+2 < len(b) && getHex(b[i+1]) && getHex(b[i+2]) {
				v, _ := strconv.ParseUint(string(b[i+1:i+3]), 16, 8)
				buf = append(buf, byte(v))
				i += 2
				continue
			}
			buf = append(buf, c)
		}
	case "B":
		buf = libBase64Decode([]byte(text))
	default:
		buf = []byte(text)
	}
	return decodeCharset(buf, charset)
}

// --- strukturierte Werte (Content-Type, Content-Disposition)

type structured struct {
	value    string
	hasValue bool
	params   map[string]string
	order    []string // Reihenfolge der Schluessel wie Object.keys
}

func (s *structured) set(k, v string) {
	if _, ok := s.params[k]; !ok {
		s.order = append(s.order, k)
	}
	s.params[k] = v
}

func (s *structured) del(k string) {
	delete(s.params, k)
	for i, o := range s.order {
		if o == k {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

func isWSP(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f' || r == '\v'
}

var reContinuation = regexp.MustCompile(`\*((\d+)\*?)?$`)
var reCharsetLang = regexp.MustCompile(`(?s)^([^']*)'[^']*'(.*)$`)

// parseHeaderValue wie libmime.parseHeaderValue
func parseHeaderValue(str string) *structured {
	res := &structured{params: map[string]string{}}
	const (
		stageKey = iota
		stageValue
	)
	key, hasKey := "", false
	var value []rune
	valueEnd := 0
	stage := stageValue
	quote, escaped := false, false
	commit := func() {
		collected := string(value[:valueEnd])
		value, valueEnd = nil, 0
		switch {
		case stage == stageKey:
			if collected != "" {
				res.set(strings.ToLower(collected), "")
			}
		case !hasKey:
			res.value, res.hasValue = collected, true
		default:
			res.set(key, collected)
		}
	}
	for _, chr := range str {
		switch stage {
		case stageKey:
			switch {
			case chr == '=':
				key, hasKey = strings.ToLower(string(value[:valueEnd])), true
				value, valueEnd = nil, 0
				stage = stageValue
			case chr == ';':
				commit()
			case isWSP(chr):
				if len(value) > 0 {
					value = append(value, chr)
				}
			default:
				value = append(value, chr)
				valueEnd = len(value)
			}
		case stageValue:
			switch {
			case escaped:
				value = append(value, chr)
				valueEnd = len(value)
			case chr == '\\':
				escaped = true
				continue
			case chr == '"':
				quote = !quote
			case !quote && chr == ';':
				commit()
				stage = stageKey
			case !quote && isWSP(chr):
				if len(value) > 0 {
					value = append(value, chr)
				}
			default:
				value = append(value, chr)
				valueEnd = len(value)
			}
			escaped = false
		}
	}
	commit()

	type part struct {
		nr    float64
		value string
	}
	type cont struct {
		charset    string
		hasCharset bool
		values     []part
	}
	conts := map[string]*cont{}
	var contOrder []string
	for _, k := range append([]string(nil), res.order...) {
		m := reContinuation.FindStringSubmatchIndex(k)
		if m == nil {
			continue
		}
		actual := strings.ToLower(k[:m[0]])
		nr := 0.0
		if m[4] >= 0 {
			if v, err := strconv.ParseFloat(k[m[4]:m[5]], 64); err == nil {
				nr = v
			}
		}
		v := res.params[k]
		res.del(k)
		c := conts[actual]
		if c == nil {
			c = &cont{}
			conts[actual] = c
			contOrder = append(contOrder, actual)
		}
		suffix := k[m[0]:]
		if nr == 0 && strings.HasSuffix(suffix, "*") {
			if mm := reCharsetLang.FindStringSubmatch(v); mm != nil {
				c.charset, c.hasCharset = mm[1], true
				if c.charset == "" {
					c.charset = "utf-8"
				}
				v = mm[2]
			}
		}
		c.values = append(c.values, part{nr, v})
	}
	for _, k := range contOrder {
		c := conts[k]
		sort.SliceStable(c.values, func(i, j int) bool { return c.values[i].nr < c.values[j].nr })
		var sb strings.Builder
		for _, p := range c.values {
			sb.WriteString(p.value)
		}
		v := sb.String()
		if !c.hasCharset {
			res.set(k, decodeWords(v))
			continue
		}
		var q strings.Builder
		for _, r := range v {
			switch r {
			case ' ':
				q.WriteByte('_')
			case '=', '_', '\t', '\n', '\v', '\f', '\r':
				q.WriteString("=" + hex2(r))
			case '%':
				q.WriteByte('=')
			default:
				if isJSSpace(r) {
					q.WriteString("=" + hex2(r))
				} else {
					q.WriteRune(r)
				}
			}
		}
		res.set(k, decodeWord(c.charset, "Q", q.String()))
	}
	return res
}

// hex2 wie s.charCodeAt(0).toString(16) mit fuehrender Null bei einer Stelle
func hex2(r rune) string {
	h := strconv.FormatInt(int64(r), 16)
	if len(h) < 2 {
		h = "0" + h
	}
	return h
}

// rfc2231ParamNames wie in mailparser: Namen der Parameter in RFC-2231-Form (name*=, name*0=, name*0*=)
var reRFC2231Name = regexp.MustCompile(`^(.+?)\*(\d+\*?)?$`)

func rfc2231ParamNames(value string) map[string]bool {
	names := map[string]bool{}
	quote, escaped := false, false
	start := 0
	add := func(end int) {
		seg := value[start:end]
		eq := strings.IndexByte(seg, '=')
		if eq < 0 {
			return
		}
		if m := reRFC2231Name.FindStringSubmatch(strings.ToLower(jsTrim(seg[:eq]))); m != nil {
			names[m[1]] = true
		}
	}
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '"':
			quote = !quote
		case c == ';' && !quote:
			add(i)
			start = i + 1
		}
	}
	add(len(value))
	return names
}
