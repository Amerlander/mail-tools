package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/vault"
)

// Kurzaktion („Jetzt synchronisieren“) auf dem Server und Zeitplan (schedule.json) ueber die API. What a run does
// follows from the methods of the accounts (methode_test.go).

func kurzServer(t *testing.T, onEnde func(KurzErgebnis)) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "schedule.json"), []byte(`{"intervalHours":0,"steps":{"backup":true,"server":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAIL_SORTER_MASTER", "geheim-123")
	store := &accounts.Store{File: filepath.Join(dir, "accounts.json")}
	v := &vault.Vault{File: filepath.Join(dir, "vault.json"), Prompt: func(string) (string, error) { return "geheim-123", nil }}
	h := New(Config{
		Port: 4780, Token: token,
		UI:       fstest.MapFS{"index.html": {Data: []byte("<h1>Mail-Tools</h1>")}},
		Accounts: store,
		Vault:    v,
		Rules:    testRules(dir),
		StateDir: filepath.Join(dir, "state"),
		IMAP:     imapx.Options{Plain: true},
		Backup: backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: filepath.Join(dir, "MAIL"), Source: "Test"}, nil },
			Accounts: store.List, Vault: v, IMAP: imapx.Options{Plain: true}, StateDir: filepath.Join(dir, "state")}),
		ZeitplanFile: filepath.Join(dir, "schedule.json"),
		OnKurzEnde:   onEnde,
	})
	if w := do(h, "POST", "/api/vault/init", `{"mode":"master"}`, true); w.Code != 200 {
		t.Fatalf("Tresor: %d %s", w.Code, w.Body)
	}
	return h, filepath.Join(dir, "schedule.json")
}

func TestKurzaktionUndZeitplan(t *testing.T) {
	var mu sync.Mutex
	var enden []KurzErgebnis
	h, datei := kurzServer(t, func(e KurzErgebnis) {
		mu.Lock()
		enden = append(enden, e)
		mu.Unlock()
	})
	s := testPostfach(t)
	konto(t, h, s.Port)

	// Zeitplan einstellen
	if w := do(h, "PUT", "/api/zeitplan", `{"intervalHours":5}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "Abstand nur") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	z := jsonOf(t, do(h, "PUT", "/api/zeitplan", `{"intervalHours":6}`, true).Body)
	next, _ := time.Parse(time.RFC3339, z["nextRunAt"].(string))
	if z["intervalHours"] != 6.0 || time.Until(next) < 5*time.Hour || time.Until(next) > 6*time.Hour {
		t.Fatalf("Zeitplan: %v", z)
	}
	if a := z["autostart"].(map[string]any); a["supported"] != false {
		t.Errorf("Autostart ohne Windows-Teil: %v", a)
	}

	// Kurzaktion von der Oberflaeche
	if w := do(h, "POST", "/api/kurz/cancel", "", true); w.Code != 409 {
		t.Errorf("Abbruch ohne Lauf: %d", w.Code)
	}
	if w := do(h, "POST", "/api/kurz/run", `{"since":"2026-05-01"}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	if err := h.StartKurz(VonTray); err == nil || !strings.Contains(err.Error(), "schon synchronisiert") {
		t.Errorf("zweiter Start: %v", err)
	}
	k := warteAuf(t, h, "/api/kurz/job")
	msg, _ := k["message"].(string)
	if k["status"] != "done" || k["moved"] != 3.0 || k["problem"] != nil ||
		msg != "Synchronisiert: 1 von 1 Postfach gesichert; 3 Mails auf dem Server verschoben (rückgängig unter „Postfächer“)." {
		t.Fatalf("Kurzaktion: %v", k)
	}
	if b := jsonOf(t, do(h, "GET", "/api/backup/job", "", true).Body); b["status"] != "done" || b["accounts"].([]any)[0].(map[string]any)["clear"] != nil {
		t.Errorf("Sicherung: %v", b)
	}
	if r := jsonOf(t, do(h, "GET", "/api/sorter/job", "", true).Body); r["kind"] != "apply" || r["since"] != "2026-05-01" {
		t.Errorf("Verschieben: %v", r)
	}
	mu.Lock()
	if len(enden) != 1 || enden[0].Trigger != VonOberflaeche || enden[0].Message != msg {
		t.Errorf("Meldungen: %v", enden)
	}
	mu.Unlock()

	// Ergebnis in schedule.json, the date was for this run alone; der naechste Lauf zaehlt ab diesem
	var zp Zeitplan
	b, _ := os.ReadFile(datei)
	json.Unmarshal(b, &zp)
	if zp.Since != "" || zp.LastRun == nil || zp.LastRun.Trigger != VonOberflaeche || zp.LastRun.Message != msg {
		t.Fatalf("schedule.json: %s", b)
	}
	st := h.Status()
	if st.KurzLaeuft || st.Belegt || st.IntervalHours != 6 || st.NextRun.Sub(parseZeit(zp.LastRun.At)) != 6*time.Hour {
		t.Errorf("Status: %+v", st)
	}

	// Zweiter Lauf vom Tray: nichts mehr zu verschieben
	if err := h.StartKurz(VonTray); err != nil {
		t.Fatal(err)
	}
	k = warteAuf(t, h, "/api/kurz/job")
	if k["trigger"] != VonTray || k["since"] != "" || k["message"] != "Synchronisiert: 1 von 1 Postfach gesichert; auf dem Server nichts zu verschieben." {
		t.Errorf("vom Tray: %v", k)
	}

	// Aus: kein naechster Lauf
	z = jsonOf(t, do(h, "PUT", "/api/zeitplan", `{"intervalHours":0}`, true).Body)
	if _, ok := z["nextRunAt"]; ok || !h.Status().NextRun.IsZero() {
		t.Errorf("aus: %v", z)
	}
}

// One account alone: the other one stays as it is, also what the overview says of it, and the schedule goes on counting from the last run of all.
func TestKurzaktionEinKonto(t *testing.T) {
	h, _ := kurzServer(t, nil)
	h.s.LaeufeFile = filepath.Join(t.TempDir(), "runs.jsonl")
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	other := imaptest.Start(t, imaptest.Options{User: "zwei@beispiel.de"})
	other.Add(t, "INBOX", mailRaw(1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	k := hol[map[string]map[string]any](t, h, "POST", "/api/konten", fmt.Sprintf(`{"user":"zwei@beispiel.de","host":"127.0.0.1","port":%d,"method":"sort-server","password":%q}`, other.Port, imaptest.Password), 200)
	zwei := k["account"]["name"].(string)
	h.s.laufMerken(Lauf{ID: "vorher", At: isoNow(), Trigger: VonZeitplan, Status: "error", Sort: []LaufSort{{Account: name}},
		Errors: []LaufFehler{{schrittSortieren, name, "Zeit abgelaufen"}, {schrittSortieren, zwei, "Zeit abgelaufen"}}})

	start(t, h, "/api/kurz/run", fmt.Sprintf(`{"account":%q}`, name))
	j := warteAuf(t, h, "/api/kurz/job")
	if j["status"] != "done" || j["moved"] != 3.0 || j["account"] != name || j["message"] != "Synchronisiert: "+h.s.kontoName(name)+" gesichert; 3 Mails auf dem Server verschoben (rückgängig unter „Postfächer“)." {
		t.Errorf("run: %v", j)
	}
	if n := other.Count(t, "INBOX"); n != 1 {
		t.Errorf("%d mails in the inbox of the other account", n)
	}
	if z := h.s.zeitplanLesen(); z.LastRun != nil {
		t.Errorf("the schedule counts from it: %+v", z.LastRun)
	}
	text := map[string]string{}
	for _, x := range holeUebersicht(t, h).States {
		text[x.Account] = x.Text
	}
	if text[name] != "" || text[zwei] != "Sortieren gescheitert" {
		t.Errorf("overview: %v", text)
	}

	hol[any](t, h, "PATCH", "/api/konten/"+zwei, `{"paused":true}`, 200)
	for _, x := range []string{zwei, "gibt_es_nicht"} {
		if w := do(h, "POST", "/api/kurz/run", fmt.Sprintf(`{"account":%q}`, x), true); w.Code != 400 {
			t.Errorf("%s: %d %s", x, w.Code, w.Body)
		}
	}
}

// Das Ende wird erst sichtbar, wenn gemeldet und schedule.json geschrieben ist, auch wenn das Schreiben dauert.
func TestKurzaktionEndeErstNachDemMerken(t *testing.T) {
	var h *Server
	inMeldung := make(chan bool, 1)
	h, _ = kurzServer(t, func(KurzErgebnis) {
		inMeldung <- h.Status().KurzLaeuft
		h.s.zeitplan.mu.Lock() // haelt das Schreiben auf
		time.AfterFunc(300*time.Millisecond, h.s.zeitplan.mu.Unlock)
	})
	konto(t, h, testPostfach(t).Port)
	if err := h.StartKurz(VonTray); err != nil {
		t.Fatal(err)
	}
	k := warteAuf(t, h, "/api/kurz/job")
	z := h.s.zeitplanLesen()
	if z.LastRun == nil || z.LastRun.Message != k["message"] {
		t.Errorf("beendet, aber letzter Lauf: %+v", z.LastRun)
	}
	select {
	case laeuft := <-inMeldung:
		if !laeuft {
			t.Error("schon vor der Meldung beendet")
		}
	default:
		t.Error("beendet, aber nicht gemeldet")
	}
}

func TestNaechsterLauf(t *testing.T) {
	h, _ := kurzServer(t, nil)
	s := h.s
	jetzt := time.Now().UTC()
	iso := func(t time.Time) string { return t.Format("2006-01-02T15:04:05.000Z") }
	z := Zeitplan{IntervalHours: 2, ChangedAt: iso(jetzt.Add(-3 * time.Hour)), LastRun: &ZeitplanLauf{At: iso(jetzt.Add(-time.Hour))}}
	if got := s.naechsterLauf(z); !got.Equal(parseZeit(iso(jetzt.Add(time.Hour)))) {
		t.Errorf("ab letztem Lauf: %v", got)
	}
	z.LastRun = nil // ab dem Einschalten: faellig, aber erst nach der Startpause
	s.zeitplan.ab = jetzt.Add(zeitplanStartPause)
	if got := s.naechsterLauf(z); !got.Equal(s.zeitplan.ab) {
		t.Errorf("Startpause: %v", got)
	}
	s.zeitplan.nochmal = jetzt.Add(zeitplanNochmal) // war belegt
	if got := s.naechsterLauf(z); !got.Equal(s.zeitplan.nochmal) {
		t.Errorf("nochmal: %v", got)
	}
	if got := s.naechsterLauf(Zeitplan{}); !got.IsZero() {
		t.Errorf("aus: %v", got)
	}
}
