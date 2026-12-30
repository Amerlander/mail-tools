package server

import (
	"context"
	"errors"
	"maps"
	"slices"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- The rules at the backup (internal/backup/byrules.go): they file the new mails of an account with „Backup sortieren“ while it is backed up, and „Neu
// sortieren …“ (neusortieren.go) moves what lies elsewhere by now. With „Postfach sortieren“ that is one run with the server: first the mails there, then their
// copies in the backup follow (mitziehen.go), then come the mails that are only in the backup.

// kontoWissen: what sorting goes by beside the rules.
type kontoWissen struct {
	senders *search.Senders // whom the owner knows
	judge   *search.Judge   // where the mails come from
}

// resortRules: the rules and the folders the accounts sort into, so that the backup looks like the server.
func (s *server) resortRules() (backup.Rules, error) {
	list, err := s.Accounts.List()
	if err != nil {
		return backup.Rules{}, err
	}
	dataDir, err := s.dataDir()
	return backup.Rules{Source: s.Rules(), FolderPaths: ordnerPfade(list), DataDir: dataDir}, err
}

// einsortieren is backup.FilingRules: what a backup run goes by when it files the new mails.
func (s *server) einsortieren(account string, dealings func(all bool) sorter.Dealings) (o backup.PlanOptions, err error) {
	if wartet, err := s.setupWartet(); err != nil {
		return o, err
	} else if wartet[account] { // the owner is still choosing the rules
		return o, backup.ErrFileLater
	}
	rs, err := s.resortRules()
	if err != nil {
		return o, err
	}
	if o.Rules, o.Fingerprint, err = rs.Load(account); err != nil {
		return o, err
	}
	if o.Chosen, err = rs.Chosen(account); err != nil {
		return o, err
	}
	o.Judge = s.Search.Judge(account)
	if o.Senders, err = s.bekannte(account); err != nil {
		return o, err
	}
	if o.Senders != nil { // the index is updated after the backup, so it does not know the sent mails of this run
		for _, to := range dealings(false).To {
			o.Senders.Wrote(to)
		}
		return o, nil
	}
	k, err := s.Accounts.Get(account)
	if err != nil {
		return o, err
	}
	folders, err := s.Rules().Folders()
	if err != nil {
		return o, err
	}
	o.Senders, err = sorter.NewEarlySenders(s.Search, s.Accounts, sorter.Conf{FolderPaths: k.Sorter.FolderPaths}, folders, []sorter.Dealings{dealings(true)})
	return o, err
}

// neuImBackup: what „Neu sortieren …“ would move in the backup of an account.
type neuImBackup struct {
	plan   *backup.ResortPlan
	allein bool                          // the mailbox is not sorted, so these are all the mails there are
	counts map[string]backup.FolderCount // the mails the comparison has not counted on the server, if anything could move
	fehler string                        // why the mails that are only in the backup are left out
}

func (b *neuImBackup) moves() int {
	if b == nil || b.plan == nil {
		return 0
	}
	return b.plan.Moves()
}

func (b *neuImBackup) items() []backup.ResortItem {
	if b == nil || b.plan == nil {
		return nil
	}
	return b.plan.Items
}

// planImBackup works out what the rules move in the backup of an account. c: the connection to its mailbox, if that is sorted: then only what is not there counts,
// and gelesen are mails that are known to be there already. All others are looked for only if any of them would move, because that takes minutes.
// since: only mails of this day or later, if it is not empty.
func (s *server) planImBackup(ctx context.Context, j *job, n *neuSortieren, since string, k accounts.Account, w kontoWissen, c *sorter.IMAP, gelesen map[string]bool) (*neuImBackup, error) {
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	rs, err := s.resortRules()
	if err != nil {
		return nil, err
	}
	out, wer := &neuImBackup{allein: c == nil}, s.kontoName(k.Name)
	o := backup.PlanOptions{DataDir: dataDir, StateDir: s.StateDir, Account: k.Name, Standard: backup.StandardFolder(k), Judge: w.judge, Senders: w.senders,
		Sorted: c != nil, OnServer: gelesen, OnProgress: func(p backup.ResortProgress) { s.fortschritt(j, phaseBackup, p.Done, p.Total) }}
	if o.Since = since; c != nil {
		o.StandardSince = k.Sorter.Since
	}
	if !n.All {
		if o.Folders = n.Folders[k.Name]; c != nil {
			if o.Folders, err = backup.FoldersOf(dataDir, k.Name, o.Folders); err != nil {
				return nil, err
			}
		}
	}
	s.logf(j, "%s: prüfe die Mails im Backup …", wer)
	if out.plan, err = rs.Plan(ctx, o); err != nil {
		return nil, err
	}
	if len(out.plan.Items) == 0 {
		return out, nil
	}
	var da map[string]bool
	if c != nil {
		s.logf(j, "%s: sehe nach, welche Mails es nur noch im Backup gibt …", wer)
		if da, err = backup.OnServer(ctx, c.Conn, func(p backup.CheckProgress) {
			s.fortschritt(j, phasePostfach, p.FoldersDone, p.Folders)
		}); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out.plan, out.fehler = nil, fehlertext(err)
			s.logf(j, "%s: Mails, die nur im Backup liegen, bleiben diesmal außen vor: %s", wer, out.fehler)
			return out, nil
		}
		maps.Copy(da, gelesen)
		out.plan = out.plan.OnlyHere(da)
	}
	if len(out.plan.Items) > 0 {
		out.counts, err = backup.FolderCounts(dataDir, k.Name, da)
	}
	return out, err
}

// mitBackup adds the backup to the result of a dry run (summarizePlan).
func (b *neuImBackup) mitBackup(out map[string]any, p *sorter.Plan, folders int) {
	if b == nil {
		return
	}
	if b.allein {
		out["folders"], out["onlyBackup"] = folders, true
	}
	if b.fehler != "" {
		out["backupError"] = b.fehler
	}
	if b.plan == nil {
		return
	}
	out["moved"], out["offered"], out["inBackup"] = p.Moved+b.plan.Moves(), p.Offered+b.plan.Offered, b.plan.Moves()
	if b.allein {
		out["unmatchedCount"], out["byHand"], out["groupOff"], out["spared"], out["bodyChecked"] = b.plan.Unmatched, b.plan.Known, b.plan.Off, b.plan.Spared, b.plan.BodyChecked
	}
	summe, inhalt := sorter.Counts{}, map[string]bool{}
	for _, r := range out["rules"].([]regelZahl) {
		summe.Add(r.ID, r.N)
		inhalt[r.ID] = *r.Content
	}
	for _, id := range b.plan.Summary.Keys() {
		summe.Add(id, b.plan.Summary.Get(id))
		inhalt[id] = inhalt[id] || slices.Contains(b.plan.ContentRules, id)
	}
	if b.plan.Back > 0 {
		summe.Add(sorter.BackRule, b.plan.Back)
	}
	out["rules"] = regelListe(summe, inhalt)
}

// backupLauf: what a run moved in the backup beside the server, or there alone.
type backupLauf struct {
	RunID   string `json:"runId,omitempty"` // of backup.ListResortRuns, if anything moved
	Moved   int    `json:"moved"`
	Skipped int    `json:"skipped,omitempty"` // gone or changed since the dry run, or only in the second copy by now
	Failed  int    `json:"failed,omitempty"`
}

// neuAnwenden moves the mails in the backup. It is a run of its own there: that of the server has another ID, or undoing it would take these for its own.
func (s *server) neuAnwenden(ctx context.Context, j *job, p *backup.ResortPlan, bewegt func(dest string, n, done int)) (*backupLauf, error) {
	if !s.backupNehmen(j) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return nil, errors.New(s.indexBelegt())
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	s.logf(j, "%s: verschiebe %s im Backup …", s.kontoName(p.Account), mailsText(len(p.Items)))
	bis := 0
	res, err := backup.ApplyAccount(ctx, dataDir, p, sorter.NewRunID(), func(f backup.ResortProgress) {
		for ; bis < f.Done; bis++ {
			bewegt(p.Items[bis].ToMailbox, 1, bis+1)
		}
	})
	if res == nil {
		return nil, err
	}
	out := &backupLauf{Moved: res.Moved, Skipped: res.SkippedMissing + res.SkippedChanged + res.SkippedCold, Failed: res.Failed}
	if res.Moved > 0 {
		out.RunID = res.RunID
		s.indexFaellig()
	}
	if err == nil && res.Cancelled {
		err = ctx.Err()
	}
	return out, err
}

// indexFaellig: an index update is due once the backup is free again (indexNachholen).
func (s *server) indexFaellig() {
	s.mu.Lock()
	s.index.offen = true
	s.mu.Unlock()
}

// backupZurueck takes back what a run moved in the backup.
func (s *server) backupZurueck(ctx context.Context, j *job, l sorter.RunKey) error {
	if !s.backupNehmen(j) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return errors.New(s.indexBelegt())
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return err
	}
	s.logf(j, "%s: schiebe Mails im Backup zurück …", s.kontoName(l.Account))
	res, err := backup.UndoResort(ctx, dataDir, l.Account, l.RunID)
	if err != nil {
		return err
	}
	s.indexFaellig()
	s.addResult(j, map[string]any{"account": l.Account, "runId": l.RunID, "total": res.Total, "restored": res.Restored, "cold": res.Cold, "onlyBackup": true})
	return nil
}
