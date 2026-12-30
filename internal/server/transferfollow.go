package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/transfer"
)

// --- Following: new mails that still reach an old account go on being copied into the new one (internal/transfer/follow.go),
// as long as Mail-Tools runs and until the owner ends it. What is followed and how it goes is in transfer-follow.json in the
// data folder. A step excludes every other job, as they exclude each other; if something runs, it waits for that.

const (
	followEvery   = 15 * time.Minute
	followMaxWait = 4 * time.Hour // between two attempts, if it keeps failing
	followProblem = 3             // failures in a row until the overview reports it; a short break of the network is none
	followShown   = 10            // refused mails kept with their reason
	belegtFollow  = "Gerade werden neue Mails in ein anderes Postfach übernommen. Einen Moment, dann erneut versuchen."
)

// following is one account that is followed, a line in transfer-follow.json.
type following struct {
	transfer.Follow
	// The accounts as they were: if one leads to another mailbox by now, nothing may be copied
	FromServer string `json:"fromServer"`
	ToServer   string `json:"toServer"`

	Since        string   `json:"since"`
	CheckedAt    string   `json:"checkedAt,omitempty"` // the last step that worked
	Copied       int      `json:"copied"`
	CopiedAt     string   `json:"copiedAt,omitempty"`
	Fails        int      `json:"fails,omitempty"` // in a row
	Error        string   `json:"error,omitempty"` // of the last step
	Refused      int      `json:"refused,omitempty"`
	RefusedMails []string `json:"refusedMails,omitempty"`

	next  time.Time         // earliest next step
	known *transfer.Mailbox // the new account as the steps found it
}

// followState is guarded by server.mu.
type followState struct {
	loaded bool
	list   []*following
	run    *following // being copied right now
	cancel context.CancelFunc
	wake   chan struct{}
}

// followList under s.mu.
func (s *server) followList() []*following {
	if f := &s.follow; !f.loaded {
		f.loaded = true
		if b, err := os.ReadFile(s.FollowFile); s.FollowFile != "" && err == nil {
			json.Unmarshal(b, &f.list)
		}
		for _, e := range f.list {
			e.next, e.known = time.Now().Add(zeitplanStartPause), &transfer.Mailbox{}
		}
	}
	return s.follow.list
}

// followSave under s.mu.
func (s *server) followSave() error {
	if s.FollowFile == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.follow.list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.FollowFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.FollowFile)
}

func serverOf(k accounts.Account) string {
	return strings.ToLower(fmt.Sprintf("%s@%s:%d", k.Imap.User, k.Imap.Host, k.Imap.Port))
}

// followNew prepares following from where the check read the old account.
func (s *server) followNew(c *transferCheck, own string, rows []*transfer.Row, folders []string) (*following, error) {
	from, err := s.Accounts.Get(c.from)
	if err != nil {
		return nil, err
	}
	to, err := s.Accounts.Get(c.to)
	if err != nil {
		return nil, err
	}
	return &following{Follow: transfer.NewFollow(c.from, c.to, c.fromBox, own, rows, folders), FromServer: serverOf(from), ToServer: serverOf(to),
		Since: isoNow(), known: &transfer.Mailbox{}}, nil
}

// followAdd: an account goes to one other only, the last one chosen. Under s.mu.
func (s *server) followAdd(e *following) error {
	before := s.followList()
	s.follow.list = append(slices.DeleteFunc(slices.Clone(before), func(x *following) bool { return x.From == e.From }), e)
	if err := s.followSave(); err != nil {
		s.follow.list = before
		return err
	}
	s.followWake()
	return nil
}

func (s *server) followWake() {
	select {
	case s.follow.wake <- struct{}{}:
	default:
	}
}

// followLoop begins the steps that are due, until ctx ends.
func (s *server) followLoop(ctx context.Context) {
	t := time.NewTicker(30 * time.Second) // by the clock, so that standby does not shift it
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.follow.wake:
		}
		s.followBegin(func(e *following) bool { return !time.Now().Before(e.next) })
	}
}

// followBegin starts the next step of the first account chosen by which. The answer says why it did not, if something runs.
func (s *server) followBegin(which func(*following) bool) (grund string) {
	s.kurz.mu.Lock() // before s.mu
	defer s.kurz.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.followList(), which)
	switch {
	case i < 0:
		return ""
	case s.kurz.job != nil && s.kurz.job.Status == "running":
		return lang.T("Gerade wird synchronisiert. Bitte warten, bis es fertig ist.")
	case s.neustart != "":
		return lang.Word(belegtNeustart)
	}
	if grund := s.belegt(); grund != "" {
		return grund
	}
	e := s.follow.list[i]
	ctx, cancel := context.WithCancel(context.Background())
	s.follow.run, s.follow.cancel = e, cancel
	go s.followStep(ctx, e, e.Follow)
	return ""
}

func (s *server) followStep(ctx context.Context, e *following, f transfer.Follow) {
	res, err := s.followCopy(ctx, e, &f)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.follow.cancel()
	s.follow.run, s.follow.cancel = nil, nil
	defer s.followWake() // another one may be due
	if c := s.transferCheck; c != nil && c.to == e.To && res.Copied > 0 {
		s.transferCheck = nil // it does not know these mails, a transfer would copy them once more
	}
	if !slices.Contains(s.follow.list, e) { // ended meanwhile
		return
	}
	if res.Copied > 0 {
		e.Copied += res.Copied
		e.CopiedAt = isoNow()
	}
	if err != nil {
		e.Fails++
		e.Error = fehlertext(err)
		e.next = time.Now().Add(min(followEvery<<min(e.Fails-1, 8), followMaxWait))
	} else {
		e.Follow = f
		e.Fails, e.Error, e.CheckedAt = 0, "", isoNow()
		e.next = time.Now().Add(followEvery)
		// Not tried again and again; comparing the accounts finds them
		e.Refused += res.Failed
		e.RefusedMails = append(e.RefusedMails, res.Refused...)
		e.RefusedMails = e.RefusedMails[:min(len(e.RefusedMails), followShown)]
	}
	if err := s.followSave(); err != nil && e.Error == "" {
		e.Error = lang.T("Der Stand lässt sich nicht speichern: ") + fehlertext(err)
	}
}

func (s *server) followCopy(ctx context.Context, e *following, f *transfer.Follow) (*transfer.Result, error) {
	none := &transfer.Result{}
	for _, x := range []struct{ name, server string }{{e.From, e.FromServer}, {e.To, e.ToServer}} {
		k, err := s.Accounts.Get(x.name)
		if err != nil {
			return none, err
		}
		if serverOf(k) != x.server {
			return none, lang.Errorf("%s hat inzwischen einen anderen Server oder Benutzer. Bitte beenden und die Postfächer neu vergleichen", k.Display)
		}
	}
	from, to, err := s.transferConnect(ctx, f.From, f.To, true)
	if err != nil {
		return none, err
	}
	return f.Step(ctx, transfer.StepOptions{RecordFile: s.TransferFile, Known: e.known, ConnectFrom: from, ConnectTo: to})
}

// followDrop ends following for those chosen, a step that runs too. Under s.mu.
func (s *server) followDrop(which func(*following) bool) (bool, error) {
	before := s.followList()
	s.follow.list = slices.DeleteFunc(slices.Clone(before), which)
	if len(s.follow.list) == len(before) {
		return false, nil
	}
	if err := s.followSave(); err != nil {
		s.follow.list = before
		return true, err
	}
	if s.follow.run != nil && which(s.follow.run) {
		s.follow.cancel()
	}
	return true, nil
}

// followChecked: the owner compared these accounts and sees there what was refused.
func (s *server) followChecked(from, to string) {
	for _, e := range s.followList() {
		if e.From == from && e.To == to && e.Refused > 0 {
			e.Refused, e.RefusedMails = 0, nil
			s.followSave()
		}
	}
}

// followProblems for the overview: account and what is wrong.
func (s *server) followProblems(now time.Time, add func(account, text string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.followList() {
		from, to := s.kontoName(e.From), s.kontoName(e.To)
		if e.Fails >= followProblem {
			since := parseZeit(e.CheckedAt)
			if since.IsZero() {
				since = parseZeit(e.Since)
			}
			add(e.From, lang.T("Neue Mails aus „%s“ kommen seit %s nicht mehr in „%s“ an: %s", from, seitWort(since, now), to, satz(e.Error)))
		}
		if e.Refused > 0 {
			what := lang.T("1 neue Mail aus „%s“ wurde von „%s“ abgelehnt.", from, to)
			if e.Refused > 1 {
				what = lang.T("%d neue Mails aus „%s“ wurden von „%s“ abgelehnt.", e.Refused, from, to)
			}
			add(e.From, what)
		}
	}
}

// --- API

type followingOut struct {
	From         string   `json:"from"`
	To           string   `json:"to"`
	Own          string   `json:"own,omitempty"`
	Since        string   `json:"since"`
	CheckedAt    string   `json:"checkedAt,omitempty"`
	NextAt       string   `json:"nextAt"`
	Running      bool     `json:"running"`
	Copied       int      `json:"copied"`
	CopiedAt     string   `json:"copiedAt,omitempty"`
	Error        string   `json:"error,omitempty"`
	Refused      int      `json:"refused"`
	RefusedMails []string `json:"refusedMails"`
}

func (s *server) followGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []followingOut{}
	for _, e := range s.followList() {
		out = append(out, followingOut{e.From, e.To, e.Own, e.Since, e.CheckedAt, e.next.UTC().Format("2006-01-02T15:04:05.000Z"), s.follow.run == e, e.Copied, e.CopiedAt,
			e.Error, e.Refused, append([]string{}, e.RefusedMails...)})
	}
	sendJSON(w, 200, map[string]any{"following": out})
}

// followPost begins following without copying anything first: {id (of the check), own, follow: [path in the old account, …]}
func (s *server) followPost(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID, Own string
		Follow  []string
	}
	if err := bodyBis(r, &b, 4<<20); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	own, err := transferOwn(b.Own)
	if err != nil {
		sendJSON(w, 400, apiError{Error: err.Error(), Field: "own"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.belegt(); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.transferTidy()
	c := s.transferCheck
	if c == nil || c.id != b.ID {
		sendJSON(w, 400, apiError{Error: transferExpired})
		return
	}
	e, err := s.followNew(c, own, transfer.Plan(c.fromBox, c.toBox, own, c.record), b.Follow)
	if err == nil {
		err = s.followAdd(e)
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	s.transferCheck = nil
	sendJSON(w, 200, map[string]bool{"ok": true})
}

func followFrom(w http.ResponseWriter, r *http.Request) (func(*following) bool, bool) {
	var b struct{ From string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return nil, false
	}
	return func(e *following) bool { return e.From == b.From }, true
}

// followCheck looks for new mails now: {from}
func (s *server) followCheck(w http.ResponseWriter, r *http.Request) {
	which, ok := followFrom(w, r)
	if !ok {
		return
	}
	if grund := s.followBegin(which); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// followStop ends following: {from}
func (s *server) followStop(w http.ResponseWriter, r *http.Request) {
	which, ok := followFrom(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.followDrop(which); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}
