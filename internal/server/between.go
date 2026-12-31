package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/lookout"
	"mail-tools/internal/sorter"
)

// --- Between two runs of the schedule: as long as Mail-Tools runs, it notices mails that come into the inbox or the sent folder of an account, into its default
// folder or a folder with rules of its own (internal/lookout). It saves what is new in the mailbox (backup.SaveNew), and where the method says so it then
// sorts these mails and no others (internal/sorter/partial.go). What was not saved does not move. This is what the schedule means by „sofort“ and „alle paar
// Minuten“; the whole run once a day then only finds what nobody noticed, and matches everything where that is due.
//
// An account that was never backed up waits for its first whole run, which may take hours; until then its mails are only sorted.
//
// How far each folder has been looked through stands in between.json beside the logs, so that what came in while Mail-Tools was closed is sorted once it starts.
// A folder that is not in it is looked at from now on: nothing that lies there already moves because somebody switched this on.
//
// The vault is never opened for this. While it is locked nobody looks, and once the first run or a click has opened it, this begins.
//
// What was sorted stands in the log like any other run (with „between“), so it can be undone and the backup follows. It is not in the run history: that says
// how the last whole run went; what came in last stands in between.json too, for the page „Postfächer“. A mail that came back because the owner undid a run stays until the next whole run.

// How soon a new mail is noticed: „between“ in schedule.json
const (
	betweenNow     = "now" // unless something else is chosen
	betweenMinutes = "minutes"
	betweenNever   = "never" // only with a whole run

	betweenHourly = "hourly" // of an earlier version, which looked every hour: a whole run every hour now (Zeitplan.today)
)

var betweenChoices = []string{betweenNow, betweenMinutes, betweenNever}

const (
	belegtBetween = "Gerade kommt eine neue Mail an. Einen Moment, dann erneut versuchen."

	betweenFile  = "between.json"
	betweenLimit = 5000 // mails moved at most, as in a run of the schedule
	betweenOften = 3    // so often within an hour a mail is moved: after that somebody else moves it back each time, and it waits for the next whole run
)

func (z Zeitplan) between() string {
	if slices.Contains(betweenChoices, z.Between) {
		return z.Between
	}
	return betweenNow
}

// betweenPace: how fast everything goes, much faster in tests.
type betweenPace struct {
	minutes time.Duration // between two looks at the folders
	tend    time.Duration // whether other accounts are to be looked at now
	settle  time.Duration // several mails dragged at once make one run
	busy    time.Duration // until the next try while something else runs
	retry   time.Duration // after an error, longer each time
}

var betweenUsual = betweenPace{5 * time.Minute, 10 * time.Second, time.Second, 2 * time.Second, 30 * time.Second}

// looked: up to where a folder has been looked through. UIDValidity 0: it was not there yet.
type looked struct {
	UIDValidity uint32    `json:"uidValidity"`
	Next        uint32    `json:"next"`
	at          time.Time // when that was still so
}

// cameIn: what became of the new mails when some came in last.
type cameIn struct {
	At    string `json:"at"`
	Saved int    `json:"saved,omitempty"`
	Filed int    `json:"filed,omitempty"` // of these, by the rules, in the backup
	Moved int    `json:"moved,omitempty"` // by the rules, on the server
}

type betweenState struct {
	vault     sync.Mutex // held while a password is read; never taken under mu
	mu        sync.Mutex
	pace      betweenPace
	wake, due chan struct{}
	on        map[string]*looking          // the accounts looked at
	renewed   map[string]int               // counts up when something about an account changed that its settings do not show
	done      map[string]map[string]looked // by account and folder: between.json
	last      map[string]cameIn            // by account: between.json
	loaded    bool
	news      map[string]map[string]looked // what came in since then and is still to be sorted
	next      map[string]time.Time         // not before that, after an error or while something else runs
	fails     map[string]int
	errs      map[string]string
	locked    bool                   // the vault is locked, so nobody looks
	often     map[string][]time.Time // when a mail was moved, by its Message-ID
}

// looking is the lookout of one account.
type looking struct {
	*lookout.Lookout
	key  string
	stop context.CancelFunc

	sorts []string // the folders whose mails are sorted, of those it watches (betweenFolders; under between.mu)

	mu   sync.Mutex
	cred *imapx.Credentials
}

func (b *betweenState) init() {
	b.pace, b.wake, b.due = betweenUsual, make(chan struct{}, 1), make(chan struct{}, 1)
	b.on, b.renewed, b.news = map[string]*looking{}, map[string]int{}, map[string]map[string]looked{}
	b.next, b.fails, b.errs, b.often = map[string]time.Time{}, map[string]int{}, map[string]string{}, map[string][]time.Time{}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// betweenLoop looks at the accounts and sorts what comes in, until ctx ends.
func (s *server) betweenLoop(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.betweenWork(ctx) })
	t := time.NewTicker(s.between.pace.tend)
	defer t.Stop()
	for {
		s.betweenTend(ctx, &wg)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.between.wake:
		}
	}
}

// betweenAccounts: the accounts to look at: those the schedule saves or sorts, with a password.
func (s *server) betweenAccounts(z Zeitplan) ([]string, error) {
	if !z.live() || s.Accounts == nil {
		return nil, nil
	}
	names, err := s.sortiertVon()
	if err == nil && s.Backup != nil {
		var list []accounts.Account
		list, err = s.Backup.BackupAccounts()
		for _, k := range list {
			if !slices.Contains(names, k.Name) {
				names = append(names, k.Name)
			}
		}
	}
	if err != nil || envPassword() {
		return names, err
	}
	missing, err := s.Vault.Missing(names)
	return slices.DeleteFunc(names, func(n string) bool { return slices.Contains(missing, n) }), err
}

// betweenTend sees to it that the right accounts are looked at in the right way, so that whatever the owner changes counts at once.
func (s *server) betweenTend(ctx context.Context, wg *sync.WaitGroup) {
	z := s.zeitplanLesen()
	names, err := s.betweenAccounts(z)
	if err != nil {
		return // a file that cannot be read now: the next time
	}
	var sorted []string
	if len(names) > 0 {
		if sorted, err = s.sortiertVon(); err != nil {
			return
		}
	}
	locked := len(names) > 0 && s.betweenLocked()
	b := &s.between
	b.mu.Lock()
	defer b.mu.Unlock()
	s.betweenLoad()
	forgot := false
	for name := range b.done {
		if !slices.Contains(names, name) { // looked at again one day, it begins anew
			delete(b.done, name)
			delete(b.last, name)
			forgot = true
		}
	}
	if forgot {
		s.betweenStore()
	}
	keys := map[string]string{}
	for _, name := range names {
		k, err := s.Accounts.Get(name)
		if err != nil {
			continue
		}
		keys[name] = fmt.Sprintf("%s|%s|%t|%q|%d", z.between(), serverOf(k), slices.Contains(sorted, name), k.Sorter.Sources, b.renewed[name])
	}
	for name, x := range b.on {
		if keys[name] != x.key {
			x.stop()
			delete(b.on, name)
			if keys[name] == "" {
				delete(b.news, name)
				delete(b.next, name)
				delete(b.fails, name)
				delete(b.errs, name)
			}
		}
	}
	b.locked = locked && len(b.on) == 0 // else only somebody is reading from it
	if locked || ctx.Err() != nil {
		return
	}
	for name, key := range keys {
		if b.on[name] == nil {
			x := s.betweenLooking(ctx, name, z.between())
			x.key, b.on[name] = key, x
			lctx, stop := context.WithCancel(ctx)
			x.stop = stop
			wg.Go(func() { x.Run(lctx) })
		}
	}
}

// betweenLocked: signing in would bring up a question.
func (s *server) betweenLocked() bool { return !envPassword() && s.Vault.Locked() }

func (s *server) betweenLooking(ctx context.Context, name, how string) *looking {
	x := &looking{}
	o := s.IMAP
	o.Access = 0
	if o.Timeouts == (imapx.Timeouts{}) {
		o.Timeouts = imapx.SorterTimeouts
		o.Socket = time.Minute // it asks for next to nothing
	}
	x.Lookout = lookout.New(lookout.Config{Every: s.between.pace.minutes, Listen: how == betweenNow, Retry: s.between.pace.retry,
		Dial: func(ctx context.Context) (*imapx.Conn, error) {
			cred, err := x.credentials(ctx, s, name)
			if err != nil {
				return nil, err
			}
			c, err := imapx.Dial(ctx, cred, o)
			x.refused(err)
			return c, err
		},
		Folders: func(ctx context.Context, c *imapx.Conn) ([]string, error) { return s.betweenFolders(ctx, c, name, x) },
		Seen: func(folder string, st lookout.State) {
			s.between.mu.Lock()
			defer s.between.mu.Unlock()
			if s.between.on[name] == x {
				s.betweenSeen(name, folder, st)
			}
		}})
	return x
}

// credentials: read once, for a vault bound to the Windows account starts a program each time.
func (x *looking) credentials(ctx context.Context, s *server, name string) (imapx.Credentials, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cred == nil {
		s.between.vault.Lock() // one account after the other
		defer s.between.vault.Unlock()
		for n := 0; s.betweenLocked(); n++ { // or somebody else is reading from it just now, which takes a moment
			if n == 50 {
				return imapx.Credentials{}, lang.Error("Der Tresor ist gesperrt.")
			}
			select {
			case <-ctx.Done():
				return imapx.Credentials{}, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		_, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, name, nil)
		if err != nil {
			return cred, err
		}
		x.cred = &cred
	}
	return *x.cred, nil
}

// refused: the password may be another one by now.
func (x *looking) refused(err error) {
	if err != nil && lookout.Refused(err) {
		x.mu.Lock()
		x.cred = nil
		x.mu.Unlock()
	}
}

// betweenFolders: where mails are sorted (the default folder of the account and those with rules of their own), then the inbox and what the owner sends.
// What is new in any other folder is saved along with these, or with the next whole run.
func (s *server) betweenFolders(ctx context.Context, c *imapx.Conn, name string, x *looking) ([]string, error) {
	list, err := (&sorter.IMAP{Conn: c}).ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	sorts, err := s.betweenSorted(name, list)
	if err != nil {
		return nil, err
	}
	s.between.mu.Lock()
	x.sorts = sorts
	s.between.mu.Unlock()
	out := slices.Clone(sorts)
	add := func(path string) {
		if !slices.ContainsFunc(out, func(p string) bool { return strings.EqualFold(p, path) }) {
			out = append(out, path)
		}
	}
	if s.Backup != nil {
		add("INBOX")
		for _, f := range list {
			if !f.NoMails && f.SpecialUse == `\Sent` {
				add(f.Path)
			}
		}
	}
	return out, nil
}

// betweenSorted: the folders of the account whose new mails are sorted, none unless its method is „Postfach sortieren“.
func (s *server) betweenSorted(name string, list []sorter.FolderInfo) ([]string, error) {
	if names, err := s.sortiertVon(); err != nil || !slices.Contains(names, name) {
		return nil, err
	}
	k, err := s.Accounts.Get(name)
	if err != nil {
		return nil, err
	}
	src := s.Rules()
	rs, err := src.Load(name)
	if err != nil {
		return nil, err
	}
	folders, err := src.Folders()
	if err != nil {
		return nil, err
	}
	return sorter.WatchedFolders(list, rs, sorter.ConfOf(k), folders.Unconfirmed())
}

// --- What came in. Call these under between.mu.

// betweenLoad reads between.json once. One that cannot be read is as good as none: every folder is looked at from now on.
func (s *server) betweenLoad() {
	b := &s.between
	if b.loaded {
		return
	}
	b.loaded = true
	var d struct {
		Accounts map[string]map[string]looked
		Last     map[string]cameIn
	}
	if raw, err := os.ReadFile(filepath.Join(s.StateDir, betweenFile)); err == nil {
		json.Unmarshal(raw, &d)
	}
	if b.done = d.Accounts; b.done == nil {
		b.done = map[string]map[string]looked{}
	}
	if b.last = d.Last; b.last == nil {
		b.last = map[string]cameIn{}
	}
	now := time.Now()
	for _, folders := range b.done {
		for f, l := range folders {
			l.at = now
			folders[f] = l
		}
	}
}

func (s *server) betweenStore() {
	raw, err := json.MarshalIndent(map[string]any{"accounts": s.between.done, "last": s.between.last}, "", " ")
	if err != nil || os.MkdirAll(s.StateDir, 0o755) != nil {
		return
	}
	file := filepath.Join(s.StateDir, betweenFile)
	if os.WriteFile(file+".tmp", append(raw, '\n'), 0o644) == nil {
		os.Rename(file+".tmp", file)
	}
}

func (b *betweenState) set(account, folder string, l looked) {
	if b.done[account] == nil {
		b.done[account] = map[string]looked{}
	}
	b.done[account][folder] = l
}

// betweenSeen hears of every look at a folder.
func (s *server) betweenSeen(account, folder string, st lookout.State) {
	if st.Next == 0 { // the server does not say
		return
	}
	b := &s.between
	s.betweenLoad()
	now := looked{st.UIDValidity, st.Next, time.Now()}
	was, known := b.done[account][folder]
	switch {
	case known && was.UIDValidity == 0:
		was.UIDValidity = st.UIDValidity
		b.set(account, folder, was)
		s.betweenStore()
	case !known || was.UIDValidity != st.UIDValidity:
		b.set(account, folder, now)
		delete(b.news[account], folder)
		s.betweenStore()
		return
	}
	if st.Next > was.Next {
		if b.news[account] == nil {
			b.news[account] = map[string]looked{}
		}
		b.news[account][folder] = now
		poke(b.due)
	} else if _, waits := b.news[account][folder]; !waits {
		was.at = now.at
		b.set(account, folder, was)
	}
}

// betweenMark: a rule was made for this folder, or it became the default folder, as the server says it stood then. From now on it is looked at, with all also what lies
// there. Takes the lock itself.
func (s *server) betweenMark(account, folder string, x sorter.State, all bool) {
	b := &s.between
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.on[account] == nil {
		return
	}
	validity, _ := strconv.ParseUint(x.UIDValidity, 10, 32)
	now := looked{uint32(validity), max(x.Next, 1), time.Now()}
	if all || !x.Exists {
		now.Next = 1
	}
	if was, ok := b.done[account][folder]; ok && was.UIDValidity == now.UIDValidity && was.Next < now.Next {
		now.Next = was.Next
	}
	b.set(account, folder, now)
	s.betweenStore()
	b.renewed[account]++
	poke(b.wake)
}

// betweenRenew: the password of the account is another one.
func (s *server) betweenRenew(account string) {
	s.between.mu.Lock()
	defer s.between.mu.Unlock()
	s.between.renewed[account]++
	poke(s.between.wake)
}

// --- Saving and sorting it

// betweenWork saves and sorts what came in, one account after the other.
func (s *server) betweenWork(ctx context.Context) {
	b := &s.between
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-b.due:
			select { // the others of the same drag
			case <-ctx.Done():
				return
			case <-time.After(b.pace.settle):
			}
		}
		again := time.Hour
		b.mu.Lock()
		names := slices.Sorted(maps.Keys(b.news))
		b.mu.Unlock()
		for _, name := range names {
			if wait := s.betweenTurn(ctx, name); wait > 0 {
				again = min(again, wait)
			}
			if ctx.Err() != nil {
				return
			}
		}
		t.Reset(again)
	}
}

// betweenTurn saves and sorts what came into the folders of this account, if it is time for that. It says how long to wait before the next try; 0: nothing is left to do.
func (s *server) betweenTurn(ctx context.Context, name string) (wait time.Duration) {
	b := &s.between
	b.mu.Lock()
	x, news, done := b.on[name], maps.Clone(b.news[name]), maps.Clone(b.done[name])
	wait = time.Until(b.next[name])
	var sorts []string
	if x != nil {
		sorts = x.sorts
	}
	b.mu.Unlock()
	if x == nil || len(news) == 0 {
		return 0
	}
	if wait > 0 {
		return wait
	}
	if !s.betweenBegin() {
		return b.pace.busy
	}
	start := time.Now()
	from, since := map[string]uint32{}, start
	for folder := range news {
		if !slices.Contains(sorts, folder) { // it is only saved
			continue
		}
		from[folder] = done[folder].Next
		if at := done[folder].at; at.Before(since) {
			since = at
		}
	}
	in := cameIn{At: isoNow()}
	err := s.betweenSave(ctx, name, x, &in)
	if err == nil && len(from) > 0 {
		in.Moved, err = s.betweenSort(ctx, name, x, from, since)
	}
	s.betweenEnd()
	if errors.Is(err, errBetweenLater) {
		return b.pace.busy
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.on[name] == nil || ctx.Err() != nil {
		return 0
	}
	if in.Saved+in.Moved > 0 {
		b.last[name] = in
		s.betweenStore()
	}
	if err != nil {
		if lookout.Refused(err) && x.Refused() { // the connection that listens was one too many
			return b.pace.busy
		}
		x.refused(err)
		wait = min(b.pace.retry<<min(b.fails[name], 6), 30*time.Minute)
		b.fails[name]++
		b.errs[name], b.next[name] = fehlertext(err), start.Add(wait)
		return wait
	}
	delete(b.fails, name)
	delete(b.errs, name)
	delete(b.next, name)
	for folder, l := range news {
		if b.done[name][folder].UIDValidity != l.UIDValidity || b.done[name][folder].Next != done[folder].Next {
			continue // changed meanwhile
		}
		l.at = start
		b.set(name, folder, l)
		if b.news[name][folder].Next == l.Next {
			delete(b.news[name], folder)
		}
	}
	s.betweenStore()
	if len(b.news[name]) > 0 {
		return b.pace.settle
	}
	delete(b.news, name)
	return 0
}

// betweenBegin holds the lock of a run; false: something else is under way.
func (s *server) betweenBegin() bool {
	s.kurz.mu.Lock() // before s.mu
	defer s.kurz.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kurz.job != nil && s.kurz.job.Status == "running" || s.neustart != "" || s.belegt() != "" {
		return false
	}
	s.betweenRun = make(chan struct{})
	return true
}

func (s *server) betweenEnd() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.betweenRun)
	s.betweenRun, s.betweenHolds = nil, false
	last := s.index.auto
	if s.indexNachholen(false); s.index.auto != last {
		s.index.between = s.index.auto
	}
}

// betweenWait lets what the owner starts wait for such a run, which takes a second or two, instead of turning it away.
func (s *server) betweenWait() {
	s.mu.Lock()
	run := s.betweenRun
	s.mu.Unlock()
	if run == nil {
		return
	}
	select {
	case <-run:
	case <-time.After(10 * time.Second):
	}
}

// errBetweenLater: an index job the owner started is at the backup, and nobody stops that. The mails wait: none moves before it is saved.
var errBetweenLater = errors.New("the backup is busy")

// betweenSave saves what is new in the mailbox.
func (s *server) betweenSave(ctx context.Context, name string, x *looking, in *cameIn) error {
	k, err := s.Accounts.Get(name)
	if err != nil {
		return err
	}
	if s.Backup == nil || !s.Backup.Known(k) {
		return nil
	}
	cred, err := x.credentials(ctx, s, name)
	if err != nil {
		return err
	}
	s.sperren(func() bool { return s.indexBelegt() != "" })
	if s.betweenHolds = s.indexBelegt() == ""; !s.betweenHolds {
		s.indexNachholen(false)
		s.mu.Unlock()
		return errBetweenLater
	}
	s.mu.Unlock()
	r := s.Backup.SaveNew(ctx, k, backup.AccountOptions{Password: cred.Password, Spam: s.spamKenner, Filing: s.einsortieren})
	in.Saved, in.Filed = r.New, r.Filed
	if r.New+r.Filed+r.Followed > 0 {
		s.mu.Lock()
		s.index.offen = true // once this is through (betweenEnd)
		s.mu.Unlock()
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case r.Cause() != nil:
		return r.Cause()
	case r.Error != nil:
		return errors.New(*r.Error)
	}
	return nil
}

// betweenSort sorts the mails of the account from these UIDs on. since: whatever was undone after that stays.
func (s *server) betweenSort(ctx context.Context, name string, x *looking, from map[string]uint32, since time.Time) (moved int, err error) {
	k, err := s.Accounts.Get(name)
	if err != nil {
		return 0, err
	}
	o := sorter.PlanOptions{Account: name, Conf: sorter.ConfOf(k), Limit: betweenLimit, New: from}
	if o.Leave, err = sorter.UndoneSince(s.StateDir, since); err != nil {
		return 0, err
	}
	o.Leave = s.between.tooOften(o.Leave)
	src := s.Rules()
	if o.Rules, err = src.Load(name); err != nil {
		return 0, err
	}
	folders, err := src.Folders()
	if err != nil {
		return 0, err
	}
	o.Unconfirmed = folders.Unconfirmed()
	if o.NewAside, err = src.SetsNewAside(); err != nil {
		return 0, err
	}
	if o.Origins, err = sorter.ReadOrigins(s.StateDir, name); err != nil {
		return 0, err
	}
	if o.Watch, err = sorter.ReadWatch(s.StateDir, name); err != nil {
		return 0, err
	}
	o.Judge = s.Search.Judge(name)
	if o.Senders, err = sorter.NewSenders(s.Search, s.Accounts, name, o.Conf, folders); err != nil {
		return 0, err
	}
	cred, err := x.credentials(ctx, s, name)
	if err != nil {
		return 0, err
	}
	c, err := sorter.ConnectToSort(ctx, s.Accounts, name, cred, s.IMAP)
	if err != nil {
		return 0, err
	}
	defer c.Logout()
	o.Client = c
	p, err := sorter.PlanAccount(ctx, o)
	if err != nil {
		return 0, err
	}
	if err := s.ordnerNachPlan(name, p); err != nil {
		return 0, err
	}
	if err := o.Watch.Save(s.StateDir); err != nil {
		return 0, err
	}
	if err := sorter.RecordSuggestions(s.StateDir, p, o.Conf); err != nil {
		return 0, err
	}
	if p.Moved == 0 {
		return 0, nil
	}
	s.betweenFollow(name, sorter.Layout{}) // what came before
	res, err := sorter.Apply(ctx, p, c, s.StateDir, sorter.NewRunID())
	if res.Moved > 0 {
		s.between.moved(p)
		s.betweenFollow(name, p.Layout)
	}
	s.ordnerAngelegt(name, p.Delimiter, res.CreatedFolders)
	return res.Moved, cmp.Or(err, s.Accounts.FoldersExist(name, res.CreatedFolders))
}

// betweenFollow lets the backup follow what was moved. An error shows with the next run, which follows as well.
func (s *server) betweenFollow(name string, l sorter.Layout) {
	if s.Backup == nil {
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return
	}
	s.sperren(func() bool { return s.indexBelegt() != "" })
	s.betweenHolds = s.indexBelegt() == ""
	holds := s.betweenHolds
	if !holds { // an index job the owner started is at the backup: it is only noted what is to come
		s.indexNachholen(false)
	}
	s.mu.Unlock()
	r, _ := backup.Follow{DataDir: dataDir, StateDir: s.StateDir, Account: name, Layout: l, Wait: !holds}.Run()
	s.bewegt(r)
}

func (b *betweenState) moved(p *sorter.Plan) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for id, times := range b.often {
		if now.Sub(times[len(times)-1]) > time.Hour {
			delete(b.often, id)
		}
	}
	for _, src := range p.Sources {
		for _, it := range src.Items {
			if it.MessageID != nil {
				b.often[*it.MessageID] = append(b.often[*it.MessageID], now)
			}
		}
	}
}

// tooOften adds the mails that somebody moves back each time.
func (b *betweenState) tooOften(leave map[string]bool) map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := maps.Clone(leave)
	if out == nil {
		out = map[string]bool{}
	}
	for id, times := range b.often {
		if n := len(times); n >= betweenOften && time.Since(times[n-betweenOften]) < time.Hour {
			out[id] = true
		}
	}
	return out
}

// --- What the page says about it

// betweenLast: the last new mails of the account that came in between two runs, nil without any.
func (s *server) betweenLast(account string) *cameIn {
	s.between.mu.Lock()
	defer s.between.mu.Unlock()
	s.betweenLoad()
	if in, ok := s.between.last[account]; ok {
		return &in
	}
	return nil
}

// betweenNotes: where it goes otherwise than chosen, a sentence each.
func (s *server) betweenNotes(z Zeitplan) []string {
	names, err := s.betweenAccounts(z)
	if err != nil {
		return nil
	}
	b := &s.between
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.locked && len(names) > 0 {
		return []string{lang.T("Der Tresor ist noch gesperrt. Mail-Tools sieht nach neuen Mails, sobald er einmal geöffnet wurde, etwa durch „Jetzt synchronisieren“.")}
	}
	var out []string
	var few, no []accounts.Account
	for _, name := range names {
		x := b.on[name]
		k, err := s.Accounts.Get(name)
		if x == nil || err != nil {
			continue
		}
		st := x.Status()
		text := b.errs[name]
		if st.Err != nil {
			text = imapx.Fehlertext(st.Err, k.Imap.Host, k.Imap.Port)
		}
		switch {
		case text != "":
			out = append(out, lang.T("%s: Das Nachsehen nach neuen Mails klappt gerade nicht. %s", k.Display, satz(text)))
		case st.NoIdle:
			no = append(no, k)
		case st.Refused:
			few = append(few, k)
		}
	}
	for _, k := range no {
		out = append(out, lang.T("%s: Der Server meldet neue Mails nicht von selbst, deshalb sieht Mail-Tools dort alle paar Minuten nach.", k.Display))
	}
	for _, k := range few {
		out = append(out, lang.T("%s: Der Server lässt nicht genug Verbindungen zu, deshalb sieht Mail-Tools dort alle paar Minuten nach.", k.Display))
	}
	return out
}
