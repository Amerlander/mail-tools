package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/sendercheck"
)

// Indexer: durchlaeuft <dataDir>/<konto>/..., vergleicht jede .eml (Pfad, mtime, Groesse) mit dem Index und parst
// nur Neue/Geaenderte. Verschobene Mails (Nachsortieren) werden ueber Message-ID + Groesse erkannt und nur
// umgetragen. Wie packages/search/src/indexer.js; laeuft hier in Goroutinen statt in Kindprozess und worker_threads.

const (
	FlagSpam  = 1
	FlagTrash = 2
	FlagAtt   = 4
)

// KontoRE: gueltiger Kontoname (KONTO_RE)
var KontoRE = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._-]*$`)

var errAbbruch = lang.Error("Indexieren abgebrochen")

// AccountDirs: Konten im Datenordner, Unterordner mit gueltigem Kontonamen (keine versteckten wie .obsidian).
func AccountDirs(dataDir string) ([]string, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && KontoRE.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

var reDirDate = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})_(\d{1,2})-(\d{1,2})-(\d{1,2})`)

// dateFromDir: Datum aus dem Namen des Mail-Ordners (Ortszeit), wie dateFromDir
func dateFromDir(name string) (int64, bool) {
	m := reDirDate.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n := make([]int, 6)
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.Local).UnixMilli(), true
}

func parentRel(rel string) string {
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// mtimeMs wie Math.round(stat.mtimeMs)
func mtimeMs(fi os.FileInfo) int64 {
	ns := fi.ModTime().UnixNano()
	return (ns + 500_000) / 1_000_000
}

// --- Schreibfunktionen fuer einen Datensatz (docs + bodies + fts + dm), wie makeWriter

type item struct {
	account, folder, dir, eml, abs string
	size, mtime                    int64
	doc                            *knownDoc // gesetzt: geaenderte Mail
}

type knownDoc struct {
	id                int64
	account, dir, eml string
	msgid             *string
	size, mtime       int64
}

type writer struct {
	ctx   context.Context
	c     *dbConn
	stmts map[string]*sql.Stmt
	fids  map[string]int64

	unchecked []int64 // indexRun.unchecked
}

var writerSQL = map[string]string{
	"insertDoc": `INSERT INTO docs(account, folder, dir, eml, msgid, subject, sender_name, sender_addr, recipients, date_ts, has_att, size, mtime, spam, trash, note, unsub)
    VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
	"updateDoc":    `UPDATE docs SET msgid = ?, subject = ?, sender_name = ?, sender_addr = ?, recipients = ?, date_ts = ?, has_att = ?, size = ?, mtime = ?, note = ?, unsub = ? WHERE id = ?`,
	"upsertBody":   `INSERT INTO bodies(id, body) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET body = excluded.body`,
	"insertFts":    `INSERT INTO fts(rowid, subject, sender, recipients, body, alt, att, files) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
	"insertFile":   `INSERT INTO files(doc, nr, name, kind) VALUES(?, ?, ?, ?)`,
	"updateFile":   `UPDATE files SET state = ?, body = ? WHERE doc = ? AND nr = ?`,
	"deleteFiles":  `DELETE FROM files WHERE doc = ?`,
	"selectNames":  `SELECT name FROM files WHERE doc = ? ORDER BY nr`,
	"selectTexts":  `SELECT d.subject, d.sender_name, d.sender_addr, d.recipients, b.body FROM docs d JOIN bodies b ON b.id = d.id WHERE d.id = ?`,
	"deleteFts":    `DELETE FROM fts WHERE rowid = ?`,
	"moveDoc":      `UPDATE docs SET account = ?, folder = ?, dir = ?, eml = ?, size = ?, mtime = ?, spam = ?, trash = ? WHERE id = ?`,
	"deleteDoc":    `DELETE FROM docs WHERE id = ?`,
	"deleteBody":   `DELETE FROM bodies WHERE id = ?`,
	"insertFolder": `INSERT INTO folders(account, folder) VALUES(?, ?) ON CONFLICT(account, folder) DO NOTHING`,
	"selectFolder": `SELECT fid FROM folders WHERE account = ? AND folder = ?`,
	"upsertDm":     `INSERT INTO dm(id, fid, flags, date_ts) VALUES(?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET fid = excluded.fid, flags = excluded.flags, date_ts = excluded.date_ts`,
	"moveDm":       `UPDATE dm SET fid = ?, flags = (flags & 4) | ? WHERE id = ?`,
	"deleteDm":     `DELETE FROM dm WHERE id = ?`,
	"updateDm":     `UPDATE dm SET flags = (flags & 3) | ?, date_ts = ? WHERE id = ?`,
	"updateNote":   `UPDATE docs SET note = ?, unsub = ? WHERE id = ?`,
	"oldDone":      `INSERT INTO old_checks(id, again) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET again = excluded.again`,
	"deleteOld":    `DELETE FROM old_checks WHERE id = ?`,
}

func newWriter(ctx context.Context, c *dbConn) (*writer, error) {
	w := &writer{ctx: ctx, c: c, stmts: map[string]*sql.Stmt{}, fids: map[string]int64{}}
	for k, q := range writerSQL {
		st, err := c.PrepareContext(context.Background(), q)
		if err != nil {
			w.close()
			return nil, err
		}
		w.stmts[k] = st
	}
	return w, nil
}

func (w *writer) close() {
	for _, st := range w.stmts {
		st.Close()
	}
}

func (w *writer) exec(name string, args ...any) (sql.Result, error) {
	return w.stmts[name].ExecContext(context.Background(), args...)
}

func (w *writer) fidFor(account, folder string) (int64, error) {
	k := account + "\x00" + folder
	if fid, ok := w.fids[k]; ok {
		return fid, nil
	}
	if _, err := w.exec("insertFolder", account, folder); err != nil {
		return 0, err
	}
	var fid int64
	if err := w.stmts["selectFolder"].QueryRowContext(context.Background(), account, folder).Scan(&fid); err != nil {
		return 0, err
	}
	w.fids[k] = fid
	return fid, nil
}

func ordnerFlags(folder string) int64 {
	var f int64
	if IsSpamFolder(folder) {
		f |= FlagSpam
	}
	if IsTrashFolder(folder) {
		f |= FlagTrash
	}
	return f
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func nullStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// ftsRow: die Spalten subject, sender, recipients, body (gefaltet), alt, att (Text der Anhaenge) und files (ihre Namen) einer Mail
type ftsRow [7]string

func ftsTexts(r *Record, texts ...string) *ftsRow {
	sender := r.SenderName + " " + r.SenderAddr
	att := strings.Join(texts, "\n")
	names := make([]string, len(r.files))
	for i, f := range r.files {
		names[i] = f.name
	}
	files := strings.Join(names, "\n")
	return &ftsRow{Fold(r.Subject), Fold(sender), Fold(r.Recipients), Fold(r.Body), AltForms(r.Subject, sender, r.Recipients, r.Body, att, files), Fold(att), Fold(files)}
}

func (w *writer) insertFts(id int64, f *ftsRow) error {
	_, err := w.exec("insertFts", id, f[0], f[1], f[2], f[3], f[4], f[5], f[6])
	return err
}

func (w *writer) fts(id int64, r *Record) error {
	if _, err := w.exec("upsertBody", id, r.Body); err != nil {
		return err
	}
	f := r.fts
	if f == nil {
		f = ftsTexts(r)
	}
	if err := w.insertFts(id, f); err != nil {
		return err
	}
	for i, f := range r.files { // their text follows in readFiles
		if _, err := w.exec("insertFile", id, i, f.name, f.kind); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) insert(it *item, r *Record, date int64) error {
	res, err := w.exec("insertDoc", it.account, it.folder, it.dir, it.eml, nullStr(r.MsgID), r.Subject, r.SenderName, r.SenderAddr, r.Recipients,
		date, r.HasAtt, it.size, it.mtime, b2i(IsSpamFolder(it.folder)), b2i(IsTrashFolder(it.folder)), r.note, r.unsub)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if r.unchecked {
		w.unchecked = append(w.unchecked, id)
	}
	if err := w.fts(id, r); err != nil {
		return err
	}
	fid, err := w.fidFor(it.account, it.folder)
	if err != nil {
		return err
	}
	flags := ordnerFlags(it.folder)
	if r.HasAtt != 0 {
		flags |= FlagAtt
	}
	_, err = w.exec("upsertDm", id, fid, flags, date)
	return err
}

func (w *writer) update(id int64, it *item, r *Record, date int64) error {
	if _, err := w.exec("updateDoc", nullStr(r.MsgID), r.Subject, r.SenderName, r.SenderAddr, r.Recipients, date, r.HasAtt, it.size, it.mtime, r.note, r.unsub, id); err != nil {
		return err
	}
	for _, n := range []string{"deleteFts", "deleteFiles", "deleteOld"} {
		if _, err := w.exec(n, id); err != nil {
			return err
		}
	}
	if err := w.fts(id, r); err != nil {
		return err
	}
	var att int64
	if r.HasAtt != 0 {
		att = FlagAtt
	}
	_, err := w.exec("updateDm", att, date, id) // Ort bleibt gleich
	return err
}

func (w *writer) move(id int64, f *item) error {
	fl := ordnerFlags(f.folder)
	if _, err := w.exec("moveDoc", f.account, f.folder, f.dir, f.eml, f.size, f.mtime, fl&FlagSpam, (fl&FlagTrash)>>1, id); err != nil {
		return err
	}
	fid, err := w.fidFor(f.account, f.folder)
	if err != nil {
		return err
	}
	_, err = w.exec("moveDm", fid, fl, id)
	return err
}

func (w *writer) remove(id int64) error {
	for _, n := range []string{"deleteFts", "deleteBody", "deleteFiles", "deleteOld", "deleteDm", "deleteDoc"} {
		if _, err := w.exec(n, id); err != nil {
			return err
		}
	}
	return nil
}

func tx(c *dbConn, fn func() error) error {
	ctx := context.Background()
	if _, err := c.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	if err := fn(); err != nil {
		c.ExecContext(ctx, "ROLLBACK")
		return err
	}
	_, err := c.ExecContext(ctx, "COMMIT")
	return err
}

// RebuildFileFor: Datei fuer einen Neuaufbau in eine Nebendatei
func RebuildFileFor(file string) string { return file + ".neu" }

// RemoveDBFiles loescht die Datenbank samt -wal, -shm, -journal.
func RemoveDBFiles(file string) error {
	for _, f := range []string{file, file + "-wal", file + "-shm", file + "-journal"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// FehlerBeispiel: eine Mail, die sich nicht lesen liess
type FehlerBeispiel struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// Stats: Zahlen eines Laufs (Fortschritt und Ergebnis), Schluessel wie in Node
type Stats struct {
	Seen            int              `json:"seen"`
	Unchanged       int              `json:"unchanged"`
	Neu             int              `json:"neu"`
	Aktualisiert    int              `json:"aktualisiert"`
	Verschoben      int              `json:"verschoben"`
	Entfernt        int              `json:"entfernt"`
	Fehler          int              `json:"fehler"`
	ZuLesen         int              `json:"zuLesen"`
	Gelesen         int              `json:"gelesen"`
	FileMails       int              `json:"fileMails"` // mails whose attachments are read in this run
	FilesRead       int              `json:"filesRead"` // of these done
	Phase           string           `json:"phase"`
	Ms              int64            `json:"ms"`
	FehlerBeispiele []FehlerBeispiel `json:"fehlerBeispiele"`
}

func (s Stats) copyWith(maxBeispiele int) Stats {
	b := s.FehlerBeispiele
	if len(b) > maxBeispiele {
		b = b[:maxBeispiele]
	}
	s.FehlerBeispiele = append([]FehlerBeispiel{}, b...)
	return s
}

// IndexOptions wie die Optionen von runIndex
type IndexOptions struct {
	DataDir    string
	DBFile     string
	Mode       string   // "aktualisieren" (Standard) oder "neu"
	Accounts   []string // nil = alle
	OnProgress func(Stats)
	Workers    int // Parser-Goroutinen (0 = Kerne - 1, hoechstens 6)
	BatchSize  int // Standard 200
	// Hosts: IMAP server per account, tells whose confirmation note counts (senderNote)
	Hosts map[string]string
	// SenderChecks, KeyLookup, SenderNotes: as in Options
	SenderChecks *sendercheck.Store
	KeyLookup    sendercheck.Lookup
	SenderNotes  *PlaceStore
	// NewFileReader: nil = attachments are listed but not read
	NewFileReader func() FileReader
	// OnlyFiles: only read the attachments, continuing the numbers of the run before (after a rebuild, see Swap)
	OnlyFiles *Stats
	// Cold: mails that are only in the second copy of the backup (nil: there are none)
	Cold Cold
}

// IndexResult wie die Rueckgabe von runIndex: Swap = Target ist Nebendatei und muss den Index ersetzen. The
// attachments are then still unread: they follow with OnlyFiles in the index put in place, so that the search does not
// have to wait for them.
type IndexResult struct {
	Cancelled bool   `json:"cancelled"`
	Target    string `json:"target"`
	Swap      bool   `json:"swap"`
	Stats     Stats  `json:"stats"`
}

type indexRun struct {
	IndexOptions
	ctx   context.Context
	t0    time.Time
	mu    sync.Mutex
	stats Stats
	last  time.Time

	unchecked []int64 // mails added in this run whose sender is to be checked (checkSenders)
}

func (x *indexRun) judge(account string) *Judge {
	return &Judge{account: account, host: x.Hosts[account], kept: x.SenderChecks, lookup: x.KeyLookup, places: x.SenderNotes}
}

func (x *indexRun) melde(force bool) {
	x.mu.Lock()
	x.stats.Ms = time.Since(x.t0).Milliseconds()
	if x.OnProgress == nil || !force && time.Since(x.last) <= 250*time.Millisecond {
		x.mu.Unlock()
		return
	}
	x.last = time.Now()
	s := x.stats.copyWith(5)
	x.mu.Unlock()
	x.OnProgress(s)
}

func (x *indexRun) fehler(file string, err error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.stats.Fehler++
	if len(x.stats.FehlerBeispiele) < 20 {
		rel, e := filepath.Rel(x.DataDir, file)
		if e != nil {
			rel = file
		}
		x.stats.FehlerBeispiele = append(x.stats.FehlerBeispiele, FehlerBeispiel{filepath.ToSlash(rel), cutUTF16(err.Error(), 200)})
	}
}

func (x *indexRun) aborted() bool { return x.ctx.Err() != nil }

// RunIndex: Index aufbauen oder aktualisieren. Abbrechen ueber ctx: Cancelled = true, bei Neuaufbau in die
// Nebendatei wird die verworfen.
func RunIndex(ctx context.Context, o IndexOptions) (res IndexResult, err error) {
	if o.Mode == "" {
		o.Mode = "aktualisieren"
	}
	if o.BatchSize == 0 {
		o.BatchSize = 200
	}
	if o.Workers <= 0 {
		o.Workers = max(1, min(6, runtime.NumCPU()-1))
	}
	x := &indexRun{IndexOptions: o, ctx: ctx, t0: time.Now(), stats: Stats{Phase: "suchen", FehlerBeispiele: []FehlerBeispiel{}}}

	// Neuaufbau in Nebendatei, wenn gewuenscht oder das Schema nicht passt; beim allerersten Mal direkt in die Datei
	swap := false
	target := o.DBFile
	if _, err := os.Stat(o.DBFile); err == nil {
		ok := false
		if probe, err := openConn(o.DBFile, "PRAGMA busy_timeout = 2000;"); err == nil {
			ok = schemaOk(probe)
			probe.Close()
		}
		if o.Mode == "neu" || !ok {
			swap, target = true, RebuildFileFor(o.DBFile)
		}
	}
	if swap {
		if err := RemoveDBFiles(target); err != nil {
			return res, err
		}
	}
	db, err := openWrite(target)
	if err != nil {
		return res, err
	}
	defer func() {
		db.Close()
		if swap && x.aborted() {
			RemoveDBFiles(target)
		}
	}()

	if o.OnlyFiles != nil {
		x.stats = o.OnlyFiles.copyWith(20)
		x.t0 = x.t0.Add(-time.Duration(x.stats.Ms) * time.Millisecond)
	} else {
		err = x.run(db)
	}
	if err == nil && !swap {
		err = x.checkSenders(db) // before the attachments: those of confirmed senders are read
	}
	if err == nil && !swap {
		err = x.readFiles(db)
	}
	if err == nil {
		err = x.finish(db)
	}
	x.stats.Ms = time.Since(x.t0).Milliseconds()
	if err != nil && (errors.Is(err, errAbbruch) || x.aborted()) {
		x.stats.Phase = "abgebrochen"
		return IndexResult{Cancelled: true, Target: target, Swap: swap, Stats: x.stats.copyWith(20)}, nil
	}
	if err != nil {
		return res, err
	}
	return IndexResult{Target: target, Swap: swap, Stats: x.stats.copyWith(20)}, nil
}

type walkTask struct {
	kind    string // ordner, bekannt, unbekannt
	account string
	rel     string
	docs    []*knownDoc
	nurNeue bool
}

func (x *indexRun) run(db *dbConn) error {
	bg := context.Background()
	alle, err := AccountDirs(x.DataDir)
	if err != nil {
		return err
	}
	konten := alle
	if x.Accounts != nil {
		konten = nil
		for _, k := range alle {
			for _, a := range x.Accounts {
				if a == k {
					konten = append(konten, k)
					break
				}
			}
		}
	}

	// Bekannte Mails laden (in der Reihenfolge der Datenbank)
	var known []*knownDoc
	knownBy := map[string]*knownDoc{}     // account\0eml
	knownDirs := map[string][]*knownDoc{} // account\0dir
	q := `SELECT id, account, dir, eml, msgid, size, mtime FROM docs`
	var args []any
	if x.Accounts != nil {
		ph := make([]string, len(x.Accounts))
		for i, a := range x.Accounts {
			ph[i] = "?"
			args = append(args, a)
		}
		in := strings.Join(ph, ",")
		if in == "" {
			in = "''"
		}
		q += ` WHERE account IN (` + in + `)`
	}
	rows, err := db.QueryContext(bg, q, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		d := &knownDoc{}
		var msgid sql.NullString
		if err := rows.Scan(&d.id, &d.account, &d.dir, &d.eml, &msgid, &d.size, &d.mtime); err != nil {
			rows.Close()
			return err
		}
		if msgid.Valid {
			d.msgid = &msgid.String
		}
		known = append(known, d)
		knownBy[d.account+"\x00"+d.eml] = d
		k := d.account + "\x00" + d.dir
		knownDirs[k] = append(knownDirs[k], d)
	}
	rows.Close()

	cold, err := x.coldMails(konten) // before the folders are read, see addCold
	if err != nil {
		return err
	}

	// 1. Verzeichnisbaum durchlaufen
	seen := map[string]bool{}
	var changed, fresh []*item
	var mu sync.Mutex // seen, changed, fresh, stats.seen/unchanged
	neueEml := func(account, dirRel, abs, name string) {
		emlRel := dirRel + "/" + name
		file := filepath.Join(abs, name)
		fi, err := os.Stat(file)
		if err != nil {
			x.fehler(file, err)
			return
		}
		key := account + "\x00" + emlRel
		mu.Lock()
		x.mu.Lock()
		x.stats.Seen++
		seen[key] = true
		mt := mtimeMs(fi)
		if doc := knownBy[key]; doc != nil {
			if doc.mtime == mt && doc.size == fi.Size() {
				x.stats.Unchanged++
			} else {
				changed = append(changed, &item{account: doc.account, dir: doc.dir, eml: doc.eml, abs: file, mtime: mt, size: fi.Size(), doc: doc})
			}
		} else {
			fresh = append(fresh, &item{account: account, folder: parentRel(dirRel), dir: dirRel, eml: emlRel, abs: file, mtime: mt, size: fi.Size()})
		}
		x.mu.Unlock()
		mu.Unlock()
		x.melde(false)
	}
	work := func(t walkTask, push func(walkTask)) {
		root := filepath.Join(x.DataDir, t.account)
		abs := root
		if t.rel != "" {
			abs = filepath.Join(append([]string{root}, strings.Split(t.rel, "/")...)...)
		}
		if t.kind == "bekannt" {
			// Bekannter Mail-Ordner: nur die bekannten .eml pruefen (ein stat pro Mail statt Verzeichnis lesen)
			fehlt := false
			for _, d := range t.docs {
				file := filepath.Join(append([]string{root}, strings.Split(d.eml, "/")...)...)
				fi, err := os.Stat(file)
				if err != nil {
					fehlt = true
					continue
				}
				mt := mtimeMs(fi)
				mu.Lock()
				x.mu.Lock()
				x.stats.Seen++
				seen[t.account+"\x00"+d.eml] = true
				if d.mtime == mt && d.size == fi.Size() {
					x.stats.Unchanged++
				} else {
					changed = append(changed, &item{account: d.account, dir: d.dir, eml: d.eml, abs: file, mtime: mt, size: fi.Size(), doc: d})
				}
				x.mu.Unlock()
				mu.Unlock()
			}
			if fehlt {
				push(walkTask{kind: "unbekannt", account: t.account, rel: t.rel, nurNeue: true})
			}
			x.melde(false)
			return
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				x.fehler(abs, err)
			}
			return
		}
		var dirs, emls []string
		for _, e := range entries {
			if e.IsDir() {
				if !AttachmentsOfLostMail(entries, e.Name()) {
					dirs = append(dirs, e.Name())
				}
			} else if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), ".eml") {
				emls = append(emls, e.Name())
			}
		}
		if len(emls) > 0 && t.rel != "" {
			// Mail-Ordner: darunter liegen nur noch assets/ und attachments/
			for _, name := range emls {
				if t.nurNeue {
					mu.Lock()
					s := seen[t.account+"\x00"+t.rel+"/"+name]
					mu.Unlock()
					if s {
						continue
					}
				}
				neueEml(t.account, t.rel, abs, name)
			}
			return
		}
		for _, name := range dirs {
			rel := name
			if t.rel != "" {
				rel = t.rel + "/" + name
			}
			if docs := knownDirs[t.account+"\x00"+rel]; docs != nil {
				push(walkTask{kind: "bekannt", account: t.account, rel: rel, docs: docs})
			} else {
				push(walkTask{kind: "ordner", account: t.account, rel: rel})
			}
		}
	}
	var seed []walkTask
	for _, k := range konten {
		seed = append(seed, walkTask{kind: "ordner", account: k})
	}
	pool(x.ctx, 64, seed, work)
	if x.aborted() {
		return errAbbruch
	}
	if fresh, err = x.addCold(konten, cold, known, seen, fresh); err != nil {
		return err
	}
	// feste Reihenfolge (Node: Reihenfolge des Durchlaufs)
	sort.Slice(fresh, func(a, b int) bool {
		if fresh[a].account != fresh[b].account {
			return fresh[a].account < fresh[b].account
		}
		return fresh[a].eml < fresh[b].eml
	})
	sort.Slice(changed, func(a, b int) bool { return changed[a].doc.id < changed[b].doc.id })

	// 2. Verschwundene und Verschobene
	x.mu.Lock()
	x.stats.Phase = "vergleichen"
	x.mu.Unlock()
	x.melde(true)
	var missingOrder []*knownDoc
	missing := map[int64]bool{}
	for _, d := range known {
		if !seen[d.account+"\x00"+d.eml] {
			missingOrder = append(missingOrder, d)
			missing[d.id] = true
		}
	}

	w, err := newWriter(bg, db)
	if err != nil {
		return err
	}
	defer w.close()

	toParse := fresh
	if len(missing) > 0 && len(fresh) > 0 {
		byMsgid := map[string][]*knownDoc{}
		for _, d := range missingOrder {
			if d.msgid != nil {
				byMsgid[*d.msgid] = append(byMsgid[*d.msgid], d)
			}
		}
		if len(byMsgid) > 0 {
			ids := make([]*string, len(fresh))
			parallel(x.ctx, 16, len(fresh), func(i int) {
				ids[i], _ = MessageIDOfFile(fresh[i].abs)
			})
			if x.aborted() {
				return errAbbruch
			}
			type mv struct {
				d *knownDoc
				f *item
			}
			var moves []mv
			var rest []*item
			for i, f := range fresh {
				found := false
				if ids[i] != nil {
					cands := byMsgid[*ids[i]]
					for k, d := range cands {
						if d.size == f.size && missing[d.id] {
							byMsgid[*ids[i]] = append(cands[:k:k], cands[k+1:]...)
							delete(missing, d.id)
							moves = append(moves, mv{d, f})
							found = true
							break
						}
					}
				}
				if !found {
					rest = append(rest, f)
				}
			}
			for k := 0; k < len(moves); k += x.BatchSize {
				paket := moves[k:min(k+x.BatchSize, len(moves))]
				if err := tx(db, func() error {
					for _, m := range paket {
						if err := w.move(m.d.id, m.f); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					return err
				}
			}
			x.stats.Verschoben = len(moves)
			toParse = rest
		}
	}

	// 3. Neue und geaenderte Mails parsen und in Paketen schreiben
	x.mu.Lock()
	x.stats.Phase = "lesen"
	x.stats.ZuLesen = len(toParse) + len(changed)
	x.mu.Unlock()
	x.melde(true)
	arbeit := append(append([]*item{}, changed...), toParse...)
	// Lesen und Falten in x.Workers Goroutinen, hoechstens vorlauf Mails vor dem Schreiben; geschrieben wird in der
	// Reihenfolge von arbeit, in Paketen zu x.BatchSize
	recs := make([]*Record, len(arbeit))
	fertig := make([]chan struct{}, len(arbeit))
	for i := range fertig {
		fertig[i] = make(chan struct{})
	}
	vorlauf := make(chan struct{}, max(x.BatchSize, x.Workers*50))
	jobs := make(chan int)
	stop := make(chan struct{}) // Schreibfehler: nichts mehr lesen
	defer close(stop)
	go func() {
		defer close(jobs)
		for i := range arbeit {
			if x.aborted() {
				close(fertig[i]) // nicht mehr gelesen
				continue
			}
			select {
			case vorlauf <- struct{}{}:
			case <-stop:
				return
			}
			jobs <- i
		}
	}()
	for k := 0; k < x.Workers; k++ {
		go func() {
			for i := range jobs {
				if !x.aborted() {
					r, err := x.extract(arbeit[i])
					if err != nil {
						x.fehler(arbeit[i].abs, err)
					} else {
						r.fts = ftsTexts(r)
						recs[i] = r
					}
					x.mu.Lock()
					x.stats.Gelesen++
					x.mu.Unlock()
					x.melde(false)
				}
				close(fertig[i])
			}
		}()
	}
	for k := 0; k < len(arbeit); k += x.BatchSize {
		paket := arbeit[k:min(k+x.BatchSize, len(arbeit))]
		for i := range paket {
			<-fertig[k+i]
		}
		// auch nach Abbruch: fertig gelesene Mails sind vollstaendig und bleiben
		if err := tx(db, func() error {
			for i, it := range paket {
				r := recs[k+i]
				recs[k+i] = nil
				select {
				case <-vorlauf:
				default:
				}
				if r == nil {
					continue
				}
				var date int64
				switch d, ok := dateFromDir(filepath.Base(filepath.Dir(it.abs))); {
				case r.DateTs != nil:
					date = *r.DateTs
				case ok:
					date = d
				default:
					date = it.mtime
				}
				if it.doc != nil {
					if err := w.update(it.doc.id, it, r, date); err != nil {
						return err
					}
					x.stats.Aktualisiert++
				} else {
					if err := w.insert(it, r, date); err != nil {
						return err
					}
					x.stats.Neu++
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	x.unchecked = w.unchecked
	if x.aborted() {
		return errAbbruch
	}

	// 4. Entfernte Mails loeschen
	x.stats.Phase = "aufraeumen"
	x.melde(true)
	var weg []int64
	for _, d := range missingOrder {
		if missing[d.id] {
			weg = append(weg, d.id)
		}
	}
	for k := 0; k < len(weg); k += x.BatchSize {
		paket := weg[k:min(k+x.BatchSize, len(weg))]
		if err := tx(db, func() error {
			for _, id := range paket {
				if err := w.remove(id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	x.stats.Entfernt = len(weg)
	return x.saveMeta(db) // the mails are complete, even if the attachments that follow are cancelled
}

// saveMeta notes a complete update of the mails in the index
func (x *indexRun) saveMeta(db *dbConn) error {
	x.mu.Lock()
	x.stats.Ms = time.Since(x.t0).Milliseconds()
	s := x.stats.copyWith(20)
	x.mu.Unlock()
	s.Phase = "fertig"
	statsJSON, _ := json.Marshal(s)
	return tx(db, func() error {
		gen := 0.0
		if g := getMeta(db, "generation"); g != nil {
			gen, _ = strconv.ParseFloat(*g, 64)
		}
		for _, kv := range [][2]string{
			{"schema_version", strconv.Itoa(SchemaVersion)},
			{"last_update_at", isoNow()},
			{"last_duration_ms", strconv.FormatInt(s.Ms, 10)},
			{"last_errors", strconv.Itoa(s.Fehler)},
			{"last_stats", string(statsJSON)},
			{"generation", strconv.FormatFloat(gen+1, 'f', -1, 64)},
		} {
			if err := setMeta(db, kv[0], kv[1]); err != nil {
				return err
			}
		}
		return nil
	})
}

// finish: numbers of the whole run, tidy up the file
func (x *indexRun) finish(db *dbConn) error {
	bg := context.Background()
	if x.stats.FilesRead > 0 {
		if err := x.saveMeta(db); err != nil {
			return err
		}
	}
	if x.OnlyFiles == nil && x.stats.Neu+x.stats.Entfernt > 1000 || x.stats.FilesRead > 200 {
		db.ExecContext(bg, `INSERT INTO fts(fts) VALUES('optimize')`)
	}
	db.ExecContext(bg, `PRAGMA wal_checkpoint(TRUNCATE)`) // Leser aktiv: spaeter
	x.mu.Lock()
	x.stats.Phase = "fertig"
	x.mu.Unlock()
	x.melde(true)
	return nil
}

// pool: Aufgaben mit nachgeschobenen Aufgaben, hoechstens limit gleichzeitig (wie dynPool)
func pool(ctx context.Context, limit int, seed []walkTask, fn func(walkTask, func(walkTask))) {
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	queue := append([]walkTask{}, seed...)
	active := 0
	push := func(t walkTask) {
		mu.Lock()
		queue = append(queue, t)
		mu.Unlock()
		cond.Signal()
	}
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				for len(queue) == 0 && active > 0 && ctx.Err() == nil {
					cond.Wait()
				}
				if len(queue) == 0 || ctx.Err() != nil {
					mu.Unlock()
					cond.Broadcast()
					return
				}
				t := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				active++
				mu.Unlock()
				fn(t, push)
				mu.Lock()
				active--
				mu.Unlock()
				cond.Broadcast()
			}
		}()
	}
	wg.Wait()
}

// parallel: fn(i) fuer i < n mit hoechstens limit Goroutinen; nach Abbruch werden keine neuen gestartet
func parallel(ctx context.Context, limit, n int, fn func(int)) {
	var next int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for k := 0; k < min(limit, n); k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}

// extractFile: Datensatz einer .eml-Datei; j knows whose word about the sender counts
func extractFile(file string, j *Judge) (*Record, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	r, err := ExtractRecord(raw)
	if err == nil {
		_, missing := j.origin(raw, r.SenderAddr)
		r.unchecked = missing == openMail
		r.note = j.note(raw, r.SenderAddr)
		r.unsub, _ = unsubOf(raw, j, r.SenderAddr)
	}
	return r, err
}

var reMsgIDHeader = regexp.MustCompile(`(?im)^message-id:[ \t]*([^\r\n]*)`) // [^\r\n] wie . in JavaScript
var reUnfold = regexp.MustCompile(`\r?\n[ \t]+`)

// MessageIDOfFile: Message-ID aus dem Kopf einer Datei (liest hoechstens 64 KB), wie messageIdOfFile
func MessageIDOfFile(file string) (*string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	b := buf[:n]
	// Text als latin1: Bytes 1:1 als Zeichen
	if i := headEnd(b); i >= 0 {
		b = b[:i]
	}
	kopf := reUnfold.ReplaceAll(b, []byte(" "))
	m := reMsgIDHeader.FindSubmatch(kopf)
	if m == nil {
		return nil, nil
	}
	return NormalizeMessageID(latin1(m[1])), nil
}

// headEnd wie text.search(/\r?\n\r?\n/)
func headEnd(b []byte) int {
	for i := 0; i < len(b); i++ {
		if b[i] != '\n' && !(b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n') {
			continue
		}
		j := i
		if b[j] == '\r' {
			j++
		}
		j++ // nach \n
		if j < len(b) && b[j] == '\n' || j+1 < len(b) && b[j] == '\r' && b[j+1] == '\n' {
			return i
		}
	}
	return -1
}

func latin1(b []byte) string {
	ascii := true
	for _, c := range b {
		ascii = ascii && c < 0x80
	}
	if ascii {
		return string(b)
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return string(rs)
}

// isoNow wie new Date().toISOString()
func isoNow() string { return isoTime(time.Now()) }

func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
