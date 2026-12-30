package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/lang"
)

// --- Senders the owner does not want to see under „Braucht dich“, in hidden-senders.json in the data folder. They are
// left out when the overview is shown, not when a run is recorded, so taking one back works at once. Sorting knows
// nothing of them. An address counts exactly (without case) and for all accounts.

// AusgeblendeterAbsender is one entry of hidden-senders.json.
type AusgeblendeterAbsender struct {
	Address string `json:"address"` // lower case
	Name    string `json:"name,omitempty"`
	At      string `json:"at"` // hidden since
}

type ausgeblendetDatei struct {
	Senders []AusgeblendeterAbsender `json:"senders"`
}

type ausgeblendetZustand struct{ mu sync.Mutex }

var errAusgeblendetUnlesbar = lang.Error("Nichts gespeichert: Die Liste der nicht gemeldeten Absender (hidden-senders.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// ausgeblendetLaden: oldest first; no file is an empty list. Call under s.ausgeblendet.mu.
func (s *server) ausgeblendetLaden() ([]AusgeblendeterAbsender, error) {
	b, err := os.ReadFile(s.AusgeblendetFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var d ausgeblendetDatei
	if err != nil || json.Unmarshal(b, &d) != nil || d.Senders == nil {
		return nil, errAusgeblendetUnlesbar
	}
	return d.Senders, nil
}

// ausgeblendetListe: the hidden senders, newest first. If the file cannot be read, none is hidden.
func (s *server) ausgeblendetListe() []AusgeblendeterAbsender {
	out := []AusgeblendeterAbsender{}
	if s.AusgeblendetFile == "" {
		return out
	}
	s.ausgeblendet.mu.Lock()
	defer s.ausgeblendet.mu.Unlock()
	list, _ := s.ausgeblendetLaden()
	out = append(out, list...)
	slices.Reverse(out)
	return out
}

// ausgeblendetAendern never writes over a file it cannot read.
func (s *server) ausgeblendetAendern(fn func([]AusgeblendeterAbsender) []AusgeblendeterAbsender) error {
	if s.AusgeblendetFile == "" {
		return lang.Error("Kein Datenordner für die Liste der nicht gemeldeten Absender.")
	}
	s.ausgeblendet.mu.Lock()
	defer s.ausgeblendet.mu.Unlock()
	list, err := s.ausgeblendetLaden()
	if err != nil {
		return err
	}
	d := ausgeblendetDatei{Senders: append([]AusgeblendeterAbsender{}, fn(list)...)}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.AusgeblendetFile), 0o755); err != nil {
		return err
	}
	tmp := s.AusgeblendetFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.AusgeblendetFile)
}

// absenderAusblenden: „Nicht mehr melden“, absenderMelden: „Wieder melden“. Both may be repeated.
func (s *server) absenderAusblenden(w http.ResponseWriter, r *http.Request) {
	s.absenderSetzen(w, r, true)
}
func (s *server) absenderMelden(w http.ResponseWriter, r *http.Request) {
	s.absenderSetzen(w, r, false)
}

func (s *server) absenderSetzen(w http.ResponseWriter, r *http.Request, ausblenden bool) {
	var b struct{ Address, Name string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	address := strings.ToLower(strings.TrimSpace(b.Address))
	if address == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Es fehlt die Adresse des Absenders.")})
		return
	}
	err := s.ausgeblendetAendern(func(list []AusgeblendeterAbsender) []AusgeblendeterAbsender {
		gleich := func(a AusgeblendeterAbsender) bool { return strings.EqualFold(a.Address, address) }
		if !ausblenden {
			return slices.DeleteFunc(list, gleich)
		}
		if slices.ContainsFunc(list, gleich) {
			return list
		}
		return append(list, AusgeblendeterAbsender{address, strings.TrimSpace(b.Name), isoNow()})
	})
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}
