package search

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/sendercheck"
)

// Learning where a provider puts its note, from the newest mails of a mailbox (docs/suche.md, „Learning the place“). A place counts if
// practically all mails that came straight from outside have the provider's note there, and if what it says agrees with the own check.
// Whoever wanted to teach Mail-Tools a wrong place would need practically all mails of the mailbox, with valid signatures of many
// domains.

const (
	learnMails   = 20 // so many mails have to carry the note …
	learnDomains = 8  // … from so many domains, and for so many domains the own check has to agree
	gapMails     = 50 // two mails without the note among so many in a row are a gap; a single one happens
	learnSample  = 20 // so many domains are compared with the own check
	learnTries   = 10 // so many places are tried, the most promising first
)

// learnMail: a mail of the sample
type learnMail struct {
	head []byte
	h    []headerLine
	at   time.Time // when it was delivered
	org  string    // the sender's domain, "" if that is not certain
	nr   int       // its position in heads
}

// sighting: does a mail that should carry the note carry it?
type sighting struct {
	at  time.Time
	org string
	hit bool
	nr  int // in the list of mails
}

// sight: is this a mail that should carry the note, and does it? Straight from outside, that is what the note is for. If the
// provider puts an inner line on top of its own, that line hides who handed the mail over, so there every mail has to carry the note.
func (p Place) sight(h []headerLine) (should, hit bool) {
	if !p.Inner {
		if i := firstReceived(h); i < 0 || hopOf(h[i].value) != hopOutside {
			return false, false
		}
	}
	p.Near = true
	return true, p.notes(h) != nil
}

// stretch: so many of the sightings, the newest first, lie before the first gap. to: the oldest mail in that gap, -1 without a gap.
func stretch(s []sighting) (n, to int) {
	last := -1
	for i, x := range s {
		if x.hit {
			continue
		}
		if last >= 0 && i-last <= gapMails {
			for k := i; k < len(s) && k-i <= gapMails; k++ {
				if !s[k].hit {
					i = k
				}
			}
			return last, i
		}
		last = i
	}
	return len(s), -1
}

// firstDay without a gap, from a stretch that is not empty: the day after the gap, or that of the oldest mail
func firstDay(s []sighting, n int) string {
	if n < len(s) {
		return dayOf(s[n].at.AddDate(0, 0, 1))
	}
	return dayOf(s[n-1].at)
}

// places a mail could be taken for: every note in reach, with every way to read its name
func placesOf(h []headerLine) map[Place]bool {
	out := map[Place]bool{}
	for _, inner := range []bool{false, true} {
		i := firstReceived(h)
		if inner && i >= 0 {
			if k := firstReceived(h[i+1:]); k >= 0 {
				i += 1 + k
			} else {
				i = -1
			}
		}
		if i < 0 {
			continue
		}
		p := Place{Server: serverOf(receivedBy(h[i].value)), Inner: inner}
		if p.Server == "" || p.line(h) != i {
			continue
		}
		add := func(l headerLine, below bool) {
			p.Below = below
			for _, p.Name = range []string{nameServer, nameLabel, nameDomain} {
				if p.named(l, receivedBy(h[i].value)) {
					out[p] = true
				}
			}
			// Directly below, where a mail without a note would have the sender's words, the name has to fit the server
			if id := strings.ToLower(noteID(l.value)); id != "" && (!below || serverOf(id) == p.Server) {
				p.Name = id
				out[p] = true
			}
		}
		for _, l := range h[:i] {
			if l.name == "authentication-results" {
				add(l, false)
				add(l, true)
			}
		}
		for _, l := range h[i+1:] {
			if l.name == "authentication-results" {
				add(l, true)
			}
			if l.name != "received-spf" {
				break
			}
		}
	}
	return out
}

func nameRank(name string) int {
	if i := slices.Index([]string{nameServer, nameLabel, nameDomain}, name); i >= 0 {
		return i
	}
	return 3
}

// enough mails from enough domains to go by, practically all with the note
func enough(run []sighting) bool {
	misses, senders := 0, map[string]bool{}
	for _, x := range run {
		if !x.hit {
			misses++
		} else if x.org != "" {
			senders[x.org] = true
		}
	}
	return len(run)-misses >= learnMails && len(senders) >= learnDomains && misses*gapMails <= len(run)
}

// learns: the provider is unknown, and there is something to compare its notes with.
func (c *Checks) learns() bool {
	return c.j != nil && c.j.places != nil && providerFor(c.j.host) == nil
}

// learnDue: today nobody has looked yet where the provider of the mailbox puts its note. few: or there were too few mails.
func (c *Checks) learnDue(few bool) bool {
	if !c.learns() {
		return false
	}
	l, err := c.j.places.Get(c.j.account)
	return err == nil && (l.Day != time.Now().Format(time.DateOnly) || few && l.State == NotesFew)
}

// WantsNotes: it is due, and there is no backup to learn from.
func (c *Checks) WantsNotes() bool {
	return c.learnDue(false) && (c.j.backedUp == nil || !c.j.backedUp())
}

// Learn finds out where the provider puts its note, or whether that still holds. heads and load as for Test.
func (c *Checks) Learn(ctx context.Context, heads [][]byte, load func(which []int) error) error {
	if !c.learns() {
		return nil
	}
	l, err := c.j.places.Get(c.j.account)
	if err != nil {
		return err
	}
	var mails []learnMail
	for i, head := range heads {
		h := headerLines(head)
		if at, ok := delivered(h); ok && time.Until(at) < clockSkew {
			mails = append(mails, learnMail{head, h, at, fromOrg(h, mailparse.Sender(head)), i})
		}
	}
	slices.SortStableFunc(mails, func(a, b learnMail) int { return b.at.Compare(a.at) })
	if p := l.open(); p != nil {
		s := slices.DeleteFunc(sightings(*p, mails), func(x sighting) bool { return dayOf(x.at) < p.First })
		hit := slices.IndexFunc(s, func(x sighting) bool { return x.hit })
		_, to := stretch(s)
		switch {
		case to >= 0: // it is not there any more, or was not for a while: what came before that stays valid
			p.Last = dayOf(s[to].at.AddDate(0, 0, -1))
		case hit >= 0 && s[hit].nr >= gapMails: // for long no mail came the way it did: the provider has changed its lines
			p.Last = dayOf(s[hit].at)
		case hit < 0 && len(mails) >= gapMails:
			p.Last = dayOf(mails[len(mails)-1].at.AddDate(0, 0, -1))
		default:
			l.State = NotesLearned
		}
		if p.Last != "" && p.Last < p.First {
			l.Places = l.Places[:len(l.Places)-1]
		}
	}
	if l.open() == nil {
		p, state, err := c.findPlace(ctx, mails, load)
		if err != nil {
			return err
		}
		if state == "" { // the DNS does not answer: that is no result, the next run tries again
			return nil
		}
		if l.State = state; state == NotesLearned {
			l.Places = append(l.Places, p)
		}
	}
	l.Day = time.Now().Format(time.DateOnly)
	return c.j.places.Put(c.j.account, l)
}

func sightings(p Place, mails []learnMail) []sighting {
	var out []sighting
	for i, m := range mails {
		if should, hit := p.sight(m.h); should {
			out = append(out, sighting{m.at, m.org, hit, i})
		}
	}
	return out
}

// findPlace: state "" if the DNS did not answer
func (c *Checks) findPlace(ctx context.Context, mails []learnMail, load func([]int) error) (Place, string, error) {
	type option struct {
		Place
		run []sighting
	}
	seen := map[Place]int{}
	senders := map[string]bool{}
	for _, m := range mails {
		for p := range placesOf(m.h) {
			seen[p]++
		}
		if m.org != "" {
			senders[m.org] = true
		}
	}
	few := len(mails) < learnMails || len(senders) < learnDomains
	var options []option
	for p, times := range seen {
		if times < learnMails/2 {
			continue
		}
		s := sightings(p, mails)
		n, _ := stretch(s)
		switch {
		case n < learnMails/2:
		case !enough(s[:n]):
			few = true
		default:
			p.First = firstDay(s, n)
			options = append(options, option{p, s[:n]})
		}
	}
	slices.SortFunc(options, func(a, b option) int {
		return cmp.Or(cmp.Compare(len(b.run), len(a.run)), boolRank(a.Below)-boolRank(b.Below), boolRank(a.Inner)-boolRank(b.Inner),
			nameRank(a.Name)-nameRank(b.Name), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Server, b.Server))
	})
	silent := false
	for _, o := range options[:min(learnTries, len(options))] {
		switch state, err := c.agree(ctx, o.Place, o.run, mails, load); {
		case err != nil:
			return Place{}, "", err
		case state == NotesLearned:
			o.Near = nearToo(o.Place, mails)
			return o.Place, NotesLearned, nil
		case state == NotesFew:
			few = true
		case state == "":
			silent = true
		}
	}
	switch {
	case silent:
		return Place{}, "", nil
	case few:
		return Place{}, NotesFew, nil
	}
	return Place{}, NotesNone, nil
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// agree compares what the notes at this place say with the own check, for the newest signed mail of each of some domains.
func (c *Checks) agree(ctx context.Context, p Place, run []sighting, mails []learnMail, load func([]int) error) (state string, err error) {
	seen, lies := map[string]bool{}, map[string]bool{}
	var sample []learnMail
	var missing []int
	p.Near = true
	for _, x := range run {
		m := mails[x.nr]
		if !x.hit || m.org == "" {
			continue
		}
		if _, unsigned := sendercheck.OfHead(m.head); unsigned {
			if _, signed := noteSays(p.notes(m.h), m.org); signed { // it speaks of a signature that is not there
				lies[m.org] = true
			}
			continue
		}
		if seen[m.org] || len(sample) == learnSample {
			continue
		}
		seen[m.org] = true
		sample = append(sample, m)
		if _, ok, err := c.j.kept.Get(m.head); err == nil && !ok {
			missing = append(missing, m.nr)
		}
	}
	if len(missing) > 0 {
		if err := load(missing); err != nil {
			return "", err
		}
	}
	agree, against, open := 0, len(lies), 0
	for _, m := range sample {
		k, ok, err := c.j.kept.Get(m.head)
		if err != nil {
			return "", err
		}
		confirmed, signed := noteSays(p.notes(m.h), m.org)
		switch {
		case !ok:
			open++
		case k.State == sendercheck.Confirmed && confirmed:
			agree++
		case k.State == sendercheck.Confirmed:
			against++
		case signed && newOn(m.at, k.Day) && (k.Reason == sendercheck.Broken || k.Reason == sendercheck.Unusable):
			against++
		}
	}
	switch {
	case against > 1 && 10*against > agree+against:
		return NotesNone, nil
	case agree >= learnDomains:
		return NotesLearned, nil
	case open > 0 && agree+open >= learnDomains:
		return "", nil
	}
	return NotesFew, nil
}

// noteSays: confirmed: the notes confirm the domain. signed: they do because of its own signature.
func noteSays(notes []string, org string) (confirmed, signed bool) {
	for _, v := range notes {
		res, ok := parseNote(v)
		if !ok {
			continue
		}
		confirmed = confirmed || confirms(res, org)
		signed = signed || confirms(slices.DeleteFunc(res, func(r noteResult) bool { return r.method == "dmarc" }), org)
	}
	return confirmed, signed
}

// nearToo: mails from other machines of the provider carry the note there as well, and enough of them have shown it.
func nearToo(p Place, mails []learnMail) bool {
	var s []sighting
	for _, m := range mails {
		if near, hit := p.nearSight(m.h); near {
			s = append(s, sighting{at: m.at, hit: hit})
		}
	}
	return nearProven(s, p)
}

func (p Place) nearSight(h []headerLine) (near, hit bool) {
	i := p.line(h)
	if i < 0 || hopOf(h[i].value) != hopNear {
		return false, false
	}
	p.Near = true
	return true, p.notes(h) != nil
}

// nearProven: s in any order, from any time
func nearProven(s []sighting, p Place) bool {
	hits, misses := 0, 0
	for _, x := range s {
		switch {
		case dayOf(x.at) < p.First || p.Last != "" && dayOf(x.at) > p.Last:
		case x.hit:
			hits++
		default:
			misses++
		}
	}
	return p.Below && hits >= learnMails && misses*gapMails <= hits
}

// history follows a learned place back through all mails of the backup, s in any order: to its first day, and to earlier times when the
// note stood there as well. The oldest comes first, p itself last. What came before a gap stays apart, so that the note does not count
// for the days in between, when a forged one could have stood there.
func (p Place) history(s, near []sighting) []Place {
	slices.SortStableFunc(s, func(a, b sighting) int { return b.at.Compare(a.at) })
	before := func(day string) {
		for len(s) > 0 && dayOf(s[0].at) >= day {
			s = s[1:]
		}
	}
	before(p.First)
	n, gap := stretch(s)
	if n > 0 {
		p.First = firstDay(s, n)
	}
	out := []Place{p}
	for gap >= 0 {
		q := p
		q.Last = dayOf(s[gap].at.AddDate(0, 0, -1))
		day := dayOf(s[gap].at)
		s = s[gap+1:]
		before(day)
		if n, gap = stretch(s); n == 0 {
			continue
		}
		if q.First = firstDay(s, n); q.First <= q.Last && enough(s[:n]) {
			out = append(out, q)
		}
	}
	for i := range out {
		out[i].Near = out[i].Near && i == 0 || nearProven(near, out[i])
	}
	slices.Reverse(out)
	return out
}
