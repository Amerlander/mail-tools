package server

import (
	"context"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- Whom the owner knows before the first backup, for the assistant for a new installation (einrichtung.go, entwurf.go). Spam rules leave these
// senders alone (search.Senders.Spares), and they come from the backup. The assistant counts and moves before there is one, so it asks the mailboxes:
// sorter.ReadDealings. It holds that in memory only, for the counts that follow and for the other accounts that are set up with it.

type vorabKonto struct {
	sorter.Dealings
	at time.Time
}

// vorabLesen asks the mailboxes of these accounts, unless they are backed up already or were asked a short while ago. One that does not answer costs
// nothing but the knowledge.
func (s *server) vorabLesen(ctx context.Context, j *job, names []string) error {
	for _, name := range names {
		s.mu.Lock()
		k, da := s.vorab[name]
		s.mu.Unlock()
		if da && time.Since(k.at) < planTTL || s.Search.Indexed(name) {
			continue
		}
		s.fortschritt(j, phaseBekannte, 0, 0)
		d, err := s.vorabFragen(ctx, j, name)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k = vorabKonto{d, time.Now()}
		if err != nil {
			s.logf(j, "%s: Wem du schon geschrieben hast, ließ sich nicht lesen: %s", s.kontoName(name), fehlertext(err))
			k.at = time.Time{} // the next count asks again
		}
		s.mu.Lock()
		if s.vorab == nil {
			s.vorab = map[string]vorabKonto{}
		}
		s.vorab[name] = k
		s.mu.Unlock()
	}
	return nil
}

func (s *server) vorabFragen(ctx context.Context, j *job, name string) (d sorter.Dealings, err error) {
	folders, err := s.Rules().Folders()
	if err != nil {
		return d, err
	}
	c, conf, err := s.verbinden(ctx, j, name)
	if err != nil {
		return d, err
	}
	defer c.Logout()
	return sorter.ReadDealings(ctx, c, conf, folders)
}

// vorabBekannte: whom the owner of the account knows, from the backup or, before the first one, from what vorabLesen found (early). unsure: it is
// early, and the sent mails of the account did not tell, so nobody may promise that the spam rules leave people the owner knows alone.
func (s *server) vorabBekannte(name string, conf sorter.Conf, folders rules.Folders) (x *search.Senders, early, unsure bool, err error) {
	if x, err = sorter.NewSenders(s.Search, s.Accounts, name, conf, folders); err != nil || x != nil || s.Search.Indexed(name) {
		return x, false, false, err
	}
	var all []sorter.Dealings
	s.mu.Lock()
	for _, k := range s.vorab {
		all = append(all, k.Dealings)
	}
	sent := s.vorab[name].Sent
	s.mu.Unlock()
	x, err = sorter.NewEarlySenders(s.Search, s.Accounts, conf, folders, all)
	return x, true, x == nil || !sent, err
}

// spamGruppe is the key of the rule group for spam.
const spamGruppe = "spam"

type gruppenMail struct {
	rule string
	sorter.Mail
}

// gruppeNimmt: the mails that rules of this group move in the plan. rs: the rules it was made with.
func gruppeNimmt(p *sorter.Plan, rs []*rules.Rule, group string) (out []gruppenMail) {
	of := map[string]bool{}
	for _, r := range rs {
		of[r.ID] = !r.Own && r.Group == group
	}
	for _, q := range p.Sources {
		for _, it := range q.Items {
			if of[it.RuleID] {
				out = append(out, gruppenMail{it.RuleID, sorter.Mail{MessageID: it.MessageID, From: it.From, Subject: it.Subject, Date: it.Date}})
			}
		}
	}
	return out
}

// spamText: what the group for spam does, as long as unsure (vorabBekannte) holds: the text of the rules promises too much then.
func spamText() string {
	return lang.T("Gefälschte Absender, Abzocke und Werbung, die niemand bestellt hat. Diese Regeln können sich eher irren als die anderen, und Mail-Tools weiß noch nicht, wen du kennst. Sieh dir die Mails deshalb vorher an.")
}
