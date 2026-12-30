package rules

import "slices"

// What an own rule rests on, for the dialog, the preview and the tools of agents.

// What Weak finds: the only thing such a rule goes by.
const (
	WeakKind        = "kind"        // what the mail claims to be
	WeakNotKind     = "notKind"     // what it is not, which holds for nearly every mail
	WeakConfirmed   = "confirmed"   // the address is genuine, also that of an advertiser
	WeakUnconfirmed = "unconfirmed" // nothing confirms the address, as with many small senders
	WeakOlder       = "older"       // how long it has been there, which every mail comes to in the end
	WeakRead        = "read"        // whether the owner has read it, which says nothing about the mail
)

// Weak: a rule with these conditions rests on one weak sign alone, and on which; empty if not. Own rules come before the spam
// protection, so a rule by the kind of mail alone files forgeries too. Sender, recipient or subject make it a rule about
// something, and so do kind and origin together. Whether a mail was read never does, nor how old it is. The dialog has the same in regeleditor.js (schwach).
func Weak(conditions []Condition) string {
	weak := ""
	if slices.ContainsFunc(conditions, func(c Condition) bool { return c.Field == FieldOlder }) {
		weak = WeakOlder
	} else if len(conditions) > 0 {
		weak = WeakRead
	}
	for _, c := range conditions {
		if c.Field == FieldRead || c.Field == FieldOlder {
			continue
		}
		if weak == WeakRead || weak == WeakOlder {
			weak = ""
		}
		switch {
		case c.Field == FieldKind && (weak == "" || weak == WeakNotKind || weak == WeakKind):
			if c.Not && weak == "" {
				weak = WeakNotKind
			} else if !c.Not {
				weak = WeakKind
			}
		case c.Field == FieldOrigin && weak == "" && c.Value == OriginConfirmed:
			weak = WeakConfirmed
		case c.Field == FieldOrigin && weak == "":
			weak = WeakUnconfirmed
		default:
			return ""
		}
	}
	return weak
}

// Uses: one of the conditions the interface can edit asks for this field.
func (r *Rule) Uses(field string) bool {
	return slices.ContainsFunc(r.Simple(), func(c Condition) bool { return c.Field == field })
}

// ReadState: whether the rule asks for mails that were read (Read) or not (Unread), as the interface can edit it; empty if for neither.
func (r *Rule) ReadState() string {
	for _, c := range r.Simple() {
		if c.Field == FieldRead {
			return c.Value
		}
	}
	return ""
}

// An answer to a condition of which not all is known.
type answer int

const (
	no answer = iota
	open
	yes
)

func answerOf(b bool) answer {
	if b {
		return yes
	}
	return no
}

// Indexed: does the condition hold for a mail of which only sender, recipients and subject are known, as in the search index? may: it
// is not ruled out; sure: nothing else about the mail can change that.
func (c *Cond) Indexed(m *Message) (may, sure bool) {
	a := c.indexed(m)
	return a != no, a != open
}

func (c *Cond) indexed(m *Message) answer {
	out := yes
	for i := range c.Clauses {
		if out = min(out, c.Clauses[i].indexed(m)); out == no {
			break
		}
	}
	return out
}

func (cl *Clause) indexed(m *Message) answer {
	switch cl.Key {
	case "from", "to", "subject", "nameSpelling", "subjectSpelling",
		"read", "youngerThan": // nothing in the backup tells more about that than m does
		return answerOf(cl.matches(m))
	case "kind":
		out := no
		for _, k := range cl.Kinds {
			out = max(out, k.When.indexed(m))
		}
		return out
	case "all":
		out := yes
		for _, c := range cl.Conds {
			out = min(out, c.indexed(m))
		}
		return out
	case "any":
		out := no
		for _, c := range cl.Conds {
			out = max(out, c.indexed(m))
		}
		return out
	case "atLeast":
		hits, maybe := 0, 0
		for _, c := range cl.Conds {
			switch c.indexed(m) {
			case yes:
				hits++
			case open:
				maybe++
			}
		}
		switch {
		case hits >= cl.Min:
			return yes
		case hits+maybe < cl.Min:
			return no
		}
		return open
	case "not":
		return yes - cl.Not.indexed(m)
	}
	return open
}
