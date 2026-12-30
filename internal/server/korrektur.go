package server

import (
	"context"
	"errors"
	"net/http"

	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- API: „Falscher Ordner“ (sorter.Correct): one sorted mail to another folder or back to the inbox, and back again. It
// takes a few seconds and answers with the result instead of starting a job, so that a dry run shown on the page stays.
// The backup follows (mitziehen.go), if the mail is in it.

const belegtKorrektur = "Gerade wird eine einzelne Mail verschoben. Einen Moment, dann erneut versuchen."

// vonHand: where the owner put a mail, in the lists of the runs.
type vonHand struct {
	Folder string `json:"folder"`
	RunID  string `json:"runId"`
}

func (z zielNamen) vonHand(h *sorter.ByHand) *vonHand {
	if h == nil {
		return nil
	}
	return &vonHand{z.name(h.Dest), h.RunID}
}

// mitKorrektur holds the locks of a run that changes the backup while fn works; fn says whether it did.
func (s *server) mitKorrektur(w http.ResponseWriter, fn func() bool) {
	if s.kurzLaeuft() { // not in between its steps either
		sendJSON(w, http.StatusConflict, apiError{Error: lang.T("Gerade wird synchronisiert. Bitte warten, bis es fertig ist.")})
		return
	}
	s.sperreVorIndex()
	if grund := s.belegtOderIndex(); grund != "" {
		s.indexNachholen(false)
		s.mu.Unlock()
		sendJSON(w, http.StatusConflict, apiError{Error: grund})
		return
	}
	s.korrektur = true
	s.mu.Unlock()
	geaendert := false
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.korrektur = false
		s.indexNachholen(geaendert)
	}()
	geaendert = fn()
}

// postfach logs in to the account to read (Windows Hello may ask).
func (s *server) postfach(ctx context.Context, account string) (*sorter.IMAP, sorter.Conf, error) {
	conf, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, account, nil)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, conf, err
	}
	c, err := sorter.Connect(ctx, cred, s.IMAP)
	return c, conf, err
}

// postfachZumSortieren logs in to move mails. Only an account that is sorted on the server allows that (sorter.ConnectToSort).
func (s *server) postfachZumSortieren(ctx context.Context, account string) (*sorter.IMAP, sorter.Conf, error) {
	if err := sorter.MayMove(s.Accounts, account); err != nil { // before anyone is asked for the vault
		return nil, sorter.Conf{}, err
	}
	conf, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, account, nil)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, conf, err
	}
	c, err := sorter.ConnectToSort(ctx, s.Accounts, account, cred, s.IMAP)
	return c, conf, err
}

type korrekturAnfrage struct{ Account, RunID, MessageID, Folder string }

// korrekturAngaben reads the request; false: answered with an error already.
func (s *server) korrekturAngaben(w http.ResponseWriter, r *http.Request) (b korrekturAnfrage, ok bool) {
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return b, false
	}
	if b.Account == "" || b.RunID == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Postfach und Lauf angeben.")})
		return b, false
	}
	if err := s.pruefeKonten([]string{b.Account}); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return b, false
	}
	return b, true
}

func (s *server) korrekturFehler(w http.ResponseWriter, err error) {
	var weg *sorter.GoneError
	var ordnerWeg *sorter.GoneTargetError
	switch {
	case errors.As(err, &ordnerWeg):
		sendJSON(w, 409, apiError{Error: err.Error()})
	case errors.As(err, &weg):
		sendJSON(w, 404, apiError{Error: lang.T("Die Mail liegt nicht mehr in „%s“. Du hast sie wohl schon selbst verschoben oder gelöscht. Geändert wurde nichts.", s.zielNamen().wort(weg.Folder))})
	case errors.Is(err, sorter.ErrNoMessageID), errors.Is(err, sorter.ErrNoTarget), errors.Is(err, sorter.ErrNotInLog):
		sendJSON(w, 400, apiError{Error: err.Error()})
	case errors.Is(err, sorter.ErrMoveUndone), errors.Is(err, sorter.ErrAlreadyIn):
		sendJSON(w, 409, apiError{Error: err.Error()})
	default:
		sendJSON(w, 502, apiError{Error: fehlertext(err)})
	}
}

// wort: a folder in a sentence.
func (z zielNamen) wort(dest string) string {
	if o := z.name(dest); o != "INBOX" {
		return o
	}
	return lang.Word("Posteingang")
}

func (s *server) korrekturPost(w http.ResponseWriter, r *http.Request) {
	b, ok := s.korrekturAngaben(w, r)
	if !ok {
		return
	}
	if b.MessageID == "" {
		s.korrekturFehler(w, sorter.ErrNoMessageID) // before anyone is asked for the vault
		return
	}
	s.mitKorrektur(w, func() bool {
		ziele, err := s.Rules().Folders()
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		ctx := context.Background() // closing the page must not cut it off halfway
		c, conf, err := s.postfachZumSortieren(ctx, b.Account)
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		defer c.Logout()
		s.folgeKorrektur(b.Account, "", sorter.Layout{}, false) // what came before
		k, err := sorter.Correct(ctx, c, s.StateDir, sorter.RunKey{Account: b.Account, RunID: b.RunID}, conf, b.MessageID, b.Folder, ziele)
		s.ordnerNachVerschieben(b.Account, k, err)
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		imBackup := s.folgeKorrektur(b.Account, k.RunID, k.Layout, false)
		sendJSON(w, 200, map[string]any{"runId": k.RunID, "folder": zielNamen(ziele).name(k.Dest), "backup": imBackup})
		return imBackup != backupOhne
	})
}

// korrekturZurueck undoes a correction; an ordinary run is undone as a job (sorterUndo).
func (s *server) korrekturZurueck(w http.ResponseWriter, r *http.Request) {
	b, ok := s.korrekturAngaben(w, r)
	if !ok {
		return
	}
	s.mitKorrektur(w, func() bool {
		k, err := sorter.FindCorrection(s.StateDir, sorter.RunKey{Account: b.Account, RunID: b.RunID})
		if err == nil && k == nil {
			err = sorter.ErrMoveUndone
		}
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		ctx := context.Background()
		c, _, err := s.postfachZumSortieren(ctx, b.Account)
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		defer c.Logout()
		s.folgeKorrektur(b.Account, "", sorter.Layout{}, false) // what came before
		res, err := sorter.UndoRun(ctx, c, s.StateDir, b.Account, b.RunID, nil)
		if err != nil {
			s.korrekturFehler(w, err)
			return false
		}
		imBackup := s.folgeKorrektur(b.Account, b.RunID, sorter.Layout{}, true)
		sendJSON(w, 200, map[string]any{"restored": res.Restored, "folder": s.zielNamen().name(k.From), "inbox": len(res.Inbox), "backup": imBackup})
		return imBackup != backupOhne
	})
}
