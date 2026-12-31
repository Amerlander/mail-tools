package server

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: any mail of a list, to look at in the mail window (mailfenster.js). A list names its mails by the Message-ID or, where it is about the
// backup, by the folder of the mail in there. What is not backed up yet comes from the mail server, but only on a click.

// mailStelle: where the search index has a mail (?account=, ?messageId= or ?path=), for /api/suche/mail/{id}. 0: it is not backed up yet.
func (s *server) mailStelle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var id int64
	if s.Search != nil {
		var err error
		if path := q.Get("path"); path != "" {
			id, err = s.Search.MailAt(q.Get("account"), path)
		}
		if id == 0 && err == nil { // it may have moved in the backup since
			id, err = s.Search.MailID(q.Get("account"), q.Get("messageId"))
		}
		if err != nil {
			sucheFehler(w, err)
			return
		}
	}
	sendJSON(w, 200, map[string]any{"id": id})
}

// mailHolen fetches a mail from the mail server, like unbestaetigtLaden, wherever it lies there. folder: where the list has it, by the name the
// interface shows; it is looked for there first.
func (s *server) mailHolen(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, MessageID, Folder string }
	if err := body(r, &b); err != nil || b.Account == "" || b.MessageID == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage.")})
		return
	}
	if err := s.pruefeKonten([]string{b.Account}); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	c, _, err := s.postfach(r.Context(), b.Account)
	if err != nil {
		sendJSON(w, 502, apiError{Error: fehlertext(err)})
		return
	}
	defer c.Logout()
	ziele := s.zielNamen()
	raw, err := sorter.LoadAnywhere(r.Context(), c, b.MessageID, func(folder string) bool { return b.Folder != "" && ziele.name(folder) == b.Folder })
	if errors.Is(err, sorter.ErrNowhere) {
		sendJSON(w, 404, apiError{Error: lang.T("Die Mail liegt nicht mehr im Postfach. Du hast sie wohl schon selbst gelöscht.")})
		return
	}
	if err != nil {
		sendJSON(w, 502, apiError{Error: fehlertext(err)})
		return
	}
	s.sendeGeladen(w, b.Account, raw, true)
}

const vonMax = 50 // mails of a sender in one answer

// mailsVon: the backed-up mails of a sender (?address=), the newest first, from ?offset= on.
func (s *server) mailsVon(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	list, total, err := s.Search.FromSender(r.Context(), strings.TrimSpace(q.Get("address")), max(offset, 0), vonMax)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"mails": list, "total": total})
}

// sendeGeladen answers with a mail that is not in the backup like /api/suche/mail/{id}, with the addresses of its frame and of its attachments. It is
// kept in memory for them, and not written anywhere. fremd: others may have written it, so where it comes from and what the rules do with it counts.
func (s *server) sendeGeladen(w http.ResponseWriter, account string, raw []byte, fremd bool) {
	msg, frames, files, err := s.Search.Preview(account, raw)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	g := geladeneMail{rand.Text(), frames, files}
	s.unbestaetigt.mu.Lock()
	s.unbestaetigt.geladen = append(s.unbestaetigt.geladen, g)
	if n := len(s.unbestaetigt.geladen); n > geladenMax {
		s.unbestaetigt.geladen = slices.Delete(s.unbestaetigt.geladen, 0, n-geladenMax)
	}
	s.unbestaetigt.mu.Unlock()
	var regeln *mailRegeln
	if fremd {
		if regeln, err = s.mailRegeln(account, "", raw); err != nil {
			regeln = nil // the mail is worth seeing without them
		}
	} else {
		msg.Origin = nil
	}
	sendJSON(w, 200, struct {
		*search.Message
		Frame string      `json:"frame"`
		Files string      `json:"files"`
		Rules *mailRegeln `json:"rules,omitempty"`
	}{msg, "/api/unbestaetigt/mail/" + g.key + "/koerper", "/api/unbestaetigt/mail/" + g.key + "/anhang", regeln})
}

// entwurfAnsicht: the draft of an agent as it was written last, from drafts.json. Nobody has to open the vault for it. What the owner has changed in
// the mail program since is not in it.
func (s *server) entwurfAnsicht(w http.ResponseWriter, r *http.Request) {
	list, err := s.drafts.Known()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	k, ok := list[r.PathValue("key")]
	if !ok {
		sendJSON(w, 404, apiError{Error: lang.T("Mail-Tools kennt diesen Entwurf nicht mehr. Seite neu laden.")})
		return
	}
	s.sendeGeladen(w, k.Account, k.Mail(), false)
}
