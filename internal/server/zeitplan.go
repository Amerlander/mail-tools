package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/lang"
)

// --- Zeitplan: synchronisieren (kurz.go) alle N Stunden, solange Mail-Tools laeuft (Tray-Symbol). Einstellung und
// letzter Lauf in schedule.json im Datenordner. Gezaehlt wird ab dem letzten Lauf (auch von Hand gestartet) oder
// ab dem Einschalten; ist ein Lauf beim Start schon faellig, kommt er nach einer kurzen Wartezeit.

// ZeitplanStunden: erlaubte Abstaende (0: aus).
var ZeitplanStunden = []int{0, 1, 2, 3, 4, 6, 8, 12, 24}

const (
	zeitplanStartPause = 2 * time.Minute  // nach dem Programmstart (Netz, Anmeldung)
	zeitplanNochmal    = 10 * time.Minute // war gerade etwas anderes belegt
)

// Zeitplan ist der Inhalt von schedule.json.
type Zeitplan struct {
	IntervalHours int `json:"intervalHours"` // 0: aus
	// Between: how soon mails that come in between two runs are saved and sorted (between.go); empty: at once
	Between string `json:"between,omitempty"`
	// Steps: until the methods (methode.go) these were ticks for all accounts, and an earlier version still goes by them; written to match (schritteSchreiben)
	Steps     *Schritte     `json:"steps,omitempty"`
	Since     string        `json:"since,omitempty"`     // only of an earlier version, which had one date for all accounts (umstellen)
	ChangedAt string        `json:"changedAt,omitempty"` // Abstand zuletzt geaendert
	LastRun   *ZeitplanLauf `json:"lastRun,omitempty"`
	// SavedFrom: accounts that were not backed up before the methods, and the day from which on they are, for a note at the account
	SavedFrom map[string]string `json:"savedFrom,omitempty"`
}

// Schritte: what a run does, always in this order.
type Schritte struct {
	Backup bool `json:"backup"` // save the mails
	Server bool `json:"server"` // sort the mailboxes with „Postfach sortieren“
}

// live: new mails do not wait for the next whole run.
func (z Zeitplan) live() bool { return z.IntervalHours > 0 && z.between() != betweenNever }

// today: an earlier version could look for new mails every hour, and only sorted them. A whole run does the same and more.
func (z Zeitplan) today() Zeitplan {
	if z.Between == betweenHourly {
		z.Between = betweenNever
		if z.IntervalHours > 0 {
			z.IntervalHours = 1
		}
	}
	return z
}

// onceADay: in earlier versions the hours and how soon new mails are sorted were two settings, and a new mail was backed up by the whole run alone, so that ran every
// few hours beside it. Now new mails are backed up as they come in, and the page offers both as one choice, with a whole run once a day. Called at the start.
func (s *server) onceADay() {
	if z := s.zeitplanLesen(); z.live() && z.IntervalHours < 24 {
		s.zeitplanSchreiben(func(z *Zeitplan) { z.IntervalHours = 24 }) // if it cannot be written, the old hours go on, and the page says which
	}
}

// schritte: what a run of an earlier version did, for changing over (umstellen). A schedule from before there was the choice sorted the server. Without
// one nobody had said that the server may be changed. There was a step that sorted the backup alone („resort“): a file with only that one ticked saves the mails.
func (z Zeitplan) schritte() Schritte {
	switch {
	case z.Steps == nil:
		return Schritte{Backup: true, Server: z.IntervalHours > 0}
	case *z.Steps == Schritte{}:
		return Schritte{Backup: true}
	}
	return *z.Steps
}

// ZeitplanLauf: die letzte Kurzaktion, gleich wer sie gestartet hat.
type ZeitplanLauf struct {
	At      string `json:"at"`
	Trigger string `json:"trigger"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Problem bool   `json:"problem,omitempty"`
}

type zeitplanZustand struct {
	mu        sync.Mutex
	geaendert chan struct{}
	nochmal   time.Time // nach „belegt“ frueher wieder versuchen
	ab        time.Time // erster Lauf fruehestens (Programmstart + Pause)
}

func parseZeit(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (s *server) zeitplanLesen() Zeitplan {
	var z Zeitplan
	if s.ZeitplanFile == "" {
		return z
	}
	s.zeitplan.mu.Lock()
	defer s.zeitplan.mu.Unlock()
	b, err := os.ReadFile(s.ZeitplanFile)
	if err == nil {
		json.Unmarshal(b, &z)
	}
	return z.today()
}

func (s *server) zeitplanSchreiben(fn func(z *Zeitplan)) (Zeitplan, error) {
	if s.ZeitplanFile == "" {
		return Zeitplan{}, lang.Error("Kein Datenordner für den Zeitplan.")
	}
	s.zeitplan.mu.Lock()
	defer s.zeitplan.mu.Unlock()
	var z Zeitplan
	if b, err := os.ReadFile(s.ZeitplanFile); err == nil {
		json.Unmarshal(b, &z)
	}
	z = z.today()
	fn(&z)
	b, err := json.MarshalIndent(z, "", "  ")
	if err != nil {
		return z, err
	}
	if err := os.MkdirAll(filepath.Dir(s.ZeitplanFile), 0o755); err != nil {
		return z, err
	}
	tmp := s.ZeitplanFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return z, err
	}
	if err := os.Rename(tmp, s.ZeitplanFile); err != nil {
		return z, err
	}
	select {
	case s.zeitplan.geaendert <- struct{}{}:
	default:
	}
	return z, nil
}

func (s *server) zeitplanLaufMerken(l ZeitplanLauf) {
	if s.ZeitplanFile == "" {
		return
	}
	s.zeitplanSchreiben(func(z *Zeitplan) { z.LastRun = &l })
}

// naechsterLauf: wann der Zeitplan das naechste Mal startet (Null: aus).
func (s *server) naechsterLauf(z Zeitplan) time.Time {
	if z.IntervalHours <= 0 {
		return time.Time{}
	}
	basis := parseZeit(z.ChangedAt)
	if z.LastRun != nil {
		if t := parseZeit(z.LastRun.At); t.After(basis) {
			basis = t
		}
	}
	next := basis.Add(time.Duration(z.IntervalHours) * time.Hour)
	s.zeitplan.mu.Lock()
	defer s.zeitplan.mu.Unlock()
	if next.Before(s.zeitplan.ab) {
		next = s.zeitplan.ab
	}
	if next.Before(s.zeitplan.nochmal) {
		next = s.zeitplan.nochmal
	}
	return next
}

// zeitplanLaufen prueft alle 30 Sekunden (Uhrzeit, damit Standby den Plan nicht verschiebt), ob ein Lauf faellig ist.
func (s *server) zeitplanLaufen(ctx context.Context) {
	s.zeitplan.mu.Lock()
	s.zeitplan.ab = time.Now().Add(zeitplanStartPause)
	s.zeitplan.mu.Unlock()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.zeitplan.geaendert:
		}
		next := s.naechsterLauf(s.zeitplanLesen())
		if next.IsZero() || time.Now().Before(next) || s.neustartStand() != "" { // vor dem Neustart nichts Neues
			continue
		}
		if _, err := s.startKurz("", "", VonZeitplan); err != nil {
			s.zeitplan.mu.Lock()
			s.zeitplan.nochmal = time.Now().Add(zeitplanNochmal)
			s.zeitplan.mu.Unlock()
			var he *httpFehler
			if !errors.As(err, &he) || he.status != 409 {
				// nicht nur belegt: als Lauf merken und melden, damit es nicht alle 10 Minuten wieder scheitert
				erg := KurzErgebnis{Trigger: VonZeitplan, Status: "error", Message: lang.T("Nicht synchronisiert: ") + err.Error(), Problem: true}
				s.laufMerken(Lauf{ID: newID(), At: isoNow(), Trigger: VonZeitplan, Status: erg.Status,
					Errors: []LaufFehler{{Step: schrittSortieren, Text: err.Error()}}})
				s.zeitplanLaufMerken(ZeitplanLauf{At: isoNow(), Trigger: VonZeitplan, Status: erg.Status, Message: erg.Message, Problem: true})
				if s.OnKurzEnde != nil {
					s.OnKurzEnde(erg)
				}
			}
		}
	}
}

// --- API

type zeitplanAusgabe struct {
	Zeitplan
	Steps     Schritte       `json:"steps"` // what a run does, by the methods of the accounts
	Does      string         `json:"does"`  // the same as one method or „mixed“ (laufTut)
	NextRunAt string         `json:"nextRunAt,omitempty"`
	Running   bool           `json:"running"`
	Choices   []int          `json:"choices"`
	Autostart autostartStand `json:"autostart"`
	Notes     []string       `json:"betweenNotes,omitempty"` // where new mails are noticed otherwise than chosen
}

type autostartStand struct {
	Supported bool   `json:"supported"`
	Enabled   bool   `json:"enabled"`
	Hinweis   string `json:"hinweis,omitempty"`
}

// Autostart richtet den Start mit der Anmeldung ein (nil: gibt es auf diesem System nicht).
type Autostart interface {
	// Status: eingerichtet? hinweis: warum es nicht geht oder was eingerichtet ist (leer: alles klar)
	Status() (enabled bool, hinweis string, err error)
	Set(on bool) error
}

func (s *server) autostartStand() autostartStand {
	if s.Autostart == nil {
		return autostartStand{Hinweis: lang.T("Nur unter Windows und auf dem Mac.")}
	}
	on, hinweis, err := s.Autostart.Status()
	if err != nil {
		return autostartStand{Supported: false, Hinweis: fehlertext(err)}
	}
	return autostartStand{Supported: true, Enabled: on, Hinweis: hinweis}
}

func (s *server) zeitplanAusgabe() zeitplanAusgabe {
	z := s.zeitplanLesen()
	out := zeitplanAusgabe{Zeitplan: z, Steps: s.schritteJetzt(), Does: s.laufTut(), Running: s.kurzLaeuft(), Choices: ZeitplanStunden, Autostart: s.autostartStand()}
	if next := s.naechsterLauf(z); !next.IsZero() {
		out.NextRunAt = next.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	out.Between = z.between()
	if z.IntervalHours > 0 && s.Accounts != nil {
		out.Notes = s.betweenNotes(z)
	}
	return out
}

func (s *server) zeitplanGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.zeitplanAusgabe())
}

// PUT /api/zeitplan: intervalHours and/or between (between.go).
func (s *server) zeitplanPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IntervalHours *int    `json:"intervalHours"`
		Between       *string `json:"between"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.IntervalHours != nil && !slices.Contains(ZeitplanStunden, *b.IntervalHours) {
		sendJSON(w, 400, apiError{Error: lang.T("Abstand nur 1, 2, 3, 4, 6, 8, 12 oder 24 Stunden (oder aus)."), Field: "intervalHours"})
		return
	}
	if b.Between != nil && !slices.Contains(betweenChoices, *b.Between) {
		sendJSON(w, 400, apiError{Error: lang.T("Unbekannte Einstellung für neue Mails: ") + *b.Between, Field: "between"})
		return
	}
	err := s.schritteSchreiben() // before the first schedule: an earlier version would let it sort the server
	if err == nil {
		_, err = s.zeitplanSchreiben(func(z *Zeitplan) {
			if b.IntervalHours != nil && *b.IntervalHours != z.IntervalHours {
				z.IntervalHours = *b.IntervalHours
				z.ChangedAt = isoNow()
			}
			if b.Between != nil {
				z.Between = *b.Between
			}
		})
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, s.zeitplanAusgabe())
}

func (s *server) autostartPut(w http.ResponseWriter, r *http.Request) {
	var b struct{ Enabled bool }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if s.Autostart == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Start mit der Anmeldung gibt es nur unter Windows und auf dem Mac.")})
		return
	}
	if err := s.Autostart.Set(b.Enabled); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, s.zeitplanAusgabe())
}
