package server

import (
	"net/http"

	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- The language of the interface (internal/lang). The page knows its own from <html lang> and loads anew once another one is chosen; menu,
// notifications and what the server says follow at once.

// sprachePut {language}: „de“ or „en“
func (s *server) sprachePut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Language lang.Language `json:"language"`
	}
	if err := body(r, &b); err != nil || !lang.Valid(b.Language) {
		sendJSON(w, 400, apiError{Error: lang.T("Diese Sprache gibt es nicht.")})
		return
	}
	if err := s.ordnerBenennen(b.Language); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	if err := lang.Choose(s.Home, b.Language); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, b)
}

// ordnerBenennen: the names of the target folders follow the language only until there is an account. Afterwards, and where mails were sorted
// before, the folders are on a mail server and stay what they are.
func (s *server) ordnerBenennen(l lang.Language) error {
	if s.Accounts == nil || s.Rules == nil {
		return nil
	}
	if list, err := s.Accounts.List(); err != nil || len(list) > 0 {
		return nil
	}
	if runs, err := sorter.ListRuns(s.StateDir, 1); err != nil || len(runs) > 0 {
		return nil
	}
	return s.Rules().NameFolders(l)
}
