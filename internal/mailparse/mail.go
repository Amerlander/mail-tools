// Package mailparse liest Mails wie mailparser (simpleParser) in Node: dieselben Kopfzeilen, Adressen, dasselbe
// Datum, derselbe Text (bei reinen HTML-Mails ueber html-to-text, siehe htmltext) und dieselben Anhaenge. Es ersetzt
// mailparser in Sorter, Backup, Nachsortieren und Suche. Abweichungen, die bewusst bleiben, stehen im Plan
// (docs/plan/go-portierung-plan.md, W4).
package mailparse

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dlclark/regexp2"

	"mail-tools/internal/mailparse/htmltext"
)

// Options wie die Optionen von simpleParser, soweit die Aufrufer sie setzen
type Options struct {
	SkipHTMLToText       bool // skipHtmlToText
	SkipImageLinks       bool // skipImageLinks: cid:-Verweise im HTML nicht durch data:-URLs ersetzen
	MaxHTMLLengthToParse int  // maxHtmlLengthToParse (0 = keine Grenze wie in mailparser)
	// Location fuer Datumsangaben ohne Zeitzone (Standard: time.Local wie Node)
	Location *time.Location
	// Now fuer ungueltige Datumsangaben (mailparser nimmt dann new Date()); Standard: time.Now
	Now func() time.Time
}

// AddressList wie mail.from: die Adressen und der Text dazu. Steht die Kopfzeile mehrfach da (To, Cc, Bcc), ist
// mail.to in mailparser eine Liste solcher Objekte (dann ohne value und text); Lists haelt sie, Value und Text
// sind hier zusammengelegt.
type AddressList struct {
	Value []*Address     `json:"value"`
	Text  string         `json:"text"`
	Lists []*AddressList `json:"-"`
	multi bool
}

// Attachment wie ein Eintrag in mail.attachments
type Attachment struct {
	Filename           string
	ContentType        string
	ContentDisposition string
	ContentID          string
	CID                string
	Related            bool
	Content            []byte
	Headers            *Headers
}

// Size wie attachment.size
func (a *Attachment) Size() int { return len(a.Content) }

// Mail wie das Ergebnis von simpleParser
type Mail struct {
	Headers    *Headers
	Subject    string
	HasSubject bool
	MessageID  string
	InReplyTo  string
	References []string
	// Date: Datum aus der Kopfzeile; fehlt sie, ist HasDate false. Ist sie ungueltig, setzt mailparser die
	// aktuelle Zeit (DateInvalid).
	Date        time.Time
	HasDate     bool
	DateInvalid bool
	From        *AddressList
	To          *AddressList
	Cc          *AddressList
	Bcc         *AddressList
	ReplyTo     *AddressList
	Text        string
	HasText     bool
	HTML        string
	HasHTML     bool
	// TextConversionError: HTML liess sich nicht in Text wandeln (Text bleibt leer)
	TextConversionError error
	Attachments         []*Attachment

	endsInText bool // the source ends in a text, or before the first one: of the beginning of a mail there may be more text to come
}

const maxHTMLNestingDepth = 1000

// Parse wie simpleParser(raw, options)
func Parse(raw []byte, opt Options) (*Mail, error) {
	if opt.Location == nil {
		opt.Location = time.Local
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	root, err := split(raw)
	if err != nil {
		return nil, err
	}
	p := &parser{opt: opt}
	p.build(root, nil)
	m := &Mail{Headers: p.rootHeaders}
	p.fillHeaders(m)
	p.textContent(m)
	m.Attachments = p.attachments
	last := root
	for len(last.children) > 0 {
		last = last.children[len(last.children)-1]
	}
	// Without a body the source ends within the headers of that part: its type may be cut off too
	m.endsInText = !m.HasText && !m.HasHTML || last.multipart != "" || textTypes[last.contentType] || len(last.body) == 0
	if m.HasHTML && !opt.SkipImageLinks {
		m.HTML = p.updateImageLinks(m.HTML)
	}
	return m, nil
}

type pnode struct {
	m           *mimeNode
	headers     *Headers
	contentType string
	disposition string
	isAttach    bool
	root        bool
	showMeta    bool
	textContent string
	hasContent  bool
	children    []*pnode
	parent      *pnode
}

type parser struct {
	opt         Options
	rootHeaders *Headers
	hasText     bool
	hasHTML     bool
	attachments []*Attachment
	tree        *pnode
}

var textTypes = map[string]bool{"text/plain": true, "text/html": true, "message/delivery-status": true}

// build wie createNode und processChunk fuer jeden Teil, in der Reihenfolge von mailsplit
func (p *parser) build(n *mimeNode, parent *pnode) {
	if !n.emitted {
		return
	}
	pn := &pnode{m: n, parent: parent, root: parent == nil}
	pn.headers = p.processHeaders(n.lines)
	pn.contentType = n.contentType
	if pn.contentType == "" && pn.root {
		pn.contentType = "text/plain"
	}
	if parent == nil {
		p.tree = pn
		p.rootHeaders = pn.headers
	} else {
		parent.children = append(parent.children, pn)
	}
	multipart := strings.HasPrefix(strings.ToLower(pn.contentType), "multipart/")
	if !multipart {
		disp := n.disposition
		if disp != "" && disp != "attachment" && disp != "inline" {
			disp = "attachment"
		}
		if disp == "" && !textTypes[pn.contentType] {
			pn.disposition = "attachment"
		} else if disp != "" {
			pn.disposition = disp
		} else {
			pn.disposition = "inline"
		}
		pn.isAttach = !textTypes[pn.contentType] || pn.disposition != "inline"
	}
	skip := n.contentType == "message/rfc822" && n.messageNode
	if !skip {
		if n.parent != nil && n.parent.contentType == "message/rfc822" {
			pn.showMeta = true
		}
		if !multipart {
			if pn.isAttach {
				p.addAttachment(pn)
			} else if pn.disposition == "inline" {
				p.readText(pn)
			}
		}
	}
	for _, c := range n.children {
		p.build(c, pn)
	}
}

// decodeTransfer: Transferkodierung wie der Decoder von mailsplit, in denselben Stuecken
func decodeTransfer(n *mimeNode) []byte {
	switch n.encoding {
	case "base64":
		var d base64Decoder
		for _, c := range n.body {
			d.write(c)
		}
		return d.end()
	case "quoted-printable":
		var all []byte
		for _, c := range n.body {
			all = append(all, c...)
		}
		if len(all) == 0 {
			return nil
		}
		return decodeQP(all)
	}
	var all []byte
	for _, c := range n.body {
		all = append(all, c...)
	}
	return all
}

var reRelated = "multipart/related"

func (p *parser) addAttachment(pn *pnode) {
	n := pn.m
	ct := pn.contentType
	if ct == "application/octet-stream" && n.filename != "" {
		ct = detectMimeType(n.filename)
	}
	a := &Attachment{ContentType: ct, ContentDisposition: n.disposition, Filename: n.filename, Headers: pn.headers}
	if v := pn.headers.first("content-id"); v != nil {
		a.ContentID = v.Str
		a.CID = strings.TrimFunc(strings.TrimSuffix(strings.TrimPrefix(jsTrim(a.ContentID), "<"), ">"), isJSSpace)
		for par := pn.parent; par != nil; par = par.parent {
			if par.contentType == reRelated {
				a.Related = true
			}
		}
	}
	a.Content = decodeTransfer(n)
	if a.Content == nil {
		a.Content = []byte{}
	}
	p.attachments = append(p.attachments, a)
}

var reLineBreak = regexp2.MustCompile(`\r?\n`, regexp2.ECMAScript)

func (p *parser) readText(pn *pnode) {
	n := pn.m
	switch pn.contentType {
	case "text/plain", "message/delivery-status":
		p.hasText = true
	case "text/html":
		p.hasHTML = true
	}
	data := decodeTransfer(n)
	if n.flowed {
		data = decodeFlowed(data, n.delSp)
	}
	cs := "utf-8"
	if n.hasCharset {
		cs = n.charset
	}
	s := decodeBody(data, cs)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	pn.textContent = s
	pn.hasContent = true
}

// textContent wie getTextContent: Text- und HTML-Teile in Baumreihenfolge
func (p *parser) textContent(m *Mail) {
	var text, html []string
	var convErr error
	var walk func(alternative bool, n *pnode)
	walk = func(alternative bool, n *pnode) {
		if n.showMeta {
			if p.hasHTML {
				html = append(html, p.metaHTML(n))
			}
			if p.hasText {
				text = append(text, p.metaText(n))
			}
		}
		if n.textContent != "" {
			switch n.contentType {
			case "text/plain", "message/delivery-status":
				text = append(text, n.textContent)
				if !alternative && p.hasHTML {
					html = append(html, "")
				}
			case "text/html":
				if (!alternative && p.hasText) || (n.root && !p.hasText) {
					if p.opt.SkipHTMLToText {
						text = append(text, "")
					} else {
						var err error
						switch {
						case p.opt.MaxHTMLLengthToParse > 0 && utf16Len(n.textContent) > p.opt.MaxHTMLLengthToParse:
							err = fmt.Errorf("HTML too long for parsing %d bytes", utf16Len(n.textContent))
						case exceedsHTMLNestingDepth(n.textContent, maxHTMLNestingDepth):
							err = fmt.Errorf("HTML nested deeper than %d levels", maxHTMLNestingDepth)
						default:
							t, cerr := htmltext.Convert(n.textContent)
							if cerr != nil {
								err = errors.Join(errors.New("Failed to parse HTML"), cerr)
							} else {
								text = append(text, t)
							}
						}
						if err != nil {
							text = append(text, "")
							if convErr == nil {
								convErr = err
							}
						}
					}
				}
				html = append(html, n.textContent)
			}
		}
		alternative = alternative || n.contentType == "multipart/alternative"
		for _, c := range n.children {
			walk(alternative, c)
		}
	}
	if p.tree != nil {
		walk(false, p.tree)
	}
	if len(html) > 0 {
		m.HTML, m.HasHTML = strings.Join(html, "<br/>\n"), true
	}
	if len(text) > 0 {
		m.Text, m.HasText = strings.Join(text, "\n"), true
	}
	m.TextConversionError = convErr
}

var metaKeys = []string{"From", "Subject", "Date", "To", "Cc", "Bcc"}

func (p *parser) metaEntries(n *pnode) [][2]string {
	var out [][2]string
	for _, k := range metaKeys {
		vals := n.headers.Get(strings.ToLower(k))
		if len(vals) == 0 {
			continue
		}
		v := vals[len(vals)-1]
		var s string
		switch k {
		case "From", "To", "Cc", "Bcc":
			if v.Addr == nil {
				continue
			}
			s = v.Addr.Text
		case "Date":
			s = jsUTCString(v.Date)
		default:
			s = v.Str
			if s == "" {
				continue
			}
		}
		out = append(out, [2]string{k, s})
	}
	return out
}

func (p *parser) metaText(n *pnode) string {
	var lines []string
	for _, e := range p.metaEntries(n) {
		lines = append(lines, e[0]+": "+e[1])
	}
	return "\n" + strings.Join(lines, "\n") + "\n"
}

// metaHTML: die Tabelle, die mailparser vor eine eingebettete Mail ins HTML setzt (nur fuer HTML-Aufrufer)
func (p *parser) metaHTML(n *pnode) string {
	var rows []string
	for _, e := range p.metaEntries(n) {
		v := heEncode(e[1])
		if e[0] == "Subject" {
			v = "<strong>" + v + "</strong>"
		}
		rows = append(rows, `<tr><td class="mp_head_key">`+heEncode(e[0])+`:</td><td class="mp_head_value">`+v+`<td></tr>`)
	}
	return `<table class="mp_head">` + strings.Join(rows, "\n") + `<table>`
}

func heEncode(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;", "`", "&#x60;")
	return r.Replace(s)
}

// jsUTCString wie Date#toUTCString
func jsUTCString(t time.Time) string {
	return t.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")
}

var reCidLink = regexp2.MustCompile(`\bcid:([^'"\s]{1,256})`, regexp2.ECMAScript)

const maxInlinedImagesSize = 20 * 1024 * 1024

// updateImageLinks wie in simpleParser ohne skipImageLinks: cid:-Verweise auf Bilder werden data:-URLs
func (p *parser) updateImageLinks(html string) string {
	urls := map[string]string{}
	find := func(cid string) *Attachment {
		for _, a := range p.attachments {
			if a.CID == cid && isImageType(a.ContentType) {
				return a
			}
		}
		return nil
	}
	inlined := 0
	return replaceFunc(reCidLink, html, func(m *regexp2.Match) string {
		cid := group(m, 1)
		url, ok := urls[cid]
		if !ok {
			if a := find(cid); a != nil {
				url = "data:" + a.ContentType + ";base64," + base64.StdEncoding.EncodeToString(a.Content)
			}
			urls[cid] = url
		}
		if url == "" || inlined+utf16Len(url) > maxInlinedImagesSize {
			return m.String()
		}
		inlined += utf16Len(url)
		return url
	})
}

// isImageType wie /^image\/[\w]+$/i
func isImageType(ct string) bool {
	l := strings.ToLower(ct)
	if !strings.HasPrefix(l, "image/") || len(l) == len("image/") {
		return false
	}
	for _, c := range l[len("image/"):] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// --- Verschachtelungstiefe wie exceedsHtmlNestingDepth in mailparser

var htmlVoid = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}

var htmlImpliedEnd = map[string]bool{"p": true, "li": true, "dt": true, "dd": true, "option": true, "optgroup": true,
	"tr": true, "td": true, "th": true, "thead": true, "tbody": true, "tfoot": true, "rt": true, "rp": true}

func isTagNameChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == ':' || c == '_'
}

func exceedsHTMLNestingDepth(html string, maxDepth int) bool {
	var stack []string
	open := map[string]int{}
	i := strings.IndexByte(html, '<')
	for i >= 0 {
		pos := i + 1
		if strings.HasPrefix(html[pos:], "!--") {
			end := strings.Index(html[pos+3:], "-->")
			if end < 0 {
				return false
			}
			end += pos + 3
			next := strings.IndexByte(html[end+3:], '<')
			if next < 0 {
				return false
			}
			i = next + end + 3
			continue
		}
		closing := pos < len(html) && html[pos] == '/'
		if closing {
			pos++
		}
		start := pos
		for pos < len(html) && isTagNameChar(html[pos]) {
			pos++
		}
		if pos == start {
			next := strings.IndexByte(html[pos:], '<')
			if next < 0 {
				return false
			}
			i = next + pos
			continue
		}
		name := strings.ToLower(html[start:pos])
		end := strings.IndexByte(html[pos:], '>')
		if end < 0 {
			break
		}
		end += pos
		if !htmlVoid[name] && !htmlImpliedEnd[name] {
			if !closing {
				stack = append(stack, name)
				open[name]++
				if len(stack) > maxDepth {
					return true
				}
			} else if open[name] > 0 {
				for {
					popped := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					open[popped]--
					if popped == name {
						break
					}
				}
			}
		}
		next := strings.IndexByte(html[end+1:], '<')
		if next < 0 {
			return false
		}
		i = next + end + 1
	}
	return false
}
