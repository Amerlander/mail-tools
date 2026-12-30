package search

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/sendercheck"
)

// Who says where a mail comes from: the note of the owner's mail provider if one counts (authnote.go), else the kept result of
// Mail-Tools' own check (internal/sendercheck). Everything that wants to know asks a Judge, which looks nothing up in the DNS. Only
// sorting and the step after the index (sendercheck.go) check mails, with Checks. Why it is so: docs/plan/sender-check-plan.md.

// newFor: so long after its delivery a mail is new. Only a new one can turn out „not confirmed“: later the key is often gone from
// the DNS, and that says nothing about the sender any more.
const newFor = 14 * 24 * time.Hour

// Judge knows where the mails of one account come from. nil: all of them are unchecked.
type Judge struct {
	account, host string // host: its IMAP server
	kept          *sendercheck.Store
	lookup        sendercheck.Lookup
	places        *PlaceStore // where unknown providers put their notes
	backedUp      func() bool // the backup holds mails of the account; nil: not known
}

// Judge of an account. Nil for a nil Service.
func (s *Service) Judge(account string) *Judge {
	if s == nil {
		return nil
	}
	host := ""
	if s.o.Hosts != nil {
		if hosts, err := s.o.Hosts(); err == nil {
			host = hosts[account]
		}
	}
	return &Judge{account, host, s.o.SenderChecks, s.o.KeyLookup, s.o.SenderNotes, func() bool { return s.Indexed(account) }}
}

// AsOfNow is the judge for a run that backs mails up before it sorts: it goes on as if the backup were as it is now.
func (j *Judge) AsOfNow() *Judge {
	if j == nil || j.backedUp == nil {
		return j
	}
	now, there := *j, j.backedUp()
	now.backedUp = func() bool { return there }
	return &now
}

// provider: whose notes count in this mail, by the fixed rules or by what was learned; nil if none do.
func (j *Judge) provider(h []headerLine) *provider {
	if j == nil {
		return nil
	}
	if p := providerFor(j.host); p != nil {
		return p
	}
	at, ok := delivered(h)
	if j.places == nil || !ok {
		return nil
	}
	l, err := j.places.Get(j.account)
	if err != nil {
		return nil
	}
	return learnedProvider(l.at(at), h)
}

// noted: what the mail provider says about the sender of a mail
func (j *Judge) noted(h []headerLine, from string) Origin { return originOf(h, j.provider(h), from) }

// gap: what is missing for a verdict on a mail
type gap int

const (
	settled  gap = iota
	openMail     // it is new, and nobody has checked it yet
	openTest     // it would not be confirmed, but the self-test of the mailbox does not (yet) allow to say so
)

// origin of a mail. raw is the mail or its whole header, from the address in From.
func (j *Judge) origin(raw []byte, from string) (Origin, gap) {
	if j == nil {
		return Origin{State: OriginUnchecked, Domain: fromOrg(headerLines(raw), from)}, settled
	}
	h := headerLines(raw)
	o := j.noted(h, from)
	if o.State != OriginUnchecked || j.kept == nil {
		return o, settled
	}
	at, arrived := delivered(h)
	k, ok, err := j.kept.Get(raw)
	switch {
	case err != nil: // without the file nothing is confirmed, and nothing set aside either
		return o, settled
	case !ok && arrived && isNew(at, time.Now()):
		return o, openMail
	case !ok:
		return o, settled
	case k.State == sendercheck.Confirmed:
		if k.Domain == o.Domain {
			o.State = OriginConfirmed
		}
		return o, settled
	case !arrived || !newOn(at, k.Day):
		return o, settled
	case k.State == sendercheck.Unchecked && k.Reason != sendercheck.NoKey && !(k.Reason == sendercheck.Expired && expiredBefore(h, o.Domain, at)):
		return o, settled
	}
	if t, err := j.kept.Test(j.account); err != nil {
		return o, settled
	} else if !t.Sound() {
		return o, openTest
	}
	o.State, o.Why = OriginUnconfirmed, WhyUnsigned
	switch k.Reason {
	case sendercheck.Foreign:
		o.Why = WhyForeign // without Signer: nobody has checked that signature
	case sendercheck.Broken:
		o.Why = WhySignature
	}
	return o, settled
}

// Origin of a mail, for the preview.
func (j *Judge) Origin(raw []byte, from string) Origin {
	o, _ := j.origin(raw, from)
	return o
}

// RuleOrigin: the same for the rules (rules.Message.Origin). head is the whole header of the mail.
func (j *Judge) RuleOrigin(head []byte, m *rules.Message) string {
	o, _ := j.ruleOrigin(head, m)
	return o
}

func (j *Judge) ruleOrigin(head []byte, m *rules.Message) (string, gap) {
	o, missing := j.origin(head, senderAddress(m.From))
	switch {
	case (o.State == OriginFailed || o.Why == WhySignature) && m.Headers["list-id"] != "":
		return rules.OriginForeign, missing // a mailing list changes the mails it sends on, and with that breaks their signature
	case o.State == OriginUnconfirmed && o.Why == WhyForeign:
		return rules.OriginForeign, missing
	case o.State == OriginUnconfirmed:
		return rules.OriginUnsigned, missing
	}
	return o.State, missing
}

// Settled: the origin of a mail is known as well as it can be. Else Checks may find out more.
func (j *Judge) Settled(head []byte, m *rules.Message) bool {
	_, missing := j.ruleOrigin(head, m)
	return missing == settled
}

// note: the value for docs.note
func (j *Judge) note(raw []byte, from string) int {
	switch j.Origin(raw, from).State {
	case OriginConfirmed:
		return noteConfirmed
	case OriginFailed:
		return noteFailed
	}
	return noteNone
}

// ownCovers: no note of the provider counts, and by the own check one valid signature of the sender's domain covers both headers
// for unsubscribing.
func (j *Judge) ownCovers(raw []byte, from string) bool {
	if j == nil || j.kept == nil {
		return false
	}
	o := j.noted(headerLines(raw), from)
	if o.State != OriginUnchecked || o.Domain == "" {
		return false
	}
	k, ok, err := j.kept.Get(raw)
	return err == nil && ok && k.State == sendercheck.Confirmed && k.Domain == o.Domain &&
		slices.Contains(k.Covers, sendercheck.ListUnsubscribe) && slices.Contains(k.Covers, sendercheck.ListUnsubscribePost)
}

// delivered: when the owner's mail server took the mail in, by its own line, the topmost Received. The date of the sender may be
// any. ok = false: there is no such line, or no date in it.
func delivered(h []headerLine) (at time.Time, ok bool) {
	i := firstReceived(h)
	if i < 0 {
		return at, false
	}
	return mailparse.ReceivedAt(h[i].value)
}

// clockSkew: so far the clock of the mail server may be ahead of this one.
const clockSkew = time.Hour

// isNew: a mail delivered at that time is new now. One from the future is not, its date proves nothing.
func isNew(at, now time.Time) bool {
	return at.After(now.Add(-newFor)) && at.Before(now.Add(clockSkew))
}

// newOn: it was new on the day it was checked (sendercheck.Kept.Day). That stays so, however old it is by now.
func newOn(at time.Time, day string) bool {
	d, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	return err == nil && at.After(d.Add(-newFor)) && at.Before(d.AddDate(0, 0, 1).Add(clockSkew))
}

// expiredBefore: every signature of the domain org that expires had done so before the mail arrived. An honest sender does not send
// such a mail; „expired“ is meant for one that is checked late.
func expiredBefore(h []headerLine, org string, at time.Time) (all bool) {
	for _, l := range h {
		if l.name != "dkim-signature" {
			continue
		}
		s, ok := parseSignature(l.value)
		if !ok || rules.OrgDomain(s.d) != org {
			continue
		}
		if x, err := strconv.ParseInt(s.x, 10, 64); err == nil {
			if !time.Unix(x, 0).Before(at) {
				return false
			}
			all = true
		}
	}
	return all
}

// --- Checking

const (
	checkers = 8 // so many mails are checked side by side unless Checks.workers says otherwise; most of the time goes by waiting for the DNS

	// for the self-test: one mail each of so many domains, none delivered longer ago
	testMails = 20
	testSpan  = 30 * 24 * time.Hour
	testAge   = 7 // days after which a run that depends on it repeats the self-test
)

// Checks checks the mails of one run and keeps the results; the Judge then knows them. Not for several goroutines.
type Checks struct {
	j    *Judge
	c    *sendercheck.Checker
	left time.Duration

	workers int // 0: checkers
}

// Checks for one run. limit: so long it may take in total, so that a DNS that does not answer holds nothing up. What is left over
// stays unchecked until the next run.
func (j *Judge) Checks(limit time.Duration) *Checks {
	if j == nil || j.kept == nil {
		return &Checks{}
	}
	return &Checks{j: j, c: sendercheck.New(j.lookup), left: limit}
}

// Head settles what the header alone can tell: a mail without a signature of the sender's domain. whole: this one has to be checked
// as a whole (Mails).
func (c *Checks) Head(head []byte, m *rules.Message) (whole bool) {
	if c.j == nil {
		return false
	}
	_, missing := c.j.ruleOrigin(head, m)
	return missing == openMail && c.head(head)
}

func (c *Checks) head(head []byte) (whole bool) {
	r, ok := sendercheck.OfHead(head)
	if ok {
		c.j.kept.Put(head, r) // if the file cannot be written, the mail stays unchecked, which is the safe side
	}
	return !ok
}

// Mails checks whole mails. more = false: the time is up, or ctx ended.
func (c *Checks) Mails(ctx context.Context, mails [][]byte) (more bool) {
	if c.j == nil || c.left <= 0 {
		return false
	}
	t0 := time.Now()
	limited, cancel := context.WithTimeout(ctx, c.left)
	defer cancel()
	var wg sync.WaitGroup
	next := make(chan []byte)
	for range min(cmp.Or(c.workers, checkers), len(mails)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for raw := range next {
				if limited.Err() == nil {
					c.j.kept.Check(limited, c.c, raw)
				}
			}
		}()
	}
	for _, raw := range mails {
		next <- raw
	}
	close(next)
	wg.Wait()
	c.left -= time.Since(t0)
	return c.left > 0 && ctx.Err() == nil
}

// WantsTest: the origin of this mail depends on the self-test of the mailbox, and that is missing or some days old.
func (c *Checks) WantsTest(head []byte, m *rules.Message) bool {
	if c.j == nil {
		return false
	}
	o, missing := c.j.ruleOrigin(head, m)
	return (missing == openTest || o == rules.OriginUnsigned || o == rules.OriginForeign) && c.testDue(testAge) && c.j.noted(headerLines(head), senderAddress(m.From)).State == OriginUnchecked
}

// testDue: there is no self-test with enough signatures that is less than so many days old.
func (c *Checks) testDue(days int) bool {
	t, err := c.j.kept.Test(c.j.account)
	return err == nil && (!t.Decided() || t.Day <= time.Now().AddDate(0, 0, -days).Format(time.DateOnly))
}

// Test is the self-test: does the mailbox get its mails as they were sent? It checks the newest signed mail of each of some domains,
// whatever the provider says about them. heads: headers of the newest mails, the newest first, outside spam and trash. load
// gives the whole mails of these positions to Mails.
//
// Counting domains, not mails, keeps one sender with broken signatures from deciding it. A broken one in a mailing list says
// nothing about the provider.
func (c *Checks) Test(ctx context.Context, heads [][]byte, load func(which []int) error) error {
	if c.j == nil {
		return nil
	}
	seen := map[string]bool{}
	var sample, missing []int
	for i, head := range heads {
		if len(sample) == testMails {
			break
		}
		h := headerLines(head)
		at, ok := delivered(h)
		org := fromOrg(h, mailparse.Sender(head))
		if !ok || org == "" || seen[org] || time.Since(at) > testSpan || time.Until(at) > clockSkew {
			continue
		}
		if _, unsigned := sendercheck.OfHead(head); unsigned {
			continue
		}
		seen[org] = true
		sample = append(sample, i)
		if _, ok, err := c.j.kept.Get(head); err == nil && !ok {
			missing = append(missing, i)
		}
	}
	if len(missing) > 0 {
		if err := load(missing); err != nil {
			return err
		}
	}
	valid, broken := 0, 0
	for _, i := range sample {
		k, ok, err := c.j.kept.Get(heads[i])
		switch {
		case err != nil || !ok:
		case k.State == sendercheck.Confirmed:
			valid++
		case k.Reason == sendercheck.Broken && !slices.ContainsFunc(headerLines(heads[i]), func(l headerLine) bool { return l.name == "list-id" }):
			broken++
		}
	}
	if valid+broken > 0 {
		c.j.kept.PutTest(c.j.account, valid, broken)
	}
	return nil
}
