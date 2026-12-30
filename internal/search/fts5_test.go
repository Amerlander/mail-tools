package search

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// Die FTS5-Tabelle aus packages/search/src/db.js, unveraendert. contentless_delete braucht SQLite >= 3.43.
const ftsSchema = `CREATE VIRTUAL TABLE fts USING fts5(
  subject, sender, recipients, body, alt,
  content='', contentless_delete=1,
  tokenize='unicode61 remove_diacritics 2',
  prefix='2 3'
)`

func TestSQLiteVersionReichtFuerContentlessDelete(t *testing.T) {
	db := open(t)
	var v string
	if err := db.QueryRow(`SELECT sqlite_version()`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	t.Logf("SQLite %s", v)
	if !atLeast(v, 3, 43) {
		t.Fatalf("SQLite %s, gebraucht wird >= 3.43", v)
	}
}

func TestFTS5ContentlessDelete(t *testing.T) {
	db := open(t)
	mustExec(t, db, ftsSchema)
	rows := []struct {
		id                                     int
		subject, sender, recipients, body, alt string
	}{
		{1, "Rechnung März", "Bäckerei Müller", "info@example.de", "Ihre Rechnung über 12 Euro", ""},
		{2, "Newsletter", "Shop", "info@example.de", "Angebote der Woche", "rechnung"},
		{3, "Einladung", "Verein", "mira@example.de", "Treffen am Freitag", ""},
	}
	for _, r := range rows {
		mustExec(t, db, `INSERT INTO fts(rowid, subject, sender, recipients, body, alt) VALUES(?, ?, ?, ?, ?, ?)`,
			r.id, r.subject, r.sender, r.recipients, r.body, r.alt)
	}

	// Diakritika und Praefix (prefix='2 3'): "muller" findet "Müller", "rech*" findet "Rechnung"
	if got := ids(t, db, `muller`); got != "1" {
		t.Errorf("muller: %s", got)
	}
	if got := ids(t, db, `rech*`); got != "1,2" {
		t.Errorf("rech*: %s", got)
	}
	if got := ids(t, db, `subject:rechnung`); got != "1" {
		t.Errorf("subject:rechnung: %s", got)
	}

	// contentless_delete=1: einzelne Zeilen loeschen und ersetzen, ohne die Spalteninhalte erneut anzugeben
	mustExec(t, db, `DELETE FROM fts WHERE rowid = 1`)
	if got := ids(t, db, `rech*`); got != "2" {
		t.Errorf("nach DELETE rech*: %s", got)
	}
	mustExec(t, db, `INSERT OR REPLACE INTO fts(rowid, subject, sender, recipients, body, alt) VALUES(2, 'Rechnung April', 'Shop', '', '', '')`)
	if got := ids(t, db, `newsletter`); got != "" {
		t.Errorf("nach REPLACE newsletter: %q", got)
	}
	if got := ids(t, db, `april`); got != "2" {
		t.Errorf("nach REPLACE april: %s", got)
	}

	// Rangfolge mit bm25 und Spaltengewichten wie in der Suche
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM fts WHERE fts MATCH 'treffen' ORDER BY bm25(fts, 10, 5, 2, 1, 1)`).Scan(&n); err != nil || n != 1 {
		t.Errorf("bm25: n=%d err=%v", n, err)
	}
}

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func ids(t *testing.T, db *sql.DB, match string) string {
	t.Helper()
	rows, err := db.Query(`SELECT rowid FROM fts WHERE fts MATCH ? ORDER BY rowid`, match)
	if err != nil {
		t.Fatalf("MATCH %s: %v", match, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id int
		rows.Scan(&id)
		out = append(out, strconv.Itoa(id))
	}
	return strings.Join(out, ",")
}

func atLeast(version string, major, minor int) bool {
	p := strings.Split(version, ".")
	if len(p) < 2 {
		return false
	}
	a, _ := strconv.Atoi(p[0])
	b, _ := strconv.Atoi(p[1])
	return a > major || a == major && b >= minor
}
