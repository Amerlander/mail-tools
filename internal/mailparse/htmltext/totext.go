// Package htmltext wandelt HTML in Text wie html-to-text (Version 10, Standardoptionen, maxDepth 1000), so wie
// mailparser den Text einer reinen HTML-Mail bildet. Dazu gehoert ein Nachbau des HTML-Parsers htmlparser2,
// denn dessen Baum (implizite Schliessungen, kein HTML5-Baumaufbau) bestimmt Reihenfolge und Zeilenumbrueche.
//
// Laengen zaehlen wie in JavaScript in UTF-16-Einheiten (Umbruch bei 80 Zeichen, Listen-Einzuege).
package htmltext

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

const (
	wordwrap       = 80
	maxDepth       = 1000
	maxInputLength = 1 << 24
	ellipsis       = "..."
)

// ErrConvert: html-to-text wirft (in mailparser wird der Text dann leer)
var ErrConvert = errors.New("Failed to parse HTML")

// Convert wie htmlToText(html, { limits: { maxDepth: 1000 } }).
func Convert(html string) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(convertError); ok {
				text, err = "", e
				return
			}
			panic(r)
		}
	}()
	html = cutUTF16(html, maxInputLength)
	doc := parseDocument(html)
	bases := findBases(doc.children)
	b := newBuilder()
	b.walk(maxDepth, bases)
	return b.String(), nil
}

type convertError struct{ msg string }

func (e convertError) Error() string { return e.msg }
func (e convertError) Unwrap() error { return ErrConvert }

// utf16Len ist String.length in JavaScript.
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

// cutUTF16 wie s.substring(0, n)
func cutUTF16(s string, n int) string {
	if len(s) <= n {
		return s
	}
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

// --- Basiselemente

func findBases(dom []*node) []*node {
	var results []*node
	var walk func(n int, dom []*node)
	walk = func(n int, dom []*node) {
		if n < 0 {
			return
		}
		for _, el := range dom {
			if el.typ != nodeTag {
				continue
			}
			if el.name == "body" {
				results = append(results, el)
			} else if el.children != nil {
				walk(n-1, el.children)
			}
		}
	}
	walk(maxDepth, dom)
	if len(results) == 0 {
		return dom
	}
	return results
}

// --- InlineTextBuilder

const maxValue = int(^uint(0) >> 2)

type inlineTextBuilder struct {
	lines                [][]string
	nextLineWords        []string
	maxLineLength        int
	available            int
	stashedSpace         bool
	wordBreakOpportunity bool
}

func newInline(maxLineLength int) *inlineTextBuilder {
	if maxLineLength == 0 {
		maxLineLength = wordwrap
	}
	return &inlineTextBuilder{maxLineLength: maxLineLength, available: maxLineLength}
}

func (b *inlineTextBuilder) pushWord(word string, noWrap bool) {
	if b.available <= 0 && !noWrap {
		b.startNewLine(1)
	}
	isLineStart := len(b.nextLineWords) == 0
	cost := utf16Len(word)
	if !isLineStart {
		cost++
	}
	if cost <= b.available || noWrap {
		b.nextLineWords = append(b.nextLineWords, word)
		b.available -= cost
		return
	}
	parts := b.splitLongWord(word)
	if !isLineStart {
		b.startNewLine(1)
	}
	b.nextLineWords = append(b.nextLineWords, parts[0])
	b.available -= utf16Len(parts[0])
	for _, part := range parts[1:] {
		b.startNewLine(1)
		b.nextLineWords = append(b.nextLineWords, part)
		b.available -= utf16Len(part)
	}
}

func (b *inlineTextBuilder) popWord() (string, bool) {
	if len(b.nextLineWords) == 0 {
		return "", false
	}
	last := b.nextLineWords[len(b.nextLineWords)-1]
	b.nextLineWords = b.nextLineWords[:len(b.nextLineWords)-1]
	cost := utf16Len(last)
	if len(b.nextLineWords) != 0 {
		cost++
	}
	b.available += cost
	return last, true
}

func (b *inlineTextBuilder) concatWord(word string, noWrap bool) {
	if b.wordBreakOpportunity && utf16Len(word) > b.available {
		b.pushWord(word, noWrap)
		b.wordBreakOpportunity = false
	} else {
		last, ok := b.popWord()
		if ok && last != "" {
			b.pushWord(last+word, noWrap)
		} else {
			b.pushWord(word, noWrap)
		}
	}
}

func (b *inlineTextBuilder) startNewLine(n int) {
	b.lines = append(b.lines, b.nextLineWords)
	for i := 1; i < n; i++ {
		b.lines = append(b.lines, nil)
	}
	b.nextLineWords = nil
	b.available = b.maxLineLength
}

func (b *inlineTextBuilder) isEmpty() bool { return len(b.lines) == 0 && len(b.nextLineWords) == 0 }

func (b *inlineTextBuilder) clear() {
	b.lines = b.lines[:0]
	b.nextLineWords = nil
	b.available = b.maxLineLength
}

func (b *inlineTextBuilder) appendTo(out []byte) []byte {
	for i, words := range b.lines {
		if i > 0 {
			out = append(out, '\n')
		}
		out = appendJoined(out, words)
	}
	if len(b.lines) > 0 {
		out = append(out, '\n')
	}
	return appendJoined(out, b.nextLineWords)
}

func appendJoined(out []byte, words []string) []byte {
	for i, w := range words {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, w...)
	}
	return out
}

// splitLongWord: ohne wrapCharacters sucht html-to-text nach wrapCharacters[0], also undefined, und das wird zu
// lastIndexOf("undefined"). Ein Wort, das "undefined" enthaelt, wird deshalb dort geteilt, alle anderen nicht.
func (b *inlineTextBuilder) splitLongWord(word string) []string {
	if utf16Len(word) <= b.maxLineLength || !strings.Contains(word, "undefined") {
		return []string{word}
	}
	w := utf16.Encode([]rune(word))
	var parts []string
	needle := utf16.Encode([]rune("undefined"))
	for len(w) > b.maxLineLength {
		first := w[:b.maxLineLength]
		rest := w[b.maxLineLength:]
		split := lastIndexUTF16(first, needle)
		if split > -1 {
			parts = append(parts, string(utf16.Decode(first[:split+1])))
			nw := append(append([]uint16{}, first[split+1:]...), rest...)
			w = nw
			continue
		}
		break
	}
	return append(parts, string(utf16.Decode(w)))
}

func lastIndexUTF16(s, needle []uint16) int {
	for i := len(s) - len(needle); i >= 0; i-- {
		ok := true
		for j := range needle {
			if s[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// --- Stapel

type itemKind int

const (
	kindBlock itemKind = iota
	kindList
	kindListItem
)

type stackItem struct {
	kind              itemKind
	next              *stackItem
	leadingLineBreaks int
	inline            *inlineTextBuilder
	rawText           []byte
	stashedLineBreaks int
	isPre             bool
	isNoWrap          bool
	// Liste
	maxPrefixLength    int
	interRowLineBreaks int
	// Listeneintrag
	prefix string
}

func newItem(kind itemKind, next *stackItem, leading, maxLineLength int) *stackItem {
	it := &stackItem{kind: kind, next: next, leadingLineBreaks: leading, inline: newInline(maxLineLength)}
	if next != nil {
		it.isPre, it.isNoWrap = next.isPre, next.isNoWrap
	}
	return it
}

func (it *stackItem) text() []byte {
	if it.inline.isEmpty() {
		return append([]byte(nil), it.rawText...)
	}
	return it.inline.appendTo(append([]byte(nil), it.rawText...))
}

func (it *stackItem) hasText() bool {
	if len(it.rawText) > 0 {
		return true
	}
	if it.inline.isEmpty() {
		return false
	}
	return len(it.inline.appendTo(nil)) > 0
}

func addText(it *stackItem, text []byte, leading, trailing int) {
	lineBreaks := max(it.stashedLineBreaks, leading)
	if it.hasText() {
		if !it.inline.isEmpty() {
			it.rawText = it.inline.appendTo(it.rawText)
		}
		it.inline.clear()
		for range lineBreaks {
			it.rawText = append(it.rawText, '\n')
		}
		it.rawText = append(it.rawText, text...)
	} else {
		it.inline.clear()
		it.rawText = append(it.rawText[:0], text...)
		it.leadingLineBreaks = lineBreaks
	}
	it.stashedLineBreaks = trailing
}

type wordTransform struct {
	fn   func(string) string
	next *wordTransform
}

type builder struct {
	item      *stackItem
	transform *wordTransform
}

func newBuilder() *builder {
	return &builder{item: newItem(kindBlock, nil, 1, 0)}
}

func (b *builder) String() string {
	root := b.item
	if root.next != nil {
		root = root.next
	}
	return string(root.text())
}

func (b *builder) pushWordTransform(fn func(string) string) {
	b.transform = &wordTransform{fn, b.transform}
}

func (b *builder) popWordTransform() { b.transform = b.transform.next }

func (b *builder) combined() func(string) string {
	if b.transform == nil {
		return nil
	}
	t := b.transform
	return func(s string) string {
		for x := t; x != nil; x = x.next {
			s = x.fn(s)
		}
		return s
	}
}

func (b *builder) addLineBreak() {
	if b.item.isPre {
		b.item.rawText = append(b.item.rawText, '\n')
	} else {
		b.item.inline.startNewLine(1)
	}
}

func (b *builder) addWordBreakOpportunity() { b.item.inline.wordBreakOpportunity = true }

// Leerraum in HTML: ' \t\r\n\f​'
func isHTMLSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f' || r == 0x200B
}

func containsWords(s string) bool {
	for _, r := range s {
		if !isHTMLSpace(r) {
			return true
		}
	}
	return false
}

func (b *builder) addInline(s string, noWordTransform bool) {
	it := b.item
	if it.isPre {
		it.rawText = append(it.rawText, s...)
		return
	}
	if len(s) == 0 || (it.stashedLineBreaks != 0 && !containsWords(s)) {
		return
	}
	if it.stashedLineBreaks != 0 {
		it.inline.startNewLine(it.stashedLineBreaks)
	}
	var tf func(string) string
	if !noWordTransform {
		tf = b.combined()
	}
	shrinkWrapAdd(s, it.inline, tf, it.isNoWrap)
	it.stashedLineBreaks = 0
}

func shrinkWrapAdd(text string, ib *inlineTextBuilder, tf func(string) string, noWrap bool) {
	if text == "" {
		return
	}
	if tf == nil {
		tf = func(s string) string { return s }
	}
	prev := ib.stashedSpace
	anyMatch := false
	first := true
	i := 0
	for i < len(text) {
		r, w := utf8.DecodeRuneInString(text[i:])
		if isHTMLSpace(r) {
			i += w
			continue
		}
		j := i
		for j < len(text) {
			r2, w2 := utf8.DecodeRuneInString(text[j:])
			if isHTMLSpace(r2) {
				break
			}
			j += w2
		}
		word := text[i:j]
		if first {
			anyMatch = true
			first = false
			lead, _ := utf8.DecodeRuneInString(text)
			if prev || isHTMLSpace(lead) {
				ib.pushWord(tf(word), noWrap)
			} else {
				ib.concatWord(tf(word), noWrap)
			}
		} else {
			ib.pushWord(tf(word), noWrap)
		}
		i = j
	}
	last, _ := utf8.DecodeLastRuneInString(text)
	ib.stashedSpace = (prev && !anyMatch) || isHTMLSpace(last)
}

func (b *builder) openBlock(leading, reserved int, isPre bool) {
	maxLen := max(20, b.item.inline.maxLineLength-reserved)
	it := newItem(kindBlock, b.item, leading, maxLen)
	if isPre {
		it.isPre = true
	}
	b.item = it
}

func (b *builder) closeBlock(trailing int, transform func([]byte) []byte) {
	block := b.item
	b.item = block.next
	text := block.text()
	if transform != nil {
		text = transform(text)
	}
	addText(b.item, text, block.leadingLineBreaks, max(block.stashedLineBreaks, trailing))
}

func (b *builder) openList(maxPrefixLength, leading int) {
	it := newItem(kindList, b.item, leading, b.item.inline.maxLineLength)
	it.maxPrefixLength = maxPrefixLength
	it.interRowLineBreaks = 1
	b.item = it
}

func (b *builder) openListItem(prefix string) {
	list := b.item
	if list.kind != kindList {
		panic(convertError{"Can't add a list item to something that is not a list! Check the formatter."})
	}
	prefixLength := max(utf16Len(prefix), list.maxPrefixLength)
	maxLen := max(20, list.inline.maxLineLength-prefixLength)
	it := newItem(kindListItem, list, list.interRowLineBreaks, maxLen)
	it.prefix = prefix
	b.item = it
}

func (b *builder) closeListItem() {
	item := b.item
	list := item.next
	b.item = list
	prefixLength := max(utf16Len(item.prefix), list.maxPrefixLength)
	spacing := "\n" + strings.Repeat(" ", prefixLength)
	prefix := item.prefix + strings.Repeat(" ", max(0, prefixLength-utf16Len(item.prefix)))
	text := prefix + strings.ReplaceAll(string(item.text()), "\n", spacing)
	addText(list, []byte(text), item.leadingLineBreaks, max(item.stashedLineBreaks, list.interRowLineBreaks))
}

func (b *builder) closeList(trailing int) {
	list := b.item
	b.item = list.next
	text := list.text()
	if len(text) > 0 {
		addText(b.item, text, list.leadingLineBreaks, trailing)
	}
}

// --- Durchlauf und Formatierer

func (b *builder) walk(n int, dom []*node) {
	if n < 0 {
		b.addInline(ellipsis, false)
		return
	}
	for _, el := range dom {
		switch el.typ {
		case nodeText:
			b.addInline(el.data.String(), false)
		case nodeTag:
			b.format(n, el)
		}
	}
}

// toUpper wie toUpperCase (volle Abbildung, z. B. ß -> SS); ein Caser darf nicht zwischen Goroutinen geteilt werden
func toUpper(s string) string { return cases.Upper(language.Und).String(s) }

func (b *builder) format(n int, el *node) {
	children := func() { b.walk(n-1, el.children) }
	switch el.name {
	case "a":
		b.formatAnchor(n, el)
	case "article", "aside", "div", "footer", "form", "header", "main", "nav", "section":
		b.openBlock(1, 0, false)
		children()
		b.closeBlock(1, nil)
	case "blockquote":
		b.openBlock(2, 2, false)
		children()
		b.closeBlock(2, func(t []byte) []byte {
			lines := strings.Split(strings.Trim(string(t), "\n"), "\n")
			for i, l := range lines {
				lines[i] = "> " + l
			}
			return []byte(strings.Join(lines, "\n"))
		})
	case "br":
		b.addLineBreak()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		leading := 2
		if el.name <= "h3" {
			leading = 3
		}
		b.openBlock(leading, 0, false)
		b.pushWordTransform(toUpper)
		children()
		b.popWordTransform()
		b.closeBlock(2, nil)
	case "hr":
		b.openBlock(2, 0, false)
		b.addInline(strings.Repeat("-", wordwrap), false)
		b.closeBlock(2, nil)
	case "img":
		alt := el.attribs["alt"]
		src := el.attribs["src"]
		var text string
		switch {
		case src == "":
			text = alt
		case alt == "":
			text = "[" + src + "]"
		default:
			text = alt + " [" + src + "]"
		}
		b.addInline(text, true)
	case "ol":
		b.formatOrderedList(n, el)
	case "ul":
		b.formatList(n, el, func() string { return " * " })
	case "p", "table":
		b.openBlock(2, 0, false)
		children()
		b.closeBlock(2, nil)
	case "pre":
		b.openBlock(2, 0, true)
		children()
		b.closeBlock(2, nil)
	case "wbr":
		b.addWordBreakOpportunity()
	default:
		children()
	}
}

func (b *builder) formatAnchor(n int, el *node) {
	href := el.attribs["href"]
	href = strings.TrimPrefix(href, "mailto:")
	if strings.HasPrefix(href, "#") {
		href = ""
	}
	if href == "" {
		b.walk(n-1, el.children)
		return
	}
	var text strings.Builder
	b.pushWordTransform(func(s string) string {
		text.WriteString(s)
		return s
	})
	b.walk(n-1, el.children)
	b.popWordTransform()
	if text.Len() == 0 {
		b.addInline(href, true)
	} else {
		b.addInline(" ["+href+"]", true)
	}
}

// JavaScript \s, wie /^\s*$/ in formatList
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func onlyJSSpace(s string) bool {
	for _, r := range s {
		if !isJSSpace(r) {
			return false
		}
	}
	return true
}

func trimStartJS(s string) string { return strings.TrimLeftFunc(s, isJSSpace) }

func (b *builder) formatList(n int, el *node, nextPrefix func() string) {
	nested := el.parent != nil && el.parent.typ == nodeTag && el.parent.name == "li"
	type entry struct {
		node   *node
		prefix string
	}
	var items []entry
	maxPrefix := 0
	for _, child := range el.children {
		if child.typ == nodeText && onlyJSSpace(child.data.String()) {
			continue
		}
		if child.typ != nodeTag || child.name != "li" {
			// Text, Kommentar, <script> und andere Tags: Eintrag ohne Praefix (name ist nicht "li")
			items = append(items, entry{child, ""})
			continue
		}
		prefix := nextPrefix()
		if nested {
			prefix = trimStartJS(prefix)
		}
		if l := utf16Len(prefix); l > maxPrefix {
			maxPrefix = l
		}
		items = append(items, entry{child, prefix})
	}
	if len(items) == 0 {
		return
	}
	leading, trailing := 2, 2
	if nested {
		leading, trailing = 1, 1
	}
	b.openList(maxPrefix, leading)
	for _, e := range items {
		b.openListItem(e.prefix)
		b.walk(n-1, []*node{e.node})
		b.closeListItem()
	}
	b.closeList(trailing)
}

func (b *builder) formatOrderedList(n int, el *node) {
	start := el.attribs["start"]
	if start == "" {
		start = "1"
	}
	next := jsNumber(start)
	index := orderedIndexFunc(el.attribs["type"])
	b.formatList(n, el, func() string {
		s := " " + index(next) + ". "
		next++
		return s
	})
}

func orderedIndexFunc(olType string) func(float64) string {
	switch olType {
	case "a":
		return func(i float64) string { return letterSequence(i, 'a') }
	case "A":
		return func(i float64) string { return letterSequence(i, 'A') }
	case "i":
		return func(i float64) string { return strings.ToLower(roman(i)) }
	case "I":
		return roman
	}
	return jsNumberString
}

// toInt32 wie x >> 0
func toInt32(f float64) float64 {
	if f != f || math.IsInf(f, 0) {
		return 0
	}
	return float64(int32(uint32(int64(math.Trunc(math.Mod(f, 1<<32))))))
}

// fromCharCode wie String.fromCharCode (ToUint16)
func fromCharCode(f float64) string {
	if f != f || math.IsInf(f, 0) {
		f = 0
	}
	u := uint16(int64(math.Trunc(math.Mod(f, 1<<16))))
	if u >= 0xD800 && u <= 0xDFFF {
		return string(utf8.RuneError)
	}
	return string(rune(u))
}

// letterSequence wie numberToLetterSequence in html-to-text (a, ..., z, aa, ...), auch fuer Unsinn wie NaN
func letterSequence(num float64, base rune) string {
	var digits []float64
	for {
		num--
		digits = append(digits, math.Mod(num, 26))
		num = toInt32(num / 26)
		if !(num > 0) {
			break
		}
	}
	var sb strings.Builder
	for i := len(digits) - 1; i >= 0; i-- {
		sb.WriteString(fromCharCode(float64(base) + digits[i]))
	}
	return sb.String()
}

// roman wie numberToRoman in html-to-text: ueber die Ziffern von (num + ”); fehlende Tabellenwerte werden wie in
// JavaScript zu "undefined", ein .repeat auf undefined wirft.
func roman(num float64) string {
	I := []string{"I", "X", "C", "M"}
	V := []string{"V", "L", "D"}
	get := func(t []string, i int) (string, bool) {
		if i < len(t) {
			return t[i], true
		}
		return "undefined", false
	}
	chars := []rune(jsNumberString(num))
	parts := make([]string, len(chars))
	for k, c := range chars {
		i := len(chars) - 1 - k // Stelle von rechts
		v := nan()
		if c >= '0' && c <= '9' {
			v = float64(c - '0')
		}
		var s string
		if math.Mod(v, 5) < 4 {
			if !(v < 5) {
				s, _ = get(V, i)
			}
			one, ok := get(I, i)
			if !ok {
				panic(convertError{"Cannot read properties of undefined (reading 'repeat')"})
			}
			s += strings.Repeat(one, int(math.Mod(v, 5)))
		} else {
			s, _ = get(I, i)
			var t string
			if v < 5 {
				t, _ = get(V, i)
			} else {
				t, _ = get(I, i+1)
			}
			s += t
		}
		parts[k] = s
	}
	return strings.Join(parts, "")
}

// jsNumber wie Number(s) fuer die Werte, die in start="..." vorkommen
func jsNumber(s string) float64 {
	t := strings.TrimFunc(s, isJSSpace)
	if t == "" {
		return 0
	}
	lower := strings.ToLower(t)
	for _, p := range []struct {
		prefix string
		base   int
	}{{"0x", 16}, {"0o", 8}, {"0b", 2}} {
		if strings.HasPrefix(lower, p.prefix) {
			v, err := strconv.ParseInt(t[2:], p.base, 64)
			if err != nil {
				return nan()
			}
			return float64(v)
		}
	}
	switch t {
	case "Infinity", "+Infinity":
		return inf(1)
	case "-Infinity":
		return inf(-1)
	}
	for _, c := range t {
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return nan()
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return nan()
	}
	return v
}

func nan() float64 { z := 0.0; return z / z }

func inf(sign float64) float64 { z := 0.0; return sign / z }

func jsNumberString(f float64) string {
	switch {
	case f != f:
		return "NaN"
	case f > 1e308:
		return "Infinity"
	case f < -1e308:
		return "-Infinity"
	case f == float64(int64(f)) && f < 1e21 && f > -1e21:
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}
