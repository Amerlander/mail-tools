package search

import "context"

// Who checks the senders of a mailbox, for the assistant and the list of accounts. What was learned and the self-test decide it anew each
// time it is asked for, so it follows them by itself.

// Values of WhoChecks.By; "" as long as nobody has looked yet, or the DNS gave no answer
const (
	ByProvider = "provider" // its note counts
	BySelf     = "self"     // no note counts, Mail-Tools checks new mails
	ByFew      = "few"      // too few mails to tell; until then as BySelf
)

type WhoChecks struct {
	By string `json:"by"`
	// Changed, not with ByProvider: by the self-test the mails do not arrive as they were sent. Then Mail-Tools confirms what it can and never
	// says „nicht bestätigt“.
	Changed bool `json:"changed,omitempty"`
}

// WhoChecks the senders of an account. Also for a nil Service.
func (s *Service) WhoChecks(account string) (w WhoChecks) {
	j := s.Judge(account)
	if j == nil {
		return w
	}
	if providerFor(j.host) != nil {
		return WhoChecks{By: ByProvider}
	}
	if j.places == nil || j.kept == nil {
		return w
	}
	l, err := j.places.Get(account)
	if err != nil {
		return w
	}
	w.By = map[string]string{NotesLearned: ByProvider, NotesNone: BySelf, NotesFew: ByFew}[l.State]
	if w.By == BySelf || w.By == ByFew {
		t, err := j.kept.Test(account)
		w.Changed = err == nil && t.Decided() && !t.Sound()
	}
	return w
}

// WantsLook: Look could find out something that is not known yet.
func (c *Checks) WantsLook() bool {
	return c.learns() && (c.learnDue(true) || c.testDue(testAge))
}

// Look is for the first look at a mailbox: Learn, and Test where the provider's note does not count.
func (c *Checks) Look(ctx context.Context, heads [][]byte, load func(which []int) error) error {
	if !c.learns() {
		return nil
	}
	if c.learnDue(true) {
		if err := c.Learn(ctx, heads, load); err != nil {
			return err
		}
	}
	l, err := c.j.places.Get(c.j.account)
	if err != nil || l.State == NotesLearned || l.State == "" || !c.testDue(testAge) { // "": the DNS does not answer the test either
		return err
	}
	return c.Test(ctx, heads, load)
}
