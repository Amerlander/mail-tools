package rules

import (
	"regexp"
	"slices"
	"strconv"
	"time"

	"mail-tools/internal/lang"
)

// "youngerThan": "15m" holds while the mail server has had the mail for less than 15 minutes ("24h", "7d"). It counts from the arrival
// there, never from the Date header, which the sender writes. Where the arrival is not known, as in the backup, it never holds.
//
// With it a rule of any file may leave mails in the inbox (InboxKey) for a time: a sign-in code is worth something for minutes, then the rule
// stops matching and the next one sorts the mail. The rule has to end by itself, so what it asks for must need a young mail (ages).
//
// "read": false does the same until the owner has read the mail, and "read": true holds from then on: a notice that must not be overlooked
// is done with once it was seen. The mail server only says whether a mail is read, never since when. Where nobody can tell (the backup), a
// mail counts as read, as it counts as old there. An own rule with "read": true needs no other one for the time before (hold.go).

var ageForm = regexp.MustCompile(`^([1-9]\d{0,3})([mhd])$`)

var ageUnits = map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}

// parseAge reads "15m", "24h" or "7d".
func parseAge(s string) (time.Duration, bool) {
	m := ageForm.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return time.Duration(n) * ageUnits[m[2]], true
}

// AgeText: such an age in words, „15 Minuten“, „24 Stunden“, „7 Tage“.
func AgeText(d time.Duration) string {
	n, one, more := d/time.Minute, lang.T("Minute"), lang.T("Minuten")
	switch {
	case d%(24*time.Hour) == 0 && d > 24*time.Hour:
		n, more = d/(24*time.Hour), lang.T("Tage")
	case d%time.Hour == 0:
		n, one, more = d/time.Hour, lang.T("Stunde"), lang.T("Stunden")
	}
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(int(n)) + " " + more
}

func (m *Message) now() time.Time {
	if m.Now.IsZero() {
		return time.Now()
	}
	return m.Now
}

func (cl *Clause) matchesAge(m *Message) bool {
	return !m.Arrived.IsZero() && m.now().Sub(m.Arrived) < cl.age
}

// "not": { "youngerThan": "30d" } is „älter als 30 Tage“: the dialog has it as FieldOlder, in whole days. Such a rule keeps no mail back: until it is
// old enough the other rules have their turn, and it gets what they leave where it is.

const olderMax = 9999 // days, as many as ageForm takes

// older: the age from which on this condition holds; false if it says anything else.
func (cl *Clause) older() (time.Duration, bool) {
	if cl.Key != "not" || len(cl.Not.Clauses) != 1 || cl.Not.Clauses[0].Key != "youngerThan" {
		return 0, false
	}
	return cl.Not.Clauses[0].age, true
}

// olderDays: that age in days as the dialog has it; 0 if it is another condition, or not in whole days.
func (cl *Clause) olderDays() int {
	d, _ := cl.older()
	if d%(24*time.Hour) != 0 {
		return 0
	}
	return int(d / (24 * time.Hour))
}

// days: the number of a condition with FieldOlder; 0 if it is none that can be.
func (c Condition) days() int {
	n, err := strconv.Atoi(c.Value)
	if err != nil || n < 1 || n > olderMax {
		return 0
	}
	return n
}

// OlderThan: how old a mail has to be for this rule, as the interface can edit it; 0 if it does not ask for that.
func (r *Rule) OlderThan() (out time.Duration) {
	for _, c := range r.Simple() {
		if c.Field == FieldOlder {
			out = max(out, time.Duration(c.days())*24*time.Hour)
		}
	}
	return out
}

// ages: the condition holds only for mails that are young or not read, so for each it is over one day.
func (c *Cond) ages() bool {
	return slices.ContainsFunc(c.Clauses, func(cl Clause) bool {
		switch cl.Key {
		case "youngerThan":
			return true
		case "read":
			return !cl.Yes
		case "all":
			return slices.ContainsFunc(cl.Conds, (*Cond).ages)
		case "any", "atLeast":
			enough := 1
			if cl.Key == "atLeast" {
				enough = cl.Min
			}
			for _, x := range cl.Conds {
				if !x.ages() {
					enough--
				}
			}
			return enough > 0
		case "kind":
			return !slices.ContainsFunc(cl.Kinds, func(k *Kind) bool { return !k.When.ages() })
		}
		return false
	})
}

// limits: every age the condition names.
func (c *Cond) limits() (out []time.Duration) {
	for _, cl := range c.Clauses {
		if cl.Key == "youngerThan" {
			out = append(out, cl.age)
		}
		for _, x := range cl.Conds {
			out = append(out, x.limits()...)
		}
		for _, k := range cl.Kinds {
			out = append(out, k.When.limits()...)
		}
		if cl.Not != nil {
			out = append(out, cl.Not.limits()...)
		}
	}
	return out
}

// names: the condition names one of these keys somewhere.
func (c *Cond) names(keys ...string) bool {
	return slices.ContainsFunc(c.Clauses, func(cl Clause) bool {
		in := func(x *Cond) bool { return x.names(keys...) }
		return slices.Contains(keys, cl.Key) || slices.ContainsFunc(cl.Conds, in) || cl.Not != nil && in(cl.Not) ||
			slices.ContainsFunc(cl.Kinds, func(k *Kind) bool { return in(k.When) })
	})
}

// Waits: the rule leaves its mails in the inbox for a time only, or until they are read.
func (r *Rule) Waits() bool { return r.Stays() && r.When.ages() }

// Changing: the rules that may match a mail later although they do not now, because it gets older or is read.
func Changing(rules []*Rule) (out []*Rule) {
	for _, r := range rules {
		if r.When.names("youngerThan", "read") {
			out = append(out, r)
		}
	}
	return out
}

// Limits: the moments at which the mail gets too old for a condition of these rules, from now on.
func Limits(rules []*Rule, m *Message) (out []time.Time) {
	if m.Arrived.IsZero() {
		return nil
	}
	for _, r := range rules {
		for _, d := range r.When.limits() {
			if at := m.Arrived.Add(d); at.After(m.now()) {
				out = append(out, at)
			}
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return slices.CompactFunc(out, time.Time.Equal)
}

// Until: when the rule, which matches the mail now and Waits, stops matching it by the time alone; now if only reading the mail ends it.
func (r *Rule) Until(m *Message) time.Time {
	limits := r.When.limits()
	slices.Sort(limits)
	later := *m
	for _, d := range limits {
		if later.Now = m.Arrived.Add(d); later.Now.After(m.now()) && !r.When.Matches(&later) {
			return later.Now
		}
	}
	return m.now()
}

// ParseAge reads the age of a mail as the format writes it, for „mail-tools check“.
func ParseAge(s string) (time.Duration, error) {
	d, ok := parseAge(s)
	if !ok {
		return 0, lang.Error("ein Alter wie 5m, 23h oder 2d")
	}
	return d, nil
}

// WithoutWaiting: the rules as they are for mails that have waited long enough.
func WithoutWaiting(rules []*Rule) []*Rule {
	return slices.DeleteFunc(slices.Clone(rules), (*Rule).Waits)
}
