package search

import (
	"slices"
	"strings"
	"time"

	"mail-tools/internal/rules"
)

// Spam rules leave senders alone whom the owner knows. Many of them go by a name or a few words, and those stand in genuine mail
// too: „DHL Paketshop Müller“, a notary who writes about an inheritance. That the sender's domain is confirmed proves nothing here,
// fraudsters confirm theirs as well.
//
// It is no condition of the rules, which decide by the mail alone: whom the owner knows changes with time (rules/CLAUDE.md). So everything
// that asks which rule sorts a mail asks here, and gets the first rule that is not to be passed over. A nil *Senders passes over none.

// Spares: this rule, which matches the mail, counts as not matching, because it would put a mail of somebody the owner knows among the
// spam. Never the owner's own rules, nor one that goes by the address of the sender (rules.Rule.NamesSender): both are a decision about just
// this sender, such as a shop whose advertising the owner calls spam although its orders are filed. And never if the sender check
// failed. A sender at the owner's own domain has to be confirmed, because that is what spam likes to put there; the owner's own
// addresses are not known at all.
func (x *Senders) Spares(r *rules.Rule, m *rules.Message) bool {
	return x != nil && spamRule(r) && m.Origin != rules.OriginFailed && x.Known(m.From) &&
		(m.Origin == rules.OriginConfirmed || !x.atHome(m.From)) && !r.NamesSender(m)
}

// spamRule: a rule of the set, not of the owner, that puts mails among the spam. Also one of a group that is off: it holds back what it would
// move if it were on, and that is no mail of somebody the owner knows.
func spamRule(r *rules.Rule) bool { return !r.Own && ToSpam(r) }

// ToSpam: the rule, whoever made it, puts mails among the spam.
func ToSpam(r *rules.Rule) bool {
	return strings.HasPrefix(r.Folder, "spam") || IsSpamFolder(strings.Join(r.Path, "/"))
}

// atHome: the sender is at the domain of one of the owner's addresses, freemail aside.
func (x *Senders) atHome(from string) bool {
	org := rules.OrgDomain(domainOf(senderAddress(from)))
	if org == "" || rules.Freemail(org) {
		return false
	}
	for a := range x.own {
		if rules.OrgDomain(domainOf(a)) == org {
			return true
		}
	}
	return false
}

// maySpare: whether Spares says yes can depend on the origin of the mail.
func (x *Senders) maySpare(r *rules.Rule, m *rules.Message) bool {
	probe := *m
	probe.Origin = rules.OriginConfirmed
	return x.Spares(r, &probe)
}

type pass func(rs []*rules.Rule, m *rules.Message, source string) *rules.Rule

func (x *Senders) classify(p pass, rs []*rules.Rule, m *rules.Message, source string) (r, spared *rules.Rule) {
	for {
		r = p(rs, m, source)
		if r == nil || !x.Spares(r, m) {
			return r, spared
		}
		if spared == nil {
			spared = r
		}
		rs = after(rs, r)
	}
}

// after: the rules that come after r. Those before it did not match.
func after(rs []*rules.Rule, r *rules.Rule) []*rules.Rule { return rs[slices.Index(rs, r)+1:] }

// FirstPass is rules.ClassifyFirstPass for a mail whose sender the owner may know. spared: the first rule that was passed over for that,
// nil if none was.
func (x *Senders) FirstPass(rs []*rules.Rule, m *rules.Message, source string) (r, spared *rules.Rule) {
	return x.classify(rules.ClassifyFirstPass, rs, m, source)
}

// SecondPass: the same for rules.ClassifySecondPass.
func (x *Senders) SecondPass(rs []*rules.Rule, m *rules.Message, source string) (r, spared *rules.Rule) {
	return x.classify(rules.ClassifySecondPass, rs, m, source)
}

// Classify: the same for rules.Classify.
func (x *Senders) Classify(rs []*rules.Rule, m *rules.Message, source string) (r, spared *rules.Rule) {
	r, spared = x.FirstPass(rs, m, source)
	if r != nil {
		return r, spared
	}
	r, byText := x.SecondPass(rs, m, source)
	if spared == nil {
		spared = byText
	}
	return r, spared
}

// Passed is a rule for spam that matches a mail and does not count.
type Passed struct {
	Rule  *rules.Rule
	Known bool // because the owner knows the sender (Spares); else because its group is switched off
}

// Passed: those rules, in their order, up to the first one that would sort the mail: what comes after that never has its turn, and is
// written for the mails the others leave. Unlike with Classify a rule that is off does not end it, so each sign the mail shows is there.
func (x *Senders) Passed(rs []*rules.Rule, m *rules.Message, source string) (out []Passed) {
	for _, p := range []pass{rules.ClassifyFirstPass, rules.ClassifySecondPass} {
		rest := rs
		for r := p(rest, m, source); r != nil; r = p(rest, m, source) {
			known := x.Spares(r, m)
			if !known && !(r.Off && spamRule(r)) {
				return out
			}
			out, rest = append(out, Passed{r, known}), after(rest, r)
		}
	}
	return out
}

// Wait says what becomes of a mail that stays in the inbox for now.
type Wait struct {
	Until time.Time   // not before that; zero: no time to wait for
	Read  bool        // not before the owner has read it
	Then  *rules.Rule // sorts it from then on; nil: none, or only one by a text that was not read
}

// AfterWait: r leaves the mail in the inbox for a time or until it is read (rules.Rule.Waits), or r is nil because no rule matches now;
// one may once the mail is older or read.
func (x *Senders) AfterWait(rs []*rules.Rule, m *rules.Message, source string, r *rules.Rule) (w Wait) {
	later := *m
	for w.Then = r; ; w.Then, _ = x.Classify(rs, &later, source) {
		switch {
		case w.Then == nil:
			next := x.nextRule(rs, &later, source)
			if next == nil {
				return w
			}
			if !next.Now.Equal(later.Now) {
				w.Until = next.Now
			}
			w.Read = w.Read || later.Unread && !next.Unread
			later = *next
		case !w.Then.Waits():
			return w
		default:
			later.Now = w.Then.Until(&later)
			if w.Then.When.Matches(&later) { // however old it gets
				later.Unread, w.Read = false, true
			} else {
				w.Until = later.Now
			}
		}
	}
}

// nextRule: the mail as it is when a rule matches it for the first time, although none does now; nil: never.
func (x *Senders) nextRule(rs []*rules.Rule, m *rules.Message, source string) *rules.Message {
	rs = rules.Changing(rs) // no other can
	if len(rs) == 0 {
		return nil
	}
	unread := []bool{false}
	if m.Unread {
		unread = []bool{true, false}
	}
	for _, unread := range unread {
		for _, at := range append([]time.Time{m.Now}, rules.Limits(rs, m)...) {
			later := *m
			later.Unread, later.Now = unread, at
			if r, _ := x.Classify(rs, &later, source); r != nil {
				return &later
			}
		}
	}
	return nil
}

// AsksOrigin is rules.AsksOrigin, also for mails where the origin says whether a rule is passed over.
func (x *Senders) AsksOrigin(rs []*rules.Rule, m *rules.Message, source string) bool {
	return rules.AsksOrigin(rs, m, source) || x.firstMaySpare(rules.ClassifyFirstPass, rs, m, source)
}

// AsksOriginByText: the same for rules.AsksOriginByText.
func (x *Senders) AsksOriginByText(rs []*rules.Rule, m *rules.Message, source string) bool {
	return rules.AsksOriginByText(rs, m, source) || x.firstMaySpare(rules.ClassifySecondPass, rs, m, source)
}

func (x *Senders) firstMaySpare(p pass, rs []*rules.Rule, m *rules.Message, source string) bool {
	if x == nil || !x.Known(m.From) { // most mails, and going through the rules takes the most time of a run
		return false
	}
	r := p(rs, m, source)
	return r != nil && x.maySpare(r, m)
}

// AsksLinks is rules.AsksLinks, also for the rules after one that may be passed over.
func (x *Senders) AsksLinks(rs []*rules.Rule, m *rules.Message, source string) bool {
	for !rules.AsksLinks(rs, m, source) {
		if x == nil || !x.Known(m.From) {
			return false
		}
		r := rules.ClassifySecondPass(rs, m, source)
		if r == nil || !x.maySpare(r, m) {
			return false
		}
		rs = after(rs, r)
	}
	return true
}

// WantsSent: a spam rule could sort this mail, and its sender is not known. Then it is worth looking whom the owner has written to since the
// index was updated (Wrote).
func (x *Senders) WantsSent(rs []*rules.Rule, m *rules.Message, source string) bool {
	if x == nil || senderAddress(m.From) == "" || x.Known(m.From) || x.Own(m.From) {
		return false
	}
	if r := rules.ClassifyFirstPass(rs, m, source); r != nil {
		return spamRule(r)
	}
	return slices.ContainsFunc(rs, func(r *rules.Rule) bool { return r.UsesBody() && spamRule(r) })
}

// Knowing: somebody who knows these senders and nobody else, to try out rules.
func Knowing(from ...string) *Senders {
	x := &Senders{own: map[string]bool{}, known: map[string]bool{}}
	for _, f := range from {
		if a := senderAddress(f); a != "" {
			x.know(a)
		}
	}
	return x
}

// As gives the one of Knowing an address of their own.
func (x *Senders) As(own string) *Senders {
	x.own[own] = true
	return x
}
