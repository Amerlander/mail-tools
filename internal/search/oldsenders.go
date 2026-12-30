package search

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/sendercheck"
)

// Once the index is up to date, the senders of the old mails are checked in the background, once each: mails outside spam and trash
// about whose sender nobody has said anything yet. Such a check can only confirm. It makes way for everything that changes the
// backup or the index and goes on afterwards, because what is done is in the index (table old_checks) and the results are kept.

const (
	oldBatch    = 50
	oldCheckers = 4                // fewer than for new mails, nobody waits for these
	oldFlush    = 20 * time.Second // the index gets the results this often: each time the search has to read its numbers anew
	oldPause    = time.Hour        // when the DNS gives no answer at all

	// oldFrom: younger mails belong to the step after the index. Two days more than newFor, so that by no clock and in no time zone the
	// day of the check could make such a mail one that was new then (newOn), which could turn out „not confirmed“.
	oldFrom = newFor + 48*time.Hour
)

// oldAgain: after this time a mail whose key the DNS did not tell is tried again. A variable for the tests.
var oldAgain = 24 * time.Hour

// OldStatus: how far the check of the old mails is.
type OldStatus struct {
	Running   bool `json:"running"`
	Done      int  `json:"done"`
	Total     int  `json:"total"`     // of this run, which begins with what is left
	Confirmed int  `json:"confirmed"` // since the start of the program
	Cancelled bool `json:"cancelled"` // by the owner; it goes on after the next update of the index
}

// oldCheck hangs on the Service, guarded by its mu.
type oldCheck struct {
	OldStatus
	paused    bool // between PauseOld and ResumeOld
	cancel    context.CancelFunc
	done      chan struct{} // closed when the last run has ended; nil: there was none
	active    bool
	notBefore time.Time
	away      *senderDoc // one of the mails that wait for the second copy, if nothing else is left to do
}

// startOld lets the check go on if nothing is in the way and the index is up to date. fresh: right after an update of the index.
// Call under s.mu.
func (s *Service) startOld(fresh bool) {
	o := &s.old
	if o.active || o.paused || s.o.SenderChecks == nil || s.job != nil && s.job.Status != "done" {
		return
	}
	if fresh {
		o.Cancelled = false
	} else if o.Cancelled || time.Now().Before(o.notBefore) {
		return
	}
	d, err := s.conn()
	if err != nil || d == nil || !schemaOk(d) || getMeta(d, "last_update_at") == nil {
		return
	}
	file, err := s.file()
	if err != nil {
		return
	}
	dir, err := s.dataDir()
	if err != nil {
		return
	}
	away := o.away
	if fresh {
		away = nil // there may be other mails now
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	o.cancel, o.done, o.active, o.Done, o.Total = cancel, done, true, 0, 0
	go func() {
		defer close(done)
		defer cancel()
		r := &oldRun{s: s, ctx: ctx, dir: dir, away: map[string]bool{}}
		if away == nil || !r.outOfReach(away) {
			r.run(file) // an error of the index: the next update meets it too, and says so
			away = r.waiting
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		o.active, o.Running, o.away = false, false, nil
		if ctx.Err() == nil {
			o.away = away
		}
		if r.noDNS {
			o.notBefore = time.Now().Add(oldPause)
		}
	}()
}

// CheckOld lets the check of the old mails go on if something is left to do: after the start of the program, and now and then for the
// mails that had to wait.
func (s *Service) CheckOld() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startOld(false)
}

// CancelOld stops the check for the owner until the next update of the index (false = none was running).
func (s *Service) CancelOld() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.old.active {
		return false
	}
	s.old.Cancelled = true
	s.stopOld()
	return true
}

// PauseOld stops the check until ResumeOld and waits until it has let go of all files.
func (s *Service) PauseOld() {
	s.mu.Lock()
	s.old.paused = true
	done := s.stopOld()
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// OldPaused: between PauseOld and ResumeOld
func (s *Service) OldPaused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.old.paused
}

func (s *Service) ResumeOld() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.old.paused {
		s.old.paused = false
		s.startOld(false)
	}
}

// stopOld: done is closed once it has stopped (nil: there was no run). Call under s.mu.
func (s *Service) stopOld() (done chan struct{}) {
	if s.old.active {
		s.old.cancel()
		s.old.Running = false
	}
	return s.old.done
}

type oldRun struct {
	s       *Service
	ctx     context.Context
	dir     string
	away    map[string]bool // accounts whose mails in the second copy are out of reach
	waiting *senderDoc      // one of those
	noDNS   bool
}

// oldResult goes into the index. again 0: this mail is done with, else the time (ms) from which on it is looked at again.
type oldResult struct {
	id          int64
	again       int64
	note, unsub int
}

func (r *oldRun) run(file string) error {
	hosts := map[string]string{}
	if r.s.o.Hosts != nil { // without them the notes would be judged wrongly
		var err error
		if hosts, err = r.s.o.Hosts(); err != nil {
			return err
		}
	}
	db, err := openWrite(file)
	if err != nil {
		return err
	}
	defer db.Close()
	docs, err := oldDocs(db)
	if err != nil || len(docs) == 0 {
		return err
	}
	w, err := newWriter(context.Background(), db)
	if err != nil {
		return err
	}
	defer w.close()
	r.progress(0, len(docs), 0)

	checker := sendercheck.New(r.s.o.KeyLookup) // one for all accounts, so that each key is asked for once
	var results []oldResult
	flushed := time.Now()
	flush := func() error {
		list := results
		results, flushed = nil, time.Now()
		return tx(db, func() error {
			for _, x := range list {
				if x.note != noteNone {
					if _, err := w.exec("updateNote", x.note, x.unsub, x.id); err != nil {
						return err
					}
				}
				if _, err := w.exec("oldDone", x.id, x.again); err != nil {
					return err
				}
			}
			return nil
		})
	}
	for at := 0; at < len(docs) && r.ctx.Err() == nil && !r.noDNS; at += oldBatch {
		batch := docs[at:min(at+oldBatch, len(docs))]
		found := r.batch(checker, hosts, batch)
		results = append(results, found...)
		r.noDNS = checker.Down()
		confirmed := 0
		for _, x := range found {
			if x.note == noteConfirmed {
				confirmed++
			}
		}
		r.progress(at+len(batch), len(docs), confirmed)
		if time.Since(flushed) > oldFlush {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// oldDocs: the mails still to be checked, the newest first, those tried before last. Among them are mails the provider has noted as
// not confirmed; the index does not tell them apart, their header does.
func oldDocs(db *dbConn) ([]senderDoc, error) {
	rows, err := db.QueryContext(context.Background(), `SELECT d.id, d.account, d.eml, d.sender_addr, d.folder FROM docs d LEFT JOIN old_checks o ON o.id = d.id
    WHERE d.note = ? AND d.spam = 0 AND d.trash = 0 AND d.sender_addr <> '' AND d.size <= ? AND (o.id IS NULL OR o.again > 0 AND o.again <= ?)
    ORDER BY o.id IS NOT NULL, d.date_ts DESC, d.id DESC`, noteNone, stepMax, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSenderDocs(rows)
}

func (r *oldRun) progress(done, total, confirmed int) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	o := &r.s.old
	o.Running, o.Done, o.Total = r.ctx.Err() == nil, done, total // stopped meanwhile: it only finishes its batch
	o.Confirmed += confirmed
}

// batch checks some mails and says what the index is to note about them. Those not mentioned are looked at again in the next run.
func (r *oldRun) batch(checker *sendercheck.Checker, hosts map[string]string, docs []senderDoc) (out []oldResult) {
	type open struct {
		senderDoc
		j   *Judge
		raw []byte
	}
	var whole []open
	now := time.Now()
	settle := func(d senderDoc, j *Judge, raw []byte) {
		x := oldResult{id: d.id, note: j.note(raw, d.address)}
		x.unsub, _ = unsubOf(raw, j, d.address)
		out = append(out, x)
	}
	for _, d := range docs {
		if r.ctx.Err() != nil {
			return out
		}
		file := r.find(d)
		if file == "" {
			continue
		}
		head, err := r.read(file, false)
		if err != nil {
			continue // gone or moved since: the next update of the index
		}
		j := &Judge{account: d.account, host: hosts[d.account], kept: r.s.o.SenderChecks, lookup: r.s.o.KeyLookup, places: r.s.o.SenderNotes}
		h := headerLines(head)
		if o := j.noted(h, d.address); o.State != OriginUnchecked { // there is a note
			settle(d, j, head)
			continue
		}
		if _, kept, err := j.kept.Get(head); err != nil {
			continue
		} else if kept {
			settle(d, j, head)
			continue
		}
		if at, ok := delivered(h); ok && at.After(now.Add(-oldFrom)) && at.Before(now.Add(48*time.Hour)) {
			out = append(out, oldResult{id: d.id, again: at.Add(oldFrom).UnixMilli()})
			continue
		}
		if c := (&Checks{j: j}); !c.head(head) {
			settle(d, j, head)
			continue
		}
		if raw, err := r.read(file, true); err == nil {
			whole = append(whole, open{d, j, raw})
		}
	}
	// By account, because that is how Checks work
	for len(whole) > 0 && r.ctx.Err() == nil {
		j := whole[0].j
		var mails [][]byte
		var rest []open
		var these []open
		for _, m := range whole {
			if m.account == j.account {
				these, mails = append(these, m), append(mails, m.raw)
			} else {
				rest = append(rest, m)
			}
		}
		(&Checks{j: j, c: checker, left: time.Hour, workers: oldCheckers}).Mails(r.ctx, mails)
		for _, m := range these {
			if _, kept, err := j.kept.Get(m.raw); err == nil && kept {
				settle(m.senderDoc, j, m.raw)
			} else if r.ctx.Err() == nil { // no clear answer
				out = append(out, oldResult{id: m.id, again: now.Add(oldAgain).UnixMilli()})
			}
		}
		whole = rest
	}
	return out
}

// find: where the mail is now. "": nowhere, or in the second copy and that is out of reach.
func (r *oldRun) find(d senderDoc) string {
	if file := ResolveEml(r.dir, d.account, d.eml); file != "" {
		return file
	}
	if r.away[d.account] {
		return ""
	}
	file, cold, err := r.s.find(r.dir, d.account, d.eml)
	if cold && err != nil {
		r.away[d.account], r.waiting = true, &d
	}
	if err != nil {
		return ""
	}
	return file
}

func (r *oldRun) outOfReach(d *senderDoc) bool {
	r.find(*d)
	return r.away[d.account]
}

// read the header or the whole mail. It does not wait for a drive that hangs once the run is to stop: a backup may want to start.
func (r *oldRun) read(file string, whole bool) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	got := make(chan result, 1)
	go func() {
		if !whole {
			head, _, err := mailparse.ReadMailHead(file)
			if err != nil || mailparse.HeadEnd(head) >= 0 {
				got <- result{head, err}
				return
			}
		}
		b, err := os.ReadFile(file)
		got <- result{b, err}
	}()
	select {
	case x := <-got:
		return x.b, x.err
	case <-r.ctx.Done():
		if rel, err := filepath.Rel(r.dir, file); err != nil || !filepath.IsLocal(rel) { // in the second copy
			return nil, r.ctx.Err()
		}
		x := <-got // in the backup folder nobody may have a file open when it is about to change
		return x.b, x.err
	}
}
