package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
)

// --- API: „Backup und Postfach vergleichen“ (internal/backup/reconcile.go), for one account.
// POST /api/backup/compare {account} starts the dry run (GET /api/backup/resort/job, compare: true). It ends
// with a plan: GET /api/backup/resort/plan/{id} lists its mails, /apply moves them, /undo takes that back.
//
// The full match (internal/backup/match.go) does the same without asking, as part of a backup run: by hand (POST /api/backup/run, mode "voll"), and as the
// last step of a sync for the mailboxes that are due. What it does ask, the first time and if conspicuously many mails are gone, stands on the overview:
// POST /api/backup/match/answer {account, answer}.

const (
	kindCompare    = "compare" // the dry run. Before it reads the server, the backup catches up on the runs, so it holds the backup like one that moves
	belegtAbgleich = "Gerade wird das Backup mit dem Postfach abgeglichen. Bitte warten, bis das fertig ist (oder es unter „Backup“ abbrechen)."
)

// abgleichAusgabe: the result of a dry run.
type abgleichAusgabe struct {
	Account    string `json:"account"`
	Considered int    `json:"considered"` // mails of the backup
	Moves      int    `json:"moves"`
	backup.ReconcileCounts
	TooMany *backup.MatchMissing `json:"tooMany,omitempty"` // conspicuously many mails are gone: nothing moves before the owner says why
}

func (s *server) abgleichPhase(j *resortJob, phase string, p *backup.CheckProgress) {
	s.mu.Lock()
	j.Phase, j.Progress = phase, p
	s.mu.Unlock()
}

func (s *server) abgleichen(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	k, err := s.restoreAccount(b.Account)
	if err != nil {
		statusFehler(w, err)
		return
	}
	if err := s.wirdGesichert(k.Name); err != nil { // undoing needs an account that is backed up too
		statusFehler(w, err)
		return
	}
	s.startResortJob(w, &resortJob{Kind: kindCompare, Compare: true, Phase: "passwort", Account: k.Name}, s.belegtOderIndex, func(ctx context.Context, j *resortJob) error {
		dir, connect, err := s.restoreConnect(ctx, k.Name, 0)
		if err != nil {
			return err
		}
		plan, err := backup.PlanReconcile(ctx, backup.ReconcileOptions{DataDir: dir, StateDir: s.StateDir, Account: k,
			Connect: func(ctx context.Context) (*imapx.Conn, error) {
				s.abgleichPhase(j, "verbinden", nil)
				return connect(ctx)
			},
			OnFollow:   s.bewegt,
			OnProgress: func(p backup.CheckProgress) { s.abgleichPhase(j, "pruefen", &p) },
			OnCompare: func(done, total int) {
				s.abgleichPhase(j, "vergleichen", &backup.CheckProgress{Done: done, Total: total})
			},
		})
		if err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		out := abgleichAusgabe{Account: k.Name, Considered: plan.Considered, Moves: len(plan.Items), ReconcileCounts: plan.ReconcileCounts, TooMany: plan.TooMany}
		if plan.TooMany != nil { // the overview asks first
			out.Moves = 0
		}
		j.Results = append(j.Results, out)
		if out.Moves > 0 {
			s.planBereit(j, &resortPlan{abgleich: plan})
		}
		return nil
	})
}

// abgleichAnwenden moves what the dry run said, but for the mails that were sorted since.
func (s *server) abgleichAnwenden(ctx context.Context, j *resortJob, dataDir string, plan *backup.Reconciliation, runID string) error {
	res, sorted, err := plan.Apply(ctx, dataDir, s.StateDir, runID, s.resortProgress(j))
	if err != nil {
		return err
	}
	s.mu.Lock()
	j.Results = append(j.Results, applyAusgabe{ApplyResult: res, Sorted: sorted})
	s.mu.Unlock()
	return nil
}

// abgleichFrist: after so long a sync begins no further match, so that a schedule every hour stays one. The others are due with the next run.
const abgleichFrist = 2 * time.Minute

// abgleichen is the last step of a sync: the full match of the mailboxes that are due. A mailbox whose mails could not be saved is not matched either.
func (a *ablauf) abgleichen() {
	s := a.s
	names, err := s.kurzBackupKonten()
	if err != nil {
		return // sichern said so already
	}
	begin, matched, asks, geloescht := time.Now(), 0, 0, 0
	for _, name := range names {
		k, err := s.Accounts.Get(name)
		if err != nil || slices.Contains(a.gescheitert, name) || !s.Backup.MatchDue(k) || time.Since(begin) > abgleichFrist {
			continue
		}
		if !a.weiter(schrittAbgleichen) {
			break
		}
		j, err := s.startSicherung(backup.RunOptions{Accounts: []string{name}, Mode: "voll"}, false)
		if err != nil { // something else is at the backup: the next run does it
			break
		}
		a.begonnen(schrittAbgleichen, j.ID)
		<-j.Done()
		moved, fehler := laufAbgleiche(j)
		_, nicht := laufSicherungen(j) // it saves first what is new
		deleted, blieb := laufGeloescht(j)
		a.lauf.Resort, a.lauf.Deleted = append(a.lauf.Resort, moved...), append(a.lauf.Deleted, deleted...)
		a.lauf.Errors = slices.Concat(a.lauf.Errors, nicht, fehler, blieb)
		for _, d := range deleted {
			geloescht += d.N
		}
		if j.Status == "cancelled" {
			a.status = "cancelled"
			break
		}
		m := j.Accounts[0].Match // nil with „Backup sortieren“, which is here for its deletion period
		if m != nil && (m.Preview != nil || m.Missing != nil) {
			asks++
		} else if len(fehler)+len(nicht) > 0 {
			a.problem = true
			a.teil("%s nicht ganz abgeglichen: %s", s.kontoName(name), strings.TrimSuffix(append(nicht, fehler...)[0].Text, "."))
		} else if m != nil {
			matched++
		}
		if len(blieb) > 0 {
			a.problem = true
			a.teil("%s: %s", s.kontoName(name), strings.TrimSuffix(blieb[0].Text, "."))
		}
	}
	switch {
	case matched == 1:
		a.teil("ein Postfach ganz abgeglichen")
	case matched > 1:
		a.teil("%d Postfächer ganz abgeglichen", matched)
	}
	switch {
	case geloescht == 1:
		a.teil("1 alte Mail vom Server gelöscht")
	case geloescht > 1:
		a.teil("%d alte Mails vom Server gelöscht", geloescht)
	}
	if asks > 0 {
		a.teil("die Übersicht hat eine Frage zum Abgleich")
	}
}

// What the owner answers on the overview
const (
	antwortMove = "move" // move what the first match would
	antwortGone = "gone" // the missing mails are really gone
	antwortLook = "look" // something is wrong: look again

	antwortNever = "never" // no match of this mailbox, also not the one offered after „Backup sortieren“
)

// abgleichAntwort writes the answer down and matches at once. If something else is under way, that comes right after it (later, abgleichantworten.go).
func (s *server) abgleichAntwort(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Answer string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	k, err := s.restoreAccount(b.Account)
	if err != nil {
		statusFehler(w, err)
		return
	}
	dir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	n := 0 // the mails the question is about
	if m, err := backup.ReadMatch(dir, k); err == nil && m.Missing != nil {
		n = m.Missing.N
	} else if err == nil && m.Preview != nil {
		n = m.Preview.Moves
	}
	switch b.Answer {
	case antwortNever:
		nie := accounts.MatchNever
		if _, err = s.Accounts.Update(k.Name, accounts.Patch{Match: &nie}); err == nil {
			err = backup.DeclineMatch(dir, k)
		}
		if err != nil {
			statusFehler(w, err)
			return
		}
		sendJSON(w, 200, map[string]any{"never": true})
		return
	case antwortMove:
		err = backup.AnswerMoves(dir, k)
	case antwortGone:
		err = backup.AnswerGone(dir, k)
	case antwortLook:
	default:
		sendJSON(w, 400, apiError{Error: lang.T("Diese Antwort gibt es nicht: ") + b.Answer})
		return
	}
	if err != nil {
		statusFehler(w, err)
		return
	}
	j, err := s.answerNow(k, b.Answer, n)
	if err != nil {
		statusFehler(w, err)
		return
	}
	if j == nil {
		sendJSON(w, 200, map[string]any{"later": true})
		return
	}
	sendJSON(w, 200, map[string]any{"id": j.ID})
}

// abgleichFrage is a question of the full match on the overview, in place of a move.
type abgleichFrage struct {
	Account string               `json:"account"`
	Preview *backup.MatchPreview `json:"preview,omitempty"` // the first match would move so much
	Missing *backup.MatchMissing `json:"missing,omitempty"` // conspicuously many mails are gone at once
}

func abgleichFragen(st *backup.Status) []abgleichFrage {
	out := []abgleichFrage{}
	for _, a := range st.Accounts {
		m := a.Match
		if m == nil {
			continue
		}
		f := abgleichFrage{Account: a.Name, Preview: m.Preview}
		if m.Every == accounts.MatchNever && !m.Once { // the owner does not want it to go on
			f.Preview = nil
		}
		if m.Missing != nil && m.Missing.Accepted == 0 {
			f.Preview, f.Missing = nil, m.Missing
		}
		if f.Preview != nil || f.Missing != nil {
			out = append(out, f)
		}
	}
	return out
}

// planBereit keeps a dry run until it is applied or too old. Call under s.mu.
func (s *server) planBereit(j *resortJob, d *resortPlan) {
	s.resortAufraeumen()
	now := time.Now()
	d.id, d.expiresAt = newID(), now.Add(planTTL)
	s.resortPlans[d.id] = d
	j.DryRunID = d.id
	j.CreatedAt = now.UTC().Format("2006-01-02T15:04:05.000Z")
	j.ExpiresAt = d.expiresAt.UTC().Format("2006-01-02T15:04:05.000Z")
}
