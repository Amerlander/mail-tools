package mailparse

import (
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"mail-tools/internal/mailparse/htmltext"
	"mail-tools/internal/rules"
)

// Was die Node-Aufrufer von mailparser darueber hinaus tun: den Text fuer Inhaltsregeln bilden
// (sorter/src/body.js) und eine Mail aus den Kopfzeilen einer .eml lesen (backup/src/resort.js).

// BodyFetchBytes: so viele Bytes vom Anfang der Rohmail reichen fuer die Inhaltsregeln (wie BODY_FETCH_BYTES)
const BodyFetchBytes = 24_000

var (
	reBlockEnd = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|tr|h[1-6])>`)
	reTag      = regexp.MustCompile(`<[^>]+>`)
	reEntity   = regexp.MustCompile(`(?i)&(#\d+|#x[0-9a-f]+|[a-z]+);`)
)

var plainEntities = map[string]string{"nbsp": " ", "amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'"}

// removeScriptStyleHead wie .replace(/<(script|style|head)[\s\S]*?<\/\1>/gi, ' '): RE2 kennt keine
// Rueckverweise, deshalb wird zum oeffnenden Namen das naechste passende Ende gesucht.
func removeScriptStyleHead(s string) string {
	var sb strings.Builder
	lower := strings.ToLower(s)
	i := 0
	for i < len(s) {
		j := strings.Index(lower[i:], "<")
		if j < 0 {
			break
		}
		j += i
		name := ""
		for _, n := range []string{"script", "style", "head"} {
			if strings.HasPrefix(lower[j+1:], n) {
				name = n
				break
			}
		}
		if name == "" {
			sb.WriteString(s[i : j+1])
			i = j + 1
			continue
		}
		end := strings.Index(lower[j+1+len(name):], "</"+name+">")
		if end < 0 {
			sb.WriteString(s[i : j+1])
			i = j + 1
			continue
		}
		sb.WriteString(s[i:j])
		sb.WriteByte(' ')
		i = j + 1 + len(name) + end + len("</"+name+">")
	}
	sb.WriteString(s[i:])
	return sb.String()
}

// HTMLToPlain wie htmlToPlain in sorter/src/body.js (nur, wenn mailparser keinen Text liefert)
func HTMLToPlain(html string) string {
	s := removeScriptStyleHead(html)
	s = reBlockEnd.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, " ")
	return reEntity.ReplaceAllStringFunc(s, func(m string) string {
		e := m[1 : len(m)-1]
		if e[0] == '#' {
			var n int64
			var err error
			if e[1] == 'x' || e[1] == 'X' {
				n, err = strconv.ParseInt(e[2:], 16, 64)
			} else {
				n, err = strconv.ParseInt(e[1:], 10, 64)
			}
			if err == nil && n > 0 && n < 0x110000 {
				if n >= 0xD800 && n <= 0xDFFF {
					return "�"
				}
				return string(rune(n))
			}
			return " "
		}
		if v, ok := plainEntities[strings.ToLower(e)]; ok {
			return v
		}
		return m
	})
}

// cutUTF16 wie s.slice(0, n)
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

// Body is what content rules see of a mail beside its header.
type Body struct {
	Text     string
	Links    []rules.Link // of the HTML text, or without one the web addresses in the plain text
	LinksCut bool         // the source ends before its text does, so there may be more links
}

// LinkFetchBytes: so much of a mail is read for a rule that depends on its links. In a backup of 81,000 mails the HTML text ends
// within that in 99.6 % of them, within BodyFetchBytes in 62 %.
const LinkFetchBytes = 256 << 10

// BodyText wie bodyTextFromSource: Text der Mail, sonst HTML als Text, gekappt auf maxChars (UTF-16-Einheiten).
// Fehler bei unlesbarer Quelle (der Aufrufer ueberspringt die Mail).
func BodyText(source []byte, maxChars int) (string, error) {
	b, err := ReadBody(source, maxChars, false)
	return b.Text, err
}

// ReadBody: the same text, and the links. cut: source is only the beginning of the mail.
func ReadBody(source []byte, maxChars int, cut bool) (Body, error) {
	m, err := Parse(source, Options{SkipImageLinks: true})
	if err != nil {
		return Body{}, err
	}
	b := Body{LinksCut: cut && m.endsInText}
	if m.HasHTML {
		for _, l := range htmltext.Links(m.HTML) {
			b.Links = append(b.Links, rules.Link{URL: l.Href, Text: l.Text})
		}
	} else {
		b.Links = rules.TextLinks(m.Text)
	}
	text := ""
	if m.HasText {
		text = m.Text
	}
	if jsTrim(text) == "" && m.HasHTML {
		text = HTMLToPlain(m.HTML)
	}
	b.Text = cutUTF16(text, maxChars)
	return b, nil
}

// HeadEnd wie kopfEnde: Index der ersten Leerzeile (\r?\n\r?\n), -1 ohne
func HeadEnd(b []byte) int {
	for i := 0; i < len(b); i++ {
		if b[i] != '\n' {
			continue
		}
		start := i
		if i > 0 && b[i-1] == '\r' {
			start = i - 1
		}
		j := i + 1
		if j < len(b) && b[j] == '\r' {
			j++
		}
		if j < len(b) && b[j] == '\n' {
			return start
		}
	}
	return -1
}

const headBytes = 64 * 1024

// ReadMailHead wie readMailHead in resort.js: Anfang einer .eml in Stuecken zu 16 KB, bis das Ende der Kopfzeilen
// darin liegt, hoechstens 64 KB.
func ReadMailHead(file string) (head []byte, size int64, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size = st.Size()
	limit := min(size, headBytes)
	for int64(len(head)) < limit {
		buf := make([]byte, min(16*1024, headBytes-len(head)))
		n, rerr := f.ReadAt(buf, int64(len(head)))
		if n == 0 {
			if rerr != nil && rerr != io.EOF {
				return nil, 0, rerr
			}
			break
		}
		head = append(head, buf[:n]...)
		if HeadEnd(head) >= 0 {
			break
		}
	}
	return head, size, nil
}

// ReadMailBody wie readMailBodyText: Kopfzeilen plus size Bytes vom Anfang der .eml (BodyFetchBytes, LinkFetchBytes).
func ReadMailBody(file string, headLen, size int) (Body, error) {
	f, err := os.Open(file)
	if err != nil {
		return Body{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Body{}, err
	}
	buf := make([]byte, min(st.Size(), int64(max(0, headLen)+size)))
	n, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return Body{}, err
	}
	return ReadBody(buf[:n], rules.BodyMaxChars, int64(n) < st.Size())
}

// sorterHeaderNames: dieselben Kopfzeilen wie headerFields in internal/sorter/imap.go. x-spamd-result (Punkte des
// Spamfilters beim Mailserver) und reply-to gab es in der Node-Fassung nicht.
var sorterHeaderNames = map[string]bool{"list-id": true, "list-unsubscribe": true, "precedence": true, "message-id": true,
	"x-original-to": true, "delivered-to": true, "reply-to": true, "x-spamd-result": true}

var reFoldUTF8 = regexp.MustCompile(`\r?\n[ \t]+`)

// sorterHeaders wie in resort.js: nur diese Kopfzeilen, Rohwert, die spaetere gewinnt
func sorterHeaders(roh []byte) map[string]string {
	h := map[string]string{}
	s := reFoldUTF8.ReplaceAllString(decodeUTF8(roh), " ")
	for _, line := range splitCRLF(s) {
		i := strings.IndexByte(line, ':')
		if i <= 0 {
			continue
		}
		name := strings.ToLower(line[:i])
		if sorterHeaderNames[name] {
			h[name] = jsTrim(line[i+1:])
		}
	}
	return h
}

// flatAddresses wie adressen() in resort.js: auch mehrfache Kopfzeilen, Gruppen eine Ebene tief
func flatAddresses(l *AddressList) []*Address {
	if l == nil {
		return nil
	}
	lists := []*AddressList{l}
	if l.multi {
		lists = l.Lists
	}
	var out []*Address
	for _, x := range lists {
		for _, a := range x.Value {
			if a.isGroup {
				out = append(out, a.Group...)
			} else {
				out = append(out, a)
			}
		}
	}
	return out
}

func addressText(list []*Address) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = a.Name + " <" + a.Address + ">"
	}
	return strings.Join(parts, ", ")
}

// Sender: the address in From, "" unless the mail has exactly one From line with exactly one address. head may be the whole mail.
func Sender(head []byte) string {
	if e := HeadEnd(head); e >= 0 {
		head = head[:e]
	}
	var from []headerLine
	for _, l := range parseHeaderBlock(head) {
		if l.key == "from" {
			from = append(from, l)
		}
	}
	if len(from) != 1 {
		return ""
	}
	list := flatAddresses((&parser{}).processHeaders(from).first("from").Addr)
	if len(list) != 1 {
		return ""
	}
	return list[0].Address
}

// HeadMessage wie messageFromHead in resort.js: die Mail fuer die Regeln aus den Kopfzeilen einer .eml (from als
// "Name <adresse>", to aus To, Cc, X-Original-To und Delivered-To, Auswahl roher Kopfzeilen). messageID ist nil,
// wenn es keine gibt.
func HeadMessage(head []byte) (msg *rules.Message, messageID *string, err error) {
	roh := head
	if e := HeadEnd(head); e >= 0 {
		roh = head[:e]
	}
	src := append(append([]byte(nil), roh...), '\r', '\n', '\r', '\n')
	m, err := Parse(src, Options{SkipHTMLToText: true, SkipImageLinks: true})
	if err != nil {
		return nil, nil, err
	}
	headers := sorterHeaders(roh)
	if m.MessageID != "" {
		messageID = &m.MessageID
	} else if v, ok := headers["message-id"]; ok {
		messageID = &v
	}
	to := []string{addressText(flatAddresses(m.To)), addressText(flatAddresses(m.Cc)), headers["x-original-to"], headers["delivered-to"]}
	msg = &rules.Message{ // whether the owner has read it and since when it lies in the mailbox is not kept in the backup
		From:    addressText(flatAddresses(m.From)),
		To:      strings.Join(to, ", "),
		Subject: m.Subject,
		Headers: headers,
	}
	if m.HasDate {
		msg.Date = m.Date
	}
	msg.Ahead, msg.Back = Dating(roh)
	return msg, messageID, nil
}
