package server

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- What is known of the rules that apply today: how many mails each has sorted and how many of those the owner moved again (moves.jsonl), whether an
// earlier rule says the same, and for one that has sorted nothing for long, what the backup says: do mails fit, and who takes them instead. For the
// assistant („Regeln optimieren“, assistentregeln.go) and for the overview of the draft (entwurfregeln.go). It judges nothing.

const (
	befundRuhe  = 60 * 24 * time.Hour // a rule that has sorted nothing for so long counts as without hits
	befundMails = 20_000              // of the backup of an account, the newest
	befundProbe = 25                  // mails for each rule that are read to see which rule takes them
)

// befund is what was found.
type befund struct {
	since      time.Time // the log begins here, for these accounts; zero: it has nothing about them
	regeln     []*regelBefund
	gesichert  int  // mails of the backup that were looked through
	ohneBackup bool // there is no index to look through
}

func (b *befund) tage() int {
	if b.since.IsZero() {
		return 0
	}
	return int(time.Since(b.since) / (24 * time.Hour))
}

// regelBefund is one rule.
type regelBefund struct {
	rule   *rules.Rule
	konten []string // of those looked at, where it applies
	quelle string   // rules.Supplied …
	spam   bool     // against spam or fraud
	log    bool     // the log would tell what it sorts; not so for one that keeps mails in the inbox, or whose group is off
	neu    bool     // not there yet befundRuhe ago, or with another condition

	n         int // mails it has sorted
	last      time.Time
	hand      int           // of those the owner moved again
	handNach  sorter.Counts // the folders they moved them to -> mails
	beispiele []sorter.SortedMail

	anderswo bool // it has sorted mails of an account that is not looked at

	gleich *rules.Rule // an earlier one with the same condition, so this one never gets a mail

	geprueft bool          // the backup was asked
	passt    int           // mails of the backup that fit, of those that were read
	mehr     bool          // there are more that may fit
	siegt    int           // of those it would take
	genommen sorter.Counts // of those an earlier one takes: its ID -> mails
}

// still: it has sorted nothing for long, as far as the log can tell.
func (r *regelBefund) still() bool { return r.log && !r.anderswo && time.Since(r.last) > befundRuhe }

// verdeckt: every mail that fits goes to an earlier rule.
func (r *regelBefund) verdeckt() bool {
	return r.gleich != nil || r.geprueft && r.passt > 0 && r.siegt == 0 && slices.ContainsFunc(r.genommen.Keys(), func(id string) bool { return r.genommen.Get(id) == r.passt })
}

type regelStelle struct{ at, id string }

func stelle(r *rules.Rule) regelStelle { return regelStelle{r.At, r.ID} }

// gegenSpam: the targets of the rules against spam and fraud.
func gegenSpam(src rules.Source) (func(key string) bool, error) {
	groups, err := src.Groups()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(groups, func(g rules.Group) bool { return slices.Contains(g.Folders, rules.SpamKey) })
	return func(key string) bool {
		return strings.HasPrefix(strings.ToLower(key), "spam") || i >= 0 && slices.Contains(groups[i].Folders, key)
	}, nil
}

// regelBefunde looks at the rules of today for these accounts. nur: for these rules alone (nil: all).
func (s *server) regelBefunde(ctx context.Context, konten []string, nur func(*rules.Rule) bool) (*befund, error) {
	src := s.Rules()
	spam, err := gegenSpam(src)
	if err != nil {
		return nil, err
	}
	origin, err := src.Origins()
	if err != nil {
		return nil, err
	}
	mails, _, err := sorter.SortedMails(s.StateDir)
	if err != nil {
		return nil, err
	}
	damals, err := src.EveryAt(time.Now().Add(-befundRuhe))
	if err != nil {
		return nil, err
	}
	alt := map[string]string{} // ID -> condition
	for _, r := range damals {
		alt[r.ID] = r.Condition()
	}

	out, by := &befund{}, map[regelStelle]*regelBefund{}
	jeKonto, frueher := map[string][]*rules.Rule{}, map[regelStelle]map[string]*rules.Rule{} // the earlier twin on each account
	for _, name := range konten {
		rs, err := src.Load(name)
		if err != nil {
			return nil, err
		}
		jeKonto[name] = rs
		erste := map[string]*rules.Rule{}
		for _, r := range rs {
			wenn := r.Condition()
			zwilling := erste[wenn]
			if zwilling == nil {
				erste[wenn] = r
			}
			if nur != nil && !nur(r) {
				continue
			}
			k := stelle(r)
			b := by[k]
			if b == nil {
				b = &regelBefund{rule: r, quelle: origin(r), spam: spam(r.Folder), log: !r.Stays() && !r.Off, neu: damals != nil && alt[r.ID] != wenn}
				by[k], out.regeln, frueher[k] = b, append(out.regeln, b), map[string]*rules.Rule{}
			}
			b.konten = append(b.konten, name)
			if zwilling != nil {
				frueher[k][name] = zwilling
			}
		}
	}
	jeID := map[string]map[string]*regelBefund{} // account -> ID
	alle := map[string]*regelBefund{}            // those that apply everywhere
	for k, b := range by {
		if b.rule.FileAccount() == "" && b.rule.Account == "" {
			alle[b.rule.ID] = b
		}
		if len(frueher[k]) == len(b.konten) { // else it gets its mails on one of them
			b.gleich = frueher[k][b.konten[0]]
		}
		for _, name := range b.konten {
			if jeID[name] == nil {
				jeID[name] = map[string]*regelBefund{}
			}
			jeID[name][b.rule.ID] = b
		}
	}
	for _, m := range mails { // in the order of the log
		at, _ := time.Parse(time.RFC3339, m.RunID)
		if jeKonto[m.Account] == nil {
			if b := alle[m.Rule]; b != nil {
				b.anderswo = true
			}
			continue
		}
		if out.since.IsZero() || !at.IsZero() && at.Before(out.since) {
			out.since = at
		}
		b := jeID[m.Account][m.Rule]
		if b == nil {
			continue
		}
		b.n++
		if at.After(b.last) {
			b.last = at
		}
		if m.ByHand != nil {
			b.hand++
			b.handNach.Add(m.ByHand.Dest, 1)
			b.beispiele = append(b.beispiele, m)
		}
	}
	return out, s.befundBackup(ctx, src, out, jeKonto)
}

// befundBackup asks the backup about the rules that have sorted nothing for long. Not about the supplied ones, most of which are for senders this owner
// does not have, and not about those that need the text of a mail: that would take minutes.
func (s *server) befundBackup(ctx context.Context, src rules.Source, out *befund, jeKonto map[string][]*rules.Rule) error {
	if s.Search == nil {
		out.ohneBackup = true
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(jeKonto)) {
		var fragen []*regelBefund
		for _, b := range out.regeln {
			if b.still() && b.gleich == nil && !b.spam && b.quelle != rules.Supplied && !b.rule.UsesBody() && b.rule.Takes("INBOX") && slices.Contains(b.konten, name) {
				fragen = append(fragen, b)
			}
		}
		if len(fragen) == 0 {
			continue
		}
		mails, err := s.Search.MailsMatching(ctx, name, func(*rules.Message) bool { return true }, 0)
		var kein *search.Error
		if errors.As(err, &kein) {
			out.ohneBackup = true
			return nil
		}
		if err != nil {
			return err
		}
		mails = mails[:min(len(mails), befundMails)]
		out.gesichert += len(mails)
		passen, mehr := make([][]int, len(fragen)), make([]bool, len(fragen))
		if err := parallel(ctx, len(fragen), func(i int) {
			for j := range mails {
				m := mails[j].Msg // the patterns keep what they found in a message
				if may, _ := fragen[i].rule.When.Indexed(&m); !may {
					continue
				}
				if len(passen[i]) == befundProbe {
					mehr[i] = true
					return
				}
				passen[i] = append(passen[i], j)
			}
		}); err != nil {
			return err
		}
		wo, lesen := map[int]int{}, []*search.RuleMail{}
		for _, list := range passen {
			for _, j := range list {
				if _, da := wo[j]; !da {
					wo[j] = len(lesen)
					lesen = append(lesen, &mails[j])
				}
			}
		}
		if err := s.Search.Locate(ctx, lesen); err != nil {
			return err
		}
		senders, err := s.bekannte(name)
		if err != nil {
			return err
		}
		judge := s.Search.Judge(name)
		type ergebnis struct {
			msg    *rules.Message
			sieger *rules.Rule
		}
		erg := make([]ergebnis, len(lesen))
		if err := parallel(ctx, len(lesen), func(i int) {
			if lesen[i].File != "" {
				erg[i].msg, erg[i].sieger, _ = backup.ClassifyFile(lesen[i].File, judge, senders, jeKonto[name])
			}
		}); err != nil {
			return err
		}
		for i, b := range fragen {
			b.geprueft, b.mehr = true, b.mehr || mehr[i]
			for _, j := range passen[i] {
				e := erg[wo[j]]
				if e.msg == nil || !b.rule.When.Matches(e.msg) {
					continue
				}
				b.passt++
				if e.sieger != nil && e.sieger.ID == b.rule.ID {
					b.siegt++
				} else if e.sieger != nil {
					b.genommen.Add(e.sieger.ID, 1)
				}
			}
		}
	}
	return nil
}

// --- Whether the mails the owner moved by hand go where they are now

const handMails = 300 // the newest

// handProbe: of the mails moved by hand that are in the backup, how many the rules would put where they are now.
type handProbe struct {
	n, heute, neu int
	jeRegel       map[string]*[3]int // rule of today that sorted them -> the same three
}

// handKonto: an account with both sets of rules. ziel says where a rule sorts to there.
type handKonto struct {
	name               string
	heute, neu         []*rules.Rule
	zielHeute, zielNeu func(key string) string
	bekannte           *search.Senders
}

func (s *server) handProbe(ctx context.Context, konten []handKonto) (*handProbe, error) {
	out := &handProbe{jeRegel: map[string]*[3]int{}}
	if s.Search == nil {
		return out, nil
	}
	mails, _, err := sorter.SortedMails(s.StateDir)
	if err != nil {
		return nil, err
	}
	imOrdner := map[string]bool{} // rules for a folder: what they did says nothing about a mail that arrives
	for _, k := range konten {
		for _, r := range k.heute {
			if r.In() != "" {
				imOrdner[r.ID] = true
			}
		}
	}
	var list []sorter.SortedMail
	for _, m := range slices.Backward(mails) {
		if m.ByHand != nil && !imOrdner[m.Rule] && len(list) < handMails && slices.ContainsFunc(konten, func(k handKonto) bool { return k.name == m.Account }) {
			list = append(list, m)
		}
	}
	judges := map[string]*search.Judge{}
	for _, k := range konten {
		judges[k.name] = s.Search.Judge(k.name)
	}
	type ergebnis struct{ da, heute, neu bool }
	erg := make([]ergebnis, len(list))
	richtig := func(r *rules.Rule, ziel func(string) string, dest string) bool {
		wohin := "INBOX"
		if r != nil && !r.Off && !r.Stays() {
			wohin = ziel(r.Folder)
		}
		return wohin == dest || strings.EqualFold(wohin, "INBOX") && strings.EqualFold(dest, "INBOX")
	}
	if err := parallel(ctx, len(list), func(i int) {
		m := list[i]
		id, err := s.Search.MailID(m.Account, m.MessageID)
		if err != nil || id == 0 {
			return
		}
		file, _, err := s.Search.EmlFile(strconv.FormatInt(id, 10))
		if err != nil {
			return
		}
		k := konten[slices.IndexFunc(konten, func(k handKonto) bool { return k.name == m.Account })]
		_, a, err := backup.ClassifyFile(file, judges[k.name], k.bekannte, k.heute)
		if err != nil {
			return
		}
		_, b, err := backup.ClassifyFile(file, judges[k.name], k.bekannte, k.neu)
		erg[i] = ergebnis{err == nil, richtig(a, k.zielHeute, m.ByHand.Dest), richtig(b, k.zielNeu, m.ByHand.Dest)}
	}); err != nil {
		return nil, err
	}
	for i, e := range erg {
		if !e.da {
			continue
		}
		z := out.jeRegel[list[i].Rule]
		if z == nil {
			z = &[3]int{}
			out.jeRegel[list[i].Rule] = z
		}
		for j, ja := range []bool{true, e.heute, e.neu} {
			if ja {
				z[j]++
			}
		}
	}
	for _, z := range out.jeRegel {
		out.n, out.heute, out.neu = out.n+z[0], out.heute+z[1], out.neu+z[2]
	}
	return out, nil
}

// nachZahl: the keys, those with the most first.
func nachZahl(c sorter.Counts) []string {
	keys := slices.Clone(c.Keys())
	slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(c.Get(b), c.Get(a)) })
	return keys
}
