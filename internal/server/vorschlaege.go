package server

import (
	"context"
	"net/http"
	"slices"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- „Zum Durchgehen“ on the overview: the mails the last run left in the inbox for the owner to notice (sorter/suggest.go), because their rule
// only suggests or waits until they are read. One click marks them as read and moves them, one by one, by day or by folder; undone like
// „Falscher Ordner“ (korrekturZurueck).

type vorschlag struct {
	Account   string `json:"account"`
	MessageID string `json:"messageId"`
	From      string `json:"from"`
	Subject   string `json:"subject"`
	At        string `json:"at,omitempty"` // when it arrived
	Folder    string `json:"folder"`       // where it goes
	Rule      string `json:"rule"`
	Read      bool   `json:"read,omitempty"` // it goes there by itself once it is read
}

// uebersichtVorschlaege: of all accounts that still sort, the newest first.
func (s *server) uebersichtVorschlaege(now time.Time) ([]vorschlag, error) {
	out := []vorschlag{}
	all, err := sorter.Suggestions(s.StateDir, now)
	if err != nil || len(all) == 0 {
		return out, err
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	ziele := s.zielNamen()
	for _, k := range konten {
		if !k.Sorter.Enabled {
			continue
		}
		for _, x := range all[k.Name] {
			out = append(out, vorschlag{k.Name, x.MessageID, x.From, x.Subject, x.At, ziele.name(x.Dest), x.Rule, x.Read})
		}
	}
	slices.SortStableFunc(out, func(a, b vorschlag) int { return parseZeit(b.At).Compare(parseZeit(a.At)) })
	return out, nil
}

type mailKennung struct{ Account, MessageID string }

// vorschlagAngaben reads which mails are meant, by account in the order given; false: answered with an error already.
func (s *server) vorschlagAngaben(w http.ResponseWriter, r *http.Request, b any, mails *[]mailKennung) (konten []string, ids map[string][]string, ok bool) {
	if err := body(r, b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return nil, nil, false
	}
	ids = map[string][]string{}
	for _, m := range *mails {
		if m.Account == "" || m.MessageID == "" {
			sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage.")})
			return nil, nil, false
		}
		if ids[m.Account] == nil {
			konten = append(konten, m.Account)
		}
		ids[m.Account] = append(ids[m.Account], m.MessageID)
	}
	if len(konten) == 0 {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage.")})
		return nil, nil, false
	}
	if err := s.pruefeKonten(konten); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return nil, nil, false
	}
	return konten, ids, true
}

type wegsortiert struct {
	Moved   int      `json:"moved"`
	Gone    int      `json:"gone"`    // no longer in the inbox
	Starred int      `json:"starred"` // starred meanwhile, so they stay
	Folders []string `json:"folders"`
	Runs    []struct {
		Account string `json:"account"`
		RunID   string `json:"runId"`
	} `json:"runs"` // to undo it
	Backup string       `json:"backup"`
	Errors []LaufFehler `json:"errors,omitempty"` // accounts in which it did not work, or not for all mails
}

// vorschlaegePost: „Wegsortieren“ for one mail or a whole group. An account that does not answer does not hold up the others.
func (s *server) vorschlaegePost(w http.ResponseWriter, r *http.Request) {
	var b struct{ Mails []mailKennung }
	konten, ids, ok := s.vorschlagAngaben(w, r, &b, &b.Mails)
	if !ok {
		return
	}
	s.mitKorrektur(w, func() bool {
		ziele, err := s.Rules().Folders()
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return false
		}
		out := wegsortiert{Folders: []string{}, Backup: backupOhne}
		ctx := context.Background() // closing the page must not cut it off halfway
		for _, account := range konten {
			if err := s.wegsortieren(ctx, account, ids[account], ziele, &out); err != nil {
				out.Errors = append(out.Errors, LaufFehler{Account: account, Text: fehlertext(err)})
			}
		}
		if len(out.Errors) > 0 && out.Moved == 0 {
			sendJSON(w, 502, apiError{Error: out.Errors[0].Text})
		} else {
			sendJSON(w, 200, out)
		}
		return out.Backup != backupOhne
	})
}

func (s *server) wegsortieren(ctx context.Context, account string, ids []string, ziele rules.Folders, out *wegsortiert) error {
	c, conf, err := s.postfachZumSortieren(ctx, account)
	if err != nil {
		return err
	}
	defer c.Logout()
	s.folgeKorrektur(account, "", sorter.Layout{}, false) // what came before
	r, err := sorter.MoveSuggested(ctx, c, s.StateDir, account, conf, ids, ziele)
	s.ordnerNachVerschieben(account, nil, err)
	if r == nil {
		return err
	}
	if len(r.Created) > 0 {
		s.Accounts.FoldersExist(account, r.Created)
	}
	out.Moved, out.Gone, out.Starred = out.Moved+len(r.Moved), out.Gone+r.Gone, out.Starred+r.Starred
	if len(r.Moved) > 0 {
		out.Runs = append(out.Runs, struct {
			Account string `json:"account"`
			RunID   string `json:"runId"`
		}{account, r.RunID})
		out.Backup = schlechter(out.Backup, s.folgeKorrektur(account, r.RunID, r.Layout, false))
	}
	for _, d := range r.Dests {
		if name := zielNamen(ziele).name(d); !slices.Contains(out.Folders, name) {
			out.Folders = append(out.Folders, name)
		}
	}
	return err
}

// vorschlaegeLassen: these mails stay in the inbox and are not suggested again (keep), or are after all.
func (s *server) vorschlaegeLassen(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Mails []mailKennung
		Keep  bool
	}
	konten, ids, ok := s.vorschlagAngaben(w, r, &b, &b.Mails)
	if !ok {
		return
	}
	for _, account := range konten {
		if err := sorter.KeepSuggested(s.StateDir, account, ids[account], b.Keep); err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// vorschlagMail: where the preview finds a mail: its ID in the search index, for /api/suche/mail/{id}. Without one it is not backed up yet.
func (s *server) vorschlagMail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var id int64
	if s.Search != nil {
		var err error
		if id, err = s.Search.MailID(q.Get("account"), q.Get("messageId")); err != nil {
			sucheFehler(w, err)
			return
		}
	}
	sendJSON(w, 200, map[string]any{"id": id})
}

// vorgeschlagen: the mails to go through as offeneMails gives them, to load one from the mail server.
func (s *server) vorgeschlagen() ([]sorter.AsideMail, error) {
	all, err := sorter.Suggestions(s.StateDir, time.Now())
	var out []sorter.AsideMail
	for account, list := range all {
		for _, x := range list {
			out = append(out, sorter.AsideMail{RunKey: sorter.RunKey{Account: account},
				MovedMail: sorter.MovedMail{Dest: x.Source, Rule: x.Rule, From: x.From, Subject: x.Subject, MessageID: x.MessageID}})
		}
	}
	return out, err
}
