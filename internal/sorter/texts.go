package sorter

import (
	"context"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// texts loads the beginning of these mails of the folder source and gives each to use, with everything the rules (rulesOf) want to know about it:
// the links further down in the mail, and where it comes from if a rule by the text asks for that. as: the folder those rules see the mail in. all:
// all mails of the folder (read). checked hears of every text that arrived, errs counts the others.
func (r *originReader) texts(ctx context.Context, source, as string, mails, all []Mail, rulesOf func(Mail) []*rules.Rule, checked func(uid uint32),
	use func(Mail, *mailparse.Body), progress func(done, total int)) (errs int, err error) {
	byUID, uids := map[uint32]Mail{}, make([]uint32, len(mails))
	for i, m := range mails {
		byUID[m.UID] = m
		uids[i] = m.UID
	}
	bodies, heads := map[uint32]*mailparse.Body{}, map[uint32][]byte{} // of the mails that need more than their beginning
	var later []Mail                                                   // their rule depends on the sender, and that takes the whole mail: once the texts are read
	withLinks := func(m Mail, body *mailparse.Body, head []byte) {
		if m.Origin == "" {
			if msg := m.message(nil); r.Judge.Settled(head, msg) || !r.Senders.AsksOriginByText(rulesOf(m), m.message(body), as) {
				m.Origin = r.Judge.RuleOrigin(head, msg)
			} else {
				later, bodies[m.UID] = append(later, m), body
				return
			}
		}
		use(m, body)
	}
	var cut []uint32 // their rule depends on links further down in the mail
	errs, err = r.Client.FetchBodies(ctx, source, uids, mailparse.BodyFetchBytes, r.BodyBatchSize, func(uid uint32, body mailparse.Body, head []byte) {
		m, ok := byUID[uid]
		if !ok {
			return
		}
		checked(uid)
		if r.Senders.AsksLinks(rulesOf(m), m.message(&body), as) {
			cut, bodies[uid], heads[uid] = append(cut, uid), &body, head
			return
		}
		withLinks(m, &body, head)
	}, progress)
	if err != nil {
		return errs, err
	}
	if len(cut) > 0 {
		// The text stays the one from the beginning, as for every other rule. A mail that cannot be read again keeps the links seen
		_, err := r.Client.FetchBodies(ctx, source, cut, mailparse.LinkFetchBytes, r.BodyBatchSize, func(uid uint32, body mailparse.Body, _ []byte) {
			if b := bodies[uid]; b != nil {
				b.Links, b.LinksCut = body.Links, false
			}
		}, nil)
		if err != nil {
			return errs, err
		}
		for _, uid := range cut {
			withLinks(byUID[uid], bodies[uid], heads[uid])
		}
	}
	if err := r.read(ctx, source, later, all, func(Mail) bool { return true }); err != nil {
		return errs, err
	}
	for _, m := range later {
		use(m, bodies[m.UID])
	}
	return errs, nil
}
