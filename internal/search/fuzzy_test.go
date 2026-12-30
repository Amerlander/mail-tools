package search

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// Portiert aus packages/search/test/fuzzy.test.js: unscharfe Suche in Stufen und zusammengefuehrter Ordnerbaum.

func newFuzzyFixture(t *testing.T) (string, *Service) {
	dataDir := t.TempDir()
	for i, m := range fuzzyMails {
		o := m.o
		o.msgid = fmt.Sprintf("f%d@example.de", i+1)
		writeMail(t, dataDir, m.konto, m.ordner, fmt.Sprintf("2024-01-01_10-00-%02d m%d", i+1, i+1), eml(o))
	}
	dbFile := filepath.Join(dataDir, "search-index.sqlite")
	if _, err := RunIndex(context.Background(), IndexOptions{DataDir: dataDir, DBFile: dbFile, Workers: 1}); err != nil {
		t.Fatal(err)
	}
	s := New(Options{DataDir: func() (string, error) { return dataDir, nil }, IndexFile: func() string { return dbFile }})
	t.Cleanup(s.Close)
	return dataDir, s
}

var schmeiss = []string{"Sie erhalten mehr Informationen jetzt online zum neuen Angebot", "Sensationelle Emissionen: Marmelade, Jogurt, Ostern und Nachtisch"}

func betreffs(r *Result) []string {
	out := []string{}
	for _, h := range r.Hits {
		out = append(out, h.Subject)
	}
	return out
}

func TestFuzzyBausteine(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"semon", "semron", 1}, {"smeron", "semron", 1}, {"semronn", "semron", 1}, {"kallendar", "kalender", 2}, {"kalendoxyer", "kalender", 3}} {
		if got := EditDistance(c.a, c.b, 2); got != c.want {
			t.Errorf("EditDistance(%s, %s) = %d, erwartet %d", c.a, c.b, got, c.want)
		}
	}
	if !StrengeFolge([]int{0, 1, 2, 3, 4, 5, 9, 10}, 8) || StrengeFolge([]int{0, 3, 7, 12, 20, 25}, 6) {
		t.Error("StrengeFolge")
	}

	// Mailtext wird uebersprungen, wenn genug exakte Betreff-Treffer vorne stehen (Partial)
	var rows []*DocRow
	for id := int64(1); id <= 3; id++ {
		ts := id * 86_400_000
		rows = append(rows, &DocRow{ID: id, Account: kontoA, Folder: "INBOX", Subject: fmt.Sprintf("Rechnung %d", id), DateTs: &ts})
	}
	T := BuildTargets(rows)
	var aufrufe []int
	extra := func(k, bis int) []ExtraHits { aufrufe = append(aufrufe, bis); return []ExtraHits{{1, []int64{99}}} }
	voll := FuzzySearch([]string{"rechnung"}, T, FuzzyOptions{Extra: extra, Limit: 10})
	if voll.Partial || !slices.Equal(aufrufe, []int{2}) {
		t.Errorf("voll: partial %v aufrufe %v", voll.Partial, aufrufe)
	}
	kurz := FuzzySearch([]string{"rechnung"}, T, FuzzyOptions{Extra: extra, Limit: 2})
	if !kurz.Partial || !slices.Equal(aufrufe, []int{2}) {
		t.Errorf("kurz: partial %v aufrufe %v", kurz.Partial, aufrufe)
	}
	var ids []int64
	for _, r := range kurz.Results {
		ids = append(ids, r.Row.ID)
	}
	eq(t, "neuere zuerst", ids, []int64{3, 2})
}

func TestFuzzy(t *testing.T) {
	_, s := newFuzzyFixture(t)
	search := func(p Params) *Result {
		t.Helper()
		r, err := s.Search(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	unscharf := func(q string) *Result { t.Helper(); return search(Params{Q: q, Fuzzy: "1"}) }
	ersteZwei := func(r *Result) []string {
		var out []string
		for _, h := range r.Hits[:min(2, len(r.Hits))] {
			out = append(out, h.Sender)
		}
		return sorted(out)
	}
	schmeissHinten := func(t *testing.T, what string, r *Result) {
		t.Helper()
		b := betreffs(r)
		for _, x := range schmeiss {
			if i := slices.Index(b, x); i >= 0 && i <= 1 {
				t.Errorf("%s: %q an Stelle %d", what, x, i)
			}
		}
	}

	t.Run("Semron zuerst, verstreute Buchstaben nie davor", func(t *testing.T) {
		r := unscharf("Semron")
		eq(t, "erste zwei", ersteZwei(r), []string{"Semron Berg", "Semron Wolfram"})
		if r.Hits[0].Stufe != 1 || r.Hits[1].Stufe != 1 {
			t.Errorf("Stufen %d %d", r.Hits[0].Stufe, r.Hits[1].Stufe)
		}
		schmeissHinten(t, "Semron", r)
		if slices.Index(betreffs(r), "Lemron-Eistee im Angebot") <= 1 {
			t.Errorf("Lemron: %v", betreffs(r))
		}
		r = search(Params{Q: "Semron"})
		eq(t, "ohne Schalter", ersteZwei(r), []string{"Semron Berg", "Semron Wolfram"})
		schmeissHinten(t, "ohne Schalter", r)
		for _, q := range []string{"Semon", "Semrn", "Smeron", "Semronn", "semron"} {
			r := unscharf(q)
			eq(t, q, ersteZwei(r), []string{"Semron Berg", "Semron Wolfram"})
			schmeissHinten(t, q, r)
		}
	})

	t.Run("Stufen", func(t *testing.T) {
		r := unscharf("Kalender")
		eq(t, "Reihenfolge", betreffs(r), []string{"Kalender fuer das Team", "Allgemeine Info", "Kalenderblatt Oktober", "Neuer Wandkalender",
			"Kalendar bestellt", "Der Kallendar ist da", "Kalendoxyer Lieferung"})
		var stufen []int
		for _, h := range r.Hits {
			stufen = append(stufen, h.Stufe)
		}
		eq(t, "Stufen", stufen, []int{1, 1, 2, 3, 4, 5, 6})
		eq(t, "where Text", r.Hits[1].Where, []string{"text"})
		if !slices.Contains(r.Hits[0].Where, "betreff") {
			t.Errorf("where: %v", r.Hits[0].Where)
		}
	})

	hits := func(segs []Segment) []string {
		var out []string
		for _, s := range segs {
			if s.Hit {
				out = append(out, s.Text)
			}
		}
		return out
	}
	find := func(r *Result, f func(Hit) bool) Hit {
		for _, h := range r.Hits {
			if f(h) {
				return h
			}
		}
		t.Fatalf("Treffer fehlt in %v", betreffs(r))
		return Hit{}
	}

	t.Run("Hervorhebung ganzer Wörter", func(t *testing.T) {
		r := unscharf("Semon")
		berg := find(r, func(h Hit) bool { return h.Sender == "Semron Berg" })
		eq(t, "Semon", hits(berg.SenderSegments), []string{"Semron"})
		if !slices.Contains(berg.Where, "absender") {
			t.Errorf("where: %v", berg.Where)
		}
		k := unscharf("Kalender")
		eq(t, "Wandkalender", hits(find(k, func(h Hit) bool { return h.Subject == "Neuer Wandkalender" }).SubjectSegments), []string{"Wandkalender"})
		eq(t, "Kalendar", hits(find(k, func(h Hit) bool { return h.Subject == "Kalendar bestellt" }).SubjectSegments), []string{"Kalendar"})
		ganz := regexp.MustCompile(`^[\p{L}\p{N}]{3,}$`)
		for _, h := range append(r.Hits, k.Hits...) {
			for _, x := range append(hits(h.SubjectSegments), hits(h.SenderSegments)...) {
				if !ganz.MatchString(x) {
					t.Errorf("Teilwort hervorgehoben: %q", x)
				}
			}
		}
	})

	t.Run("Diakritika auch bei Tippfehlern", func(t *testing.T) {
		muell := []string{"Lieferung Paletten", "Projekt Nordlicht", "Projekt Suedwind"}
		for _, q := range []string{"Müller", "Mueller", "Muller", "Muler", "Mülller", "Mueler"} {
			eq(t, q, sorted(betreffs(unscharf(q))), muell)
		}
		for _, h := range unscharf("Muller").Hits {
			eq(t, "Muller Stufe", h.Stufe, 1)
		}
		for _, h := range unscharf("Muler").Hits {
			eq(t, "Muler Stufe", h.Stufe, 4)
		}
		for _, q := range []string{"Jürgen", "Juergen", "Jurgen", "Juergn", "Jürgn", "Jurgne"} {
			eq(t, q, betreffs(unscharf(q)), []string{"Termin Werkstatt"})
		}
		eq(t, "Dörtte", betreffs(unscharf("Dörtte")), []string{"Projekt Nordlicht"})
		if w := find(unscharf("Muller"), func(h Hit) bool { return h.Subject == "Lieferung Paletten" }).Where; !slices.Contains(w, "empfaenger") {
			t.Errorf("where: %v", w)
		}
	})

	t.Run("Mehrwort-Anfragen", func(t *testing.T) {
		eq(t, "Semron Unterlagen", betreffs(unscharf("Semron Unterlagen")), []string{"Unterlagen fuer Montag"})
		r := unscharf("Semon Unterlagn")
		eq(t, "Semon Unterlagn", betreffs(r), []string{"Unterlagen fuer Montag"})
		eq(t, "Stufe", r.Hits[0].Stufe, 4)
		eq(t, "Semron Unter", unscharf("Semron Unter").Hits[0].Stufe, 2)
		eq(t, "Semron Kalender", len(unscharf("Semron Kalender").Hits), 0)
		eq(t, "Projekt -Suedwind", betreffs(unscharf("Projekt -Suedwind")), []string{"Projekt Nordlicht"})
	})

	t.Run("FolderKey", func(t *testing.T) {
		eq(t, "INBOX", FolderKey("INBOX"), FolderKey("Inbox"))
		eq(t, "Posteingang", FolderKey("Posteingang"), "posteingang")
		for key, namen := range map[string][]string{
			"gesendet": {"Sent", "Sent Items", "Gesendet", "Gesendete Elemente"}, "papierkorb": {"Trash", "Deleted", "Deleted Messages", "Papierkorb", "Gelöscht"},
			"spam": {"Spam", "Junk", "Unerwünscht"}, "entwuerfe": {"Drafts", "Entwürfe"}, "archiv": {"Archive", "Archives", "Archiviert"},
		} {
			for _, n := range namen {
				eq(t, n, FolderKey(n), key)
			}
		}
		eq(t, "Junk/Phishing", FolderKey("Junk/Phishing & Betrug"), FolderKey("Spam/Phishing & Betrug"))
		for _, p := range []string{"Spam", "Junk/Phishing & Betrug", "Unerwünscht"} {
			eq(t, p, IsSpamFolder(p), true)
		}
		for _, p := range []string{"Papierkorb", "Trash", "Deleted Messages", "Gelöscht"} {
			eq(t, p, IsTrashFolder(p), true)
		}
	})

	t.Run("MergeFolders", func(t *testing.T) {
		m := MergeFolders([]Group{{kontoA, "INBOX", 120}, {kontoB, "Inbox", 14}, {kontoB, "Kunden", 2}, {kontoA, "kunden", 1}})
		eq(t, "merged", m, []Merged{
			{"kunden", "Kunden", 3, []MergedAccount{{kontoA, 1}, {kontoB, 2}}},
			{"posteingang", "Posteingang", 134, []MergedAccount{{kontoA, 120}, {kontoB, 14}}},
		})
	})

	mergedKey := func(r *Result, key string) *Merged {
		for i := range r.Facets.Merged {
			if r.Facets.Merged[i].Key == key {
				return &r.Facets.Merged[i]
			}
		}
		return nil
	}
	konten := func(m *Merged) []string {
		var out []string
		for _, a := range m.Accounts {
			out = append(out, a.Account)
		}
		return out
	}

	t.Run("Facetten über beide Konten", func(t *testing.T) {
		r := search(Params{})
		ein := mergedKey(r, "posteingang")
		eq(t, "Label", ein.Label, "Posteingang")
		eq(t, "Konten", konten(ein), []string{kontoA, kontoB})
		sum := 0
		for _, a := range ein.Accounts {
			sum += a.Count
		}
		eq(t, "Summe", ein.Count, sum)
		eq(t, "projekte", konten(mergedKey(r, "posteingang/projekte")), []string{kontoA, kontoB})
		eq(t, "gesendet", mergedKey(r, "gesendet").Accounts, []MergedAccount{{kontoA, 1}, {kontoB, 1}})
		for _, m := range r.Facets.Merged {
			if len(m.Key) >= 4 && m.Key[:4] == "spam" {
				t.Errorf("Spam sichtbar: %v", m)
			}
		}
		mitSpam := mergedKey(search(Params{ExcludeSpam: "0"}), "spam/phishing betrug")
		eq(t, "Spam", *mitSpam, Merged{"spam/phishing betrug", "Spam/Phishing & Betrug", 2, []MergedAccount{{kontoA, 1}, {kontoB, 1}}})
		eq(t, "nur B", konten(mergedKey(search(Params{Accounts: []string{kontoB}}), "posteingang")), []string{kontoB})
	})

	t.Run("Filter über zusammengeführten Knoten", func(t *testing.T) {
		r := search(Params{Q: "projekt", Folders: []string{"*:posteingang"}})
		eq(t, "projekt", sorted(betreffs(r)), []string{"Projekt Nordlicht", "Projekt Suedwind"})
		eq(t, "nur B", betreffs(search(Params{Q: "projekt", Folders: []string{"*:posteingang/projekte"}, Accounts: []string{kontoB}})), []string{"Projekt Suedwind"})
		eq(t, "gesendet", sorted(betreffs(search(Params{Folders: []string{"*:gesendet"}}))), []string{"Lieferung Paletten", "Termin Werkstatt"})
		eq(t, "Anzeigename", search(Params{Folders: []string{"*:Sent Items"}}).Total, 2)
		eq(t, "Spam aus", search(Params{Folders: []string{"*:spam"}}).Total, 0)
		eq(t, "Spam an", search(Params{Folders: []string{"*:spam"}, ExcludeSpam: "0"}).Total, 2)
		eq(t, "unscharf", betreffs(search(Params{Q: "Projet", Fuzzy: "1", Folders: []string{"*:posteingang"}, Accounts: []string{kontoA}})), []string{"Projekt Nordlicht"})
		eq(t, "konto:Ordner", betreffs(search(Params{Folders: []string{kontoB + ":Inbox/Projekte"}})), []string{"Projekt Suedwind"})
	})
}
