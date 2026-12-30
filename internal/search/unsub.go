package search

import (
	"net/url"
	"regexp"
	"strings"

	"mail-tools/internal/rules"
)

// What a mail offers for unsubscribing (List-Unsubscribe, RFC 2369) and whether a one-click request (RFC 8058) may be
// sent for it. The index keeps only the kind (docs.unsub): the link identifies the owner to the sender, so it is read
// from the mail itself when it is needed (Service.UnsubLink).

// Values of docs.unsub, the better one is the larger
const (
	unsubNone  = 0 // no List-Unsubscribe header
	unsubMail  = 1 // only by mail, or nothing usable
	unsubPage  = 2 // a page to open in the browser
	unsubClick = 3 // one-click, and a valid signature of the sender's domain covers the headers
)

var (
	reAngleURI   = regexp.MustCompile(`<([^<>]*)>`)
	reWhitespace = regexp.MustCompile(`[ \t\r\n]+`)
)

// unsubOf: the kind of unsubscribing a mail offers, and its link (unsubPage, unsubClick). j knows whose word about the
// signatures counts; from: the address in From.
//
// In 7,423 mails since June 2026 no link was http only, and none had the header twice.
func unsubOf(raw []byte, j *Judge, from string) (kind int, link string) {
	h := headerLines(raw)
	var list, post []string
	for _, l := range h {
		switch l.name {
		case "list-unsubscribe":
			list = append(list, l.value)
		case "list-unsubscribe-post":
			post = append(post, l.value)
		}
	}
	if len(list) == 0 {
		return unsubNone, ""
	}
	link = unsubLink(list[0])
	switch {
	case link == "" || len(list) > 1: // a signature covers the lowest one, another may have been put on top: neither is certain
		return unsubMail, ""
	case len(post) == 1 && strings.EqualFold(reWhitespace.ReplaceAllString(post[0], ""), "List-Unsubscribe=One-Click") &&
		(signedUnsub(h, j.provider(h), from) || j.ownCovers(raw, from)):
		return unsubClick, link
	}
	return unsubPage, link
}

// unsubLink: the first https link of a List-Unsubscribe header. Without encryption anybody on the way could read who
// unsubscribes, so http does not count.
func unsubLink(v string) string {
	for _, m := range reAngleURI.FindAllStringSubmatch(v, -1) {
		s := reWhitespace.ReplaceAllString(m[1], "") // RFC 2369: whitespace inside the brackets comes from folding
		u, err := url.Parse(s)
		if err == nil && strings.EqualFold(u.Scheme, "https") && u.Hostname() != "" && u.User == nil { // a name and password in it would be sent along
			return s
		}
	}
	return ""
}

// signature: the parts of a DKIM-Signature header that say what it covers and which one the provider means
type signature struct {
	d, i, s, b string
	x          string          // when it expires, in seconds since 1970
	covers     map[string]bool // header names, lower case
}

func parseSignature(v string) (sig signature, ok bool) {
	tags := map[string]string{}
	for _, t := range strings.Split(v, ";") {
		name, value, found := strings.Cut(t, "=")
		name = strings.TrimSpace(name)
		if !found && name == "" {
			continue // after the last semicolon
		}
		if _, twice := tags[name]; !found || twice {
			return sig, false
		}
		tags[name] = reWhitespace.ReplaceAllString(value, "")
	}
	sig = signature{d: strings.ToLower(tags["d"]), i: strings.ToLower(domainOf(tags["i"])), s: tags["s"], b: tags["b"], x: tags["x"], covers: map[string]bool{}}
	if sig.i == "" {
		sig.i = sig.d
	}
	for _, n := range strings.Split(tags["h"], ":") {
		sig.covers[strings.ToLower(n)] = true
	}
	return sig, sig.d != ""
}

// signedUnsub: does a signature of the sender's own domain that the owner's mail provider found valid cover both
// unsubscribe headers? docs.note does not answer that: it may rest on a signature that leaves the headers out, or on
// DMARC through SPF alone. A valid signature of somebody else does not count either: a real mail could be sent on with a
// link and a signature of their own added.
func signedUnsub(h []headerLine, p *provider, from string) bool {
	org := fromOrg(h, from)
	if p == nil || org == "" {
		return false
	}
	var sigs []signature
	for _, l := range h {
		if l.name != "dkim-signature" {
			continue
		}
		s, ok := parseSignature(l.value)
		if !ok {
			return false
		}
		sigs = append(sigs, s)
	}
	for _, v := range p.trusted(h) {
		res, ok := parseNote(v)
		if !ok {
			return false
		}
		for _, r := range res {
			if r.method == "spf" { // what follows may be the sender's own words, as in confirms
				break
			}
			if r.method == "dkim" && r.result == "pass" && signedCovers(sigs, r.props, org) {
				return true
			}
		}
	}
	return false
}

// signedCovers: the note says which signature was valid (domain, often selector and the beginning of the signature). If
// that fits several, all of them have to cover the headers: which one was valid is not certain then.
func signedCovers(sigs []signature, note map[string]string, org string) bool {
	fits := 0
	for _, s := range sigs {
		d, id := note["header.d"], domainOf(note["header.i"])
		if d != "" && !strings.EqualFold(d, s.d) || d == "" && (id == "" || !strings.EqualFold(id, s.i)) ||
			note["header.s"] != "" && note["header.s"] != s.s || !strings.HasPrefix(s.b, note["header.b"]) {
			continue
		}
		if rules.OrgDomain(s.d) != org || !s.covers["list-unsubscribe"] || !s.covers["list-unsubscribe-post"] {
			return false
		}
		fits++
	}
	return fits > 0
}
