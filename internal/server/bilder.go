package server

import (
	"net/http"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
)

// --- „Einstellungen › Programm“, images in the backup (internal/backup/images.go): off unless the owner switches it on.

type bilderStand struct {
	Load bool `json:"load"`
}

func (s *server) bilderGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, bilderStand{s.Backup.LoadsImages()})
}

// bilderPut {load}: load images from the internet while backing up?
func (s *server) bilderPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Load *bool `json:"load"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Load == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte angeben, ob Bilder geladen werden.")})
		return
	}
	if err := s.Backup.SetLoadsImages(*b.Load); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	s.bilderGet(w, r)
}

// spamKenner: what tells spam in the inbox while the backup loads images. It goes by what sorting goes by, because the backup comes first.
func (s *server) spamKenner(account string) (backup.SpamCheck, error) {
	rs, err := s.Rules().Load(account)
	if err != nil {
		return nil, err
	}
	senders, err := s.bekannte(account)
	if err != nil {
		return nil, err
	}
	return backup.SpamByRules(rs, s.Search.Judge(account), senders), nil
}
