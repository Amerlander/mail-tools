package server

import (
	"net/http"
	"slices"

	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- API: how many mails each rule has sorted, and which (sorter.SortedMails), for „Regeln“. The numbers come for all
// rules at once, the mails of a rule only when it is opened.

// regelZahlen: since is the first run in the log, as a time; rules counts by rule and account.
type regelZahlen struct {
	Since string                    `json:"since"`
	Rules map[string]map[string]int `json:"rules"`
}

// regelMail: a mail the rule sorted. RunID is the run, and as a time when it was.
type regelMail struct {
	Account string `json:"account"`
	RunID   string `json:"runId"`
	laufMail
}

func (s *server) regelSortiert(w http.ResponseWriter, r *http.Request) {
	mails, since, err := sorter.SortedMails(s.StateDir)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	out := regelZahlen{since, map[string]map[string]int{}}
	for _, m := range mails {
		if out.Rules[m.Rule] == nil {
			out.Rules[m.Rule] = map[string]int{}
		}
		out.Rules[m.Rule][m.Account]++
	}
	sendJSON(w, 200, out)
}

// regelSortiertMails: the mails of one rule (?rule=<id>), newest first; ?account= only those of one account.
func (s *server) regelSortiertMails(w http.ResponseWriter, r *http.Request) {
	rule, account := r.URL.Query().Get("rule"), r.URL.Query().Get("account")
	if rule == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Es fehlt die Regel.")})
		return
	}
	mails, _, err := sorter.SortedMails(s.StateDir)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	ziele := s.zielNamen()
	out := []regelMail{}
	for _, m := range slices.Backward(mails) {
		if m.Rule == rule && (account == "" || m.Account == account) {
			out = append(out, regelMail{m.Account, m.RunID, ziele.mail(m.MovedMail)})
		}
	}
	sendJSON(w, 200, out)
}
