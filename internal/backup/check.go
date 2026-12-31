package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/search"
)

// File check: does every backed-up mail still look as recorded (filestate.go)? Reads only; it repairs nothing
// (repair.go does, when the owner asks for it).
//
// The first check of an account has nothing to compare with. It records every mail as it is now; from then on the
// backup records each mail when saving it, and a check only picks up what slipped through.
//
// State in <dataDir>/<account>_check.json. A check that was stopped goes on after the last mail it finished.

// Kinds of a finding
const (
	KindMissing = "missing" // the mail, or a file of it, is gone
	KindDamaged = "damaged" // unreadable, or other content without anybody having written to it
	KindChanged = "changed" // written to after it was saved; not the text of the mail, that is the owner's (ownText)
)

const (
	findingsMax   = 500 // listed per account; more are only counted
	checkWorkers  = 3
	checkSaveTime = 5 * time.Second
)

// Finding is a mail that no longer looks as recorded.
type Finding struct {
	Account string   `json:"account"`
	Path    string   `json:"path"` // mail folder, relative to the account folder
	Kind    string   `json:"kind"`
	Files   []string `json:"files"` // the files concerned, relative to the mail folder
	From    string   `json:"from,omitempty"`
	Subject string   `json:"subject,omitempty"`
	FoundAt string   `json:"foundAt"`
	Copy    string   `json:"copy,omitempty"` // folder in the second copy where those files are as recorded

	// Of the check of the second copy (copycheck.go); Path is the folder there
	Only   bool   `json:"only,omitempty"`   // the mail is nowhere else, there is no intact version to take
	Server bool   `json:"server,omitempty"` // it may still be on the mail server: nothing that old was deleted there
	Error  string `json:"error,omitempty"`  // intact in the backup, but writing it into the copy failed
}

type checkFile struct {
	StartedAt  string    `json:"startedAt,omitempty"`
	After      string    `json:"after,omitempty"` // the check under way has finished everything up to this path
	FinishedAt string    `json:"finishedAt,omitempty"`
	Checked    int       `json:"checked"` // mails in the last complete check
	Findings   []Finding `json:"findings"`
	More       int       `json:"more,omitempty"` // findings beyond findingsMax
}

// CheckFileFor: <dataDir>/<account>_check.json
func CheckFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_check.json") }

func readCheck(dataDir, name string) checkFile {
	var c checkFile
	if b, err := os.ReadFile(CheckFileFor(dataDir, name)); err == nil {
		if json.Unmarshal(b, &c) != nil {
			c = checkFile{} // unreadable: as if never checked
		}
	}
	return c
}

func (c checkFile) open() bool { return c.StartedAt > c.FinishedAt }

func (c checkFile) due(now time.Time) bool {
	return c.open() || c.FinishedAt == "" || sinceISO(c.FinishedAt, now) >= CheckEvery
}

// CheckStatus: the check of all accounts together.
type CheckStatus struct {
	FinishedAt string    `json:"finishedAt,omitempty"` // the account checked longest ago; empty: one never was
	Open       bool      `json:"open"`                 // a check is under way or will go on
	Mails      int       `json:"mails"`
	Findings   []Finding `json:"findings"`
	More       int       `json:"more"`
}

func checkStatus(dataDir string, names []string) CheckStatus {
	st := CheckStatus{Findings: []Finding{}}
	never := len(names) == 0
	for _, n := range names {
		c := readCheck(dataDir, n)
		st.Open = st.Open || c.open()
		st.Mails += c.Checked
		st.Findings = append(st.Findings, c.Findings...)
		st.More += c.More
		never = never || c.FinishedAt == ""
		if st.FinishedAt == "" || c.FinishedAt < st.FinishedAt {
			st.FinishedAt = c.FinishedAt
		}
	}
	if never {
		st.FinishedAt = ""
	}
	return st
}

// findingList changes the findings of an account while several goroutines check, and keeps the file up to date.
type findingList struct {
	mu   sync.Mutex
	file string
	c    checkFile
	at   time.Time // last written
}

// set replaces what is known about a mail (f nil: it is fine).
func (l *findingList) set(p string, f *Finding) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.IndexFunc(l.c.Findings, func(x Finding) bool { return pfadGleich(x.Path, p) })
	switch {
	case f == nil && i < 0:
		return false
	case f == nil:
		l.c.Findings = slices.Delete(l.c.Findings, i, i+1)
	case i >= 0:
		f.FoundAt, f.Copy = l.c.Findings[i].FoundAt, l.c.Findings[i].Copy
		l.c.Findings[i] = *f
	case len(l.c.Findings) >= findingsMax:
		return true
	default:
		l.c.Findings = append(l.c.Findings, *f)
	}
	l.at = time.Time{} // write soon
	return false
}

// follow: findings of mails that were moved since (re-sorting and its undo) go with them. Returns whether there was one.
func (c *checkFile) follow(states *States) (moved bool) {
	for i := range c.Findings {
		f := &c.Findings[i]
		if now := states.Now(f.Path); now != f.Path {
			f.Path, moved = now, true
		}
	}
	return moved
}

// here leaves out the mails that are only in the second copy (cold.go): nobody expects them in the backup folder.
func here(all []MailState) []MailState {
	return slices.DeleteFunc(all, func(m MailState) bool { return m.cold })
}

// walkMails: the mail folders under root (with an .eml), relative with "/", and the folders that could not be read.
func (u *Upkeep) walkMails(ctx context.Context, root string) (mails, unreadable []string) {
	stack := []string{""}
	for len(stack) > 0 {
		rel := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var entries []os.DirEntry
		var err error
		if !u.touch(ctx, func() { entries, err = os.ReadDir(filepath.Join(root, filepath.FromSlash(rel))) }) {
			return
		}
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				unreadable = append(unreadable, rel)
			}
			continue
		}
		if rel != "" && slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Type().IsRegular() && isEml(e.Name()) }) {
			mails = append(mails, rel)
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !search.AttachmentsOfLostMail(entries, e.Name()) {
				stack = append(stack, path.Join(rel, e.Name()))
			}
		}
	}
	return
}

// verify compares a mail folder with its record. kind "" means it is as recorded, or the owner wrote into its text, which is no finding.
func verify(folder string, m MailState) (kind string, files []string) {
	kind, files, _ = verifyText(folder, m)
	return kind, files
}

// verifyText is verify that also says what the text is now if the owner changed it (nil: they did not).
func verifyText(folder string, m MailState) (kind string, files []string, own *FileState) {
	missing, damaged := false, false
	for _, want := range m.Files {
		is, err := sumState(folder, want.Name)
		if err == nil && is.Size == want.Size && is.Sum == want.Sum {
			continue
		}
		if err == nil && isText(want.Name) {
			if b, now, err := readState(folder, want.Name); err == nil && ownText(want, now, b) {
				own = &now
				continue
			}
		}
		files = append(files, want.Name)
		switch {
		case errors.Is(err, os.ErrNotExist):
			missing = true
		case err != nil, is.Size == 0, is.Mod == want.Mod: // nobody wrote to it, yet it is another
			damaged = true
		case isEml(want.Name) && m.ID != "": // no longer the same mail
			if k, err := KeyForEmlFile(filepath.Join(folder, filepath.FromSlash(want.Name))); err != nil || !sameKey(k, m.ID) {
				damaged = true
			}
		}
	}
	switch {
	case len(files) == 0:
		return "", nil, own
	case damaged:
		return KindDamaged, files, own
	case missing:
		return KindMissing, files, own
	}
	return KindChanged, files, own
}

// ownedText is the mail recorded with the text as the owner left it, so that the second copy takes it and the next check compares with it.
func (m MailState) ownedText(is FileState) MailState {
	m.Since = m.since()
	m = m.with(is)
	m.Own = true
	return m
}

// sameKey: a mail without Message-ID has a key made from its content, which changes with every byte; there it says
// nothing about whether it is still a mail.
func sameKey(is, want string) bool {
	return is == want || strings.HasPrefix(is, "nomsgid:") && strings.HasPrefix(want, "nomsgid:")
}

// blank: an .eml that never was a mail (empty, or zeros as after a crash of the system while writing). Such a file is
// reported instead of being recorded as intact.
func blank(file string) bool {
	head, _, err := readHead(file, 512)
	return err != nil || len(bytes.Trim(head, "\x00")) == 0
}

// fromSubject reads sender and subject for the list, if the mail still shows them.
func fromSubject(eml string) (string, string) {
	head, _, err := mailparse.ReadMailHead(eml)
	if err != nil {
		return "", ""
	}
	msg, _, err := mailparse.HeadMessage(head)
	if err != nil {
		return "", ""
	}
	return msg.From, msg.Subject
}

func (u *Upkeep) finding(account, folder string, m MailState, kind string, files []string) *Finding {
	f := &Finding{Account: account, Path: m.Path, Kind: kind, Files: files, FoundAt: iso(u.c.Now())}
	if e := firstEml(folder); e != "" {
		f.From, f.Subject = fromSubject(e)
	}
	return f
}

func (u *Upkeep) checkAccount(ctx context.Context, dataDir, account, step string) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return
	}
	u.progress(step, account, 0, 0)
	var states *States
	l := &findingList{file: CheckFileFor(dataDir, account)}
	if !u.touch(ctx, func() {
		l.c = readCheck(dataDir, account)
		states, err = LoadStates(StatesFileFor(dataDir, account))
	}) || err != nil {
		return
	}
	defer states.Close()
	l.c.follow(states)
	if !l.c.open() {
		l.c.StartedAt, l.c.After = iso(u.c.Now()), ""
	}
	save := func() { writeJSON(l.file, l.c) } // under l.mu
	folders, unreadable := u.walkMails(ctx, root)
	if ctx.Err() != nil || !istOrdner(root) {
		return
	}

	// Recorded, but not there; and there, but not recorded. The same mail in both is a folder moved by hand.
	there := map[string]bool{}
	for _, p := range folders {
		there[pfadSchluessel(p)] = true
	}
	all := here(states.All())
	lost, present := map[string][]MailState{}, map[string][]MailState{}
	for _, m := range all {
		if m.ID == "" {
			continue
		}
		if there[pfadSchluessel(m.Path)] {
			present[m.ID] = append(present[m.ID], m)
		} else {
			lost[m.ID] = append(lost[m.ID], m)
		}
	}
	var unrecorded []string
	for _, p := range folders {
		if _, ok := states.Get(p); !ok {
			unrecorded = append(unrecorded, p)
		}
	}

	total := len(unrecorded)
	for _, m := range all {
		if m.Path > l.c.After && m.At < l.c.StartedAt {
			total++
		}
	}
	var mu sync.Mutex
	done, more := 0, 0
	tick := func(n int) {
		mu.Lock()
		done += n
		d := done
		mu.Unlock()
		if d%50 == 0 || n > 1 {
			u.progress(step, account, min(d, total), total)
		}
	}
	report := func(p string, f *Finding) {
		if l.set(p, f) {
			mu.Lock()
			more++
			mu.Unlock()
		}
	}
	u.progress(step, account, 0, total)

	inParallel(ctx, checkWorkers, unrecorded, func(p string) {
		u.touch(ctx, func() {
			folder := SafeJoin(root, p)
			eml := firstEml(folder)
			if eml == "" {
				return
			}
			id, err := KeyForEmlFile(eml)
			if err != nil || blank(eml) {
				report(p, u.finding(account, folder, MailState{Path: p}, KindDamaged, []string{filepath.Base(eml)}))
				return
			}
			is := MailState{Path: p, ID: id}
			if f, err := sumState(folder, filepath.Base(eml)); err == nil {
				is.Files = []FileState{f}
			}
			mu.Lock()
			var was *MailState
			if i := slices.IndexFunc(lost[id], func(m MailState) bool { return sameMail(m, is) }); i >= 0 {
				m := lost[id][i]
				was, lost[id] = &m, slices.Delete(lost[id], i, i+1)
			}
			present[id] = append(present[id], is)
			mu.Unlock()
			if was != nil && states.Moved(was.Path, p) == nil {
				l.set(was.Path, nil)
				if m, ok := states.Get(p); ok {
					if kind, files := verify(folder, m); kind != "" {
						report(p, u.finding(account, folder, m, kind, files))
					}
				}
				return
			}
			m, err := mailStateOf(folder, p, id)
			if err != nil {
				report(p, u.finding(account, folder, m, KindDamaged, []string{filepath.Base(eml)}))
				return
			}
			if states.Saved(m) == nil {
				l.set(p, nil)
			}
		})
		tick(1)
	})

	// Recorded before this check began. Known findings first: whoever repaired one sees at once that it is fine.
	started := l.c.StartedAt
	check := func(m MailState) {
		u.touch(ctx, func() {
			folder := SafeJoin(root, m.Path)
			kind, files, own := verifyText(folder, m)
			if own != nil && !m.outdated() { // else reform says whose it is: the program itself may have been cut off after writing it
				states.Saved(m.ownedText(*own))
			}
			if kind == KindMissing && !there[pfadSchluessel(m.Path)] {
				mu.Lock()
				elsewhere := slices.ContainsFunc(present[m.ID], func(o MailState) bool { return sameMail(m, o) })
				mu.Unlock()
				if elsewhere { // the backup fetched the mail again into another folder
					if states.Gone(m.Path) == nil {
						kind = ""
					}
				}
			}
			if kind == "" {
				l.set(m.Path, nil)
			} else {
				report(m.Path, u.finding(account, folder, m, kind, files))
			}
		})
	}
	known := map[string]bool{}
	for _, f := range slices.Clone(l.c.Findings) {
		known[pfadSchluessel(f.Path)] = true
		if m, ok := states.Get(f.Path); ok && m.cold {
			l.set(f.Path, nil)
		} else if ok {
			check(m)
		} else if !there[pfadSchluessel(f.Path)] && !slices.Contains(unreadable, f.Path) {
			l.set(f.Path, nil)
		}
	}
	for _, p := range unreadable {
		report(p, &Finding{Account: account, Path: p, Kind: KindDamaged, Files: []string{}, FoundAt: iso(u.c.Now())})
	}
	var rest []MailState
	now := here(states.All())
	for _, m := range now {
		if m.Path > l.c.After && m.At < started {
			rest = append(rest, m)
		}
	}
	const block = 200 // After moves on once a whole block is done, whatever order its mails finish in
	for i := 0; i < len(rest); i += block {
		part := rest[i:min(i+block, len(rest))]
		inParallel(ctx, checkWorkers, part, func(m MailState) {
			if !known[pfadSchluessel(m.Path)] {
				check(m)
			}
			tick(1)
		})
		if ctx.Err() != nil || !istOrdner(root) { // the whole drive is gone: that is no finding about its mails
			return
		}
		u.touch(ctx, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.c.After = part[len(part)-1].Path
			if time.Since(l.at) >= checkSaveTime {
				save()
				l.at = time.Now()
			}
		})
	}
	u.progress(step, account, total, total)
	found := u.inCopy(ctx, account, l.c.Findings, states)
	u.touch(ctx, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.c.Findings = found
		l.c.FinishedAt, l.c.After, l.c.Checked, l.c.More = iso(u.c.Now()), "", len(now), more
		if l.c.FinishedAt < l.c.StartedAt {
			l.c.FinishedAt = l.c.StartedAt
		}
		save()
	})
}

// recheck looks only at the mails on the list: somebody may have repaired them, or the backup fetched them again.
// Returns whether one is fine now.
func (u *Upkeep) recheck(ctx context.Context, dataDir, account string) (fixed bool) {
	c := readCheck(dataDir, account)
	root, err := AccountRoot(dataDir, account)
	if err != nil || len(c.Findings) == 0 || !istOrdner(root) {
		return false
	}
	var states *States
	if !u.touch(ctx, func() { states, err = LoadStates(StatesFileFor(dataDir, account)) }) || err != nil {
		return false
	}
	defer states.Close()
	moved := c.follow(states)
	keep, byID := []Finding{}, map[string][]MailState{}
	for _, m := range here(states.All()) {
		byID[m.ID] = append(byID[m.ID], m)
	}
	for _, f := range c.Findings {
		m, ok := states.Get(f.Path)
		if m.cold {
			continue
		}
		if !ok { // never recorded: the next complete check knows more
			if folder := SafeJoin(root, f.Path); f.Path == "" || folder != "" && exists(folder) {
				keep = append(keep, f)
			}
			continue
		}
		kind := ""
		var files []string
		if !u.touch(ctx, func() {
			kind, files = verify(SafeJoin(root, m.Path), m)
			if kind == KindMissing && firstEml(SafeJoin(root, m.Path)) == "" && m.ID != "" {
				for _, o := range byID[m.ID] {
					if o.Path != m.Path && sameMail(m, o) && firstEml(SafeJoin(root, o.Path)) != "" {
						if states.Gone(m.Path) == nil {
							kind = ""
						}
						break
					}
				}
			}
		}) {
			return false
		}
		if kind == "" {
			fixed = true
			continue
		}
		f.Kind, f.Files = kind, files
		keep = append(keep, f)
	}
	if len(keep) == len(c.Findings) && !moved {
		return false
	}
	c.Findings = keep
	u.touch(ctx, func() { writeJSON(CheckFileFor(dataDir, account), c) })
	return fixed
}

// Accept takes a mail as it is now as right: a changed one is recorded anew, a missing one no longer expected. Only what
// the owner confirmed. The second copy keeps its version in either case.
func (u *Upkeep) Accept(account, p string) error {
	dd, err := u.c.DataDir()
	if err != nil {
		return err
	}
	root, err := AccountRoot(dd.Path, account)
	if err != nil {
		return &StatusError{400, err.Error()}
	}
	u.Pause()
	defer u.Resume()
	c := readCheck(dd.Path, account)
	i := slices.IndexFunc(c.Findings, func(f Finding) bool { return f.Path == p })
	folder := SafeJoin(root, p)
	if i < 0 || folder == "" {
		return &StatusError{400, notListed}
	}
	log := &StateLog{File: StatesFileFor(dd.Path, account)}
	defer log.Close()
	if eml := firstEml(folder); eml == "" {
		err = log.Gone(p)
	} else {
		var id string
		var m MailState
		if id, err = KeyForEmlFile(eml); err == nil {
			if m, err = mailStateOf(folder, p, id); err == nil {
				err = log.Saved(m)
			}
		}
	}
	if err != nil {
		return err
	}
	c.Findings = slices.Delete(c.Findings, i, i+1)
	return writeJSON(CheckFileFor(dd.Path, account), c)
}
