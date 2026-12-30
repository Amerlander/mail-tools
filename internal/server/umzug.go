package server

import (
	"errors"
	"net/http"

	"mail-tools/internal/lang"
	"mail-tools/internal/umzug"
)

// --- A home for the program (internal/umzug): started from the downloads folder or a temporary one and without data, it
// offers to move. The page asks before anything else (umzug.js), so that nothing is written into that folder meanwhile.

// Umzug moves the program (umzug.Mover).
type Umzug interface {
	Offer() (umzug.Offer, bool)
	Check(dir string) (umzug.Target, error)
	Move(dir string, renew bool) (umzug.Result, error)
	Stay() error
}

type umzugOut struct {
	Home  string       `json:"home"`            // the data folder: another one means that the moved program answers
	Offer *umzug.Offer `json:"offer,omitempty"` // nothing to ask without it
}

func (s *server) umzugGet(w http.ResponseWriter, r *http.Request) {
	out := umzugOut{Home: s.Home}
	if s.Umzug != nil {
		if o, ok := s.Umzug.Offer(); ok {
			out.Offer = &o
		}
	}
	sendJSON(w, 200, out)
}

type umzugIn struct {
	Dir    string
	Update bool // the button said „Aktualisieren“: put this newer program in the place of the one there
}

func umzugBody(r *http.Request) (b umzugIn) {
	body(r, &b)
	return b
}

func umzugFehler(w http.ResponseWriter, err error) {
	var e *umzug.Error
	if errors.As(err, &e) {
		sendJSON(w, 400, apiError{Error: e.Text, Field: "dir"})
		return
	}
	sendJSON(w, 500, apiError{Error: fehlertext(err)})
}

func (s *server) umzugPruefen(w http.ResponseWriter, r *http.Request) {
	t, err := s.Umzug.Check(umzugBody(r).Dir)
	if err != nil {
		umzugFehler(w, err)
		return
	}
	sendJSON(w, 200, t)
}

func (s *server) umzugBleiben(w http.ResponseWriter, r *http.Request) {
	if err := s.Umzug.Stay(); err != nil {
		umzugFehler(w, err)
		return
	}
	s.regelnAnlegen()
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// umzugPost moves, with everything else locked as during a restart. Once the answer is out, this program ends.
func (s *server) umzugPost(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	grund := s.belegt()
	if s.neustart != "" {
		grund = lang.Word(belegtNeustart)
	}
	if grund != "" {
		s.mu.Unlock()
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	s.neustart = neustartLaeuft
	s.mu.Unlock()
	in := umzugBody(r)
	out, err := s.Umzug.Move(in.Dir, in.Update)
	if err != nil {
		s.mu.Lock()
		s.neustart = ""
		s.mu.Unlock()
		umzugFehler(w, err)
		return
	}
	sendJSON(w, 200, out)
	s.UmzugEnde()
}
