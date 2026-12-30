package search

import (
	"bytes"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// Which mails carry a note (Authentication-Results, RFC 8601) of the owner's own mail provider that the sender's
// domain is confirmed? A sender can write such a note into the mail too, so the name in it proves nothing; the place
// does. Every server puts its lines on top of what it received, so what stands above or directly at the provider's own
// topmost Received line cannot come from the sender. How each provider does it was read off 82,749 backed-up mails
// (docs/suche.md, "Attachments").

// Values of docs.note
const (
	noteNone      = 0 // no note of the own provider, or one that neither confirms nor rejects
	noteConfirmed = 1 // the domain in From is confirmed (DKIM signature of that domain, or DMARC)
	noteFailed    = 2 // the provider's check failed
)

type headerLine struct{ name, value string }

// headerLines: the header lines of a mail from the top, names in lower case, folded lines joined
func headerLines(raw []byte) []headerLine {
	if i := mailparse.HeadEnd(raw); i >= 0 {
		raw = raw[:i]
	}
	var out []headerLine
	for _, l := range bytes.Split(raw, []byte("\n")) {
		l = bytes.TrimSuffix(l, []byte("\r"))
		if len(l) > 0 && (l[0] == ' ' || l[0] == '\t') {
			if len(out) > 0 {
				out[len(out)-1].value += " " + strings.TrimSpace(string(l))
			}
			continue
		}
		name, value, ok := strings.Cut(string(l), ":")
		if !ok {
			continue
		}
		out = append(out, headerLine{strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)})
	}
	return out
}

// provider: how one mail provider writes its note
type provider struct {
	// wrote: a note with the provider's name, wherever it stands. The sender may have written it.
	wrote func(l headerLine) bool
	// trusted: the values of the notes that stand where only the provider can have put them
	trusted func(h []headerLine) []string
}

// providerFor: the provider behind the IMAP server of an account; nil for one nobody has looked at yet. Mail-Tools learns
// itself where that one puts its note (learn.go).
func providerFor(host string) *provider {
	host = strings.ToLower(host)
	fixed := func(id string, notes func(id string, h []headerLine) []string) *provider {
		return &provider{func(l headerLine) bool { return isNote(l, id) }, func(h []headerLine) []string { return notes(id, h) }}
	}
	switch {
	case strings.HasSuffix(host, ".netcup.net"): // each server signs with its own short name, mx2f44.netcup.net as mx2f44
		id, _, _ := strings.Cut(host, ".")
		return fixed(id, func(id string, h []headerLine) []string { return netcupNotes(id, host, h) })
	case host == "strato.de" || strings.HasSuffix(host, ".strato.de"):
		return fixed("strato.com", stratoNotes)
	case host == "imap.gmail.com" || host == "imap.googlemail.com":
		return fixed("mx.google.com", gmailNotes)
	}
	return nil
}

var reReceivedBy = regexp.MustCompile(`(?i)(?:^|\s)by\s+([^\s;()]+)`)

func receivedBy(v string) string {
	if m := reReceivedBy.FindStringSubmatch(v); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

func isNote(l headerLine, id string) bool {
	return l.name == "authentication-results" && strings.EqualFold(noteID(l.value), id)
}

// noteID: name of the server that wrote the note
func noteID(v string) string {
	v, _, _ = strings.Cut(v, ";")
	if f := strings.Fields(v); len(f) > 0 {
		return f[0]
	}
	return ""
}

// firstReceived: index of the topmost Received line, -1 without one
func firstReceived(h []headerLine) int {
	for i, l := range h {
		if l.name == "received" {
			return i
		}
	}
	return -1
}

// notesAbove: the notes of id above line n
func notesAbove(id string, h []headerLine, n int) []string {
	var out []string
	for _, l := range h[:n] {
		if isNote(l, id) {
			out = append(out, l.value)
		}
	}
	return out
}

// netcupSince: until March 2021 Netcup let mails from outside through without a note (405 in the backup). In such a
// mail a note of the sender would stand exactly where Netcup puts its own.
var netcupSince = time.Date(2021, 4, 1, 0, 0, 0, 0, time.UTC)

// netcupNotes: the topmost Received line is that of the own server; the note follows it directly (almost always) or
// stands above it (some mails of autumn 2026). Mails that did not reach the server over the network, such as those of a script
// on it („by mx… (Postfix, from userid 30)“), get no note: there the sender would have written the one after the line. Mails
// from other machines of Netcup do get one (docs/suche.md, "Whose note counts").
func netcupNotes(id, host string, h []headerLine) []string {
	i := firstReceived(h)
	if i < 0 || receivedBy(h[i].value) != host {
		return nil
	}
	if above := notesAbove(id, h, i); above != nil {
		return above
	}
	if hopOf(h[i].value) == hopInner {
		return nil
	}
	_, date, _ := strings.Cut(h[i].value, ";")
	if t, err := mail.ParseDate(strings.TrimSpace(date)); err != nil || t.Before(netcupSince) {
		return nil
	}
	if i+1 < len(h) && isNote(h[i+1], id) {
		return []string{h[i+1].value}
	}
	return nil
}

// stratoNotes: all of Strato's lines, one note or one per check, stand above the topmost Received line, which is
// Strato's own (every received mail in the backup has it).
func stratoNotes(id string, h []headerLine) []string {
	if i := firstReceived(h); i >= 0 && receivedBy(h[i].value) == "smtpin.rzone.de" {
		return notesAbove(id, h, i)
	}
	return nil
}

var reIPAddr = regexp.MustCompile(`^[0-9a-f]*[.:][0-9a-f.:]+$`)

// gmailNotes: on top a Received line of an internal server (by <IP address>), then the one of mx.google.com, followed
// by Received-SPF and the note.
func gmailNotes(id string, h []headerLine) []string {
	i := firstReceived(h)
	if i < 0 || !reIPAddr.MatchString(receivedBy(h[i].value)) {
		return nil
	}
	k := firstReceived(h[i+1:])
	if k < 0 || receivedBy(h[i+1+k].value) != id {
		return nil
	}
	for _, l := range h[i+1+k+1:] {
		if isNote(l, id) {
			return []string{l.value}
		}
		if l.name != "received-spf" {
			break
		}
	}
	return nil
}

// noteResult: one check in a note, e.g. dkim=pass with header.d=example.org
type noteResult struct {
	method, result string
	props          map[string]string
}

// parseNote splits a note into its results. Comments in parentheses and quoted values may contain anything a sender
// chose (a semicolon followed by "dkim=pass" in the envelope sender, say), so they are read as RFC 8601 says. ok =
// false: malformed.
func parseNote(v string) (res []noteResult, ok bool) {
	var parts [][]string // per result its words, quotes and comments removed
	var words []string
	var w strings.Builder
	depth, quoted, inWord := 0, false, false
	endWord := func() {
		if inWord {
			words = append(words, w.String())
			w.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && (quoted || depth > 0):
			if i++; i >= len(v) {
				return nil, false
			}
			if quoted {
				w.WriteByte(v[i])
			}
		case quoted:
			if c == '"' {
				quoted = false
			} else {
				w.WriteByte(c)
			}
		case depth > 0:
			switch c {
			case '(':
				depth++
			case ')':
				depth--
			}
		case c == '"':
			quoted, inWord = true, true
		case c == '(':
			endWord()
			depth++
		case c == ')':
			return nil, false
		case c == ';':
			endWord()
			parts, words = append(parts, words), nil
		case c == ' ' || c == '\t':
			endWord()
		default:
			inWord = true
			w.WriteByte(c)
		}
	}
	if quoted || depth > 0 {
		return nil, false
	}
	endWord()
	parts = append(parts, words)
	for _, p := range parts[1:] { // the first part is the server's name
		if len(p) == 0 {
			continue
		}
		method, result, found := strings.Cut(p[0], "=")
		if !found {
			continue // "none"
		}
		method, _, _ = strings.Cut(method, "/")
		r := noteResult{strings.ToLower(method), strings.ToLower(result), map[string]string{}}
		for _, x := range p[1:] {
			if k, val, found := strings.Cut(x, "="); found {
				if _, twice := r.props[strings.ToLower(k)]; !twice {
					r.props[strings.ToLower(k)] = val
				}
			}
		}
		res = append(res, r)
	}
	return res, true
}

func domainOf(addr string) string { return addr[strings.LastIndexByte(addr, '@')+1:] }

// confirms: does one of the results confirm the domain org? Only what stands before the SPF result counts: from there
// on the note quotes the envelope sender and the greeting, which the sender chooses freely.
func confirms(res []noteResult, org string) bool {
	for _, r := range res {
		switch {
		case r.method == "spf":
			return false
		case r.method == "dkim" && r.result == "pass":
			d := r.props["header.d"]
			if d == "" {
				d = domainOf(r.props["header.i"])
			}
			if rules.OrgDomain(d) == org {
				return true
			}
		case r.method == "dmarc" && r.result == "pass" && rules.OrgDomain(domainOf(r.props["header.from"])) == org:
			return true
		}
	}
	return false
}

func fails(res []noteResult) bool {
	for _, r := range res {
		switch r.method {
		case "dkim", "dmarc":
			if r.result == "fail" || r.result == "permerror" || r.result == "policy" {
				return true
			}
		case "spf":
			if r.result == "fail" || r.result == "softfail" || r.result == "hardfail" {
				return true
			}
		}
	}
	return false
}

// fromOrg: the registrable domain of the address in From, "" if that is not certain
func fromOrg(h []headerLine, from string) string {
	froms := 0
	for _, l := range h {
		if l.name == "from" {
			froms++
		}
	}
	if froms != 1 || strings.Count(from, "@") != 1 { // several From lines: which one a program shows is anyone's guess
		return ""
	}
	return rules.OrgDomain(domainOf(from))
}

// senderNote: what the owner's mail provider (nil: an unknown one) says about the sender of a mail (docs.note).
// from is the address in From.
func senderNote(h []headerLine, p *provider, from string) int {
	if p == nil {
		return noteNone
	}
	org := fromOrg(h, from)
	for _, v := range p.trusted(h) {
		res, ok := parseNote(v)
		if !ok {
			return noteFailed
		}
		if org != "" && confirms(res, org) {
			return noteConfirmed
		}
	}
	// A bad result counts wherever it stands: nobody forges a note against themselves
	for _, l := range h {
		if p.wrote(l) {
			if res, ok := parseNote(l.value); !ok || fails(res) {
				return noteFailed
			}
		}
	}
	return noteNone
}
