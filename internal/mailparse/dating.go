package mailparse

import (
	"net/mail"
	"strings"
	"time"
)

// ReceivedAt: when a mail server took a mail in, by its line in the header (Received).
func ReceivedAt(value string) (time.Time, bool) {
	t, err := mail.ParseDate(strings.TrimSpace(value[strings.LastIndexByte(value, ';')+1:]))
	return t, err == nil
}

// Dating compares the date the sender wrote into a mail with its way: ahead is how long after its delivery it is dated, back how long before
// it set out. Zero where it is not so or cannot be told. head is the header, or only its lines Date and Received in their order.
//
// Delivered is what the topmost Received line says, that of the owner's own server. That line stays with the mail when it is copied to another
// mailbox, unlike the date the server keeps beside it (INTERNALDATE), which is often that of the copying. For back the earliest of the lines
// counts: a mail that was held up on its way, or that was fetched from an old mailbox years later, is not dated wrongly, and the lines below show
// when it really set out. The sender can invent those, but then the mail only looks harmless, never the other way round.
func Dating(head []byte) (ahead, back time.Duration) {
	if e := HeadEnd(head); e >= 0 {
		head = head[:e]
	}
	var delivered, setOut, dated time.Time
	unclear := false
	for _, l := range parseHeaderBlock(head) {
		_, value, _ := strings.Cut(reFoldUTF8.ReplaceAllString(string(l.line), " "), ":")
		switch {
		case l.key == "date" && dated.IsZero():
			t, ok := parseJSDate(strings.TrimSpace(value), time.Local)
			if !ok {
				return 0, 0
			}
			dated = t
		case l.key == "received":
			t, ok := ReceivedAt(value)
			switch {
			case !ok && delivered.IsZero():
				return 0, 0
			case !ok:
				unclear = true
			case delivered.IsZero():
				delivered, setOut = t, t
			case t.Before(setOut):
				setOut = t
			}
		}
	}
	if dated.IsZero() || delivered.IsZero() {
		return 0, 0
	}
	if !unclear {
		back = max(0, setOut.Sub(dated))
	}
	return max(0, dated.Sub(delivered)), back
}
