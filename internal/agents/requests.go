package agents

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
)

// --- Requests: what an agent wants, waiting for the owner. A call waits for a while; the request stays open longer, and an
// approval that comes later is kept for exactly this request.

// Detail is a line on the approval page. The values come from the agent and from mails: text, never HTML.
type Detail struct {
	Label string `json:"label"`
	Value string `json:"value"`

	Values []string `json:"values,omitempty"` // instead of Value several things, each shown for itself
	Or     bool     `json:"or,omitempty"`     // one of Values is enough
	Note   string   `json:"note,omitempty"`   // beside it, quieter
	Locked bool     `json:"locked,omitempty"` // Values are mailboxes closed to the agent, for the owner to see what else there is
}

// Call is what an agent wants to do.
type Call struct {
	Agent   Agent
	Toolset string
	Tool    string
	Args    string // the arguments in a fixed form: the same call again is the same request
	Title   string // for the owner, as a question
	Reason  string // why, in the words of the agent; may be empty
	Details []Detail
	Vault   string // what asks for the vault afterwards, „Windows Hello“ (vault.WillAsk); empty: nothing
	Subject any    // what exactly it would change, for the approval page (Service.Subject); nil: the details say it all

	// The mailboxes it is about: they have to be free, and an approval opens these alone. A call that names none is about all of the agent's.
	Accounts []string
	All      bool // the agent has no others
}

func (c Call) key() string {
	return c.Agent.ID + "\x00" + c.Tool + "\x00" + c.Args + "\x00" + strings.Join(c.Accounts, "\x00")
}

// How a call was let through or not, for the log.
const (
	HowNoPasskey = "none"    // the level asks for none
	HowUnlocked  = "free"    // within the free time
	HowUnlock    = "unlock"  // approved just now, opening the free time
	HowOnce      = "once"    // approved just now, only this call
	HowDenied    = "denied"  // the owner said no
	HowTimeout   = "timeout" // nobody answered
	HowRefused   = "refused" // switched off, toolset off, no passkey
	HowJoined    = "joined"  // the result of a call approved before
)

// Grant lets a call through.
type Grant struct {
	How  string
	once *shared
}

type shared struct {
	sync.Once
	v any
}

// Do runs the call. Calls that joined the same request share one run: one request, one change.
func (g *Grant) Do(f func() any) any {
	if g.once == nil {
		return f()
	}
	g.once.Do(func() { g.once.v = f() })
	return g.once.v
}

type request struct {
	id      string
	call    Call
	at      time.Time
	waiting int           // calls that still wait for the answer
	told    bool          // a notice has named it
	done    chan struct{} // closed with the answer: grant or err
	grant   *Grant
	err     *Error
}

type approval struct {
	agent  string
	at     time.Time
	denied *Error // declined with a note instead, which the agent has not heard yet
}

const maxOpen = 20 // requests of one agent

var (
	errOff = &Error{Text: "Der Zugang für Agenten ist ausgeschaltet.",
		Agent: "Access for agents is switched off in Mail-Tools. Only the user can switch it on (Mail-Tools: Einstellungen > Agenten, or the menu of the tray icon). Tell them; do not retry on your own."}
	errRemoved = &Error{Text: "Dieser Agent ist entfernt.",
		Agent: "This agent was removed in Mail-Tools and has no access any more. Tell the user; do not retry."}
	errToolsetOff = &Error{Text: "Diese Funktion ist für den Agenten aus.",
		Agent: "The user has switched this group of tools off for you in Mail-Tools (Einstellungen > Agenten). Tell them; do not retry on your own."}
	errNoPasskey = &Error{Text: "Es gibt noch keinen Passkey.",
		Agent: "Mail-Tools needs a passkey to approve this, and none is set up yet. The user sets it up in Mail-Tools under Einstellungen > Agenten. Tell them; do not retry on your own."}
	errDenied = &Error{Text: "Abgelehnt.",
		Agent: "The user declined this request. Do not ask again unless they tell you to."}
	errTimeout = &Error{Text: "Nicht beantwortet.",
		Agent: "The user has not approved this yet. The request stays open for a while on the approval page of Mail-Tools. Do not repeat the call now: end your turn and tell them that it waits there. Once they say that they have approved it, make exactly the same call again."}
	errTooMany = &Error{Text: "Zu viele offene Anfragen.",
		Agent: "Too many of your requests are waiting for the user. Wait until they have answered some."}
	errChanged = &Error{Text: "Die Einstellungen des Agenten wurden geändert.",
		Agent: "The user has just changed your access in Mail-Tools. Make the call again; list_accounts names the accounts that are open to you now."}
	errCancelled = &Error{Text: "Der Agent wartet nicht mehr.", Agent: "The call was cancelled."}
)

// denied: no, with what the owner wants the agent to know (empty: nothing).
func denied(note string) *Error {
	if note == "" {
		return errDenied
	}
	return &Error{Text: errDenied.Text, Note: note,
		Agent: "The user declined this request and tells you the following. Go by it, and do not make the same call again unless they tell you to."}
}

// HowOf: what a refusal by Ask is called in the log.
func HowOf(err error) string {
	if e, ok := err.(*Error); ok && e.Note != "" {
		return HowDenied
	}
	switch err {
	case errDenied:
		return HowDenied
	case errTimeout, errCancelled:
		return HowTimeout
	}
	return HowRefused
}

// open: is an unlock given at this time still good at this level?
func (s *Service) open(l Level, at time.Time) bool {
	if !l.timed() {
		return false
	}
	u := l.until(at)
	return u.IsZero() || s.c.Now().Before(u)
}

// free: is the toolset unlocked in every one of these mailboxes? Under s.mu.
func (s *Service) free(a Agent, toolset string, accounts []string) bool {
	return len(accounts) > 0 && !slices.ContainsFunc(accounts, func(k string) bool {
		at, ok := s.unlocked[a.ID][toolset][k]
		return !ok || !s.open(a.Level(toolset), at)
	})
}

// unlock opens a toolset in these mailboxes. Under s.mu.
func (s *Service) unlock(a Agent, toolset string, accounts []string, at time.Time) {
	if s.unlocked[a.ID] == nil {
		s.unlocked[a.ID] = map[string]map[string]time.Time{}
	}
	if s.unlocked[a.ID][toolset] == nil {
		s.unlocked[a.ID][toolset] = map[string]time.Time{}
	}
	for _, k := range accounts {
		s.unlocked[a.ID][toolset][k] = at
	}
}

// Allowed says whether an agent may still use a toolset at all: asked again before a result leaves the program.
func (s *Service) Allowed(id, toolset string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.allowed(id, toolset)
	return err
}

func (s *Service) allowed(id, toolset string) (Agent, error) {
	f, err := s.read()
	if err != nil {
		return Agent{}, err
	}
	i := slices.IndexFunc(f.Agents, func(a Agent) bool { return a.ID == id })
	switch {
	case i < 0:
		return Agent{}, errRemoved
	case !f.Enabled:
		return Agent{}, errOff
	case f.Agents[i].Level(toolset) == Off:
		return Agent{}, errToolsetOff
	}
	return f.Agents[i], nil
}

// Ask lets a call through at once or waits for the owner.
func (s *Service) Ask(ctx context.Context, c Call) (*Grant, error) {
	s.mu.Lock()
	a, err := s.allowed(c.Agent.ID, c.Toolset)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	c.Agent = a
	if len(c.Accounts) == 0 {
		c.Accounts, c.All = a.Accounts, true
	}
	if slices.ContainsFunc(c.Accounts, func(k string) bool { return !slices.Contains(a.Accounts, k) }) { // taken from it since the call came in
		s.mu.Unlock()
		return nil, errChanged
	}
	if a.Level(c.Toolset) == Free {
		s.mu.Unlock()
		return &Grant{How: HowNoPasskey}, nil
	}
	keys, err := s.readKeys()
	if err == nil && len(keys.Passkeys) == 0 {
		err = errNoPasskey
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if s.free(a, c.Toolset, c.Accounts) {
		s.mu.Unlock()
		return &Grant{How: HowUnlocked}, nil
	}
	if k, ok := s.kept[c.key()]; ok {
		delete(s.kept, c.key())
		if s.c.Now().Sub(k.at) < s.c.Keep {
			s.mu.Unlock()
			if k.denied != nil {
				return nil, k.denied
			}
			return &Grant{How: HowOnce}, nil
		}
	}
	s.expire()
	var r *request
	if i := slices.IndexFunc(s.requests, func(r *request) bool { return r.call.key() == c.key() }); i >= 0 {
		r = s.requests[i]
	} else {
		n := 0
		for _, x := range s.requests {
			if x.call.Agent.ID == a.ID {
				n++
			}
		}
		if n >= maxOpen {
			s.mu.Unlock()
			return nil, errTooMany
		}
		r = &request{id: newID(), call: c, at: s.c.Now(), done: make(chan struct{})}
		s.requests = append(s.requests, r)
		s.notify()
	}
	r.waiting++
	s.mu.Unlock()

	t := time.NewTimer(s.c.Wait)
	defer t.Stop()
	late := errTimeout
	select {
	case <-r.done:
	case <-t.C:
	case <-ctx.Done():
		late = errCancelled
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-r.done: // also if it came at the last moment
		if r.err != nil {
			return nil, r.err
		}
		return r.grant, nil
	default:
	}
	r.waiting--
	return nil, late
}

// notify tells the owner of a new request, a moment later: several at once are one notification, they are all on the one page. Under s.mu.
func (s *Service) notify() {
	if s.c.Notify == nil || s.notice != nil {
		return
	}
	s.notice = time.AfterFunc(max(s.c.Settle, s.notified.Add(s.c.NotifyGap).Sub(s.c.Now())), func() {
		s.mu.Lock()
		s.notice = nil
		s.mu.Unlock()
		s.tell()
	})
}

// tell sends what is open now, if the owner has not heard of all of it, or takes the last notice back if nothing is.
func (s *Service) tell() {
	s.noticeMu.Lock()
	defer s.noticeMu.Unlock()
	s.mu.Lock()
	var n Notice
	news := false
	for _, r := range s.requests {
		news = news || !r.told
		r.told = true
	}
	switch {
	case news:
		n = notice(s.requests)
		s.notified, s.shown = s.c.Now(), true
	case len(s.requests) > 0 || !s.shown:
		s.mu.Unlock()
		return
	default:
		s.shown = false
	}
	s.mu.Unlock()
	s.c.Notify(n)
}

// notice names the one request, or how many there are.
func notice(open []*request) Notice {
	c := open[0].call
	n := Notice{Title: lang.T("%s fragt", c.Agent.Name), Text: c.Title, Open: len(open)}
	if c.Reason != "" {
		n.Text += "\n" + lang.T("„%s“", c.Reason)
	}
	if len(open) > 1 {
		n.Text = lang.T("%d Anfragen warten auf dich.", len(open))
		if slices.ContainsFunc(open, func(r *request) bool { return r.call.Agent.ID != c.Agent.ID }) {
			n.Title = lang.T("Agenten fragen")
		}
	}
	if i := slices.IndexFunc(open, func(r *request) bool { return r.call.Vault != "" }); i >= 0 {
		n.Text += lang.T("\nHier klicken zum Freigeben. Danach fragt %s nach dem Tresor.", open[i].call.Vault)
	} else {
		n.Text += lang.T("\nHier klicken zum Freigeben.")
	}
	return n
}

// answered takes the notice back once the last request is gone. Under s.mu.
func (s *Service) answered() {
	if s.shown && len(s.requests) == 0 {
		go s.tell()
	}
}

func (s *Service) expire() {
	s.close(func(r *request) bool { return r.waiting == 0 && s.c.Now().Sub(r.at) >= s.c.KeepOpen }, errTimeout)
}

// close ends requests without an approval. Under s.mu.
func (s *Service) close(which func(*request) bool, why *Error) {
	s.requests = slices.DeleteFunc(s.requests, func(r *request) bool {
		if !which(r) {
			return false
		}
		r.err = why
		close(r.done)
		return true
	})
	s.answered()
}

// --- Answers

const (
	AnswerFree = "free" // opens the free time, in the mailboxes of the request
	AnswerOnce = "once" // this one call
	AnswerDeny = "deny"
)

// Opens is a toolset an approval opens, and for how long.
type Opens struct {
	Toolset string `json:"toolset"`
	Label   string `json:"label"`
	Level   Level  `json:"level"`
}

// RequestState is an open request as the approval page shows it.
type RequestState struct {
	ID       string   `json:"id"`
	Agent    string   `json:"agent"`
	AgentID  string   `json:"agentId"`
	Accounts []string `json:"accounts"` // the mailboxes an approval opens (Call.Accounts)
	All      bool     `json:"all"`      // Call.All
	Tool     string   `json:"tool"`
	Title    string   `json:"title"`
	Reason   string   `json:"reason,omitempty"` // in the words of the agent
	Details  []Detail `json:"details"`
	At       string   `json:"at"`
	Until    string   `json:"until"`   // then it is gone
	Waiting  bool     `json:"waiting"` // the call still waits
	Opens    []Opens  `json:"opens"`   // empty: only this one call can be approved
	Vault    string   `json:"vault,omitempty"`
	Subject  bool     `json:"subject,omitempty"` // there is more to show before the answer (Service.Subject)
}

// opens: the toolsets a free time covers: the one asked for and those with the same Unlock (with OneApproval: all), each with its
// own level. One with a passkey every time neither opens others nor is opened by them.
func opens(a Agent, key string) []Opens {
	out := []Opens{}
	if !a.Level(key).timed() {
		return out
	}
	asked, _ := toolset(key)
	for _, t := range Toolsets {
		if l := a.Level(t.Key); (a.OneApproval || t.Unlock == asked.Unlock) && l.timed() {
			out = append(out, Opens{t.Key, t.Label.String(), l})
		}
	}
	return out
}

// apart: does one approval leave out a toolset that another approval would open for a while?
func (a Agent) apart() bool {
	n := 0
	for _, t := range Toolsets {
		if a.Level(t.Key).timed() {
			n++
		}
	}
	return slices.ContainsFunc(Toolsets, func(t Toolset) bool { o := len(opens(a, t.Key)); return o > 0 && o < n })
}

// Requests that are open, oldest first.
func (s *Service) Requests() []RequestState {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	out := []RequestState{}
	for _, r := range s.requests {
		a, err := s.allowed(r.call.Agent.ID, r.call.Toolset)
		if err != nil {
			continue
		}
		out = append(out, RequestState{ID: r.id, Agent: a.Name, AgentID: a.ID, Accounts: r.call.Accounts, All: r.call.All, Tool: r.call.Tool, Title: r.call.Title, Reason: r.call.Reason,
			Details: append([]Detail{}, r.call.Details...), // never null: the page counts them
			At:      r.at.UTC().Format(time.RFC3339), Until: r.at.Add(s.c.KeepOpen).UTC().Format(time.RFC3339), Waiting: r.waiting > 0,
			Opens: opens(a, r.call.Toolset), Vault: r.call.Vault, Subject: r.call.Subject != nil})
	}
	return out
}

// Open: how many requests wait for an answer.
func (s *Service) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	return len(s.requests)
}

// Subject of an open request (Call.Subject); false if the request is gone.
func (s *Service) Subject(id string) (any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	i := slices.IndexFunc(s.requests, func(r *request) bool { return r.id == id })
	if i < 0 {
		return nil, false
	}
	return s.requests[i].call.Subject, true
}

// Withdraw ends a request that can no longer be carried out as it was shown.
func (s *Service) Withdraw(id string, why *Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.close(func(r *request) bool { return r.id == id }, why)
}

var errAnswered = &Error{Text: "Diese Anfrage ist schon beantwortet oder abgelaufen."}

// Deny declines a request, or with all every open one of its agent. The agent gets the note, also when the call no longer waits: then with
// the next try.
func (s *Service) Deny(id, text string, all bool) error {
	text, err := note(text)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	i := slices.IndexFunc(s.requests, func(r *request) bool { return r.id == id })
	if i < 0 {
		return errAnswered
	}
	agent, why := s.requests[i].call.Agent.ID, denied(text)
	which := func(r *request) bool { return r.id == id || all && r.call.Agent.ID == agent }
	for _, r := range s.requests {
		if which(r) && r.waiting == 0 && text != "" {
			s.kept[r.call.key()] = approval{agent, s.c.Now(), why}
		}
	}
	s.close(which, why)
	return nil
}

// Answer takes the owner's answer to a request. An approval comes back with the Signature it needs, which belongs to this
// request and this answer alone.
func (s *Service) Answer(id, answer string) (Outcome, error) {
	if answer == AnswerDeny {
		return Outcome{}, s.Deny(id, "", false)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	find := func() (*request, error) {
		s.expire()
		i := slices.IndexFunc(s.requests, func(r *request) bool { return r.id == id })
		if i < 0 {
			return nil, errAnswered
		}
		return s.requests[i], nil
	}
	r, err := find()
	if err != nil {
		return Outcome{}, err
	}
	a, err := s.allowed(r.call.Agent.ID, r.call.Toolset)
	if err != nil {
		return Outcome{}, err
	}
	shown := opens(a, r.call.Toolset)
	if answer != AnswerOnce && (answer != AnswerFree || len(shown) == 0) {
		return Outcome{}, &Error{Text: lang.T("Diese Antwort gibt es nicht.")}
	}
	keys, err := s.readKeys()
	if err != nil {
		return Outcome{}, err
	}
	if len(keys.Passkeys) == 0 {
		return Outcome{}, errNoPasskey
	}
	sig, err := s.sign(keys, func() error {
		if _, err := find(); err != nil {
			return err
		}
		if a, err := s.allowed(r.call.Agent.ID, r.call.Toolset); err != nil {
			return err
		} else if answer == AnswerFree && !slices.Equal(opens(a, r.call.Toolset), shown) {
			return &Error{Text: lang.T("Die Stufe des Agenten wurde inzwischen geändert. Bitte noch einmal freigeben.")}
		}
		return nil
	}, func() (any, error) {
		if answer == AnswerOnce {
			s.approve(r, &Grant{How: HowOnce, once: &shared{}})
			return nil, nil
		}
		now := s.c.Now()
		for _, o := range shown {
			s.unlock(a, o.Toolset, r.call.Accounts, now)
		}
		for _, x := range slices.Clone(s.requests) { // the others whose mailboxes are all free now need no answer any more
			if x.call.Agent.ID == a.ID && s.free(a, x.call.Toolset, x.call.Accounts) {
				s.approve(x, &Grant{How: HowUnlock, once: &shared{}})
			}
		}
		return nil, nil
	})
	return Outcome{Signature: sig}, err
}

// approve ends a request with a yes. An approval for one call that nobody waits for any more is kept for the next try.
func (s *Service) approve(r *request, g *Grant) {
	s.requests = slices.DeleteFunc(s.requests, func(x *request) bool { return x == r })
	s.answered()
	if r.waiting == 0 {
		if g.How == HowOnce {
			s.kept[r.call.key()] = approval{agent: r.call.Agent.ID, at: s.c.Now()}
		}
		return
	}
	r.grant = g
	close(r.done)
}
