package server

import (
	"net/http"

	"mail-tools/internal/lang"
)

// --- API: the period of the last place (internal/backup/expire.go). The overview (uebersicht.go) has the question, GET /api/backup/expired?id=…&account=… the
// list of a mailbox, and POST answers it: {id, answer: "later"} or {id, answer: "delete", accounts, confirm: true}. There is no tool for it: an agent can
// neither set the period nor confirm a deletion.

func (s *server) expiredMails(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.Upkeep.ExpiredMails(q.Get("id"), q.Get("account"))
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"mails": list})
}

func (s *server) expiredAnswer(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID, Answer string
		Accounts   []string
		Confirm    bool
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	var err error
	switch {
	case b.Answer == "later":
		err = s.Upkeep.Postpone(b.ID)
	case b.Answer == "delete" && b.Confirm:
		err = s.Upkeep.DeleteExpired(b.ID, b.Accounts)
	default:
		sendJSON(w, 400, apiError{Error: lang.T("Diese Mails werden nur gelöscht, wenn du es ausdrücklich bestätigst.")})
		return
	}
	if err != nil {
		statusFehler(w, err)
		return
	}
	st, err := s.Upkeep.Expiry()
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, st)
}
