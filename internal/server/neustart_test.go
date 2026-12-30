package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNeustart(t *testing.T) {
	neustartTakt = 10 * time.Millisecond
	neu := false
	gestartet := make(chan struct{}, 1)
	fehlschlag := true
	srv := New(Config{Port: 4780, Token: token,
		NeueFassung: func() bool { return neu },
		Neustart: func() error {
			gestartet <- struct{}{}
			if fehlschlag {
				return errors.New("Datei fehlt")
			}
			return nil
		},
	})
	s := srv.s
	fassung := func() fassungAusgabe {
		var f fassungAusgabe
		json.Unmarshal(do(srv, "GET", "/api/fassung", "", true).Body.Bytes(), &f)
		return f
	}
	if f := fassung(); f.Neu {
		t.Fatalf("ohne neue Datei: %+v", f)
	}
	if w := do(srv, "POST", "/api/neustart", "", true); w.Code != 400 {
		t.Fatalf("Neustart ohne neue Fassung: %d", w.Code)
	}
	neu = true

	// Ein Vorgang laeuft: der Neustart wartet und laesst weiter Neues zu (die Kurzaktion braucht das)
	s.mu.Lock()
	s.kontoAktion = true
	s.mu.Unlock()
	if w := do(srv, "POST", "/api/neustart", "", true); w.Code != 200 {
		t.Fatalf("Neustart: %d %s", w.Code, w.Body)
	}
	warteBis(t, "the restart that waits", func() (any, bool) { f := fassung(); return f, f.Neustart == neustartWartet })
	if st := srv.Status(); !st.Belegt || st.Neustart != neustartWartet || !st.NeueFassung {
		t.Fatalf("Status: %+v", st)
	}
	select {
	case <-gestartet:
		t.Fatal("Neustart trotz laufendem Vorgang")
	default:
	}

	// a backup has just ended and its index update is about to start: the restart waits for that too
	s.mu.Lock()
	s.kontoAktion, s.index.nachlauf = false, true
	s.mu.Unlock()
	select {
	case <-gestartet:
		t.Fatal("Neustart vor der Aktualisierung des Suchindex")
	case <-time.After(50 * time.Millisecond):
	}

	// fertig: Neustart; scheitert er, laeuft alles weiter wie bisher
	s.mu.Lock()
	s.index.nachlauf = false
	s.mu.Unlock()
	<-gestartet
	warteBis(t, "the restart that failed", func() (any, bool) { f := fassung(); return f, f.Neustart == "" && f.Fehler != "" })
	s.mu.Lock()
	grund := s.belegt()
	s.mu.Unlock()
	if grund != "" {
		t.Fatalf("nach Fehlschlag gesperrt: %s", grund)
	}

	// klappt er, sind neue Vorgaenge gesperrt
	fehlschlag = false
	srv.Neustart()
	<-gestartet
	time.Sleep(20 * time.Millisecond)
	s.mu.Lock()
	grund = s.belegt()
	s.mu.Unlock()
	if grund != belegtNeustart || s.sucheBlockiert() == nil {
		t.Fatalf("nach dem Neustart nicht gesperrt: %q", grund)
	}
	if f := fassung(); f.Neustart != neustartLaeuft || f.Fehler != "" {
		t.Fatalf("Neustart laeuft: %+v", f)
	}
}

func TestSelbstNeustart(t *testing.T) {
	neustartTakt, selbstTakt, selbstSetzen, selbstRuhe = 5*time.Millisecond, 5*time.Millisecond, 0, 100*time.Millisecond
	gestartet := make(chan struct{}, 1)
	srv := New(Config{Port: 4780, Token: token,
		NeueFassung: func() bool { return true },
		Neustart:    func() error { gestartet <- struct{}{}; return nil },
	})
	s := srv.s

	// regelmaessige Abfragen der Seite zaehlen nicht als Bedienung, andere Anfragen schon
	r := httptest.NewRequest("GET", "/api/fassung", nil)
	r.Host, r.Header = "127.0.0.1:4780", http.Header{"Cookie": {"mt-4780=" + token}, abfrageHeader: {"1"}}
	srv.ServeHTTP(httptest.NewRecorder(), r)
	if s.bedientAm.Load() != 0 {
		t.Fatal("Abfrage als Bedienung gezaehlt")
	}
	do(srv, "GET", "/api/fassung", "", true)
	if s.bedientAm.Load() == 0 {
		t.Fatal("Anfrage nicht als Bedienung gezaehlt")
	}

	// eine Vorschau wartet aufs Anwenden: kein Neustart von selbst
	s.mu.Lock()
	s.dryRuns["v"] = &dryRun{id: "v", expiresAt: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	go srv.RunSelbstNeustart(t.Context())
	select {
	case <-gestartet:
		t.Fatal("Neustart trotz offener Vorschau")
	case <-time.After(250 * time.Millisecond):
	}

	// Vorschau abgelaufen, Seite gerade bedient: erst nach der Ruhezeit
	s.mu.Lock()
	s.dryRuns["v"].expiresAt = time.Now().Add(-time.Second)
	s.mu.Unlock()
	s.bedient()
	ab := time.Now()
	select {
	case <-gestartet:
	case <-time.After(geduld):
		t.Fatal("kein Neustart von selbst")
	}
	if d := time.Since(ab); d < selbstRuhe {
		t.Fatalf("Neustart schon nach %v", d)
	}
	if f := s.fassungAusgabe(); f.Neustart != neustartLaeuft {
		t.Fatalf("nach dem Neustart von selbst: %+v", f)
	}
}
