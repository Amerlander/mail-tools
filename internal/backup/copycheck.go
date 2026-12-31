package backup

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"mail-tools/internal/lang"
)

// Check of the second copy: do its files still look as its own records say? The weekly check (check.go) covers the
// backup folder only, and a file that goes bad on the drive of the copy would otherwise be noticed when it is needed.
//
// A mail that is missing or damaged there is copied again from the backup if the version here is intact; the damaged
// file is set aside, never deleted (copyRun.put). Reported is only what cannot be put right: above all mails that are
// only in the copy (cold.go, or gone from the backup).
//
// One round over the whole copy per period. The copy may be a slow network folder with hundreds of thousands of files,
// so a round is spread: a few minutes each time the upkeep runs (every ten minutes), then it goes on after the last mail
// it finished. State in <dataDir>/<account>_copycheck.json. If the copy is out of reach, nothing happens, and nothing is
// a finding: the round goes on, or begins, once it is back.

// How often the copy is checked (copy.json, checkEvery)
const (
	EveryWeek    = "week"
	EveryMonth   = "month" // the default
	EveryQuarter = "quarter"
)

const (
	copyCheckPortion = 3 * time.Minute // of a round, each time
	copyCheckWorkers = 2
	copyCheckBlock   = 100
)

func (c copyConfig) every() string {
	if c.CheckEvery == EveryWeek || c.CheckEvery == EveryQuarter {
		return c.CheckEvery
	}
	return EveryMonth
}

func afterPeriod(t time.Time, every string) time.Time {
	switch every {
	case EveryWeek:
		return t.AddDate(0, 0, 7)
	case EveryQuarter:
		return t.AddDate(0, 3, 0)
	}
	return t.AddDate(0, 1, 0)
}

type copyCheckFile struct {
	checkFile
	Dir      string   `json:"dir"`  // the copy this is about: folder
	Mark     string   `json:"mark"` // and copyMark.ID
	Repaired int      `json:"repaired,omitempty"`
	Begun    []string `json:"begun,omitempty"`  // mails whose repair has begun, but is not in Repaired yet
	Asked    bool     `json:"asked,omitempty"`  // by the owner: the round is not spread
	Looked   string   `json:"looked,omitempty"` // day and records of the backup for which the findings were last looked at
}

// CopyCheckFileFor: <dataDir>/<account>_copycheck.json
func CopyCheckFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_copycheck.json")
}

// readCopyCheck: what is known about this copy; about another one nothing.
func readCopyCheck(dataDir, name, dir, mark string) copyCheckFile {
	var f copyCheckFile
	b, err := os.ReadFile(CopyCheckFileFor(dataDir, name))
	if err != nil || json.Unmarshal(b, &f) != nil || f.Dir != dir || f.Mark != mark {
		return copyCheckFile{Dir: dir, Mark: mark}
	}
	return f
}

// next: when a new round is due; zero: at once. Counted from the beginning of the last one.
func (f copyCheckFile) next(every string) time.Time {
	t, ok := parseISO(f.StartedAt)
	if !ok || f.FinishedAt == "" {
		return time.Time{}
	}
	return afterPeriod(t, every)
}

func (f copyCheckFile) dueNow(every string, now time.Time) bool {
	return f.open() || !f.next(every).After(now)
}

func (f *copyCheckFile) begin(now time.Time) {
	// Later than the end of the last round, or the new one would not count as open: asked for within the same
	// millisecond, or after the clock was set back.
	if t, ok := parseISO(f.FinishedAt); ok && iso(now) <= f.FinishedAt {
		now = t.Add(time.Millisecond)
	}
	f.StartedAt, f.After, f.Repaired, f.More = iso(now), "", 0, 0
}

// CopyCheckStatus is what the interface shows of it, all accounts together.
type CopyCheckStatus struct {
	Every      string    `json:"every"`
	FinishedAt string    `json:"finishedAt,omitempty"` // the account checked longest ago; empty: one never was
	NextAt     string    `json:"nextAt,omitempty"`
	Due        bool      `json:"due"` // a round is under way or due; it goes on by itself once the copy is within reach
	Mails      int       `json:"mails"`
	Repaired   int       `json:"repaired"` // copied again from the backup in the last round
	Findings   []Finding `json:"findings"`
	More       int       `json:"more"`
}

// copyCheckStatus. listed: the findings of the backup folder; a mail that is damaged in both places is on that list only.
func (u *Upkeep) copyCheckStatus(dataDir string, names []string, c copyConfig, listed []Finding) CopyCheckStatus {
	st := CopyCheckStatus{Every: c.every(), Findings: []Finding{}}
	never, now := false, u.c.Now()
	var next time.Time
	n := 0
	for _, account := range names {
		a := c.Accounts[account]
		if a == nil || c.Dir == "" {
			continue
		}
		f := readCopyCheck(dataDir, account, c.Dir, a.Mark)
		n++
		st.Due = st.Due || f.dueNow(st.Every, now)
		st.Mails += f.Checked
		st.Repaired += f.Repaired
		st.More += f.More
		never = never || f.FinishedAt == ""
		if st.FinishedAt == "" || f.FinishedAt < st.FinishedAt {
			st.FinishedAt = f.FinishedAt
		}
		if t := f.next(st.Every); n == 1 || t.Before(next) {
			next = t
		}
		var deletedBefore string // by an earlier version
		cleared := map[string]bool{}
		if len(f.Findings) > 0 {
			deletedBefore = ReadState(dataDir, account).Str("deletedBefore")
			gone, _ := readGone(DeletedFileFor(dataDir, account)) // unreadable: it may still be there
			for key := range gone {
				cleared[ShortTag(key)] = gone.gone(key)
			}
		}
		for _, x := range f.Findings {
			if !x.Only && slices.ContainsFunc(listed, func(l Finding) bool { return l.Account == x.Account && pfadGleich(l.Path, x.Path) }) {
				continue
			}
			tag, _ := tagOf(path.Base(x.Path))
			x.Server = x.Only && slices.ContainsFunc(x.Files, isEml) && ymd(mailTime(MailState{Path: x.Path}, now)) >= deletedBefore && !cleared[tag]
			st.Findings = append(st.Findings, x)
		}
	}
	if never {
		st.FinishedAt = ""
	}
	if n > 0 && !st.Due {
		st.NextAt = iso(next)
	}
	return st
}

// SetCheckEvery chooses how often the copy is checked.
func (u *Upkeep) SetCheckEvery(every string) error {
	if every != EveryWeek && every != EveryMonth && every != EveryQuarter {
		return &StatusError{400, lang.T("Bitte wöchentlich, monatlich oder vierteljährlich wählen.")}
	}
	u.copyMu.Lock()
	u.loadCopyLocked()
	u.copy.CheckEvery = every
	err := writeJSON(u.c.CopyFile, u.copy)
	u.copyMu.Unlock()
	if err != nil {
		return err
	}
	u.restart() // perhaps it is due now
	return nil
}

// CheckCopy: the owner wants the whole copy checked now.
func (u *Upkeep) CheckCopy() error {
	if u.copySettings().Stopped {
		return &StatusError{409, lang.T("Die zweite Kopie ist angehalten. Bitte zuerst fortsetzen.")}
	}
	if _, err := u.copyWithinReach(); err != nil {
		return &StatusError{409, err.Error()}
	}
	u.mu.Lock()
	u.wantCopyCheck = true
	u.mu.Unlock()
	u.restart()
	return nil
}

// askCopyCheck notes in the files that the owner asked, so that it survives a restart of the program. Call inside touch.
func (u *Upkeep) askCopyCheck(dataDir string, names []string) {
	c := u.copySettings()
	for _, n := range names {
		if a := c.Accounts[n]; a != nil {
			f := readCopyCheck(dataDir, n, c.Dir, a.Mark)
			f.begin(u.c.Now())
			f.Asked = true
			writeJSON(CopyCheckFileFor(dataDir, n), f)
		}
	}
}

// checkCopies goes on with the check of the second copy wherever it is due. asked: only what the owner asked for.
func (u *Upkeep) checkCopies(ctx context.Context, dataDir string, names []string, asked bool) {
	c := u.copySettings()
	if c.Stopped {
		return
	}
	until := time.Now().Add(u.portion)
	for _, n := range names {
		a := c.Accounts[n]
		if c.Dir == "" || a == nil || ctx.Err() != nil {
			continue
		}
		f := readCopyCheck(dataDir, n, c.Dir, a.Mark)
		look := len(f.Findings) > 0 && f.Looked != u.lookedKey(dataDir, n)
		if asked && !f.Asked || !look && !f.dueNow(c.every(), u.c.Now()) {
			continue
		}
		r := &copyCheck{u: u, dataDir: dataDir, account: n, dir: c.Dir, mark: a.Mark, until: until, f: f}
		if !r.there() || !r.run(ctx, c.every()) {
			return
		}
	}
}

func (u *Upkeep) lookedKey(dataDir, account string) string {
	return ymd(u.c.Now()) + " " + stampOf(dataDir, account)
}

// copyCheck checks the copy of one account.
type copyCheck struct {
	u                *Upkeep
	dataDir, account string
	dir, mark        string
	root, source     string // account folder in the copy and in the backup
	until            time.Time
	target, states   *States // records of the copy and of the backup
	elsewhere        map[string][]MailState
	write            *copyRun
	list             *findingList // l.mu also guards f
	f                copyCheckFile
}

// there: the drive with this copy is within reach. What was read before it went away says nothing about the mails.
func (r *copyCheck) there() bool {
	m, err := readMark(r.dir)
	return err == nil && m.ID == r.mark
}

// save returns false if the run was stopped.
func (r *copyCheck) save(ctx context.Context) bool {
	return r.u.touch(ctx, func() {
		r.list.mu.Lock()
		defer r.list.mu.Unlock()
		r.f.checkFile = r.list.c
		writeJSON(r.list.file, r.f)
		r.list.at = time.Now()
	})
}

// run returns false if nothing more is to be done now: stopped, out of reach, or enough for this time.
func (r *copyCheck) run(ctx context.Context, every string) bool {
	u := r.u
	var err error
	if r.source, err = AccountRoot(r.dataDir, r.account); err != nil {
		return true
	}
	r.root = filepath.Join(r.dir, r.account)
	r.write = &copyRun{suffix: ".frueher-" + u.c.Now().Format("20060102-150405")}
	looked := ""
	if !u.touch(ctx, func() {
		looked = u.lookedKey(r.dataDir, r.account)
		r.states, err = LoadStates(StatesFileFor(r.dataDir, r.account))
	}) || err != nil {
		return false
	}
	if r.target, err = LoadStates(StatesFileFor(r.dir, r.account)); err != nil || !r.there() {
		return false
	}
	defer r.target.Close()
	r.elsewhere = map[string][]MailState{}
	for _, m := range r.states.All() {
		if m.ID != "" {
			r.elsewhere[m.ID] = append(r.elsewhere[m.ID], m)
		}
	}
	due := r.f.dueNow(every, u.c.Now())
	if due && !r.f.open() {
		r.f.begin(u.c.Now())
	}
	r.list = &findingList{file: CopyCheckFileFor(r.dataDir, r.account), c: r.f.checkFile}
	r.list.c.follow(r.target)

	begun := r.f.Begun // interrupted repairs: finished now, wherever the round is
	r.f.Begun = nil
	var again []MailState
	for _, p := range begun {
		if m, ok := r.target.Get(r.target.Now(p)); ok {
			r.f.Begun = append(r.f.Begun, m.Path)
			again = append(again, m)
		}
	}
	for _, m := range again {
		r.mail(ctx, m)
	}

	if r.f.Looked != looked || r.f.After == "" { // known findings first: the backup may have an intact version by now
		for _, f := range slices.Clone(r.list.c.Findings) {
			if m, ok := r.target.Get(f.Path); ok {
				r.mail(ctx, m)
			} else if m, ok := r.states.Get(f.Path); !ok || !m.cold {
				r.list.set(f.Path, nil)
			}
		}
		if ctx.Err() != nil || !r.there() {
			return false
		}
		r.f.Looked = looked
		r.save(ctx)
	}
	if !due {
		return ctx.Err() == nil
	}

	all := r.target.All()
	var rest []MailState
	for _, m := range all {
		if m.Path > r.f.After && m.At <= r.f.StartedAt { // a later one was written just now
			rest = append(rest, m)
		}
	}
	u.progress(stepCopyCheck, r.account, 0, len(rest))
	for i := 0; i < len(rest); i += copyCheckBlock {
		part := rest[i:min(i+copyCheckBlock, len(rest))]
		inParallel(ctx, copyCheckWorkers, part, func(m MailState) { r.mail(ctx, m) })
		if ctx.Err() != nil || !r.there() {
			return false
		}
		done := i + len(part)
		u.progress(stepCopyCheck, r.account, done, len(rest))
		enough := !r.f.Asked && done < len(rest) && time.Now().After(r.until)
		r.list.mu.Lock()
		r.list.c.After = part[len(part)-1].Path
		write := enough || time.Since(r.list.at) >= checkSaveTime
		r.list.mu.Unlock()
		if write {
			r.save(ctx)
		}
		if enough {
			return false
		}
	}
	c := &r.list.c
	c.FinishedAt, c.After, c.Checked = max(iso(u.c.Now()), c.StartedAt), "", len(all)
	r.f.Asked = false
	r.save(ctx)
	return ctx.Err() == nil
}

// mail checks one mail of the copy and puts it right if possible.
func (r *copyCheck) mail(ctx context.Context, m MailState) {
	folder := SafeJoin(r.root, m.Path)
	if folder == "" || ctx.Err() != nil {
		return
	}
	kind, _ := verify(folder, m)
	if kind != "" && r.there() { // again: the drive may have gone and come back in between
		var files []string
		if kind, files = verify(folder, m); kind != "" {
			r.bad(ctx, folder, m, kind, files)
			return
		}
	}
	if kind == "" && ctx.Err() == nil {
		counted := r.settle(m.Path, true) // put right just before an interruption
		r.list.set(m.Path, nil)
		if counted {
			r.save(ctx)
		}
	}
}

// noteRepair notes in the file that the repair of a mail begins, before the copy is changed. An interruption may come at
// any moment, and then nothing may be written any more (Upkeep.gate): without the note, a mail put right just before
// would be found intact afterwards and never be counted. Returns false if the run was stopped.
func (r *copyCheck) noteRepair(ctx context.Context, p string) bool {
	r.list.mu.Lock()
	known := slices.Contains(r.f.Begun, p)
	if !known {
		r.f.Begun = append(r.f.Begun, p)
	}
	r.list.mu.Unlock()
	return known || r.save(ctx)
}

// settle: the repair of a mail is over. Returns whether one had begun; done: it is right again and counts.
func (r *copyCheck) settle(p string, done bool) bool {
	r.list.mu.Lock()
	defer r.list.mu.Unlock()
	i := slices.Index(r.f.Begun, p)
	if i < 0 {
		return false
	}
	r.f.Begun = slices.Delete(r.f.Begun, i, i+1)
	if done {
		r.f.Repaired++
	}
	return true
}

func (r *copyCheck) bad(ctx context.Context, folder string, m MailState, kind string, files []string) {
	here, known := r.states.Get(m.Path)
	if known && !here.cold {
		if !sameFiles(here, m) { // the backup has a newer version, which is on its way there (copyAccount)
			r.settle(m.Path, false)
			r.list.set(m.Path, nil)
			return
		}
		done, err := r.repair(ctx, folder, m, files)
		switch {
		case ctx.Err() != nil || !r.there():
			return
		case done:
			r.settle(m.Path, true)
			r.list.set(m.Path, nil)
			r.save(ctx)
			return
		}
		f := r.u.finding(r.account, folder, m, kind, files)
		if err != nil {
			f.Error = lang.T("Schreiben in die Kopie gescheitert: ") + systemText(err)
		} else {
			r.u.reportHeld(ctx, r.account, r.source, here) // damaged here too: on the list of the backup at once
		}
		r.report(ctx, f)
		return
	}
	if !known { // gone from the backup. Not from everywhere, if it was saved again into another folder
		for _, o := range r.elsewhere[m.ID] {
			if _, ok := r.target.Get(o.Path); ok && sameMail(m, o) {
				r.target.Gone(m.Path)
				r.list.set(m.Path, nil)
				return
			}
		}
	}
	f := r.u.finding(r.account, folder, m, kind, files)
	f.Only = true
	r.report(ctx, f)
}

func (r *copyCheck) report(ctx context.Context, f *Finding) {
	if ctx.Err() != nil || !r.there() {
		return
	}
	r.settle(f.Path, false)
	if r.list.set(f.Path, f) {
		r.list.mu.Lock()
		r.list.c.More++
		r.list.mu.Unlock()
		return
	}
	r.save(ctx)
}

// repair copies the named files again from the backup. false without an error: they are not intact there either.
func (r *copyCheck) repair(ctx context.Context, folder string, m MailState, files []string) (bool, error) {
	source := SafeJoin(r.source, m.Path)
	intact := source != ""
	for _, name := range files {
		want, _ := m.file(name)
		var b []byte
		var is FileState
		var err error
		if !intact || !r.u.touch(ctx, func() { b, is, err = readState(source, name) }) {
			return false, nil
		}
		if err != nil || is.Size != want.Size || is.Sum != want.Sum {
			intact = false
			break
		}
		if !r.noteRepair(ctx, m.Path) {
			return false, nil
		}
		if err := r.write.put(filepath.Join(folder, filepath.FromSlash(name)), b, want, nil); err != nil {
			return false, err
		}
	}
	if !intact {
		return false, nil
	}
	if kind, _ := verify(folder, m); kind != "" {
		return false, lang.Error("Das Laufwerk hat die Datei nicht richtig gespeichert.")
	}
	return true, nil
}

// --- What the owner decides about a mail that is only in the copy

// CopyAccept lets go of what is lost of a mail that is only in the second copy. If the mail itself (.eml) is intact, it
// stays, without its other damaged files. Otherwise it is no longer expected anywhere: a backup that finds it on the mail
// server saves it again. The files in the copy stay where they are.
type CopyAccept struct {
	u                           *Upkeep
	dataDir, account, dir, mark string
	m                           MailState // as it is recorded from now on
	fine, gone                  bool
}

// PrepareCopyAccept only reads the copy; it may take a while on a slow drive.
func (u *Upkeep) PrepareCopyAccept(account, p string) (*CopyAccept, error) {
	dd, err := u.c.DataDir()
	if err != nil {
		return nil, err
	}
	if _, err := AccountRoot(dd.Path, account); err != nil {
		return nil, &StatusError{400, err.Error()}
	}
	c := u.copySettings()
	x := &CopyAccept{u: u, dataDir: dd.Path, account: account, dir: c.Dir}
	if a := c.Accounts[account]; a != nil {
		x.mark = a.Mark
	}
	list := readCopyCheck(dd.Path, account, x.dir, x.mark).Findings
	if !slices.ContainsFunc(list, func(f Finding) bool { return f.Path == p && f.Only }) {
		return nil, &StatusError{400, notListed}
	}
	if _, err := u.copyWithinReach(); err != nil {
		return nil, &StatusError{409, err.Error() + lang.T(" Es wurde nichts geändert.")}
	}
	target, err := LoadStates(StatesFileFor(x.dir, account))
	if err != nil {
		return nil, &StatusError{409, lang.T("Die zweite Kopie lässt sich nicht lesen: ") + systemText(err)}
	}
	m, ok := target.Get(p)
	if !ok {
		x.m, x.gone = MailState{Path: p}, true
		return x, nil
	}
	folder := SafeJoin(filepath.Join(x.dir, account), p)
	if folder == "" {
		return nil, &StatusError{400, notListed}
	}
	kind, bad := verify(folder, m)
	x.m, x.fine, x.gone = m, kind == "", slices.ContainsFunc(bad, isEml)
	x.m.Files = slices.DeleteFunc(slices.Clone(m.Files), func(f FileState) bool { return slices.Contains(bad, f.Name) })
	return x, nil
}

// Apply writes the records, in the copy first. It answers within seconds, also if the drive of the copy hangs.
func (x *CopyAccept) Apply() error {
	x.u.Pause()
	defer x.u.Resume()
	record := func(l *StateLog, cold *bool) error {
		defer l.Close()
		z := stateLine{MailState: x.m, Cold: cold}
		if x.gone {
			z = stateLine{MailState: MailState{Path: x.m.Path}, Gone: true}
		}
		if err := l.write(z); err != nil {
			return err
		}
		return l.sync()
	}
	if !x.fine {
		done := make(chan error, 1)
		go func() {
			if m, err := readMark(x.dir); err != nil || m.ID != x.mark {
				done <- lang.Errorf("Der Ordner %s ist nicht erreichbar.", x.dir)
				return
			}
			done <- record(&StateLog{File: StatesFileFor(x.dir, x.account)}, nil)
		}()
		select {
		case err := <-done:
			if err != nil {
				return &StatusError{409, lang.T("Es wurde nichts geändert: ") + systemText(err)}
			}
		case <-time.After(reachWait):
			return &StatusError{409, lang.T("Der Ordner %s antwortet nicht. Bitte später noch einmal versuchen.", x.dir)}
		}
		if err := x.local(record); err != nil {
			return err
		}
	}
	f := readCopyCheck(x.dataDir, x.account, x.dir, x.mark)
	f.Findings = slices.DeleteFunc(f.Findings, func(f Finding) bool { return f.Path == x.m.Path })
	return writeJSON(CopyCheckFileFor(x.dataDir, x.account), f)
}

// local brings the records of the backup in line, if the mail is in them: it is only in the copy (cold.go).
func (x *CopyAccept) local(record func(*StateLog, *bool) error) error {
	u, k, cold := x.u, pfadSchluessel(x.m.Path), true
	u.coldMu.Lock()
	defer u.coldMu.Unlock()
	set, err := u.coldSetLocked(x.dataDir, x.account)
	if err != nil {
		return err
	}
	if _, ok := set[k]; !ok {
		return nil
	}
	if err := record(&StateLog{File: StatesFileFor(x.dataDir, x.account)}, &cold); err != nil {
		return err
	}
	if x.gone {
		delete(set, k)
	} else {
		m := x.m
		m.cold = true
		set[k] = m
	}
	return nil
}
