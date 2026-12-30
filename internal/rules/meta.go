package rules

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// Conditions on what a mail says about itself beside sender, subject and text, and how they are combined:
//
//	"origin": "failed"                  whether the sender is genuine (internal/search, judge.go)
//	"replyTo": "other"                  where an answer would go
//	"senderInText": false               whether the text names the domain the mail comes from (a content rule)
//	"links", "disguisedLink", …         where its links lead (links.go)
//	"kind": "invoice"                   what sort of mail it is, by the set's own kinds.json
//	"atLeast": { "min": 2, "of": […] }  so many of these conditions hold
//
// None of the signs means anything alone: newsletters are signed by the service that sends them, and small firms do not sign at
// all. Only together with the kind of mail, or with each other, do they tell something.

// Values of Message.Origin and of "origin". There "unconfirmed" stands for both unsigned and foreign.
const (
	OriginConfirmed = "confirmed" // the domain in From is genuine
	OriginUnsigned  = "unsigned"  // no valid signature
	OriginForeign   = "foreign"   // signed, but only by another domain
	OriginFailed    = "failed"    // a check failed
	OriginUnchecked = "unchecked" // nobody could tell, or not in time: neither the provider nor Mail-Tools itself

	OriginUnconfirmed = "unconfirmed"
)

// Values of "replyTo"
const (
	replyNone     = "none"     // there is no Reply-To, answers go to the sender
	replySame     = "same"     // to the sender's domain
	replyOther    = "other"    // to another domain
	replyFreemail = "freemail" // to another domain, and that is a freemail provider: also "other"
)

// Origins are the values of Message.Origin.
var Origins = []string{OriginConfirmed, OriginUnsigned, OriginForeign, OriginFailed, OriginUnchecked}

var (
	originValues = append([]string{OriginUnconfirmed}, Origins...)
	replyValues  = []string{replyNone, replySame, replyOther, replyFreemail}
)

func (cl *Clause) matchesOrigin(m *Message) bool {
	if m.Origin == "" {
		m.asked = true
		return m.anyOrigin
	}
	return slices.Contains(cl.Values, m.Origin) ||
		(m.Origin == OriginUnsigned || m.Origin == OriginForeign) && slices.Contains(cl.Values, OriginUnconfirmed)
}

func (cl *Clause) matchesReplyTo(m *Message) bool {
	to := replyTo(m.From, m.Headers["reply-to"])
	return slices.Contains(cl.Values, to) || to == replyFreemail && slices.Contains(cl.Values, replyOther)
}

// AsksOrigin: does it depend on the origin of the mail which rule without text matches? Reading the origin takes the whole
// header of the mail from the server, so it is read only for those mails.
func AsksOrigin(rules []*Rule, m *Message, source string) bool {
	probe := *m
	probe.Origin, probe.asked = "", false
	ClassifyFirstPass(rules, &probe, source)
	return probe.asked
}

// AsksOriginByText: the same for the content rules, for a mail with its text.
func AsksOriginByText(rules []*Rule, m *Message, source string) bool {
	probe := *m
	probe.Origin, probe.asked = "", false
	ClassifySecondPass(rules, &probe, source)
	return probe.asked
}

// senderInText: the text names the sender's domain, at least its main part („shop“ of shop.example, however it is written). Whoever sends
// through somebody else's hijacked domain writes in the name of a firm that has nothing to do with it. A sender whose domain cannot be
// told or says nothing (freemail) counts as named.
func senderInText(m *Message) bool {
	senders := domains(m.From)
	if len(senders) == 0 || slices.ContainsFunc(senders, Freemail) {
		return true
	}
	text := lettersOf(m.bodyViews().folded)
	return slices.ContainsFunc(senders, func(d string) bool {
		name, _, _ := strings.Cut(d, ".")
		if u, err := idna.ToUnicode(name); err == nil {
			name = u
		}
		return strings.Contains(text, lettersOf(FoldText(name)))
	})
}

func lettersOf(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

var reAddress = regexp.MustCompile(`[^\s<>"',;:()\[\]]+@([^\s<>"',;:()\[\]]+)`)

// replyTo: where an answer goes, for the header Reply-To. With several addresses the one farthest from the sender counts. A sender
// whose domain cannot be told has no other domain either.
func replyTo(from, header string) string {
	senders := domains(from)
	out := replyNone
	if len(senders) == 0 {
		return out
	}
	for _, d := range domains(header) {
		switch {
		case slices.Contains(senders, d):
			if out == replyNone {
				out = replySame
			}
		case Freemail(d):
			return replyFreemail
		default:
			out = replyOther
		}
	}
	return out
}

// domains: the registrable domains of the addresses in „Name <address>, …“
func domains(s string) (out []string) {
	for _, h := range hosts(s) {
		if d := OrgDomain(h); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// hosts: the domains of the addresses, spelled as there. An address in a name does not count, where there is one in brackets.
func hosts(s string) (out []string) {
	if i := strings.IndexByte(s, '<'); i >= 0 {
		var in strings.Builder
		for rest := s; ; {
			_, after, ok := strings.Cut(rest, "<")
			if !ok {
				break
			}
			a, tail, _ := strings.Cut(after, ">")
			in.WriteString(a + " ")
			rest = tail
		}
		s = in.String()
	}
	for _, a := range reAddress.FindAllStringSubmatch(s, -1) {
		out = append(out, a[1])
	}
	return out
}

// OrgDomain: the registrable domain (mail.example.co.uk -> example.co.uk), "" if there is none
func OrgDomain(domain string) string {
	d, err := idna.ToASCII(strings.ToLower(strings.TrimSuffix(domain, ".")))
	if err != nil || d == "" {
		return ""
	}
	d, err = publicsuffix.EffectiveTLDPlusOne(d)
	if err != nil {
		return ""
	}
	return d
}

// Freemail: with these domains the domain says nothing about the person.
func Freemail(domain string) bool { return freemail[domain] }

var freemail = map[string]bool{"gmail.com": true, "googlemail.com": true, "outlook.com": true, "outlook.de": true, "hotmail.com": true,
	"hotmail.de": true, "live.com": true, "live.de": true, "msn.com": true, "yahoo.com": true, "yahoo.de": true, "ymail.com": true, "aol.com": true,
	"gmx.de": true, "gmx.net": true, "gmx.at": true, "gmx.ch": true, "gmx.com": true, "web.de": true, "t-online.de": true, "freenet.de": true,
	"arcor.de": true, "icloud.com": true, "me.com": true, "mac.com": true, "posteo.de": true, "posteo.net": true, "mailbox.org": true,
	"proton.me": true, "protonmail.com": true, "pm.me": true, "mail.de": true, "online.de": true, "vodafone.de": true, "bluewin.ch": true,
	"aon.at": true, "chello.at": true, "mail.com": true, "email.de": true, "yandex.ru": true, "mail.ru": true}

// --- atLeast

// atLeast: so many of the conditions of the clause hold.
func (cl *Clause) atLeast(m *Message) bool {
	hits := 0
	for i, c := range cl.Conds {
		if hits+len(cl.Conds)-i < cl.Min {
			return false
		}
		if c.Matches(m) {
			if hits++; hits >= cl.Min {
				return true
			}
		}
	}
	return false
}

func oneOrList(s []string) any {
	if len(s) == 1 {
		return s[0]
	}
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}
