package search

import (
	"regexp"
	"strconv"
	"strings"

	"mail-tools/internal/filetext"
	"mail-tools/internal/mailparse"
)

// Datensatz einer .eml fuer den Index, wie extractRecord in packages/search/src/parse.js.

// BodyMax: so viele Zeichen Mailtext kommen in den Index
const BodyMax = 30_000

const htmlMax = 2_000_000

// Record wie der Datensatz von extractRecord
type Record struct {
	MsgID      *string    `json:"msgid"`
	Subject    string     `json:"subject"`
	SenderName string     `json:"senderName"`
	SenderAddr string     `json:"senderAddr"`
	Recipients string     `json:"recipients"`
	DateTs     *int64     `json:"dateTs"`
	HasAtt     int        `json:"hasAtt"`
	Body       string     `json:"body"`
	fts        *ftsRow    // gefaltete Spalten fuer fts (ftsTexts), schon beim Lesen berechnet
	note       int        // whether the sender is confirmed (Judge.note)
	unsub      int        // what the mail offers for unsubscribing (unsubOf)
	unchecked  bool       // new, and nobody has checked its sender yet: checkSenders does
	files      []fileName // the attachments
}

var reAngle = regexp.MustCompile(`<([^>]*)>`)

// NormalizeMessageID wie normalizeMessageId: ohne <>, kleingeschrieben; nil fuer leer
func NormalizeMessageID(raw string) *string {
	s := jsTrim(raw)
	if m := reAngle.FindStringSubmatch(s); m != nil {
		s = m[1]
	} else {
		parts := jsSpaces.Split(s, -1)
		s = parts[0]
	}
	s = strings.ToLower(jsTrim(s))
	if s == "" {
		return nil
	}
	return &s
}

var (
	reHTMLScript = regexp.MustCompile(`(?i)<(script|style|head)`)
	reHTMLBlock  = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h\d)>`)
	reHTMLTag    = regexp.MustCompile(`<[^>]+>`)
	reDecEntity  = regexp.MustCompile(`&#(\d+);`)
	jsSpaces     = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+`)
)

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// removeSpecial wie .replace(/<(script|style|head)[\s\S]*?<\/\1\s*>/gi, ' ')
func removeSpecial(s string) string {
	lower := strings.ToLower(s)
	var sb strings.Builder
	i := 0
	for {
		loc := reHTMLScript.FindStringSubmatchIndex(s[i:])
		if loc == nil {
			break
		}
		start, name := i+loc[0], lower[i+loc[2]:i+loc[3]]
		rest := lower[start+1+len(name):]
		end := -1
		for k := 0; k < len(rest); {
			j := strings.Index(rest[k:], "</"+name)
			if j < 0 {
				break
			}
			j += k
			p := j + 2 + len(name)
			for p < len(rest) && strings.ContainsRune(" \t\n\v\f\r", rune(rest[p])) {
				p++
			}
			if p < len(rest) && rest[p] == '>' {
				end = start + 1 + len(name) + p + 1
				break
			}
			k = j + 1
		}
		if end < 0 {
			sb.WriteString(s[i : start+1])
			i = start + 1
			continue
		}
		sb.WriteString(s[i:start])
		sb.WriteByte(' ')
		i = end
	}
	sb.WriteString(s[i:])
	return sb.String()
}

// htmlToPlain wie in parse.js (nur Rueckfall, wenn mailparser keinen Text liefert)
func htmlToPlain(html string) string {
	s := cutUTF16(html, htmlMax)
	s = removeSpecial(s)
	s = reHTMLBlock.ReplaceAllString(s, "\n")
	s = reHTMLTag.ReplaceAllString(s, " ")
	for _, r := range []struct{ re, to string }{{"(?i)&nbsp;", " "}, {"(?i)&amp;", "&"}, {"(?i)&lt;", "<"}, {"(?i)&gt;", ">"}, {"(?i)&quot;", `"`}, {"(?i)&#39;", "'"}} {
		s = regexp.MustCompile(r.re).ReplaceAllString(s, r.to)
	}
	return reDecEntity.ReplaceAllStringFunc(s, func(m string) string {
		n, err := strconv.ParseInt(m[2:len(m)-1], 10, 64)
		if err != nil || n > 0x10FFFF {
			return " "
		}
		if n >= 0xD800 && n <= 0xDFFF {
			return "�"
		}
		return string(rune(n))
	})
}

func cutUTF16(s string, n int) string {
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

func addressTexts(l *mailparse.AddressList) []string {
	if l == nil || l.Lists != nil {
		return nil // mehrfache Kopfzeile: in mailparser ein Array ohne value
	}
	var out []string
	for _, a := range l.Value {
		var s string
		switch {
		case a.Name != "" && a.Address != "":
			s = a.Name + " <" + a.Address + ">"
		case a.Address != "":
			s = a.Address
		default:
			s = a.Name
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// HasRealAttachment wie hasRealAttachment: ein Anhang, der kein eingebettetes Bild einer HTML-Mail ist
func HasRealAttachment(atts []*mailparse.Attachment) bool {
	for _, a := range atts {
		if (!a.Related && a.ContentDisposition != "inline") || a.ContentDisposition == "attachment" {
			return true
		}
	}
	return false
}

// firstFrom: name and address (lower case) of the sender, empty if From is missing or there several times.
func firstFrom(m *mailparse.Mail) (name, address string) {
	if m.From == nil || m.From.Lists != nil || len(m.From.Value) == 0 {
		return "", ""
	}
	f := m.From.Value[0]
	return jsTrim(f.Name), strings.ToLower(jsTrim(f.Address))
}

// ExtractRecord wie extractRecord(source)
func ExtractRecord(raw []byte) (*Record, error) {
	m, err := mailparse.Parse(raw, mailparse.Options{SkipImageLinks: true, MaxHTMLLengthToParse: htmlMax})
	if err != nil {
		return nil, err
	}
	text := m.Text
	if jsTrim(text) == "" && m.HasHTML && m.HTML != "" {
		text = htmlToPlain(m.HTML)
	}
	body := cutUTF16(jsTrim(jsSpaces.ReplaceAllString(text, " ")), BodyMax)
	r := &Record{
		Subject: jsTrim(jsSpaces.ReplaceAllString(m.Subject, " ")),
		Body:    body,
	}
	if m.MessageID != "" {
		r.MsgID = NormalizeMessageID(m.MessageID)
	}
	r.SenderName, r.SenderAddr = firstFrom(m)
	var rec []string
	rec = append(rec, addressTexts(m.To)...)
	rec = append(rec, addressTexts(m.Cc)...)
	rec = append(rec, addressTexts(m.Bcc)...)
	r.Recipients = strings.Join(rec, ", ")
	if m.HasDate {
		ts := m.Date.UnixMilli()
		r.DateTs = &ts
	}
	if HasRealAttachment(m.Attachments) {
		r.HasAtt = 1
	}
	for _, a := range filesOf(m) {
		name := jsTrim(jsSpaces.ReplaceAllString(a.Filename, " "))
		r.files = append(r.files, fileName{cutUTF16(name, 200), filetext.KindOf(a.Filename, a.ContentType)})
	}
	return r, nil
}
