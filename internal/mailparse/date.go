package mailparse

import (
	"math"
	"time"
	"unicode"
)

// parseJSDate wie new Date(string) in V8 (DateParser: zuerst ISO 8601 nach ES5, sonst der alte, an Safari
// angelehnte Parser). ok=false, wo JavaScript "Invalid Date" liefert. Ohne Zeitzone gilt die lokale Zeit.

const kNone = math.MaxInt32

type dateTokenKind int

const (
	dtInvalid dateTokenKind = iota
	dtUnknown
	dtNumber
	dtSymbol
	dtWhiteSpace
	dtKeyword
	dtEnd
)

type kwType int

const (
	kwInvalid kwType = iota
	kwMonth
	kwTimeZone
	kwTimeSep
	kwAmPm
)

type dateToken struct {
	kind   dateTokenKind
	value  int // Zahl, Zeichen eines Symbols, Wert eines Schluesselworts
	length int
	kw     kwType
}

func (t dateToken) isNumber() bool              { return t.kind == dtNumber }
func (t dateToken) isFixedNumber(n int) bool    { return t.kind == dtNumber && t.length == n }
func (t dateToken) isSymbol(c rune) bool        { return t.kind == dtSymbol && t.value == int(c) }
func (t dateToken) isSign() bool                { return t.kind == dtSymbol && (t.value == '+' || t.value == '-') }
func (t dateToken) sign() int                   { return 44 - t.value }
func (t dateToken) isKeywordType(k kwType) bool { return t.kind == dtKeyword && t.kw == k }
func (t dateToken) isKeywordZ() bool {
	return t.kind == dtKeyword && t.kw == kwTimeZone && t.length == 1 && t.value == 0
}
func (t dateToken) isEnd() bool        { return t.kind == dtEnd }
func (t dateToken) isWhiteSpace() bool { return t.kind == dtWhiteSpace }

var keywordTable = []struct {
	pre   [3]rune
	typ   kwType
	value int
}{
	{[3]rune{'j', 'a', 'n'}, kwMonth, 1}, {[3]rune{'f', 'e', 'b'}, kwMonth, 2}, {[3]rune{'m', 'a', 'r'}, kwMonth, 3},
	{[3]rune{'a', 'p', 'r'}, kwMonth, 4}, {[3]rune{'m', 'a', 'y'}, kwMonth, 5}, {[3]rune{'j', 'u', 'n'}, kwMonth, 6},
	{[3]rune{'j', 'u', 'l'}, kwMonth, 7}, {[3]rune{'a', 'u', 'g'}, kwMonth, 8}, {[3]rune{'s', 'e', 'p'}, kwMonth, 9},
	{[3]rune{'o', 'c', 't'}, kwMonth, 10}, {[3]rune{'n', 'o', 'v'}, kwMonth, 11}, {[3]rune{'d', 'e', 'c'}, kwMonth, 12},
	{[3]rune{'a', 'm', 0}, kwAmPm, 0}, {[3]rune{'p', 'm', 0}, kwAmPm, 12},
	{[3]rune{'u', 't', 0}, kwTimeZone, 0}, {[3]rune{'u', 't', 'c'}, kwTimeZone, 0}, {[3]rune{'z', 0, 0}, kwTimeZone, 0},
	{[3]rune{'g', 'm', 't'}, kwTimeZone, 0}, {[3]rune{'c', 'd', 't'}, kwTimeZone, -5}, {[3]rune{'c', 's', 't'}, kwTimeZone, -6},
	{[3]rune{'e', 'd', 't'}, kwTimeZone, -4}, {[3]rune{'e', 's', 't'}, kwTimeZone, -5}, {[3]rune{'m', 'd', 't'}, kwTimeZone, -6},
	{[3]rune{'m', 's', 't'}, kwTimeZone, -7}, {[3]rune{'p', 'd', 't'}, kwTimeZone, -7}, {[3]rune{'p', 's', 't'}, kwTimeZone, -8},
	{[3]rune{'t', 0, 0}, kwTimeSep, 0},
}

func lookupKeyword(pre [3]rune, length int) (kwType, int) {
	for _, e := range keywordTable {
		if e.pre == pre && (length <= 3 || e.typ == kwMonth) {
			return e.typ, e.value
		}
	}
	return kwInvalid, 0
}

// isJSWhiteSpaceOrLT wie IsWhiteSpaceOrLineTerminator in V8
func isJSWhiteSpaceOrLT(r rune) bool {
	return isJSSpace(r) || unicode.Is(unicode.Zs, r)
}

type dateScanner struct {
	in   []rune
	pos  int
	next dateToken
}

func (s *dateScanner) ch() rune {
	if s.pos < len(s.in) {
		return s.in[s.pos]
	}
	return 0
}

func (s *dateScanner) scan() dateToken {
	pre := s.pos
	if s.pos >= len(s.in) {
		return dateToken{kind: dtEnd}
	}
	c := s.ch()
	if c >= '0' && c <= '9' {
		n, i := 0, 0
		for s.ch() == '0' {
			s.pos++
		}
		for c := s.ch(); c >= '0' && c <= '9'; c = s.ch() {
			if i < 9 {
				n = n*10 + int(c-'0')
			}
			i++
			s.pos++
		}
		return dateToken{kind: dtNumber, value: n, length: s.pos - pre}
	}
	switch c {
	case ':', '-', '+', '.', ')':
		s.pos++
		return dateToken{kind: dtSymbol, value: int(c), length: 1}
	}
	if c >= 'A' && !isJSWhiteSpaceOrLT(c) {
		var p [3]rune
		n := 0
		for c := s.ch(); s.pos < len(s.in) && c >= 'A' && !isJSWhiteSpaceOrLT(c); c = s.ch() {
			if n < 3 {
				p[n] = c | 0x20
			}
			n++
			s.pos++
		}
		typ, v := lookupKeyword(p, n)
		return dateToken{kind: dtKeyword, kw: typ, value: v, length: n}
	}
	if isJSWhiteSpaceOrLT(c) {
		for s.pos < len(s.in) && isJSWhiteSpaceOrLT(s.ch()) {
			s.pos++
		}
		return dateToken{kind: dtWhiteSpace, length: s.pos - pre}
	}
	if c == '(' {
		balance := 0
		for {
			switch s.ch() {
			case ')':
				balance--
			case '(':
				balance++
			}
			s.pos++
			if !(balance > 0 && s.pos < len(s.in)) {
				break
			}
		}
		return dateToken{kind: dtUnknown}
	}
	s.pos++
	return dateToken{kind: dtUnknown}
}

func newDateScanner(s string) *dateScanner {
	sc := &dateScanner{in: []rune(s)}
	sc.next = sc.scan()
	return sc
}

func (s *dateScanner) Next() dateToken {
	t := s.next
	s.next = s.scan()
	return t
}

func (s *dateScanner) Peek() dateToken { return s.next }

func (s *dateScanner) skipSymbol(c rune) bool {
	if s.next.isSymbol(c) {
		s.Next()
		return true
	}
	return false
}

type dayComposer struct {
	comp       [3]int
	index      int
	namedMonth int
	isoDate    bool
}

func (d *dayComposer) add(n int) bool {
	if d.index == 3 {
		return false
	}
	d.comp[d.index] = n
	d.index++
	return true
}

func between(x, lo, hi int) bool { return x >= lo && x <= hi }
func isDay(x int) bool           { return between(x, 1, 31) }
func isMonth(x int) bool         { return between(x, 1, 12) }
func isHour(x int) bool          { return between(x, 0, 23) }
func isMinute(x int) bool        { return between(x, 0, 59) }
func isSecond(x int) bool        { return between(x, 0, 59) }
func isHour12(x int) bool        { return between(x, 0, 12) }
func isMillisecond(x int) bool   { return between(x, 0, 999) }

func (d *dayComposer) write() (year, month, day int, ok bool) {
	if d.index < 1 {
		return 0, 0, 0, false
	}
	for d.index < 3 {
		d.comp[d.index] = 1
		d.index++
	}
	year, month, day = 0, kNone, kNone
	if d.namedMonth == kNone {
		if d.isoDate || (d.index == 3 && !isDay(d.comp[0])) {
			year, month, day = d.comp[0], d.comp[1], d.comp[2]
		} else {
			month, day = d.comp[0], d.comp[1]
			if d.index == 3 {
				year = d.comp[2]
			}
		}
	} else {
		month = d.namedMonth
		if d.index == 1 {
			day = d.comp[0]
		} else if !isDay(d.comp[0]) {
			year, day = d.comp[0], d.comp[1]
		} else {
			day, year = d.comp[0], d.comp[1]
		}
	}
	if !d.isoDate {
		if between(year, 0, 49) {
			year += 2000
		} else if between(year, 50, 99) {
			year += 1900
		}
	}
	if !isMonth(month) || !isDay(day) {
		return 0, 0, 0, false
	}
	return year, month, day, true
}

type timeComposer struct {
	comp       [4]int
	index      int
	hourOffset int
}

func (t *timeComposer) isEmpty() bool { return t.index == 0 }
func (t *timeComposer) isExpecting(n int) bool {
	return (t.index == 1 && isMinute(n)) || (t.index == 2 && isSecond(n)) || (t.index == 3 && isMillisecond(n))
}
func (t *timeComposer) add(n int) bool {
	if t.index < 4 {
		t.comp[t.index] = n
		t.index++
		return true
	}
	return false
}
func (t *timeComposer) addFinal(n int) bool {
	if !t.add(n) {
		return false
	}
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	return true
}

func (t *timeComposer) write() (h, m, s, ms int, ok bool) {
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	h, m, s, ms = t.comp[0], t.comp[1], t.comp[2], t.comp[3]
	if t.hourOffset != kNone {
		if !isHour12(h) {
			return 0, 0, 0, 0, false
		}
		h %= 12
		h += t.hourOffset
	}
	if !isHour(h) || !isMinute(m) || !isSecond(s) || !isMillisecond(ms) {
		if h != 24 || m != 0 || s != 0 || ms != 0 {
			return 0, 0, 0, 0, false
		}
	}
	return h, m, s, ms, true
}

type tzComposer struct{ sign, hour, minute int }

func (z *tzComposer) set(offsetHours int) {
	if offsetHours < 0 {
		z.sign = -1
	} else {
		z.sign = 1
	}
	z.hour = offsetHours * z.sign
	z.minute = 0
}
func (z *tzComposer) setSign(s int) {
	if s < 0 {
		z.sign = -1
	} else {
		z.sign = 1
	}
}
func (z *tzComposer) isExpecting(n int) bool {
	return z.hour != kNone && z.minute == kNone && isMinute(n)
}
func (z *tzComposer) isUTC() bool   { return z.hour == 0 && z.minute == 0 }
func (z *tzComposer) isEmpty() bool { return z.hour == kNone }

// write: Versatz in Sekunden, local=true ohne Zeitzone
func (z *tzComposer) write() (offset int, local bool, ok bool) {
	if z.sign == kNone {
		return 0, true, true
	}
	h, m := z.hour, z.minute
	if h == kNone {
		h = 0
	}
	if m == kNone {
		m = 0
	}
	total := uint64(uint32(h))*3600 + uint64(uint32(m))*60
	if total > 1<<30-1 {
		return 0, false, false
	}
	off := int(total)
	if z.sign < 0 {
		off = -off
	}
	return off, false, true
}

func readMilliseconds(t dateToken) int {
	n, l := t.value, t.length
	if l < 3 {
		if l == 1 {
			n *= 100
		} else if l == 2 {
			n *= 10
		}
	} else if l > 3 {
		if l > 9 {
			l = 9
		}
		f := 1
		for {
			f *= 10
			l--
			if l <= 3 {
				break
			}
		}
		n /= f
	}
	return n
}

func parseES5(sc *dateScanner, day *dayComposer, tm *timeComposer, tz *tzComposer) dateToken {
	if sc.Peek().isSign() {
		signTok := sc.Next()
		if !sc.Peek().isFixedNumber(6) {
			return signTok
		}
		sign := signTok.sign()
		year := sc.Next().value
		if sign < 0 && year == 0 {
			return signTok
		}
		day.add(sign * year)
	} else if sc.Peek().isFixedNumber(4) {
		day.add(sc.Next().value)
	} else {
		return sc.Next()
	}
	if sc.skipSymbol('-') {
		if !sc.Peek().isFixedNumber(2) || !isMonth(sc.Peek().value) {
			return sc.Next()
		}
		day.add(sc.Next().value)
		if sc.skipSymbol('-') {
			if !sc.Peek().isFixedNumber(2) || !isDay(sc.Peek().value) {
				return sc.Next()
			}
			day.add(sc.Next().value)
		}
	}
	if !sc.Peek().isKeywordType(kwTimeSep) {
		if !sc.Peek().isEnd() {
			return sc.Next()
		}
	} else {
		invalid := dateToken{kind: dtInvalid}
		sc.Next()
		if !sc.Peek().isFixedNumber(2) || !between(sc.Peek().value, 0, 24) {
			return invalid
		}
		hour24 := sc.Peek().value == 24
		tm.add(sc.Next().value)
		if !sc.skipSymbol(':') {
			return invalid
		}
		if !sc.Peek().isFixedNumber(2) || !isMinute(sc.Peek().value) || (hour24 && sc.Peek().value > 0) {
			return invalid
		}
		tm.add(sc.Next().value)
		if sc.skipSymbol(':') {
			if !sc.Peek().isFixedNumber(2) || !isSecond(sc.Peek().value) || (hour24 && sc.Peek().value > 0) {
				return invalid
			}
			tm.add(sc.Next().value)
			if sc.skipSymbol('.') {
				if !sc.Peek().isNumber() || (hour24 && sc.Peek().value > 0) {
					return invalid
				}
				tm.add(readMilliseconds(sc.Next()))
			}
		}
		if sc.Peek().isKeywordZ() {
			sc.Next()
			tz.set(0)
		} else if sc.Peek().isSymbol('+') || sc.Peek().isSymbol('-') {
			if sc.Next().value == '+' {
				tz.setSign(1)
			} else {
				tz.setSign(-1)
			}
			if sc.Peek().isFixedNumber(4) {
				hm := sc.Next().value
				h, m := hm/100, hm%100
				if !isHour(h) || !isMinute(m) {
					return invalid
				}
				tz.hour, tz.minute = h, m
			} else {
				if !sc.Peek().isFixedNumber(2) || !isHour(sc.Peek().value) {
					return invalid
				}
				tz.hour = sc.Next().value
				if !sc.skipSymbol(':') {
					return invalid
				}
				if !sc.Peek().isFixedNumber(2) || !isMinute(sc.Peek().value) {
					return invalid
				}
				tz.minute = sc.Next().value
			}
		}
		if !sc.Peek().isEnd() {
			return invalid
		}
	}
	if tz.isEmpty() && tm.isEmpty() {
		tz.set(0)
	}
	day.isoDate = true
	return dateToken{kind: dtEnd}
}

func parseJSDate(s string, loc *time.Location) (time.Time, bool) {
	sc := newDateScanner(s)
	day := &dayComposer{namedMonth: kNone}
	tm := &timeComposer{hourOffset: kNone}
	tz := &tzComposer{sign: kNone, hour: kNone, minute: kNone}
	tok := parseES5(sc, day, tm, tz)
	if tok.kind == dtInvalid {
		return time.Time{}, false
	}
	hasReadNumber := day.index > 0
	for ; !tok.isEnd(); tok = sc.Next() {
		switch {
		case tok.isNumber():
			hasReadNumber = true
			n := tok.value
			if sc.skipSymbol(':') {
				if sc.skipSymbol(':') {
					if !tm.isEmpty() {
						return time.Time{}, false
					}
					tm.add(n)
					tm.add(0)
				} else {
					if !tm.add(n) {
						return time.Time{}, false
					}
					if sc.Peek().isSymbol('.') {
						sc.Next()
					}
				}
			} else if sc.skipSymbol('.') && tm.isExpecting(n) {
				tm.add(n)
				if !sc.Peek().isNumber() {
					return time.Time{}, false
				}
				v := readMilliseconds(sc.Next())
				if v < 0 {
					return time.Time{}, false
				}
				tm.addFinal(v)
			} else if tz.isExpecting(n) {
				tz.minute = n
			} else if tm.isExpecting(n) {
				tm.addFinal(n)
				p := sc.Peek()
				if !p.isEnd() && !p.isWhiteSpace() && !p.isKeywordZ() && !p.isSign() {
					return time.Time{}, false
				}
			} else {
				if !day.add(n) {
					return time.Time{}, false
				}
				sc.skipSymbol('-')
			}
		case tok.kind == dtKeyword:
			switch {
			case tok.kw == kwAmPm && !tm.isEmpty():
				tm.hourOffset = tok.value
			case tok.kw == kwMonth:
				day.namedMonth = tok.value
				sc.skipSymbol('-')
			case tok.kw == kwTimeZone && hasReadNumber:
				tz.set(tok.value)
			default:
				if hasReadNumber {
					return time.Time{}, false
				}
				if sc.Peek().isNumber() {
					return time.Time{}, false
				}
			}
		case tok.isSign() && (tz.isUTC() || !tm.isEmpty()):
			tz.setSign(tok.sign())
			n, length := 0, 0
			if sc.Peek().isNumber() {
				t := sc.Next()
				length, n = t.length, t.value
			}
			hasReadNumber = true
			switch {
			case sc.Peek().isSymbol(':'):
				tz.hour, tz.minute = n, kNone
			case length == 1 || length == 2:
				tz.hour, tz.minute = n, 0
			case length == 3 || length == 4:
				tz.hour, tz.minute = n/100, n%100
			default:
				return time.Time{}, false
			}
		case (tok.isSign() || tok.isSymbol(')')) && hasReadNumber:
			return time.Time{}, false
		}
	}
	year, month, d, ok := day.write()
	if !ok {
		return time.Time{}, false
	}
	h, mi, sec, ms, ok := tm.write()
	if !ok {
		return time.Time{}, false
	}
	off, local, ok := tz.write()
	if !ok {
		return time.Time{}, false
	}
	var t time.Time
	if local {
		t = time.Date(year, time.Month(month), d, h, mi, sec, ms*1e6, loc)
	} else {
		t = time.Date(year, time.Month(month), d, h, mi, sec, ms*1e6, time.UTC).Add(-time.Duration(off) * time.Second)
	}
	// TimeClip: |t| <= 8.64e15 ms
	if ms := t.UnixMilli(); ms > 8.64e15 || ms < -8.64e15 {
		return time.Time{}, false
	}
	return t.UTC(), true
}
