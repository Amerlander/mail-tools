package rules

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"
)

// Conditions on where the links of a mail lead and how domains are spelled:
//
//	"links": "other"           where the web links lead, seen from the sender (a content rule)
//	"disguisedLink": "other"   a link shows one web address and leads to another (a content rule)
//	"linkSpelling": "mixed"    the domain of a link looks like another one (a content rule)
//	"senderSpelling": "mixed"  so does the sender's
//
// The same for the name and the subject: spelling.go. Domains are compared by their registrable part. What each says by itself, measured: rules/CLAUDE.md.

// Link is a web link in a mail: where it leads, spelled as there, and the text one sees.
type Link struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

// Values of "links"
const (
	linksNone  = "none"  // there is no web link
	linksSame  = "same"  // at least one leads to the sender's domain
	linksOther = "other" // there are some, and none leads to the sender's domain
)

// Values of "disguisedLink". A mail can have several of them.
const (
	disguiseNone       = "none"       // every web address shown is the one its link leads to, or none is shown
	disguiseFromSender = "fromSender" // it shows an address of the sender and leads elsewhere, as with services that send newsletters
	disguiseToSender   = "toSender"   // it shows an address of somebody else and leads to the sender
	disguiseOther      = "other"      // it shows an address of somebody else and leads to a third domain
)

// Values of "linkSpelling" and "senderSpelling". A domain can have several of them.
const (
	spellingMixed   = "mixed"   // letters that are not what they look like: of two scripts in one word, or made to look like Latin ones
	spellingCase    = "case"    // a capital I that reads as a small L, or the other way round
	spellingForeign = "foreign" // letters of another script than Latin
)

var (
	linkValues     = []string{linksNone, linksSame, linksOther}
	disguiseValues = []string{disguiseNone, disguiseFromSender, disguiseToSender, disguiseOther}
	spellingValues = []string{spellingMixed, spellingCase, spellingForeign}
)

// AsksLinks: does it depend on links that were not read yet (Message.LinksCut) which content rule matches a mail with its text? Reading
// them takes more of the mail from the server, so it is done only for those mails. An origin that was not read counts as fitting,
// because it is read only afterwards.
func AsksLinks(rules []*Rule, m *Message, source string) bool {
	if !m.LinksCut || m.Body == nil {
		return false
	}
	probe := *m
	probe.askedLinks, probe.anyOrigin = false, m.Origin == ""
	for _, r := range keepersFirst(rules, m) {
		if !r.usesBody || !r.sourceAllowed(source) {
			continue
		}
		probe.asked = false
		if r.When.Matches(&probe) && !probe.asked { // for certain, whatever the origin turns out to be
			break
		}
		if probe.askedLinks {
			return true
		}
	}
	return probe.askedLinks
}

// ifRead: what does not show in the links read so far can be in those that were not.
func (m *Message) ifRead(found bool) bool {
	if m.LinksCut {
		m.askedLinks = true
		return false
	}
	return found
}

func (cl *Clause) matchesLinks(m *Message) bool {
	senders, found := domains(m.From), linksNone
	for _, l := range m.Links {
		switch d := OrgDomain(linkHost(l.URL)); {
		case d == "":
		case slices.Contains(senders, d):
			return slices.Contains(cl.Values, linksSame)
		default:
			found = linksOther
		}
	}
	return m.ifRead(slices.Contains(cl.Values, found))
}

func (cl *Clause) matchesDisguise(m *Message) bool {
	senders, none := domains(m.From), true
	for _, l := range m.Links {
		for _, d := range disguises(l, senders) {
			if none = false; slices.Contains(cl.Values, d) {
				return true
			}
		}
	}
	return m.ifRead(none && slices.Contains(cl.Values, disguiseNone))
}

// disguises: how the web addresses in the text of the link differ from where it leads
func disguises(l Link, senders []string) (out []string) {
	to := OrgDomain(linkHost(l.URL))
	if to == "" {
		return nil
	}
	for _, host := range shownHosts(l.Text) {
		switch d := OrgDomain(host); {
		case d == to || passesOn(l.URL, host):
		case slices.Contains(senders, to):
			out = append(out, disguiseToSender)
		case slices.Contains(senders, d):
			out = append(out, disguiseFromSender)
		default:
			out = append(out, disguiseOther)
		}
	}
	return out
}

// passesOn: the link names the address shown as the one it goes on to, as mail programs that check links rewrite them
// („https://safelinks.example/?url=https%3A%2F%2Fshop.example“).
func passesOn(link, host string) bool {
	_, query, _ := strings.Cut(link, "?")
	if q, err := url.QueryUnescape(query); err == nil {
		query = q
	}
	query, host = strings.ToLower(query), strings.ToLower(host)
	return strings.Contains(query, "://"+host) || strings.Contains(query, "="+host)
}

func (cl *Clause) matchesLinkSpelling(m *Message) bool {
	for _, l := range m.Links {
		if cl.spelled(linkHost(l.URL)) || slices.ContainsFunc(shownHosts(l.Text), cl.spelled) {
			return true
		}
	}
	return m.ifRead(false)
}

func (cl *Clause) matchesSenderSpelling(m *Message) bool {
	return slices.ContainsFunc(hosts(m.From), cl.spelled)
}

func (cl *Clause) spelled(host string) bool {
	return slices.ContainsFunc(spelling(host), func(s string) bool { return slices.Contains(cl.Values, s) })
}

// --- Hosts

// linkHost: the host a web link leads to, spelled as in the mail. Empty for everything else (mailto:, tel:, #top, cid:) and for what
// is no name.
func linkHost(link string) string {
	link = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' { // browsers drop them
			return -1
		}
		return r
	}, strings.TrimSpace(link))
	rest := link
	if !strings.HasPrefix(link, "//") {
		var scheme string
		scheme, rest, _ = strings.Cut(link, ":")
		if s := strings.ToLower(scheme); s != "http" && s != "https" {
			return ""
		}
	}
	rest = strings.TrimLeft(rest, `/\`)
	if i := strings.IndexAny(rest, `/\?#`); i >= 0 {
		rest = rest[:i]
	}
	rest = rest[strings.LastIndexByte(rest, '@')+1:] // „https://bank.example@evil.example/“ leads to evil.example
	if h, err := url.PathUnescape(rest); err == nil {
		rest = h
	}
	rest, _, _ = strings.Cut(rest, ":")
	rest = strings.TrimSuffix(rest, ".")
	if strings.ContainsFunc(rest, func(r rune) bool {
		return r <= unicode.MaxASCII && !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '.' && r != '_' || unicode.IsSpace(r)
	}) {
		return ""
	}
	return rest
}

// reShown: only what is meant as an address. Brands write themselves „Shop.example“ too, and those links lead anywhere.
var reShown = regexp.MustCompile(`(?i)(?:\bhttps?://|\bwww\.)[^\s<>"'()\[\]„“”|]+`)

// shownHosts: the hosts of the web addresses in the text of a link
func shownHosts(text string) (out []string) {
	if !strings.Contains(text, ".") {
		return nil
	}
	text = strings.Map(func(r rune) rune {
		if unsichtbar(r) { // also genuine senders, so that the mail program makes no link of their name
			return -1
		}
		return r
	}, text)
	for _, a := range reShown.FindAllString(text, -1) {
		if !strings.Contains(a, "://") {
			a = "http://" + a
		}
		if h := strings.TrimRight(linkHost(a), ".,;!…"); knownSuffix(h) {
			out = append(out, h)
		}
	}
	return out
}

// TextLinks: the web addresses in a plain text, which mail programs show as links
func TextLinks(text string) (out []Link) {
	for _, a := range reShown.FindAllString(text, -1) {
		l := Link{URL: a, Text: a}
		if !strings.Contains(a, "://") {
			l.URL = "http://" + a
		}
		out = append(out, l)
	}
	return out
}

var reMarkdown = regexp.MustCompile(`\[([^\[\]]*)\]\(\s*([^\s()]+)\s*\)`)

// Excerpt gives the mail a text that somebody has typed in to try the rules, with its links, also „[text](address)“.
func (m *Message) Excerpt(text string) {
	m.Body, m.Links = &text, nil
	rest := reMarkdown.ReplaceAllStringFunc(text, func(s string) string {
		l := reMarkdown.FindStringSubmatch(s)
		m.Links = append(m.Links, Link{URL: l[2], Text: l[1]})
		return " "
	})
	m.Links = append(m.Links, TextLinks(rest)...)
}

// knownSuffix: the name ends in a real top-level domain and has more than that („www.example.org“, not „www.version“).
func knownSuffix(host string) bool {
	d := OrgDomain(host)
	if d == "" {
		return false
	}
	_, icann := publicsuffix.PublicSuffix(d)
	return icann || strings.Contains(d[strings.LastIndexByte(d, '.')+1:], "example")
}

// --- Spelling

// spelling: what is odd about the letters of a domain. Umlauts and accents are not: müller.example is a name like any other.
func spelling(host string) (out []string) {
	labels := strings.Split(host, ".")
	for i, l := range labels {
		if len(l) > 4 && strings.EqualFold(l[:4], "xn--") {
			if u, err := idna.ToUnicode(l); err == nil {
				labels[i] = u
			}
		}
		labels[i] = norm.NFC.String(labels[i])
	}
	top := strings.ToLower(labels[len(labels)-1])
	add := func(s string, is bool) {
		if is && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, l := range labels {
		add(spellingCase, slices.ContainsFunc(strings.Split(l, "-"), swappedCase))
		if !strings.ContainsFunc(l, func(r rune) bool { return r > unicode.MaxASCII }) {
			continue
		}
		add(spellingForeign, strings.ContainsFunc(l, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }))
		add(spellingMixed, mixedLetters(l, top))
	}
	return out
}

// swappedCase: an I among small letters that reads as an l („paypaI“), or an l among capitals that reads as an I („lKEA“).
func swappedCase(word string) bool {
	rs := []rune(word)
	if smallAmongCapitals(rs) {
		return true
	}
	upper := 0
	for _, r := range rs {
		if unicode.IsUpper(r) {
			upper++
		}
	}
	for i, r := range rs {
		if r != 'I' || i == 0 || !unicode.IsLower(rs[i-1]) {
			continue
		}
		if i+1 == len(rs) {
			return true
		}
		// In „LinkedIn“ or „MeineImmobilien“ it begins a word. Such words go on with a consonant, an l is mostly followed by a vowel
		if next := rs[i+1]; unicode.IsLower(next) && (upper == 1 || strings.ContainsRune("aeiouy", next)) {
			return true
		}
	}
	return false
}

// smallAmongCapitals: l is the only small letter of a word in capitals.
func smallAmongCapitals(rs []rune) bool {
	upper, small := 0, 0
	for _, r := range rs {
		switch {
		case r == 'l':
			small++
		case unicode.IsUpper(r):
			upper++
		case unicode.IsLower(r):
			return false
		}
	}
	return small > 0 && upper >= 2
}

// Small letters of Cyrillic, Greek and Armenian that look like Latin ones
const lookLatin = "асеорхуіјѕԁԛԝһӏԍѵ" + "οαινυρ" + "օոսհցզ"

// asLatin are ranges with letters made to look like the plain ones (phonetic, wide and mathematical), and signs that look like the dot or
// the slash of an address or like nothing.
var asLatin = &unicode.RangeTable{
	R16: []unicode.Range16{{0xAD, 0xAD, 1}, {0x250, 0x2AF, 1}, {0x1D00, 0x1D7F, 1}, {0x200B, 0x200F, 1}, {0x2024, 0x2024, 1}, {0x2044, 0x2044, 1},
		{0x2060, 0x2064, 1}, {0x2100, 0x214F, 1}, {0x2215, 0x2215, 1}, {0x29F8, 0x29F8, 1}, {0x3002, 0x3002, 1}, {0xFEFF, 0xFEFF, 1}, {0xFF00, 0xFF61, 1}},
	R32: []unicode.Range32{{0x1D400, 0x1D7FF, 1}},
}

// mixedLetters: a word of a domain has letters that are not what they look like. top: the last part of the domain.
func mixedLetters(label, top string) bool {
	latin, foreign, asian, look := 0, 0, 0, 0
	for _, r := range label {
		switch {
		case unicode.Is(asLatin, r), r == 'ı' && top != "tr" && top != "az", 0x1E00 <= r && r <= 0x1EFF && r != 'ẞ' && top != "vn":
			return true
		case !unicode.IsLetter(r):
		case unicode.Is(unicode.Latin, r):
			latin++
		case isAsian(r):
			asian++ // names there have Latin letters in between
		default:
			if foreign++; strings.ContainsRune(lookLatin, unicode.ToLower(r)) {
				look++
			}
		}
	}
	// A whole word of look-alikes („аррӏе.com“) reads as Latin only where the rest of the address is
	return foreign > 0 && (latin > 0 || look == foreign && foreign > 1 && asian == 0 && isASCII(top))
}

func isAsian(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo)
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}
