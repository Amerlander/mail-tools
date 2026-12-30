package search

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Portiert aus packages/search/test/search.test.js. Die Teile bauen aufeinander auf (wie die describe-Bloecke
// dort) und laufen deshalb in einem Test nacheinander.

type fixture struct {
	t       *testing.T
	dataDir string
	dbFile  string
	files   map[string]string
	s       *Service
}

func newFixture(t *testing.T) *fixture {
	dataDir := t.TempDir()
	fx := &fixture{t: t, dataDir: dataDir, dbFile: filepath.Join(dataDir, "search-index.sqlite"), files: makeFixture(t, dataDir)}
	fx.s = fx.service()
	t.Cleanup(fx.s.Close)
	return fx
}

func (fx *fixture) service() *Service {
	return New(Options{DataDir: func() (string, error) { return fx.dataDir, nil }, IndexFile: func() string { return fx.dbFile }, Workers: 1})
}

func (fx *fixture) run(o IndexOptions) IndexResult {
	fx.t.Helper()
	o.DataDir, o.DBFile = fx.dataDir, fx.dbFile
	r, err := RunIndex(context.Background(), o)
	if err != nil {
		fx.t.Fatal(err)
	}
	return r
}

func (fx *fixture) search(p Params) *Result {
	fx.t.Helper()
	r, err := fx.s.Search(p)
	if err != nil {
		fx.t.Fatalf("Search(%+v): %v", p, err)
	}
	return r
}

// subjects: nur Volltext-Treffer (unscharfe Ergaenzungen sind mit Fuzzy markiert)
func (fx *fixture) subjects(p Params) []string {
	fx.t.Helper()
	out := []string{}
	for _, h := range fx.search(p).Hits {
		if !h.Fuzzy {
			out = append(out, h.Subject)
		}
	}
	return out
}

func (fx *fixture) q(q string) []string { fx.t.Helper(); return fx.subjects(Params{Q: q}) }

func sorted(l []string) []string {
	l = append([]string{}, l...)
	sort.Strings(l)
	return l
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %v, erwartet %v", what, got, want)
	}
}

func containsAll(l []string, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(l, w) {
			return false
		}
	}
	return true
}

func TestSuche(t *testing.T) {
	fx := newFixture(t)

	t.Run("Indexaufbau", func(t *testing.T) {
		var progress []Stats
		r := fx.run(IndexOptions{OnProgress: func(s Stats) { progress = append(progress, s) }})
		if r.Cancelled || r.Swap {
			t.Fatalf("cancelled %v swap %v", r.Cancelled, r.Swap)
		}
		s := r.Stats
		if s.Seen != 11 || s.Neu != 11 || s.Fehler != 0 || s.Entfernt != 0 || s.Verschoben != 0 {
			t.Errorf("Zahlen: %+v", s)
		}
		if progress[len(progress)-1].Phase != "fertig" {
			t.Errorf("letzte Phase %q", progress[len(progress)-1].Phase)
		}
		st, err := fx.s.Status()
		if err != nil {
			t.Fatal(err)
		}
		if !st.Ready || st.Total != 11 || st.LastUpdateAt == nil {
			t.Errorf("Status: %+v", st)
		}
		eq(t, "Konten", st.Accounts, []AccountStatus{{kontoA, 7, 2, 1}, {kontoB, 4, 0, 0}})
	})

	t.Run("speichert Ordner, Kennzeichen, Anhang und entfaltete Kopfzeilen", func(t *testing.T) {
		db, err := sql.Open("sqlite", fx.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT folder, subject, sender_name, has_att, spam, trash FROM docs ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		type row struct {
			folder, subject, sender string
			att, spam, trash        int
		}
		by := map[string]row{}
		var spam, trash []string
		for rows.Next() {
			var r row
			rows.Scan(&r.folder, &r.subject, &r.sender, &r.att, &r.spam, &r.trash)
			by[strings.Fields(r.subject)[0]] = r
			if r.spam != 0 {
				spam = append(spam, r.subject)
			}
			if r.trash != 0 {
				trash = append(trash, r.subject)
			}
		}
		rows.Close()
		eq(t, "Betreff", by["Treffen"].subject, "Treffen in München am Hauptbahnhof")
		eq(t, "Absender", by["Treffen"].sender, "Jürgen Müller")
		eq(t, "Ordner", by["Projektplan"].folder, "INBOX/Projekte/Alpha")
		eq(t, "Anhang", by["Ihre"].att, 1)
		eq(t, "eingebettetes Bild zaehlt nicht", by["Gefährliche"].att, 0)
		eq(t, "Spam", len(spam), 2)
		eq(t, "Papierkorb", trash, []string{"Alter Entwurf Rechnung"})
	})

	t.Run("zweiter Lauf ohne Änderungen parst nichts", func(t *testing.T) {
		s := fx.run(IndexOptions{Workers: 1}).Stats
		if s.Seen != 11 || s.Unchanged != 11 || s.Neu != 0 || s.Aktualisiert != 0 || s.Entfernt != 0 || s.ZuLesen != 0 {
			t.Errorf("Zahlen: %+v", s)
		}
	})

	t.Run("münchen / muenchen / munchen", func(t *testing.T) {
		beide := []string{"Treffen in München am Hauptbahnhof", "Projektplan Alpha"}
		for _, q := range []string{"münchen", "muenchen", "munchen", "MÜNCHEN", "Muench"} {
			if !containsAll(fx.q(q), beide...) {
				t.Errorf("%s: %v", q, fx.q(q))
			}
		}
		eq(t, "muenchen", sorted(fx.q("muenchen")), sorted(beide))
		// "München" (Umlaut in der Anfrage) findet auch die englische Schreibweise "Munchen"
		if !slices.Contains(fx.q("München"), "Newsletter Oktober") {
			t.Errorf("München: %v", fx.q("München"))
		}
	})

	t.Run("Präfixsuche während des Tippens", func(t *testing.T) {
		eq(t, "Haupt", fx.q("Haupt"), []string{"Treffen in München am Hauptbahnhof"})
		if !containsAll(fx.q("rech"), "Ihre Rechnung 2024-0815", "Re: Ihre Rechnung") {
			t.Errorf("rech: %v", fx.q("rech"))
		}
		eq(t, "2024-08", fx.q("2024-08"), []string{"Ihre Rechnung 2024-0815"})
		eq(t, `"Gleis 12"`, fx.q(`"Gleis 12"`), []string{"Treffen in München am Hauptbahnhof"})
	})

	t.Run("Ranking: Betreff vor Text", func(t *testing.T) {
		r := fx.q("zebra")
		if len(r) == 0 || r[0] != "Zebra Fütterung heute" || !slices.Contains(r, "Wochenrückblick") {
			t.Errorf("zebra: %v", r)
		}
	})

	t.Run("Spam ausgeblendet, Papierkorb nur auf Wunsch", func(t *testing.T) {
		r := fx.q("rechnung")
		if slices.Contains(r, "Rechnung offen: Konto gesperrt") || !slices.Contains(r, "Alter Entwurf Rechnung") {
			t.Errorf("rechnung: %v", r)
		}
		if !slices.Contains(fx.subjects(Params{Q: "rechnung", ExcludeSpam: "0"}), "Rechnung offen: Konto gesperrt") {
			t.Error("mit Spam fehlt der Spam")
		}
		if slices.Contains(fx.subjects(Params{Q: "rechnung", ExcludeTrash: "1"}), "Alter Entwurf Rechnung") {
			t.Error("ohne Papierkorb enthaelt den Papierkorb")
		}
		leer := fx.search(Params{Q: "gesperrt"})
		if leer.Total != 0 || leer.HiddenSpam != 1 {
			t.Errorf("gesperrt: total %d hiddenSpam %d", leer.Total, leer.HiddenSpam)
		}
	})

	t.Run("Filter: Konto, Ordner, Anhang, Zeitraum", func(t *testing.T) {
		eq(t, "Konto", fx.subjects(Params{Q: "rechnung", Accounts: []string{kontoB}}), []string{"Re: Ihre Rechnung"})
		eq(t, "Ordner", sorted(fx.subjects(Params{Folders: []string{kontoA + ":INBOX"}})),
			[]string{"Gefährliche Vorschau Test", "Ihre Rechnung 2024-0815", "Projektplan Alpha", "Treffen in München am Hauptbahnhof"})
		eq(t, "Unterordner", fx.subjects(Params{Folders: []string{kontoA + ":INBOX/Projekte"}}), []string{"Projektplan Alpha"})
		eq(t, "Anhang", fx.subjects(Params{HasAttachment: "1"}), []string{"Ihre Rechnung 2024-0815"})
		eq(t, "Zeitraum", fx.subjects(Params{DateFrom: "2024-08-01", DateTo: "2024-08-31"}), []string{"Wochenrückblick"})
	})

	t.Run("leere Suche = neueste Mails, mit Facetten", func(t *testing.T) {
		r := fx.search(Params{})
		eq(t, "total", r.Total, 9) // 11 minus 2 Spam
		eq(t, "erster", r.Hits[0].Subject, "Wochenrückblick")
		eq(t, "Konten", r.Facets.Accounts, []AccountFacet{{kontoA, 5}, {kontoB, 4}})
		for _, f := range r.Facets.Folders {
			if f.Folder == "INBOX/Projekte/Alpha" && f.N != 1 {
				t.Errorf("Alpha: %d", f.N)
			}
			if strings.HasPrefix(f.Folder, "Spam") {
				t.Errorf("Spam in den Facetten: %v", f)
			}
		}
		n := 0
		for _, f := range fx.search(Params{ExcludeSpam: "0"}).Facets.Folders {
			if strings.HasPrefix(f.Folder, "Spam") {
				n++
			}
		}
		eq(t, "Spam-Ordner mit Spam", n, 2)
	})

	t.Run("Treffer mit Segmenten", func(t *testing.T) {
		r := fx.search(Params{Q: "gleis"})
		eq(t, "total", r.Total, 1)
		h := r.Hits[0]
		if !slices.Contains(h.Snippet, Segment{"Gleis", true}) {
			t.Errorf("Ausschnitt: %v", h.Snippet)
		}
		eq(t, "Absender", h.Sender, "Jürgen Müller")
		eq(t, "Datum", *h.Date, "2024-03-10T09:00:00.000Z")
	})

	t.Run("Paging", func(t *testing.T) {
		a := fx.search(Params{Limit: "3"})
		b := fx.search(Params{Limit: "3", Offset: "3"})
		eq(t, "Anzahl", len(a.Hits), 3)
		for _, x := range b.Hits {
			for _, y := range a.Hits {
				if x.ID == y.ID {
					t.Errorf("doppelt: %d", x.ID)
				}
			}
		}
	})

	t.Run("robust gegen FTS-Sonderzeichen", func(t *testing.T) {
		for _, q := range append([]string{`"`, `*`, `OR`, `NEAR(`, `)`, `:`, `--`, `a"b`, `-`, `"""`, strings.Repeat("x", 5000)}, boeseEingaben...) {
			if _, err := fx.s.Search(Params{Q: q}); err != nil {
				t.Errorf("%.10q: %v", q, err)
			}
		}
	})

	t.Run("unscharf: Tippfehler und Diakritika", func(t *testing.T) {
		r := fx.search(Params{Q: "projktplan", Fuzzy: "1"})
		eq(t, "mode", r.Mode, "unscharf")
		eq(t, "erster", r.Hits[0].Subject, "Projektplan Alpha")
		if !slices.ContainsFunc(r.Hits[0].SubjectSegments, func(s Segment) bool { return s.Hit }) {
			t.Error("keine Hervorhebung")
		}
		// Vertauschte Buchstaben, keine Volltext-Treffer -> automatischer Rueckfall
		auto := fx.search(Params{Q: "Hauptbanhof"})
		eq(t, "mode", auto.Mode, "ersatz")
		if !slices.ContainsFunc(auto.Hits, func(h Hit) bool { return h.Subject == "Treffen in München am Hauptbahnhof" }) {
			t.Errorf("Hauptbanhof: %v", auto.Hits)
		}
		eq(t, "fuetterung", fx.search(Params{Q: "fuetterung", Fuzzy: "1"}).Hits[0].Subject, "Zebra Fütterung heute")
		// falscher Buchstabe (Ersetzung)
		e := fx.search(Params{Q: "Rechnumg"})
		eq(t, "mode", e.Mode, "ersatz")
		if !slices.ContainsFunc(e.Hits, func(h Hit) bool { return h.Subject == "Ihre Rechnung 2024-0815" }) || slices.ContainsFunc(e.Hits, func(h Hit) bool { return !h.Fuzzy }) {
			t.Errorf("Rechnumg: %v", e.Hits)
		}
		eq(t, "jurgen mul", fx.search(Params{Q: "jurgen mul", Fuzzy: "1"}).Hits[0].Sender, "Jürgen Müller")
	})

	t.Run("NormParams verwirft ungültige Werte", func(t *testing.T) {
		p := NormParams(Params{Accounts: []string{"../x", kontoA}, Folders: []string{"nix", "../a:b", kontoA + ":INBOX"}, Limit: "9999", Offset: "-5", DateFrom: "2024-13-99"})
		eq(t, "Konten", p.Accounts, []string{kontoA})
		eq(t, "Ordner", p.Folders, []FolderFilter{{Account: kontoA, Folder: "INBOX"}})
		eq(t, "limit", p.Limit, 200)
		eq(t, "offset", p.Offset, 0)
	})

	idVon := func(subject string) string {
		for _, h := range fx.search(Params{ExcludeSpam: "0", Limit: "50"}).Hits {
			if h.Subject == subject {
				return itoa(h.ID)
			}
		}
		t.Fatalf("keine Mail %q", subject)
		return ""
	}

	t.Run("GetMessage", func(t *testing.T) {
		m, err := fx.s.GetMessage(idVon("Ihre Rechnung 2024-0815"))
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "Betreff", m.Headers.Subject, "Ihre Rechnung 2024-0815")
		if !strings.Contains(m.Headers.From, "rechnung@shop.example") || !strings.Contains(m.Text, "Anbei Ihre Rechnung") {
			t.Errorf("Kopf/Text: %+v", m)
		}
		eq(t, "Anhaenge", m.Attachments, []PreviewAttachment{{Name: "Rechnung-2024-0815.pdf", Type: "application/pdf", Size: 13, Opens: true}})
		eq(t, "Ordner", m.Folder, "INBOX")
	})

	t.Run("HTML wird bereinigt", func(t *testing.T) {
		id := idVon("Gefährliche Vorschau Test")
		m, err := fx.s.GetMessage(id)
		if err != nil {
			t.Fatal(err)
		}
		if !m.HasHTML || m.BlockedImages == 0 {
			t.Errorf("hasHtml %v blocked %d", m.HasHTML, m.BlockedImages)
		}
		doc, _, csp, err := fx.s.GetBody(id, false)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "CSP", csp, "default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
		for _, re := range []string{`(?i)<script|<iframe|<object|<form|<input|<button`, `(?i)\son\w+=`, `(?i)javascript:`, `tracker\.example`, `href="data:`} {
			if regexp.MustCompile(re).MatchString(doc) {
				t.Errorf("%s im HTML:\n%s", re, doc)
			}
		}
		if !strings.Contains(doc, `href="https://example.org/ok" rel="noopener noreferrer" target="_blank"`) {
			t.Errorf("Link ohne rel/target:\n%s", doc)
		}
		if !regexp.MustCompile(`<img src="data:image/png;base64,`).MatchString(doc) {
			t.Errorf("cid-Bild nicht eingebettet:\n%s", doc)
		}
		doc2, _, csp2, err := fx.s.GetBody(id, true)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(csp2, "img-src data: https:") || !strings.Contains(doc2, "https://tracker.example/pixel.gif") {
			t.Errorf("mit Bildern: %s\n%s", csp2, doc2)
		}
		if regexp.MustCompile(`(?i)<script|\son\w+=|javascript:`).MatchString(doc2) {
			t.Errorf("mit Bildern unsicher:\n%s", doc2)
		}
	})

	t.Run("Pfadschutz", func(t *testing.T) {
		id := idVon("Ihre Rechnung 2024-0815")
		path, _, err := fx.s.EmlFile(id)
		if err != nil {
			t.Fatal(err)
		}
		real, _ := filepath.EvalSymlinks(fx.files["rechnung"])
		eq(t, "Pfad", path, real)
		var aufrufe []string
		s2 := New(Options{DataDir: func() (string, error) { return fx.dataDir, nil }, IndexFile: func() string { return fx.dbFile }, Platform: "windows",
			Spawn: func(exe, cmdline string) error { aufrufe = append(aufrufe, exe+"|"+cmdline); return nil }})
		defer s2.Close()
		if err := s2.Reveal(id); err != nil {
			t.Fatal(err)
		}
		eq(t, "Explorer", aufrufe, []string{`explorer.exe|explorer.exe /select,"` + path + `"`})
		aufrufe = nil
		mac := New(Options{DataDir: func() (string, error) { return fx.dataDir, nil }, IndexFile: func() string { return fx.dbFile }, Platform: "darwin",
			Spawn: func(exe, path string) error { aufrufe = append(aufrufe, exe+"|"+path); return nil }})
		defer mac.Close()
		if err := mac.Reveal(id); err != nil {
			t.Fatal(err)
		}
		eq(t, "Finder", aufrufe, []string{"open|" + path})
		status := func(err error) int {
			if e, ok := err.(*Error); ok {
				return e.Status
			}
			return 0
		}
		eq(t, "1 OR 1=1", status(s2.Reveal("1 OR 1=1")), 400)
		eq(t, "999999", status(s2.Reveal("999999")), 404)
		_, err = fx.s.GetMessage("../etc")
		eq(t, "../etc", status(err), 400)
		s3 := New(Options{DataDir: func() (string, error) { return fx.dataDir, nil }, IndexFile: func() string { return fx.dbFile }, Platform: "linux"})
		defer s3.Close()
		eq(t, "nur Windows", status(s3.Reveal(id)), 501)
	})

	t.Run("ResolveEml lehnt Pfade außerhalb ab", func(t *testing.T) {
		d := fx.dataDir
		for _, c := range [][2]string{{"..", "x.eml"}, {kontoA, "../konto_b.de/INBOX/x.eml"}, {kontoA, "INBOX/../../secret.eml"},
			{kontoA, `C:\Windows\win.ini`}, {kontoA, "/etc/passwd"}, {kontoA, "INBOX/x.txt"}} {
			if got := ResolveEml(d, c[0], c[1]); got != "" {
				t.Errorf("ResolveEml(%q, %q) = %q", c[0], c[1], got)
			}
		}
		rel, _ := filepath.Rel(filepath.Join(d, kontoA), fx.files["rechnung"])
		if ResolveEml(d, kontoA, filepath.ToSlash(rel)) == "" {
			t.Error("gueltiger Pfad abgelehnt")
		}
	})

	t.Run("manipulierte Datenbankzeile wird nicht geöffnet", func(t *testing.T) {
		db, err := sql.Open("sqlite", fx.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		res, err := db.Exec(`INSERT INTO docs(account, folder, dir, eml) VALUES('konto_a.de', 'INBOX', 'x', '../../outside.eml')`)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		_, err1 := fx.s.GetMessage(itoa(id))
		_, _, err2 := fx.s.EmlFile(itoa(id))
		for _, err := range []error{err1, err2} {
			if e, ok := err.(*Error); !ok || e.Status != 404 {
				t.Errorf("erwartet 404: %v", err)
			}
		}
		db.Exec(`DELETE FROM docs WHERE id = ?`, id)
		db.Close()
	})

	t.Run("inkrementell: neu, geändert, entfernt, verschoben", func(t *testing.T) {
		writeMail(t, fx.dataDir, kontoB, "INBOX/Reisen", "2024-09-01_10-00-00 bahn Ticket", eml(emlOpts{subject: "Ihr Ticket nach Hamburg", msgid: "neu1@example.de", text: "Gute Reise"}))
		os.WriteFile(fx.files["zebraBody"], []byte(eml(emlOpts{subject: "Wochenrückblick korrigiert", msgid: "m10@example.de", date: "Thu, 15 Aug 2024 10:00:00 +0200", text: "Jetzt mit Giraffe statt Zebra-Text."})), 0o644)
		spaeter := time.Now().Add(5 * time.Second)
		os.Chtimes(fx.files["zebraBody"], spaeter, spaeter)
		os.RemoveAll(filepath.Dir(fx.files["sent"]))
		alt := filepath.Dir(fx.files["projekt"])
		neuOrdner := filepath.Join(fx.dataDir, kontoA, "6 Projekte", "Alpha")
		os.MkdirAll(neuOrdner, 0o755)
		if err := os.Rename(alt, filepath.Join(neuOrdner, filepath.Base(alt))); err != nil {
			t.Fatal(err)
		}
		vorher := fx.search(Params{Q: "projektplan"}).Hits[0].ID

		s := fx.run(IndexOptions{}).Stats
		if s.Neu != 1 || s.Aktualisiert != 1 || s.Entfernt != 1 || s.Verschoben != 1 || s.Fehler != 0 || s.Gelesen != 2 {
			t.Errorf("Zahlen: %+v", s)
		}
		eq(t, "hamburg", fx.q("hamburg"), []string{"Ihr Ticket nach Hamburg"})
		eq(t, "giraffe", fx.q("giraffe"), []string{"Wochenrückblick korrigiert"})
		eq(t, "Wochenrückblick", fx.q("Wochenrückblick"), []string{"Wochenrückblick korrigiert"})
		if slices.Contains(fx.q("Re: Ihre Rechnung"), "Re: Ihre Rechnung") {
			t.Error("entfernte Mail noch da")
		}
		p := fx.search(Params{Q: "projektplan"}).Hits[0]
		eq(t, "gleiche Zeile", p.ID, vorher)
		eq(t, "neuer Ordner", p.Folder, "6 Projekte/Alpha")
		eq(t, "workshop", fx.q("workshop"), []string{"Projektplan Alpha"})
		m, err := fx.s.GetMessage(itoa(p.ID))
		if err != nil || m.Headers.Subject != "Projektplan Alpha" {
			t.Errorf("verschobene Mail: %v %v", m, err)
		}
	})

	t.Run("in einen Spam-Ordner verschoben: ausgeblendet", func(t *testing.T) {
		alt := filepath.Dir(fx.files["zebraSubject"])
		ziel := filepath.Join(fx.dataDir, kontoB, "Junk")
		os.MkdirAll(ziel, 0o755)
		if err := os.Rename(alt, filepath.Join(ziel, filepath.Base(alt))); err != nil {
			t.Fatal(err)
		}
		fx.run(IndexOptions{})
		eq(t, "ohne Spam", fx.q("zebra fütterung"), []string{})
		eq(t, "mit Spam", fx.subjects(Params{Q: "zebra fütterung", ExcludeSpam: "0"}), []string{"Zebra Fütterung heute"})
	})

	t.Run("Index-Job: Neuaufbau in Nebendatei, Tausch, 409", func(t *testing.T) {
		job, err := fx.s.StartIndex("neu", nil)
		if err != nil || job.Status != "running" {
			t.Fatalf("%v %v", job, err)
		}
		if _, err := fx.s.StartIndex("aktualisieren", nil); err == nil || err.(*Error).Status != 409 {
			t.Errorf("Doppelstart: %v", err)
		}
		fx.s.Idle()
		st, err := fx.s.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.Job.Status != "done" || st.Job.Stats.Neu != st.Total || st.Total != 11 {
			t.Errorf("Job: %+v %+v total %d", st.Job, st.Job.Stats, st.Total)
		}
		eq(t, "hamburg", fx.q("hamburg"), []string{"Ihr Ticket nach Hamburg"})
		if _, err := os.Stat(RebuildFileFor(fx.dbFile)); err == nil {
			t.Error("Nebendatei liegt noch da")
		}
	})

	t.Run("Abbrechen lässt den bisherigen Index stehen", func(t *testing.T) {
		if _, err := fx.s.StartIndex("neu", nil); err != nil {
			t.Fatal(err)
		}
		if !fx.s.CancelIndex() {
			t.Error("CancelIndex: false")
		}
		fx.s.Idle()
		st, _ := fx.s.Status()
		if st.Job.Status != "cancelled" && st.Job.Status != "done" {
			t.Errorf("Job: %s", st.Job.Status)
		}
		eq(t, "total", st.Total, 11)
		if fx.s.CancelIndex() {
			t.Error("CancelIndex ohne Job: true")
		}
	})

	t.Run("ungueltiger Modus", func(t *testing.T) {
		if _, err := fx.s.StartIndex("kaputt", nil); err == nil || err.(*Error).Status != 400 {
			t.Errorf("%v", err)
		}
	})
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestSanitizeWeitereAngriffe(t *testing.T) {
	doc, _ := SanitizeMailHTML(`<a href=" JaVaScRiPt:alert(1)">x</a><img src=x onerror=alert(1)><svg onload=alert(1)><script>1</script></svg><meta http-equiv="refresh" content="0;url=https://x"><base href="https://x/"><link rel=stylesheet href="https://x/c.css"><div style="background:url('http://x/y.png')">t</div>`, false, nil)
	if regexp.MustCompile(`(?i)javascript|onerror|onload|<svg|<meta|<base|<link|http://x`).MatchString(doc) {
		t.Errorf("unsicher: %s", doc)
	}
	// weitere: verschleierte Schemata, Kommentare im Link, protokollrelative Links, style-Ausbruch
	for _, in := range []string{
		`<a href="jav&#x09;ascript:alert(1)">x</a>`, `<a href="java<!-- -->script:alert(1)">x</a>`, `<a href="//evil.example/">x</a>`,
		`<a href="\\evil.example/">x</a>`, `<style>@import url(https://x/a.css); a{background:url( "//x/b.png" )}</style>`,
		`<img src="cid:fehlt">`, `<img src="http://x/a.png">`, `<img src="data:text/html;base64,PHNjcmlwdD4=">`,
		`<div style="behavior:url(https://x/y.htc)">t</div>`, `<a href="data:image/png;base64,AAAA">x</a>`,
	} {
		doc, _ := SanitizeMailHTML(in, false, nil)
		if regexp.MustCompile(`(?i)javascript|evil\.example|https://x|//x|http://x|data:text|href="data:`).MatchString(doc) {
			t.Errorf("%s -> %s", in, doc)
		}
	}
	// erlaubt bleibt: relative und mailto-Links, Inline-CSS, Tabellenattribute
	doc, n := SanitizeMailHTML(`<table border="1" cellpadding="2"><tr><td style="color:red" bgcolor="#fff"><a href="mailto:a@b.de">m</a> <a href="seite.html">r</a></td></tr></table><img src="https://x/a.png" alt="A">`, false, nil)
	for _, want := range []string{`border="1"`, `style="color:red"`, `href="mailto:a@b.de" rel="noopener noreferrer" target="_blank"`, `href="seite.html"`, `alt="A"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("fehlt %s: %s", want, doc)
		}
	}
	eq(t, "blockierte Bilder", n, 1)
}
