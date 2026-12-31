package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
)

// Second copy: the backup once more, in a folder of the owner's choice (another drive, a network folder). It has the
// same layout and can take the place of the backup folder. Its own <account>_files.jsonl says what is in it.
//
// Nothing in the copy is ever deleted or overwritten but what the owner confirmed (expire.go); there is no code here that does it:
//   - A mail moved in the backup (re-sorting) is moved in the copy as well.
//   - A mail gone from the backup stays in the copy.
//   - A file goes into the copy only if it still has its recorded checksum, so a damaged one never gets there.
//   - If a file with other content is in the way, that one is set aside as „<name>.frueher-<time>“. Only what the program made from the .eml and makes anew goes: its
//     text, and the ZIP once the attachments lie there as files (texts.go).
//
// The files besides the mails (duplicate index, state and logs of the re-sorting) are brought up to date too: logs only
// grow; the state is replaced.

// copyMarker says that a folder is a second copy. Without it nothing is written: a drive letter can belong to another
// stick today.
const copyMarker = "mail-tools-kopie.json"

const (
	copyWorkers     = 4
	copyFailuresMax = 20 // give up on this many mails that cannot be written
)

type copyMark struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	Note      string `json:"note"`
}

// copyConfig is copy.json: the settings and how far the copy is.
type copyConfig struct {
	Dir        string                  `json:"dir"`
	CompleteAt string                  `json:"completeAt,omitempty"` // the copy had everything the backup had then
	TriedAt    string                  `json:"triedAt,omitempty"`
	Error      string                  `json:"error,omitempty"` // why the last try did not finish
	Accounts   map[string]*copyAccount `json:"accounts,omitempty"`
	KeepMonths int                     `json:"keepMonths,omitempty"` // the backup folder keeps only this long (cold.go); 0: everything
	CheckEvery string                  `json:"checkEvery,omitempty"` // how often its files are checked (copycheck.go); empty: monthly
	LastMonths int                     `json:"lastMonths,omitempty"` // so long mails stay at the last place, the copy or without one this computer (expire.go); 0: for good
	Stopped    bool                    `json:"stopped,omitempty"`    // by the owner: nothing is copied, moved or checked there until they let it go on
}

type copyAccount struct {
	Mark       string `json:"mark,omitempty"`  // which copy (copyMark.ID)
	Stamp      string `json:"stamp,omitempty"` // of the records the copy was complete for
	Counted    string `json:"counted,omitempty"`
	CompleteAt string `json:"completeAt,omitempty"`
	Mails      int    `json:"mails"`          // in the copy
	Pending    int    `json:"pending"`        // mails not there yet, or not in their new folder
	Held       int    `json:"held,omitempty"` // not copied because damaged in the backup

	// The last time both sides were compared, so many were missing; what came later is counted on top while nothing is copied (countPending)
	Open   int    `json:"open,omitempty"`
	OpenAt string `json:"openAt,omitempty"`

	// Mails that are only in the copy (cold.go)
	Placed string `json:"placed,omitempty"` // day, period and records for which hot and cold were last put in order
	Stuck  int    `json:"stuck,omitempty"`  // could not be brought back, no longer intact in the copy
	Lost   int    `json:"lost,omitempty"`   // the copy does not know them
}

func (c copyConfig) clone() copyConfig {
	acc := map[string]*copyAccount{}
	for k, v := range c.Accounts {
		a := *v
		acc[k] = &a
	}
	c.Accounts = acc
	return c
}

// CopyStatus is what the interface shows of the copy.
type CopyStatus struct {
	Dir        string `json:"dir"` // empty: no second copy
	Running    bool   `json:"running"`
	Waiting    bool   `json:"waiting"` // goes on by itself once the current run gets to it, or the backup ends
	Stopped    bool   `json:"stopped"` // by the owner, until they let it go on
	CompleteAt string `json:"completeAt,omitempty"`
	TriedAt    string `json:"triedAt,omitempty"`
	Error      string `json:"error,omitempty"`
	Mails      int    `json:"mails"`
	Pending    int    `json:"pending"`
	Held       int    `json:"held"`
	SameDrive  bool   `json:"sameDrive"` // as the backup: no help if that drive fails

	LastMonths int   `json:"lastMonths"` // the last place, the copy or without one the backup folder, keeps only this long; 0: everything
	KeepMonths int   `json:"keepMonths"` // the backup folder keeps only this long; 0: everything
	Cold       int   `json:"cold"`       // mails that are only in the copy
	ColdBytes  int64 `json:"coldBytes"`
	Back       int   `json:"back"`  // of these, belong in the backup folder again
	Stuck      int   `json:"stuck"` // of these, no longer intact in the copy
	Lost       int   `json:"lost"`  // only in the copy, but the copy does not know them

	Check CopyCheckStatus `json:"check"`
}

// Behind: the copy lacks something, and not only because it is being made right now.
func (c CopyStatus) Behind() bool {
	if c.Dir == "" || c.Running {
		return false
	}
	if c.Lost > 0 {
		return true
	}
	if c.Error != "" || c.Stopped {
		return c.Pending > 0 || c.CompleteAt == ""
	}
	return c.Pending > 0 && !c.Waiting
}

// copySettings returns settings and state; the file is read once.
func (u *Upkeep) copySettings() copyConfig {
	u.copyMu.Lock()
	defer u.copyMu.Unlock()
	u.loadCopyLocked()
	return u.copy.clone()
}

func (u *Upkeep) loadCopyLocked() {
	if u.copyLoaded {
		return
	}
	u.copyLoaded = true
	if b, err := os.ReadFile(u.c.CopyFile); err == nil {
		json.Unmarshal(b, &u.copy)
	}
	if u.copy.Accounts == nil {
		u.copy.Accounts = map[string]*copyAccount{}
	}
}

// updateCopy changes the state, unless another folder was chosen since dir.
func (u *Upkeep) updateCopy(dir string, fn func(c *copyConfig)) {
	u.copyMu.Lock()
	defer u.copyMu.Unlock()
	u.loadCopyLocked()
	if u.copy.Dir != dir {
		return
	}
	fn(&u.copy)
	writeJSON(u.c.CopyFile, u.copy)
}

func (u *Upkeep) copyStatus(dataDir string) CopyStatus {
	c := u.copySettings()
	st := CopyStatus{Dir: c.Dir, CompleteAt: c.CompleteAt, TriedAt: c.TriedAt, Error: c.Error, SameDrive: sameDrive(c.Dir, dataDir),
		KeepMonths: c.KeepMonths, LastMonths: c.LastMonths, Stopped: c.Stopped}
	for _, a := range c.Accounts {
		st.Mails += a.Mails
		st.Pending += a.Pending
		st.Held += a.Held
		st.Stuck += a.Stuck
		st.Lost += a.Lost
	}
	return st
}

func sameDrive(a, b string) bool {
	if runtime.GOOS == "darwin" {
		return a != "" && macVolume(a) == macVolume(b)
	}
	return isWindows && a != "" && strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}

// macVolume: other disks and shares lie in /Volumes on the Mac; "" is the one it started from.
func macVolume(p string) string {
	rest, ok := strings.CutPrefix(filepath.ToSlash(filepath.Clean(p)), "/Volumes/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// SetCopyDir chooses the folder of the second copy (created if its parent exists) and starts copying. Empty: no longer
// copy; what is there stays.
func (u *Upkeep) SetCopyDir(dir string) error {
	dir = strings.Trim(strings.TrimSpace(dir), `"`) // Explorer copies a path with quotes
	if dir != "" {
		if !filepath.IsAbs(dir) {
			example := lang.T(`E:\Mail-Kopie oder \\server\ordner`)
			if runtime.GOOS == "darwin" {
				example = lang.T("/Volumes/Festplatte/Mail-Kopie")
			}
			return &StatusError{400, lang.T("Bitte den ganzen Pfad angeben, zum Beispiel ") + example + "."}
		}
		dir = filepath.Clean(dir)
		dd, err := u.c.DataDir()
		if err != nil {
			return err
		}
		if sameOrInside(dd.Path, dir) || sameOrInside(dir, dd.Path) {
			return &StatusError{400, lang.T("Die zweite Kopie braucht einen eigenen Ordner außerhalb des Backups, am besten auf einem anderen Laufwerk.")}
		}
	}
	checked, err := u.mayLeave(dir)
	if err != nil {
		return err
	}
	if dir != "" {
		if err := prepareCopyDir(dir, u.c.Now()); err != nil {
			return err
		}
	}
	u.gate.Lock() // no mail leaves the backup folder for the former copy in between
	if _, now, e := u.coldNow(); e != nil || now > checked && dir != u.copySettings().Dir {
		u.gate.Unlock()
		return &StatusError{409, lang.T("Gerade kommen noch Mails in die bisherige Kopie. Bitte noch einmal versuchen.")}
	}
	u.copyMu.Lock()
	u.loadCopyLocked()
	if dir != u.copy.Dir {
		keep, last := u.copy.KeepMonths, u.copy.LastMonths
		if dir == "" || u.copy.Dir == "" { // the last place is another one now, and what holds there is for the owner to say
			keep, last = 0, 0
		}
		u.copy = copyConfig{Dir: dir, Accounts: map[string]*copyAccount{}, KeepMonths: keep, CheckEvery: u.copy.CheckEvery, LastMonths: last}
		err = writeJSON(u.c.CopyFile, u.copy)
	}
	u.copyMu.Unlock()
	u.gate.Unlock()
	if err != nil {
		return err
	}
	u.restart()
	return nil
}

// StopCopy stops everything that is done with the second copy, or lets it go on where it was. What is there already stays, and so do the settings; new mails wait.
func (u *Upkeep) StopCopy(stop bool) error {
	u.copyMu.Lock()
	u.loadCopyLocked()
	if u.copy.Dir == "" {
		u.copyMu.Unlock()
		return &StatusError{400, lang.T("Es ist keine zweite Kopie eingerichtet.")}
	}
	u.copy.Stopped = stop
	err := writeJSON(u.c.CopyFile, u.copy)
	u.copyMu.Unlock()
	if err != nil {
		return err
	}
	u.restart()
	return nil
}

func (u *Upkeep) coldNow() (map[string][]MailState, int, error) {
	dd, err := u.c.DataDir()
	if err != nil {
		return nil, 0, err
	}
	return u.allCold(dd.Path)
}

// mayLeave: mails that are only in the copy must not be left behind when another folder is chosen, or none. Returns how
// many there are.
func (u *Upkeep) mayLeave(dir string) (int, error) {
	cold, n, err := u.coldNow()
	was := u.copySettings().Dir
	if err != nil || n == 0 || dir == was {
		return n, err
	}
	if dir == "" {
		return n, &StatusError{400, lang.T("%s nur noch in der zweiten Kopie. Zuerst bei „Wie lange Mails bleiben“ für diesen Rechner wieder „immer“ wählen und warten, bis sie zurück sind.", mailsLie(n))}
	}
	if k := missingIn(dir, cold); k > 0 {
		from := was
		if from == "" {
			from = lang.T("der bisherigen Kopie")
		}
		return n, &StatusError{400, lang.T("%s nur noch in der zweiten Kopie, und %d davon fehlen in diesem Ordner. Bitte zuerst den ganzen Inhalt von %s dorthin kopieren.", mailsLie(n), k, from)}
	}
	return n, nil
}

func mailsLie(n int) string {
	if n == 1 {
		return lang.T("1 Mail liegt")
	}
	return lang.T("%d Mails liegen", n)
}

func prepareCopyDir(dir string, now time.Time) error {
	if _, err := readMark(dir); err == nil {
		return nil // the copy of before
	}
	if !istOrdner(dir) {
		if !istOrdner(filepath.Dir(dir)) {
			return &StatusError{400, lang.T("Der Ordner %s ist nicht erreichbar.", filepath.Dir(dir))}
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			return &StatusError{400, lang.T("Der Ordner lässt sich nicht anlegen: ") + systemText(err)}
		}
	}
	err := writeJSON(filepath.Join(dir, copyMarker), copyMark{ID: newID(), CreatedAt: iso(now),
		Note: lang.T("Zweite Kopie des Mail-Backups von Mail-Tools. Ohne diese Datei schreibt Mail-Tools nicht mehr hierher.")})
	if err != nil {
		return &StatusError{400, lang.T("In den Ordner lässt sich nicht schreiben: ") + systemText(err)}
	}
	return nil
}

// systemText is the reason alone, without operation and path.
func systemText(err error) string {
	var pe *os.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err.Error()
	case errors.As(err, &le):
		return le.Err.Error()
	}
	return err.Error()
}

func readMark(dir string) (copyMark, error) {
	var m copyMark
	b, err := os.ReadFile(filepath.Join(dir, copyMarker))
	if err != nil {
		if istOrdner(dir) {
			return m, lang.Errorf("Im Ordner %s fehlt die Datei %s, an der Mail-Tools die Kopie erkennt. Liegt dort ein anderes Laufwerk?", dir, copyMarker)
		}
		return m, lang.Errorf("Der Ordner %s ist nicht erreichbar.", dir)
	}
	if err := json.Unmarshal(b, &m); err != nil || m.ID == "" {
		return m, lang.Errorf("Die Datei %s im Ordner %s ist beschädigt.", copyMarker, dir)
	}
	return m, nil
}

// stampOf changes with every change of the records.
func stampOf(dataDir, account string) string {
	fi, err := os.Stat(StatesFileFor(dataDir, account))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", fi.Size(), fi.ModTime().UnixNano())
}

// copyAll brings the second copy up to date, if there is one.
// retry: also look again at mails held back because they were damaged.
func (u *Upkeep) copyAll(ctx context.Context, dataDir string, names []string, retry bool) {
	c := u.copySettings()
	if c.Dir == "" || len(names) == 0 || ctx.Err() != nil {
		return
	}
	if c.Stopped {
		u.countPending(ctx, dataDir, names, c)
		return
	}
	start := iso(u.c.Now())
	mark, err := readMark(c.Dir)
	if err != nil {
		u.countPending(ctx, dataDir, names, c)
		u.updateCopy(c.Dir, func(c *copyConfig) { c.TriedAt, c.Error = start, err.Error() })
		return
	}
	if c.Error != "" { // within reach again
		u.updateCopy(c.Dir, func(c *copyConfig) { c.Error = "" })
	}
	var jobs []*copyJob // first what is to be done, so that the progress knows all of it
	defer func() {
		for _, j := range jobs {
			j.target.Close()
		}
	}()
	for _, n := range names {
		a := c.Accounts[n]
		if a == nil {
			a = &copyAccount{}
		}
		if a.Mark == mark.ID && a.Pending == 0 && (a.Held == 0 || !retry) && a.Stamp != "" && a.Stamp == stampOf(dataDir, n) {
			continue
		}
		var j *copyJob
		if j, err = u.prepareCopy(ctx, dataDir, n, c.Dir, mark, a); err != nil || j == nil {
			break
		}
		jobs = append(jobs, j)
	}
	all := u.copyTotal(ctx, dataDir, names, jobs)
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		if e := j.copy(ctx, dataDir, c.Dir, all); e != nil {
			err = e
			break
		}
	}
	if ctx.Err() != nil {
		return // goes on later
	}
	if err != nil { // perhaps the drive went away while copying
		if _, e := readMark(c.Dir); e != nil {
			err = e
		}
	}
	u.updateCopy(c.Dir, func(c *copyConfig) {
		c.TriedAt, c.Error = start, ""
		if err != nil {
			c.Error = err.Error()
		} else {
			c.CompleteAt = start
		}
	})
}

// countPending: the copy is out of reach or stopped; how many mails does it lack, with those saved or moved since it was last compared?
func (u *Upkeep) countPending(ctx context.Context, dataDir string, names []string, c copyConfig) {
	for _, n := range names {
		a := c.Accounts[n]
		if a == nil {
			a = &copyAccount{}
		}
		stamp := stampOf(dataDir, n)
		if stamp == a.Counted || stamp == a.Stamp {
			continue
		}
		var states *States
		var err error
		if !u.touch(ctx, func() { states, err = LoadStates(StatesFileFor(dataDir, n)) }) || err != nil {
			continue
		}
		since := a.OpenAt
		if since == "" { // from an earlier version, or never compared
			since = a.CompleteAt
		}
		a.Counted, a.Pending = stamp, a.Open
		for _, m := range states.All() {
			if max(m.since(), m.movedAt) > since { // the copy has a mail of which only the text is new
				a.Pending++
			}
		}
		u.updateCopy(c.Dir, func(c *copyConfig) { c.Accounts[n] = a })
	}
}

// copyRun copies one account.
type copyRun struct {
	u            *Upkeep
	account      string
	source, root string  // account folder in the backup and in the copy
	states       *States // records of the backup
	target       *States
	mu           sync.Mutex
	held, failed int
	err          error // first failure
	cancel       context.CancelFunc
	suffix       string // for files set aside
}

// copyJob is a copyRun with what is to be done: the mails the copy lacks.
type copyJob struct {
	*copyRun
	mark  string
	was   *copyAccount
	stamp string // of the records of the backup when they were read
	start string // when that was
	open  []MailState
	lost  int
}

// prepareCopy compares both sides and moves in the copy what was moved here. nil without an error: stopped.
func (u *Upkeep) prepareCopy(ctx context.Context, dataDir, account, dir string, mark copyMark, a *copyAccount) (*copyJob, error) {
	source, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	u.progress(stepCopy, account, 0, 0)
	j := &copyJob{mark: mark.ID, was: a, start: isoNow()}
	var states *States
	if !u.touch(ctx, func() {
		j.stamp = stampOf(dataDir, account)
		states, err = LoadStates(StatesFileFor(dataDir, account))
	}) || err != nil {
		return nil, err
	}
	target, err := LoadStates(StatesFileFor(dir, account))
	if err != nil {
		return nil, err
	}
	defer target.Close() // the next line opens it again
	j.copyRun = &copyRun{u: u, account: account, source: source, root: filepath.Join(dir, account), states: states, target: target,
		suffix: ".frueher-" + u.c.Now().Format("20060102-150405")}
	all := states.All()
	j.follow(ctx, all)
	if !u.relocate(ctx, dataDir, account, states) { // before the state below says that nothing is left to do
		return nil, nil
	}
	for _, m := range all {
		if t, ok := target.Get(m.Path); !ok || !sameFiles(m, t) {
			if m.cold { // nothing here to copy it from
				j.lost++
				continue
			}
			j.open = append(j.open, m)
		}
	}
	if len(j.open) > 0 { // for the case that it is stopped, or the program ends, before all of it is there
		j.state(dir, len(j.open))
	}
	return j, nil
}

// state notes how far the copy of this account is.
func (j *copyJob) state(dir string, pending int) {
	j.u.updateCopy(dir, func(c *copyConfig) {
		x := *j.was
		x.Mark, x.Mails, x.Pending, x.Held, x.Lost = j.mark, j.target.Size(), pending, j.held, j.lost
		x.Counted, x.Open, x.OpenAt = j.stamp, pending, j.start
		if pending == 0 && j.failed == 0 && j.lost == 0 {
			x.Stamp, x.Counted, x.CompleteAt = j.stamp, "", j.start
		}
		c.Accounts[j.account] = &x
	})
}

// copyTotal: how far the copy is as a whole, with every account. Done is what it has already.
func (u *Upkeep) copyTotal(ctx context.Context, dataDir string, names []string, jobs []*copyJob) *UpkeepProgress {
	p := &UpkeepProgress{Step: stepCopy}
	if len(jobs) == 0 {
		return p
	}
	for _, n := range names {
		u.touch(ctx, func() {
			if a, err := u.agesOf(dataDir, n); err == nil {
				p.Total += a.all.Mails
				p.BytesTotal += a.all.Bytes
			}
		})
	}
	open, bytes := 0, int64(0)
	for _, j := range jobs {
		open += len(j.open)
		for _, m := range j.open {
			bytes += m.size()
		}
	}
	p.Total, p.BytesTotal = max(p.Total, open), max(p.BytesTotal, bytes)
	p.Done, p.Bytes = p.Total-open, p.BytesTotal-bytes
	return p
}

// copy brings the mails there. all is the progress of all accounts and goes on with it.
func (j *copyJob) copy(ctx context.Context, dataDir, dir string, all *UpkeepProgress) error {
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	defer j.target.Close()
	defer j.states.Close()
	j.cancel = cancel
	all.Account = j.account
	if len(j.open) > 0 {
		j.u.say(*all)
	}
	inParallel(inner, copyWorkers, j.open, func(m MailState) {
		if inner.Err() != nil {
			return
		}
		j.u.slow(inner)
		j.mail(inner, m)
		j.mu.Lock()
		defer j.mu.Unlock()
		all.Done++
		all.Bytes += m.size()
		j.u.say(*all)
	})
	if j.err == nil && inner.Err() == nil {
		j.err = j.logs(inner, dataDir, dir)
	}
	left := 0
	for _, m := range j.open {
		if now, ok := j.states.Get(m.Path); ok { // with a text of the owner's
			m = now
		}
		if t, ok := j.target.Get(m.Path); !ok || !sameFiles(m, t) {
			left++
		}
	}
	j.state(dir, max(0, left-j.held))
	if j.err == nil && j.lost > 0 {
		return lang.Errorf("%s nur noch in der zweiten Kopie, sind dort aber nicht verzeichnet. Ist %s der richtige Ordner?", mailsLie(j.lost), dir)
	}
	return j.err
}

func sameFiles(want, is MailState) bool {
	if want.ID != is.ID {
		return false
	}
	for _, f := range want.Files {
		if g, ok := is.file(f.Name); !ok || g.Size != f.Size || g.Sum != f.Sum {
			return false
		}
	}
	return true
}

// follow moves mails in the copy that were moved in the backup. A mail that cannot be moved is copied like a new one.
func (r *copyRun) follow(ctx context.Context, all []MailState) {
	wanted := map[string]bool{}
	for _, m := range all {
		wanted[pfadSchluessel(m.Path)] = true
	}
	stray := map[string][]MailState{} // in the copy at a path the backup no longer has
	for _, t := range r.target.All() {
		if t.ID != "" && !wanted[pfadSchluessel(t.Path)] {
			stray[t.ID] = append(stray[t.ID], t)
		}
	}
	for _, m := range all {
		c := stray[m.ID]
		i := slices.IndexFunc(c, func(t MailState) bool { return sameMail(t, m) })
		if i < 0 || ctx.Err() != nil {
			continue
		}
		if _, ok := r.target.Get(m.Path); ok {
			continue
		}
		from, to := SafeJoin(r.root, c[i].Path), SafeJoin(r.root, m.Path)
		if from == "" || to == "" || exists(to) || os.MkdirAll(filepath.Dir(to), 0o755) != nil || os.Rename(from, to) != nil {
			continue
		}
		if r.target.Moved(c[i].Path, m.Path) == nil {
			stray[m.ID] = slices.Delete(c, i, i+1)
		}
	}
}

func (r *copyRun) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed++
	if r.err == nil {
		r.err = errors.New(lang.T("Schreiben in die Kopie gescheitert: ") + systemText(err))
	}
	if r.failed >= copyFailuresMax {
		r.cancel()
	}
}

// mail brings one mail folder into the copy. Damaged files are left out and reported; the mail then counts as not
// copied, until its files are as recorded again.
func (r *copyRun) mail(ctx context.Context, m MailState) {
	from, to := SafeJoin(r.source, m.Path), SafeJoin(r.root, m.Path)
	if from == "" || to == "" {
		return
	}
	have, _ := r.target.Get(m.Path)
	bad, owned := false, false
	for _, f := range m.Files {
		if g, ok := have.file(f.Name); ok && g.Size == f.Size && g.Sum == f.Sum {
			continue
		}
		var b []byte
		var is FileState
		var err error
		if !r.u.touch(ctx, func() { b, is, err = readState(from, f.Name) }) {
			return
		}
		if err != nil || is.Size != f.Size || is.Sum != f.Sum {
			if err != nil || !isText(f.Name) || !ownText(f, is, b) {
				bad = true
				continue
			}
			m, f, owned = m.ownedText(is), is, true // the owner changed it since the last check
		}
		var before *FileState
		if g, ok := have.file(f.Name); ok && isText(f.Name) && !have.Own {
			before = &g
		}
		if err := r.put(filepath.Join(to, filepath.FromSlash(f.Name)), b, f, before); err != nil {
			if ctx.Err() == nil {
				r.fail(err)
			}
			return
		}
	}
	if bad {
		r.mu.Lock()
		r.held++
		r.mu.Unlock()
		r.u.reportHeld(ctx, r.account, r.source, m)
		return
	}
	if owned && !r.u.touch(ctx, func() { r.states.Saved(m) }) {
		return
	}
	if err := r.target.Saved(m); err != nil {
		r.fail(err)
		return
	}
	r.dropZip(to, have, m)
}

// dropZip: the attachments lie beside the text as files now, in the copy as in the backup, so the ZIP the copy has of them goes. Only the one that was copied there.
func (r *copyRun) dropZip(folder string, had, m MailState) {
	name := zipOf(had)
	want, ok := had.file(name)
	if _, still := m.file(name); !ok || still {
		return
	}
	for _, f := range m.Files { // each of them has just been written, or was there
		if fi, err := os.Stat(filepath.Join(folder, filepath.FromSlash(f.Name))); err != nil || fi.Size() != f.Size {
			return
		}
	}
	file := filepath.Join(folder, name)
	if is, err := sumState(folder, name); err == nil && is.Size == want.Size && is.Sum == want.Sum {
		os.Remove(file)
	} else if err == nil {
		setAside(file, r.suffix)
	}
}

// put writes one file. It appears under its name only once it is complete. before: a version the program made itself, which goes; every other one is set aside.
func (r *copyRun) put(file string, b []byte, f FileState, before *FileState) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(file); err == nil {
		is, sum := []byte(nil), ""
		if fi.Size() == f.Size || before != nil && fi.Size() == before.Size {
			if is, err = os.ReadFile(file); err == nil {
				sum = checksum(is)
			}
		}
		if sum == f.Sum {
			return nil // there already, only the record is missing
		}
		if before == nil || sum != before.Sum {
			if err := setAside(file, r.suffix); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp := file + ".mt-tmp"
	if err := writeSynced(tmp, b); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		return err
	}
	setMod(file, f.Mod)
	return nil
}

// setMod gives a file its recorded modification time.
func setMod(file string, ms int64) {
	t := time.UnixMilli(ms)
	os.Chtimes(file, t, t)
}

// writeSynced returns only once the content is on the drive: the record that follows must not know more than the drive
// if somebody pulls the plug.
func writeSynced(file string, b []byte) error {
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func setAside(file, suffix string) error {
	name, _, err := freierName(filepath.Dir(file), filepath.Base(file)+suffix, nil)
	if err != nil {
		return err
	}
	return os.Rename(file, filepath.Join(filepath.Dir(file), name))
}

// logs copies the files beside the account folder, so that the copy can take the place of the backup.
func (r *copyRun) logs(ctx context.Context, dataDir, dir string) error {
	for _, file := range []func(string, string) string{IndexFileFor, SortmapFileFor, SortlogFileFor, SortundoneFileFor, RestoredFileFor, KnownFileFor,
		DeletedFileFor, VanishedFileFor, ExpiredFileFor} {
		var b []byte
		var err error
		if !r.u.touch(ctx, func() { b, err = os.ReadFile(file(dataDir, r.account)) }) {
			return nil
		}
		if err != nil {
			continue // not there yet
		}
		if err := r.grow(file(dir, r.account), b); err != nil {
			return errors.New(lang.T("Schreiben in die Kopie gescheitert: ") + systemText(err))
		}
	}
	for _, file := range []func(string, string) string{FoldersFileFor, stateFile} {
		var b []byte
		r.u.touch(ctx, func() { b, _ = os.ReadFile(file(dataDir, r.account)) })
		if !json.Valid(b) {
			continue
		}
		to := file(dir, r.account)
		if err := writeSynced(to+".mt-tmp", b); err != nil {
			return errors.New(lang.T("Schreiben in die Kopie gescheitert: ") + systemText(err))
		}
		if err := os.Rename(to+".mt-tmp", to); err != nil {
			return err
		}
	}
	return nil
}

// grow appends what the log in the backup has more than the one in the copy. If the backup's is not a continuation
// (built anew, or damaged), the one in the copy is set aside.
func (r *copyRun) grow(file string, b []byte) error {
	const compare = 64 << 10
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer func() { f.Close() }()
	n, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if n > 0 {
		end := make([]byte, min(n, compare))
		if _, err := f.ReadAt(end, n-int64(len(end))); err != nil {
			return err
		}
		if n > int64(len(b)) || !bytes.Equal(end, b[n-int64(len(end)):n]) {
			f.Close()
			if err := setAside(file, r.suffix); err != nil {
				return err
			}
			return writeSynced(file, b)
		}
	}
	if int64(len(b)) == n {
		return nil
	}
	if _, err := f.Write(b[n:]); err != nil {
		return err
	}
	return f.Sync()
}

// reportHeld puts a mail the copy did not take because it is damaged on the list of the check, without waiting for the
// next one.
func (u *Upkeep) reportHeld(ctx context.Context, account, root string, m MailState) {
	u.touch(ctx, func() {
		folder := SafeJoin(root, m.Path)
		kind, files := verify(folder, m)
		if kind == "" {
			return
		}
		u.heldMu.Lock()
		defer u.heldMu.Unlock()
		file := CheckFileFor(filepath.Dir(root), account)
		l := &findingList{file: file, c: readCheck(filepath.Dir(root), account)}
		l.set(m.Path, u.finding(account, folder, m, kind, files))
		writeJSON(file, l.c)
	})
}

// copyFolders says where in the second copy a mail of the backup lies ("": nowhere). root is the account folder there.
func copyFolders(target *States, root string) func(m MailState) string {
	byID := map[string][]MailState{}
	for _, t := range target.All() {
		if t.ID != "" {
			byID[t.ID] = append(byID[t.ID], t)
		}
	}
	return func(m MailState) string {
		t, ok := target.Get(m.Path)
		if !ok || t.ID != m.ID { // not moved in the copy yet
			l := byID[m.ID]
			i := slices.IndexFunc(l, func(t MailState) bool { return sameMail(t, m) })
			if i < 0 {
				return ""
			}
			t = l[i]
		}
		return SafeJoin(root, t.Path)
	}
}

// inCopy notes for each finding where the copy still has the files as recorded.
func (u *Upkeep) inCopy(ctx context.Context, account string, list []Finding, states *States) []Finding {
	out := append([]Finding{}, list...)
	c := u.copySettings()
	if len(out) == 0 || c.Dir == "" || ctx.Err() != nil {
		return out
	}
	for i := range out {
		out[i].Copy = ""
	}
	if _, err := readMark(c.Dir); err != nil {
		return out
	}
	target, err := LoadStates(StatesFileFor(c.Dir, account))
	if err != nil {
		return out
	}
	folderOf := copyFolders(target, filepath.Join(c.Dir, account))
	for i := range out {
		f := &out[i]
		m, ok := states.Get(f.Path)
		if !ok || ctx.Err() != nil {
			continue
		}
		folder := folderOf(m)
		intact := folder != ""
		for _, name := range f.Files {
			want, ok := m.file(name)
			is, err := sumState(folder, name)
			intact = intact && ok && err == nil && is.Size == want.Size && is.Sum == want.Sum
		}
		if !intact {
			continue
		}
		f.Copy = folder
		if e := firstEml(folder); f.Subject == "" && e != "" {
			f.From, f.Subject = fromSubject(e)
		}
	}
	return out
}

// relocate: the copy may have moved mails that are on the list of the check; notes where they are now. false: stopped.
func (u *Upkeep) relocate(ctx context.Context, dataDir, account string, states *States) bool {
	c := readCheck(dataDir, account)
	if len(c.Findings) == 0 {
		return ctx.Err() == nil
	}
	c.Findings = u.inCopy(ctx, account, c.Findings, states)
	return u.touch(ctx, func() { writeJSON(CheckFileFor(dataDir, account), c) })
}
