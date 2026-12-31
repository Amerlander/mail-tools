package server

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/search"
)

// --- API: Suche in den gesicherten Mails (internal/search). Abfragen lesend, Indexieren als Job in einer Goroutine.
// Sperre nur gegen Backup-Lauf und Nachsortieren (Anwenden/Rueckgaengig), die dieselben Dateien anlegen bzw.
// verschieben.

// indexBelegt: Grund, warum Backup und Nachsortieren gerade nicht starten duerfen ("" = frei; eine Aktualisierung,
// die der Server selbst gestartet hat, macht ihnen Platz: indexauto.go). Aufruf unter s.mu.
func (s *server) indexBelegt() string {
	if s.indexLaeuft() && !s.autoIndexLaeuft() {
		return lang.T("Gerade wird der Suchindex aufgebaut. Bitte warten, bis das fertig ist (oder es unter „Mail-Archiv“ abbrechen).")
	}
	return ""
}

// sucheBlockiert: Backup-Lauf oder Nachsortieren (Anwenden, Rueckgaengig) laeuft
func (s *server) sucheBlockiert() *string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if grund := s.sucheGrund(); grund != "" {
		return &grund
	}
	return nil
}

// sucheGrund wie sucheBlockiert ("" = frei). Aufruf unter s.mu.
func (s *server) sucheGrund() string {
	switch {
	case s.neustart == neustartLaeuft:
		return lang.Word(belegtNeustart)
	case s.backupRunning():
		return lang.T("Es läuft gerade eine Sicherung, die Mail-Dateien anlegt. Danach aktualisiert sich der Suchindex von selbst.")
	case s.korrektur:
		return lang.Word(belegtKorrektur)
	case s.zieht || s.betweenHolds || s.job != nil && s.job.Status == "running" && s.job.imBackup:
		return lang.Word(belegtMitziehen)
	case s.resortRunning() && s.resortJob.Compare:
		return lang.Word(belegtAbgleich)
	case s.resortRunning():
		return lang.T("Gerade werden Mails im Backup verschoben. Danach aktualisiert sich der Suchindex von selbst.")
	}
	return ""
}

func sucheFehler(w http.ResponseWriter, err error) {
	var e *search.Error
	status := 500
	if errors.As(err, &e) {
		status = e.Status
	}
	sendJSON(w, status, apiError{Error: fehlertext(err)})
}

func (s *server) sucheStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Search.Status()
	if err != nil {
		sucheFehler(w, err)
		return
	}
	sendJSON(w, 200, struct {
		*search.Status
		Blockiert *string `json:"blockiert"`
		ComesIn   bool    `json:"comesIn,omitempty"`
	}{st, s.sucheBlockiert(), s.comesIn()})
}

func (s *server) sucheIndex(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Modus *string `json:"modus"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	modus := "aktualisieren"
	if b.Modus != nil {
		modus = *b.Modus
		if modus == "" {
			modus = "-" // leerer Modus ist ungueltig wie in Node
		}
	}
	s.mu.Lock() // geprueft und gestartet unter einer Sperre, sonst koennte dazwischen eine Sicherung starten
	if grund := s.sucheGrund(); grund != "" {
		s.mu.Unlock()
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	job, err := s.Search.StartIndex(modus, nil)
	s.mu.Unlock()
	if err != nil {
		sucheFehler(w, err)
		return
	}
	go func() { // the backup could not follow a run meanwhile
		s.Search.Idle()
		s.aufholen()
	}()
	sendJSON(w, 200, job)
}

func (s *server) sucheAbbrechen(w http.ResponseWriter, r *http.Request) {
	if !s.Search.CancelIndex() {
		sendJSON(w, 409, apiError{Error: lang.T("Es wird gerade kein Index aufgebaut.")})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// sucheAlteAbbrechen stops the check of the old senders until the next update of the index.
func (s *server) sucheAlteAbbrechen(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, map[string]bool{"ok": s.Search.CancelOld()}) // it may have ended just now, which is as good
}

// liste wie express: ein Wert ist ein Text (die Suche zerlegt ihn an Kommas), mehrere eine Liste
func liste(v []string) []string {
	if len(v) == 1 {
		return strings.Split(v[0], ",")
	}
	return v
}

// Parameter: q, konten (Komma-Liste), ordner (mehrfach, "konto:Ordner/Pfad"), ohneSpam (Standard 1),
// ohnePapierkorb, unscharf, von, bis (JJJJ-MM-TT), anhang, limit, offset
func (s *server) sucheQuery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	one := func(k string) string { return strings.Join(q[k], ",") }
	res, err := s.Search.Search(search.Params{
		Q: one("q"), Accounts: liste(q["konten"]), Folders: liste(q["ordner"]), ExcludeSpam: one("ohneSpam"), ExcludeTrash: one("ohnePapierkorb"),
		Fuzzy: one("unscharf"), DateFrom: one("von"), DateTo: one("bis"), HasAttachment: one("anhang"), Limit: one("limit"), Offset: one("offset"),
	})
	if err != nil {
		sucheFehler(w, err)
		return
	}
	sendJSON(w, 200, res)
}

func (s *server) sucheMail(w http.ResponseWriter, r *http.Request) {
	m, err := s.Search.GetMessage(r.PathValue("id"))
	if err != nil {
		sucheFehler(w, err)
		return
	}
	sendJSON(w, 200, m)
}

// Mail-HTML nur fuer den abgesicherten Rahmen (iframe sandbox): strenge CSP, kein Script, Bilder nur mit images=1
func (s *server) sucheKoerper(w http.ResponseWriter, r *http.Request) {
	images := r.URL.Query().Get("images") == "1"
	doc, _, csp, err := s.Search.GetBody(r.PathValue("id"), images)
	sendeRahmen(w, search.Frame{Doc: doc, CSP: csp}, err)
}

func sendeRahmen(w http.ResponseWriter, f search.Frame, err error) {
	h := w.Header()
	if err != nil {
		status := 500
		var e *search.Error
		if errors.As(err, &e) {
			status = e.Status
		}
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(status)
		w.Write([]byte(fehlertext(err)))
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", f.CSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	w.WriteHeader(200)
	w.Write([]byte(f.Doc))
}

func (s *server) sucheEml(w http.ResponseWriter, r *http.Request) {
	path, name, err := s.Search.EmlFile(r.PathValue("id"))
	if err != nil {
		sucheFehler(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		sucheFehler(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Type", "message/rfc822")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// sucheAnhang: one attachment of a mail, by its place in the preview. The name at the end of the address only names the tab.
func (s *server) sucheAnhang(w http.ResponseWriter, r *http.Request) {
	f, err := s.Search.Attachment(r.PathValue("id"), anhangNr(r))
	sendeAnhang(w, r, f, err)
}

func anhangNr(r *http.Request) int {
	nr, err := strconv.Atoi(r.PathValue("nr"))
	if err != nil {
		return -1
	}
	return nr
}

func sendeAnhang(w http.ResponseWriter, r *http.Request, f search.File, err error) {
	if err != nil {
		sucheFehler(w, err)
		return
	}
	how := "attachment"
	if f.Opens {
		how = "inline"
	}
	h := w.Header()
	h.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": f.Name}))
	h.Set("Content-Type", f.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.Data))
}

// sucheReveal shows the mail in its folder, with ?anhaenge=1 the ZIP of its attachments
func (s *server) sucheReveal(w http.ResponseWriter, r *http.Request) {
	reveal := s.Search.Reveal
	if r.URL.Query().Get("anhaenge") == "1" {
		reveal = s.Search.RevealAttachments
	}
	if err := reveal(r.PathValue("id")); err != nil {
		sucheFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}
