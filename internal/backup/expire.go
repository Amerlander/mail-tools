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

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// The period of the last place: the owner may say how long mails stay there, in the second copy or, without one, in the backup folder. What is older is not
// anywhere any more once it is deleted there, so nothing goes by itself: about once a month the overview asks with the list of these mails (reckon), and
// only what is on that list is deleted, everywhere in the backup, after the owner confirmed it (expiredelete.go).
//
// A mail is on the list only if all of this holds:
//   - its Date line is valid and older than the period, and no more than expireBack before the mail set out (a new one that claims to be from 1998 stays);
//   - it is not on the server, by the last complete pass and what came since (there.go). Whatever is there stays, so also what has a star or was restored.
//     Without such a pass, because the mailbox is paused, removed or was not read lately, everything of it stays;
//   - without a Message-ID its key is made from its content, and some servers write that anew at every fetch: then it has to have been recognised there once.
//
// Mails that only the records of the copy know, because somebody deleted them in the backup folder by hand, are not asked about.
//
// expired.json beside copy.json is where this stands (expiryState), expired-<id>.jsonl the list of a question. Both belong to this computer, not to the backup.

// LastChoices: the periods in months. The last place keeps at least as long as this computer does.
var LastChoices = []int{12, 24, 36, 60, 120}

const (
	expireBack   = 7 * 24 * time.Hour
	expireReader = 4
)

// longEnough: the shortest choice that is not shorter than this one, 0 (for good) without one.
func longEnough(months int) int {
	for _, n := range LastChoices {
		if months > 0 && n >= months {
			return n
		}
	}
	return 0
}

// expires: is there a period of the last place?
func (u *Upkeep) expires() bool { return u.copySettings().LastMonths > 0 }

// SetLast chooses the period of the last place; 0: mails stay for good. Nothing is deleted by it.
func (u *Upkeep) SetLast(months int) error {
	if months != 0 && !slices.Contains(LastChoices, months) {
		return &StatusError{400, lang.T("Bitte 1, 2, 3, 5 oder 10 Jahre wählen, oder „immer“.")}
	}
	u.copyMu.Lock()
	u.loadCopyLocked()
	var err error
	switch keep := u.copy.KeepMonths; {
	case months == 0 || u.copy.Dir == "":
	case keep == 0:
		err = &StatusError{400, lang.T("Auf diesem Rechner bleiben Mails immer, also bleiben sie es auch in der zweiten Kopie. Bitte zuerst für diesen Rechner einen Zeitraum wählen.")}
	case months < keep:
		err = &StatusError{400, lang.T("In der zweiten Kopie bleiben Mails mindestens so lange wie auf diesem Rechner.")}
	}
	if err == nil {
		u.copy.LastMonths = months
		err = writeJSON(u.c.CopyFile, u.copy)
	}
	u.copyMu.Unlock()
	if err != nil {
		return err
	}
	u.restart()
	return nil
}

// --- The question

// ExpiredMail is one mail of the list.
type ExpiredMail struct {
	Account string `json:"account"`
	Path    string `json:"path"` // its folder in the backup when it was asked about
	Key     string `json:"key"`
	Sum     string `json:"sum"`  // of the .eml
	Size    int64  `json:"size"` // of all its files
	Date    string `json:"date"`
	From    string `json:"from"`
	Subject string `json:"subject"`
}

// ExpiryAccount: how much of a mailbox is on the list.
type ExpiryAccount struct {
	Account string `json:"account"`
	N       int    `json:"n"`
	Bytes   int64  `json:"bytes"`
}

// ExpiryQuestion: these mails are older than the period. May they go?
type ExpiryQuestion struct {
	ID       string          `json:"id"`
	At       string          `json:"at"`
	Months   int             `json:"months"`
	Dir      string          `json:"dir"` // the second copy then
	N        int             `json:"n"`
	Bytes    int64           `json:"bytes"`
	From     string          `json:"from"` // dates of the oldest and the newest one
	To       string          `json:"to"`
	Accounts []ExpiryAccount `json:"accounts"`
}

// ExpiryRun: the owner confirmed it, for the mailboxes that are still in the question.
type ExpiryRun struct {
	ExpiryQuestion
	StartedAt string `json:"startedAt"`
	Error     string `json:"error,omitempty"` // why it waits, it goes on by itself
}

// ExpiryResult: what became of the last one.
type ExpiryResult struct {
	ID     string `json:"id"`
	At     string `json:"at"`
	Months int    `json:"months"`
	N      int    `json:"n"`
	Bytes  int64  `json:"bytes"`
	Server int    `json:"server,omitempty"` // stayed, because they are on the server again
	Kept   int    `json:"kept,omitempty"`   // stayed for another reason: a file is open, or there is something of the owner's in the folder
	Left   int    `json:"left,omitempty"`   // gone here, but the copy did not let go of them
	Error  string `json:"error,omitempty"`
}

type expiryState struct {
	Looked    string          `json:"looked,omitempty"` // day, period and passes for which there was nothing to ask
	Question  *ExpiryQuestion `json:"question,omitempty"`
	NotBefore string          `json:"notBefore,omitempty"` // when the next question may come
	NotFor    int             `json:"notFor,omitempty"`    // as long as this is the period
	Deleting  *ExpiryRun      `json:"deleting,omitempty"`
	Last      *ExpiryResult   `json:"last,omitempty"`
}

type expiry struct {
	mu     sync.Mutex
	loaded bool
	s      expiryState
}

func (u *Upkeep) expiryFile() string {
	return filepath.Join(filepath.Dir(u.c.CopyFile), "expired.json")
}

func (u *Upkeep) expiredList(id string) string {
	return filepath.Join(filepath.Dir(u.c.CopyFile), "expired-"+id+".jsonl")
}

// changeExpiry returns the state after fn. nil: only read it.
func (u *Upkeep) changeExpiry(fn func(*expiryState)) (expiryState, error) {
	u.expiry.mu.Lock()
	defer u.expiry.mu.Unlock()
	if !u.expiry.loaded {
		if b, err := os.ReadFile(u.expiryFile()); err == nil {
			if json.Unmarshal(b, &u.expiry.s) != nil {
				u.expiry.s = expiryState{} // it asks anew
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return expiryState{}, err
		}
		u.expiry.loaded = true
	}
	if fn == nil {
		return u.expiry.s, nil
	}
	s := u.expiry.s
	fn(&s)
	if err := writeJSON(u.expiryFile(), s); err != nil {
		return u.expiry.s, err
	}
	u.expiry.s = s
	return s, nil
}

// asks: does this question still fit the settings?
func (q *ExpiryQuestion) asks(c copyConfig) bool {
	return q != nil && c.LastMonths > 0 && q.Months == c.LastMonths && q.Dir == c.Dir
}

// ExpiryUnknown: a mailbox of which everything stays, and why.
type ExpiryUnknown struct {
	Account string `json:"account"`
	Why     string `json:"why"` // paused, removed, pass (it was not read as a whole lately)
}

// ExpiryStatus is what the interface shows of it.
type ExpiryStatus struct {
	Question *ExpiryQuestion `json:"question"`
	Deleting *ExpiryRun      `json:"deleting"`
	Last     *ExpiryResult   `json:"last"`
	Unknown  []ExpiryUnknown `json:"unknown"` // only while there is a period
}

// Expiry reads only small files here, never the copy.
func (u *Upkeep) Expiry() (ExpiryStatus, error) {
	st := ExpiryStatus{Unknown: []ExpiryUnknown{}}
	s, err := u.changeExpiry(nil)
	if err != nil {
		return st, err
	}
	c := u.copySettings()
	st.Last, st.Deleting = s.Last, s.Deleting
	if s.Deleting == nil && s.Question.asks(c) {
		st.Question = s.Question
	}
	if c.LastMonths == 0 {
		return st, nil
	}
	dd, err := u.c.DataDir()
	if err != nil {
		return st, err
	}
	names, err := backupAccountNames(dd.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, err
	}
	list, err := u.accounts()
	if err != nil {
		return st, err
	}
	for _, n := range names {
		k, ok := list[n]
		switch {
		case !ok:
			st.Unknown = append(st.Unknown, ExpiryUnknown{n, "removed"})
		case !k.Backup.Enabled:
			st.Unknown = append(st.Unknown, ExpiryUnknown{n, "paused"})
		case !readThereHead(dd.Path, n).counts(k, u.c.Now()):
			st.Unknown = append(st.Unknown, ExpiryUnknown{n, "pass"})
		}
	}
	return st, nil
}

func (u *Upkeep) accounts() (map[string]accounts.Account, error) {
	out := map[string]accounts.Account{}
	if u.c.Accounts == nil {
		return out, nil // nobody says what is on the server: everything stays
	}
	list, err := u.c.Accounts()
	for _, k := range list {
		out[k.Name] = k
	}
	return out, err
}

func oldQuestion() error {
	return &StatusError{409, lang.T("Diese Frage ist nicht mehr aktuell. Bitte die Übersicht neu laden.")}
}

// ExpiredMails: the list of a mailbox.
func (u *Upkeep) ExpiredMails(id, account string) ([]ExpiredMail, error) {
	s, err := u.changeExpiry(nil)
	if err != nil {
		return nil, err
	}
	if s.Question == nil || s.Question.ID != id {
		return nil, oldQuestion()
	}
	list, err := u.readExpired(id)
	return slices.DeleteFunc(list, func(m ExpiredMail) bool { return m.Account != account }), err
}

// Postpone: the owner decides later. Everything stays, and the question comes again in a month.
func (u *Upkeep) Postpone(id string) error {
	var refused error
	_, err := u.changeExpiry(func(s *expiryState) {
		if s.Question == nil || s.Question.ID != id || s.Deleting != nil {
			refused = oldQuestion()
			return
		}
		s.wait(s.Question.Months, u.c.Now())
	})
	return errors.Join(refused, err)
}

// wait: the question is answered, the next one comes in a month at the earliest.
func (s *expiryState) wait(months int, now time.Time) {
	s.Question, s.Looked, s.NotBefore, s.NotFor = nil, "", iso(now.AddDate(0, 1, 0)), months
}

// DeleteExpired: the owner confirmed that the mails of these mailboxes on the list go for good.
func (u *Upkeep) DeleteExpired(id string, accounts []string) error {
	c := u.copySettings()
	if c.Dir != "" {
		if _, err := u.copyWithinReach(); err != nil {
			return &StatusError{409, lang.T("Gelöscht wird nur, solange die zweite Kopie erreichbar ist: ") + err.Error()}
		}
	}
	var refused error
	_, err := u.changeExpiry(func(s *expiryState) {
		if !s.Question.asks(c) || s.Question.ID != id || s.Deleting != nil {
			refused = oldQuestion()
			return
		}
		r := &ExpiryRun{ExpiryQuestion: *s.Question, StartedAt: iso(u.c.Now())}
		r.N, r.Bytes, r.Accounts = 0, 0, nil
		for _, a := range s.Question.Accounts {
			if slices.Contains(accounts, a.Account) {
				r.N, r.Bytes, r.Accounts = r.N+a.N, r.Bytes+a.Bytes, append(r.Accounts, a)
			}
		}
		if r.N == 0 {
			refused = &StatusError{400, lang.T("Bitte mindestens ein Postfach auswählen.")}
			return
		}
		s.wait(s.Question.Months, u.c.Now())
		s.Deleting = r
	})
	if err := errors.Join(refused, err); err != nil {
		return err
	}
	u.restart() // it comes before anything else
	return nil
}

// --- The list

func (u *Upkeep) readExpired(id string) ([]ExpiredMail, error) {
	b, err := os.ReadFile(u.expiredList(id))
	if err != nil {
		return nil, err
	}
	out := []ExpiredMail{}
	for line := range bytes.Lines(b) {
		var m ExpiredMail
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// ask writes the list, then the question about it.
func (u *Upkeep) ask(q *ExpiryQuestion, list []ExpiredMail) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, m := range list {
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	if err := writeSynced(u.expiredList(q.ID), b.Bytes()); err != nil {
		return err
	}
	_, err := u.changeExpiry(func(s *expiryState) {
		if s.Deleting == nil {
			s.Question, s.Looked, s.NotBefore = q, "", ""
		}
	})
	u.dropLists()
	return err
}

// dropLists removes the lists that no question and no deletion needs any more: they name senders and subjects.
func (u *Upkeep) dropLists() {
	s, err := u.changeExpiry(nil)
	if err != nil {
		return
	}
	needed := map[string]bool{}
	if s.Question != nil {
		needed[u.expiredList(s.Question.ID)] = true
	}
	if s.Deleting != nil {
		needed[u.expiredList(s.Deleting.ID)] = true
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(u.c.CopyFile), "expired-*.jsonl"))
	for _, f := range files {
		if !needed[f] {
			os.Remove(f)
		}
	}
}

// reckon finds the mails older than the period and asks about them, unless a question waits or the owner just answered one. One that waited for a month is
// asked with a new list.
func (u *Upkeep) reckon(ctx context.Context, dataDir string, names []string) {
	c, now := u.copySettings(), u.c.Now()
	s, err := u.changeExpiry(nil)
	if err != nil || s.Deleting != nil || ctx.Err() != nil {
		return
	}
	if s.Question != nil && !s.Question.asks(c) {
		if s, err = u.changeExpiry(func(s *expiryState) { s.Question = nil }); err != nil {
			return
		}
		u.dropLists()
	}
	if c.LastMonths == 0 {
		return
	}
	if s.Question != nil {
		if at, ok := parseISO(s.Question.At); ok && now.Before(at.AddDate(0, 1, 0)) {
			return
		}
	}
	if s.NotFor == c.LastMonths && iso(now) < s.NotBefore {
		return
	}
	list, err := u.accounts()
	if err != nil {
		return
	}
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool {
		k, ok := list[n]
		return !ok || !readThereHead(dataDir, n).counts(k, now)
	})
	looked := []string{ymd(now), DeleteCutoffFor(c.LastMonths, now), c.Dir}
	for _, n := range names {
		looked = append(looked, n+" "+readThereHead(dataDir, n).At)
	}
	key := strings.Join(looked, "|")
	if s.Question == nil && s.Looked == key {
		return
	}
	if c.Dir != "" {
		if _, err := readMark(c.Dir); err != nil { // the mails that are only there cannot be read
			return
		}
	}
	q := &ExpiryQuestion{ID: newID(), At: iso(now), Months: c.LastMonths, Dir: c.Dir}
	var all []ExpiredMail
	for _, n := range names {
		found, ok := u.expiredOf(ctx, dataDir, list[n], c)
		if !ok {
			return // the next run looks again
		}
		if len(found) == 0 {
			continue
		}
		a := ExpiryAccount{Account: n, N: len(found)}
		for _, m := range found {
			a.Bytes += m.Size
			if q.From == "" || m.Date < q.From {
				q.From = m.Date
			}
			q.To = max(q.To, m.Date)
		}
		q.N, q.Bytes, q.Accounts, all = q.N+a.N, q.Bytes+a.Bytes, append(q.Accounts, a), append(all, found...)
	}
	if now := u.copySettings(); now.LastMonths != c.LastMonths || now.Dir != c.Dir {
		return
	}
	if q.N == 0 {
		u.changeExpiry(func(s *expiryState) { s.Question, s.Looked = nil, key })
		u.dropLists()
		return
	}
	u.ask(q, all)
}

// expiredOf: the mails of a mailbox that are older than the period, the oldest first. false: the run was stopped, or something could not be read.
func (u *Upkeep) expiredOf(ctx context.Context, dataDir string, k accounts.Account, c copyConfig) ([]ExpiredMail, bool) {
	limit, _ := atMidnight(DeleteCutoffFor(c.LastMonths, u.c.Now()))
	root, err := AccountRoot(dataDir, k.Name)
	if err != nil {
		return nil, false
	}
	var states *States
	var on *presence
	if !u.touch(ctx, func() {
		if states, err = LoadStates(StatesFileFor(dataDir, k.Name)); err == nil {
			on, err = readPresence(dataDir, k, u.c.Now())
		}
	}) || err != nil {
		return nil, false
	}
	if on == nil {
		return nil, true
	}
	old := slices.DeleteFunc(states.All(), func(m MailState) bool {
		day := path.Base(m.Path) // begins with the date of the mail, but the Date line decides
		t, dated := atMidnight(day[:min(len(day), 10)])
		return !dated || !t.Before(limit.AddDate(0, 0, 2)) || m.eml() == "" || m.Own || on.has(m.ID) // Own: the owner's words are in its text
	})
	u.progress(stepExpired, k.Name, 0, len(old))
	var mu sync.Mutex
	var out []ExpiredMail
	done := 0
	inParallel(ctx, expireReader, old, func(m MailState) {
		folder := SafeJoin(root, m.Path)
		if m.cold {
			folder = SafeJoin(filepath.Join(c.Dir, k.Name), m.Path)
		}
		if folder == "" {
			return
		}
		var x *ExpiredMail
		read := func() { x = readExpiredMail(filepath.Join(folder, filepath.FromSlash(m.eml())), limit, on) }
		if m.cold {
			read()
		} else if !u.touch(ctx, read) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if done++; done%50 == 0 {
			u.progress(stepExpired, k.Name, done, len(old))
		}
		if x == nil {
			return
		}
		x.Account, x.Path, x.Key = k.Name, m.Path, m.ID
		for _, f := range m.Files {
			x.Size += f.Size
			if f.Name == m.eml() {
				x.Sum = f.Sum
			}
		}
		out = append(out, *x)
	})
	if ctx.Err() != nil {
		return nil, false
	}
	slices.SortFunc(out, func(a, b ExpiredMail) int {
		if n := strings.Compare(a.Date, b.Date); n != 0 {
			return n
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out, true
}

// readExpiredMail: nil if the mail stays.
func readExpiredMail(file string, limit time.Time, on *presence) *ExpiredMail {
	head, size, err := mailparse.ReadMailHead(file)
	if err != nil || slices.ContainsFunc(keysOfFile(file, head, size), on.has) {
		return nil
	}
	p := parseHead(head)
	if p == nil || !p.HasDate || p.DateInvalid || p.Date.Year() < 1970 || !p.Date.Before(limit) {
		return nil
	}
	if _, back := mailparse.Dating(head); back > expireBack {
		return nil
	}
	x := &ExpiredMail{Date: iso(p.Date)}
	if m, _, err := mailparse.HeadMessage(head); err == nil {
		x.From, x.Subject = m.From, m.Subject
	}
	return x
}

// presence: what says that a mail is on the server.
type presence struct {
	there    map[string]bool
	restored map[string]bool // since the pass
	known    *Known
}

// readPresence: nil if nobody knows, so everything stays.
func readPresence(dataDir string, k accounts.Account, now time.Time) (*presence, error) {
	h, there, err := readThere(dataDir, k.Name)
	if err != nil || there == nil || !h.counts(k, now) {
		return nil, err
	}
	o := &presence{there: there, restored: map[string]bool{}}
	if o.known, err = ReadKnown(dataDir, k.Name); err != nil {
		return nil, err
	}
	lines, err := readJsonl(RestoredFileFor(dataDir, k.Name))
	if err != nil {
		return nil, err
	}
	since := map[string]bool{} // runs
	for _, l := range lines {
		if l.Str("meta") == "start" && l.Str("at") >= h.At {
			since[l.Str("runId")] = true
		}
		if key := l.Str("key"); key != "" && (since[l.Str("runId")] || isFallback(key)) { // without a Message-ID the server may have changed its key
			o.restored[key] = true
		}
	}
	return o, nil
}

// has: is the mail there, or can that not be told?
func (o *presence) has(key string) bool {
	return key == "" || o.there[key] || o.restored[key] || isFallback(key) && !o.known.Has(key)
}
