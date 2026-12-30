package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
	"mail-tools/internal/transfer"
)

// --- API: copying the mails of one account into another (internal/transfer).
// Check (reads both accounts) -> plan (where each folder goes and what is missing there; can be asked for again with another
// target folder without reading anew) -> run with the folders the owner ticked. The account the mails come from is only read.
// Jobs exclude each other with sorting, backup and restoring.

const (
	belegtTransferCheck = "Gerade werden zwei Postfächer verglichen. Bitte warten, bis das fertig ist (oder es unter „Postfächer“ abbrechen)."
	belegtTransfer      = "Gerade werden Mails in ein anderes Postfach übertragen. Bitte warten, bis das fertig ist (oder es unter „Postfächer“ abbrechen)."
	transferExpired     = "Dieser Vergleich ist abgelaufen oder schon verwendet. Bitte neu vergleichen."
	transferNameMax     = 60
	kindTransfer        = "transfer"
)

// transferJob is the running or last check or transfer (GET /api/transfer/job).
type transferJob struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`   // check, transfer
	Status     string `json:"status"` // running, done, cancelled, error
	Phase      string `json:"phase"`  // passwort, lesen, kopieren, fertig
	From       string `json:"from"`
	To         string `json:"to"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
	Error      string `json:"error,omitempty"`

	// check: how far reading each account is
	Reading *transferReading `json:"reading,omitempty"`
	// transfer
	*transfer.Result
	Following bool `json:"following,omitempty"` // new mails go along from now on (transferfollow.go)

	cancel context.CancelFunc
}

type transferReading struct {
	From transfer.Progress `json:"from"`
	To   transfer.Progress `json:"to"`
}

// transferCheck: both accounts as the last check found them. Used up by a transfer.
type transferCheck struct {
	id                   string
	checkedAt, expiresAt time.Time
	from, to             string
	fromBox, toBox       *transfer.Mailbox
	record               transfer.Record
}

type transferPlanOut struct {
	ID        string          `json:"id"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	CheckedAt time.Time       `json:"checkedAt"`
	ExpiresAt time.Time       `json:"expiresAt"`
	Folders   []*transfer.Row `json:"folders"`
}

func (s *server) transferRunning() bool {
	return s.transferJob != nil && s.transferJob.Status == "running"
}

func (s *server) transferTidy() {
	if s.transferCheck != nil && time.Now().After(s.transferCheck.expiresAt) {
		s.transferCheck = nil
	}
}

// transferCheckPost starts comparing two accounts: {from, to}.
func (s *server) transferCheckPost(w http.ResponseWriter, r *http.Request) {
	var b struct{ From, To string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	var k [2]accounts.Account
	for i, x := range []struct{ name, field string }{{b.From, "from"}, {b.To, "to"}} {
		var err error
		if k[i], err = s.Accounts.Get(x.name); err != nil {
			sendJSON(w, 400, apiError{Error: lang.T("Bitte ein eingerichtetes Postfach wählen."), Field: x.field})
			return
		}
		if missing, err := s.Vault.Missing([]string{x.name}); !envPassword() && err == nil && len(missing) > 0 {
			sendJSON(w, 400, apiError{Error: lang.T("Für %s ist kein Passwort gespeichert. Zuerst unter „Postfächer“ setzen.", k[i].Display), Field: x.field})
			return
		}
	}
	if k[0].Name == k[1].Name || strings.EqualFold(k[0].Imap.User, k[1].Imap.User) && strings.EqualFold(k[0].Imap.Host, k[1].Imap.Host) && k[0].Imap.Port == k[1].Imap.Port {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte zwei verschiedene Postfächer wählen."), Field: "to"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.belegt(); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.transferCheck = nil
	j := &transferJob{Kind: kindCheck, From: b.From, To: b.To, Reading: &transferReading{}}
	s.transferStart(j, func(ctx context.Context) error {
		from, to, err := s.transferConnect(ctx, j.From, j.To, false)
		if err != nil {
			return err
		}
		c := &transferCheck{id: newID(), from: j.From, to: j.To}
		s.transferPhase(j, "lesen")
		if c.fromBox, c.toBox, err = s.transferRead(ctx, j, from, to); err != nil {
			return err
		}
		if c.record, err = transfer.ReadRecord(s.TransferFile, c.from, c.to); err != nil {
			return err
		}
		c.checkedAt = time.Now()
		c.expiresAt = c.checkedAt.Add(planTTL)
		s.mu.Lock()
		s.transferCheck = c
		s.followChecked(c.from, c.to)
		s.mu.Unlock()
		return nil
	})
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

type connectFunc = func(context.Context) (*imapx.Conn, error)

// transferConnect fetches both passwords, which may ask the owner, and says how to connect. The account the mails come from is only read. copies: the
// other one gets mails, which every method allows.
func (s *server) transferConnect(ctx context.Context, fromName, toName string, copies bool) (from, to connectFunc, err error) {
	connect := func(name string, access imapx.Access) (connectFunc, error) {
		_, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, name, nil)
		display, o := s.kontoName(name), s.IMAP
		o.Access = access
		return func(ctx context.Context) (*imapx.Conn, error) {
			c, err := imapx.Dial(ctx, cred, o)
			if err != nil && ctx.Err() == nil {
				err = errors.New(display + ": " + imapx.Fehlertext(err, cred.Host, cred.Port))
			}
			return c, err
		}, err
	}
	var access imapx.Access
	if copies {
		access = imapx.Add
	}
	if from, err = connect(fromName, 0); err == nil {
		to, err = connect(toName, access)
	}
	if err == nil {
		err = ctx.Err()
	}
	return from, to, err
}

// transferRead reads both accounts at the same time. The first error ends both.
func (s *server) transferRead(ctx context.Context, j *transferJob, from, to connectFunc) (*transfer.Mailbox, *transfer.Mailbox, error) {
	inner, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var boxes [2]*transfer.Mailbox
	var wg sync.WaitGroup
	for i, x := range []struct {
		name    string
		connect connectFunc
	}{{j.From, from}, {j.To, to}} {
		wg.Go(func() {
			err := func() error {
				c, err := x.connect(inner)
				if err != nil {
					return err
				}
				defer c.Logout()
				boxes[i], err = transfer.Read(inner, c, func(p transfer.Progress) {
					s.mu.Lock()
					defer s.mu.Unlock()
					r := *j.Reading
					if i == 0 {
						r.From = p
					} else {
						r.To = p
					}
					j.Reading = &r
				})
				if err != nil && inner.Err() == nil {
					err = errors.New(s.kontoName(x.name) + ": " + err.Error())
				}
				return err
			}()
			if err != nil {
				stop(err) // only the first one counts
			}
		})
	}
	wg.Wait()
	return boxes[0], boxes[1], context.Cause(inner)
}

func transferOwn(own string) (string, error) {
	own = strings.TrimSpace(own)
	if utf8.RuneCountInString(own) > transferNameMax {
		return "", lang.Error("Der Name des Ordners ist zu lang.")
	}
	return own, nil
}

// transferPlan: what the last check found, for the way the mails are to be put away (?own=: everything below this folder).
func (s *server) transferPlan(w http.ResponseWriter, r *http.Request) {
	own, err := transferOwn(r.URL.Query().Get("own"))
	if err != nil {
		sendJSON(w, 400, apiError{Error: err.Error(), Field: "own"})
		return
	}
	s.mu.Lock()
	s.transferTidy()
	c := s.transferCheck
	s.mu.Unlock()
	if c == nil {
		sendJSON(w, 200, map[string]any{"plan": nil})
		return
	}
	sendJSON(w, 200, map[string]any{"plan": transferPlanOut{c.id, c.from, c.to, c.checkedAt, c.expiresAt, transfer.Plan(c.fromBox, c.toBox, own, c.record)}})
}

// transferRun copies: {id (of the check), own, gone, folders: [path in the old account, …], follow}. follow: the folders whose
// new mails are to go along afterwards, also those where nothing is missing now; without it none do.
func (s *server) transferRun(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID, Own string
		Gone    bool
		Folders []string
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
	rows := transfer.Plan(c.fromBox, c.toBox, own, c.record)
	var then *following
	if b.Follow != nil {
		if then, err = s.followNew(c, own, rows, b.Follow); err != nil {
			sendJSON(w, 400, apiError{Error: fehlertext(err)})
			return
		}
	}
	rows = slices.DeleteFunc(rows, func(r *transfer.Row) bool { return !slices.Contains(b.Folders, r.From) })
	n, bytes := transfer.Count(rows, b.Gone)
	if n == 0 {
		sendJSON(w, 400, apiError{Error: lang.T("In den gewählten Ordnern gibt es nichts zu übertragen.")})
		return
	}
	s.transferCheck = nil // afterwards the accounts look different
	j := &transferJob{Kind: kindTransfer, From: c.from, To: c.to, Result: &transfer.Result{Total: n, Bytes: bytes, Refused: []string{}}}
	s.transferStart(j, func(ctx context.Context) error {
		from, to, err := s.transferConnect(ctx, j.From, j.To, true)
		if err != nil {
			return err
		}
		s.transferPhase(j, "kopieren")
		res, err := transfer.Run(ctx, transfer.Options{From: c.fromBox, To: c.toBox, Rows: rows, Gone: b.Gone,
			RecordFile: s.TransferFile, FromName: c.from, ToName: c.to, ConnectFrom: from, ConnectTo: to,
			OnProgress: func(r transfer.Result) {
				s.mu.Lock()
				j.Result = &r
				s.mu.Unlock()
			}})
		s.mu.Lock()
		defer s.mu.Unlock()
		j.Result = res
		if err == nil && then != nil { // not after half a transfer: the owner would take the old account for finished
			then.Since = isoNow()
			err = s.followAdd(then)
			j.Following = err == nil
		}
		return err
	})
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// transferStart makes j the running job. Called under s.mu, after belegt.
func (s *server) transferStart(j *transferJob, work func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	j.ID, j.Status, j.Phase, j.StartedAt, j.cancel = newID(), "running", "passwort", isoNow(), cancel
	s.transferJob = j
	go func() {
		err := work(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case err == nil:
			j.Status = "done"
		case ctx.Err() != nil:
			j.Status = "cancelled"
		default:
			j.Status, j.Error = "error", fehlertext(err)
		}
		j.Phase, j.FinishedAt = "fertig", isoNow()
		cancel()
	}()
}

func (s *server) transferPhase(j *transferJob, name string) {
	s.mu.Lock()
	j.Phase = name
	s.mu.Unlock()
}

func (s *server) transferJobGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.transferJob == nil {
		sendJSON(w, 200, map[string]string{"status": "idle"})
		return
	}
	sendJSON(w, 200, s.transferJob)
}

func (s *server) transferCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.transferRunning() {
		sendJSON(w, 409, apiError{Error: lang.T("Es wird gerade nichts übertragen.")})
		return
	}
	s.transferJob.cancel()
	sendJSON(w, 200, map[string]bool{"ok": true})
}
