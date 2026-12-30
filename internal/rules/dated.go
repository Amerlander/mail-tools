package rules

import (
	"strings"
	"time"

	"mail-tools/internal/lang"
)

// "datedAhead": "24h" holds if the sender dated the mail more than 24 hours after it was delivered, "datedBack": "7d" if they dated it more
// than 7 days before it set out. The delivery is the line the owner's mail server wrote into the mail itself (mailparse.Dating), not when the
// mail came into this mailbox (Arrived): so both hold alike on the server and in the backup, and copying old mails to another provider changes
// nothing. A mail without such lines, or without a date that can be read, meets neither.

// The limits of the rule dialog (FieldDated). A wrong time zone makes up to 14 hours, and servers try to deliver a mail for up to 5 days. How
// they were measured: rules/CLAUDE.md, „Dates that do not fit the delivery“.
const (
	aheadLimit = "24h"
	backLimit  = "7d"
)

// What FieldDated can be.
const (
	DatedAhead = "ahead"
	DatedBack  = "back"
)

// datedKeys: the keys of these conditions in the file, by the value of FieldDated.
var datedKeys = map[string]string{DatedAhead: "datedAhead", DatedBack: "datedBack"}

var datedLimits = map[string]string{DatedAhead: aheadLimit, DatedBack: backLimit}

func (cl *Clause) matchesDated(m *Message) bool {
	if cl.Key == "datedAhead" {
		return m.Ahead > cl.age
	}
	return m.Back > cl.age
}

// datedSimple: the value of FieldDated for this condition; empty with another limit than that of the dialog.
func (cl *Clause) datedSimple() string {
	for v, key := range datedKeys {
		if cl.Key == key && cl.Date == datedLimits[v] {
			return v
		}
	}
	return ""
}

// AsksDated: the rule compares the date of the mail with its delivery, which only the header of the mail tells.
func (r *Rule) AsksDated() bool { return r.When.names("datedAhead", "datedBack") }

// ParseDated reads how far the date of a mail is off, for a case and for „mail-tools check“: "+3d" after its delivery, "-30d" before.
func ParseDated(s string) (ahead, back time.Duration, err error) {
	rest, plus := strings.CutPrefix(s, "+")
	if !plus {
		var minus bool
		if rest, minus = strings.CutPrefix(s, "-"); !minus {
			rest = ""
		}
	}
	d, ok := parseAge(rest)
	switch {
	case !ok:
		return 0, 0, lang.Error("eine Abweichung wie +3d oder -30d")
	case plus:
		return d, 0, nil
	}
	return 0, d, nil
}
