package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"mail-tools/internal/lang"
)

// Hot and cold: the owner may keep only the mails of the last months in the backup folder (hot). Older ones are then
// only in the second copy (cold), which has everything that the owner did not have deleted for good (expire.go).
//
// A mail leaves the backup folder only after its files were read from the second copy, just then, and matched their
// recorded checksums, and only if nothing but these files is in its folder here. So nothing goes while the copy is out of
// reach, however long that lasts, and nothing the copy does not have. With a longer period, or none, the mails come back.
//
// {path, cold, at} in <account>_files.jsonl says which mails are only in the copy. They keep their path there: re-sorting
// leaves them alone. Everything else that needs such a mail asks ColdFile.

// KeepMonthsMax: the longest period that can be chosen.
const KeepMonthsMax = 120

// placeDir (in the backup folder) holds a mail for the moment in which it leaves or comes back, so that nobody ever sees
// half of it. No account can have this name.
const placeDir = ".mt-umzug"

// loadCold reads which mails of an account are only in the second copy, by pfadSchluessel(path).
func loadCold(dataDir, account string) (map[string]MailState, error) {
	out := map[string]MailState{}
	file := StatesFileFor(dataDir, account)
	b, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return out, err
	}
	if !bytes.Contains(b, []byte(`"cold":true`)) {
		return out, nil
	}
	s := parseStates(file, b)
	for k, m := range s.m {
		if m.cold {
			out[k] = m
		}
	}
	return out, nil
}

// coldSet: the same, read once. Only place and CopyAccept change it afterwards. Call under u.coldMu.
func (u *Upkeep) coldSetLocked(dataDir, account string) (map[string]MailState, error) {
	k := filepath.Join(dataDir, account)
	if m, ok := u.cold[k]; ok {
		return m, nil
	}
	m, err := loadCold(dataDir, account)
	if err != nil {
		return nil, err
	}
	if u.cold == nil {
		u.cold = map[string]map[string]MailState{}
	}
	u.cold[k] = m
	return m, nil
}

// coldMails: the mails of an account that are only in the second copy, in no particular order.
func (u *Upkeep) coldMails(dataDir, account string) ([]MailState, error) {
	u.coldMu.Lock()
	defer u.coldMu.Unlock()
	set, err := u.coldSetLocked(dataDir, account)
	if err != nil {
		return nil, err
	}
	out := make([]MailState, 0, len(set))
	for _, m := range set {
		out = append(out, m)
	}
	return out, nil
}

// setCold records that a mail is only in the second copy, or no longer. The line is on the drive before this returns.
func (u *Upkeep) setCold(dataDir, account string, states *States, m MailState, cold bool) error {
	u.coldMu.Lock()
	defer u.coldMu.Unlock()
	set, err := u.coldSetLocked(dataDir, account)
	if err != nil {
		return err
	}
	if err := states.setCold(m.Path, cold); err != nil {
		return err
	}
	if m.cold = cold; cold {
		set[pfadSchluessel(m.Path)] = m
	} else {
		delete(set, pfadSchluessel(m.Path))
	}
	return nil
}

// ColdMails names every mail that is only in the second copy: its .eml relative to the account folder, with size and
// modification time as recorded. Reads nothing in the copy.
func (u *Upkeep) ColdMails(account string, fn func(eml string, size, mtime int64)) error {
	if u == nil {
		return nil
	}
	dd, err := u.c.DataDir()
	if err != nil {
		return err
	}
	list, err := u.coldMails(dd.Path, account)
	for _, m := range list {
		if f, ok := m.file(m.eml()); ok {
			fn(m.Path+"/"+f.Name, f.Size, f.Mod)
		}
	}
	return err
}

// ColdFile: where the .eml of a mail lies that is only in the second copy. cold false: it is none of those. An error (with
// cold true) says why it cannot be read now. Answers within seconds, also if a network drive hangs.
func (u *Upkeep) ColdFile(account, eml string) (file string, cold bool, err error) {
	if u == nil {
		return "", false, nil
	}
	dd, err := u.c.DataDir()
	if err != nil {
		return "", false, err
	}
	u.coldMu.Lock()
	set, err := u.coldSetLocked(dd.Path, account)
	_, cold = set[pfadSchluessel(path.Dir(eml))]
	u.coldMu.Unlock()
	if err != nil || !cold {
		return "", false, err
	}
	dir, err := u.copyWithinReach()
	if err != nil {
		return "", true, &StatusError{409, lang.T("Diese Mail liegt nur in der zweiten Kopie, und die ist gerade nicht da: ") + err.Error()}
	}
	return SafeJoin(filepath.Join(dir, account), eml), true, nil
}

// coldReader reads such mails for one run of the backup (Index.ReadCold). Once out of reach, the copy is not asked again.
func (u *Upkeep) coldReader(account string) func(eml string) ([]byte, error) {
	var away error
	return func(eml string) ([]byte, error) {
		if away != nil {
			return nil, away
		}
		file, cold, err := u.ColdFile(account, eml)
		if err != nil {
			away = err
			return nil, err
		}
		if !cold || file == "" {
			return nil, os.ErrNotExist
		}
		return os.ReadFile(file)
	}
}

// CopyError: why the second copy cannot be read now (nil: it can).
func (u *Upkeep) CopyError() error {
	if u == nil {
		return lang.Error("Es ist keine zweite Kopie eingerichtet.")
	}
	_, err := u.copyWithinReach()
	return err
}

// coldIntact: the mail itself is in the second copy now, as recorded.
func (u *Upkeep) coldIntact(account string, m MailState) bool {
	if u == nil {
		return false
	}
	dir, err := u.copyWithinReach()
	want, ok := m.file(m.eml())
	folder := SafeJoin(filepath.Join(dir, account), m.Path)
	if err != nil || !ok || folder == "" {
		return false
	}
	is, err := sumState(folder, want.Name)
	return err == nil && is.Size == want.Size && is.Sum == want.Sum
}

const (
	reachWait = 3 * time.Second // longer than that nobody waits for a network drive
	reachFor  = 5 * time.Second // an answer counts this long
)

type reachTry struct {
	dir  string
	done chan struct{}
	at   time.Time
	err  error
}

// copyWithinReach returns the folder of the second copy if it is there. For answers to the interface: a run of its own
// may wait for a hanging drive, the owner should not.
func (u *Upkeep) copyWithinReach() (string, error) {
	dir := u.copySettings().Dir
	if dir == "" {
		return "", lang.Error("Es ist keine zweite Kopie eingerichtet.")
	}
	u.reachMu.Lock()
	r := u.reach
	old := false
	if r != nil {
		select {
		case <-r.done:
			old = time.Since(r.at) > reachFor
		default:
		}
	}
	if r == nil || old || r.dir != dir {
		r = &reachTry{dir: dir, done: make(chan struct{})}
		u.reach = r
		go func() {
			_, r.err = readMark(dir)
			r.at = time.Now()
			close(r.done)
		}()
	}
	u.reachMu.Unlock()
	select {
	case <-r.done:
		return dir, r.err
	case <-time.After(reachWait):
		return dir, lang.Errorf("Der Ordner %s antwortet nicht.", dir)
	}
}

// --- The period

// mailTime: the date of a mail, from the name of its folder. Without one, or with one that lies ahead, the time it was
// recorded.
func mailTime(m MailState, now time.Time) time.Time {
	if b := path.Base(m.Path); len(b) > 10 && b[10] == '_' {
		if t, err := time.ParseInLocation("2006-01-02", b[:10], time.Local); err == nil && t.Before(now.AddDate(0, 0, 2)) {
			return t
		}
	}
	if t, ok := parseISO(m.since()); ok {
		return t
	}
	return now
}

// keepsHot: does the mail belong in the backup folder? months 0: all do.
func keepsHot(m MailState, months int, now time.Time) bool {
	return months == 0 || !mailTime(m, now).Before(now.AddDate(0, -months, 0))
}

// SetKeep chooses how many months the backup folder keeps; 0: everything.
func (u *Upkeep) SetKeep(months int) error {
	if months < 0 || months > KeepMonthsMax {
		return &StatusError{400, lang.T("Bitte einen Zeitraum bis %d Monate wählen.", KeepMonthsMax)}
	}
	u.copyMu.Lock()
	u.loadCopyLocked()
	if u.copy.Dir == "" && months > 0 {
		u.copyMu.Unlock()
		return &StatusError{400, lang.T("Dafür braucht es zuerst eine zweite Kopie.")}
	}
	u.copy.KeepMonths = months
	if last := u.copy.LastMonths; last > 0 && (months == 0 || last < months) { // the copy keeps at least as long as this computer
		u.copy.LastMonths = longEnough(months)
	}
	err := writeJSON(u.c.CopyFile, u.copy)
	u.copyMu.Unlock()
	if err != nil {
		return err
	}
	u.restart()
	return nil
}

// KeepPlan is what a period would mean, for the question before it is chosen.
type KeepPlan struct {
	Hot       int   `json:"hot"`   // mails that stay in the backup folder, or come back to it
	Leave     int   `json:"leave"` // that leave it, once the second copy provably has them
	LeaveSize int64 `json:"leaveBytes"`
}

// PlanKeep only reads the records.
func (u *Upkeep) PlanKeep(months int) (KeepPlan, error) {
	var p KeepPlan
	if months < 0 || months > KeepMonthsMax {
		return p, &StatusError{400, lang.T("Bitte einen Zeitraum bis %d Monate wählen.", KeepMonthsMax)}
	}
	dd, err := u.c.DataDir()
	if err != nil {
		return p, err
	}
	names, err := backupAccountNames(dd.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	now := u.c.Now()
	for _, n := range names {
		states, err := LoadStates(StatesFileFor(dd.Path, n))
		if err != nil {
			return p, err
		}
		for _, m := range states.All() {
			if keepsHot(m, months, now) {
				p.Hot++
			} else if !m.cold {
				p.Leave++
				for _, f := range m.Files {
					p.LeaveSize += f.Size
				}
			}
		}
	}
	return p, nil
}

// allCold: every mail that is only in the second copy, by account.
func (u *Upkeep) allCold(dataDir string) (map[string][]MailState, int, error) {
	names, err := backupAccountNames(dataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	out, n := map[string][]MailState{}, 0
	for _, a := range names {
		l, err := u.coldMails(dataDir, a)
		if err != nil {
			return nil, 0, err
		}
		if len(l) > 0 {
			out[a] = l
			n += len(l)
		}
	}
	return out, n, nil
}

// missingIn counts the mails that are not in the copy under dir, by its records and by the size of the mail itself.
func missingIn(dir string, cold map[string][]MailState) int {
	missing := 0
	for account, list := range cold {
		target, err := LoadStates(StatesFileFor(dir, account))
		if err != nil {
			missing += len(list)
			continue
		}
		var mu sync.Mutex
		inParallel(context.Background(), 8, list, func(m MailState) {
			t, ok := target.Get(m.Path)
			ok = ok && sameFiles(m, t)
			if want, has := m.file(m.eml()); ok && has {
				fi, err := os.Stat(SafeJoin(filepath.Join(dir, account), m.Path+"/"+want.Name))
				ok = err == nil && fi.Size() == want.Size
			}
			if !ok {
				mu.Lock()
				missing++
				mu.Unlock()
			}
		})
	}
	return missing
}

// coldStatus adds to the status of the copy what is only there.
func (u *Upkeep) coldStatus(st *CopyStatus, dataDir string, names []string) error {
	now := u.c.Now()
	for _, n := range names {
		list, err := u.coldMails(dataDir, n)
		if err != nil {
			return err
		}
		for _, m := range list {
			st.Cold++
			for _, f := range m.Files {
				st.ColdBytes += f.Size
			}
			if keepsHot(m, st.KeepMonths, now) {
				st.Back++
			}
		}
	}
	return nil
}

// --- Moving mails between the two

// placing brings the backup folder of one account in line with the period.
type placing struct {
	u              *Upkeep
	dataDir        string
	account, dir   string // dir: the second copy
	months         int
	root, coldRoot string // account folder in the backup and in the copy
	states, target *States

	mu      sync.Mutex
	n       int
	emptied []string // folders that may be empty now
	stuck   int      // not to be brought back: no longer intact in the copy
	again   bool     // the copy has to be made anew for some
	stopped bool     // the owner chose something else
}

// place moves mails out of the backup folder, or back into it, wherever the period says so. Not more than once a day
// for an account in which nothing changed.
func (u *Upkeep) place(ctx context.Context, dataDir string, names []string) {
	c := u.copySettings()
	if c.Dir == "" || c.Stopped || ctx.Err() != nil {
		return
	}
	u.touch(ctx, func() { os.RemoveAll(filepath.Join(dataDir, placeDir)) }) // from a run that was cut off
	all := u.placeTotal(ctx, dataDir, names, c)
	for _, n := range names {
		cold, err := u.coldMails(dataDir, n)
		if err != nil || ctx.Err() != nil {
			return
		}
		a := c.Accounts[n]
		if a == nil || c.KeepMonths == 0 && len(cold) == 0 || a.Placed == u.placedKey(dataDir, n, c.KeepMonths) {
			continue
		}
		mark, err := readMark(c.Dir)
		if err != nil || a.Mark != mark.ID { // out of reach: everything stays where it is
			return
		}
		if err := u.placeAccount(ctx, dataDir, n, c, all); err != nil {
			if _, e := readMark(c.Dir); e != nil { // the drive went away
				err = e
			}
			if ctx.Err() == nil {
				u.updateCopy(c.Dir, func(c *copyConfig) { c.Error = err.Error() })
			}
			return
		}
	}
	u.touch(ctx, func() { os.RemoveAll(filepath.Join(dataDir, placeDir)) })
}

func (u *Upkeep) placedKey(dataDir, account string, months int) string {
	return fmt.Sprintf("%s %d %s", ymd(u.c.Now()), months, stampOf(dataDir, account))
}

// placeTotal: how many mails of all accounts are to leave or come back, by step.
func (u *Upkeep) placeTotal(ctx context.Context, dataDir string, names []string, c copyConfig) map[string]*UpkeepProgress {
	away, back, now := &UpkeepProgress{Step: stepAway}, &UpkeepProgress{Step: stepBack}, u.c.Now()
	for _, n := range names {
		if cold, err := u.coldMails(dataDir, n); err == nil {
			for _, m := range cold {
				if keepsHot(m, c.KeepMonths, now) {
					back.Total++
				}
			}
		}
		if a := c.Accounts[n]; c.KeepMonths > 0 && a != nil && a.Placed != u.placedKey(dataDir, n, c.KeepMonths) {
			u.touch(ctx, func() {
				if a, err := u.agesOf(dataDir, n); err == nil {
					away.Total += a.older[c.KeepMonths].Here
				}
			})
		}
	}
	return map[string]*UpkeepProgress{stepAway: away, stepBack: back}
}

func (u *Upkeep) placeAccount(ctx context.Context, dataDir, account string, c copyConfig, all map[string]*UpkeepProgress) error {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return err
	}
	p := &placing{u: u, dataDir: dataDir, account: account, dir: c.Dir, months: c.KeepMonths, root: root, coldRoot: filepath.Join(c.Dir, account)}
	before := ""
	if !u.touch(ctx, func() {
		before = stampOf(dataDir, account)
		p.states, err = LoadStates(StatesFileFor(dataDir, account))
	}) || err != nil {
		return err
	}
	defer p.states.Close()
	if p.target, err = LoadStates(StatesFileFor(c.Dir, account)); err != nil {
		return err
	}
	defer p.target.Close()

	var out, back []MailState
	now := u.c.Now()
	for _, m := range p.states.All() {
		switch hot := keepsHot(m, c.KeepMonths, now); {
		case hot && m.cold:
			back = append(back, m)
		case !hot && (!m.cold || exists(SafeJoin(root, m.Path))): // the latter: cut off before the folder was gone
			out = append(out, m)
		}
	}
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	var failed error
	run := func(step string, workers int, list []MailState, fn func(context.Context, MailState) error) {
		if len(list) == 0 || failed != nil {
			return
		}
		sofar := all[step]
		sofar.Account, sofar.Total = account, max(sofar.Total, sofar.Done+len(list))
		u.say(*sofar)
		var mu sync.Mutex
		inParallel(inner, workers, list, func(m MailState) {
			if inner.Err() != nil {
				return
			}
			u.slow(inner)
			err := fn(inner, m)
			mu.Lock()
			defer mu.Unlock()
			sofar.Done++
			u.say(*sofar)
			if err != nil && failed == nil && ctx.Err() == nil {
				failed = err
				cancel()
			}
		})
	}
	run(stepBack, 2, back, p.back)
	run(stepAway, 3, out, p.away)
	u.touch(ctx, func() {
		leereOrdnerEntfernen(root, p.emptied, nil)
		if failed != nil || p.stopped {
			return
		}
		after, key := stampOf(dataDir, account), u.placedKey(dataDir, account, c.KeepMonths)
		u.updateCopy(c.Dir, func(c *copyConfig) {
			a := c.Accounts[account]
			if a == nil {
				return
			}
			a.Placed, a.Stuck = key, p.stuck
			if p.again {
				a.Stamp, a.Placed = "", ""
			} else if a.Stamp == before { // the lines written here change nothing for the copy
				a.Stamp = after
			}
		})
	})
	return failed
}

// asChosen: still the folder and the period this run began with? Call inside touch.
func (p *placing) asChosen() bool {
	c := p.u.copySettings()
	ok := c.Dir == p.dir && c.KeepMonths == p.months
	if !ok {
		p.mu.Lock()
		p.stopped = true
		p.mu.Unlock()
	}
	return ok
}

func (p *placing) tmp() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return filepath.Join(p.dataDir, placeDir, strconv.Itoa(p.n))
}

// away takes a mail out of the backup folder if the second copy provably has it. Otherwise it stays; an error only if the
// copy went out of reach.
func (p *placing) away(ctx context.Context, m MailState) error {
	folder, local := SafeJoin(p.coldRoot, m.Path), SafeJoin(p.root, m.Path)
	if t, ok := p.target.Get(m.Path); !ok || !sameFiles(m, t) || m.eml() == "" || folder == "" || local == "" {
		return nil // not there yet
	}
	for _, want := range m.Files {
		if ctx.Err() != nil {
			return nil
		}
		if is, err := sumState(folder, want.Name); err == nil && is.Size == want.Size && is.Sum == want.Sum {
			continue
		}
		if _, err := readMark(p.dir); err != nil {
			return err
		}
		// The copy is damaged, this one is not needed there any more: the next run copies the mail again (copyRun.put)
		p.target.Gone(m.Path)
		p.mu.Lock()
		p.again = true
		p.mu.Unlock()
		if m.cold {
			p.u.touch(ctx, func() { p.u.setCold(p.dataDir, p.account, p.states, m, false) })
		}
		return nil
	}
	p.u.touch(ctx, func() {
		if !p.asChosen() {
			return
		}
		is, err := mailStateOf(local, m.Path, m.ID)
		if err != nil || !sameFiles(m, is) || len(is.Files) != len(m.Files) { // changed, or something of the owner's in it
			if kind, _, own := verifyText(local, m); err == nil && kind == "" && own != nil { // the copy gets their text first
				p.states.Saved(m.ownedText(*own))
				p.mu.Lock()
				p.again = true
				p.mu.Unlock()
			}
			return
		}
		tmp := p.tmp()
		if os.MkdirAll(filepath.Dir(tmp), 0o755) != nil || p.u.setCold(p.dataDir, p.account, p.states, m, true) != nil {
			return
		}
		if os.Rename(local, tmp) != nil { // open in another program: tomorrow
			p.u.setCold(p.dataDir, p.account, p.states, m, false)
			return
		}
		os.RemoveAll(tmp)
		p.mu.Lock()
		p.emptied = append(p.emptied, filepath.Dir(local))
		p.mu.Unlock()
	})
	return nil
}

// back brings a mail into the backup folder again. Its version in the second copy stays.
func (p *placing) back(ctx context.Context, m MailState) error {
	folder, local := SafeJoin(p.coldRoot, m.Path), SafeJoin(p.root, m.Path)
	files := map[string][]byte{}
	var own *FileState
	stuck := folder == "" || local == ""
	for _, want := range m.Files {
		if ctx.Err() != nil || stuck {
			break
		}
		b, is, err := readState(folder, want.Name)
		switch {
		case err == nil && is.Size == want.Size && is.Sum == want.Sum:
		case err == nil && isText(want.Name) && ownText(want, is, b): // the owner wrote into it there
			own = &is
		default:
			if _, err := readMark(p.dir); err != nil {
				return err
			}
			stuck = true
		}
		files[want.Name] = b
	}
	if own != nil {
		m = m.ownedText(*own)
	}
	var failed error
	p.u.touch(ctx, func() {
		if !p.asChosen() {
			return
		}
		if local != "" && exists(local) { // came back before, only the line is missing
			kind, _ := verify(local, m)
			stuck = kind != ""
		} else if !stuck {
			failed = p.write(local, m, files)
		}
		if failed == nil && !stuck {
			failed = p.u.setCold(p.dataDir, p.account, p.states, m, false)
			if failed == nil && own != nil {
				failed = p.states.Saved(m)
				p.mu.Lock()
				p.again = true // for the records of the copy
				p.mu.Unlock()
			}
		}
		if stuck {
			p.mu.Lock()
			p.stuck++
			p.mu.Unlock()
		}
	})
	if failed != nil {
		return errors.New(lang.T("Zurückholen auf diesen Rechner gescheitert: ") + systemText(failed))
	}
	return nil
}

// write puts a mail folder in its place, complete or not at all.
func (p *placing) write(folder string, m MailState, files map[string][]byte) error {
	tmp := p.tmp()
	err := os.MkdirAll(filepath.Join(tmp, "assets"), 0o755) // every mail folder has it (save.go)
	for _, f := range m.Files {
		file := SafeJoin(tmp, f.Name)
		if err == nil && file == "" {
			err = lang.Error("ungültiger Dateiname")
		}
		if err == nil {
			err = os.MkdirAll(filepath.Dir(file), 0o755)
		}
		if err == nil {
			err = writeSynced(file, files[f.Name])
			setMod(file, f.Mod)
		}
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(folder), 0o755)
	}
	if err == nil {
		err = os.Rename(tmp, folder)
	}
	if err != nil {
		os.RemoveAll(tmp)
	}
	return err
}
