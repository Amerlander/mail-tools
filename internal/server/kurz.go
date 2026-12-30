package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"mail-tools/internal/lang"
)

// --- „Jetzt synchronisieren“ (POST /api/kurz/run, in the code also „Kurzaktion“): a job on the server, without a preview. It saves the mails of all accounts
// (and never deletes any on the server), then sorts the mailboxes whose method says so (methode.go); what each step does stands in ablauf.go. The page, the tray
// icon and the schedule start it. Each step is an ordinary job (backup, sorting) the page shows where it belongs. Cancelling ends the step that runs, the others
// are left out.
//
// For one account alone ({account}, the button at each mailbox) it does the same there. The schedule still counts from the last run of all of them.

// Ausloeser der Kurzaktion
const (
	VonOberflaeche = "oberflaeche"
	VonTray        = "tray"
	VonZeitplan    = "zeitplan"
	VonAgent       = "agent" // a backup or the moving of a dry run, never the Kurzaktion
)

// kurzJob ist die laufende oder letzte Kurzaktion (GET /api/kurz/job).
type kurzJob struct {
	ID         string   `json:"id"`
	Status     string   `json:"status"`          // running, done, cancelled, error
	Steps      Schritte `json:"steps"`           // what it does
	Step       string   `json:"step,omitempty"`  // sichern, sortieren, verschieben, spam, match (solange sie laeuft)
	JobID      string   `json:"jobId,omitempty"` // Aufgabe des Schritts
	Trigger    string   `json:"trigger"`
	Account    string   `json:"account,omitempty"` // only this one; empty: all
	Since      string   `json:"since"`
	StartedAt  string   `json:"startedAt"`
	FinishedAt string   `json:"finishedAt,omitempty"`
	Message    string   `json:"message,omitempty"` // Ergebnis als ganzer Satz
	Problem    bool     `json:"problem,omitempty"` // Fehler oder Konten mit Fehler
	Moved      int      `json:"moved"`             // on the server

	cancelRequested bool
	done            chan struct{}
}

// KurzErgebnis: wie eine Kurzaktion ausging (fuer Tray-Meldung und Zeitplan).
type KurzErgebnis struct {
	Trigger, Status, Message string
	Problem                  bool
}

// kurzZustand haengt am server (eigene Sperre, damit die Kurzaktion s.mu nicht blockiert).
type kurzZustand struct {
	mu  sync.Mutex
	job *kurzJob
}

var reDatumKurz = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func satz(t string) string {
	if strings.HasSuffix(t, ".") || strings.HasSuffix(t, "!") || strings.HasSuffix(t, "?") {
		return t
	}
	return t + "."
}

func mailsText(n int) string {
	if n == 1 {
		return lang.T("1 Mail")
	}
	return lang.T("%d Mails", n)
}

// kurzLaeuft: laeuft gerade eine Kurzaktion?
func (s *server) kurzLaeuft() bool {
	s.kurz.mu.Lock()
	defer s.kurz.mu.Unlock()
	return s.kurz.job != nil && s.kurz.job.Status == "running"
}

// kurzUnterwegs: a copy of the Kurzaktion that is under way, nil without one.
func (s *server) kurzUnterwegs() *kurzJob {
	s.kurz.mu.Lock()
	defer s.kurz.mu.Unlock()
	if s.kurz.job == nil || s.kurz.job.Status != "running" {
		return nil
	}
	k := *s.kurz.job
	return &k
}

// startKurz startet die Kurzaktion, wenn nichts anderes laeuft. since: only this run sorts mails from this day on (JJJJ-MM-TT); leer: as set for each account.
// account: only this one; empty: all.
func (s *server) startKurz(account, since, trigger string) (*kurzJob, error) {
	if since != "" && !reDatumKurz.MatchString(since) {
		return nil, &httpFehler{400, lang.T("Datum im Format JJJJ-MM-TT angeben.")}
	}
	if account != "" {
		if k, err := s.Accounts.Get(account); err != nil {
			return nil, &httpFehler{400, fehlertext(err)}
		} else if k.Paused {
			return nil, &httpFehler{400, lang.T("%s ist pausiert.", k.Display)}
		}
	}
	s.betweenWait()
	s.kurz.mu.Lock()
	defer s.kurz.mu.Unlock()
	if s.kurz.job != nil && s.kurz.job.Status == "running" {
		return nil, &httpFehler{409, lang.T("Es wird schon synchronisiert.")}
	}
	s.mu.Lock()
	grund := s.belegt()
	if s.Backup != nil {
		grund = s.belegtOderIndex() // it changes files of the backup; what step 2 moves can follow later
	}
	s.mu.Unlock()
	if grund != "" {
		return nil, &httpFehler{409, grund}
	}
	names, err := s.ablaufKonten(account)
	if err != nil {
		return nil, &httpFehler{400, fehlertext(err)}
	}
	k := &kurzJob{ID: newID(), Status: "running", Steps: Schritte{Backup: true, Server: len(names) > 0}, Trigger: trigger, Account: account, Since: since, StartedAt: isoNow(), done: make(chan struct{})}
	s.kurz.job = k
	go s.kurzAblauf(k, names)
	return k, nil
}

type httpFehler struct {
	status int
	msg    string
}

func (e *httpFehler) Error() string { return e.msg }

func (s *server) kurzSchritt(k *kurzJob, step, jobID string) bool {
	s.kurz.mu.Lock()
	defer s.kurz.mu.Unlock()
	k.Step, k.JobID = step, jobID
	return !k.cancelRequested
}

// kurzBackupKonten: Konten, die nicht pausiert sind, mit Passwort im Tresor (wie die Oberflaeche bei „Alle Konten sichern“).
func (s *server) kurzBackupKonten() ([]string, error) {
	list, err := s.Backup.BackupAccounts()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, k := range list {
		names = append(names, k.Name)
	}
	if envPassword() || len(names) == 0 {
		return names, nil
	}
	fehlend, err := s.Vault.Missing(names)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range names {
		if !contains(fehlend, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// kurzAbbrechen bricht den laufenden Schritt ab; die weiteren entfallen.
func (s *server) kurzAbbrechen() bool {
	s.kurz.mu.Lock()
	k := s.kurz.job
	if k == nil || k.Status != "running" {
		s.kurz.mu.Unlock()
		return false
	}
	k.cancelRequested = true
	step := k.Step
	s.kurz.mu.Unlock()
	s.schrittAbbrechen(step)
	return true
}

func (s *server) schrittAbbrechen(step string) {
	if step == "sichern" || step == schrittAbgleichen {
		if s.Backup != nil {
			s.Backup.Cancel()
		}
		return
	}
	if step == schrittSpam {
		s.keinSpam.mu.Lock()
		defer s.keinSpam.mu.Unlock()
		s.keinSpam.abbrechen()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Status == "running" {
		s.job.CancelRequested = true
		s.job.Log = append(s.job.Log, lang.T("Abbruch angefordert."))
		s.job.cancel()
	}
}

// kurzEnde: melden, Ergebnis merken (Zeitplan zaehlt ab dem letzten Lauf), dann erst gilt die Kurzaktion als beendet:
// wer das Ende sieht (Oberflaeche, wartender Neustart), findet den Lauf schon in schedule.json. Merken und Beenden
// unter einer Sperre, sonst hielte der vom Schreiben geweckte Zeitplan die Kurzaktion noch fuer laufend und
// verschoebe einen schon wieder faelligen Lauf um zeitplanNochmal.
func (s *server) kurzEnde(k *kurzJob, erg KurzErgebnis, lauf Lauf) {
	if s.OnKurzEnde != nil {
		s.OnKurzEnde(erg)
	}
	s.kurz.mu.Lock() // vor s.zeitplan.mu
	defer s.kurz.mu.Unlock()
	s.laufMerken(lauf)
	if k.Account == "" { // else the others would wait longer for theirs
		s.zeitplanLaufMerken(ZeitplanLauf{At: k.StartedAt, Trigger: k.Trigger, Status: erg.Status, Message: erg.Message, Problem: erg.Problem})
	}
	k.Status, k.Message, k.Problem, k.Step, k.JobID, k.FinishedAt = erg.Status, erg.Message, erg.Problem, "", "", isoNow()
	close(k.done)
}

// --- API

func (s *server) kurzRun(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Since string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	k, err := s.startKurz(b.Account, b.Since, VonOberflaeche)
	if err != nil {
		var he *httpFehler
		status := 500
		if errors.As(err, &he) {
			status = he.status
		}
		sendJSON(w, status, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, map[string]string{"id": k.ID})
}

func (s *server) kurzJobGet(w http.ResponseWriter, r *http.Request) {
	s.kurz.mu.Lock()
	defer s.kurz.mu.Unlock()
	if s.kurz.job == nil {
		sendJSON(w, 200, map[string]string{"status": "idle"})
		return
	}
	sendJSON(w, 200, s.kurz.job)
}

func (s *server) kurzCancel(w http.ResponseWriter, r *http.Request) {
	if !s.kurzAbbrechen() {
		sendJSON(w, 409, apiError{Error: lang.T("Gerade wird nicht synchronisiert.")})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}
