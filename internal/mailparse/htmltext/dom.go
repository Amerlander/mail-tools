package htmltext

import (
	"strings"
	"unicode/utf8"
)

// Parser von htmlparser2 (HTML-Modus) samt DomHandler aus domhandler: baut denselben Baum, mit denselben
// impliziten Schliessungen. html-to-text braucht davon Elemente (Name, Attribute, Kinder, Eltern) und Text.

type nodeType int

const (
	nodeText nodeType = iota
	nodeTag
	nodeScript // <script>, <style>: eigener Typ, html-to-text ueberspringt sie
	nodeOther  // Kommentar, CDATA, Anweisung
)

type node struct {
	typ      nodeType
	name     string
	attribs  map[string]string
	data     strings.Builder // Text
	children []*node
	parent   *node
}

var openImpliesClose = func() map[string]map[string]bool {
	set := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return m
	}
	p := set("p")
	form := set("input", "option", "optgroup", "select", "button", "datalist", "textarea")
	tableSection := set("thead", "tbody")
	ddt := set("dd", "dt")
	rtp := set("rt", "rp")
	m := map[string]map[string]bool{
		"tr": set("tr", "th", "td"), "th": set("th"), "td": set("thead", "th", "td"), "body": set("head", "link", "script"),
		"li": set("li"), "select": form, "input": form, "output": form, "button": form, "datalist": form, "textarea": form,
		"option": set("option"), "optgroup": set("optgroup", "option"), "dd": ddt, "dt": ddt, "rt": rtp, "rp": rtp,
		"tbody": tableSection, "tfoot": tableSection,
	}
	for _, n := range []string{"p", "h1", "h2", "h3", "h4", "h5", "h6", "address", "article", "aside", "blockquote", "details",
		"div", "dl", "fieldset", "figcaption", "figure", "footer", "form", "header", "hr", "main", "nav", "ol", "pre",
		"section", "table", "ul"} {
		m[n] = p
	}
	return m
}()

var voidElements = map[string]bool{
	"area": true, "base": true, "basefont": true, "br": true, "col": true, "command": true, "embed": true, "frame": true,
	"hr": true, "img": true, "input": true, "isindex": true, "keygen": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

var foreignContextElements = map[string]bool{"math": true, "svg": true}

var htmlIntegrationElements = map[string]bool{
	"mi": true, "mo": true, "mn": true, "ms": true, "mtext": true, "annotation-xml": true, "foreignobject": true,
	"desc": true, "title": true,
}

type parser struct {
	in             string
	tok            *tokenizer
	tagname        string
	attribname     string
	attribvalue    strings.Builder
	attribs        map[string]string
	attribsOpen    bool
	stack          []string // oberstes Element zuerst wie in htmlparser2 (unshift/shift)
	foreignContext []bool

	// DomHandler
	root       *node
	tagStack   []*node
	lastNode   *node
	pendHigh   rune // erste Haelfte eines Ersatzzeichenpaars aus einer Entitaet im Text
	attribPend rune // dasselbe im Attribut
}

// parseDocument wie htmlparser2.parseDocument(html, { decodeEntities: true })
func parseDocument(html string) *node {
	p := &parser{in: html, foreignContext: []bool{false}}
	p.root = &node{typ: nodeOther}
	p.tagStack = []*node{p.root}
	p.tok = newTokenizer(p)
	p.tok.run(html)
	return p.root
}

// --- DomHandler

func (p *parser) addNode(n *node) {
	parent := p.tagStack[len(p.tagStack)-1]
	parent.children = append(parent.children, n)
	n.parent = parent
	p.lastNode = nil
}

func (p *parser) domText(s string) {
	if p.lastNode != nil && p.lastNode.typ == nodeText {
		p.lastNode.data.WriteString(s)
		return
	}
	n := &node{typ: nodeText}
	n.data.WriteString(s)
	p.addNode(n)
	p.lastNode = n
}

func (p *parser) domOpenTag(name string, attribs map[string]string) {
	typ := nodeTag
	if name == "script" || name == "style" {
		typ = nodeScript
	}
	n := &node{typ: typ, name: name, attribs: attribs}
	p.addNode(n)
	p.tagStack = append(p.tagStack, n)
}

func (p *parser) domCloseTag() {
	p.lastNode = nil
	if len(p.tagStack) > 0 {
		p.tagStack = p.tagStack[:len(p.tagStack)-1]
	}
	// mehr Schliessungen als Oeffnungen (angefangenes Tag am Ende): der Stapel ist dann leer, es folgt nichts mehr
	if len(p.tagStack) == 0 {
		p.tagStack = []*node{p.root}
	}
}

func (p *parser) domComment() {
	if p.lastNode != nil && p.lastNode.typ == nodeOther && p.lastNode.name == "#comment" {
		return
	}
	n := &node{typ: nodeOther, name: "#comment"}
	p.addNode(n)
	p.lastNode = n
}

// --- Parser

// textEntity haengt ein Zeichen aus einer Entitaet an; Ersatzzeichenpaare (Entitaeten ausserhalb der BMP)
// kommen in zwei Haelften.
func appendCodePoint(b *strings.Builder, pend *rune, cp rune) {
	if cp >= 0xD800 && cp <= 0xDBFF {
		if *pend != 0 {
			b.WriteRune(utf8.RuneError)
		}
		*pend = cp
		return
	}
	if cp >= 0xDC00 && cp <= 0xDFFF && *pend != 0 {
		b.WriteRune(((*pend - 0xD800) << 10) + (cp - 0xDC00) + 0x10000)
		*pend = 0
		return
	}
	if *pend != 0 {
		b.WriteRune(utf8.RuneError)
		*pend = 0
	}
	b.WriteRune(cp)
}

func (p *parser) ontext(start, end int) {
	p.flushPending()
	if start < 0 {
		// htmlparser2 meldet am Ende angefangene Tags mit Start -1, und slice(-1) ist in JavaScript das letzte Zeichen
		r, _ := utf8.DecodeLastRuneInString(p.in[:end])
		if r >= 0x10000 {
			r = utf8.RuneError
		}
		p.domText(string(r))
		return
	}
	p.domText(p.in[start:end])
}

func (p *parser) flushPending() {
	if p.pendHigh != 0 {
		p.pendHigh = 0
		p.domText(string(utf8.RuneError))
	}
}

func (p *parser) ontextentity(cp rune, _ int) {
	var b strings.Builder
	pend := p.pendHigh
	appendCodePoint(&b, &pend, cp)
	p.pendHigh = pend
	if b.Len() > 0 {
		p.domText(b.String())
	}
}

func isVoid(name string) bool { return voidElements[name] }

func (p *parser) onopentagname(start, end int) {
	p.flushPending()
	p.emitOpenTag(strings.ToLower(p.in[start:end]))
}

func (p *parser) unshift(name string) { p.stack = append([]string{name}, p.stack...) }

func (p *parser) shift() string {
	n := p.stack[0]
	p.stack = p.stack[1:]
	return n
}

func (p *parser) emitOpenTag(name string) {
	p.tagname = name
	if impl := openImpliesClose[name]; impl != nil {
		for len(p.stack) > 0 && impl[p.stack[0]] {
			p.shift()
			p.domCloseTag()
		}
	}
	if !isVoid(name) {
		p.unshift(name)
		if foreignContextElements[name] {
			p.foreignContext = append([]bool{true}, p.foreignContext...)
		} else if htmlIntegrationElements[name] {
			p.foreignContext = append([]bool{false}, p.foreignContext...)
		}
	}
	p.attribs = map[string]string{}
	p.attribsOpen = true
}

func (p *parser) endOpenTag() {
	if p.attribsOpen {
		p.domOpenTag(p.tagname, p.attribs)
		p.attribs = nil
		p.attribsOpen = false
	}
	if isVoid(p.tagname) {
		p.domCloseTag()
	}
	p.tagname = ""
}

func (p *parser) onopentagend(int) { p.endOpenTag() }

func (p *parser) onclosetag(start, end int) {
	p.flushPending()
	name := strings.ToLower(p.in[start:end])
	if foreignContextElements[name] || htmlIntegrationElements[name] {
		if len(p.foreignContext) > 0 {
			p.foreignContext = p.foreignContext[1:]
		}
	}
	if !isVoid(name) {
		pos := -1
		for i, n := range p.stack {
			if n == name {
				pos = i
				break
			}
		}
		if pos != -1 {
			for i := 0; i <= pos; i++ {
				p.shift()
				p.domCloseTag()
			}
		} else if name == "p" {
			p.emitOpenTag("p")
			p.closeCurrentTag()
		}
	} else if name == "br" {
		p.domOpenTag("br", map[string]string{})
		p.domCloseTag()
	}
}

func (p *parser) onselfclosingtag(end int) {
	if len(p.foreignContext) > 0 && p.foreignContext[0] {
		p.closeCurrentTag()
	} else {
		p.onopentagend(end)
	}
}

func (p *parser) closeCurrentTag() {
	name := p.tagname
	p.endOpenTag()
	if len(p.stack) > 0 && p.stack[0] == name {
		p.domCloseTag()
		p.shift()
	}
}

func (p *parser) onattribname(start, end int) {
	p.attribname = strings.ToLower(p.in[start:end])
}

func (p *parser) onattribdata(start, end int) {
	p.attribvalue.WriteString(p.in[start:end])
}

func (p *parser) onattribentity(cp rune) {
	appendCodePoint(&p.attribvalue, &p.attribPend, cp)
}

func (p *parser) onattribend(_ quoteType, _ int) {
	if p.attribPend != 0 {
		p.attribvalue.WriteRune(utf8.RuneError)
		p.attribPend = 0
	}
	if p.attribs != nil {
		if _, ok := p.attribs[p.attribname]; !ok {
			p.attribs[p.attribname] = p.attribvalue.String()
		}
	}
	p.attribvalue.Reset()
}

func (p *parser) ondeclaration(int, int)           { p.flushPending(); p.lastNodeOther() }
func (p *parser) onprocessinginstruction(int, int) { p.flushPending(); p.lastNodeOther() }

func (p *parser) lastNodeOther() { p.addNode(&node{typ: nodeOther, name: "#directive"}) }

func (p *parser) oncomment(int, int, int) {
	p.flushPending()
	p.domComment()
	p.lastNode = nil
}

func (p *parser) oncdata(int, int, int) {
	p.flushPending()
	p.domComment()
	p.lastNode = nil
}

func (p *parser) onend() {
	p.flushPending()
	for range p.stack {
		p.domCloseTag()
	}
}
