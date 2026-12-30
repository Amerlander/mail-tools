package mailparse

import (
	"strings"

	"github.com/dlclark/regexp2"
)

// Adressen wie addressparser aus nodemailer (die Fassung, die mailparser nutzt), Funktion fuer Funktion
// uebertragen. Zeichenketten laufen als []rune (JavaScript zaehlt UTF-16-Einheiten; fuer die Logik hier ist
// das gleichwertig, alle geprueften Zeichen liegen im ASCII-Bereich).

// Address wie ein Eintrag in mail.from.value: Name, Adresse, bei Gruppen die Mitglieder
type Address struct {
	Name    string     `json:"name"`
	Address string     `json:"address,omitempty"`
	Group   []*Address `json:"group,omitempty"`
	isGroup bool
}

// jsRe uebersetzt \s und \S in die Klassen von JavaScript (regexp2 kennt im ECMAScript-Modus nur ASCII)
func jsRe(p string) *regexp2.Regexp {
	inner := jsS[1 : len(jsS)-1]
	var sb strings.Builder
	inClass := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c == '\\' && i+1 < len(p) {
			n := p[i+1]
			if inClass && strings.HasPrefix(p[i:], `\s\S`) {
				sb.WriteString(`\s\S`)
				i += 3
				continue
			}
			switch {
			case n == 's' && inClass:
				sb.WriteString(inner)
			case n == 's':
				sb.WriteString(jsS)
			case n == 'S' && !inClass:
				sb.WriteString("[^" + inner + "]")
			default:
				sb.WriteByte(c)
				sb.WriteByte(n)
			}
			i++
			continue
		}
		if c == '[' && !inClass {
			inClass = true
		} else if c == ']' && inClass {
			inClass = false
		}
		sb.WriteByte(c)
	}
	return regexp2.MustCompile(sb.String(), regexp2.ECMAScript)
}

func reTest(re *regexp2.Regexp, s string) bool {
	ok, err := re.MatchString(s)
	return err == nil && ok
}

var (
	reDomainLiteralTail = jsRe(`@(\[[^[\]\\]*\])$`)
	rePlainLocal        = jsRe(`^[^\s"(),:;<>@[\\\]]+$`)
	reQuotedLocal       = jsRe(`^"(?:[^"\\]|\\[\s\S])*"$`)
	reHasWhitespace     = jsRe(`\s`)
	reQuotedLocalAddr   = jsRe(`^("(?:[^"\\]|\\[\s\S])*"@\S+)(?:\s+([\s\S]+))?$`)
	reAddrSpec          = jsRe(`^[^@\s]+@[^@\s]+$`)
	reLiteralAddrSpec   = jsRe(`^[^@\s]+@\[[^[\]\\\s]*\]$`)
	reQuotedLocalDomain = jsRe(`^@(?:[^@\s"]+|\[[^[\]\\\s]*\])$`)
	reLooseAddrSpec     = jsRe(`^[^@\s]+@\S+$`)
	reLooseTextAddr     = jsRe(`\G\s*\b[^@\s]+@[^\s]+\b\s*`)
	reLeadingQuoted     = jsRe(`^"(?:[^"\\]|\\[\s\S])*"`)
	reSpaces            = jsRe(`\s+`)
)

func domainAt(address []rune) int {
	if len(address) > 0 && address[len(address)-1] == ']' {
		if m, _ := reDomainLiteralTail.FindRunesMatch(address); m != nil {
			return len(address) - len(m.GroupByNumber(1).Runes()) - 1
		}
	}
	for i := len(address) - 1; i >= 0; i-- {
		if address[i] == '@' {
			return i
		}
	}
	return -1
}

func quoteLocalPart(address string) string {
	a := []rune(address)
	lastAt := domainAt(a)
	if lastAt < 0 {
		return address
	}
	user := string(a[:lastAt])
	if reTest(rePlainLocal, user) || reTest(reQuotedLocal, user) {
		return address
	}
	r := strings.NewReplacer(`"`, `\"`, `\`, `\\`)
	return `"` + r.Replace(user) + `"@` + string(a[lastAt+1:])
}

func isSpaceCode(c rune) bool { return isJSSpace(c) }

func isWordCode(c rune) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
}

func runeAt(s []rune, i int) rune {
	if i < 0 || i >= len(s) {
		return -1
	}
	return s[i]
}

func isBoundary(s []rune, at int) bool {
	return isWordCode(runeAt(s, at-1)) != isWordCode(runeAt(s, at))
}

func indexOfAt(s []rune, from, to int) int {
	for i := from; i < to; i++ {
		if s[i] == '@' {
			return i
		}
	}
	return -1
}

func joinAtSpacing(value []rune, at int) []rune {
	if at < 0 {
		return value
	}
	start := at
	for start > 0 && isSpaceCode(value[start-1]) {
		start--
	}
	end := at + 1
	for end < len(value) && isSpaceCode(value[end]) {
		end++
	}
	if start == at && end == at+1 {
		return value
	}
	out := append(append([]rune(nil), value[:start]...), '@')
	return append(out, value[end:]...)
}

func indexRune(s []rune, r rune, from int) int {
	for i := max(from, 0); i < len(s); i++ {
		if s[i] == r {
			return i
		}
	}
	return -1
}

func lastIndexRune(s []rune, r rune) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == r {
			return i
		}
	}
	return -1
}

func collapseAtSpacing(value []rune) []rune {
	if m, _ := reLeadingQuoted.FindRunesMatch(value); m != nil {
		at := m.Length
		for at < len(value) && isSpaceCode(value[at]) {
			at++
		}
		if at < len(value) && value[at] == '@' && indexRune(value, '@', at+1) < 0 {
			return joinAtSpacing(value, at)
		}
	}
	at := indexRune(value, '@', 0)
	if at < 0 || indexRune(value, '@', at+1) >= 0 || lastIndexRune(value, '"') > at {
		return value
	}
	return joinAtSpacing(value, at)
}

func looseAddressStart(text []rune) int {
	n := len(text)
	pos := 0
	for pos < n {
		for pos < n && isSpaceCode(text[pos]) {
			pos++
		}
		if pos >= n {
			break
		}
		runStart := pos
		runEnd := pos
		for runEnd < n && !isSpaceCode(text[runEnd]) {
			runEnd++
		}
		at := indexOfAt(text, runStart, runEnd)
		if at >= 0 {
			lastBoundary := -1
			for k := runEnd; k > runStart; k-- {
				if isBoundary(text, k) {
					lastBoundary = k
					break
				}
			}
			atomStart := runStart
			for lastBoundary >= 0 && at >= 0 {
				if at > atomStart && runEnd > at+1 && lastBoundary > at+1 {
					for start := atomStart; start < at; start++ {
						if isBoundary(text, start) {
							if start > runStart {
								return start
							}
							padded := runStart
							for padded > 0 && isSpaceCode(text[padded-1]) {
								padded--
							}
							return padded
						}
					}
				}
				atomStart = at + 1
				at = indexOfAt(text, atomStart, runEnd)
			}
		}
		pos = runEnd
	}
	return -1
}

type addressData struct {
	address       []string
	comment       []string
	text          []string
	textWasQuoted []bool
	quotedLocalAt []int
}

func isAddrSpec(v string) bool { return reTest(reAddrSpec, v) || reTest(reLiteralAddrSpec, v) }

func splitJSSpaces(s string) []string {
	out, err := reSpaces.Replace(s, "\x00", -1, -1)
	if err != nil {
		return []string{s}
	}
	return strings.Split(out, "\x00")
}

func recoverAddrSpec(addr, text *string) {
	*addr = string(collapseAtSpacing([]rune(*addr)))
	if !reTest(reHasWhitespace, *addr) {
		return
	}
	var address string
	var rest []string
	if m, _ := reQuotedLocalAddr.FindStringMatch(*addr); m != nil {
		g2 := m.GroupByNumber(2)
		if g2 == nil || len(g2.Captures) == 0 || g2.String() == "" {
			return
		}
		address = m.GroupByNumber(1).String()
		rest = []string{g2.String()}
	} else {
		if strings.Contains(*addr, `"`) {
			return
		}
		parts := splitJSSpaces(*addr)
		idx := -1
		for i, p := range parts {
			if isAddrSpec(p) {
				idx = i
				break
			}
		}
		if idx < 0 {
			for i, p := range parts {
				if reTest(reLooseAddrSpec, p) {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			return
		}
		address = parts[idx]
		rest = append(append([]string(nil), parts[:idx]...), parts[idx+1:]...)
	}
	*addr = address
	var keep []string
	for _, p := range append([]string{*text}, rest...) {
		if p != "" {
			keep = append(keep, p)
		}
	}
	*text = strings.Join(keep, " ")
}

func stripAddressComments(address string) (string, []string) {
	a := []rune(address)
	var comments []string
	var result []rune
	var comment []rune
	depth := 0
	closer := rune(0)
	lastChar := rune(0)
	pendingSpace := false
	firstChar := rune(0)
	quoteSeen := false
	routeEnd := -1
	for i := 0; i < len(a); i++ {
		chr := a[i]
		if depth > 0 {
			switch {
			case chr == '\\' && i < len(a)-1:
				i++
				comment = append(comment, a[i])
			case chr == '(':
				depth++
				comment = append(comment, chr)
			case chr == ')':
				depth--
				if depth == 0 {
					comments = append(comments, jsTrim(string(comment)))
					comment = nil
					pendingSpace = lastChar != '@'
				} else {
					comment = append(comment, chr)
				}
			default:
				comment = append(comment, chr)
			}
			continue
		}
		if pendingSpace && chr != '(' {
			pendingSpace = false
			if chr != '@' && chr != '<' && !isSpaceCode(chr) {
				result = append(result, ' ')
				lastChar = ' '
			}
		}
		if closer != 0 {
			if chr == '\\' && closer == '"' && i < len(a)-1 {
				result = append(result, chr, a[i+1])
				i++
				lastChar = a[i]
				continue
			}
			if chr == closer {
				closer = 0
			}
		} else if chr == '"' {
			closer = '"'
			quoteSeen = true
		} else if chr == ':' && routeEnd < 0 && firstChar == '@' && !quoteSeen {
			routeEnd = len(result) + 1
		} else if chr == '[' {
			closer = ']'
		} else if chr == '(' {
			depth = 1
			continue
		} else if chr == '<' {
			result = nil
			lastChar = 0
			comments = nil
			firstChar = 0
			quoteSeen = false
			routeEnd = -1
			continue
		}
		result = append(result, chr)
		lastChar = chr
		if firstChar == 0 && !isSpaceCode(chr) {
			firstChar = chr
		}
	}
	if routeEnd >= 0 && indexRune(result, '@', routeEnd) >= 0 {
		if routeEnd <= len(result) {
			result = result[routeEnd:]
		} else {
			result = nil
		}
	}
	if depth > 0 {
		comments = append(comments, jsTrim(string(comment)))
	}
	var nonEmpty []string
	for _, c := range comments {
		if c != "" {
			nonEmpty = append(nonEmpty, c)
		}
	}
	return jsTrim(string(result)), nonEmpty
}

// --- Token

const (
	tokOperator      = 1
	tokNoBreak       = 2
	tokDirty         = 4
	tokEscapes       = 8
	tokStartsEscaped = 16
)

type token struct {
	kind       int
	start, end int
	value      string
}

type tokenList struct {
	str  []rune
	toks []token
}

func (l *tokenList) operatorAt(i int) rune {
	if l.toks[i].kind&tokOperator != 0 {
		return l.str[l.toks[i].start]
	}
	return 0
}

func (l *tokenList) isOperator(i int) bool { return l.toks[i].kind&tokOperator != 0 }
func (l *tokenList) noBreak(i int) bool    { return l.toks[i].kind&tokNoBreak != 0 }
func (l *tokenList) value(i int) string    { return l.toks[i].value }

func lastRune(s string) rune {
	if s == "" {
		return 0
	}
	r := []rune(s)
	return r[len(r)-1]
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func collectAddressParts(tokens *tokenList, from, to int) (*addressData, bool) {
	state := "text"
	data := &addressData{}
	insideQuotes := false
	lastTextPureQuoted := false
	lastChars := map[string]rune{}
	get := func(st string) *[]string {
		switch st {
		case "address":
			return &data.address
		case "comment":
			return &data.comment
		}
		return &data.text
	}
	for i := from; i < to; i++ {
		value := tokens.value(i)
		var prevOperator rune
		prevNoBreak := false
		if i > from {
			prevOperator = tokens.operatorAt(i - 1)
			prevNoBreak = tokens.noBreak(i - 1)
		}
		if tokens.isOperator(i) {
			switch value {
			case "<":
				state = "address"
				insideQuotes = false
			case "(":
				state = "comment"
				insideQuotes = false
			case `"`:
				insideQuotes = !insideQuotes
				state = "text"
			default:
				state = "text"
				insideQuotes = false
			}
			continue
		}
		opensAfterEmpty := prevOperator == '"' && prevNoBreak && i > from+1 && tokens.operatorAt(i-2) == '"'
		parts := get(state)
		joins := prevNoBreak && len(*parts) > 0 && (prevOperator != ')' || lastChars[state] == '@' || firstRune(value) == '@')
		if joins {
			last := len(*parts) - 1
			if state == "text" && !insideQuotes {
				if lastTextPureQuoted && firstRune(value) == '@' {
					data.quotedLocalAt[last] = len([]rune(data.text[last]))
				}
				lastTextPureQuoted = false
			}
			(*parts)[last] += value
			lastChars[state] = lastRune(value)
			if state == "text" && insideQuotes {
				data.textWasQuoted[last] = true
			}
		} else {
			*parts = append(*parts, value)
			lastChars[state] = lastRune(value)
			if state == "text" {
				data.textWasQuoted = append(data.textWasQuoted, insideQuotes || opensAfterEmpty)
				q := -1
				if opensAfterEmpty && firstRune(value) == '@' {
					q = 0
				}
				data.quotedLocalAt = append(data.quotedLocalAt, q)
				lastTextPureQuoted = insideQuotes
			}
		}
	}
	textFromComment := false
	if len(data.text) == 0 && len(data.comment) > 0 {
		data.text = data.comment
		data.comment = nil
		textFromComment = true
	}
	return data, textFromComment
}

func groupName(tokens *tokenList, from, to int) string {
	d, _ := collectAddressParts(tokens, from, to)
	return strings.Join(d.text, " ")
}

func handleAddress(tokens *tokenList, from, to int) *Address {
	data, textFromComment := collectAddressParts(tokens, from, to)
	var addressComments, addressParts []string
	for _, part := range data.address {
		stripped, comments := stripAddressComments(part)
		addressComments = append(addressComments, comments...)
		if stripped != "" {
			addressParts = append(addressParts, stripped)
		}
	}
	data.address = addressParts
	if len(data.address) == 0 && len(data.text) > 0 && !textFromComment {
		candidates := make([]string, len(data.text))
		for i, p := range data.text {
			candidates[i] = string(collapseAtSpacing([]rune(p)))
		}
		for i := 0; i < len(data.text); i++ {
			local := data.quotedLocalAt[i]
			quotedLocal := ""
			if data.textWasQuoted[i] && local >= 0 {
				tr := []rune(data.text[i])
				if local <= len(tr) && reTest(reQuotedLocalDomain, string(tr[local:])) {
					quotedLocal = quoteLocalPart(data.text[i])
				}
			}
			if quotedLocal != "" || (!data.textWasQuoted[i] && isAddrSpec(candidates[i])) {
				if quotedLocal != "" {
					data.address = []string{quotedLocal}
				} else {
					data.address = []string{candidates[i]}
				}
				data.text = append(data.text[:i:i], data.text[i+1:]...)
				data.textWasQuoted = append(data.textWasQuoted[:i:i], data.textWasQuoted[i+1:]...)
				data.quotedLocalAt = append(data.quotedLocalAt[:i:i], data.quotedLocalAt[i+1:]...)
				break
			}
		}
		if len(data.address) == 0 {
			extracted := false
			for i := 0; i < len(data.text); i++ {
				if data.textWasQuoted[i] {
					continue
				}
				part := []rune(candidates[i])
				remainder := data.text[i]
				at := looseAddressStart(part)
				if at >= 0 {
					if m, _ := reLooseTextAddr.FindRunesMatchStartingAt(part, at); m != nil && m.Index == at {
						data.address = []string{jsTrim(m.String())}
						extracted = true
						remainder = string(part[:at]) + " " + string(part[at+m.Length:])
					}
				}
				data.text[i] = jsTrim(remainder)
				if extracted {
					break
				}
			}
		}
	}
	if len(data.text) == 0 && len(data.comment) > 0 {
		data.text = data.comment
		data.comment = nil
	}
	if len(data.address) > 1 {
		data.text = append(data.text, data.address[1:]...)
		data.address = data.address[:1]
	}
	addressFromQuotedText := false
	if len(data.address) == 0 {
		for _, q := range data.textWasQuoted {
			if q {
				addressFromQuotedText = true
				break
			}
		}
	}
	text := strings.Join(data.text, " ")
	address := strings.Join(data.address, " ")
	if addressFromQuotedText && strings.Contains(text, "@") {
		tr := []rune(text)
		address = quoteLocalPart(string(joinAtSpacing(tr, domainAt(tr))))
		text = ""
	}
	recoverAddrSpec(&address, &text)
	if text == "" && len(addressComments) > 0 {
		text = strings.Join(addressComments, " ")
		textFromComment = true
	}
	out := &Address{}
	switch {
	case address != "":
		out.Address = address
	case !textFromComment:
		out.Address = text
	}
	if text != "" {
		out.Name = text
	} else {
		out.Name = address
	}
	if out.Address == out.Name {
		if strings.Contains(out.Address, "@") {
			out.Name = ""
		} else {
			out.Address = ""
		}
	}
	return out
}

type addrTokenizer struct {
	str               []rune
	operatorExpecting rune
	node              int
	escaped           bool
	inDomainLiteral   bool
	afterAt           bool
	inGroup           bool
	innerQuoted       bool
	innerComment      int
	innerLiteral      bool
	innerEscaped      bool
	list              *tokenList
}

var addrOperators = map[rune]rune{'"': '"', '(': ')', '<': '>', ',': 0, ':': 0, ';': 0}

func (t *addrTokenizer) push(kind, start, end int) int {
	t.list.toks = append(t.list.toks, token{kind: kind, start: start, end: end})
	return len(t.list.toks) - 1
}

func (t *addrTokenizer) tokenize() *tokenList {
	for i, chr := range t.str {
		t.checkChar(chr, i)
	}
	t.closeText(len(t.str))
	var kept []token
	for _, tk := range t.list.toks {
		start, end := tk.start, tk.end
		if tk.kind&tokDirty != 0 {
			v := jsTrim(t.cleanValue(start, end, tk.kind))
			if v == "" {
				continue
			}
			tk.value = v
		} else if tk.kind&tokOperator == 0 {
			for start < end && isSpaceCode(t.str[start]) {
				start++
			}
			for end > start && isSpaceCode(t.str[end-1]) {
				end--
			}
			if start == end {
				continue
			}
			tk.start, tk.end = start, end
			tk.value = string(t.str[start:end])
		} else {
			tk.value = string(t.str[start:end])
		}
		kept = append(kept, tk)
	}
	t.list.toks = kept
	return t.list
}

func (t *addrTokenizer) closeText(end int) {
	if t.node >= 0 {
		t.list.toks[t.node].end = end
		t.node = -1
	}
}

func (t *addrTokenizer) cleanValue(start, end, kind int) string {
	escapes := kind&tokEscapes != 0
	escaped := kind&tokStartsEscaped != 0
	var sb strings.Builder
	for i := start; i < end; i++ {
		chr := t.str[i]
		if escapes && !escaped && chr == '\\' {
			escaped = true
			continue
		}
		escaped = false
		if chr == '\n' {
			sb.WriteByte(' ')
		} else if chr >= 0x21 || chr == ' ' || chr == '\t' {
			sb.WriteRune(chr)
		}
	}
	return sb.String()
}

func (t *addrTokenizer) checkChar(chr rune, i int) {
	if !t.escaped && t.operatorExpecting == 0 {
		if !t.inDomainLiteral && chr == '[' && t.afterAt {
			t.inDomainLiteral = true
		} else if t.inDomainLiteral && (chr == ']' || chr == ',' || chr == ';') {
			t.inDomainLiteral = false
		}
	}
	nested := false
	if t.operatorExpecting == '>' {
		nested = t.trackInner(chr)
		if !nested && chr == ';' && t.inGroup {
			t.closeText(i)
			t.operatorExpecting = 0
			t.resetInner()
		}
	} else if t.operatorExpecting == ')' && !t.escaped {
		if chr == '(' {
			t.innerComment++
		} else if chr == ')' && t.innerComment > 0 {
			t.innerComment--
			nested = true
		}
	}
	if t.escaped {
		// naechste Bedingungen auslassen
	} else if t.operatorExpecting != 0 && chr == t.operatorExpecting && !nested {
		next := rune(0)
		if i+1 < len(t.str) {
			next = t.str[i+1]
		}
		t.closeText(i)
		kind := tokOperator
		if next != 0 && next != ' ' && next != '\t' && next != '\r' && next != '\n' && next != ',' && next != ';' {
			kind |= tokNoBreak
		}
		t.push(kind, i, i+1)
		if chr != ')' {
			t.afterAt = false
		}
		t.operatorExpecting = 0
		t.escaped = false
		t.resetInner()
		return
	} else if _, isOp := addrOperators[chr]; t.operatorExpecting == 0 && !(t.inDomainLiteral && chr == ':') && isOp {
		t.closeText(i)
		t.push(tokOperator, i, i+1)
		if chr == ':' {
			t.inGroup = true
		} else if chr == ';' {
			t.inGroup = false
		}
		if chr != '(' {
			t.afterAt = false
		}
		t.operatorExpecting = addrOperators[chr]
		t.escaped = false
		t.resetInner()
		return
	} else if (t.operatorExpecting == '"' || t.operatorExpecting == '\'' || t.operatorExpecting == ')') && chr == '\\' {
		t.escaped = true
		if t.node >= 0 {
			t.list.toks[t.node].kind |= tokDirty
		}
		return
	}
	if t.node < 0 {
		kind := 0
		if t.operatorExpecting == '"' || t.operatorExpecting == ')' {
			kind |= tokEscapes
		}
		if t.escaped {
			kind |= tokStartsEscaped
		}
		t.node = t.push(kind, i, i)
	}
	if chr == '\n' {
		chr = ' '
		t.list.toks[t.node].kind |= tokDirty
	}
	if chr >= 0x21 || chr == ' ' || chr == '\t' {
		if t.operatorExpecting == 0 && chr != ' ' && chr != '\t' {
			t.afterAt = chr == '@'
		}
	} else {
		t.list.toks[t.node].kind |= tokDirty
	}
	t.escaped = false
}

func (t *addrTokenizer) trackInner(chr rune) bool {
	if t.innerEscaped {
		t.innerEscaped = false
		return true
	}
	if t.innerQuoted {
		if chr == '\\' {
			t.innerEscaped = true
		} else if chr == '"' {
			t.innerQuoted = false
		}
		return true
	}
	if t.innerComment > 0 {
		switch chr {
		case '\\':
			t.innerEscaped = true
		case '(':
			t.innerComment++
		case ')':
			t.innerComment--
		}
		return true
	}
	if t.innerLiteral {
		if chr == ']' {
			t.innerLiteral = false
		}
		return true
	}
	switch {
	case chr == '"':
		t.innerQuoted = true
		return true
	case chr == '(':
		t.innerComment = 1
		return true
	case chr == '[' && t.afterAt:
		t.innerLiteral = true
		return true
	}
	if !isSpaceCode(chr) {
		t.afterAt = chr == '@'
	}
	return false
}

func (t *addrTokenizer) resetInner() {
	t.innerQuoted = false
	t.innerComment = 0
	t.innerLiteral = false
	t.innerEscaped = false
}

func mergeNameFragments(list []*Address) []*Address {
	var merged []*Address
	for i := len(list) - 1; i >= 0; i-- {
		cur := list[i]
		var next *Address
		if len(merged) > 0 {
			next = merged[len(merged)-1]
		}
		if next != nil && cur.Address == "" && cur.Name != "" && !cur.isGroup && next.Address != "" && next.Name != "" {
			next.Name = cur.Name + ", " + next.Name
		} else {
			merged = append(merged, cur)
		}
	}
	for i, j := 0, len(merged)-1; i < j; i, j = i+1, j-1 {
		merged[i], merged[j] = merged[j], merged[i]
	}
	return merged
}

// parseAddressList wie addressparser(str)
func parseAddressList(str string) []*Address {
	tz := &addrTokenizer{str: []rune(str), node: -1}
	tz.list = &tokenList{str: tz.str}
	tokens := tz.tokenize()
	var parsed []*Address
	var group *Address
	var members []*Address
	from := 0
	n := len(tokens.toks)
	for i := 0; i <= n; i++ {
		var op rune
		if i < n {
			op = tokens.operatorAt(i)
		}
		if i < n && op != ',' && op != ';' && op != ':' {
			continue
		}
		if op == ':' {
			if group == nil {
				group = &Address{Name: groupName(tokens, from, i), isGroup: true}
				members = nil
			}
			from = i + 1
			continue
		}
		if i > from {
			a := handleAddress(tokens, from, i)
			if group != nil {
				members = append(members, a)
			} else {
				parsed = append(parsed, a)
			}
		}
		from = i + 1
		if group != nil && (op == ';' || i == n) {
			group.Group = mergeNameFragments(members)
			if group.Group == nil {
				group.Group = []*Address{}
			}
			parsed = append(parsed, group)
			group = nil
		}
	}
	return mergeNameFragments(parsed)
}
