package search

import (
	"encoding/base64"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// Vorschau einer Mail: .eml auf Anfrage parsen, HTML streng bereinigen, Pfade gegen den Datenordner pruefen.
// Wie packages/search/src/message.js; statt sanitize-html bereinigt bluemonday mit denselben Regeln.

const (
	cidMax  = 512 * 1024
	TextMax = 200_000
)

var (
	reDots   = regexp.MustCompile(`^\.+$`)
	reBadSeg = regexp.MustCompile(`[\\:\x00]`)
)

// ResolveEml: absoluten Pfad einer .eml aus Datenbankwerten bilden und pruefen: nur unterhalb von
// <dataDir>/<konto>/, keine ".."/leeren Segmente, Endung .eml, auch nach Aufloesen von Verknuepfungen im
// Datenordner. "" = abgelehnt.
func ResolveEml(dataDir, account, emlRel string) string {
	if !KontoRE.MatchString(account) || reDots.MatchString(account) {
		return ""
	}
	if emlRel == "" || jsLen(emlRel) > 4096 {
		return ""
	}
	segs := strings.Split(emlRel, "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." || reBadSeg.MatchString(s) {
			return ""
		}
	}
	if !strings.HasSuffix(rules.JSLower(segs[len(segs)-1]), ".eml") {
		return ""
	}
	root, err := filepath.Abs(filepath.Join(dataDir, account))
	if err != nil {
		return ""
	}
	abs := filepath.Join(append([]string{root}, segs...)...)
	if !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return ""
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	realData, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return ""
	}
	if real, err = filepath.Abs(real); err != nil {
		return ""
	}
	if realData, err = filepath.Abs(realData); err != nil {
		return ""
	}
	if !strings.HasPrefix(real, realData+string(filepath.Separator)) {
		return ""
	}
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return real
}

// ParseMessageFile wie parseMessageFile
func ParseMessageFile(file string) (*mailparse.Mail, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return parseMessage(raw)
}

func parseMessage(raw []byte) (*mailparse.Mail, error) {
	return mailparse.Parse(raw, mailparse.Options{SkipImageLinks: true, MaxHTMLLengthToParse: 5_000_000})
}

var allowedTags = []string{"a", "abbr", "address", "article", "aside", "b", "bdi", "bdo", "big", "blockquote", "br", "caption", "center", "cite", "code",
	"col", "colgroup", "dd", "del", "details", "dfn", "div", "dl", "dt", "em", "figcaption", "figure", "font", "footer", "h1", "h2", "h3", "h4",
	"h5", "h6", "header", "hr", "i", "img", "ins", "kbd", "li", "main", "mark", "ol", "p", "pre", "q", "s", "samp", "section", "small", "span",
	"strike", "strong", "style", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th", "thead", "time", "tr", "tt", "u", "ul", "var", "wbr"}

var allgemeineAttrs = []string{"style", "class", "align", "valign", "width", "height", "bgcolor", "color", "dir", "lang", "title", "border",
	"cellpadding", "cellspacing", "colspan", "rowspan", "face", "size", "nowrap", "scope", "start", "type"}

// Inhalt dieser Elemente faellt weg (nonTextTags)
var nonTextTags = []string{"script", "textarea", "option", "noscript", "title", "object", "embed", "iframe", "frameset", "svg", "math", "template", "select", "button"}

var allowedTagSet = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range allowedTags {
		m[t] = true
	}
	return m
}()

// policy: dieselbe Allowlist wie sanitize-html in message.js. <style> ist erlaubt (allowVulnerableTags); die CSP
// des Rahmens blockiert jedes Nachladen und jedes Script. Links nur http/https/mailto oder relativ, Bilder nur
// data:image/... (und https mit images). Die Umformungen (transformTags) erledigt vorher transform.
var policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements(allowedTags...)
	p.AllowNoAttrs().OnElements(allowedTags...)
	p.AllowAttrs(allgemeineAttrs...).Globally()
	p.AllowAttrs("href", "name", "target", "rel").OnElements("a")
	p.AllowAttrs("src", "alt", "width", "height").OnElements("img")
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(true)
	p.AllowURLSchemes("http", "https", "mailto")
	p.AllowURLSchemeWithCustomPolicy("data", func(u *url.URL) bool { return strings.HasPrefix(strings.ToLower(u.Opaque), "image/") })
	p.SkipElementsContent(nonTextTags...)
	p.AllowUnsafe(true) // nur fuer <style>; script ist nicht erlaubt
	return p
}()

// Entfernte Ressourcen in CSS (url(...) mit http(s) oder //, @import) unschaedlich machen
var (
	reRemoteURL = regexp.MustCompile(`(?i)url\([` + jsSpaceClass + `]*(['"]?)[` + jsSpaceClass + `]*(?:https?:|//)[^)]*\)`)
	reImport    = regexp.MustCompile(`(?i)@import[^;]*;?`)
)

// NeutralizeCSS wie neutralizeCss
func NeutralizeCSS(css string) string {
	return reRemoteURL.ReplaceAllString(reImport.ReplaceAllString(css, ""), "none")
}

// cleanHref wie in launder: Zeichen <= 0x20 und HTML-Kommentare entfernen
func cleanHref(href string) string {
	href = strings.Map(func(r rune) rune {
		if r <= 0x20 {
			return -1
		}
		return r
	}, href)
	for {
		i := strings.Index(href, "<!--")
		if i < 0 {
			break
		}
		j := strings.Index(href[i+4:], "-->")
		if j < 0 {
			break
		}
		href = href[:i] + href[i+4+j+3:]
	}
	return href
}

var (
	reScheme   = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9.\-+]*):`)
	reProtoRel = regexp.MustCompile(`^[/\\]{2}`)
)

// naughtyHref wie naughtyHref in sanitize-html (allowProtocolRelative: false)
func naughtyHref(href string, schemes []string) bool {
	href = cleanHref(href)
	m := reScheme.FindStringSubmatch(href)
	if m == nil {
		return reProtoRel.MatchString(href)
	}
	scheme := strings.ToLower(m[1])
	for _, s := range schemes {
		if s == scheme {
			return false
		}
	}
	return true
}

var (
	reCid     = regexp.MustCompile(`(?i)^cid:`)
	reRemote  = regexp.MustCompile(`(?i)^(https?:)?//`)
	reHTTP    = regexp.MustCompile(`(?i)^http:`)
	reDataImg = regexp.MustCompile(`(?i)^data:image/`)
)

func attrIndex(attrs []html.Attribute, key string) int {
	for i, a := range attrs {
		if a.Key == key && a.Namespace == "" {
			return i
		}
	}
	return -1
}

func setAttr(attrs []html.Attribute, key, val string) []html.Attribute {
	if i := attrIndex(attrs, key); i >= 0 {
		attrs[i].Val = val
		return attrs
	}
	return append(attrs, html.Attribute{Key: key, Val: val})
}

func delAttr(attrs []html.Attribute, key string) []html.Attribute {
	out := attrs[:0]
	for _, a := range attrs {
		if a.Key != key {
			out = append(out, a)
		}
	}
	return out
}

// firstAttrs: doppelte Attribute weglassen, das erste gilt (wie htmlparser2 und Browser)
func firstAttrs(attrs []html.Attribute) []html.Attribute {
	seen := map[string]bool{}
	out := attrs[:0]
	for _, a := range attrs {
		if !seen[a.Key] {
			seen[a.Key] = true
			out = append(out, a)
		}
	}
	return out
}

// transform: die Umformungen von sanitize-html vor bluemonday, auf den Tokens von golang.org/x/net/html
// (derselbe Tokenizer wie in bluemonday): Links bekommen rel/target, Bilder cid -> data:, Remote-Bilder nur mit
// images, href/src mit unerlaubtem Schema fallen weg, CSS in style-Attributen und <style> wird entschaerft.
func transform(src string, images bool, cid map[string]string) (string, int) {
	blocked := 0
	css := func(s string, count bool) string {
		if images {
			return reImport.ReplaceAllString(s, "")
		}
		if count {
			blocked += len(reRemoteURL.FindAllStringIndex(s, -1))
		}
		return NeutralizeCSS(s)
	}
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	inStyle := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() != io.EOF {
				b.Write(z.Raw())
			}
			break
		}
		raw := string(z.Raw())
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if tt == html.StartTagToken {
				inStyle = t.Data == "style"
			}
			t.Attr = firstAttrs(t.Attr)
			changed := false
			if i := attrIndex(t.Attr, "style"); i >= 0 {
				t.Attr[i].Val = css(t.Attr[i].Val, allowedTagSet[t.Data])
				changed = true
			}
			switch t.Data {
			case "a":
				t.Attr = setAttr(setAttr(t.Attr, "rel", "noopener noreferrer"), "target", "_blank")
				if i := attrIndex(t.Attr, "href"); i >= 0 && naughtyHref(t.Attr[i].Val, []string{"http", "https", "mailto"}) {
					t.Attr = delAttr(t.Attr, "href")
				}
				changed = true
			case "img":
				s := ""
				if i := attrIndex(t.Attr, "src"); i >= 0 {
					s = jsTrim(t.Attr[i].Val)
				}
				switch {
				case reCid.MatchString(s):
					key := strings.TrimSuffix(strings.TrimPrefix(s[4:], "<"), ">")
					if data, ok := cid[rules.JSLower(key)]; ok {
						t.Attr = setAttr(t.Attr, "src", data)
					} else {
						t.Attr = delAttr(t.Attr, "src")
					}
				case reRemote.MatchString(s):
					if !images || reHTTP.MatchString(s) || strings.HasPrefix(s, "//") {
						t.Attr = delAttr(t.Attr, "src")
						blocked++
						if i := attrIndex(t.Attr, "alt"); i < 0 {
							t.Attr = append(t.Attr, html.Attribute{Key: "alt"})
						}
					}
				case !reDataImg.MatchString(s):
					t.Attr = delAttr(t.Attr, "src")
				}
				schemes := []string{"data"}
				if images {
					schemes = append(schemes, "https")
				}
				if i := attrIndex(t.Attr, "src"); i >= 0 && naughtyHref(t.Attr[i].Val, schemes) {
					t.Attr = delAttr(t.Attr, "src")
				}
				changed = true
			}
			if changed {
				b.WriteString(t.String())
			} else {
				b.WriteString(raw)
			}
		case html.EndTagToken:
			inStyle = false
			b.WriteString(raw)
		case html.TextToken:
			if inStyle {
				b.WriteString(css(raw, true))
			} else {
				b.WriteString(raw)
			}
		default:
			b.WriteString(raw)
		}
	}
	return b.String(), blocked
}

// SanitizeMailHTML wie sanitizeMailHtml: kein Script/iframe/object/form/Event-Attribut, Links nur
// http/https/mailto mit rel="noopener noreferrer" target="_blank", Remote-Bilder nur mit images,
// cid-Bilder als data:-URI. Liefert das HTML und die Zahl blockierter Bilder.
func SanitizeMailHTML(src string, images bool, cid map[string]string) (string, int) {
	t, blocked := transform(src, images, cid)
	return policy.Sanitize(t), blocked
}

// CidMap: cid-Bilder einer geparsten Mail als data:-URIs (nur kleine Bilder, kein SVG)
func CidMap(m *mailparse.Mail) map[string]string {
	out := map[string]string{}
	for _, a := range m.Attachments {
		ct := a.ContentType
		if a.CID == "" || !strings.HasPrefix(strings.ToLower(ct), "image/") || len(a.Content) == 0 || len(a.Content) > cidMax {
			continue
		}
		if strings.Contains(strings.ToLower(ct), "svg") { // SVG kann Script enthalten
			continue
		}
		out[rules.JSLower(a.CID)] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(a.Content)
	}
	return out
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

const rahmenCSS = `html{color-scheme:light}body{margin:12px 14px;font:14px/1.5 system-ui,"Segoe UI",sans-serif;color:#1d2330;background:#fff;overflow-wrap:anywhere}` +
	`img{max-width:100%;height:auto}table{max-width:100%}pre{white-space:pre-wrap}a{color:#2456d6}`

func hasHTML(m *mailparse.Mail) bool { return m.HasHTML && m.HTML != "" }

// BodyDocument: vollstaendiges HTML-Dokument fuer den abgesicherten Rahmen
func BodyDocument(m *mailparse.Mail, images bool) (string, int) {
	var inhalt string
	blocked := 0
	if hasHTML(m) {
		inhalt, blocked = SanitizeMailHTML(m.HTML, images, CidMap(m))
	} else {
		inhalt = "<pre>" + htmlEscaper.Replace(cutUTF16(m.Text, TextMax)) + "</pre>"
	}
	return `<!doctype html><html><head><meta charset="utf-8"><meta name="referrer" content="no-referrer"><style>` + rahmenCSS +
		`</style></head><body>` + inhalt + `</body></html>`, blocked
}

// FrameCSP: Content-Security-Policy fuer den Rahmen
func FrameCSP(images bool) string {
	img := "data:"
	if images {
		img += " https:"
	}
	return "default-src 'none'; img-src " + img + "; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
}

// PreviewHeaders: Kopfzeilen der Vorschau
type PreviewHeaders struct {
	From    string  `json:"from"`
	To      string  `json:"to"`
	Cc      string  `json:"cc"`
	Date    *string `json:"date"`
	Subject string  `json:"subject"`
}

// PreviewAttachment: ein Anhang in der Vorschau
type PreviewAttachment struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int    `json:"size"`
	Opens bool   `json:"opens,omitempty"` // the browser shows it, anything else it downloads
}

// Message wie die Rueckgabe von getMessage
type Message struct {
	ID            int64               `json:"id"`
	Account       string              `json:"account"`
	Folder        string              `json:"folder"`
	Dir           string              `json:"dir"`
	FileName      string              `json:"fileName"`
	Cold          bool                `json:"cold"` // only in the second copy of the backup
	Headers       PreviewHeaders      `json:"headers"`
	Text          string              `json:"text"`
	HasHTML       bool                `json:"hasHtml"`
	BlockedImages int                 `json:"blockedImages"`
	Attachments   []PreviewAttachment `json:"attachments"`
	Origin        *Origin             `json:"origin,omitempty"` // of a received mail (senders.go)
}

func addrText(l *mailparse.AddressList) string {
	if l == nil || l.Lists != nil { // mehrfache Kopfzeile: in mailparser ein Array ohne text
		return ""
	}
	return l.Text
}

// previewData: Vorschau-Daten (ohne HTML; das kommt ueber den Rahmen)
func previewData(m *mailparse.Mail, msg *Message) {
	msg.Attachments = []PreviewAttachment{}
	for _, f := range attachments(m) {
		msg.Attachments = append(msg.Attachments, f.listed)
	}
	if hasHTML(m) {
		_, msg.BlockedImages = SanitizeMailHTML(m.HTML, false, CidMap(m))
	}
	msg.Headers = PreviewHeaders{From: addrText(m.From), To: addrText(m.To), Cc: addrText(m.Cc), Subject: m.Subject}
	if m.HasDate {
		d := jsISO(m.Date.UnixMilli())
		msg.Headers.Date = d
	}
	msg.Text = cutUTF16(m.Text, TextMax)
	msg.HasHTML = hasHTML(m)
}
