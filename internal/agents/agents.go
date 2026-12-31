// Package agents decides what an AI agent may do with Mail-Tools: which agents there are, what each of them may use and
// for which accounts (agents.json), the passkeys that approve it (passkeys.json), the open requests and unlocks (only in
// memory, a restart ends them) and the log of the calls (agents-log.jsonl).
//
// It knows neither HTTP nor the tools themselves; both are in internal/server (agenten.go, mcp.go).
//
// Everything that loosens the protection needs a signature by a passkey once there is one: another agent, more accounts,
// a lower level, no passkey, another passkey or one less. That is checked here, not only in the page.
package agents

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mail-tools/internal/lang"
)

// Level says when a toolset asks for the passkey.
type Level string

const (
	Off       Level = "off"
	Always    Level = "always" // passkey for every call
	Minutes15 Level = "15m"
	Hour      Level = "1h"
	Hours4    Level = "4h"
	UntilExit Level = "open" // until Mail-Tools closes
	Free      Level = "free" // no passkey
)

// Levels from the strictest to the loosest.
var Levels = []Level{Off, Always, Minutes15, Hour, Hours4, UntilExit, Free}

func (l Level) rank() int { return slices.Index(Levels, l) }

// timed: one approval opens the toolset for a while.
func (l Level) timed() bool { return l.rank() > Always.rank() && l != Free }

// until says when an unlock given at this time ends (zero: with the program).
func (l Level) until(at time.Time) time.Time {
	switch l {
	case Minutes15:
		return at.Add(15 * time.Minute)
	case Hour:
		return at.Add(time.Hour)
	case Hours4:
		return at.Add(4 * time.Hour)
	}
	return time.Time{}
}

// Toolset is a group of tools with one level. An approval for one opens the others with the same Unlock, each for its own time and all of
// them only in the mailboxes the request was about.
type Toolset struct {
	Key    string    `json:"key"`
	Label  lang.Text `json:"label"`
	Hint   lang.Text `json:"hint"`
	Unlock string    `json:"-"`
}

// Toolsets that exist. The page shows a row for each, so a new one appears here together with its tools.
var Toolsets = []Toolset{
	{Key: "read", Label: "Suchen und lesen", Hint: "Mails suchen und lesen, Ordner und Regeln ansehen, Probelauf, neue Mails holen. Verändert nichts.",
		Unlock: "reading"},
	{Key: "drafts", Label: "Entwürfe", Hint: "Neue Mails und Antworten in den Entwurfsordner legen und sie danach verbessern, solange du sie nicht selbst änderst. Verschicken kannst nur du, im Mailprogramm.", Unlock: "reading"},
	{Key: "rules", Label: "Regeln", Hint: "Eigene Regeln anlegen, ändern und löschen. Sie gelten ab dem nächsten Lauf.", Unlock: "changes"},
	{Key: "sort", Label: "Sortieren", Hint: "Die Mails eines Probelaufs verschieben und Läufe rückgängig machen.", Unlock: "changes"},
}

// Choice is what the owner picks for an agent: levels for all toolsets at once. Each asks once for reading and then leaves it free
// for an hour; they differ in what happens to changes. An agent whose settings are none of these has settings of its own.
type Choice struct {
	Key         string           `json:"key"`
	Label       lang.Text        `json:"label"`
	Hint        lang.Text        `json:"hint"`
	Recommended bool             `json:"recommended,omitempty"` // what a new agent gets if nothing else is said
	Levels      map[string]Level `json:"-"`                     // for every toolset
	OneApproval bool             `json:"-"`                     // Agent.OneApproval
}

// Choices from the strictest to the loosest.
var Choices = []Choice{
	{Key: "read", Label: "Nur lesen", Hint: "Suchen, lesen und Probeläufe machen. Keine Entwürfe, keine Änderungen. Nach einer Freigabe mit dem Passkey liest er eine Stunde frei, in den Postfächern, nach denen er gefragt hat.",
		Levels: map[string]Level{"read": Hour, "drafts": Off, "rules": Off, "sort": Off}},
	{Key: "suggest", Label: "Vorschlagen", Recommended: true,
		Hint:   "Auch Entwürfe schreiben, Regeln ändern und sortieren. Jede Änderung siehst du vorher und gibst sie einzeln mit dem Passkey frei. Lesen darf er nach einer Freigabe eine Stunde, in den Postfächern, nach denen er gefragt hat.",
		Levels: map[string]Level{"read": Hour, "drafts": Always, "rules": Always, "sort": Always}},
	{Key: "hour", Label: "Eine Stunde frei arbeiten",
		Hint:   "Alles nach einer einzigen Freigabe mit dem Passkey, auch Mails verschieben, ohne dass du jede Änderung vorher siehst. Nach einer Stunde fragt er wieder, für ein weiteres Postfach sofort.",
		Levels: map[string]Level{"read": Hour, "drafts": Hour, "rules": Hour, "sort": Hour}, OneApproval: true},
}

func choice(key string) (Choice, bool) {
	i := slices.IndexFunc(Choices, func(c Choice) bool { return c.Key == key })
	if i < 0 {
		return Choice{}, false
	}
	return Choices[i], true
}

func recommended() string {
	return Choices[slices.IndexFunc(Choices, func(c Choice) bool { return c.Recommended })].Key
}

func toolset(key string) (Toolset, bool) {
	i := slices.IndexFunc(Toolsets, func(t Toolset) bool { return t.Key == key })
	if i < 0 {
		return Toolset{}, false
	}
	return Toolsets[i], true
}

// Agent is an entry in agents.json. Of its token the file has only the hash.
type Agent struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	TokenHash string           `json:"tokenHash"`
	CreatedAt string           `json:"createdAt"`
	Accounts  []string         `json:"accounts"`
	NoPasskey bool             `json:"noPasskey,omitempty"` // for all of its toolsets that are not off
	Levels    map[string]Level `json:"levels"`

	// One approval opens reading and changes together. Only a choice sets it: without it, as in every file from before the choices,
	// the first change asks although reading is free.
	OneApproval bool `json:"oneApproval,omitempty"`

	ConnectedAt string `json:"connectedAt,omitempty"` // when its token was first used
}

// Level that applies to a toolset. One the file does not name, or names wrongly, is off.
func (a Agent) Level(key string) Level {
	l := a.Levels[key]
	switch {
	case l.rank() <= 0:
		return Off
	case a.NoPasskey:
		return Free
	}
	return l
}

// set is the level as the file has it, also while NoPasskey overrides it.
func (a Agent) set(key string) Level { return Levels[max(0, a.Levels[key].rank())] }

// Choice the settings of an agent amount to; empty: none of them, settings of its own.
func (a Agent) Choice() string {
	for _, c := range Choices {
		if !a.NoPasskey && a.OneApproval == c.OneApproval && !slices.ContainsFunc(Toolsets, func(t Toolset) bool { return a.set(t.Key) != c.Levels[t.Key] }) {
			return c.Key
		}
	}
	return ""
}

func (a Agent) needsPasskey() bool {
	return slices.ContainsFunc(Toolsets, func(t Toolset) bool { l := a.Level(t.Key); return l != Off && l != Free })
}

// Error is a refusal in words. Text is for the owner (German); Agent, if set, is what the agent gets instead.
type Error struct {
	Text  string
	Agent string
	Field string
	Note  string // what the owner told the agent when declining, word for word
}

func (e *Error) Error() string { return lang.Word(e.Text) }

// Config of the service. Everything but Dir and Origin may stay empty.
type Config struct {
	Dir     string // the data folder
	Origin  string // the page the passkeys belong to, with its port: http://localhost:4780
	KeyName string // what the passkey is called in the password manager (default: Mail-Tools)
	Notify  func(Notice)
	Now     func() time.Time // without the monotonic part, so that an unlock also ends while the computer sleeps

	Wait      time.Duration // how long a call waits for the approval
	Keep      time.Duration // how long an approval that came later stays valid for its request
	KeepOpen  time.Duration // how long a request can be answered
	SignFor   time.Duration // how long a signature may take
	NotifyGap time.Duration // no second notification within this time; what came meanwhile is in the next one
	Settle    time.Duration // a notification waits this long, because agents often ask for several things at once
}

// Notice is what the owner should see outside the page: all open requests in one. With Open 0 there are none any more, and the one shown
// before can go.
type Notice struct {
	Title, Text string
	Open        int
}

type Service struct {
	c  Config
	mu sync.Mutex // the files and everything below

	unlocked map[string]map[string]map[string]time.Time // agent -> toolset -> mailbox -> approved at
	kept     map[string]approval                        // requests answered after the call had stopped waiting: approved once, or declined with a note
	requests []*request
	pending  map[string]*pending // signatures asked for

	noticeMu sync.Mutex  // one notice after the other; taken before mu
	notified time.Time   // the last one
	shown    bool        // it names requests, and nobody has taken it back
	notice   *time.Timer // the next one

	log callLog
}

func New(c Config) *Service {
	def := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	def(&c.Wait, 3*time.Minute)
	def(&c.Keep, 15*time.Minute)
	def(&c.KeepOpen, 30*time.Minute)
	def(&c.SignFor, 2*time.Minute)
	def(&c.NotifyGap, 20*time.Second)
	def(&c.Settle, time.Second)
	if c.Now == nil {
		c.Now = func() time.Time { return time.Now().Round(0) }
	}
	if c.KeyName == "" {
		c.KeyName = "Mail-Tools"
	}
	return &Service{c: c, unlocked: map[string]map[string]map[string]time.Time{}, kept: map[string]approval{}, pending: map[string]*pending{},
		log: callLog{file: filepath.Join(c.Dir, "agents-log.jsonl")}}
}

// --- agents.json. Read again every time: what counts is the file. One that cannot be read lets nobody in.

type agentsFile struct {
	Enabled      bool              `json:"enabled"`
	Note         string            `json:"note,omitempty"`         // what every agent is told about the accounts, in the owner's words
	AccountNotes map[string]string `json:"accountNotes,omitempty"` // account -> what it is for, for the agents that may use it
	Agents       []Agent           `json:"agents"`
}

func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), v)
	}
	if err != nil {
		return &Error{Text: lang.T("%s lässt sich nicht lesen, solange kommt kein Agent herein: %v", file, err),
			Agent: "Access for agents is broken in Mail-Tools. The user finds out more under Einstellungen > Agenten."}
	}
	return nil
}

func writeJSON(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (s *Service) agentsPath() string { return filepath.Join(s.c.Dir, "agents.json") }

func (s *Service) read() (agentsFile, error) {
	var f agentsFile
	err := readJSON(s.agentsPath(), &f)
	return f, err
}

func (s *Service) write(f agentsFile) error {
	if f.Agents == nil {
		f.Agents = []Agent{}
	}
	return writeJSON(s.agentsPath(), f)
}

func newID() string {
	b := make([]byte, 9)
	rand.Read(b)
	return hex.EncodeToString(b)
}

const tokenPrefix = "mta_" // Mail-Tools agent

func newToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return tokenPrefix + hex.EncodeToString(b)
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Enabled: is access for agents switched on?
func (s *Service) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	return err == nil && f.Enabled
}

// SetEnabled is the switch. Off ends all unlocks and open requests; on asks for nothing.
func (s *Service) SetEnabled(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err != nil {
		return err
	}
	if !on {
		s.forget("", errOff)
	}
	if f.Enabled == on {
		return nil
	}
	f.Enabled = on
	return s.write(f)
}

// Characters of what the owner tells agents: it goes into every session of theirs.
const (
	noteMax        = 500
	accountNoteMax = 80
)

// note checks a text of the owner for agents.
func note(text string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > noteMax {
		return "", &Error{Text: lang.T("Der Hinweis darf höchstens %d Zeichen haben.", noteMax), Field: "note"}
	}
	return text, nil
}

// AccountField names the field of an account's note in an Error.
func AccountField(account string) string { return "note:" + account }

// SetNotes keeps what agents are told about the accounts: all of them the general text (nil leaves it as it is), and what each account is
// for (one that is not named keeps its note, an empty one loses it). It opens nothing, so it needs no passkey.
func (s *Service) SetNotes(general *string, accounts map[string]string) error {
	texts := map[string]string{}
	for k, text := range accounts {
		text = strings.Join(strings.Fields(text), " ")
		if utf8.RuneCountInString(text) > accountNoteMax {
			return &Error{Text: lang.T("Der Hinweis darf höchstens %d Zeichen haben.", accountNoteMax), Field: AccountField(k)}
		}
		texts[k] = text
	}
	if general != nil {
		text, err := note(*general)
		if err != nil {
			return err
		}
		general = &text
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err != nil {
		return err
	}
	if general != nil {
		f.Note = *general
	}
	if f.AccountNotes == nil {
		f.AccountNotes = map[string]string{}
	}
	maps.Copy(f.AccountNotes, texts)
	maps.DeleteFunc(f.AccountNotes, func(_, text string) bool { return text == "" })
	return s.write(f)
}

// Notes of the owner about the accounts: the general one, and by account; nothing while the access is off. An agent may only be given
// those of its own accounts.
func (s *Service) Notes() (general string, accounts map[string]string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err != nil || !f.Enabled {
		return "", nil, false
	}
	return f.Note, f.AccountNotes, true
}

// Authenticate finds the agent of a token.
func (s *Service) Authenticate(token string) (Agent, bool) {
	if !strings.HasPrefix(token, tokenPrefix) {
		return Agent{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err != nil {
		return Agent{}, false
	}
	h := []byte(hashToken(token))
	at := -1
	for i, a := range f.Agents {
		if subtle.ConstantTimeCompare(h, []byte(a.TokenHash)) == 1 {
			at = i
		}
	}
	if at < 0 {
		return Agent{}, false
	}
	if a := &f.Agents[at]; a.ConnectedAt == "" {
		a.ConnectedAt = s.c.Now().UTC().Format(time.RFC3339)
		s.write(f) // only for the page: if it fails, the next call tries again
	}
	return f.Agents[at], true
}

// Change is what the page changes of an agent; nil leaves it as it is.
type Change struct {
	Name      *string          `json:"name"`
	Accounts  *[]string        `json:"accounts"`
	Choice    *string          `json:"choice"` // sets all levels, and the passkey on
	NoPasskey *bool            `json:"noPasskey"`
	Levels    map[string]Level `json:"levels"` // single ones; reading and changes are approved apart then
}

// Outcome of something that may need a signature: then Signature is set and nothing has happened yet.
type Outcome struct {
	Value     any
	Signature *Signature
}

// NewAgent is the answer to Add. The token is in it once and nowhere else.
type NewAgent struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

// apply checks a change and says whether it loosens anything.
func (c Change) apply(a Agent) (Agent, bool, error) {
	loosens, before := false, a
	if c.Name != nil {
		n := strings.Join(strings.Fields(*c.Name), " ")
		if n == "" {
			return a, false, &Error{Text: lang.T("Bitte einen Namen eingeben."), Field: "name"}
		}
		if utf8.RuneCountInString(n) > 40 {
			return a, false, &Error{Text: lang.T("Der Name darf höchstens 40 Zeichen haben."), Field: "name"}
		}
		a.Name = n
	}
	if c.Accounts != nil {
		list := slices.Compact(slices.Sorted(slices.Values(*c.Accounts)))
		if len(list) == 0 {
			return a, false, &Error{Text: lang.T("Bitte mindestens ein Postfach wählen."), Field: "accounts"}
		}
		for _, k := range list {
			loosens = loosens || !slices.Contains(a.Accounts, k)
		}
		a.Accounts = list
	}
	a.Levels = maps.Clone(a.Levels)
	if a.Levels == nil {
		a.Levels = map[string]Level{}
	}
	if c.Choice != nil {
		x, ok := choice(*c.Choice)
		if !ok {
			return a, false, &Error{Text: lang.T("Diese Auswahl gibt es nicht.")}
		}
		maps.Copy(a.Levels, x.Levels)
		a.NoPasskey, a.OneApproval = false, x.OneApproval
	}
	if c.NoPasskey != nil {
		a.NoPasskey = *c.NoPasskey
	}
	for k, l := range c.Levels {
		if _, ok := toolset(k); !ok || l.rank() < 0 {
			return a, false, &Error{Text: lang.T("Diese Stufe gibt es nicht.")}
		}
		a.Levels[k], a.OneApproval = l, false
	}
	loosens = loosens || a.NoPasskey && !before.NoPasskey || a.OneApproval && !before.OneApproval ||
		slices.ContainsFunc(Toolsets, func(t Toolset) bool { return a.set(t.Key).rank() > before.set(t.Key).rank() })
	return a, loosens, nil
}

func nameTaken(f agentsFile, a Agent) error {
	if slices.ContainsFunc(f.Agents, func(b Agent) bool { return b.ID != a.ID && strings.EqualFold(b.Name, a.Name) }) {
		return &Error{Text: lang.T("So heißt schon ein Agent."), Field: "name"}
	}
	return nil
}

// Add makes an agent. Without a choice it starts from the recommended one, for the levels it does not name.
func (s *Service) Add(c Change) (Outcome, error) {
	if c.Name == nil {
		c.Name = new(string)
	}
	if c.Accounts == nil {
		c.Accounts = &[]string{}
	}
	if c.Choice == nil {
		c.Choice = new(string)
		*c.Choice = recommended()
	}
	a, _, err := c.apply(Agent{})
	if err != nil {
		return Outcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err == nil {
		err = nameTaken(f, a)
	}
	if err != nil {
		return Outcome{}, err
	}
	return s.signed(true, nil, func() (any, error) {
		f, err := s.read()
		if err == nil {
			err = nameTaken(f, a)
		}
		if err != nil {
			return nil, err
		}
		token := newToken()
		a.ID, a.TokenHash, a.CreatedAt = newID(), hashToken(token), s.c.Now().UTC().Format(time.RFC3339)
		f.Agents = append(f.Agents, a)
		return NewAgent{a.ID, token}, s.write(f)
	})
}

var errGone = &Error{Text: "Diesen Agenten gibt es nicht mehr. Seite neu laden."}

// Update changes an agent.
func (s *Service) Update(id string, c Change) (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	step := func(save bool) (loosens bool, err error) {
		f, err := s.read()
		if err != nil {
			return false, err
		}
		i := slices.IndexFunc(f.Agents, func(a Agent) bool { return a.ID == id })
		if i < 0 {
			return false, errGone
		}
		before := f.Agents[i]
		after, loosens, err := c.apply(before)
		if err == nil {
			err = nameTaken(f, after)
		}
		if err != nil || !save {
			return loosens, err
		}
		f.Agents[i] = after
		if err := s.write(f); err != nil {
			return loosens, err
		}
		s.settle(before, after)
		return loosens, nil
	}
	loosens, err := step(false)
	if err != nil {
		return Outcome{}, err
	}
	return s.signed(loosens, nil, func() (any, error) {
		_, err := step(true)
		return nil, err
	})
}

// Renew gives an agent a new token, for a command that was lost before it was used. The former token opens nothing any more.
func (s *Service) Renew(id string) (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	find := func() (agentsFile, int, error) {
		f, err := s.read()
		i := slices.IndexFunc(f.Agents, func(a Agent) bool { return a.ID == id })
		if err == nil && i < 0 {
			err = errGone
		}
		return f, i, err
	}
	if _, _, err := find(); err != nil {
		return Outcome{}, err
	}
	return s.signed(true, nil, func() (any, error) {
		f, i, err := find()
		if err != nil {
			return nil, err
		}
		token := newToken()
		f.Agents[i].TokenHash, f.Agents[i].ConnectedAt = hashToken(token), ""
		if err := s.write(f); err != nil {
			return nil, err
		}
		s.forget(id, errChanged)
		return NewAgent{id, token}, nil
	})
}

// settle ends what no longer fits after a change: an unlock never becomes longer than what was approved, and requests for a
// toolset that is off now are gone. Under s.mu.
func (s *Service) settle(before, after Agent) {
	for _, t := range Toolsets {
		old, now := before.Level(t.Key), after.Level(t.Key)
		if old == now {
			continue
		}
		maps.DeleteFunc(s.unlocked[after.ID][t.Key], func(_ string, at time.Time) bool {
			return !s.open(old, at) || !now.timed() || now.rank() > old.rank()
		})
		if now == Off || now == Free { // nothing left to answer; a waiting call looks again
			s.close(func(r *request) bool { return r.call.Agent.ID == after.ID && r.call.Toolset == t.Key }, errChanged)
		}
	}
	if !slices.Equal(before.Accounts, after.Accounts) { // what an open request shows may no longer be true
		s.close(func(r *request) bool { return r.call.Agent.ID == after.ID }, errChanged)
		s.dropKept(after.ID)
		for _, open := range s.unlocked[after.ID] { // a mailbox taken from it asks again, should it come back
			maps.DeleteFunc(open, func(k string, _ time.Time) bool { return !slices.Contains(after.Accounts, k) })
		}
	}
}

// Remove cuts an agent off at once.
func (s *Service) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.read()
	if err != nil {
		return err
	}
	n := len(f.Agents)
	f.Agents = slices.DeleteFunc(f.Agents, func(a Agent) bool { return a.ID == id })
	if len(f.Agents) == n {
		return errGone
	}
	if err := s.write(f); err != nil {
		return err
	}
	s.forget(id, errRemoved)
	return nil
}

// Lock ends the free time of an agent; its next call asks again.
func (s *Service) Lock(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.unlocked, id)
	s.dropKept(id)
}

// forget drops everything held in memory for an agent (empty: for all). Under s.mu.
func (s *Service) forget(id string, why *Error) {
	if id == "" {
		clear(s.unlocked)
	}
	delete(s.unlocked, id)
	s.dropKept(id)
	s.close(func(r *request) bool { return id == "" || r.call.Agent.ID == id }, why)
}

func (s *Service) dropKept(id string) {
	maps.DeleteFunc(s.kept, func(_ string, a approval) bool { return id == "" || a.agent == id })
}

// --- What the page shows

type ToolsetState struct {
	Key   string     `json:"key"`
	Level Level      `json:"level"`          // as set, also while NoPasskey overrides it
	Free  []FreeTime `json:"free,omitempty"` // approved and still free, those that end last first
}

// FreeTime of a toolset. Mailboxes approved at different times have one each.
type FreeTime struct {
	Accounts []string `json:"accounts"`
	Until    string   `json:"until,omitempty"` // empty: until Mail-Tools closes
}

// freeTimes of a toolset. Under s.mu.
func (s *Service) freeTimes(a Agent, toolset string) []FreeTime {
	out, l := []FreeTime{}, a.Level(toolset)
	for _, k := range a.Accounts {
		if !s.free(a, toolset, []string{k}) {
			continue
		}
		until := ""
		if u := l.until(s.unlocked[a.ID][toolset][k]); !u.IsZero() {
			until = u.UTC().Format(time.RFC3339)
		}
		i := slices.IndexFunc(out, func(f FreeTime) bool { return f.Until == until })
		if i < 0 {
			i, out = len(out), append(out, FreeTime{Until: until})
		}
		out[i].Accounts = append(out[i].Accounts, k)
	}
	slices.SortStableFunc(out, func(x, y FreeTime) int { return strings.Compare(y.Until, x.Until) })
	return out
}

type AgentState struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	CreatedAt string         `json:"createdAt"`
	Accounts  []string       `json:"accounts"`
	Choice    string         `json:"choice"` // empty: settings of its own
	NoPasskey bool           `json:"noPasskey"`
	Apart     bool           `json:"apart,omitempty"` // reading and changes each ask for an approval of their own
	Toolsets  []ToolsetState `json:"toolsets"`
	LastCall  string         `json:"lastCall,omitempty"`
	Blocked   bool           `json:"blocked,omitempty"`   // needs a passkey, and there is none
	Connected bool           `json:"connected,omitempty"` // it has come in with its token
}

type State struct {
	Enabled      bool              `json:"enabled"`
	Note         string            `json:"note"`
	AccountNotes map[string]string `json:"accountNotes"`
	Agents       []AgentState      `json:"agents"`
	Passkeys     []KeyState        `json:"passkeys"`
	Toolsets     []Toolset         `json:"toolsets"`
	Choices      []Choice          `json:"choices"`
}

func (s *Service) State() (State, error) {
	last := s.log.last()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{AccountNotes: map[string]string{}, Agents: []AgentState{}, Passkeys: []KeyState{}, Toolsets: Toolsets, Choices: Choices}
	f, err := s.read()
	if err != nil {
		return st, err
	}
	keys, err := s.readKeys()
	if err != nil {
		return st, err
	}
	st.Enabled, st.Note = f.Enabled, f.Note
	maps.Copy(st.AccountNotes, f.AccountNotes)
	for _, k := range keys.Passkeys {
		st.Passkeys = append(st.Passkeys, KeyState{k.ID, k.Name, k.CreatedAt, k.LastUsedAt})
	}
	for _, a := range f.Agents {
		o := AgentState{ID: a.ID, Name: a.Name, CreatedAt: a.CreatedAt, Accounts: a.Accounts, Choice: a.Choice(), NoPasskey: a.NoPasskey, Apart: a.apart(), LastCall: last[a.ID],
			Blocked: len(keys.Passkeys) == 0 && a.needsPasskey(), Connected: a.ConnectedAt != "" || last[a.ID] != ""}
		for _, t := range Toolsets {
			o.Toolsets = append(o.Toolsets, ToolsetState{Key: t.Key, Level: a.set(t.Key), Free: s.freeTimes(a, t.Key)})
		}
		st.Agents = append(st.Agents, o)
	}
	return st, nil
}
