// Package backup sichert Mails per IMAP in den Datenordner und sortiert das Backup nach den Regeln nach,
// portiert aus packages/backup (service.js, fetch-and-backup-email.js, ImapClient.js, backup-index.js, resort.js).
//
// Ablage wie in Node: <Datenordner>/<konto>/<IMAP-Ordnerpfad>/<Mailordner>/ mit <name>.eml, <name>.md, assets/
// und bei Anhaengen attachments/ (texts.go; frueher <name>.zip). Dazu je Konto <konto>_state.json (Zustand), <konto>_index.jsonl (Duplikat-Index)
// und die Dateien des Nachsortierens (<konto>_sortmap.jsonl, _sortlog.jsonl, _sortundone.jsonl).
package backup

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
)

// Index der gesicherten Mails pro Konto: <dataDir>/<konto>_index.jsonl (nur angehaengt, eine Zeile {id, path, at}
// pro Mail). Schluessel = normalisierte Message-ID; ohne Message-ID ein Ersatzschluessel "nomsgid:<sha1>".
// path ist der Mail-Ordner relativ zum Kontoordner (mit "/"). Spaetere Zeilen ueberschreiben fruehere.

// HeadBytes: so viel vom Anfang einer Mail reicht fuer den Schluessel (HEAD_BYTES).
const HeadBytes = 64 * 1024

const fallbackBytes = 2048

var isWindows = runtime.GOOS == "windows"

// foldsCase: „alpha“ and „Alpha“ are one folder. So it is on Windows and on the drives of a Mac, unless somebody formatted one otherwise.
// Taken for two there, a mail would be moved within its own folder and get another number each time.
var foldsCase = isWindows || runtime.GOOS == "darwin"

func sha1Hex(b []byte) string {
	s := sha1.Sum(b)
	return hex.EncodeToString(s[:])
}

// latin1 wie buf.toString('latin1'): jedes Byte ein Zeichen.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// NormalizeMessageID: trim, ohne <>, kleingeschrieben. Leer: "".
func NormalizeMessageID(raw string) string {
	s := jsonx.TrimSpace(raw)
	if i := strings.IndexByte(s, '<'); i >= 0 && strings.IndexByte(s[i+1:], '>') >= 0 {
		s = s[i+1:]
		s = s[:strings.IndexByte(s, '>')]
	} else if f := strings.FieldsFunc(s, jsonx.IsSpace); len(f) > 0 {
		s = f[0]
	} else {
		s = ""
	}
	return strings.ToLower(jsonx.TrimSpace(s))
}

// headEnd wie text.search(/\r?\n\r?\n/) auf Zeichen (bei latin1 gleich Bytes)
func headEnd(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != '\n' {
			continue
		}
		start := i
		if i > 0 && s[i-1] == '\r' {
			start = i - 1
		}
		j := i + 1
		if j < len(s) && s[j] == '\r' {
			j++
		}
		if j < len(s) && s[j] == '\n' {
			return start
		}
	}
	return -1
}

// ParseHeaders liest Kopfzeilen aus dem Anfang einer Mail (latin1, entfaltet, Namen klein, erster Wert gewinnt).
func ParseHeaders(buf []byte) map[string]string {
	// Bytes als latin1, die Positionen der Zeilenenden sind in Bytes und Zeichen dieselben
	raw := string(buf)
	if e := headEnd(raw); e >= 0 {
		raw = raw[:e]
	}
	kopf := latin1([]byte(raw))
	kopf = reUnfold.ReplaceAllString(kopf, " ")
	h := map[string]string{}
	for _, zeile := range reCRLF.Split(kopf, -1) {
		i := strings.IndexByte(zeile, ':')
		if i <= 0 {
			continue
		}
		name := strings.ToLower(jsonx.TrimSpace(zeile[:i]))
		if _, ok := h[name]; !ok {
			h[name] = jsonx.TrimSpace(zeile[i+1:])
		}
	}
	return h
}

// KeyFromHead: Schluessel aus dem Anfang des Quelltexts (hoechstens HeadBytes) und der Gesamtgroesse.
func KeyFromHead(head []byte, size int64) string {
	head = head[:min(len(head), HeadBytes)]
	h := ParseHeaders(head)
	if id := NormalizeMessageID(h["message-id"]); id != "" {
		return id
	}
	sum := sha1.New()
	fmt.Fprintf(sum, "%s|%s|%s|%d|", h["date"], h["from"], h["subject"], size)
	sum.Write(head[:min(len(head), fallbackBytes)])
	return "nomsgid:" + hex.EncodeToString(sum.Sum(nil))
}

// KeyForMail: Schluessel einer abgerufenen Mail (Quelltext und die von mailparse gelesene Message-ID).
func KeyForMail(source []byte, messageID string) string {
	k := KeyFromHead(source, int64(len(source)))
	if !strings.HasPrefix(k, "nomsgid:") {
		return k
	}
	if id := NormalizeMessageID(messageID); id != "" {
		return id
	}
	return k
}

// ShortTag: kurzes Kennzeichen fuer Ordnernamen.
func ShortTag(key string) string { return sha1Hex([]byte(key))[:8] }

// readHead liest den Anfang einer Datei (hoechstens bytes) und die Groesse.
func readHead(file string, bytes int) ([]byte, int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	buf := make([]byte, bytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, 0, err
	}
	if n < bytes {
		return buf[:n], int64(n), nil
	}
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	return buf, st.Size(), nil
}

// KeyForEmlFile: Schluessel einer .eml (liest nur den Anfang).
func KeyForEmlFile(file string) (string, error) {
	head, size, err := readHead(file, HeadBytes)
	if err != nil {
		return "", err
	}
	return KeyFromHead(head, size), nil
}

// firstEml: erste .eml eines Ordners ("" ohne).
func firstEml(folder string) string {
	f, err := os.Open(folder)
	if err != nil {
		return ""
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	for _, n := range names {
		if strings.HasSuffix(strings.ToLower(n), ".eml") {
			return filepath.Join(folder, n)
		}
	}
	return ""
}

// FolderHoldsKey: Liegt in diesem Ordner eine .eml mit diesem Schluessel?
func FolderHoldsKey(folder, key string) bool {
	eml := firstEml(folder)
	if eml == "" {
		return false
	}
	k, err := KeyForEmlFile(eml)
	return err == nil && k == key
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// walkEml liefert die .eml-Dateien unter root, Verzeichnis fuer Verzeichnis. In einem Mail-Ordner (mit .eml) liegt
// darunter nur noch assets/, dort wird nicht weitergesucht. noEml (may be nil) is called for every folder with an .md but no .eml.
func walkEml(ctx context.Context, root string, out chan<- string, noEml func(dir string)) error {
	defer close(out)
	stack := []string{root}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		var sub []string
		mailOrdner, md := false, false
		for _, e := range entries {
			md = md || strings.HasSuffix(strings.ToLower(e.Name()), ".md")
			if e.IsDir() {
				sub = append(sub, filepath.Join(dir, e.Name()))
			} else if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), ".eml") {
				mailOrdner = true
				select {
				case out <- filepath.Join(dir, e.Name()):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		if !mailOrdner {
			if md && noEml != nil {
				noEml(dir)
			}
			for i := len(sub) - 1; i >= 0; i-- {
				if !search.AttachmentsOfLostMail(entries, filepath.Base(sub[i])) {
					stack = append(stack, sub[i])
				}
			}
		}
	}
	return nil
}

// Entry ist ein Eintrag im Index.
type Entry struct {
	Path string
	At   *string
}

// Index ist der Duplikat-Index eines Kontos.
type Index struct {
	File    string
	RootDir string

	mu           sync.Mutex
	m            map[string]Entry
	needsNewline bool
	cold         map[string]MailState // mails that are only in the second copy, by pfadSchluessel(path) (AdoptCold)
	versions     map[string][]string  // the mail folders among drafts and in the trash, by ShortTag of their key (versionAt; nil: not read yet)
	moves        *Sortmap             // what was moved in the backup before this run saved its first mail (thrownAway)
	movesRead    bool
	rebuilt      bool // read from the .eml just now, so mails may be missing that a run saved

	// ReadCold reads the .eml of a mail that is only in the second copy (Upkeep.coldReader; nil: only its checksum is known)
	ReadCold func(eml string) ([]byte, error)
}

// NewIndex fuer die Datei file und den Kontoordner rootDir (beide absolut gemacht).
func NewIndex(file, rootDir string) *Index {
	f, _ := filepath.Abs(file)
	r, _ := filepath.Abs(rootDir)
	return &Index{File: f, RootDir: r, m: map[string]Entry{}}
}

// Size: Zahl der bekannten Mails.
func (x *Index) Size() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.m)
}

// Keys: alle Schluessel.
func (x *Index) Keys() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]string, 0, len(x.m))
	for k := range x.m {
		out = append(out, k)
	}
	return out
}

// Load laedt den Index. false, wenn die Datei fehlt. Kaputte Zeilen (z. B. nach Absturz) werden ignoriert.
func (x *Index) Load() (bool, error) {
	b, err := os.ReadFile(x.File)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	m := map[string]Entry{}
	for _, zeile := range strings.Split(string(b), "\n") {
		if jsonx.TrimSpace(zeile) == "" {
			continue
		}
		v, err := jsonx.Parse([]byte(zeile))
		if err != nil {
			continue // unvollstaendige Zeile
		}
		o, ok := v.(*jsonx.Object)
		if !ok {
			continue
		}
		id, ok1 := o.Get("id")
		p, ok2 := o.Get("path")
		ids, isS1 := id.(string)
		ps, isS2 := p.(string)
		if !ok1 || !ok2 || !isS1 || !isS2 {
			continue
		}
		e := Entry{Path: ps}
		if at, ok := o.Get("at"); ok && at != nil {
			s := jsonx.String(at)
			e.At = &s
		}
		m[ids] = e
	}
	x.mu.Lock()
	x.m = m
	x.needsNewline = len(b) > 0 && b[len(b)-1] != '\n'
	x.mu.Unlock()
	return true, nil
}

// Get liefert den Eintrag eines Schluessels.
func (x *Index) Get(key string) (Entry, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	e, ok := x.m[key]
	return e, ok
}

// Abs: absoluter Ordnerpfad eines Eintrags.
func (x *Index) Abs(e Entry) string {
	return filepath.Join(append([]string{x.RootDir}, strings.Split(e.Path, "/")...)...)
}

// Rel: Ordner relativ zum Kontoordner, mit "/".
func (x *Index) Rel(folder string) string {
	abs, _ := filepath.Abs(folder)
	r, err := filepath.Rel(x.RootDir, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(r)
}

// IsPresent: Ein Eintrag gilt nur als gesichert, wenn sein Ordner noch existiert und eine .eml enthaelt.
// A mail that is only in the second copy counts as well (AdoptCold), also while the copy is out of reach.
func (x *Index) IsPresent(e Entry) bool {
	_, cold := x.Cold(e)
	return cold || firstEml(x.Abs(e)) != ""
}

// Cold: the entry is a mail that is only in the second copy.
func (x *Index) Cold(e Entry) (MailState, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	m, ok := x.cold[pfadSchluessel(e.Path)]
	return m, ok
}

// AdoptCold: these mails are only in the second copy (loadCold). An index built anew from the .eml in the backup folder
// does not know them; they get their entry back, also where the backup folder only has the draft of the mail.
func (x *Index) AdoptCold(cold map[string]MailState) error {
	x.mu.Lock()
	x.cold = cold
	var lines []byte
	at := isoNow()
	for _, m := range cold {
		if e, ok := x.m[m.ID]; m.ID == "" || ok && standing(e.Path) >= standing(m.Path) {
			continue
		}
		x.m[m.ID] = Entry{Path: m.Path, At: &at}
		lines = append(append(lines, indexLine(m.ID, m.Path, at)...), '\n')
	}
	if len(lines) > 0 && x.needsNewline {
		lines = append([]byte("\n"), lines...)
	}
	x.mu.Unlock()
	if len(lines) == 0 {
		return nil
	}
	f, err := os.OpenFile(x.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(lines)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	x.mu.Lock()
	x.needsNewline = false
	x.mu.Unlock()
	return err
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func indexLine(key, path, at string) []byte {
	b, _ := jsonx.Marshal(jsonx.NewObject().Set("id", key).Set("path", path).Set("at", at), "")
	return b
}

// Add haengt einen Eintrag an (nacheinander, auch aus mehreren Goroutinen).
func (x *Index) Add(key, folder string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	e := Entry{Path: x.Rel(folder)}
	at := isoNow()
	e.At = &at
	if err := os.MkdirAll(filepath.Dir(x.File), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(x.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	var line []byte
	if x.needsNewline {
		line = append(line, '\n')
	}
	line = append(append(line, indexLine(key, e.Path, at)...), '\n')
	_, err = f.Write(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	x.needsNewline = false
	x.m[key] = e
	return nil
}

// flush: the lines of this run are on the drive, whatever happens to the power now.
func (x *Index) flush() error {
	f, err := os.OpenFile(x.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func samePath(a, b string) bool {
	if foldsCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Moved: Ein Mail-Ordner wurde verschoben (Nachsortieren, Rueckgaengig): neue Zeile mit gleichem id und neuem
// Pfad. Zeigt der Eintrag auf einen ANDEREN Ordner (zweite Kopie derselben Mail), bleibt er unveraendert.
// true, wenn eine Zeile geschrieben wurde.
func (x *Index) Moved(key, fromFolder, toFolder string) (bool, error) {
	if e, ok := x.Get(key); ok && !samePath(e.Path, x.Rel(fromFolder)) {
		return false, nil
	}
	if err := x.Add(key, toFolder); err != nil {
		return false, err
	}
	return true, nil
}

// RebuildResult: was der Aufbau gelesen hat.
type RebuildResult struct {
	Files, Entries, Errors int
}

// Logf nimmt Protokollzeilen entgegen (nil: keine).
type Logf func(string)

func (l Logf) log(s string) {
	if l != nil {
		l(s)
	}
}

// ErrAborted: Indexaufbau abgebrochen.
var ErrAborted = lang.Error("Indexaufbau abgebrochen")

// Rebuild baut den Index aus den vorhandenen .eml unter RootDir neu auf. Schreibt erst in <file>.tmp und benennt
// dann um, ein Abbruch laesst also den bisherigen Index (oder keinen) zurueck.
func (x *Index) Rebuild(ctx context.Context, log Logf, progressEvery int) (RebuildResult, error) {
	if progressEvery <= 0 {
		progressEvery = 500
	}
	log.log(lang.T("Index wird aufgebaut: vorhandene Sicherungen werden gelesen …"))
	m, order, res, err := x.readMails(ctx, log, progressEvery)
	if err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Dir(x.File), 0o755); err != nil {
		return res, err
	}
	tmp := x.File + ".tmp"
	at := isoNow()
	err = func() error {
		f, err := os.Create(tmp)
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		for _, k := range order {
			w.Write(indexLine(k, m[k].Path, at))
			w.WriteByte('\n')
		}
		if err := w.Flush(); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(tmp, x.File)
	}()
	if err != nil {
		os.Remove(tmp)
		return res, err
	}
	for k, e := range m {
		e.At = &at
		m[k] = e
	}
	x.mu.Lock()
	x.m = m
	x.needsNewline = false
	x.mu.Unlock()
	res.Entries = len(m)
	msg := lang.T("Index aufgebaut: %d Dateien gelesen, %d verschiedene Mails", res.Files, res.Entries)
	if res.Errors > 0 {
		msg += lang.T(", %d unlesbar", res.Errors)
	}
	log.log(msg + ".")
	return res, nil
}

// readMails reads the keys of all .eml under RootDir. order: of the keys, as they were found.
func (x *Index) readMails(ctx context.Context, log Logf, progressEvery int) (m map[string]Entry, order []string, res RebuildResult, err error) {
	files := make(chan string, 64)
	walkErr := make(chan error, 1)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { walkErr <- walkEml(wctx, x.RootDir, files, nil) }()

	type treffer struct{ file, key string }
	results := make(chan treffer, 64)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range files {
				k, err := KeyForEmlFile(f)
				if err != nil {
					k = ""
				}
				results <- treffer{f, k}
			}
		}()
	}
	go func() { wg.Wait(); close(results) }()

	m = map[string]Entry{}
	for t := range results {
		if t.key == "" {
			res.Errors++
		} else if e, ok := m[t.key]; !ok {
			m[t.key] = Entry{Path: x.Rel(filepath.Dir(t.file))}
			order = append(order, t.key)
		} else if p := x.Rel(filepath.Dir(t.file)); standing(p) > standing(e.Path) { // the mail itself, not its draft
			m[t.key] = Entry{Path: p}
		}
		res.Files++
		if res.Files%progressEvery == 0 {
			log.log(lang.T("Index wird aufgebaut: %d Dateien …", res.Files))
		}
	}
	if err := <-walkErr; err != nil && ctx.Err() == nil {
		return m, order, res, err
	}
	if ctx.Err() != nil {
		return m, order, res, ErrAborted
	}
	return m, order, res, nil
}

// OpenIndex: laden, beim ersten Mal (Datei fehlt) oder mit rebuild aus den vorhandenen .eml aufbauen.
func OpenIndex(ctx context.Context, file, rootDir string, log Logf, rebuild bool) (*Index, error) {
	x := NewIndex(file, rootDir)
	vorhanden := false
	if !rebuild {
		var err error
		if vorhanden, err = x.Load(); err != nil {
			return nil, err
		}
	}
	if !vorhanden {
		if _, err := x.Rebuild(ctx, log, 0); err != nil {
			return nil, err
		}
		x.rebuilt = true
	} else {
		log.log(lang.T("Index geladen: %d gesicherte Mails bekannt.", x.Size()))
	}
	return x, nil
}

// IndexFileFor: <dataDir>/<konto>_index.jsonl
func IndexFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_index.jsonl") }
