// Package drafts puts mails that are not sent into the drafts folder of an account: a new one or a reply to a mail. The
// owner finds them in their mail program, checks them and sends them from there. Nothing here can send or delete a mail.
//
// compose.go makes the mail, html.go its formatted version, save.go brings it to the server, once and not twice. change.go puts another version
// in the place of one that is there: the former one goes into the trash.
package drafts

import (
	"encoding/base64"
	"errors"
	"fmt"
	"mime/quotedprintable"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

const (
	TextMax       = 100_000 // characters an agent may write
	RecipientsMax = 100
	subjectMax    = 400 // characters; a line of a mail takes 998 bytes at most
	nameMax       = 120
	quoteMax      = 100_000
	referencesMax = 30
)

// Address of a mail. Address is ASCII, a domain with umlauts in the form the mail servers use (xn--…).
type Address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

func (a Address) String() string {
	if a.Name == "" {
		return a.Address
	}
	return a.Name + " <" + a.Address + ">"
}

// Draft is a mail as the owner sees it before it is written.
type Draft struct {
	From       Address   `json:"from"`
	To         []Address `json:"to"`
	Cc         []Address `json:"cc,omitempty"`
	Subject    string    `json:"subject"`
	Text       string    `json:"text"`
	Quote      string    `json:"quote,omitempty"` // of the mail it replies to, below the text
	InReplyTo  string    `json:"inReplyTo,omitempty"`
	References []string  `json:"references,omitempty"`
}

// --- What comes from an agent or out of a mail

// hidden: characters that turn the direction of a text around or cannot be seen, so that it would look different from what
// it is. Not the joiners (U+200C, U+200D): scripts and emojis need them.
func hidden(r rune) bool {
	return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x200B || r == 0x200E || r == 0x200F || r == 0xFEFF
}

// oneLine: for a header. Whatever breaks a line becomes a space.
func oneLine(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case hidden(r):
			return -1
		case unicode.IsControl(r), unicode.IsSpace(r):
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return string(r)
}

// CleanSubject: a subject in one line.
func CleanSubject(s string) string { return oneLine(s, subjectMax) }

// CleanText: lines end with \n, no control characters.
func CleanText(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(strings.ToValidUTF8(s, "\uFFFD"))
	s = strings.Map(func(r rune) rune {
		if hidden(r) || unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return strings.Trim(strings.TrimRight(s, " \t\n"), "\n")
}

var errAddress = errors.New("not an e-mail address")

// CleanAddress checks an address without its name.
func CleanAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	at := strings.LastIndexByte(s, '@')
	if at < 1 || len(s) > 320 || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || hidden(r) }) >= 0 {
		return "", errAddress
	}
	if strings.IndexFunc(s[:at], func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		return "", errAddress // only few servers take those
	}
	domain, err := idna.Lookup.ToASCII(s[at+1:])
	if err != nil || domain == "" {
		return "", errAddress
	}
	a, err := netmail.ParseAddress("<" + s[:at] + "@" + domain + ">")
	if err != nil {
		return "", errAddress
	}
	bare := (&netmail.Address{Address: a.Address}).String() // with quotes where the part before the @ needs them
	return strings.TrimSuffix(strings.TrimPrefix(bare, "<"), ">"), nil
}

// ParseAddress reads one recipient: anna@example.org or Anna Berger <anna@example.org>.
func ParseAddress(s string) (Address, error) {
	name, addr := "", strings.TrimSpace(s)
	if i := strings.LastIndexByte(addr, '<'); i >= 0 && strings.HasSuffix(addr, ">") {
		name, addr = strings.TrimSpace(addr[:i]), addr[i+1:len(addr)-1]
		if len(name) > 1 && name[0] == '"' && name[len(name)-1] == '"' {
			name = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(name[1 : len(name)-1])
		}
	}
	a, err := MakeAddress(name, addr)
	if err != nil || strings.ContainsAny(name, "<>") { // several in one
		return a, fmt.Errorf("%q is not an e-mail address. Give each recipient on its own, as anna@example.org or Anna Berger <anna@example.org>.", s)
	}
	return a, nil
}

// MakeAddress checks an address and cleans the name.
func MakeAddress(name, address string) (Address, error) {
	address, err := CleanAddress(address)
	if err != nil {
		return Address{}, err
	}
	return Address{oneLine(name, nameMax), address}, nil
}

// Recipients without those named twice, in To or in both.
func Recipients(to, cc []Address) (outTo, outCc []Address) {
	seen := map[string]bool{}
	once := func(list []Address) []Address {
		out := []Address{}
		for _, a := range list {
			if k := strings.ToLower(a.Address); !seen[k] {
				seen[k] = true
				out = append(out, a)
			}
		}
		return out
	}
	outTo = once(to)
	return outTo, once(cc)
}

// --- A reply

// Reply is a draft that answers a mail, and what the owner should know about its recipients.
type Reply struct {
	Draft
	Elsewhere string   // the sender of the mail, if the reply does not go to them but to the Reply-To
	Skipped   []string // recipients of the mail whose address cannot be used
}

var ErrNobody = errors.New("This mail names no address that could be replied to.")

var (
	reID = regexp.MustCompile(`<[!-;=?-~]+>`)
	reRe = regexp.MustCompile(`(?i)^\s*(re|aw|antw|antwort|sv|vs)\s*(\[\d+\])?\s*:`)
)

// messageIDs in the form <…>; anything else in there is left out.
func messageIDs(s string) []string {
	ids := reID.FindAllString(s, -1)
	return slices.DeleteFunc(ids, func(id string) bool { return len(id) > 900 })
}

// MakeReply answers m from the address own: to Reply-To, otherwise to the sender, with all also to its other recipients.
// A mail that own has sent itself is answered to those it went to.
func MakeReply(m *mailparse.Mail, own Address, text string, all bool) (*Reply, error) {
	r := &Reply{Draft: Draft{From: own, Text: CleanText(text)}}
	read := func(l *mailparse.AddressList) []Address {
		var out []Address
		if l == nil {
			return nil
		}
		var add func(list []*mailparse.Address)
		add = func(list []*mailparse.Address) {
			for _, a := range list {
				if a.IsGroup() {
					add(a.Group)
					continue
				}
				if a.Address == "" {
					continue
				}
				addr, err := CleanAddress(a.Address)
				if err != nil {
					r.Skipped = append(r.Skipped, oneLine(a.Address, 200))
					continue
				}
				out = append(out, Address{oneLine(a.Name, nameMax), addr})
			}
		}
		add(l.Value)
		return out
	}
	mine := func(a Address) bool { return strings.EqualFold(a.Address, own.Address) }
	from, replyTo := read(m.From), []Address(nil)
	sentByMe := len(from) > 0 && mine(from[0])
	if !sentByMe {
		replyTo = read(m.ReplyTo)
	}
	switch {
	case sentByMe:
		r.To = read(m.To)
	case len(replyTo) > 0:
		r.To = replyTo
		if len(from) > 0 && !slices.ContainsFunc(replyTo, func(a Address) bool { return strings.EqualFold(a.Address, from[0].Address) }) {
			r.Elsewhere = from[0].Address
		}
	default:
		r.To = from
	}
	if all {
		if !sentByMe {
			r.Cc = read(m.To)
		}
		r.Cc = append(r.Cc, read(m.Cc)...)
	}
	r.Cc = slices.DeleteFunc(r.Cc, mine)
	if slices.ContainsFunc(r.To, func(a Address) bool { return !mine(a) }) { // somebody who wrote to themselves alone gets the answer, too
		r.To = slices.DeleteFunc(r.To, mine)
	}
	if r.To, r.Cc = Recipients(r.To, r.Cc); len(r.To) == 0 {
		return nil, ErrNobody
	}
	if n := len(r.To) + len(r.Cc); n > RecipientsMax {
		return nil, fmt.Errorf("The reply would go to %d recipients, more than the %d a draft may have.", n, RecipientsMax)
	}

	r.Subject = CleanSubject(m.Subject)
	if !reRe.MatchString(r.Subject) {
		r.Subject = CleanSubject("Re: " + r.Subject)
	}
	if ids := messageIDs(m.MessageID); len(ids) > 0 {
		r.InReplyTo = ids[0]
		before := messageIDs(strings.Join(m.References, " "))
		if len(before) == 0 {
			before = messageIDs(m.InReplyTo)
		}
		if len(before) >= referencesMax { // the first one is the root of the conversation
			before = append(before[:1:1], before[len(before)-referencesMax+2:]...)
		}
		r.References = append(slices.DeleteFunc(before, func(id string) bool { return id == r.InReplyTo }), r.InReplyTo)
	}
	r.Quote = quote(m, from)
	return r, nil
}

// quote: the mail with "> " before each line, under a line that says who wrote it and when.
func quote(m *mailparse.Mail, from []Address) string {
	text := CleanText(m.Text)
	if text == "" {
		return ""
	}
	if r := []rune(text); len(r) > quoteMax {
		text = strings.TrimRight(string(r[:quoteMax]), "\n") + "\n[…]"
	}
	var b strings.Builder
	who := lang.T("(unbekannt)")
	if len(from) > 0 {
		who = from[0].String()
	}
	if m.HasDate && !m.DateInvalid {
		b.WriteString(lang.T("Am %s schrieb %s:", m.Date.Local().Format(lang.T("02.01.2006 um 15:04")), who))
	} else {
		b.WriteString(lang.T("Es schrieb %s:", who))
	}
	for l := range strings.SplitSeq(text, "\n") {
		b.WriteString("\n>")
		if l = strings.TrimRight(l, " \t"); l != "" && l[0] != '>' {
			b.WriteByte(' ')
		}
		b.WriteString(l)
	}
	return b.String()
}

// --- The mail itself

// plain text can stand in a header as it is. What looks like an encoded word cannot: it would be read as one.
func plain(s string) bool {
	return !strings.Contains(s, "=?") && strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r > '~' }) < 0
}

// words writes text for a header: as it is, or in encoded words (RFC 2047).
// The lines are folded; none of it can start a header line of its own.
func words(s string, used int) string {
	var b strings.Builder
	if plain(s) {
		for i, w := range strings.Split(s, " ") {
			if i > 0 {
				if used+1+len(w) > 76 {
					b.WriteString("\r\n")
					used = 0
				}
				b.WriteByte(' ')
				used++
			}
			b.WriteString(w)
			used += len(w)
		}
		return b.String()
	}
	const perWord = 42 // bytes, so that a line stays below 76 with the name of the header
	for i := 0; i < len(s); {
		n := 0
		for _, r := range s[i:] {
			if l := len(string(r)); n+l <= perWord {
				n += l
			} else {
				break
			}
		}
		if i > 0 {
			b.WriteString("\r\n ")
		}
		b.WriteString("=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s[i:i+n])) + "?=")
		i += n
	}
	return b.String()
}

func header(a Address) string {
	if a.Name == "" {
		return a.Address
	}
	name := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a.Name) + `"`
	if !plain(a.Name) {
		name = words(a.Name, 0)
	}
	return name + " <" + a.Address + ">"
}

// raw is the draft as the server gets it.
func (d Draft) raw(id string, now time.Time) []byte {
	var b strings.Builder
	line := func(name, value string) {
		if value != "" {
			b.WriteString(name + ": " + value + "\r\n")
		}
	}
	list := func(name string, l []Address) {
		parts := make([]string, len(l))
		for i, a := range l {
			parts[i] = header(a)
		}
		line(name, strings.Join(parts, ",\r\n "))
	}
	line("Message-ID", id)
	line("Date", now.Format("Mon, 02 Jan 2006 15:04:05 -0700"))
	list("From", []Address{d.From})
	list("To", d.To)
	list("Cc", d.Cc)
	line("Subject", words(d.Subject, len("Subject: ")))
	line("In-Reply-To", d.InReplyTo)
	line("References", strings.Join(d.References, "\r\n "))
	line("MIME-Version", "1.0")
	// Both versions: many mail programs edit a draft as HTML, and some of them make one paragraph of plain text then.
	line("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	part := func(kind, text string) {
		b.WriteString("\r\n--" + boundary + "\r\n")
		line("Content-Type", kind+"; charset=utf-8")
		line("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		w := quotedprintable.NewWriter(&b)
		w.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n") + "\r\n")) // into memory: cannot fail
		w.Close()
	}
	part("text/plain", d.whole())
	part("text/html", d.html())
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return []byte(b.String())
}

// boundary between the parts. It cannot occur in one of them: in quoted-printable a “=” is always followed by a number or the end of the line.
const boundary = "=_mail-tools"

// whole text, with the quoted mail below it.
func (d Draft) whole() string {
	if d.Quote == "" {
		return d.Text
	}
	return d.Text + "\n\n" + d.Quote
}
