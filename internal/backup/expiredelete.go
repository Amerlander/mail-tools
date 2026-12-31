package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/lang"
)

// Deleting what the owner confirmed (expire.go): the one place where the backup deletes mails. It is the first thing a run does, and it goes the same way again
// each time until it is done, whatever broke off in between: by the records of the files and <account>_expired.jsonl it sees what is left to do.
//
// Of every mail: is it still the one on the list, not on the server again, and is nothing but its own files in its folders? If not it stays, and the next
// question decides. Then
//
//  1. its line goes into <account>_expired.jsonl, on the drive before anything else happens;
//  2. its folder here goes, in one step (as in cold.go), with its record;
//  3. its folder in the second copy goes the same way.
//
// So where the line is and the record here is gone, only the third is left. With a second copy nothing begins while it is out of reach. If it goes away midway,
// the rest waits until it is back. If the owner chooses another period or folder meanwhile, only the mails that are gone here already are finished.

const (
	expireBatch  = 50
	expireGiveUp = 7 * 24 * time.Hour // then a mail that the drive of the copy does not let go stays there, and nobody asks for it again
)

// OnDeleted: called in a goroutine of its own once mails are gone, so that the search forgets them.
func (u *Upkeep) OnDeleted(fn func()) { u.deleted = fn }

type deletion struct {
	u       *Upkeep
	ctx     context.Context
	dataDir string
	run     *ExpiryRun
	reached bool // the copy is there
	stopped bool // the settings are others now
	n       int  // of temporary folders
	out     ExpiryResult
	changed bool
}

// deleteExpired does what is left of it.
func (u *Upkeep) deleteExpired(ctx context.Context, dataDir string) {
	s, err := u.changeExpiry(nil)
	if err != nil || s.Deleting == nil || ctx.Err() != nil {
		return
	}
	d := &deletion{u: u, ctx: ctx, dataDir: dataDir, run: s.Deleting, out: ExpiryResult{ID: s.Deleting.ID, Months: s.Deleting.Months}}
	finished, err := d.all()
	if d.changed && u.deleted != nil {
		go u.deleted()
	}
	if ctx.Err() != nil {
		return // goes on after the pause
	}
	why := ""
	if err != nil {
		why = systemText(err)
	}
	u.changeExpiry(func(s *expiryState) {
		if s.Deleting == nil || s.Deleting.ID != d.run.ID {
			return
		}
		if !finished {
			r := *s.Deleting
			r.Error = why
			s.Deleting = &r
			return
		}
		d.out.At, d.out.Error = iso(u.c.Now()), why
		s.Last, s.Deleting = &d.out, nil
	})
	u.dropLists()
}

func (d *deletion) asChosen() bool {
	c := d.u.copySettings()
	return c.LastMonths == d.run.Months && c.Dir == d.run.Dir
}

// all: false if something is left for the next run, with the reason if there is one.
func (d *deletion) all() (bool, error) {
	d.stopped = !d.asChosen()
	list, err := d.u.readExpired(d.run.ID)
	if err != nil {
		return true, errors.New(lang.T("Die Liste der Mails ist nicht mehr lesbar, deshalb wurde nichts weiter gelöscht: ") + systemText(err))
	}
	var mark copyMark
	if d.run.Dir != "" {
		if mark, err = readMark(d.run.Dir); err != nil && !d.stopped {
			return false, err
		}
		d.reached = err == nil
		if d.reached {
			os.RemoveAll(filepath.Join(d.run.Dir, placeDir)) // from a run that was cut off
		}
	}
	if !d.u.touch(d.ctx, func() { os.RemoveAll(filepath.Join(d.dataDir, placeDir)) }) {
		return false, nil
	}
	total, done := d.run.N, 0
	for _, a := range d.run.Accounts {
		if d.run.Dir != "" && !d.stopped {
			if c := d.u.copySettings().Accounts[a.Account]; c == nil || c.Mark != mark.ID {
				return false, lang.Error("Die zweite Kopie ist noch nicht auf dem Stand des Backups.") // the copying comes after this, in the same run
			}
		}
		x := &accountDeletion{deletion: d, account: a.Account}
		mine := slices.DeleteFunc(slices.Clone(list), func(m ExpiredMail) bool { return m.Account != a.Account })
		if ok, err := x.all(mine, func(n int) {
			done += n
			d.u.progress(stepDelete, a.Account, done, total)
		}); !ok {
			return false, err
		}
	}
	if d.out.Left > 0 {
		if at, ok := parseISO(d.run.StartedAt); ok && d.u.c.Now().Before(at.Add(expireGiveUp)) {
			return false, lang.Error("Einige Mails ließen sich in der zweiten Kopie noch nicht löschen. Mail-Tools versucht es weiter.")
		}
	}
	return true, nil
}

func (d *deletion) tmp(root string) string {
	d.n++
	return filepath.Join(root, placeDir, "x"+strconv.Itoa(d.n))
}

// accountDeletion: that of one mailbox.
type accountDeletion struct {
	*deletion
	account        string
	root, copyRoot string
	states, target *States
	on             *presence // nil: nobody knows what is there, so nothing begins
	noted          map[string]bool
	byID           map[string][]MailState // of the copy
	gone           map[string]bool        // pfadSchluessel of the paths that went, for the findings
	dirs, copyDirs []string               // that may be empty now
}

// going: a mail of the list on its way.
type going struct {
	ExpiredMail
	at    string    // its folder now
	m     MailState // as recorded here
	begun bool      // its folder here is gone, or its record too
}

func noteKey(key, p string) string { return key + "\x00" + pfadSchluessel(p) }

// readNoted: the mails on their way or gone, by noteKey. A line with back but no path takes back all of the key: it is on the server again.
func readNoted(file string) (map[string]bool, error) {
	out := map[string]bool{}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	paths := map[string][]string{}
	for line := range bytes.Lines(b) {
		var z goneLine
		if json.Unmarshal(line, &z) != nil || z.Key == "" {
			continue
		}
		switch {
		case !z.Back:
			paths[z.Key] = append(paths[z.Key], z.Path)
			out[noteKey(z.Key, z.Path)] = true
		case z.Path != "":
			delete(out, noteKey(z.Key, z.Path))
		default:
			for _, p := range paths[z.Key] {
				delete(out, noteKey(z.Key, p))
			}
		}
	}
	return out, nil
}

func (x *accountDeletion) all(list []ExpiredMail, tick func(int)) (bool, error) {
	k, err := x.u.accounts()
	if err != nil {
		return false, err
	}
	if x.root, err = AccountRoot(x.dataDir, x.account); err != nil {
		return false, err
	}
	x.gone = map[string]bool{}
	if !x.u.touch(x.ctx, func() {
		if x.states, err = LoadStates(StatesFileFor(x.dataDir, x.account)); err != nil {
			return
		}
		if x.noted, err = readNoted(ExpiredFileFor(x.dataDir, x.account)); err != nil {
			return
		}
		if a, ok := k[x.account]; ok {
			x.on, err = readPresence(x.dataDir, a, x.u.c.Now())
		}
	}) || err != nil {
		return false, err
	}
	defer x.states.Close()
	if x.reached {
		x.copyRoot = filepath.Join(x.run.Dir, x.account)
		if x.target, err = LoadStates(StatesFileFor(x.run.Dir, x.account)); err != nil {
			return false, err
		}
		defer x.target.Close()
		x.byID = map[string][]MailState{}
		for _, t := range x.target.All() {
			x.byID[t.ID] = append(x.byID[t.ID], t)
		}
	}
	defer x.tidy()
	for part := range slices.Chunk(list, expireBatch) {
		if x.run.Dir != "" && !x.stopped {
			if _, err := readMark(x.run.Dir); err != nil {
				return false, err
			}
		}
		if err := x.batch(part); err != nil || x.ctx.Err() != nil {
			return false, err
		}
		tick(len(part))
	}
	return true, nil
}

func (x *accountDeletion) batch(part []ExpiredMail) error {
	var go_ []*going
	var lines, back []goneLine
	for _, it := range part {
		g := &going{ExpiredMail: it, at: x.states.Now(it.Path)}
		noted := x.noted[noteKey(it.Key, g.at)]
		m, ok := x.states.Get(g.at)
		if eml, _ := m.file(m.eml()); !ok || m.ID != it.Key || eml.Sum != it.Sum { // not here any more: by this deletion, or somebody else took it
			if noted {
				g.begun, g.m = true, MailState{Path: g.at, ID: it.Key}
				go_ = append(go_, g)
			}
			continue
		}
		g.m = m
		local := SafeJoin(x.root, g.at)
		g.begun = noted && !m.cold && local != "" && !exists(local)
		switch {
		case g.begun:
		case x.on != nil && x.on.has(it.Key):
			x.out.Server++
		case x.stopped, x.on == nil, local == "", m.Own, exists(local) && !onlyOurs(local, m, false), !x.onlyOursInCopy(g):
			x.out.Kept++
		default:
			if !noted {
				lines = append(lines, goneLine{Key: it.Key, Folder: path.Dir(g.at), Path: g.at})
			}
			go_ = append(go_, g)
			continue
		}
		if g.begun {
			go_ = append(go_, g)
		} else if noted { // from a run that broke off before it came to this mail
			back = append(back, goneLine{Key: it.Key, Path: g.at, Back: true})
		}
	}
	file := ExpiredFileFor(x.dataDir, x.account)
	var err error
	if !x.u.touch(x.ctx, func() { err = errors.Join(writeGone(file, lines), writeGone(file, back)) }) || err != nil {
		return err
	}
	back = nil
	for _, g := range go_ {
		if x.ctx.Err() != nil {
			return nil // the lines of the others stay: the next run comes to them
		}
		if _, ok := x.states.Get(g.at); ok && g.m.eml() != "" && !x.here(g) {
			if x.ctx.Err() == nil {
				x.out.Kept++
				back = append(back, goneLine{Key: g.Key, Path: g.at, Back: true})
			}
			continue
		}
		x.out.N++
		x.out.Bytes += g.Size
		x.gone[pfadSchluessel(g.at)] = true
		if local := SafeJoin(x.root, g.at); local != "" {
			x.dirs = append(x.dirs, filepath.Dir(local))
		}
		if x.target == nil {
			continue
		}
		if err := x.inCopy(g); err != nil {
			if _, away := readMark(x.run.Dir); away != nil {
				return away
			}
			x.out.Left++
		}
	}
	x.u.touch(x.ctx, func() { err = writeGone(file, back) })
	return err
}

// here takes the mail out of the backup folder. false: it stays as it was.
func (x *accountDeletion) here(g *going) (done bool) {
	x.u.touch(x.ctx, func() {
		if !g.begun && !x.asChosen() {
			return
		}
		local, tmp := SafeJoin(x.root, g.at), ""
		if exists(local) {
			tmp = x.tmp(x.dataDir)
			if os.MkdirAll(filepath.Dir(tmp), 0o755) != nil || os.Rename(local, tmp) != nil { // open in another program
				return
			}
		}
		if err := x.u.goneForGood(x.dataDir, x.account, x.states, g.at); err != nil {
			if tmp != "" {
				os.Rename(tmp, local)
			}
			return
		}
		if tmp != "" {
			os.RemoveAll(tmp)
		}
		done, x.changed = true, true
	})
	return done
}

// goneForGood takes the record away, on the drive before this returns, also from the mails that are only in the copy.
func (u *Upkeep) goneForGood(dataDir, account string, states *States, p string) error {
	u.coldMu.Lock()
	defer u.coldMu.Unlock()
	set, err := u.coldSetLocked(dataDir, account)
	if err != nil {
		return err
	}
	if err := errors.Join(states.Gone(p), states.log.sync()); err != nil {
		return err
	}
	delete(set, pfadSchluessel(p))
	return nil
}

// there: the mail in the records of the copy. It may lie elsewhere there, if it was moved here lately.
func (x *accountDeletion) there(g *going) (MailState, bool) {
	same := func(t MailState) bool {
		eml, ok := t.file(t.eml())
		return ok && t.ID == g.Key && eml.Sum == g.Sum
	}
	if t, ok := x.target.Get(g.at); ok && same(t) {
		return t, true
	}
	for _, t := range x.byID[g.Key] {
		if now, ok := x.target.Get(t.Path); !ok || !same(now) {
			continue
		}
		if _, ours := x.states.Get(t.Path); !ours { // else another mail of the backup, with the same content
			return t, true
		}
	}
	return MailState{}, false
}

func (x *accountDeletion) onlyOursInCopy(g *going) bool {
	if x.target == nil {
		return true
	}
	t, ok := x.there(g)
	if !ok {
		return true
	}
	folder := SafeJoin(x.copyRoot, t.Path)
	return folder != "" && onlyOurs(folder, t, true)
}

// inCopy takes the mail out of the copy.
func (x *accountDeletion) inCopy(g *going) error {
	t, ok := x.there(g)
	if !ok {
		return nil
	}
	folder := SafeJoin(x.copyRoot, t.Path)
	if folder == "" {
		return nil
	}
	tmp := ""
	if _, err := os.Lstat(folder); err == nil {
		tmp = x.tmp(x.run.Dir)
		if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
			return err
		}
		if err := os.Rename(folder, tmp); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := errors.Join(x.target.Gone(t.Path), x.target.log.sync()); err != nil {
		if tmp != "" {
			os.Rename(tmp, folder)
		}
		return err
	}
	if tmp != "" {
		os.RemoveAll(tmp)
	}
	x.copyDirs = append(x.copyDirs, filepath.Dir(folder))
	return nil
}

// tidy removes folders that are empty now, and findings about mails that are gone.
func (x *accountDeletion) tidy() {
	if x.reached {
		leereOrdnerEntfernen(x.copyRoot, x.copyDirs, nil)
		os.Remove(filepath.Join(x.run.Dir, placeDir)) // if empty
	}
	x.u.touch(x.ctx, func() { // stopped: the next run does it
		leereOrdnerEntfernen(x.root, x.dirs, nil)
		os.Remove(filepath.Join(x.dataDir, placeDir))
		of := func(f Finding) bool { return x.gone[pfadSchluessel(f.Path)] }
		if c := readCheck(x.dataDir, x.account); slices.ContainsFunc(c.Findings, of) {
			c.Findings = slices.DeleteFunc(c.Findings, of)
			writeJSON(CheckFileFor(x.dataDir, x.account), c)
		}
		a := x.u.copySettings().Accounts[x.account]
		if a == nil {
			return
		}
		if c := readCopyCheck(x.dataDir, x.account, x.run.Dir, a.Mark); slices.ContainsFunc(c.Findings, of) {
			c.Findings = slices.DeleteFunc(c.Findings, of)
			writeJSON(CopyCheckFileFor(x.dataDir, x.account), c)
		}
	})
}

// onlyOurs: is nothing in this mail folder but the files of the mail? In the copy they may be damaged, and beside them lies what was set aside or cut off
// (copyRun.put). Here a changed one is of the owner.
func onlyOurs(folder string, m MailState, inCopy bool) bool {
	ours := true
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || isSystemFile(d.Name()) {
			return err
		}
		name := relVon(folder, p)
		f, ok := m.file(name)
		if ok && !inCopy {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			ok = fi.Size() == f.Size
		}
		ok = ok || name == zipOf(m) // left behind when its attachments became files
		if !ok && !slices.ContainsFunc(m.Files, func(f FileState) bool {
			rest, ok := strings.CutPrefix(name, f.Name)
			return ok && (strings.HasPrefix(rest, ".frueher-") || rest == ".mt-tmp")
		}) {
			ours = false
		}
		return nil
	})
	return err == nil && ours
}
