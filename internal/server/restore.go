package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- API: restoring mails from the backup to the mail server (internal/backup/restore.go).
// Plan (selected mails or a folder of the backup; reads only) -> the owner confirms account, new folder and number ->
// run (exactly that plan, once). Or check first which of the mails are missing on the server (missing.go), a job of its
// own that ends with the plan for those. Or check the whole account: that job ends with an overview of the folders with
// gaps, which stays for a while and from which one folder after another can be planned. Jobs exclude each other with
// sorting, backup and re-sorting.

const (
	belegtRestore  = "Gerade werden Mails auf dem Server wiederhergestellt. Bitte warten, bis das fertig ist (oder es unter „Backup“ abbrechen)."
	belegtCheck    = "Gerade wird geprüft, welche Mails auf dem Server fehlen. Bitte warten, bis das fertig ist (oder es unter „Backup“ abbrechen)."
	restoreMaxPick = 5000 // selected mails in one plan
)

// restoreJob is the running or last restore, or the check before one (GET /api/backup/restore/job).
type restoreJob struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`   // check, restore
	Status     string `json:"status"` // running, done, cancelled, error
	Phase      string `json:"phase"`  // passwort, verbinden, schreiben, fertig; check: passwort, lesen, verbinden, pruefen, fertig
	Account    string `json:"account"`
	Source     string `json:"source,omitempty"` // folder in the backup, empty for selected mails
	Whole      bool   `json:"whole,omitempty"`  // the check of the whole account, or a restore from its overview
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
	Error      string `json:"error,omitempty"`
	backup.RestoreResult

	// Only a check: how far it is, what it found, and the plan to confirm (none if nothing is missing). What the check of a
	// whole account found is the overview.
	Progress *backup.CheckProgress `json:"progress,omitempty"`
	Found    *backup.RestoreCheck  `json:"found,omitempty"`
	Plan     *restorePlanOut       `json:"plan,omitempty"`

	cancel context.CancelFunc
}

const (
	kindCheck   = "check"
	kindRestore = "restore"
)

// restorePlanOut: what the owner is shown to confirm.
type restorePlanOut struct {
	PlanID   string                  `json:"planId"`
	Account  string                  `json:"account"`
	User     string                  `json:"user"`
	Source   string                  `json:"source"`
	Folder   string                  `json:"folder"` // the new one
	Count    int                     `json:"count"`
	Bytes    int64                   `json:"bytes"`
	Examples []backup.RestoreExample `json:"examples"`
	Former   []backup.RestoreFolder  `json:"former,omitempty"` // where vanished mails lay before

	// Only from the overview
	Found *backup.RestoreCheck `json:"found,omitempty"`
	Since string               `json:"since,omitempty"`
}

// restorePlan waits for the confirmation; it can be run exactly once.
type restorePlan struct {
	id        string
	expiresAt time.Time
	*backup.RestorePlan
	gap *overviewFolder // where it stands in the overview (nil: it is not from there)
}

// restoreOverview: what the check of a whole account found (GET /api/backup/restore/overview). Only the last one is kept.
type restoreOverview struct {
	ID        string            `json:"id"`
	CheckedAt string            `json:"checkedAt"`
	ExpiresAt time.Time         `json:"expiresAt"`
	Account   string            `json:"account"`
	Since     string            `json:"since"`
	Present   int               `json:"present"`
	Folders   []*overviewFolder `json:"folders"`

	check *backup.AccountCheck
}

type overviewFolder struct {
	*backup.FolderCheck
	Restored *overviewRestored `json:"restored,omitempty"`
}

// overviewRestored: what became of the missing mails of a folder. Set once at least one of them is back.
type overviewRestored struct {
	Name string `json:"name"` // the new folder
	N    int    `json:"n"`
}

func (s *server) restoreRunning() bool {
	return s.restoreJob != nil && s.restoreJob.Status == "running"
}

func (s *server) restoreTidy() {
	for id, p := range s.restorePlans {
		if time.Now().After(p.expiresAt) {
			delete(s.restorePlans, id)
		}
	}
	if s.restoreOverview != nil && time.Now().After(s.restoreOverview.ExpiresAt) {
		s.restoreOverview = nil
	}
}

// restoreAccount: the account the mails go back to, with everything a run needs in place (without decrypting anything).
func (s *server) restoreAccount(name string) (accounts.Account, error) {
	k, err := s.Accounts.Get(name)
	if err != nil {
		return k, &backup.StatusError{Status: 400, Msg: lang.T("Das Postfach dieser Mails ist in Mail-Tools nicht (mehr) eingerichtet: ") + name}
	}
	if envPassword() {
		return k, nil
	}
	missing, err := s.Vault.Missing([]string{name})
	if err == nil && len(missing) > 0 {
		err = &backup.StatusError{Status: 400, Msg: lang.T("Für %s ist kein Passwort gespeichert. Zuerst unter „Postfächer“ setzen.", k.Display)}
	}
	return k, err
}

// restoreFolders: the folders of an account in the backup with their mails (?account=), and up to which date the last
// deletion period took mails off the server (null: none did).
func (s *server) restoreFolders(w http.ResponseWriter, r *http.Request) {
	dir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	account := r.URL.Query().Get("account")
	list, err := backup.RestoreFolders(dir, account)
	if err != nil {
		statusFehler(w, err)
		return
	}
	var limit any
	if d := backup.ReadState(dir, account).Str("deletedBefore"); d != "" {
		limit = d
	}
	sendJSON(w, 200, map[string]any{"folders": list, "deletedBefore": limit})
}

// restoreWanted plans what a request asks for: {ids: [mail of the search, …]} or {account, folder}. ok false: answered.
func (s *server) restoreWanted(w http.ResponseWriter, r *http.Request) (p *backup.RestorePlan, k accounts.Account, ok bool) {
	var b struct {
		IDs             []int64
		Account, Folder string
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.mu.Lock()
	grund := s.belegt()
	s.mu.Unlock()
	if grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	dir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	switch {
	case len(b.IDs) > restoreMaxPick:
		err = &backup.StatusError{Status: 400, Msg: lang.T("Höchstens %d Mails auf einmal auswählen.", restoreMaxPick)}
	case len(b.IDs) > 0:
		account, files := "", []string{}
		for _, id := range b.IDs {
			a, eml, err := s.Search.MailFile(fmt.Sprint(id))
			if err != nil {
				sucheFehler(w, err)
				return
			}
			if account != "" && a != account {
				sendJSON(w, 400, apiError{Error: lang.T("Die Mails gehören zu verschiedenen Postfächern. Bitte je Postfach einzeln wiederherstellen.")})
				return
			}
			account, files = a, append(files, eml)
		}
		p, err = backup.PlanRestoreMails(s.Upkeep, dir, account, files, time.Now())
	case b.Account != "" && b.Folder != "":
		p, err = backup.PlanRestoreFolder(s.Upkeep, dir, b.Account, b.Folder, time.Now())
	default:
		err = &backup.StatusError{Status: 400, Msg: lang.T("Mails auswählen oder Postfach und Ordner angeben.")}
	}
	if err != nil {
		statusFehler(w, err)
		return
	}
	if k, err = s.restoreAccount(p.Account); err != nil {
		statusFehler(w, err)
		return
	}
	return p, k, true
}

// restoreKeep: the plan now waits for the confirmation. Called under s.mu.
func (s *server) restoreKeep(p *backup.RestorePlan, k accounts.Account) *restorePlanOut {
	s.restoreTidy()
	d := &restorePlan{id: newID(), expiresAt: time.Now().Add(planTTL), RestorePlan: p}
	s.restorePlans[d.id] = d
	return &restorePlanOut{PlanID: d.id, Account: k.Name, User: k.Imap.User, Source: p.Source, Folder: p.Target,
		Count: len(p.Files), Bytes: p.Bytes, Examples: p.Examples, Former: p.Former}
}

// restorePlan plans all the mails asked for, without looking at the server.
func (s *server) restorePlan(w http.ResponseWriter, r *http.Request) {
	p, k, ok := s.restoreWanted(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	out := s.restoreKeep(p, k)
	s.mu.Unlock()
	sendJSON(w, 200, out)
}

// restoreCheck starts the check which of the mails asked for are missing on the server. The job ends with their plan.
func (s *server) restoreCheck(w http.ResponseWriter, r *http.Request) {
	p, k, ok := s.restoreWanted(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.belegt(); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	j := &restoreJob{Kind: kindCheck, Account: p.Account, Source: p.Source, Progress: &backup.CheckProgress{}}
	s.restoreStart(j, func(ctx context.Context) error {
		o, err := s.checkOptions(ctx, j)
		if err != nil {
			return err
		}
		o.Plan = p
		missing, found, err := backup.PlanRestoreMissing(ctx, o)
		if err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		j.Found = &found
		if missing != nil {
			j.Plan = s.restoreKeep(missing, k)
		}
		return nil
	})
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// checkOptions: what a check needs. Fetches the password, which may ask the owner.
func (s *server) checkOptions(ctx context.Context, j *restoreJob) (backup.CheckOptions, error) {
	dir, connect, err := s.restoreConnect(ctx, j.Account, 0)
	if err != nil {
		return backup.CheckOptions{}, err
	}
	progress := func(phase string, c backup.CheckProgress) {
		s.mu.Lock()
		j.Phase, j.Progress = phase, &c
		s.mu.Unlock()
	}
	s.restorePhase(j, "lesen")
	return backup.CheckOptions{DataDir: dir, Upkeep: s.Upkeep,
		Connect: func(ctx context.Context) (*imapx.Conn, error) {
			s.restorePhase(j, "verbinden")
			return connect(ctx)
		},
		OnRead:     func(done, total int) { progress("lesen", backup.CheckProgress{Done: done, Total: total}) },
		OnProgress: func(c backup.CheckProgress) { progress("pruefen", c) },
	}, nil
}

// restoreCheckAccount starts the check of a whole account: {account, since: "YYYY-MM-DD" or ""}. It ends with the overview.
func (s *server) restoreCheckAccount(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Since string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Since != "" {
		if _, err := time.Parse(time.DateOnly, b.Since); err != nil {
			sendJSON(w, 400, apiError{Error: lang.T("Bitte ein gültiges Datum angeben oder das Feld leeren."), Field: "since"})
			return
		}
	}
	k, err := s.restoreAccount(b.Account)
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.belegt(); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.restoreOverview = nil
	j := &restoreJob{Kind: kindCheck, Whole: true, Account: k.Name, Progress: &backup.CheckProgress{}}
	s.restoreStart(j, func(ctx context.Context) error {
		o, err := s.checkOptions(ctx, j)
		if err != nil {
			return err
		}
		c, err := backup.CheckAccount(ctx, o, k.Name, b.Since)
		if err != nil {
			return err
		}
		v := &restoreOverview{ID: newID(), CheckedAt: isoNow(), ExpiresAt: time.Now().Add(planTTL), Account: c.Account, Since: c.Since,
			Present: c.Present, Folders: make([]*overviewFolder, len(c.Folders)), check: c}
		for i, f := range c.Folders {
			v.Folders[i] = &overviewFolder{FolderCheck: f}
		}
		s.mu.Lock()
		s.restoreOverview = v
		s.mu.Unlock()
		return nil
	})
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

func (s *server) restoreOverviewGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restoreTidy()
	sendJSON(w, 200, map[string]any{"overview": s.restoreOverview})
}

const alreadyRestored = "Die fehlenden Mails dieses Ordners wurden schon wiederhergestellt. Bitte das Postfach neu prüfen."

// restoreOverviewPlan plans the missing mails of a folder in the overview: {id, folder}. Exactly those that were counted.
func (s *server) restoreOverviewPlan(w http.ResponseWriter, r *http.Request) {
	var b struct{ ID, Folder string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.mu.Lock()
	s.restoreTidy()
	grund, v := s.belegt(), s.restoreOverview
	var gap *overviewFolder
	if v != nil && v.ID == b.ID {
		if i := slices.IndexFunc(v.Folders, func(f *overviewFolder) bool { return f.Folder == b.Folder }); i >= 0 {
			gap = v.Folders[i]
		}
	}
	done := gap != nil && gap.Restored != nil
	s.mu.Unlock()
	switch {
	case grund != "":
		sendJSON(w, 409, apiError{Error: grund})
		return
	case gap == nil:
		sendJSON(w, 400, apiError{Error: lang.T("Diese Übersicht ist abgelaufen. Bitte das Postfach neu prüfen.")})
		return
	case done:
		sendJSON(w, 400, apiError{Error: lang.Word(alreadyRestored)})
		return
	}
	k, err := s.restoreAccount(v.Account)
	if err != nil {
		statusFehler(w, err)
		return
	}
	dir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	p, err := v.check.PlanFolder(s.Upkeep, dir, gap.FolderCheck, time.Now())
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.mu.Lock()
	out := s.restoreKeep(p, k)
	s.restorePlans[out.PlanID].gap = gap
	s.mu.Unlock()
	out.Found, out.Since = &gap.RestoreCheck, v.Since
	sendJSON(w, 200, out)
}

func (s *server) restoreRun(w http.ResponseWriter, r *http.Request) {
	var b struct{ PlanID string }
	body(r, &b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.belegt(); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.restoreTidy()
	p := s.restorePlans[b.PlanID]
	if p == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Diese Auswahl ist abgelaufen oder schon wiederhergestellt. Bitte neu auswählen.")})
		return
	}
	delete(s.restorePlans, p.id)
	if p.gap != nil && p.gap.Restored != nil { // confirmed twice, in two windows
		sendJSON(w, 400, apiError{Error: lang.Word(alreadyRestored)})
		return
	}
	j := &restoreJob{Kind: kindRestore, Account: p.Account, Source: p.Source, Whole: p.gap != nil,
		RestoreResult: backup.RestoreResult{Name: p.Target, Total: len(p.Files), OnServer: -1, Refused: []string{}}}
	s.restoreStart(j, func(ctx context.Context) error {
		err := s.restore(ctx, j, p.RestorePlan)
		s.mu.Lock()
		if p.gap != nil && j.Restored > 0 {
			p.gap.Restored = &overviewRestored{j.Name, j.Restored}
		}
		s.mu.Unlock()
		return err
	})
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// restoreStart makes j the running job. Called under s.mu, after belegt.
func (s *server) restoreStart(j *restoreJob, work func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	j.ID, j.Status, j.Phase, j.StartedAt, j.cancel = newID(), "running", "passwort", isoNow(), cancel
	s.restoreJob = j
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

func (s *server) restorePhase(j *restoreJob, name string) {
	s.mu.Lock()
	j.Phase = name
	s.mu.Unlock()
}

// restoreConnect: the backup folder, and how to connect to the account. access: imapx.Add to put mails back, which every method allows; the checks only read.
func (s *server) restoreConnect(ctx context.Context, account string, access imapx.Access) (dir string, connect func(context.Context) (*imapx.Conn, error), err error) {
	if dir, err = s.dataDir(); err != nil {
		return "", nil, err
	}
	_, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, account, nil) // Windows Hello may ask
	if err != nil {
		return "", nil, err
	}
	o := s.IMAP
	o.Access = access
	return dir, func(ctx context.Context) (*imapx.Conn, error) {
		c, err := imapx.Dial(ctx, cred, o)
		if err != nil && ctx.Err() == nil {
			err = errors.New(imapx.Fehlertext(err, cred.Host, cred.Port))
		}
		return c, err
	}, ctx.Err()
}

func (s *server) restore(ctx context.Context, j *restoreJob, p *backup.RestorePlan) error {
	dir, connect, err := s.restoreConnect(ctx, p.Account, imapx.Add)
	if err != nil {
		return err
	}
	s.restorePhase(j, "verbinden")
	res, err := backup.Restore(ctx, backup.RestoreOptions{DataDir: dir, Plan: p, RunID: j.ID, Upkeep: s.Upkeep, Connect: connect,
		OnProgress: func(r backup.RestoreResult) {
			s.mu.Lock()
			j.Phase, j.RestoreResult = "schreiben", r
			s.mu.Unlock()
		}})
	s.mu.Lock()
	res.Name = cmp.Or(res.Name, p.Target)
	j.RestoreResult = *res
	s.mu.Unlock()
	return err
}

func (s *server) restoreJobGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restoreJob == nil {
		sendJSON(w, 200, map[string]string{"status": "idle"})
		return
	}
	sendJSON(w, 200, s.restoreJob)
}

func (s *server) restoreCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.restoreRunning() {
		sendJSON(w, 409, apiError{Error: lang.T("Es wird gerade nichts wiederhergestellt.")})
		return
	}
	s.restoreJob.cancel()
	sendJSON(w, 200, map[string]bool{"ok": true})
}
