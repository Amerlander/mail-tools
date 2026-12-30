package server

import (
	"context"
	"net/http"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/update"
)

// --- Neue Fassung: ist die Programmdatei seit dem Start ersetzt worden (Config.NeueFassung), bieten Oberflaeche und
// Tray-Menue den Neustart an. Angefordert wartet er, bis weder Sortieren, Sichern, Nachsortieren, Kurzaktion noch
// Indexaufbau laeuft; dann sperrt er neue Vorgaenge und ruft Config.Neustart (startet die neue Fassung und beendet
// diese). Waehrend er wartet, laesst sich weiter alles starten (die Kurzaktion braucht das fuer ihre Schritte),
// nur der Zeitplan setzt aus.
//
// Von selbst (RunSelbstNeustart) fordert ihn Mail-Tools an, wenn es untaetig ist: kein Vorgang laeuft, keine Vorschau
// (auch keine Uebersicht fehlender Mails, kein Vergleich zweier Konten) wartet aufs Anwenden und die Oberflaeche ist seit selbstRuhe nicht bedient worden (regelmaessige Abfragen der Seite,
// Kopfzeile abfrageHeader, zaehlen nicht). Ist ein Neustart gescheitert, versucht er es nicht von selbst wieder.
// A call of an agent counts as use, and an open request holds the restart up; a free time alone does not, the restart
// ends it.

const (
	neustartWartet = "wartet" // angefordert, ein Vorgang laeuft noch
	neustartLaeuft = "laeuft" // nichts mehr los: neue Vorgaenge gesperrt, Config.Neustart aufgerufen
)

const belegtNeustart = "Mail-Tools startet gerade neu (neue Fassung). Einen Moment, dann die Seite neu laden."

var (
	neustartTakt = time.Second
	selbstTakt   = 30 * time.Second
	selbstSetzen = time.Minute     // nach dem Erkennen der neuen Datei (Virenscanner, gleich folgende Landung)
	selbstRuhe   = 5 * time.Minute // nach der letzten Bedienung der Oberflaeche
)

// abfrageHeader: von der Oberflaeche bei regelmaessigen Abfragen gesetzt; sie gelten nicht als Bedienung.
const abfrageHeader = "X-Mail-Abfrage"

// Neustart fordert den Neustart an (false: gibt es hier nicht).
func (S *Server) Neustart() bool { return S.s.neustartAnfordern() }

// RunSelbstNeustart startet die neue Fassung von selbst, sobald Mail-Tools untaetig ist, bis ctx endet.
func (S *Server) RunSelbstNeustart(ctx context.Context) { S.s.selbstNeustart(ctx) }

func (s *server) bedient() { s.bedientAm.Store(time.Now().UnixNano()) }

func (s *server) selbstNeustart(ctx context.Context) {
	t := time.NewTicker(selbstTakt)
	defer t.Stop()
	var erkannt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		f := s.fassungAusgabe()
		if !f.Neu || f.Neustart != "" || f.Fehler != "" {
			continue
		}
		if erkannt.IsZero() {
			erkannt = time.Now()
		}
		if time.Since(erkannt) >= selbstSetzen && s.untaetig() {
			s.neustartAnfordern()
		}
	}
}

// untaetig: nichts laeuft, keine Vorschau wartet, die Oberflaeche ist seit selbstRuhe unbedient.
func (s *server) untaetig() bool {
	if time.Since(time.Unix(0, s.bedientAm.Load())) < selbstRuhe {
		return false
	}
	if s.agentenBeschaeftigt() || s.programmLaeuft() {
		return false
	}
	s.kurz.mu.Lock() // vor s.mu
	defer s.kurz.mu.Unlock()
	if s.kurz.job != nil && s.kurz.job.Status == "running" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.beschaeftigt() != "" || s.answersOpen() || s.indexAussteht() {
		return false
	}
	s.aufraeumen()
	s.resortAufraeumen()
	s.restoreTidy()
	s.transferTidy()
	return len(s.dryRuns) == 0 && len(s.resortPlans) == 0 && len(s.restorePlans) == 0 && s.restoreOverview == nil && s.transferCheck == nil
}

func (s *server) neustartAnfordern() bool {
	if s.Config.Neustart == nil {
		return false
	}
	s.mu.Lock()
	neu := s.neustart == ""
	if neu {
		s.neustart, s.neustartFehler = neustartWartet, ""
	}
	s.mu.Unlock()
	if neu {
		go s.neustartWarten()
	}
	return true
}

func (s *server) neustartWarten() {
	for {
		s.kurz.mu.Lock() // vor s.mu
		kurz := s.kurz.job != nil && s.kurz.job.Status == "running"
		assistent := s.programmLaeuft()
		s.mu.Lock()
		frei := !kurz && !assistent && s.beschaeftigt() == "" && !s.answersOpen() && !s.indexAussteht()
		if frei {
			s.neustart = neustartLaeuft
		}
		s.mu.Unlock()
		s.kurz.mu.Unlock()
		if frei {
			if s.Search != nil {
				s.Search.PauseOld() // goes on in the new version
			}
			if err := s.Config.Neustart(); err != nil { // laeuft weiter wie bisher
				s.mu.Lock()
				s.neustart, s.neustartFehler = "", lang.T("Neustart fehlgeschlagen: ")+fehlertext(err)
				s.indexNachholen(false)
				s.mu.Unlock()
			}
			return
		}
		time.Sleep(neustartTakt)
	}
}

func (s *server) neustartStand() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.neustart
}

type fassungAusgabe struct {
	Neu      bool   `json:"neu"`                // Programmdatei ersetzt, Neustart moeglich
	Neustart string `json:"neustart,omitempty"` // wartet, laeuft
	Fehler   string `json:"fehler,omitempty"`   // der letzte Neustart scheiterte

	Update *update.Status `json:"update,omitempty"` // of a release (update.go)
}

func (s *server) fassungAusgabe() fassungAusgabe {
	a := fassungAusgabe{Neu: s.NeueFassung != nil && s.Config.Neustart != nil && s.NeueFassung()}
	s.mu.Lock()
	a.Neustart, a.Fehler = s.neustart, s.neustartFehler
	s.mu.Unlock()
	if s.Update != nil {
		if st := s.Update.Status(); st.Checks {
			a.Update = &st
		}
	}
	return a
}

func (s *server) fassungGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.fassungAusgabe())
}

func (s *server) neustartPost(w http.ResponseWriter, r *http.Request) {
	if !s.fassungAusgabe().Neu {
		sendJSON(w, 400, apiError{Error: lang.T("Es ist keine neue Fassung installiert.")})
		return
	}
	s.neustartAnfordern()
	sendJSON(w, 200, s.fassungAusgabe())
}
