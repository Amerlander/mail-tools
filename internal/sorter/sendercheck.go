package sorter

import (
	"cmp"
	"context"
	"slices"
	"time"

	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Where the mails to be sorted come from (rules.Message.Origin). It is read only for those for which it matters, because it takes
// their whole headers; and where the mail provider says nothing about the sender of a new mail, the whole mail is loaded and its
// signature checked (search.Checks).

// Limits for one run. What is left over stays unchecked and stays where it is, the next run goes on there.
const (
	maxChecks     = 300              // mails loaded whole
	maxCheckSize  = 5 << 20          // bytes of one; 99 % are below 0.9 MB
	checkLimit    = 20 * time.Second // for the checks of all of them, which wait for the DNS
	testNewest    = 200              // headers read to look at the mailbox as a whole (newest)
	wholeBatch    = 50               // mails per FETCH
	wholeBatchMax = 16 << 20         // bytes per FETCH
)

// originReader reads the origins of the mails of one run.
type originReader struct {
	PlanOptions
	checks  *search.Checks
	left    int               // mails that may still be loaded whole
	tested  map[string]bool   // folders whose mails were used for the self-test in this run
	samples map[string]sample // by folder

	sentRead bool // readSent
}

func newOriginReader(o PlanOptions) *originReader {
	return &originReader{PlanOptions: o, checks: o.Judge.Checks(checkLimit), left: maxChecks, tested: map[string]bool{}, samples: map[string]sample{}, sentRead: o.SentRead}
}

// read enters the origin of the mails for which wanted is true in messages, mails of the folder source. newest: all mails of that
// folder, for the self-test of the mailbox and for learning where its provider puts its note; nil: they do not stand for the mailbox.
func (r *originReader) read(ctx context.Context, source string, messages, newest []Mail, wanted func(Mail) bool) error {
	if r.Judge == nil { // nobody could tell, so the headers need not be read
		for i := range messages {
			messages[i].Origin = rules.OriginUnchecked
		}
		return nil
	}
	at := map[uint32]int{}
	var uids []uint32
	for i, m := range messages {
		if m.Origin == "" && wanted(m) {
			at[m.UID] = i
			uids = append(uids, m.UID)
		}
	}
	if len(uids) == 0 && r.Folders != nil { // folders sorted again do not stand for the mailbox
		return nil
	}
	if newest != nil && r.checks.WantsNotes() { // first, because then the provider's notes count for these mails; without such mails for „Postfächer“
		if err := r.newest(ctx, source, newest, r.checks.Learn); err != nil {
			return err
		}
	}
	if len(uids) == 0 {
		return nil
	}
	heads := map[uint32][]byte{} // of the mails that are not settled yet
	var whole []uint32
	err := r.Client.FetchHeads(ctx, source, uids, func(uid uint32, head []byte) {
		i, ok := at[uid]
		if !ok {
			return
		}
		msg := messages[i].message(nil)
		if r.checks.Head(head, msg) {
			whole = append(whole, uid)
		} else if !r.checks.WantsTest(head, msg) {
			messages[i].Origin = r.Judge.RuleOrigin(head, msg)
			return
		}
		heads[uid] = head
	})
	if err != nil {
		return err
	}
	if err := r.load(ctx, source, whole); err != nil {
		return err
	}
	for uid, head := range heads {
		if newest != nil && !r.tested[source] && r.checks.WantsTest(head, messages[at[uid]].message(nil)) {
			r.tested[source] = true
			if err := r.newest(ctx, source, newest, r.checks.Test); err != nil {
				return err
			}
		}
	}
	for uid, head := range heads {
		messages[at[uid]].Origin = r.Judge.RuleOrigin(head, messages[at[uid]].message(nil))
	}
	return nil
}

// readFailed enters the origin only of the wanted mails whose check failed. Only the note of the provider ever says that (search.Judge),
// so the headers are enough: no mail is loaded whole, and the DNS is not asked. The others stay open for a rule that asks later.
func (r *originReader) readFailed(ctx context.Context, source string, messages []Mail, wanted func(Mail) bool) error {
	if r.Judge == nil {
		return nil
	}
	at := map[uint32]int{}
	var uids []uint32
	for i, m := range messages {
		if m.Origin == "" && wanted(m) {
			at[m.UID] = i
			uids = append(uids, m.UID)
		}
	}
	if len(uids) == 0 {
		return nil
	}
	return r.Client.FetchHeads(ctx, source, uids, func(uid uint32, head []byte) {
		if i, ok := at[uid]; ok && r.Judge.RuleOrigin(head, messages[i].message(nil)) == rules.OriginFailed {
			messages[i].Origin = rules.OriginFailed
		}
	})
}

// load has the mails checked, the newest first.
func (r *originReader) load(ctx context.Context, source string, uids []uint32) error {
	slices.SortFunc(uids, func(a, b uint32) int { return cmp.Compare(b, a) })
	uids = uids[:min(len(uids), r.left)]
	if len(uids) == 0 {
		return nil
	}
	r.left -= len(uids)
	return r.Client.FetchWhole(ctx, source, uids, maxCheckSize, func(mails [][]byte) bool { return r.checks.Mails(ctx, mails) })
}

// Limits for LookAtSenders: it comes on top of the count somebody waits for.
const (
	lookLimit = 12 * time.Second // in all
	lookDNS   = 5 * time.Second  // for the checks
)

// LookAtSenders finds out who checks the senders of a mailbox (search.WhoChecks) from its newest mails: the headers of at most testNewest
// and some whole mails. messages: all of the folder source. An error leaves it open, the next run looks again.
func LookAtSenders(ctx context.Context, c Client, j *search.Judge, source string, messages []Mail) error {
	r := newOriginReader(PlanOptions{Client: c, Judge: j})
	r.checks = j.Checks(lookDNS)
	if !r.checks.WantsLook() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	return r.newest(ctx, source, messages, r.checks.Look)
}

// newest runs what looks at the newest mails of the mailbox as a whole: Checks.Learn, and Checks.Test, does this mailbox get its mails
// as they were sent? Before a provider that changes them is found out, nothing may count as not confirmed.
func (r *originReader) newest(ctx context.Context, source string, messages []Mail, look func(context.Context, [][]byte, func([]int) error) error) error {
	if search.IsSpamFolder(source) {
		return nil
	}
	s, ok := r.samples[source]
	if !ok {
		var err error
		if s, err = r.sample(ctx, source, messages); err != nil {
			return err
		}
		r.samples[source] = s
	}
	return look(ctx, s.heads, func(which []int) error {
		var load []uint32
		for _, i := range which {
			load = append(load, s.uids[i])
		}
		r.left = max(r.left, len(load)) // few, and without them the other checks would be in vain
		return r.load(ctx, source, load)
	})
}

// sample: the headers of the newest mails of a folder
type sample struct {
	uids  []uint32
	heads [][]byte
}

func (r *originReader) sample(ctx context.Context, source string, messages []Mail) (s sample, err error) {
	var uids []uint32
	for _, m := range messages {
		uids = append(uids, m.UID)
	}
	slices.SortFunc(uids, func(a, b uint32) int { return cmp.Compare(b, a) })
	uids = uids[:min(len(uids), testNewest)]
	byUID := map[uint32][]byte{}
	if err := r.Client.FetchHeads(ctx, source, uids, func(uid uint32, head []byte) { byUID[uid] = head }); err != nil {
		return s, err
	}
	for _, uid := range uids {
		if h, ok := byUID[uid]; ok {
			s.uids, s.heads = append(s.uids, uid), append(s.heads, h)
		}
	}
	return s, nil
}
