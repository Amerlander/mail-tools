package backup

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Backup-Dienst wie service.js: Zustand pro Konto (<dataDir>/<konto>_state.json) und ein Lauf (Job) gleichzeitig,
// der die gewaehlten Konten nacheinander sichert.

const (
	logMax             = 200
	tageVeraltet       = 7
	isoMillis          = "2006-01-02T15:04:05.000Z"
	abbruchAngefordert = "Abbruch angefordert: das laufende Postfach stoppt nach der aktuellen Mail, weitere Postfächer werden nicht gesichert."
)

// --- Datumshilfen (lokal, JJJJ-MM-TT)

func ymd(t time.Time) string { return t.In(time.Local).Format("2006-01-02") }

func atMidnight(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	return t, err == nil
}

func iso(t time.Time) string { return t.UTC().Format(isoMillis) }

func parseISO(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

// DeleteCutoffFor: heute vor months Monaten (0: keine Frist).
func DeleteCutoffFor(months int, now time.Time) string {
	if months == 0 {
		return ""
	}
	return ymd(now.In(time.Local).AddDate(0, -months, 0))
}

// --- Zustand

func stateFile(dataDir, name string) string { return filepath.Join(dataDir, name+"_state.json") }

// ReadState liest den Zustand eines Kontos samt "source": "state", "legacy" (nur <konto>_last_execution.txt) oder
// "kaputt" (unlesbar, mit "error"). nil: nie gesichert.
func ReadState(dataDir, name string) *jsonx.Object {
	b, err := os.ReadFile(stateFile(dataDir, name))
	if err == nil {
		v, perr := jsonx.Parse(b)
		if perr != nil {
			return jsonx.NewObject().Set("source", "kaputt").Set("error", lang.T("Zustandsdatei unlesbar: ")+perr.Error())
		}
		o := jsonx.NewObject()
		if src, ok := v.(*jsonx.Object); ok {
			for _, k := range src.Keys() {
				val, _ := src.Get(k)
				o.Set(k, val)
			}
		}
		return o.Set("source", "state")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return jsonx.NewObject().Set("source", "kaputt").Set("error", lang.T("Zustandsdatei unlesbar: ")+err.Error())
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, name+"_last_execution.txt")); err == nil {
		if t, ok := parseJSDate(jsonx.TrimSpace(string(b))); ok {
			return jsonx.NewObject().Set("source", "legacy").Set("lastRunAt", iso(t)).Set("lastRunStatus", "unbekannt")
		}
	}
	return nil
}

// parseJSDate fuer die Zeitstempel der alten Textdatei (ISO, wie Node sie schrieb).
func parseJSDate(s string) (time.Time, bool) {
	if t, ok := parseISO(s); ok {
		return t, true
	}
	for _, f := range []string{"2006-01-02T15:04:05.000", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			if f == "2006-01-02" {
				t, _ = time.Parse(f, s) // nur Datum: UTC wie Date.parse
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func writeState(dataDir, name string, state *jsonx.Object) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	file := stateFile(dataDir, name)
	b, err := jsonx.Stringify(state)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// Run ist das Ergebnis eines Laufs fuer ein Konto.
type Run struct {
	StartedAt  string  `json:"startedAt"`
	Found      int     `json:"found"`
	Saved      int     `json:"saved"` // are in the backup now
	New        int     `json:"-"`     // of these, written by this run
	Duplicates int     `json:"duplicates"`
	Loaded     int     `json:"loaded"`   // loaded whole, the others were saved already by their header lines
	Followed   int     `json:"followed"` // moved in the backup, because they lie elsewhere on the server (look.go)
	Filed      int     `json:"filed"`    // new ones moved in the backup by the rules (filing.go)
	Status     string  `json:"status"`   // ok, abgebrochen, fehler
	Error      *string `json:"error"`
	FinishedAt string  `json:"finishedAt"`

	Match *MatchResult `json:"-"` // nil: the run did not match everything
	Clear *Cleared     `json:"-"` // what the deletion period did; nil: there is none, or it was not its turn

	first bool  // there was no mail in the backup
	cause error // behind Error, if the mail server had it (Cause)
}

// Cause is the error of the mail server behind Error, nil if there was none.
func (r Run) Cause() error { return r.cause }

func strOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// NextState wie nextState: neuer Zustand aus dem alten und dem Ergebnis eines Laufs (ohne "source"). The version before the marks of sync.go still
// reads it: it searches from "coveredUntil" on. Its "lastRange" went, as there is no period any more. "deletedBefore" is what a version before clear.go
// deleted without writing it down, and stays as it left it.
func NextState(prev *jsonx.Object, run Run) *jsonx.Object {
	s := jsonx.NewObject()
	if src := prev.Str("source"); prev != nil && src != "legacy" && src != "kaputt" {
		for _, k := range prev.Keys() {
			if k != "source" && k != "lastRange" {
				v, _ := prev.Get(k)
				s.Set(k, v)
			}
		}
	}
	prevCovered := s.Str("coveredUntil")
	s.Set("lastRunAt", run.StartedAt).Set("lastRunFinishedAt", run.FinishedAt).Set("lastRunStatus", run.Status).
		Set("found", run.Found).Set("saved", run.Saved).Set("unsaved", max(0, run.Found-run.Saved)).Set("duplicates", run.Duplicates).
		Set("error", strOrNil(run.Error))
	if run.Status != "ok" {
		return s
	}
	s.Set("lastSuccessAt", run.FinishedAt)
	// gesichert bis: every run looks at all that is new since the last one, so there is no gap before it. Mails, die nicht gespeichert werden
	// konnten, duerfen nicht als gesichert gelten: "gesichert bis" bleibt dann stehen, der naechste Lauf holt sie erneut.
	if run.Found <= run.Saved && run.StartedAt > prevCovered {
		s.Set("coveredUntil", run.StartedAt)
	}
	return s
}

// anzeige: Zustand eines Kontos fuer die Oberflaeche (relative Zeiten rechnet die Oberflaeche).
func anzeige(state *jsonx.Object, now time.Time) string {
	if state == nil {
		return "nie"
	}
	if src := state.Str("source"); src == "legacy" || src == "kaputt" {
		return "unsicher"
	}
	last := state.Str("lastSuccessAt")
	if last == "" {
		if state.Str("lastRunStatus") == "fehler" {
			return "fehler"
		}
		return "nie"
	}
	if state.Str("lastRunStatus") == "fehler" {
		return "fehler"
	}
	if t, ok := parseISO(last); ok && now.Sub(t) > tageVeraltet*24*time.Hour {
		return "veraltet"
	}
	return "aktuell"
}

// --- Dienst

// Vault: was der Dienst vom Tresor braucht.
type Vault interface {
	Missing(names []string) ([]string, error)
	Get(account string) (string, bool, error)
}

// StatusError ist ein Fehler mit HTTP-Status (400, 409).
type StatusError struct {
	Status int
	Msg    string
}

func (e *StatusError) Error() string { return lang.Word(e.Msg) }

// Config des Dienstes. Fetch, Connect und Now sind fuer Tests austauschbar.
type Config struct {
	DataDir  func() (home.DataDir, error)
	Accounts func() ([]accounts.Account, error)
	Vault    Vault
	StateDir string // of the sorter: its log of the moves names folders too ("": not asked)
	IMAP     imapx.Options
	Now      func() time.Time
	Fetch    func(ctx context.Context, o FetchOptions) (*FetchResult, error)
	// Connect: for saving the mails, only for reading
	Connect func(ctx context.Context, imap accounts.Imap, password string) (Client, error)
	// Dial: access is imapx.Delete for the deletion period (clear.go). For the full match the connection only reads
	Dial func(ctx context.Context, imap accounts.Imap, password string, access imapx.Access) (*imapx.Conn, error)
	// ImagesFile (ImagesFileName) in the data folder says whether the backup loads images from the internet (images.go; empty: never). Images loads
	// them (nil: over HTTP, from addresses on the internet only)
	ImagesFile string
	Images     ImageFetcher
	Upkeep     *Upkeep // the second copy, asked before a mail that is only there is deleted from the server (nil: none is)
}

// Service ist der Backup-Dienst.
type Service struct {
	c Config

	mu     sync.Mutex
	job    *Job
	cancel context.CancelFunc
	done   chan struct{}
}

// New liefert den Dienst.
func New(c Config) *Service {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Fetch == nil {
		c.Fetch = FetchAndBackup
	}
	if c.Connect == nil {
		c.Connect = func(ctx context.Context, k accounts.Imap, password string) (Client, error) {
			cred, o := imapx.Credentials{Host: k.Host, Port: k.Port, User: k.User, Password: password}, c.IMAP
			o.Access = 0
			return Connect(ctx, cred, o, nil)
		}
	}
	if c.Dial == nil {
		c.Dial = func(ctx context.Context, k accounts.Imap, password string, access imapx.Access) (*imapx.Conn, error) {
			o := c.IMAP
			o.Access = access
			return imapx.Dial(ctx, imapx.Credentials{Host: k.Host, Port: k.Port, User: k.User, Password: password}, o)
		}
	}
	return &Service{c: c}
}

// DataDir: der Backup-Ordner.
func (s *Service) DataDir() (home.DataDir, error) { return s.c.DataDir() }

// BackupAccounts: the accounts that are not paused.
func (s *Service) BackupAccounts() ([]accounts.Account, error) {
	list, err := s.c.Accounts()
	if err != nil {
		return nil, err
	}
	var out []accounts.Account
	for _, k := range list {
		if k.Backup.Enabled {
			out = append(out, k)
		}
	}
	return out, nil
}

func get(o *jsonx.Object, k string) any {
	v, _ := o.Get(k)
	return v
}

// AccountStatus ist ein Konto in GET /api/backup/status.
type AccountStatus struct {
	Name          string `json:"name"`
	Label         string `json:"label"`
	User          string `json:"user"`
	Host          string `json:"host"`
	InVault       bool   `json:"inVault"`
	Anzeige       string `json:"anzeige"`
	StateSource   any    `json:"stateSource"`
	LastRunAt     any    `json:"lastRunAt"`
	LastRunStatus any    `json:"lastRunStatus"`
	LastSuccessAt any    `json:"lastSuccessAt"`
	CoveredUntil  any    `json:"coveredUntil"`
	Saved         any    `json:"saved"`
	Found         any    `json:"found"`
	Unsaved       any    `json:"unsaved"`
	Duplicates    any    `json:"duplicates"`
	Error         any    `json:"error"`
	Next          Next   `json:"next"`

	Match *AccountMatch `json:"match,omitempty"` // nil: this mailbox is not matched (Matches)
	Clear *AccountClear `json:"clear,omitempty"` // nil: it has no deletion period
}

// AccountClear: how the deletion period of an account stands (clear.go).
type AccountClear struct {
	Months int        `json:"months"`          // the one that holds
	Due    bool       `json:"due"`             // it goes with the next sync
	Waits  string     `json:"waits,omitempty"` // for an answer on the overview, before which nothing is deleted: "preview" or "missing"
	Last   ClearState `json:"last"`
}

// AccountMatch: how the full match of an account stands (match.go).
type AccountMatch struct {
	Every     accounts.MatchEvery `json:"every"`
	MatchedAt string              `json:"matchedAt,omitempty"`
	Asks      bool                `json:"asks"`           // the next one shows first what it would move
	Once      bool                `json:"once,omitempty"` // it is offered after „Backup sortieren“, whatever Every says
	Preview   *MatchPreview       `json:"preview,omitempty"`
	Missing   *MatchMissing       `json:"missing,omitempty"`
	TriedAt   string              `json:"triedAt,omitempty"` // the last one failed then, or was cancelled (Error is empty)
	Error     string              `json:"error,omitempty"`
}

// Next: what the next run looks at.
type Next struct {
	Full bool `json:"full"` // at the header lines of all mails: there are no marks yet (sync.go)
}

// Status ist GET /api/backup/status.
type Status struct {
	DataDir       string          `json:"dataDir"`
	DataDirSource string          `json:"dataDirSource"`
	Accounts      []AccountStatus `json:"accounts"`
	Running       bool            `json:"running"`
}

func orZero(v any) any {
	if v == nil {
		return 0
	}
	return v
}

// GetStatus wie getStatus.
func (s *Service) GetStatus() (*Status, error) {
	dd, err := s.c.DataDir()
	if err != nil {
		return nil, err
	}
	list, err := s.BackupAccounts()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(list))
	for i, k := range list {
		names[i] = k.Name
	}
	missing, err := s.c.Vault.Missing(names)
	if err != nil {
		return nil, err
	}
	now := s.c.Now()
	out := &Status{DataDir: dd.Path, DataDirSource: dd.Source, Accounts: []AccountStatus{}, Running: s.IsRunning()}
	for _, k := range list {
		state := ReadState(dd.Path, k.Name)
		var st *jsonx.Object // nur ein echter Zustand
		if state.Str("source") == "state" {
			st = state
		}
		a := AccountStatus{Name: k.Name, Label: k.Label, User: k.Imap.User, Host: k.Imap.Host, InVault: !slices.Contains(missing, k.Name),
			Anzeige: anzeige(state, now), StateSource: get(state, "source"), LastRunAt: get(state, "lastRunAt"),
			LastRunStatus: get(state, "lastRunStatus"), LastSuccessAt: get(st, "lastSuccessAt"), CoveredUntil: get(st, "coveredUntil"),
			Saved: get(st, "saved"), Found: get(st, "found"), Unsaved: orZero(get(st, "unsaved")), Duplicates: orZero(get(st, "duplicates")),
			Error: get(state, "error"), Next: Next{Full: readSync(dd.Path, k.Name, k.Imap) == nil}}
		m, err := ReadMatch(dd.Path, k)
		if clears(k) {
			a.Clear = &AccountClear{Months: k.Backup.ServerMonths, Due: m.clearDue(k, now), Waits: m.waits(k), Last: m.Clear}
			if err != nil {
				a.Clear.Last.Error = err.Error()
			}
		}
		if s.c.StateDir != "" && Matches(k) {
			a.Match = &AccountMatch{Every: k.Backup.Match, MatchedAt: m.MatchedAt, Asks: !m.Moves, Once: m.Once, Preview: m.Preview, Missing: m.Missing, TriedAt: m.TriedAt, Error: m.Error}
			if err != nil {
				a.Match.Error = err.Error()
			}
		}
		out.Accounts = append(out.Accounts, a)
	}
	return out, nil
}

// AccountOptions fuer BackupAccount.
type AccountOptions struct {
	Mode         string // inkrementell (Standard, only what is new in a folder) oder voll (the full match after that; where there is none, every mail)
	Password     string
	Events       Events
	RebuildIndex bool
	Spam         func(account string) (SpamCheck, error) // RunOptions.Spam
	Filing       FilingRules                             // RunOptions.Filing
}

func errorText(err error, k accounts.Imap) string {
	text := imapx.Fehlertext(err, k.Host, k.Port)
	if strings.HasPrefix(text, lang.T("Verbindung fehlgeschlagen: ")) {
		text = err.Error()
	}
	var ie *imap.Error
	if errors.As(err, &ie) && ie.Text != "" && !strings.Contains(text, ie.Text) {
		text += " | " + ie.Text
	}
	return text
}

// BackupAccount backs an account up. A run with mode "voll" matches everything after that (match.go), and only then the deletion period has its turn
// (clear.go): every mail has its place by then, and what vanished before is not taken for what this run deletes.
func (s *Service) BackupAccount(ctx context.Context, k accounts.Account, o AccountOptions) Run {
	dd, err := s.c.DataDir()
	if err != nil || s.c.StateDir == "" {
		return s.fetchAccount(ctx, k, o)
	}
	run, why := s.saveAndMatch(ctx, dd.Path, k, o)
	switch {
	case o.Mode != "voll" || run.Status != "ok":
	case why != "" && clears(k):
		run.Clear = &Cleared{Before: DeleteCutoffFor(k.Backup.ServerMonths, s.c.Now()), Error: why}
		o.Events.log(lang.T("Auf dem Server wurde nichts gelöscht: ") + why)
		if run.Match.done { // only some moves failed, and the state of the match does not say so
			if err := changeMatch(dd.Path, k, func(m *MatchState) { m.Clear.TriedAt, m.Clear.Error = isoNow(), why }); err != nil {
				o.Events.log(lang.T("Zustand nicht gespeichert: ") + err.Error())
			}
		}
	case why == "":
		if run.Clear = s.clear(ctx, dd.Path, k, o); ctx.Err() != nil {
			run.Status = "abgebrochen"
		}
	}
	if run.Status == "ok" {
		if s.passFor(ctx, dd.Path, k, o); ctx.Err() != nil {
			run.Status = "abgebrochen"
		}
	}
	return run
}

// Known: the mailbox was looked through once, so saving what is new takes seconds and not hours.
func (s *Service) Known(k accounts.Account) bool {
	dd, err := s.c.DataDir()
	return err == nil && k.Backup.Enabled && readSync(dd.Path, k.Name, k.Imap) != nil
}

// SaveNew saves what is new in a mailbox that is Known, and nothing else: no full match, no deletion period. It is no Job, so nobody sees it run; the
// caller keeps everything else away from the backup meanwhile.
func (s *Service) SaveNew(ctx context.Context, k accounts.Account, o AccountOptions) Run {
	o.Mode = "inkrementell"
	return s.fetchAccount(ctx, k, o)
}

// saveAndMatch: why says what keeps the deletion period from following it ("": nothing).
func (s *Service) saveAndMatch(ctx context.Context, dataDir string, k accounts.Account, o AccountOptions) (run Run, why string) {
	if !Matches(k) {
		return s.fetchAccount(ctx, k, o), ""
	}
	fast := o
	fast.Mode = "inkrementell"
	run = s.fetchAccount(ctx, k, fast)
	first := run.first && run.Status == "ok" && run.Found <= run.Saved
	if first { // the first backup saw everything
		if err := changeMatch(dataDir, k, func(m *MatchState) { m.matched(); m.Baseline = m.MatchedAt }); err != nil {
			o.Events.log(lang.T("Zustand nicht gespeichert: ") + err.Error())
		}
	}
	if o.Mode != "voll" || run.Status != "ok" {
		return run, ""
	}
	run.Match = &MatchResult{done: true}
	if !first {
		fast.RebuildIndex = false
		run.Match = s.match(ctx, dataDir, k, o, func() Run {
			r := s.fetchAccount(ctx, k, fast)
			run.add(r)
			return r
		})
	}
	if ctx.Err() != nil {
		run.Status = "abgebrochen"
	}
	return run, run.Match.blocks()
}

// add the numbers of another look at the same mailbox
func (r *Run) add(o Run) {
	r.Found += o.Found
	r.Saved += o.Saved
	r.New += o.New
	r.Duplicates += o.Duplicates
	r.Loaded += o.Loaded
	r.Followed += o.Followed
}

// fetchAccount sichert ein Konto und schreibt den Zustand. Gibt keinen Fehler zurueck, das Ergebnis traegt ihn.
// Duplikat-Index: <dataDir>/<konto>_index.jsonl (fehlt er, wird er aus den vorhandenen .eml aufgebaut).
func (s *Service) fetchAccount(ctx context.Context, k accounts.Account, o AccountOptions) Run {
	dd, err := s.c.DataDir()
	now := s.c.Now()
	run := Run{StartedAt: iso(now), Status: "ok"}
	if err != nil {
		msg := err.Error()
		run.Status, run.Error, run.FinishedAt = "fehler", &msg, iso(now)
		return run
	}
	dataDir := dd.Path
	prev := ReadState(dataDir, k.Name)
	looks := Looks{Marks: readSync(dataDir, k.Name, k.Imap), Whole: o.Mode == "voll"}
	if prev.Str("source") == "state" {
		looks.Since = followSince(prev)
	}
	root := filepath.Join(dataDir, k.Name)
	var res *FetchResult
	fail := func(msg string) {
		if ctx.Err() != nil {
			run.Status = "abgebrochen"
			return
		}
		run.Status, run.Error = "fehler", &msg
	}
	func() {
		if err := os.MkdirAll(root, 0o755); err != nil {
			fail(err.Error())
			return
		}
		index, err := OpenIndex(ctx, IndexFileFor(dataDir, k.Name), root, o.Events.Log, o.RebuildIndex)
		if err != nil {
			fail(lang.T("Index der Sicherungen nicht lesbar/aufbaubar: ") + err.Error())
			return
		}
		if ctx.Err() != nil {
			run.Status = "abgebrochen"
			return
		}
		looks.Whole = looks.Whole || index.rebuilt
		run.first = index.Size() == 0
		cold, err := loadCold(dataDir, k.Name)
		if err == nil {
			err = index.AdoptCold(cold)
		}
		if err != nil {
			fail(lang.T("Es ist nicht lesbar, welche Mails nur in der zweiten Kopie liegen: ") + err.Error())
			return
		}
		var l *look
		if s.c.StateDir != "" { // what a run moved since goes along first, or the mails would be looked for where they are no longer
			f, err := Follow{DataDir: dataDir, StateDir: s.c.StateDir, Account: k.Name, index: index}.Run()
			if err != nil {
				o.Events.log(lang.T("Das Backup ist den Verschiebungen auf dem Server nicht gefolgt, die nächste Sicherung versucht es noch einmal: ") + err.Error())
			} else if f.Moved > 0 {
				o.Events.log(lang.T("Verschobene Mails auch im Backup verschoben: %d.", f.Moved))
			}
			if err == nil { // else the runs come first, and a look at the server has to wait for them
				if l = newLook(dataDir, s.c.StateDir, k.Name, index); l != nil {
					l.unsorted, l.still = !k.Sorter.Enabled, k.FilesBackup()
				}
			}
		}
		var files *filer
		if !k.FilesBackup() { // what was still to be filed stays where it is
			os.Remove(UnfiledFileFor(dataDir, k.Name))
		} else if o.Filing != nil {
			files = &filer{dataDir: dataDir, stateDir: s.c.StateDir, account: k, root: root, rules: o.Filing, events: o.Events}
			defer files.close()
		}
		index.ReadCold = s.c.Upkeep.coldReader(k.Name)
		states := &StateLog{File: StatesFileFor(dataDir, k.Name)}
		defer states.Close()
		var saving func(string)
		if files != nil {
			saving = files.note
		}
		images, spam := s.imagesFor(k.Name, o)
		res, err = s.c.Fetch(ctx, FetchOptions{
			Connect: func(ctx context.Context) (Client, error) { return s.c.Connect(ctx, k.Imap, o.Password) },
			Looks:   looks,
			Output:  root,
			Index:   index,
			States:  states,
			OnFolders: func(list []*imap.ListData) {
				if l != nil {
					l.folders = list
				}
				j := &joining{dataDir: dataDir, account: k.Name, root: root, stateDir: s.c.StateDir, index: index, cold: cold, log: o.Events.Log}
				if exists(states.File) { // otherwise the first check makes them
					j.states = states
				}
				if err := j.run(ctx, list); err != nil && ctx.Err() == nil {
					o.Events.log(lang.T("Ordner nicht zusammengeführt, die nächste Sicherung versucht es noch einmal: ") + err.Error())
				}
			},
			Events: o.Events,
			Images: images,
			Spam:   spam,
			look:   l,
			saving: saving,
		})
		if l != nil { // also what a run saw that did not get to its end
			if err := l.remember(false); err != nil {
				o.Events.log(lang.T("Es wurde nicht vermerkt, welche Mails auf dem Server liegen: ") + err.Error())
			}
		}
		var noted error
		if l != nil {
			// The backup was empty, so it has no mail that this run did not see
			whole := run.first && looks.Marks == nil && res != nil && res.Marks != nil && !l.hidesArchive(k.Imap.Host)
			noted = l.noteThere(k, iso(now), whole)
		}
		if noted != nil {
			o.Events.log(lang.T("Es wurde nicht vermerkt, welche Mails auf dem Server liegen: ") + noted.Error())
		}
		switch {
		case ctx.Err() != nil || (res != nil && res.Aborted):
			run.Status = "abgebrochen"
		case err != nil:
			fail(errorText(err, k.Imap))
			run.cause = err
		case res != nil && res.Marks != nil && res.FollowError == "" && (l != nil || s.c.StateDir == "") && !maps.EqualFunc(res.Marks, looks.Marks, SyncMark.same):
			// Only now, or the next run would not look again at what this one saw. Without them it does, and nothing is lost
			err := errors.Join(noted, index.flush(), files.flush())
			if err == nil {
				err = writeSync(dataDir, k.Name, k.Imap, res.Marks)
			}
			if err != nil {
				o.Events.log(lang.T("Es wurde nicht vermerkt, bis wohin das Postfach gesichert ist. Die nächste Sicherung sieht dieselben Mails noch einmal durch: ") + err.Error())
			}
		}
		if files != nil && ctx.Err() == nil { // also after an error: what was saved until then
			run.Filed = files.run(ctx)
			if ctx.Err() != nil {
				run.Status = "abgebrochen"
			}
		}
	}()
	if res != nil {
		for _, st := range res.Stats {
			run.Found += st.Found
			run.Saved += st.Saved
			run.New += st.New
			run.Duplicates += st.Duplicates
		}
		run.Loaded, run.Followed = res.Loaded, res.Followed.Moved
	}
	run.FinishedAt = iso(s.c.Now())
	if err := writeState(dataDir, k.Name, NextState(prev, run)); err != nil {
		o.Events.log(lang.T("Zustand nicht gespeichert: ") + err.Error())
	}
	return run
}

// --- Lauf (Job)

// JobMail: Fortschritt im laufenden Konto.
type JobMail struct {
	Index int `json:"index"`
	Total int `json:"total"`
}

// JobCurrent: welches Konto gerade laeuft.
type JobCurrent struct {
	Account *string  `json:"account"`
	Index   int      `json:"index"`
	Total   int      `json:"total"`
	LogMsg  string   `json:"logMsg"`
	Mail    *JobMail `json:"mail"`
}

// JobAccount: Ergebnis eines Kontos im Lauf.
type JobAccount struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"` // wartet, läuft, ok, abgebrochen, fehler
	Saved      int     `json:"saved"`  // of the found ones, also what the backup had already
	New        int     `json:"-"`      // written by this run (internal/server/laeufe.go)
	Found      int     `json:"found"`
	Followed   int     `json:"followed"` // moved in the backup, because they lie elsewhere on the server
	Filed      int     `json:"filed"`    // new ones moved in the backup by the rules
	Unsaved    int     `json:"unsaved"`
	Duplicates int     `json:"duplicates"`
	Error      *string `json:"error"`

	Match *MatchResult `json:"match,omitempty"` // what the full match did (nil: there was none)
	Clear *Cleared     `json:"clear,omitempty"` // what the deletion period did (nil: there is none, or it was not its turn)
}

// Job ist der laufende oder letzte Lauf (GET /api/backup/job).
type Job struct {
	ID         string        `json:"id"`
	Kind       string        `json:"kind"`
	Status     string        `json:"status"` // running, done, cancelled, error
	Phase      string        `json:"phase"`
	Mode       string        `json:"mode"`
	StartedAt  string        `json:"startedAt"`
	FinishedAt *string       `json:"finishedAt"`
	Current    JobCurrent    `json:"current"`
	Accounts   []*JobAccount `json:"accounts"`
	Log        []string      `json:"log"`
	Error      string        `json:"error,omitempty"`
	Agent      string        `json:"agent,omitempty"`

	clears bool // it may delete old mails on a server (clear.go)
	done   chan struct{}
}

// Done is closed when the run has ended and IsRunning no longer reports it; nobody changes the job after that.
func (j *Job) Done() <-chan struct{} { return j.done }

// RunOptions fuer StartRun.
type RunOptions struct {
	Accounts     []string // nil: alle
	Mode         string
	RebuildIndex bool
	Agent        string // name of the agent that asked for it (empty: the owner or the schedule)
	// Spam gives what tells spam in the inbox of an account (SpamByRules); asked only if images are loaded, and none are if it fails
	Spam func(account string) (SpamCheck, error)
	// Filing gives the rules that file the new mails of an account with „Backup sortieren“ (filing.go; nil: they stay where they came from)
	Filing FilingRules
}

var reGmailHost = regexp.MustCompile(`(?i)(^|\.)(gmail|googlemail)\.com$`)

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// IsRunning: Laeuft gerade eine Sicherung?
func (s *Service) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil && s.job.Status == "running"
}

// Deletes: is a run under way that deletes old mails from the server?
func (s *Service) Deletes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil && s.job.Status == "running" && s.job.clears
}

// JobJSON: der Lauf als JSON (nil: noch keiner).
func (s *Service) JobJSON() json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	b, _ := json.Marshal(s.job)
	return b
}

func (s *Service) logLocked(j *Job, msg string) {
	j.Log = append(j.Log, msg)
	if len(j.Log) > logMax {
		j.Log = append([]string(nil), j.Log[len(j.Log)-logMax:]...)
	}
}

func (s *Service) logJob(j *Job, msg string) {
	s.mu.Lock()
	s.logLocked(j, msg)
	s.mu.Unlock()
}

// StartRun startet einen Lauf wie startRun (Fehler: *StatusError mit 400 oder 409).
func (s *Service) StartRun(o RunOptions) (*Job, error) {
	if o.Mode == "" {
		o.Mode = "inkrementell"
	}
	if s.IsRunning() {
		return nil, &StatusError{409, lang.T("Es läuft schon eine Sicherung.")}
	}
	if o.Mode != "inkrementell" && o.Mode != "voll" {
		return nil, &StatusError{400, lang.T("Modus nur „inkrementell“ oder „voll“.")}
	}
	alle, err := s.BackupAccounts()
	if err != nil {
		return nil, err
	}
	ziel := alle
	if o.Accounts != nil {
		var namen, unbekannt []string
		for _, n := range o.Accounts {
			if !slices.Contains(namen, n) {
				namen = append(namen, n)
			}
		}
		ziel = nil
		for _, n := range namen {
			found := false
			for _, k := range alle {
				if k.Name == n {
					found = true
				}
			}
			if !found {
				unbekannt = append(unbekannt, n)
			}
		}
		if len(namen) == 0 {
			return nil, &StatusError{400, lang.T("Kein Postfach ausgewählt.")}
		}
		if len(unbekannt) > 0 {
			return nil, &StatusError{400, lang.T("Unbekanntes oder nicht zum Sichern freigegebenes Postfach: ") + strings.Join(unbekannt, ", ")}
		}
		for _, k := range alle {
			if slices.Contains(namen, k.Name) {
				ziel = append(ziel, k)
			}
		}
	}
	if len(ziel) == 0 {
		return nil, &StatusError{400, lang.T("Nichts zu sichern: Unter „Postfächer“ sind alle pausiert.")}
	}

	now := s.c.Now()
	j := &Job{ID: newID(), Kind: "backup", Agent: o.Agent, Status: "running", Phase: "start", Mode: o.Mode, StartedAt: iso(now),
		Current: JobCurrent{Total: len(ziel)}, Log: []string{}, clears: o.Mode == "voll" && slices.ContainsFunc(ziel, clears)}
	for _, k := range ziel {
		j.Accounts = append(j.Accounts, &JobAccount{Name: k.Name, Status: "wartet"})
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	j.done = done
	s.mu.Lock()
	if s.job != nil && s.job.Status == "running" {
		s.mu.Unlock()
		cancel()
		return nil, &StatusError{409, lang.T("Es läuft schon eine Sicherung.")}
	}
	s.job, s.cancel, s.done = j, cancel, done
	s.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				s.mu.Lock()
				j.Status, j.Error = "error", fmt.Sprint(p)
				s.logLocked(j, lang.T("Fehler: ")+j.Error)
				s.mu.Unlock()
			}
			s.mu.Lock()
			if j.Status == "running" {
				j.Status = "done"
				if ctx.Err() != nil {
					j.Status = "cancelled"
				}
			}
			j.Phase = "fertig"
			f := iso(s.c.Now())
			j.FinishedAt = &f
			j.Current.Mail = nil
			s.mu.Unlock()
			cancel()
		}()
		s.runAccounts(ctx, j, ziel, o)
	}()
	return j, nil
}

func (s *Service) runAccounts(ctx context.Context, j *Job, ziel []accounts.Account, o RunOptions) {
	names := make([]string, len(ziel))
	for i, k := range ziel {
		names[i] = k.Name
	}
	fehlend, err := s.c.Vault.Missing(names)
	if err != nil {
		fehlend = nil
	}
	for i, k := range ziel {
		a := j.Accounts[i]
		set := func(fn func()) {
			s.mu.Lock()
			fn()
			s.mu.Unlock()
		}
		if ctx.Err() != nil {
			set(func() { a.Status = "abgebrochen" })
			continue
		}
		name, wer := k.Name, cmp.Or(k.Display, k.Name)
		set(func() { j.Current = JobCurrent{Account: &name, Index: i + 1, Total: len(ziel)} })
		if slices.Contains(fehlend, k.Name) {
			msg := lang.T("kein Passwort im Tresor")
			set(func() { a.Status, a.Error = "fehler", &msg })
			s.logJob(j, wer+lang.T(": übersprungen, kein Passwort im Tresor."))
			continue
		}
		set(func() { a.Status, j.Phase = "läuft", "passwort" })
		s.logJob(j, wer+lang.T(": hole das Passwort aus dem Tresor …"))
		password, _, err := s.c.Vault.Get(k.Name)
		if err == nil && password == "" {
			err = lang.Error("kein Passwort im Tresor")
		}
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "Windows-Hello-Abfrage fehlgeschlagen") {
				msg = lang.T("Windows Hello abgebrochen, Postfach nicht gesichert.")
			}
			set(func() { a.Status, a.Error = "fehler", &msg })
			s.logJob(j, wer+": "+msg)
			continue
		}
		if ctx.Err() != nil {
			set(func() { a.Status = "abgebrochen" })
			continue
		}
		set(func() { j.Phase = "sichern" })
		s.logJob(j, wer+lang.T(": sichere …"))
		ev := Events{
			Log: func(m string) {
				s.mu.Lock()
				s.logLocked(j, wer+": "+m)
				s.mu.Unlock()
			},
			Progress: func(index, total int, logMsg string) {
				s.mu.Lock()
				j.Current.Mail = &JobMail{index, total}
				j.Current.LogMsg = logMsg
				s.mu.Unlock()
			},
			Phase: func(p string) {
				s.mu.Lock()
				j.Phase, j.Current.Mail = p, nil
				s.mu.Unlock()
			},
		}
		r := s.BackupAccount(ctx, k, AccountOptions{Mode: o.Mode, Password: password, Events: ev, RebuildIndex: o.RebuildIndex, Spam: o.Spam, Filing: o.Filing})
		set(func() {
			a.Status, a.Saved, a.Found, a.Unsaved, a.Duplicates, a.Error = r.Status, r.Saved, r.Found, max(0, r.Found-r.Saved), r.Duplicates, r.Error
			a.New, a.Followed, a.Filed, a.Match, a.Clear = r.New, r.Followed, r.Filed, r.Match, r.Clear
		})
		was := map[string]string{"ok": lang.T("fertig"), "abgebrochen": lang.T("abgebrochen")}[r.Status]
		if r.Status == "fehler" {
			was = lang.T("Fehler: ") + strOr(r.Error)
		}
		zusatz := ""
		if r.Duplicates > 0 {
			zusatz = lang.T(", davon %d bereits gesichert (andere Ordner)", r.Duplicates)
		}
		if r.Followed > 0 {
			zusatz += lang.T(", %d im Backup verschoben wie im Postfach", r.Followed)
		}
		if r.Filed > 0 {
			zusatz += lang.T(", %d nach den Regeln einsortiert", r.Filed)
		}
		if r.Clear != nil && r.Clear.N > 0 {
			zusatz += lang.T(", %d vom Server gelöscht", r.Clear.N)
		}
		s.logJob(j, lang.T("%s: %s (%d von %d Mails gesichert%s).", wer, was, r.Saved, r.Found, zusatz))
	}
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Cancel bricht den laufenden Lauf ab (false: es laeuft keiner).
func (s *Service) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || s.job.Status != "running" || s.cancel == nil {
		return false
	}
	s.cancel()
	s.logLocked(s.job, lang.Word(abbruchAngefordert))
	return true
}

// Idle wartet auf das Ende des laufenden Laufs (fuer Tests).
func (s *Service) Idle() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Job liefert eine Kopie des Laufs (fuer Tests; nil: noch keiner).
func (s *Service) Job() *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	c := *s.job
	c.Log = append([]string(nil), s.job.Log...)
	c.Accounts = nil
	for _, a := range s.job.Accounts {
		x := *a
		c.Accounts = append(c.Accounts, &x)
	}
	if s.job.Current.Mail != nil {
		m := *s.job.Current.Mail
		c.Current.Mail = &m
	}
	return &c
}
