package rules

import (
	"encoding/json"
	"sync"

	"mail-tools/internal/lang"
)

// Asking every rule about every case takes seconds, and a draft is checked again with every look at it and every step that somebody or the
// assistant makes. What a condition says about a mail never changes, so the answers are kept: then only a rule or a case that is new is asked.

// caseAnswers knows which condition matches which case.
type caseAnswers struct {
	mu    sync.Mutex
	cases map[string]int // the mail of a case -> its number
	conds map[string]*answered
}

// answered is what one condition said, by the number of the case.
type answered struct{ known, yes []uint64 }

// So many are kept, some sets of rules in turn; then it begins anew.
const (
	casesKept = 20000
	condsKept = 4000
)

var (
	answersMu sync.Mutex
	answers   *caseAnswers
)

// caseCheck asks rules about cases, for one look at a set of rules.
type caseCheck struct {
	*caseAnswers
	of map[*Rule]*answered
}

func newCaseCheck() caseCheck {
	answersMu.Lock()
	defer answersMu.Unlock()
	if answers == nil || answers.full() {
		answers = &caseAnswers{cases: map[string]int{}, conds: map[string]*answered{}} // who still asks the old one keeps it
	}
	return caseCheck{answers, map[*Rule]*answered{}}
}

func (a *caseAnswers) full() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cases) > casesKept || len(a.conds) > condsKept
}

// classify is Classify for the mail of a case.
func (x caseCheck) classify(rs []*Rule, c Case) *Rule {
	x.mu.Lock()
	defer x.mu.Unlock()
	mail := c
	mail.Account, mail.Expect = "", nil // say nothing about the mail
	key := asKey(mail)
	n, ok := x.cases[key]
	if !ok {
		n = len(x.cases)
		x.cases[key] = n
	}
	var m *Message // only made if somebody has to look at it
	matches := func(r *Rule, _ *Message) bool {
		a := x.of[r]
		if a == nil {
			key := asKey(r.When)
			if a = x.conds[key]; a == nil {
				a = &answered{}
				x.conds[key] = a
			}
			x.of[r] = a
		}
		i, bit := n/64, uint64(1)<<(n%64)
		for len(a.known) <= i {
			a.known, a.yes = append(a.known, 0), append(a.yes, 0)
		}
		if a.known[i]&bit == 0 {
			if m == nil {
				m = c.Message()
			}
			if r.When.Matches(m) {
				a.yes[i] |= bit
			}
			a.known[i] |= bit
		}
		return a.yes[i]&bit != 0
	}
	return classify(rs, &Message{Body: c.Body, Unread: !c.Read}, "INBOX", matches)
}

// asKey: all of a condition or a mail as text, with the lists and the kinds of mail that a condition names.
func asKey(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // plain data
	}
	return hash(b)
}

// check: which rule takes the mail, and what is wrong with that.
func (x caseCheck) check(c Case, rs []*Rule) (*Rule, error) {
	got, want := x.classify(rs, c), "keine Regel"
	if c.Expect != nil {
		want = *c.Expect
	}
	switch {
	case c.Expect == nil && (got == nil || got.Stays()):
		return got, nil
	case got == nil:
		return nil, lang.Errorf("keine Regel trifft, erwartet: %s", want)
	case got.Folder != want:
		return got, lang.Errorf("Regel %s -> %s, erwartet: %s", got.ID, got.Folder, want)
	case c.Body != nil && !got.UsesBody():
		return got, lang.Errorf("Regel %s trifft schon ohne den Text", got.ID) // so the case does not test the content rule
	}
	return got, nil
}
