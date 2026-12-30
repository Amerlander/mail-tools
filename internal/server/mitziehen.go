package server

import (
	"mail-tools/internal/backup"
	"mail-tools/internal/sorter"
)

// --- The backup follows every run on the server (backup.Follow), whoever started it: the job does it before and after it moves mails there,
// a backup run before it fetches, and aufholen whatever is left, for example a run of the command line. The mails are moved on the server
// already, so what goes wrong in the backup is part of the result and no error of the run.

const belegtMitziehen = "Gerade folgt das Backup dem, was auf dem Server verschoben wurde. Einen Moment, dann erneut versuchen."

// backupErgebnis: what became of the mails of a run in the backup.
type backupErgebnis struct {
	Moved int    `json:"moved"`
	Cold  int    `json:"cold,omitempty"` // only in the second copy, they stay in their folder there
	Open  int    `json:"open,omitempty"` // still to come
	Left  int    `json:"left,omitempty"` // could not be moved
	Error string `json:"error,omitempty"`
}

func ergebnisVon(c backup.FollowCount) *backupErgebnis {
	return &backupErgebnis{Moved: c.Moved, Cold: c.Cold, Open: c.Open, Left: c.Left}
}

// folgeLauf is mitziehen after the run moved mails (undo: after it was undone); nil without a backup.
func (s *server) folgeLauf(j *job, account, runID string, l sorter.Layout, undo bool) *backupErgebnis {
	if s.Backup == nil {
		return nil
	}
	r, err := s.mitziehen(j, account, l)
	by := r.Runs
	if undo {
		by = r.Undone
	}
	out := ergebnisVon(by[runID])
	if err != nil {
		out.Error = fehlertext(err)
	} else if out.Moved > 0 {
		s.logf(j, "%s: im Backup auch verschoben: %s.", s.kontoName(account), mailsText(out.Moved))
	}
	return out
}

// mitziehen lets the backup of the account follow the log of the moves. While an index job the owner started is at the backup, it is only noted
// what is to come; aufholen does it once that is through. Not to be cancelled: it takes seconds, and half of it would leave the backup in
// neither order. Before the job moves anything it makes sure that the place in the log is known.
func (s *server) mitziehen(j *job, account string, l sorter.Layout) (*backup.FollowResult, error) {
	if s.Backup == nil {
		return &backup.FollowResult{}, nil
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return &backup.FollowResult{}, err
	}
	r, err := backup.Follow{DataDir: dataDir, StateDir: s.StateDir, Account: account, Layout: l, Wait: !s.backupNehmen(j)}.Run()
	s.bewegt(r)
	return r, err
}

// bewegt: an index update is due once the backup is free again (indexNachholen).
func (s *server) bewegt(r *backup.FollowResult) {
	if r.Moved > 0 {
		s.mu.Lock()
		s.index.offen = true
		s.mu.Unlock()
	}
}

// backupNehmen holds what works on the backup in the background until the job, which is running, ends. false: an index job the owner started
// is at it, and nobody stops that.
func (s *server) backupNehmen(j *job) bool {
	s.mu.Lock()
	schon := j.imBackup
	s.mu.Unlock()
	if schon {
		return true
	}
	s.sperren(func() bool { return s.indexBelegt() != "" })
	defer s.mu.Unlock()
	if s.indexBelegt() != "" {
		s.indexNachholen(false)
		return false
	}
	j.imBackup = true
	return true
}

// aufholen lets the backup follow what it could not follow at once, or did not know of: runs of the command line, a file that was open, an index
// job in the way. If something else is under way, the next time does it.
func (s *server) aufholen() {
	if s.Backup == nil {
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return
	}
	var offen []string
	for _, k := range konten {
		if backup.Behind(dataDir, s.StateDir, k.Name) {
			offen = append(offen, k.Name)
		}
	}
	if len(offen) == 0 {
		return
	}
	s.kurz.mu.Lock() // before s.mu; the steps of a sync must not find the backup busy in between
	s.mu.Lock()
	frei := (s.kurz.job == nil || s.kurz.job.Status != "running") && s.belegtOderIndex() == ""
	s.zieht = s.zieht || frei
	s.mu.Unlock()
	s.kurz.mu.Unlock()
	if !frei {
		return
	}
	s.sperren(func() bool { return false })
	s.mu.Unlock()
	for _, name := range offen {
		r, _ := backup.Follow{DataDir: dataDir, StateDir: s.StateDir, Account: name}.Run() // an error: the next time tries again
		s.bewegt(r)
	}
	s.mu.Lock()
	s.zieht = false
	s.indexNachholen(false)
	s.mu.Unlock()
}

// What became in the backup of a mail the owner moved
const (
	backupGefolgt = "moved"
	backupOhne    = "none"   // not backed up yet, or there is no backup
	backupKalt    = "cold"   // it is only in the second copy by now and keeps its folder there
	backupSpaeter = "open"   // it follows once its file can be moved
	backupFehler  = "failed" // it is still in the folder it was in
)

// folgeKorrektur: the backup after the owner moved mails (l: of the paths there), or took that back. The caller holds the backup (mitKorrektur).
func (s *server) folgeKorrektur(account, runID string, l sorter.Layout, undo bool) string {
	if s.Backup == nil {
		return backupOhne
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return backupFehler
	}
	r, err := backup.Follow{DataDir: dataDir, StateDir: s.StateDir, Account: account, Layout: l}.Run()
	s.bewegt(r)
	c := r.Runs[runID]
	if undo {
		c = r.Undone[runID]
	}
	switch {
	case err != nil || c.Left > 0:
		return backupFehler
	case c.Open > 0:
		return backupSpaeter
	case c.Cold > 0:
		return backupKalt
	case c.Moved > 0:
		return backupGefolgt
	}
	return backupOhne
}
