package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// --- API: Backup (internal/backup), wie in packages/ui/server.js, and /api/backup/resort for what changes the folders of the backup alone, never the server:
// „Backup und Postfach vergleichen“ (abgleich.go) with its preview (only in memory, 60 minutes, to be applied once), and taking back one run in one account, also
// those of „Backup nachsortieren“ in earlier versions. In its place there is „Neu sortieren …“ (neusortieren.go).

const (
	belegtBackup = "Es läuft gerade eine Sicherung. Bitte warten, bis sie fertig ist (oder sie unter „Postfächer“ abbrechen)."
	belegtResort = "Gerade wird das Backup sortiert. Bitte warten, bis das fertig ist (oder es unter „Backup“ abbrechen)."
)

// resortJob ist die laufende oder letzte Aufgabe des Nachsortierens (GET /api/backup/resort/job).
type resortJob struct {
	ID         string                 `json:"id"`
	Kind       string                 `json:"kind"` // compare (abgleich.go), apply, undo
	Status     string                 `json:"status"`
	Results    []any                  `json:"results"`
	Log        []string               `json:"log"`
	Current    *backup.ResortProgress `json:"current"`
	StartedAt  string                 `json:"startedAt"`
	Account    string                 `json:"account,omitempty"`
	DryRunID   string                 `json:"dryRunId,omitempty"`
	RunID      string                 `json:"runId,omitempty"`
	CreatedAt  string                 `json:"createdAt,omitempty"`
	ExpiresAt  string                 `json:"expiresAt,omitempty"`
	FinishedAt string                 `json:"finishedAt,omitempty"`
	Error      string                 `json:"error,omitempty"`

	// Only of „Backup und Postfach vergleichen“, the dry run and the moving
	Compare  bool                  `json:"compare,omitempty"`
	Phase    string                `json:"phase,omitempty"` // dry run: passwort, verbinden, pruefen, vergleichen
	Progress *backup.CheckProgress `json:"progress,omitempty"`

	cancel context.CancelFunc
	done   chan struct{}    // closed when it has ended
	ende   func(*resortJob) // called under s.mu when it has ended (nil: nothing to do)
}

// resortPlan ist eine Vorschau von „Backup und Postfach vergleichen“, die sich genau einmal anwenden laesst.
type resortPlan struct {
	id        string
	expiresAt time.Time
	abgleich  *backup.Reconciliation
}

func (s *server) backupRunning() bool {
	return s.backupStartet || (s.Backup != nil && s.Backup.IsRunning())
}

func (s *server) resortRunning() bool { return s.resortJob != nil && s.resortJob.Status == "running" }

func (s *server) dataDir() (string, error) {
	d, err := s.Backup.DataDir()
	return d.Path, err
}

func (s *server) backupStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Backup.GetStatus()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, struct {
		*backup.Status
		Free int64 `json:"free,omitempty"` // bytes free where the backup goes
	}{st, backup.FreeSpace(st.DataDir)})
}

func (s *server) backupRun(w http.ResponseWriter, r *http.Request) {
	b := map[string]any{}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	var opts backup.RunOptions
	switch v := b["accounts"].(type) {
	case nil:
		if _, ok := b["accounts"]; ok {
			sendJSON(w, 400, apiError{Error: lang.T(`Postfächer als Liste oder "all" angeben.`)})
			return
		}
	case string:
		if v != "all" {
			sendJSON(w, 400, apiError{Error: lang.T(`Postfächer als Liste oder "all" angeben.`)})
			return
		}
	case []any:
		opts.Accounts = []string{}
		for _, a := range v {
			str, ok := a.(string)
			if !ok {
				sendJSON(w, 400, apiError{Error: lang.T(`Postfächer als Liste oder "all" angeben.`)})
				return
			}
			opts.Accounts = append(opts.Accounts, str)
		}
	default:
		sendJSON(w, 400, apiError{Error: lang.T(`Postfächer als Liste oder "all" angeben.`)})
		return
	}
	opts.Mode = "inkrementell"
	if v, ok := b["mode"]; ok {
		m, isStr := v.(string)
		if !isStr || (m != "inkrementell" && m != "voll") {
			sendJSON(w, 400, apiError{Error: lang.T("Modus nur „inkrementell“ oder „voll“.")})
			return
		}
		opts.Mode = m
	}
	j, err := s.startBackup(opts)
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// startBackup startet eine Sicherung, wenn nichts anderes laeuft (Fehler meist *backup.StatusError). Its end goes into
// the run history.
func (s *server) startBackup(opts backup.RunOptions) (*backup.Job, error) {
	return s.startSicherung(opts, true)
}

// startSicherung: eigenerLauf false for a step of the Kurzaktion, which records the whole run itself.
func (s *server) startSicherung(opts backup.RunOptions, eigenerLauf bool) (*backup.Job, error) {
	// Bis die Sicherung als laufend gilt, ist die Sperre reserviert (sonst koennte z. B. ein Nachsortieren dazwischen starten)
	s.sperreVorIndex()
	if grund := s.belegtOderIndex(); grund != "" {
		s.indexNachholen(false)
		s.mu.Unlock()
		return nil, &backup.StatusError{Status: 409, Msg: grund}
	}
	s.backupStartet = true
	s.mu.Unlock()
	opts.Spam, opts.Filing = s.spamKenner, s.einsortieren
	j, err := s.Backup.StartRun(opts)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.backupStartet = false
	if err != nil {
		s.indexNachholen(false)
		return nil, err
	}
	s.index.nachlauf = true
	go func() {
		<-j.Done() // nobody writes to j anymore
		if eigenerLauf {
			s.laufBackup(j)
		}
		s.indexNachBeendetem(j) // last: a restart waits for it
	}()
	return j, nil
}

func (s *server) backupJob(w http.ResponseWriter, r *http.Request) {
	if s.Backup != nil {
		if j := s.Backup.JobJSON(); j != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Write(j)
			return
		}
	}
	sendJSON(w, 200, map[string]string{"status": "idle"})
}

func (s *server) backupCancel(w http.ResponseWriter, r *http.Request) {
	if !s.Backup.Cancel() {
		sendJSON(w, 409, apiError{Error: lang.T("Es läuft gerade keine Sicherung.")})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// --- What changes the folders of the backup alone

// wirdGesichert: an error unless the account is backed up.
func (s *server) wirdGesichert(account string) error {
	list, err := s.Backup.BackupAccounts()
	if err == nil && !slices.ContainsFunc(list, func(k accounts.Account) bool { return k.Name == account }) {
		err = &backup.StatusError{Status: 400, Msg: lang.T("Unbekanntes oder nicht zum Sichern freigegebenes Postfach.")}
	}
	return err
}

// resortLaeufe: the runs that changed the folders of the backup alone, of the accounts that are backed up (nobody can undo the others), newest first. limit 0: all.
func (s *server) resortLaeufe(limit int) ([]*backup.ResortRun, error) {
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	list, err := s.Backup.BackupAccounts()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, k := range list {
		names = append(names, k.Name)
	}
	return backup.ListResortRuns(dataDir, names, limit)
}

// ordnerText: a folder as people read it, whatever separates the levels („INBOX.Firma.Rechnungen“ is „Firma / Rechnungen“).
func ordnerText(mailbox string) string {
	if strings.EqualFold(mailbox, "INBOX") {
		return lang.Word("Posteingang")
	}
	if rest, ok := strings.CutPrefix(mailbox, "INBOX."); ok {
		return strings.ReplaceAll(rest, ".", " / ")
	}
	return strings.ReplaceAll(strings.TrimPrefix(mailbox, "INBOX/"), "/", " / ")
}

func (s *server) resortAufraeumen() {
	for id, d := range s.resortPlans {
		if time.Now().After(d.expiresAt) {
			delete(s.resortPlans, id)
		}
	}
}

func (s *server) resortLog(j *resortJob, format string, args ...any) {
	s.mu.Lock()
	j.Log = append(j.Log, lang.T(format, args...))
	s.mu.Unlock()
}

func (s *server) resortProgress(j *resortJob) func(backup.ResortProgress) {
	return func(p backup.ResortProgress) {
		s.mu.Lock()
		j.Current = &p
		s.mu.Unlock()
	}
}

// startResortJob startet work im Hintergrund und antwortet. check prueft unter s.mu, ob gestartet werden darf ("" = ja).
func (s *server) startResortJob(w http.ResponseWriter, j *resortJob, check func() string, work func(ctx context.Context, j *resortJob) error) {
	if grund := s.starteResort(j, check, work); grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// starteResort: grund, warum es nicht startet ("" = laeuft).
func (s *server) starteResort(j *resortJob, check func() string, work func(ctx context.Context, j *resortJob) error) (grund string) {
	s.sperreVorIndex() // they all move mail files, the comparison because it catches up first
	if grund := check(); grund != "" {
		s.indexNachholen(false)
		s.mu.Unlock()
		return grund
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.ID, j.Status, j.Results, j.Log, j.StartedAt, j.cancel, j.done = newID(), "running", []any{}, []string{}, isoNow(), cancel, make(chan struct{})
	s.resortJob = j
	s.mu.Unlock()
	go func() {
		err := work(ctx, j)
		s.mu.Lock()
		defer s.mu.Unlock()
		defer close(j.done)
		switch {
		case ctx.Err() != nil || errors.Is(err, backup.ErrResortAborted):
			j.Status = "cancelled"
		case err != nil:
			j.Status, j.Error = "error", fehlertext(err)
		default:
			j.Status = "done"
		}
		j.FinishedAt = isoNow()
		j.Current = nil
		cancel()
		if j.ende != nil {
			j.ende(j)
		}
		// auch abgebrochen oder mit Fehler: bis dahin kann schon etwas verschoben sein
		s.indexNachholen(j.Kind != kindCompare) // that says itself if something moved (bewegt)
	}()
	return ""
}

func statusFehler(w http.ResponseWriter, err error) {
	status := 500
	var se *backup.StatusError
	if errors.As(err, &se) {
		status = se.Status
	}
	sendJSON(w, status, apiError{Error: fehlertext(err)})
}

func (s *server) belegtOderIndex() string {
	if g := s.belegt(); g != "" {
		return g
	}
	return s.indexBelegt()
}

func (s *server) resortApply(w http.ResponseWriter, r *http.Request) {
	b := map[string]any{}
	body(r, &b)
	s.mu.Lock()
	if grund := s.belegtOderIndex(); grund != "" {
		s.mu.Unlock()
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.resortAufraeumen()
	var d *resortPlan
	if v, ok := b["dryRunId"]; ok && v != nil {
		d = s.resortPlans[jsonx.String(v)]
	}
	if d != nil {
		delete(s.resortPlans, d.id) // genau einmal anwendbar
	}
	s.mu.Unlock()
	if d == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Der Vergleich ist abgelaufen oder schon angewendet. Bitte neu vergleichen.")})
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.startResortJob(w, &resortJob{Kind: "apply", Compare: true, Account: d.abgleich.Account, DryRunID: d.id, ende: s.laufResort}, s.belegtOderIndex, func(ctx context.Context, j *resortJob) error {
		return s.abgleichAnwenden(ctx, j, dataDir, d.abgleich, isoNow())
	})
}

// applyAusgabe: Ergebnis beim Anwenden
type applyAusgabe struct {
	*backup.ApplyResult
	Sorted int `json:"sorted,omitempty"` // left alone, because a run on the server moved them since (abgleich.go)
}

func (s *server) resortUndo(w http.ResponseWriter, r *http.Request) {
	b := map[string]any{}
	body(r, &b)
	s.mu.Lock()
	grund := s.belegtOderIndex()
	s.mu.Unlock()
	if grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	account, ok1 := b["account"].(string)
	runID, ok2 := b["runId"].(string)
	if !ok1 || !ok2 || runID == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Postfach und Lauf angeben.")})
		return
	}
	if err := s.wirdGesichert(account); err != nil {
		statusFehler(w, err)
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.startResortJob(w, &resortJob{Kind: "undo", Account: account, RunID: runID}, s.belegtOderIndex, func(ctx context.Context, j *resortJob) error {
		s.resortLog(j, "%s: schiebe Mails im Backup zurück …", s.kontoName(account))
		res, err := backup.UndoResort(ctx, dataDir, account, runID)
		if err != nil {
			return err
		}
		s.mu.Lock()
		j.Results = append(j.Results, res)
		s.mu.Unlock()
		return nil
	})
}

func (s *server) resortCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.resortRunning() {
		sendJSON(w, 409, apiError{Error: lang.T("Es läuft gerade kein Abgleich.")})
		return
	}
	s.resortJob.cancel()
	s.resortJob.Log = append(s.resortJob.Log, lang.T("Abbruch angefordert."))
	sendJSON(w, 200, map[string]bool{"ok": true})
}

func (s *server) resortJobGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resortJob == nil {
		sendJSON(w, 200, map[string]string{"status": "idle"})
		return
	}
	sendJSON(w, 200, s.resortJob)
}

func (s *server) resortRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.resortLaeufe(40)
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"runs": runs})
}
