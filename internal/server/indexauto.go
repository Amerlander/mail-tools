package server

import "mail-tools/internal/backup"

// --- Automatic index update: after every backup, applied re-sorting and its undo the server starts the index update
// itself, whoever started the run (interface, tray, schedule). Such an update makes way: a backup or re-sorting that
// wants to start stops it, and it starts again after that run (what it has read so far stays in the index). An index
// job started by hand still blocks them (indexBelegt).

// indexZustand hangs on the server, guarded by s.mu.
type indexZustand struct {
	offen    bool   // the backup changed and no update has covered it yet
	auto     string // ID of the index job last started automatically
	nachlauf bool   // a backup is running or has just ended, its update has not been decided yet
	between  string // ID of the last one started for mails that had just come in (between.go)
}

// comesIn: a mail that has just come in is being saved and sorted, or read into the index. That takes a few seconds, and the search stays quiet about it.
func (s *server) comesIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.betweenRun != nil || s.index.between != "" && s.index.between == s.index.auto && s.autoIndexLaeuft()
}

// indexLaeuft: is any index job running?
func (s *server) indexLaeuft() bool { return s.Search != nil && s.Search.IsIndexing() }

// autoIndexLaeuft: is the running index job one the server started itself? Call under s.mu.
func (s *server) autoIndexLaeuft() bool {
	if s.Search == nil || s.index.auto == "" {
		return false
	}
	j := s.Search.Job()
	return j != nil && j.Status == "running" && j.ID == s.index.auto
}

// indexAussteht: an update is running or about to start (a restart waits for it). Call under s.mu.
func (s *server) indexAussteht() bool { return s.indexLaeuft() || s.index.offen || s.index.nachlauf }

// indexNachholen starts the update if the backup changed (geaendert, or still open from before) and nothing is in the
// way; otherwise it stays open until the run in the way ends. Call under s.mu.
func (s *server) indexNachholen(geaendert bool) {
	s.upkeepResume()
	if s.Search == nil {
		return
	}
	s.index.offen = s.index.offen || geaendert
	if s.sucheGrund() != "" {
		return
	}
	defer s.Search.ResumeOld() // the check of old senders; after an update it goes on by itself
	if !s.index.offen || s.indexLaeuft() {
		return
	}
	s.index.offen = false // also if it fails to start: the next run tries again, and the search tab says it is outdated
	if j, err := s.Search.StartIndex("aktualisieren", nil); err == nil {
		s.index.auto = j.ID
	}
}

// RebuildOldIndex starts building the index anew if the one there is of another version: the search does not use it, so
// it should not wait for the next backup. Call once after the start.
func (S *Server) RebuildOldIndex() {
	s := S.s
	if s.Search == nil || !s.Search.Outdated() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexNachholen(true)
}

// sperreVorIndex takes s.mu for a run that changes the backup. An automatic update in its way, the check of old senders, copy and file
// check are stopped first, unless the run could not start anyway. If the run then does not start, call indexNachholen.
func (s *server) sperreVorIndex() {
	s.sperren(func() bool { return s.belegt() != "" })
}

// sperren is sperreVorIndex for a run that may be under way already; umsonst (under s.mu): there is no point in stopping anything.
func (s *server) sperren(umsonst func() bool) {
	for {
		s.mu.Lock()
		if umsonst() {
			return
		}
		if s.Upkeep != nil && !s.Upkeep.Paused() {
			s.mu.Unlock()
			s.Upkeep.Pause()
			continue
		}
		if s.Search != nil && !s.Search.OldPaused() {
			s.mu.Unlock()
			s.Search.PauseOld()
			continue
		}
		if !s.autoIndexLaeuft() {
			return
		}
		s.index.offen = true
		s.Search.CancelIndex()
		s.mu.Unlock()
		s.Search.Idle()
	}
}

// checkOld lets the check of old senders go on that had to wait, for the second copy or the DNS, or after a restart.
func (s *server) checkOld() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Search != nil && s.sucheGrund() == "" {
		s.Search.CheckOld()
	}
}

// indexNachBeendetem starts the update if the ended backup saved mails. A run that was cancelled or ended with an
// error counts too if it saved some.
func (s *server) indexNachBeendetem(j *backup.Job) {
	gesichert := j.Status == "error" // broke off in the middle: the counts may be missing
	for _, a := range j.Accounts {
		gesichert = gesichert || a.Status == "ok" || a.Saved > 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.index.nachlauf = false
	s.indexNachholen(gesichert)
}
