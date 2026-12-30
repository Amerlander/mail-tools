package server

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
)

// --- API: the deletion period of a mailbox (accounts.Backup.ServerMonths, internal/backup/clear.go): what is older goes from the server with the next sync,
// and later with every full match, and stays in the backup.
//
// GET /api/konten/{name}/alte?months=<n> asks the server how many mails that would be now, and changes nothing. PATCH /api/konten/{name} {serverMonths} sets
// the period, 0 switches it off. Whoever switches it on or shortens it has seen that number: confirmDelete. Agents cannot set it at all.

// fristErlaubt: may this change set the deletion period it has in it?
func (s *server) fristErlaubt(name string, p accounts.Patch, confirmed bool) error {
	if p.ServerMonths == nil || *p.ServerMonths == 0 {
		return nil
	}
	k, err := s.Accounts.Get(name)
	if err != nil {
		return err
	}
	nein := func(text string) error { return &accounts.Error{Msg: text, Field: "serverMonths"} }
	switch before := k.Backup.ServerMonths; {
	case !backup.MayClear(k):
		return nein(lang.T("Bei Gmail löscht Mail-Tools nichts vom Server: Jede Mail liegt dort zugleich in „Alle Nachrichten“."))
	case p.Imap != nil: // the number was that of the old mailbox
		return nein(lang.T("Zuerst das Postfach speichern, dann die Löschfrist einstellen."))
	case confirmed:
	case before == 0 || *p.ServerMonths < before || p.Method != nil && *p.Method != k.Method: // another method switches it off (accounts.setMethod)
		return nein(lang.T("Löschen vom Server muss ausdrücklich bestätigt werden (confirmDelete)."))
	}
	return nil
}

// fristNeu: the period of this account was set. The next sync goes by it, whatever the last deletion did.
func (s *server) fristNeu(k accounts.Account) error {
	dir, err := s.dataDir()
	if err != nil {
		return err
	}
	return backup.NewPeriod(dir, k)
}

func (s *server) alteMails(w http.ResponseWriter, r *http.Request) {
	months, _ := strconv.Atoi(r.URL.Query().Get("months"))
	if !slices.Contains(accounts.ServerMonths, months) {
		sendJSON(w, 400, apiError{Error: lang.T("Diese Löschfrist gibt es nicht.")})
		return
	}
	k, err := s.restoreAccount(r.PathValue("name"))
	if err != nil {
		statusFehler(w, err)
		return
	}
	if !backup.MayClear(k) {
		kontoFehler(w, s.fristErlaubt(k.Name, accounts.Patch{ServerMonths: &months}, true))
		return
	}
	s.exklusiv(w, func() {
		dir, connect, err := s.restoreConnect(r.Context(), k.Name, 0)
		if err != nil {
			statusFehler(w, err)
			return
		}
		conn, err := connect(r.Context())
		if err != nil {
			statusFehler(w, err)
			return
		}
		defer conn.Logout()
		n, err := backup.CountOld(r.Context(), conn, dir, k, months, time.Now())
		if err != nil {
			statusFehler(w, err)
			return
		}
		sendJSON(w, 200, n)
	})
}

// LaufGeloescht: what the deletion period of an account took off the server in a run.
type LaufGeloescht struct {
	Account string `json:"account"`
	N       int    `json:"n"`
	Before  string `json:"before,omitempty"` // YYYY-MM-DD; empty in a row for several runs
}

const schrittLoeschen = "clear" // of LaufFehler

// laufGeloescht: the same for an ended backup, and where nothing or not everything could be deleted. That the overview has a question, or that the match
// failed, is said already.
func laufGeloescht(j *backup.Job) (list []LaufGeloescht, fehler []LaufFehler) {
	for _, a := range j.Accounts {
		c, m := a.Clear, a.Match
		if c == nil {
			continue
		}
		if c.N > 0 {
			list = append(list, LaufGeloescht{a.Name, c.N, c.Before})
		}
		if c.Error != "" && (m == nil || m.Error == "" && m.Preview == nil && m.Missing == nil) {
			fehler = append(fehler, LaufFehler{schrittLoeschen, a.Name, lang.T("Alte Mails nicht vom Server gelöscht: ") + c.Error})
		}
	}
	return list, fehler
}

// summeGeloescht adds up what several runs deleted, by account.
func summeGeloescht(runs []laufEintrag) (out []LaufGeloescht) {
	for _, l := range runs {
		for _, d := range l.Deleted {
			if i := slices.IndexFunc(out, func(x LaufGeloescht) bool { return x.Account == d.Account }); i >= 0 {
				out[i].N += d.N
			} else {
				out = append(out, LaufGeloescht{Account: d.Account, N: d.N})
			}
		}
	}
	return out
}
