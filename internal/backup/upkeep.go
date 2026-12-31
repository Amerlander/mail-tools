package backup

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
)

// Upkeep looks after what is backed up already: it records the state of mails saved before there were records, brings
// the second copy up to date (copy.go) and checks the files here (check.go) and there (copycheck.go). It works in the background, one run at a time,
// and never holds up a backup or re-sorting: Pause stops it within one file, Resume goes on where it was.
//
// The gate is what makes Pause safe: everything a run does to the backup folder happens inside touch, one file at a
// time. The second copy may hang on a dead network drive for a minute; that happens outside the gate, so Pause does
// not wait for it.
type Upkeep struct {
	c UpkeepConfig

	gate sync.RWMutex // read: a run touches the backup folder; Pause takes it once to wait for them

	mu        sync.Mutex
	paused    bool
	again     bool // asked for while a run was ending
	wantCheck bool // the owner asked for a check
	run       *upkeepRun

	wantCopyCheck bool          // the same for the second copy
	portion       time.Duration // copyCheckPortion; shorter in tests

	textPortion time.Duration     // the constant; shorter in tests
	texts       map[string]string // records of the account folders whose texts all have the present form (texts.go); only for the run

	heldMu sync.Mutex // reportHeld

	copyMu     sync.Mutex
	copyLoaded bool
	copy       copyConfig

	coldMu sync.Mutex
	cold   map[string]map[string]MailState // mails that are only in the second copy, by account folder (cold.go)

	reachMu sync.Mutex
	reach   *reachTry

	agesMu sync.Mutex
	ages   map[string]*accountAges // by account folder (ages.go)

	expiry  expiry // the period of the last place (expire.go)
	deleted func() // OnDeleted
}

// UpkeepConfig: DataDir is the backup folder, CopyFile holds the settings and state of the second copy (copy.json). Accounts says whose mails may expire (nil:
// nobody's).
type UpkeepConfig struct {
	DataDir  func() (home.DataDir, error)
	Accounts func() ([]accounts.Account, error)
	CopyFile string
	Now      func() time.Time
	SlowCopy time.Duration // so long each mail takes on its way to the copy or out of the backup folder; to show it (cmd/demo)
}

// CheckEvery: the files are checked again this long after the last complete check.
const CheckEvery = 7 * 24 * time.Hour

// Steps of a run
const (
	stepRecord = "record"
	stepCopy   = "copy"
	stepTexts  = "texts" // the texts of mails saved before, or moved since, are written anew (texts.go)
	stepCheck  = "check"
	stepAway   = "away" // older mails leave the backup folder (cold.go)
	stepBack   = "back" // and come back

	stepCopyCheck = "copycheck"

	stepExpired = "expired" // which mails are older than the period of the last place? (expire.go)
	stepDelete  = "delete"  // those the owner confirmed go for good (expiredelete.go)
)

type upkeepRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	UpkeepProgress
	pace pace
}

// UpkeepProgress: what the current run does. Done and Total are mails of this account, but of all accounts together while the copy is brought up to date
// (Done: what it has already) and while mails leave the backup folder or come back.
type UpkeepProgress struct {
	Step       string `json:"step"`
	Account    string `json:"account,omitempty"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Bytes      int64  `json:"bytes,omitempty"` // the same in bytes, of the copy
	BytesTotal int64  `json:"bytesTotal,omitempty"`
	Left       int    `json:"left,omitempty"` // seconds, at the pace so far; 0: too early to say
}

// pace estimates how long a step still takes.
type pace struct {
	step   string
	first  UpkeepProgress
	last   time.Time
	active time.Duration
}

const (
	paceAfter = 10 * time.Second // and so many mails, before it says anything
	paceMails = 20
	paceGap   = time.Minute // a longer one was the computer asleep
)

func (e *pace) left(p UpkeepProgress, now time.Time) int {
	if p.Total == 0 {
		return 0
	}
	if e.step != p.Step || p.Done < e.first.Done {
		*e = pace{step: p.Step, first: p, last: now}
		return 0
	}
	e.active += min(now.Sub(e.last), paceGap)
	e.last = now
	done := p.Done - e.first.Done
	if e.active < paceAfter || done < paceMails {
		return 0
	}
	most := float64(p.Total-p.Done) / float64(done)
	if b := p.Bytes - e.first.Bytes; b > 0 { // large mails may still come
		most = max(most, float64(p.BytesTotal-p.Bytes)/float64(b))
	}
	return int(most * e.active.Seconds())
}

func NewUpkeep(c UpkeepConfig) *Upkeep {
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Upkeep{c: c, portion: copyCheckPortion, textPortion: textPortion}
}

// Kick starts a run that does whatever is due. check: the owner wants all files checked now, before anything else.
func (u *Upkeep) Kick(check bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if check {
		u.wantCheck = true
		if u.run != nil {
			u.run.cancel() // goes on afterwards
		}
	}
	u.startLocked()
}

func (u *Upkeep) startLocked() {
	if u.paused {
		return // Resume starts it
	}
	if u.run != nil {
		u.again = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &upkeepRun{cancel: cancel, done: make(chan struct{})}
	u.run, u.again = r, false
	check, copyCheck := u.wantCheck, u.wantCopyCheck
	u.wantCheck, u.wantCopyCheck = false, false
	go func() {
		u.work(ctx, check, copyCheck)
		cancel()
		u.mu.Lock()
		u.run = nil
		close(r.done)
		if u.again {
			u.startLocked()
		}
		u.mu.Unlock()
	}()
}

// restart: the settings changed, a run that began with the former ones starts anew.
func (u *Upkeep) restart() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.run != nil {
		u.run.cancel()
	}
	u.startLocked()
}

// Pause stops the run and returns once it no longer touches the backup folder. Nothing starts until Resume.
func (u *Upkeep) Pause() {
	u.mu.Lock()
	u.paused = true
	if u.run != nil {
		u.run.cancel()
	}
	u.mu.Unlock()
	u.gate.Lock()
	u.gate.Unlock()
}

// Paused: between Pause and Resume.
func (u *Upkeep) Paused() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.paused
}

// Resume allows runs again and starts one.
func (u *Upkeep) Resume() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.paused = false
	u.startLocked()
}

// Idle waits until no run is left (for tests and the end of the program).
func (u *Upkeep) Idle() {
	for {
		u.mu.Lock()
		r := u.run
		u.mu.Unlock()
		if r == nil {
			return
		}
		<-r.done
	}
}

// touch does something to the backup folder, unless the run was stopped.
func (u *Upkeep) touch(ctx context.Context, fn func()) bool {
	u.gate.RLock()
	defer u.gate.RUnlock()
	if ctx.Err() != nil {
		return false
	}
	fn()
	return true
}

func (u *Upkeep) progress(step, account string, done, total int) {
	u.say(UpkeepProgress{Step: step, Account: account, Done: done, Total: total})
}

func (u *Upkeep) say(p UpkeepProgress) {
	u.mu.Lock()
	if u.run != nil {
		p.Left = u.run.pace.left(p, time.Now())
		u.run.UpkeepProgress = p
	}
	u.mu.Unlock()
}

// slow waits as long as the demo wants.
func (u *Upkeep) slow(ctx context.Context) {
	if u.c.SlowCopy > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(u.c.SlowCopy):
		}
	}
}

// backupAccountNames: every account with a backup in the folder, also one no longer in the list of accounts.
func backupAccountNames(dataDir string) ([]string, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && reKonto.MatchString(e.Name()) &&
			(exists(IndexFileFor(dataDir, e.Name())) || exists(StatesFileFor(dataDir, e.Name()))) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// work: what the owner confirmed to delete goes first (expiredelete.go). Then record what is not recorded yet (the copy takes only files whose state is known),
// then a portion of the texts that have to be written anew (texts.go), then the copy, then older mails leave the backup folder if the owner wants that (cold.go), then it looks what is too old for the last place (expire.go), then
// the check, and last a portion of the check of the copy, which takes longest. A check the owner asked for (force) comes first, one of the copy (copyForce) as soon as the copy is up to date.
func (u *Upkeep) work(ctx context.Context, force, copyForce bool) {
	dd, err := u.c.DataDir()
	if err != nil {
		return
	}
	names, err := backupAccountNames(dd.Path)
	if err != nil {
		return // no backup yet
	}
	if force || copyForce { // also survives a restart of the program
		started := u.touch(ctx, func() {
			for _, n := range names {
				if force {
					c := readCheck(dd.Path, n)
					c.StartedAt, c.After = iso(u.c.Now()), ""
					writeJSON(CheckFileFor(dd.Path, n), c)
				}
			}
			if copyForce {
				u.askCopyCheck(dd.Path, names)
			}
		})
		if !started { // stopped at once
			u.mu.Lock()
			u.wantCheck, u.wantCopyCheck = u.wantCheck || force, u.wantCopyCheck || copyForce
			u.mu.Unlock()
			return
		}
	}
	u.deleteExpired(ctx, dd.Path)
	for _, n := range names {
		if never := readCheck(dd.Path, n).FinishedAt == ""; never {
			u.checkAccount(ctx, dd.Path, n, stepRecord)
		} else if force {
			u.checkAccount(ctx, dd.Path, n, stepCheck)
		}
	}
	for _, n := range names {
		if u.recheck(ctx, dd.Path, n) {
			force = true // the copy may take those mails now
		}
	}
	if u.reformTexts(ctx, dd.Path, names) {
		defer func() { // the rest right after this run
			u.mu.Lock()
			u.again = u.again || ctx.Err() == nil
			u.mu.Unlock()
		}()
	}
	u.copyAll(ctx, dd.Path, names, force)
	u.place(ctx, dd.Path, names)
	u.reckon(ctx, dd.Path, names)
	u.checkCopies(ctx, dd.Path, names, true)
	for _, n := range names {
		if ctx.Err() == nil && readCheck(dd.Path, n).due(u.c.Now()) {
			u.checkAccount(ctx, dd.Path, n, stepCheck)
		}
	}
	u.checkCopies(ctx, dd.Path, names, false)
}

// UpkeepStatus is what the interface shows of it.
type UpkeepStatus struct {
	Running *UpkeepProgress `json:"running"` // nil: nothing runs
	Copy    CopyStatus      `json:"copy"`
	Check   CheckStatus     `json:"check"`
	Expiry  ExpiryStatus    `json:"expiry"`
}

func (u *Upkeep) Status() (*UpkeepStatus, error) {
	dd, err := u.c.DataDir()
	if err != nil {
		return nil, err
	}
	st := &UpkeepStatus{}
	u.mu.Lock()
	if u.run != nil && u.run.Step != "" {
		p := u.run.UpkeepProgress
		st.Running = &p
	}
	waiting := u.paused || u.run != nil
	u.mu.Unlock()
	st.Copy = u.copyStatus(dd.Path)
	st.Copy.Waiting = waiting && !st.Copy.Stopped
	st.Copy.Running = st.Running != nil && st.Running.Step == stepCopy && !st.Copy.Stopped
	names, err := backupAccountNames(dd.Path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	st.Check = checkStatus(dd.Path, names)
	if st.Expiry, err = u.Expiry(); err != nil {
		return nil, err
	}
	st.Copy.Check = u.copyCheckStatus(dd.Path, names, u.copySettings(), st.Check.Findings)
	if err := u.coldStatus(&st.Copy, dd.Path, names); err != nil {
		return nil, err
	}
	return st, nil
}

func sameOrInside(folder, p string) bool {
	rel, err := filepath.Rel(folder, p)
	return err == nil && rel != ".." && !hasParentPrefix(rel)
}

func hasParentPrefix(rel string) bool {
	return len(rel) > 2 && rel[:2] == ".." && os.IsPathSeparator(rel[2])
}
