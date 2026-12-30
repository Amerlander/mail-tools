package search

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"

	_ "modernc.org/sqlite"
)

// SQLite-Datei des Suchindex (modernc.org/sqlite, reines Go): Schema, Meta-Werte, Pfade. Wie packages/search/src/db.js.

// SchemaVersion bei jeder Aenderung an Tabellen oder Normalisierung erhoehen: der Index wird dann neu aufgebaut.
// 2: erster Index der Go-Fassung (Node schreibt 1), damit er beim ersten Go-Start einmal neu entsteht.
// 3: PDF attachments (table pdfs, column att in fts) and the provider's note about the sender (docs.note).
// 4: what a mail offers for unsubscribing (docs.unsub).
// 5: all attachments with their names (table files instead of pdfs, column files in fts), text of Office files, scans and images.
const SchemaVersion = 5

// IndexFileFor: MAIL_SEARCH_INDEX oder <dataDir>/search-index.sqlite
func IndexFileFor(dataDir string, getenv func(string) string) string {
	if f := getenv("MAIL_SEARCH_INDEX"); f != "" {
		if abs, err := filepath.Abs(f); err == nil {
			return abs
		}
		return f
	}
	return filepath.Join(dataDir, "search-index.sqlite")
}

const schema = `
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS docs (
  id INTEGER PRIMARY KEY,
  account TEXT NOT NULL,
  folder TEXT NOT NULL,
  dir TEXT NOT NULL,
  eml TEXT NOT NULL,
  msgid TEXT,
  subject TEXT NOT NULL DEFAULT '',
  sender_name TEXT NOT NULL DEFAULT '',
  sender_addr TEXT NOT NULL DEFAULT '',
  recipients TEXT NOT NULL DEFAULT '',
  date_ts INTEGER,
  has_att INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  mtime INTEGER NOT NULL DEFAULT 0,
  spam INTEGER NOT NULL DEFAULT 0,
  trash INTEGER NOT NULL DEFAULT 0,
  note INTEGER NOT NULL DEFAULT 0,
  unsub INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS docs_eml ON docs(account, eml);
CREATE INDEX IF NOT EXISTS docs_date ON docs(date_ts DESC);
CREATE INDEX IF NOT EXISTS docs_folder ON docs(account, folder);
CREATE INDEX IF NOT EXISTS docs_msgid ON docs(msgid);
CREATE INDEX IF NOT EXISTS docs_unsub ON docs(date_ts) WHERE unsub > 0;
-- schmale Schattentabelle fuer Filter/Zaehlung/Facetten (flags: 1 Spam, 2 Papierkorb, 4 Anhang)
CREATE TABLE IF NOT EXISTS folders (fid INTEGER PRIMARY KEY, account TEXT NOT NULL, folder TEXT NOT NULL, UNIQUE(account, folder));
CREATE TABLE IF NOT EXISTS dm (id INTEGER PRIMARY KEY, fid INTEGER NOT NULL, flags INTEGER NOT NULL DEFAULT 0, date_ts INTEGER);
CREATE INDEX IF NOT EXISTS dm_date ON dm(date_ts DESC);
CREATE INDEX IF NOT EXISTS dm_fid ON dm(fid);
CREATE TABLE IF NOT EXISTS bodies (id INTEGER PRIMARY KEY, body TEXT NOT NULL DEFAULT '');
-- attachments: nr counts those of a mail, kind is how the text is read (filetext.Kind, 0: only the name counts), body is empty unless it was (state: files.go)
CREATE TABLE IF NOT EXISTS files (doc INTEGER NOT NULL, nr INTEGER NOT NULL, name TEXT NOT NULL, kind INTEGER NOT NULL DEFAULT 0, state INTEGER NOT NULL DEFAULT 0,
  body TEXT NOT NULL DEFAULT '', UNIQUE(doc, nr));
CREATE INDEX IF NOT EXISTS files_kind ON files(kind, state);
-- old mails whose sender was checked (oldsenders.go). again: 0 done with, else look again from then on (ms). Without this table, as in
-- an index from before, all of them are looked at once more, which asks the DNS nothing again; so it needs no new SchemaVersion.
CREATE TABLE IF NOT EXISTS old_checks (id INTEGER PRIMARY KEY, again INTEGER NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(
  subject, sender, recipients, body, alt, att, files,
  content='', contentless_delete=1,
  tokenize='unicode61 remove_diacritics 2',
  prefix='2 3'
);
`

// dbConn: eine einzelne Verbindung (Pragmas, data_version und BEGIN/COMMIT gelten je Verbindung)
type dbConn struct {
	db *sql.DB
	*sql.Conn
}

func (c *dbConn) Close() error {
	if c == nil {
		return nil
	}
	c.Conn.Close()
	return c.db.Close()
}

func openConn(file string, pragmas string) (*dbConn, error) {
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		db.Close()
		return nil, err
	}
	c := &dbConn{db, conn}
	if _, err := c.ExecContext(context.Background(), pragmas); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// openWrite: Datenbank zum Schreiben oeffnen (Indexer) und Schema anlegen.
// busy_timeout comes first: journal_mode already reads the file, and without it SQLite gives up at once while another connection holds it.
func openWrite(file string) (*dbConn, error) {
	c, err := openConn(file, "PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA temp_store = MEMORY; PRAGMA cache_size = -65536;")
	if err != nil {
		return nil, err
	}
	if _, err := c.ExecContext(context.Background(), schema); err != nil {
		c.Close()
		return nil, err
	}
	if getMeta(c, "schema_version") == nil {
		if err := setMeta(c, "schema_version", strconv.Itoa(SchemaVersion)); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

// openRead: Datenbank zum Lesen oeffnen (Server). nil, wenn die Datei fehlt.
func openRead(file string) (*dbConn, error) {
	if _, err := os.Stat(file); err != nil {
		return nil, nil
	}
	return openConn(file, "PRAGMA busy_timeout = 2000; PRAGMA query_only = 1; PRAGMA cache_size = -32768; PRAGMA temp_store = MEMORY;")
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func getMeta(db queryer, key string) *string {
	var v sql.NullString
	if err := db.QueryRowContext(context.Background(), `SELECT value FROM meta WHERE key = ?`, key).Scan(&v); err != nil || !v.Valid {
		return nil
	}
	return &v.String
}

func setMeta(db queryer, key, value string) error {
	_, err := db.ExecContext(context.Background(), `INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// schemaVersionOf: Schema-Version der Datei (ok = false: unbekannt/leer)
func schemaVersionOf(db queryer) (float64, bool) {
	v := getMeta(db, "schema_version")
	if v == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(jsTrim(*v), 64)
	return f, err == nil
}

func schemaOk(db queryer) bool {
	v, ok := schemaVersionOf(db)
	return ok && v == SchemaVersion
}
