// Package sendercheck finds out by itself whether the sender's domain is genuine: it checks the DKIM signatures of a mail
// (RFC 6376) with the keys in the DNS, for mails whose provider left no note about that (internal/search, authnote.go). What it
// found is kept in a file (Store), because keys vanish from the DNS.
//
// It says what it saw and does not judge by the age of a mail, which it does not know: whoever asks decides what a missing key
// means (docs/plan/sender-check-plan.md, „Own check“).
package sendercheck

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-msgauth/dkim"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// State of a mail after the check, in the words of search.Origin. There is no „failed“: a broken signature only does not confirm.
type State string

const (
	Confirmed   State = "confirmed"   // a valid signature of the domain in From covers the mail
	Unconfirmed State = "unconfirmed" // there is none
	Unchecked   State = "unchecked"   // there is one, but it could not be checked
)

// Reason why a mail is not confirmed.
type Reason string

// Unconfirmed
const (
	Unsigned Reason = "unsigned" // no signature at all
	Foreign  Reason = "foreign"  // only signatures of other domains; those are not checked, so nobody can be named as the signer
	NoSender Reason = "sender"   // From is missing, there twice, names several addresses or none with a registrable domain
	Broken   Reason = "broken"   // the signature does not fit the mail or the key, or leaves out a part of the body (l=)
	Unusable Reason = "unusable" // signature or key malformed, withdrawn or too weak
)

// Unchecked
const (
	Expired Reason = "expired" // the signature was valid for a while only, and that is over
	NoKey   Reason = "no-key"  // the DNS says clearly that the key does not exist. For a new mail that is as good as unsigned.
	NoDNS   Reason = "dns"     // the DNS did not answer: no result, never kept, ask again in the next run
)

// Result of a check.
type Result struct {
	State  State  `json:"state"`
	Reason Reason `json:"reason,omitempty"` // unless confirmed
	Domain string `json:"domain,omitempty"` // confirmed: the registrable domain in From
	// Covers: confirmed: which of the headers for unsubscribing one and the same valid signature covers, lower case. A header that
	// is there more often than signed is not covered.
	Covers []string `json:"covers,omitempty"`
}

// The headers in Covers
const (
	ListUnsubscribe     = "list-unsubscribe"
	ListUnsubscribePost = "list-unsubscribe-post"
)

// maxSignatures per mail: each one hashes the whole mail. In a mail with more, those of other domains are left out first, so
// they cannot crowd out the sender's own.
const maxSignatures = 8

// OfHead: what the header alone tells. ok = false: it holds a signature of the sender's domain, and that takes the whole mail.
func OfHead(raw []byte) (r Result, ok bool) {
	h := fields(raw)
	r, own, _ := signers(h, senderOrg(raw, h))
	return r, len(own) == 0
}

// signers: the signatures of a mail, those of the sender's domain org apart. Without any of those r is the result.
func signers(h []field, org string) (r Result, own, foreign []field) {
	if org == "" {
		return Result{State: Unconfirmed, Reason: NoSender}, nil, nil
	}
	for _, f := range h {
		if f.name != "dkim-signature" {
			continue
		}
		if rules.OrgDomain(signerOf(f.value)) == org {
			own = append(own, f)
		} else {
			foreign = append(foreign, f)
		}
	}
	r = Result{State: Unconfirmed, Reason: Unsigned}
	if len(foreign) > 0 {
		r.Reason = Foreign
	}
	return r, own, foreign
}

// Check checks the signatures of a whole mail. If ctx ends before, the result is NoDNS.
func (c *Checker) Check(ctx context.Context, raw []byte) Result {
	if mailparse.HeadEnd(raw) < 0 { // nothing but headers, without the empty line that ends them
		raw = append(slices.Clone(raw), "\r\n\r\n"...)
	}
	h := fields(raw)
	org := senderOrg(raw, h)
	r, own, foreign := signers(h, org)
	if len(own) == 0 {
		return r
	}
	if len(own)+len(foreign) > maxSignatures { // else the mail stays as it is, a signature may cover another one
		drop := foreign
		if len(own) > maxSignatures {
			drop = append(drop, own[maxSignatures:]...)
		}
		raw = without(raw, drop)
	}

	checked, err := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT:        func(name string) ([]string, error) { return c.key(ctx, name, org) },
		MaxVerifications: maxSignatures,
	})
	if err != nil {
		return Result{State: Unconfirmed, Reason: Unusable}
	}
	var best *Result
	reasons := map[Reason]bool{}
	for _, v := range checked {
		if !isASCII(v.Domain) || rules.OrgDomain(v.Domain) != org {
			continue // the library's reading of d= decides, not that of signerOf
		}
		if v.Err != nil {
			reasons[reasonOf(v)] = true
			continue
		}
		if covers := covered(h, v.HeaderKeys); best == nil || len(covers) > len(best.Covers) {
			best = &Result{State: Confirmed, Domain: org, Covers: covers}
		}
	}
	if best != nil {
		return *best
	}
	// Several signatures, none valid: first the reasons that leave open whether one of them is valid
	for _, r := range []Reason{NoDNS, Expired} {
		if reasons[r] {
			return Result{State: Unchecked, Reason: r}
		}
	}
	switch {
	case reasons[Broken]:
		return Result{State: Unconfirmed, Reason: Broken}
	case reasons[NoKey] && !reasons[Unusable]:
		return Result{State: Unchecked, Reason: NoKey}
	}
	return Result{State: Unconfirmed, Reason: Unusable}
}

// reasonOf: why a signature is not valid. The library knows only three kinds of errors; expired, missing key and malformed are all
// permanent ones. It looks at the date before it asks for the key.
func reasonOf(v *dkim.Verification) Reason {
	switch {
	case dkim.IsTempFail(v.Err):
		return NoDNS
	case !dkim.IsPermFail(v.Err):
		return Broken
	case strings.Contains(v.Err.Error(), noKeyText):
		return NoKey
	case !v.Expiration.IsZero() && time.Now().After(v.Expiration):
		return Expired
	}
	return Unusable
}

// field: a header with its place in the mail
type field struct {
	name, value string // name in lower case, value still folded
	start, end  int
}

// fields: the headers of a mail, split where the library splits them.
func fields(raw []byte) []field {
	var out []field
	for at := 0; at < len(raw); {
		end := len(raw)
		if i := bytes.IndexByte(raw[at:], '\n'); i >= 0 {
			end = at + i + 1
		}
		line := bytes.TrimSuffix(bytes.TrimSuffix(raw[at:end], []byte("\n")), []byte("\r"))
		if len(line) == 0 {
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && len(out) > 0 {
			out[len(out)-1].end = end
		} else {
			out = append(out, field{start: at, end: end})
		}
		at = end
	}
	for i := range out {
		f := &out[i]
		name, value, _ := strings.Cut(string(raw[f.start:f.end]), ":")
		f.name, f.value = strings.ToLower(strings.TrimSpace(name)), value
	}
	return out
}

// without: the mail without these headers
func without(raw []byte, drop []field) []byte {
	slices.SortFunc(drop, func(a, b field) int { return a.start - b.start })
	out := make([]byte, 0, len(raw))
	at := 0
	for _, f := range drop {
		out = append(out, raw[at:f.start]...)
		at = f.end
	}
	return append(out, raw[at:]...)
}

// senderOrg: the registrable domain of the address in From, as search.fromOrg has it: "" if that is not certain. With several From
// lines a signature covers one, and which one a program shows is anyone's guess.
func senderOrg(raw []byte, h []field) string {
	if count(h, "from") != 1 {
		return ""
	}
	a := mailparse.Sender(raw)
	if strings.Count(a, "@") != 1 {
		return ""
	}
	return rules.OrgDomain(a[strings.IndexByte(a, '@')+1:])
}

func count(h []field, name string) (n int) {
	for _, f := range h {
		if f.name == name {
			n++
		}
	}
	return n
}

// signerOf: d= of a signature, only to tell which ones to check
func signerOf(v string) string {
	for tag := range strings.SplitSeq(v, ";") {
		if name, value, ok := strings.Cut(tag, "="); ok && strings.TrimSpace(name) == "d" {
			return strings.Join(strings.Fields(value), "")
		}
	}
	return ""
}

func covered(h []field, signed []string) []string {
	var out []string
	for _, name := range []string{ListUnsubscribe, ListUnsubscribePost} {
		times := 0
		for _, s := range signed {
			if strings.EqualFold(s, name) {
				times++
			}
		}
		if n := count(h, name); n > 0 && times >= n {
			out = append(out, name)
		}
	}
	return out
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > 0x7e || r <= ' ' })
}
