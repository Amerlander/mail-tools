package rules

import (
	"slices"
	"strings"
)

// An own rule for mails that were read ("read": true) also keeps those the owner has not read yet: a mail its other conditions fit stays in
// the inbox until then, whichever rule would sort it at once. It needs no second rule for that, and none is made: what keeps the mail is
// derived from the rule each time the rules are read (Rule.hold), so it changes and ends with the rule.
//
// It comes before all other rules, wherever the rule stands among the own ones. Two of those in front of it go first: one that leaves the mail
// in the inbox itself, and one that puts it among the spam, or „Als Spam markieren“ would do nothing for the sender until the mail is read.
//
// Only own rules do this. In the other files a rule for read mails says nothing about unread ones: 98-gelesen.json is the last one, so that every
// other rule has its turn before. A content rule keeps its mails only from other content rules, as nobody reads the text of a mail that a
// rule without it matches.

// keeper is what keeps the unread mails of an own rule in the inbox: it Waits, under the ID of the rule. nil if the rule does not ask for read mails.
func (r *Rule) keeper() *Rule {
	when := r.When.untilRead()
	if when == nil {
		return nil
	}
	k := *r
	k.Folder, k.Path, k.notJunk, k.Suggest, k.When, k.isKeeper = InboxKey, nil, nil, false, when, true
	return &k
}

// Keeps: this is no rule of a file, but what keeps the unread mails of the own rule with this ID.
func (r *Rule) Keeps() bool { return r.isKeeper }

// untilRead: the condition for the same mails while they are unread; nil if this one does not need a mail that was read.
func (c *Cond) untilRead() *Cond {
	out, asks := &Cond{Clauses: slices.Clone(c.Clauses)}, false
	for i := range out.Clauses {
		switch cl := &out.Clauses[i]; {
		case cl.Key == "read" && cl.Yes:
			cl.Yes, asks = false, true
		case cl.Key == "not" && len(cl.Not.Clauses) == 1 && cl.Not.Clauses[0].Key == "read" && !cl.Not.Clauses[0].Yes:
			*cl, asks = Clause{Key: "read"}, true
		case cl.Key == "all":
			cl.Conds = slices.Clone(cl.Conds)
			for j, x := range cl.Conds {
				if x = x.untilRead(); x != nil {
					cl.Conds[j], asks = x, true
				}
			}
		}
	}
	if !asks {
		return nil
	}
	return out
}

// keptBy: what keeps this mail in the inbox because it is unread, or the own rule in front that goes first; nil if nothing does. first: the
// first of some rules that matches the mail in this pass.
func keptBy(rules []*Rule, m *Message, first func(...*Rule) *Rule) *Rule {
	if !m.Unread {
		return nil
	}
	for i, r := range rules {
		if r.hold == nil || first(r.hold) == nil {
			continue
		}
		if before := first(rules[:i]...); before != nil && (before.Stays() || before.toSpam()) {
			return before
		}
		if r.Stays() { // read or not, the mail stays for good
			return r
		}
		return r.hold
	}
	return nil
}

func (r *Rule) toSpam() bool {
	return strings.HasPrefix(r.Folder, "spam") || len(r.Path) > 0 && strings.HasPrefix(lc(r.Path[0]), "spam")
}

// keepersFirst: the rules as this mail meets them, for whoever only asks what they need to know about it.
func keepersFirst(rules []*Rule, m *Message) []*Rule {
	if !m.Unread {
		return rules
	}
	var out []*Rule
	for _, r := range rules {
		if r.hold != nil {
			out = append(out, r.hold)
		}
	}
	return append(out, rules...)
}
