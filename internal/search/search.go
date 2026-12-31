package search

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/sendercheck"
)

// Suchdienst wie createSearch in packages/search/src/index.js: Abfragen lesend auf einer eigenen Verbindung, das
// Indexieren als abbrechbarer Job in einer Goroutine (in Node ein Kindprozess).

const (
	limitMax  = 200
	offsetMax = 10_000
	fuzzyPool = 2000
	// Broad: ab so vielen Treffern wird nach Datum statt nach Relevanz sortiert (bm25 ueber sehr viele Treffer kostet Zeit)
	Broad = 5000
	day   = 86_400_000
)

// Error ist ein Fehler mit HTTP-Status (SuchFehler)
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func fehler(status int, msg string) *Error { return &Error{status, msg} }

// --- Parameter

// Params: Suchparameter wie aus der Anfrage. Ja/Nein-Werte als Text ("" = nicht angegeben, wahr sind 1, true, ja).
type Params struct {
	Q             string
	Accounts      []string // Konten (die HTTP-Seite zerlegt eine Komma-Liste)
	Folders       []string // "konto:Ordner/Pfad" oder "*:<schluessel>"
	ExcludeSpam   string
	ExcludeTrash  string
	Fuzzy         string
	HasAttachment string
	DateFrom      string
	DateTo        string
	Limit         string
	Offset        string

	AnyOf []string // instead of Q, several searches at once: a mail has to fit one of them. Not together with Fuzzy

	scoped bool // for an agent (scope.go): spam it may not see has no influence on the result either
}

// FolderFilter: Konto und Ordner (mit Unterordnern) oder, bei Account "*", ein zusammengefuehrter Schluessel
type FolderFilter struct {
	Account string `json:"account"`
	Folder  string `json:"folder,omitempty"`
	Key     string `json:"key,omitempty"`
}

// Norm: gepruefte Parameter (normParams)
type Norm struct {
	Q             string         `json:"q"`
	Accounts      []string       `json:"accounts"`
	Folders       []FolderFilter `json:"folders"`
	ExcludeSpam   bool           `json:"excludeSpam"`
	ExcludeTrash  bool           `json:"excludeTrash"`
	Fuzzy         bool           `json:"fuzzy"`
	HasAttachment bool           `json:"hasAttachment"`
	From          *int64         `json:"from"`
	To            *int64         `json:"to"`
	Limit         int            `json:"limit"`
	Offset        int            `json:"offset"`
}

var reYMD = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)

// tagMs: Mitternacht Ortszeit (new Date(j, m - 1, t), Ueberlauf wie in JavaScript)
func tagMs(s string) *int64 {
	m := reYMD.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	d, _ := strconv.Atoi(m[3])
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.Local).UnixMilli()
	return &t
}

func janein(v string, std bool) bool {
	if v == "" {
		return std
	}
	return v == "1" || v == "true" || v == "ja"
}

// jsParseInt wie Number.parseInt(v, 10) || std
func jsParseInt(v string, std int) int {
	s := jsTrim(v)
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	n, digits := 0, 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		if n < 1e15 {
			n = n*10 + int(c-'0')
		}
		digits++
	}
	if digits == 0 || n == 0 {
		return std
	}
	if neg {
		n = -n
	}
	return n
}

func listItems(v []string) []string {
	out := []string{}
	for _, x := range v {
		if x = jsTrim(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// NormParams wie normParams: Suchparameter pruefen und vereinheitlichen
func NormParams(p Params) Norm {
	var folders []FolderFilter
	for _, f := range listItems(p.Folders) {
		i := strings.Index(f, ":")
		if i <= 0 {
			continue
		}
		account, folder := f[:i], f[i+1:]
		if folder == "" || jsLen(folder) >= 1024 {
			continue
		}
		// '*:<schluessel>' = zusammengefuehrter Ordner ueber alle Konten (Schluessel aus FolderKey, siehe facets.merged)
		if account == "*" {
			folders = append(folders, FolderFilter{Account: "*", Key: FolderKey(folder)})
		} else if KontoRE.MatchString(account) {
			folders = append(folders, FolderFilter{Account: account, Folder: folder})
		}
	}
	accounts := []string{}
	for _, a := range listItems(p.Accounts) {
		if KontoRE.MatchString(a) {
			accounts = append(accounts, a)
		}
	}
	if len(accounts) > 50 {
		accounts = accounts[:50]
	}
	if len(folders) > 50 {
		folders = folders[:50]
	}
	if folders == nil {
		folders = []FolderFilter{}
	}
	n := Norm{
		Q:             cutUTF16(p.Q, QMax),
		Accounts:      accounts,
		Folders:       folders,
		ExcludeSpam:   janein(p.ExcludeSpam, true),
		ExcludeTrash:  janein(p.ExcludeTrash, false),
		Fuzzy:         janein(p.Fuzzy, false),
		HasAttachment: janein(p.HasAttachment, false),
		From:          tagMs(p.DateFrom),
		Limit:         min(limitMax, max(1, jsParseInt(p.Limit, 50))),
		Offset:        min(offsetMax, max(0, jsParseInt(p.Offset, 0))),
	}
	if to := tagMs(p.DateTo); to != nil {
		t := *to + day
		n.To = &t
	}
	return n
}

// filterSQL: WHERE-Teil auf der schmalen Tabelle dm (Alias m). fids: erlaubte Ordner-Nummern (nil = alle).
// Alle eingesetzten Zahlen stammen aus der Datenbank bzw. sind Konstanten; Nutzerwerte gehen nur als Parameter.
func filterSQL(p Norm, excludeSpam bool, fids []int64, scoped bool) (string, []any) {
	var w []string
	var a []any
	mask := 0
	if excludeSpam {
		mask |= FlagSpam
	}
	if p.ExcludeTrash {
		mask |= FlagTrash
	}
	if mask != 0 {
		w = append(w, fmt.Sprintf("(m.flags & %d) = 0", mask))
	}
	if p.HasAttachment {
		w = append(w, fmt.Sprintf("(m.flags & %d) != 0", FlagAtt))
	}
	if p.From != nil {
		w = append(w, "m.date_ts >= ?")
		a = append(a, *p.From)
	}
	if p.To != nil {
		w = append(w, "m.date_ts < ?")
		a = append(a, *p.To)
	}
	if scoped {
		if len(fids) > 0 {
			s := make([]string, len(fids))
			for i, f := range fids {
				s[i] = strconv.FormatInt(f, 10)
			}
			w = append(w, "m.fid IN ("+strings.Join(s, ",")+")")
		} else {
			w = append(w, "0")
		}
	}
	if len(w) == 0 {
		return "1", a
	}
	return strings.Join(w, " AND "), a
}

func inScope(p Norm, account, folder string) bool {
	if len(p.Accounts) > 0 && !slices.Contains(p.Accounts, account) {
		return false
	}
	if len(p.Folders) == 0 {
		return true
	}
	for _, f := range p.Folders {
		if f.Account == "*" {
			k := FolderKey(folder)
			if k == f.Key || strings.HasPrefix(k, f.Key+"/") {
				return true
			}
		} else if f.Account == account && (folder == f.Folder || strings.HasPrefix(folder, f.Folder+"/")) {
			return true
		}
	}
	return false
}

func baseFilter(p Norm) func(*DocRow) bool {
	return func(r *DocRow) bool {
		var d int64
		if r.DateTs != nil {
			d = *r.DateTs
		}
		return (!p.ExcludeSpam || r.Spam == 0) && (!p.ExcludeTrash || r.Trash == 0) && (p.From == nil || d >= *p.From) &&
			(p.To == nil || d < *p.To) && (!p.HasAttachment || r.HasAtt != 0)
	}
}

// AccountFacet: Treffer je Konto
type AccountFacet struct {
	Account string `json:"account"`
	N       int    `json:"n"`
}

// Facets wie facets in der Antwort
type Facets struct {
	Accounts []AccountFacet `json:"accounts"`
	Folders  []Group        `json:"folders"`
	Merged   []Merged       `json:"merged"`
}

func emptyFacets() *Facets {
	return &Facets{Accounts: []AccountFacet{}, Folders: []Group{}, Merged: []Merged{}}
}

func facetsFrom(groups []Group, p Norm) (int, *Facets) {
	accN := map[string]int{}
	var accOrder []string
	folders := []Group{}
	total := 0
	for _, g := range groups {
		if _, ok := accN[g.Account]; !ok {
			accOrder = append(accOrder, g.Account)
		}
		accN[g.Account] += g.N
		if len(p.Accounts) == 0 || slices.Contains(p.Accounts, g.Account) {
			folders = append(folders, g)
		}
		if inScope(p, g.Account, g.Folder) {
			total += g.N
		}
	}
	accounts := []AccountFacet{}
	for _, a := range accOrder {
		accounts = append(accounts, AccountFacet{a, accN[a]})
	}
	sort.SliceStable(accounts, func(a, b int) bool { return localeCompare(accounts[a].Account, accounts[b].Account) < 0 })
	sort.SliceStable(folders, func(a, b int) bool {
		if c := localeCompare(folders[a].Account, folders[b].Account); c != 0 {
			return c < 0
		}
		return localeCompare(folders[a].Folder, folders[b].Folder) < 0
	})
	// ein Eintrag je zusammengefuehrtem Ordnerpfad (gleiche bzw. gleichbedeutende Ordner aller Konten)
	return total, &Facets{Accounts: accounts, Folders: folders, Merged: MergeFolders(folders)}
}

// --- Dienst

// Options fuer New
type Options struct {
	DataDir   func() (string, error) // Datenordner (kann sich aendern)
	IndexFile func() string          // optional, Standard IndexFileFor(DataDir)
	Getenv    func(string) string    // Standard os.Getenv
	Platform  string                 // Standard runtime.GOOS
	// Spawn startet ein Programm mit fertiger Befehlszeile ("Im Explorer zeigen"; auf dem Mac nur der Pfad); Standard: startDetached
	Spawn   func(exe, cmdline string) error
	Workers int // Parser-Goroutinen des Indexers (0 = automatisch)
	// Hosts: IMAP server per account (IndexOptions.Hosts); nil = no confirmation note counts
	Hosts func() (map[string]string, error)
	// SenderChecks: the results of the own check of senders, for mails without a note that counts; nil = there is no own check
	SenderChecks *sendercheck.Store
	// KeyLookup asks the DNS for that check; nil = the DNS of this computer
	KeyLookup sendercheck.Lookup
	// SenderNotes: where providers that authnote.go does not know put their notes; nil = nothing is learned
	SenderNotes *PlaceStore
	// NewFileReader reads attachments (filetext.New); nil = they are not read. The main of the program then has to
	// call filetext.ChildMain.
	NewFileReader func() FileReader
	// Cold: mails that are only in the second copy of the backup (nil: there are none)
	Cold Cold
}

type folderRow struct {
	fid             int64
	account, folder string
}

// Service ist der Suchdienst (createSearch)
type Service struct {
	o  Options
	mu sync.Mutex

	db          *dbConn
	dbFile      string
	dataVersion int64
	facetCache  map[string][]Group
	targets     *Targets
	folderList  []folderRow
	contactsC   map[string]*Contacts
	koerperC    map[string][]ExtraHits
	mailCache   map[int64]mailEntry
	mailOrder   []int64

	job    *jobState
	cancel context.CancelFunc
	done   chan struct{}

	old oldCheck
}

type mailEntry struct {
	key  string
	mail *mailparse.Mail
}

// New legt den Suchdienst an.
func New(o Options) *Service {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Platform == "" {
		o.Platform = runtime.GOOS
	}
	if o.Spawn == nil {
		o.Spawn = startDetached
	}
	s := &Service{o: o}
	s.invalidate()
	return s
}

func (s *Service) dataDir() (string, error) {
	d, err := s.o.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(d)
}

func (s *Service) file() (string, error) {
	if s.o.IndexFile != nil {
		if f := s.o.IndexFile(); f != "" {
			return f, nil
		}
	}
	d, err := s.dataDir()
	if err != nil {
		return "", err
	}
	return IndexFileFor(d, s.o.Getenv), nil
}

func (s *Service) invalidate() {
	s.facetCache = map[string][]Group{}
	s.targets = nil
	s.folderList = nil
	s.contactsC = map[string]*Contacts{}
	s.koerperC = map[string][]ExtraHits{}
	s.mailCache = map[int64]mailEntry{}
	s.mailOrder = nil
}

func (s *Service) closeDB() {
	s.db.Close()
	s.db = nil
	s.dbFile = ""
	s.invalidate()
}

// conn: lesende Verbindung (oder nil). Erkennt Aenderungen durch den Indexer (data_version).
func (s *Service) conn() (*dbConn, error) {
	file, err := s.file()
	if err != nil {
		return nil, err
	}
	if s.db != nil && s.dbFile != file {
		s.closeDB()
	}
	if s.db == nil {
		db, err := openRead(file)
		if err != nil || db == nil {
			return nil, err
		}
		s.db, s.dbFile, s.dataVersion = db, file, -1
	}
	var v int64
	if err := s.db.QueryRowContext(context.Background(), `PRAGMA data_version`).Scan(&v); err != nil {
		return nil, err
	}
	if v != s.dataVersion {
		s.dataVersion = v
		s.invalidate()
	}
	return s.db, nil
}

func (s *Service) bereit() *dbConn {
	d, err := s.conn()
	if err != nil || d == nil || !schemaOk(d) {
		return nil
	}
	var x int
	if err := d.QueryRowContext(context.Background(), `SELECT 1 FROM docs LIMIT 1`).Scan(&x); err != nil && err != sql.ErrNoRows {
		return nil
	}
	return d
}

// Indexed: the index holds mails of the account.
func (s *Service) Indexed(account string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return false
	}
	list, err := s.ordner(d)
	return err == nil && slices.ContainsFunc(list, func(f folderRow) bool { return f.account == account })
}

// --- Status

// Veraltet: Hinweis, dass der Index nach der letzten Aktualisierung veraltet ist
type Veraltet struct {
	Gruende    []string `json:"gruende"`
	NeueKonten []string `json:"neueKonten"`
}

// AccountStatus: Mails je Konto im Index
type AccountStatus struct {
	Account string `json:"account"`
	N       int    `json:"n"`
	Spam    int    `json:"spam"`
	Trash   int    `json:"trash"`
}

// Status wie die Rueckgabe von status()
type Status struct {
	IndexFile      string          `json:"indexFile"`
	DataDir        string          `json:"dataDir"`
	Exists         bool            `json:"exists"`
	SchemaOk       bool            `json:"schemaOk"`
	Ready          bool            `json:"ready"`
	Total          int             `json:"total"`
	Accounts       []AccountStatus `json:"accounts"`
	LastUpdateAt   *string         `json:"lastUpdateAt"`
	LastDurationMs *float64        `json:"lastDurationMs"`
	LastErrors     *float64        `json:"lastErrors"`
	LastStats      json.RawMessage `json:"lastStats"`
	SizeBytes      *int64          `json:"sizeBytes"`
	Veraltet       *Veraltet       `json:"veraltet"`
	Job            *JobInfo        `json:"job"`
	Complete       *bool           `json:"complete,omitempty"`
	Files          *FileStatus     `json:"files,omitempty"`
	Old            OldStatus       `json:"old"`
}

func jsDateParse(s string) (int64, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

func (s *Service) veraltet(lastUpdateAt string, indexAccounts map[string]bool) *Veraltet {
	dir, err := s.dataDir()
	if err != nil {
		return nil
	}
	grenze, ok := jsDateParse(lastUpdateAt)
	grund := []string{}
	add := func(g string) {
		if !slices.Contains(grund, g) {
			grund = append(grund, g)
		}
	}
	neue := []string{}
	konten, _ := AccountDirs(dir)
	for _, k := range konten {
		if !indexAccounts[k] {
			neue = append(neue, k)
		}
		if b, err := os.ReadFile(filepath.Join(dir, k+"_state.json")); err == nil {
			var st map[string]any
			if json.Unmarshal(b, &st) == nil && st != nil {
				fin, _ := st["lastRunFinishedAt"].(string)
				t, tok := jsDateParse(fin)
				saved := 1.0
				if v, has := st["saved"]; has && v != nil {
					saved = jsonx.ToNumber(v)
				}
				if ok && tok && t > grenze && saved > 0 {
					add("backup")
				}
			}
		}
		if fi, err := os.Stat(filepath.Join(dir, k+"_sortlog.jsonl")); err == nil && ok && float64(fi.ModTime().UnixNano())/1e6 > float64(grenze) {
			add("nachsortiert")
		}
	}
	if len(neue) > 0 {
		add("konten")
	}
	if len(grund) == 0 {
		return nil
	}
	return &Veraltet{grund, neue}
}

// Outdated: there is an index, but one of another version, which the search does not use (SchemaVersion)
func (s *Service) Outdated() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.conn()
	return err == nil && d != nil && !schemaOk(d)
}

// Status wie status()
func (s *Service) Status() (*Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := s.file()
	if err != nil {
		return nil, err
	}
	dir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	out := &Status{IndexFile: file, DataDir: dir, Accounts: []AccountStatus{}, LastStats: json.RawMessage("null"), Job: s.jobInfo(), Old: s.old.OldStatus}
	fi, err := os.Stat(file)
	if err != nil {
		return out, nil
	}
	size := fi.Size()
	out.SizeBytes, out.Exists = &size, true
	d, err := s.conn()
	if err != nil || d == nil {
		return out, nil
	}
	out.SchemaOk = schemaOk(d)
	if !out.SchemaOk {
		return out, nil
	}
	rows, err := d.QueryContext(context.Background(), `SELECT account, count(*) AS n, sum(spam) AS spam, sum(trash) AS trash FROM docs GROUP BY account ORDER BY account`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a AccountStatus
		var sp, tr sql.NullInt64
		if err := rows.Scan(&a.Account, &a.N, &sp, &tr); err != nil {
			rows.Close()
			return nil, err
		}
		a.Spam, a.Trash = int(sp.Int64), int(tr.Int64)
		out.Accounts = append(out.Accounts, a)
		out.Total += a.N
	}
	rows.Close()
	if out.Files, err = fileStatus(d); err != nil {
		return nil, err
	}
	out.LastUpdateAt = getMeta(d, "last_update_at")
	num := func(key string) float64 {
		v := getMeta(d, key)
		if v == nil {
			return 0
		}
		return jsonx.ToNumber(*v)
	}
	if v := num("last_duration_ms"); v != 0 && !math.IsNaN(v) {
		out.LastDurationMs = &v
	}
	if v := num("last_errors"); !math.IsNaN(v) {
		out.LastErrors = &v
	}
	if v := getMeta(d, "last_stats"); v != nil {
		var st map[string]json.RawMessage
		if json.Unmarshal([]byte(*v), &st) == nil && st != nil {
			delete(st, "fehlerBeispiele")
			out.LastStats, _ = json.Marshal(st)
		}
	}
	complete := out.LastUpdateAt != nil && *out.LastUpdateAt != ""
	out.Ready = complete || out.Total > 0
	out.Complete = &complete
	if complete {
		in := map[string]bool{}
		for _, a := range out.Accounts {
			in[a.Account] = true
		}
		out.Veraltet = s.veraltet(*out.LastUpdateAt, in)
	}
	return out, nil
}

// --- Suche

func (s *Service) ordner(d *dbConn) ([]folderRow, error) {
	if s.folderList == nil {
		rows, err := d.QueryContext(context.Background(), `SELECT fid, account, folder FROM folders`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		s.folderList = []folderRow{}
		for rows.Next() {
			var f folderRow
			if err := rows.Scan(&f.fid, &f.account, &f.folder); err != nil {
				return nil, err
			}
			s.folderList = append(s.folderList, f)
		}
	}
	return s.folderList, nil
}

func (s *Service) scopeFids(d *dbConn, p Norm) ([]int64, bool, error) {
	if len(p.Accounts) == 0 && len(p.Folders) == 0 {
		return nil, false, nil
	}
	fo, err := s.ordner(d)
	if err != nil {
		return nil, false, err
	}
	var out []int64
	for _, f := range fo {
		if inScope(p, f.account, f.folder) {
			out = append(out, f.fid)
		}
	}
	return out, true, nil
}

// facetGroups: Treffer je Ordner (ohne Konto-/Ordner-Eingrenzung, damit die Facetten alle Orte zeigen)
func (s *Service) facetGroups(d *dbConn, match string, p Norm, excludeSpam bool) ([]Group, error) {
	where, args := filterSQL(p, excludeSpam, nil, false)
	keyJSON, _ := json.Marshal([]any{match, where, args})
	key := string(keyJSON)
	if g, ok := s.facetCache[key]; ok {
		return g, nil
	}
	var rows *sql.Rows
	var err error
	if match != "" {
		rows, err = d.QueryContext(context.Background(), `SELECT m.fid, count(*) AS n FROM fts JOIN dm m ON m.id = fts.rowid WHERE fts MATCH ? AND `+where+` GROUP BY m.fid`,
			append([]any{match}, args...)...)
	} else {
		rows, err = d.QueryContext(context.Background(), `SELECT m.fid, count(*) AS n FROM dm m WHERE `+where+` GROUP BY m.fid`, args...)
	}
	if err != nil {
		return nil, err
	}
	type fn struct {
		fid int64
		n   int
	}
	var res []fn
	for rows.Next() {
		var x fn
		if err := rows.Scan(&x.fid, &x.n); err != nil {
			rows.Close()
			return nil, err
		}
		res = append(res, x)
	}
	rows.Close()
	fo, err := s.ordner(d)
	if err != nil {
		return nil, err
	}
	byFid := map[int64]folderRow{}
	for _, f := range fo {
		byFid[f.fid] = f
	}
	groups := []Group{}
	for _, r := range res {
		if f, ok := byFid[r.fid]; ok {
			groups = append(groups, Group{f.account, f.folder, r.n})
		}
	}
	if len(s.facetCache) > 100 {
		s.facetCache = map[string][]Group{}
	}
	s.facetCache[key] = groups
	return groups, nil
}

const detailSQL = `SELECT d.id, d.account, d.folder, d.subject, d.sender_name, d.sender_addr, d.recipients, d.date_ts, d.has_att, d.spam, d.trash FROM docs d`

func scanDocRow(sc interface{ Scan(...any) error }) (*DocRow, error) {
	r := &DocRow{}
	var date sql.NullInt64
	if err := sc.Scan(&r.ID, &r.Account, &r.Folder, &r.Subject, &r.SenderName, &r.SenderAddr, &r.Recipients, &date, &r.HasAtt, &r.Spam, &r.Trash); err != nil {
		return nil, err
	}
	if date.Valid {
		r.DateTs = &date.Int64
	}
	return r, nil
}

func placeholders(ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i], args[i] = "?", id
	}
	return strings.Join(ph, ","), args
}

func details(d *dbConn, ids []int64) ([]*DocRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph, args := placeholders(ids)
	rows, err := d.QueryContext(context.Background(), detailSQL+` WHERE d.id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[int64]*DocRow{}
	for rows.Next() {
		r, err := scanDocRow(rows)
		if err != nil {
			return nil, err
		}
		byID[r.ID] = r
	}
	var out []*DocRow
	for _, id := range ids {
		if r := byID[id]; r != nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func bodies(d *dbConn, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	ph, args := placeholders(ids)
	rows, err := d.QueryContext(context.Background(), `SELECT id, body FROM bodies WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var b string
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		out[id] = b
	}
	return out, nil
}

// Hit: ein Treffer der Liste
type Hit struct {
	ID              int64     `json:"id"`
	Account         string    `json:"account"`
	Folder          string    `json:"folder"`
	Subject         string    `json:"subject"`
	SubjectSegments []Segment `json:"subjectSegments"`
	Sender          string    `json:"sender"`
	SenderAddr      string    `json:"senderAddr"`
	SenderSegments  []Segment `json:"senderSegments"`
	Date            *string   `json:"date"`
	HasAtt          bool      `json:"hasAtt"`
	Spam            bool      `json:"spam"`
	Trash           bool      `json:"trash"`
	Snippet         []Segment `json:"snippet"`
	Where           []string  `json:"where"`
	// Attachment: name of the attachment the words were found in; FromAttachment: the snippet is from it, too
	Attachment     string `json:"attachment,omitempty"`
	FromAttachment bool   `json:"fromAttachment,omitempty"`
	// FileName: name of an attachment that has the words in its name
	FileName []Segment `json:"fileName,omitempty"`
	Fuzzy    bool      `json:"fuzzy,omitempty"`
	Stufe    int       `json:"stufe,omitempty"`
}

// jsISO wie new Date(ms).toISOString()
func jsISO(ms int64) *string {
	t := time.UnixMilli(ms).UTC()
	var s string
	switch y := t.Year(); {
	case y >= 0 && y <= 9999:
		s = t.Format("2006-01-02T15:04:05.000Z")
	case y < 0:
		s = fmt.Sprintf("-%06d", -y) + t.Format("-01-02T15:04:05.000Z")
	default:
		s = fmt.Sprintf("+%06d", y) + t.Format("-01-02T15:04:05.000Z")
	}
	return &s
}

var whereOrder = []string{"betreff", "absender", "empfaenger", "text", "datei", "anhang", "ordner"}
var feldNamen = map[string]string{"s": "betreff", "f": "absender", "r": "empfaenger", "o": "ordner", "b": "text", "d": "datei"}

// hitFrom: Treffer fuer die Liste. Where: Fundstellen aus den hervorgehobenen Segmenten bzw. (unscharf) aus den
// getroffenen Feldern. files: the attachments (filesOfHits)
func hitFrom(r *DocRow, matcher Matcher, body string, textMatcher Matcher, felder []string, files []fileText) Hit {
	sender := r.SenderName
	if sender == "" {
		sender = r.SenderAddr
	}
	h := Hit{
		ID: r.ID, Account: r.Account, Folder: r.Folder,
		Subject: r.Subject, SubjectSegments: Segments(r.Subject, matcher),
		Sender: sender, SenderAddr: r.SenderAddr, SenderSegments: Segments(sender, matcher),
		HasAtt: r.HasAtt != 0, Spam: r.Spam != 0, Trash: r.Trash != 0,
		Snippet: Snippet(body, textMatcher),
	}
	if r.DateTs != nil {
		h.Date = jsISO(*r.DateTs)
	}
	h.Where = []string{}
	if matcher == nil {
		return h
	}
	where := map[string]bool{}
	treffer := func(segs []Segment) int {
		n := 0
		for _, x := range segs {
			if x.Hit {
				n++
			}
		}
		return n
	}
	trifft := func(segs []Segment) bool { return treffer(segs) > 0 }
	if trifft(h.SubjectSegments) {
		where["betreff"] = true
	}
	if trifft(h.SenderSegments) {
		where["absender"] = true
	}
	imText := trifft(h.Snippet)
	if imText {
		where["text"] = true
	}
	for _, f := range files { // the name with the most of the words
		if segs := Segments(f.name, matcher); treffer(segs) > treffer(h.FileName) {
			where["datei"], h.FileName = true, segs
		}
	}
	for _, f := range files {
		segs := Snippet(f.body, textMatcher)
		if !trifft(segs) {
			continue
		}
		where["anhang"], h.Attachment = true, shownName(f.name)
		if !imText {
			h.Snippet, h.FromAttachment = segs, true
		}
		break
	}
	if felder != nil {
		for _, f := range felder {
			if f != "b" || imText || !where["anhang"] { // "b" is body and attachments together (koerper)
				where[feldNamen[f]] = true
			}
		}
	} else if len(where) == 0 {
		inText := func(t string) bool {
			for _, w := range Words(t) {
				if matcher(w) {
					return true
				}
			}
			return false
		}
		switch {
		case inText(r.SenderAddr):
			where["absender"] = true
		case inText(r.Recipients):
			where["empfaenger"] = true
		default:
			where["text"] = true
		}
	}
	for _, x := range whereOrder {
		if where[x] {
			h.Where = append(h.Where, x)
		}
	}
	return h
}

func idsOf(d *dbConn, q string, args ...any) ([]int64, error) {
	rows, err := d.QueryContext(context.Background(), q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// koerper: Volltext-Treffer eines Anfrageworts im Mailtext (exakt bzw. Wortanfang), pro Index-Stand zwischengespeichert
func (s *Service) koerper(d *dbConn, tok string, umlaut bool, bis int) []ExtraHits {
	key := fmt.Sprintf("%d%d%s", b2i(umlaut), bis, tok)
	if r, ok := s.koerperC[key]; ok {
		return r
	}
	formen := []string{tok}
	if umlaut {
		if c := Collapse(tok); c != tok {
			formen = append(formen, c)
		}
	}
	ids := func(expr string) []int64 {
		var g sql.NullString
		if err := d.QueryRowContext(context.Background(), `SELECT group_concat(rowid) AS g FROM fts WHERE fts MATCH ?`, expr).Scan(&g); err != nil || !g.Valid || g.String == "" {
			return nil
		}
		parts := strings.Split(g.String, ",")
		out := make([]int64, 0, len(parts))
		for _, p := range parts {
			if n, err := strconv.ParseInt(p, 10, 64); err == nil {
				out = append(out, n)
			}
		}
		return out
	}
	q := make([]string, len(formen))
	for i, f := range formen {
		q[i] = quote(f)
	}
	r := []ExtraHits{{StufeExakt, ids(`{body alt att} : (` + strings.Join(q, " OR ") + `)`)}}
	if jsLen(tok) > 1 && bis >= StufePraefix {
		for i, f := range formen {
			if jsLen(f) > 1 {
				q[i] = quote(f) + "*"
			}
		}
		r = append(r, ExtraHits{StufePraefix, ids(`{body alt att} : (` + strings.Join(q, " OR ") + `)`)})
	}
	if len(s.koerperC) > 50 {
		s.koerperC = map[string][]ExtraHits{}
	}
	s.koerperC[key] = r
	return r
}

// ausgeschlossen: Mails, die ein ausgeschlossenes Wort (-wort) enthalten
func ausgeschlossen(d *dbConn, p Parsed) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, t := range p.Terms {
		if !t.Neg {
			continue
		}
		t.Neg, t.Umlaut = false, false
		if m := BuildMatch(Parsed{[]Term{t}}); m != "" {
			ids, err := idsOf(d, `SELECT rowid FROM fts WHERE fts MATCH ?`, m)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				out[id] = true
			}
		}
	}
	return out, nil
}

type fuzzyRes struct {
	scoped  []FuzzyResult
	total   int
	facets  *Facets
	capped  bool
	woerter map[string]bool
}

// fuzzyHits: unscharfe Suche in Stufen: Betreff/Absender/Empfaenger/Ordner im Speicher (mit Tippfehlern), der
// Mailtext nur exakt bzw. Wortanfang ueber FTS5 (mitText), damit Volltext- und unscharfe Treffer eine Reihenfolge haben.
func (s *Service) fuzzyHits(d *dbConn, p Norm, parsed Parsed, exclude map[int64]bool, facets, mitText bool) (*fuzzyRes, error) {
	if s.targets == nil {
		rows, err := d.QueryContext(context.Background(), `SELECT id, account, folder, subject, sender_name, sender_addr, recipients, date_ts, has_att, spam, trash FROM docs`)
		if err != nil {
			return nil, err
		}
		var list []*DocRow
		for rows.Next() {
			r, err := scanDocRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			list = append(list, r)
		}
		rows.Close()
		if err := addFileNames(d, list); err != nil {
			return nil, err
		}
		s.targets = BuildTargets(list)
	}
	type tokU struct {
		tok    string
		umlaut bool
	}
	var toks []tokU
	for _, t := range parsed.Terms {
		if !t.Neg {
			for _, tok := range t.Toks {
				toks = append(toks, tokU{tok, t.Umlaut && !t.Phrase})
			}
		}
	}
	raus, err := ausgeschlossen(d, parsed)
	if err != nil {
		return nil, err
	}
	base := baseFilter(p)
	words := make([]string, len(toks))
	for i, t := range toks {
		words[i] = t.tok
	}
	o := FuzzyOptions{
		Filter: func(r *DocRow) bool { return base(r) && !exclude[r.ID] && !raus[r.ID] },
		Scope:  func(account, folder string) bool { return inScope(p, account, folder) },
		Limit:  fuzzyPool,
	}
	if mitText {
		o.Extra = func(k, bis int) []ExtraHits { return s.koerper(d, toks[k].tok, toks[k].umlaut, bis) }
	}
	res := FuzzySearch(words, s.targets, o)
	out := &fuzzyRes{scoped: res.Results, total: res.Total, capped: res.Total > fuzzyPool || res.Partial, woerter: res.Woerter}
	if facets {
		_, out.facets = facetsFrom(res.Groups, p)
	}
	return out, nil
}

// fuzzyToHits: ganze getroffene Woerter markieren (auch Tippfehler/Teilstring), Text-Ausschnitt nur exakt/Praefix
func fuzzyToHits(d *dbConn, list []FuzzyResult, matcher Matcher, woerter map[string]bool, parsed Parsed) ([]Hit, error) {
	ids := make([]int64, len(list))
	for i, x := range list {
		ids[i] = x.Row.ID
	}
	b, err := bodies(d, ids)
	if err != nil {
		return nil, err
	}
	files, err := filesOfHits(d, parsed, ids)
	if err != nil {
		return nil, err
	}
	wm := WordMatcher(woerter, matcher)
	out := make([]Hit, 0, len(list))
	for _, x := range list {
		h := hitFrom(x.Row, wm, b[x.Row.ID], matcher, x.Felder, files[x.Row.ID])
		h.Fuzzy, h.Stufe = true, x.Stufe
		out = append(out, h)
	}
	return out, nil
}

// Result wie die Rueckgabe von search()
type Result struct {
	Total      int     `json:"total"`
	TookMs     float64 `json:"tookMs"`
	Mode       string  `json:"mode"`
	Query      string  `json:"query"`
	Hits       []Hit   `json:"hits"`
	Facets     *Facets `json:"facets"`
	HiddenSpam int     `json:"hiddenSpam"`
	Offset     int     `json:"offset"`
	Limit      int     `json:"limit"`
	Capped     *bool   `json:"capped,omitempty"`
	Order      string  `json:"order,omitempty"`
	FuzzyCount *int    `json:"fuzzyCount,omitempty"`
}

func sliceRange[T any](l []T, from, to int) []T {
	if from > len(l) {
		from = len(l)
	}
	if to > len(l) {
		to = len(l)
	}
	if to < from {
		to = from
	}
	return l[from:to]
}

// Search: suchen (siehe packages/search/README.md fuer Parameter und Rueckgabe)
func (s *Service) Search(params Params) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.search(params)
}

func (s *Service) search(params Params) (*Result, error) {
	t0 := time.Now()
	p := NormParams(params)
	d := s.bereit()
	if d == nil {
		return nil, fehler(409, lang.T("Noch kein Suchindex vorhanden. Bitte zuerst den Index aufbauen."))
	}
	queries := params.AnyOf
	if len(queries) == 0 {
		queries = []string{p.Q}
	}
	each, parsed, match := parseAny(queries)
	matcher := MakeMatcher(parsed)
	out := &Result{Mode: "volltext", Query: p.Q, Hits: []Hit{}, Facets: emptyFacets(), Offset: p.Offset, Limit: p.Limit}

	if p.Fuzzy && match != "" {
		fz, err := s.fuzzyHits(d, p, parsed, nil, true, true)
		if err != nil {
			return nil, err
		}
		out.Mode = "unscharf"
		out.Total = len(fz.scoped)
		out.Capped = &fz.capped
		out.Facets = fz.facets
		if out.Hits, err = fuzzyToHits(d, sliceRange(fz.scoped, p.Offset, p.Offset+p.Limit), matcher, fz.woerter, parsed); err != nil {
			return nil, err
		}
	} else {
		groups, err := s.facetGroups(d, match, p, p.ExcludeSpam)
		if err != nil {
			return nil, err
		}
		out.Total, out.Facets = facetsFrom(groups, p)
		fids, scoped, err := s.scopeFids(d, p)
		if err != nil {
			return nil, err
		}
		where, args := filterSQL(p, p.ExcludeSpam, fids, scoped)
		out.Order = "datum"
		if match != "" && out.Total <= Broad {
			out.Order = "relevanz"
		}
		order := "m.date_ts DESC"
		if out.Order == "relevanz" {
			order = "bm25(fts, 5.0, 3.0, 1.0, 1.0, 1.0, 0.5, 2.0), m.date_ts DESC"
		}
		var ids []int64
		if out.Total > 0 {
			if match != "" {
				ids, err = idsOf(d, `SELECT m.id FROM fts JOIN dm m ON m.id = fts.rowid WHERE fts MATCH ? AND `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
					append(append([]any{match}, args...), p.Limit, p.Offset)...)
			} else {
				ids, err = idsOf(d, `SELECT m.id FROM dm m WHERE `+where+` ORDER BY m.date_ts DESC LIMIT ? OFFSET ?`, append(args, p.Limit, p.Offset)...)
			}
			if err != nil {
				return nil, err
			}
		}
		rows, err := details(d, ids)
		if err != nil {
			return nil, err
		}
		rids := make([]int64, len(rows))
		for i, r := range rows {
			rids[i] = r.ID
		}
		b, err := bodies(d, rids)
		if err != nil {
			return nil, err
		}
		files, err := filesOfHits(d, parsed, rids)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out.Hits = append(out.Hits, hitFrom(r, matcher, b[r.ID], matcher, nil, files[r.ID]))
		}

		if out.Total == 0 && p.ExcludeSpam && !params.scoped {
			g, err := s.facetGroups(d, match, p, false)
			if err != nil {
				return nil, err
			}
			out.HiddenSpam, _ = facetsFrom(g, p)
		}
		// Wenig oder nichts gefunden: unscharf ergaenzen (Betreff, Absender, Empfaenger, Ordner, Dateinamen); nicht, wenn es genaue
		// Treffer im Spam gibt
		if match != "" && p.Offset == 0 && out.Total < 3 && out.HiddenSpam == 0 {
			exclude := map[int64]bool{}
			for _, h := range out.Hits {
				exclude[h.ID] = true
			}
			var extra []Hit
			n := 0
			for i, one := range each { // of several searches each gets its share of the page
				if !one.similar {
					continue
				}
				fz, err := s.fuzzyHits(d, p, one.Parsed, exclude, false, false)
				if err != nil {
					return nil, err
				}
				share := (p.Limit - len(out.Hits) - len(extra)) / (len(each) - i)
				hits, err := fuzzyToHits(d, sliceRange(fz.scoped, 0, share), matcher, fz.woerter, one.Parsed)
				if err != nil {
					return nil, err
				}
				extra = append(extra, hits...)
				n += len(fz.scoped)
				for _, x := range fz.scoped {
					exclude[x.Row.ID] = true
				}
			}
			if len(extra) > 0 {
				out.Mode = "ersatz"
				if out.Total > 0 {
					out.Mode = "ergaenzt"
				}
				out.FuzzyCount = &n
				out.Hits = append(out.Hits, extra...)
			}
		}
	}
	out.TookMs = math.Round(float64(time.Since(t0).Microseconds())/100) / 10
	return out, nil
}

// --- Einzelne Mail

type docLoc struct {
	id                   int64
	account, folder, dir string
	eml                  string
	from                 string // the address in From
	size, mtime          int64
	cold                 bool // only in the second copy
}

var reID = regexp.MustCompile(`^\d{1,15}$`)

func (s *Service) row(id string) (*docLoc, error) {
	if !reID.MatchString(id) {
		return nil, fehler(400, lang.T("Ungültige Mail-Kennung."))
	}
	n, _ := strconv.ParseInt(id, 10, 64)
	if n <= 0 {
		return nil, fehler(400, lang.T("Ungültige Mail-Kennung."))
	}
	d := s.bereit()
	if d == nil {
		return nil, fehler(409, lang.T("Noch kein Suchindex vorhanden."))
	}
	r := &docLoc{}
	err := d.QueryRowContext(context.Background(), `SELECT id, account, folder, dir, eml, COALESCE(sender_addr, ''), size, mtime FROM docs WHERE id = ?`, n).
		Scan(&r.id, &r.account, &r.folder, &r.dir, &r.eml, &r.from, &r.size, &r.mtime)
	if err == sql.ErrNoRows {
		return nil, fehler(404, lang.T("Mail nicht im Index (vielleicht inzwischen entfernt). Index aktualisieren."))
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Service) datei(id string) (*docLoc, string, error) {
	r, err := s.row(id)
	if err != nil {
		return nil, "", err
	}
	dir, err := s.dataDir()
	if err != nil {
		return nil, "", err
	}
	abs, cold, err := s.find(dir, r.account, r.eml)
	if err != nil {
		return nil, "", fehler(409, err.Error())
	}
	if abs == "" {
		return nil, "", fehler(404, lang.T("Die Mail-Datei liegt nicht mehr dort (verschoben oder gelöscht). Index aktualisieren."))
	}
	r.cold = cold
	return r, abs, nil
}

// find: checked path of an .eml in the backup folder or, if the mail is only there (cold), in the second copy. ""
// without an error: it is nowhere.
func (s *Service) find(dir, account, eml string) (file string, cold bool, err error) {
	if file = ResolveEml(dir, account, eml); file != "" || s.o.Cold == nil {
		return file, false, nil
	}
	c, cold, err := s.o.Cold.ColdFile(account, eml)
	if err != nil || !cold {
		return "", cold, err
	}
	// The same check as for the backup folder: c is <copy>/<account>/<eml>
	root := strings.TrimSuffix(filepath.ToSlash(c), "/"+account+"/"+eml)
	return ResolveEml(root, account, eml), true, nil
}

func (s *Service) geparst(id string) (*docLoc, *mailparse.Mail, error) {
	r, abs, err := s.datei(id)
	if err != nil {
		return nil, nil, err
	}
	key := fmt.Sprintf("%s|%d|%d", abs, r.size, r.mtime)
	if c, ok := s.mailCache[r.id]; ok && c.key == key {
		return r, c.mail, nil
	}
	m, err := ParseMessageFile(abs)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := s.mailCache[r.id]; !ok {
		s.mailOrder = append(s.mailOrder, r.id)
	}
	s.mailCache[r.id] = mailEntry{key, m}
	for len(s.mailCache) > 6 {
		delete(s.mailCache, s.mailOrder[0])
		s.mailOrder = s.mailOrder[1:]
	}
	return r, m, nil
}

// GetMessage wie getMessage: Kopfzeilen, Text, Anhaenge
func (s *Service) GetMessage(id string) (*Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.message(id)
}

func (s *Service) message(id string) (*Message, error) {
	r, m, err := s.geparst(id)
	if err != nil {
		return nil, err
	}
	msg := &Message{ID: r.id, Account: r.account, Folder: r.folder, Dir: r.dir, FileName: r.eml[strings.LastIndex(r.eml, "/")+1:], Cold: r.cold}
	previewData(m, msg)
	msg.Origin = s.origin(id)
	return msg, nil
}

// GetBody: HTML-Dokument fuer den abgesicherten Rahmen und die passende CSP
func (s *Service) GetBody(id string, images bool) (doc string, blocked int, csp string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, m, err := s.geparst(id)
	if err != nil {
		return "", 0, "", err
	}
	doc, blocked = BodyDocument(m, images)
	return doc, blocked, FrameCSP(images), nil
}

// Frame is the body of a mail for the sandboxed iframe, and the CSP it has to be sent with.
type Frame struct{ Doc, CSP string }

// Preview shows a mail that is not in the backup, like GetMessage and GetBody one that is. frames: without and with remote images,
// files: its attachments, in the order of the message.
func (s *Service) Preview(account string, raw []byte) (msg *Message, frames [2]Frame, files []File, err error) {
	m, err := parseMessage(raw)
	if err != nil {
		return nil, frames, nil, err
	}
	msg = &Message{Account: account}
	previewData(m, msg)
	_, from := firstFrom(m)
	o := s.Judge(account).Origin(raw, from)
	msg.Origin = &o
	for i, images := range []bool{false, true} {
		doc, _ := BodyDocument(m, images)
		frames[i] = Frame{doc, FrameCSP(images)}
	}
	return msg, frames, attachments(m), nil
}

// EmlFile: gepruefter Pfad der .eml und ihr Dateiname
func (s *Service) EmlFile(id string) (path, fileName string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, abs, err := s.datei(id)
	if err != nil {
		return "", "", err
	}
	return abs, filepath.Base(abs), nil
}

// MailFile: account and path of the .eml relative to the account folder (with "/")
func (s *Service) MailFile(id string) (account, eml string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _, err := s.datei(id)
	if err != nil {
		return "", "", err
	}
	return r.account, r.eml, nil
}

// MailPlace: account and folder of a mail in the index
func (s *Service) MailPlace(id string) (account, folder string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.row(id)
	if err != nil {
		return "", "", err
	}
	return r.account, r.folder, nil
}

// MailID: the ID of a backed-up mail by its Message-ID, for GetMessage; 0 if the index does not have it, or there is none.
func (s *Service) MailID(account, messageID string) (int64, error) {
	key := NormalizeMessageID(messageID)
	if key == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return 0, nil
	}
	var id int64
	err := d.QueryRowContext(context.Background(), `SELECT id FROM docs WHERE msgid = ? AND account = ? ORDER BY id DESC LIMIT 1`, *key, account).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// MailAt: the ID of the mail with this folder of its own in the backup (relative to the account, with "/"), for GetMessage; 0 if the index has none there.
func (s *Service) MailAt(account, dir string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return 0, nil
	}
	var id int64
	// docs_eml finds it: the .eml lies in dir, and "0" comes right after "/"
	err := d.QueryRowContext(context.Background(), `SELECT id FROM docs WHERE account = ? AND eml > ? AND eml < ? AND dir = ? LIMIT 1`, account, dir+"/", dir+"0", dir).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// Reveal: Explorer mit markierter .eml oeffnen (Pfad nur aus der Datenbank, geprueft)
func (s *Service) Reveal(id string) error {
	abs, _, err := s.EmlFile(id)
	if err != nil {
		return err
	}
	return s.show(abs)
}

// show: Explorer or Finder with this file selected
func (s *Service) show(abs string) error {
	switch s.o.Platform {
	case "darwin":
		return s.o.Spawn("open", abs)
	case "windows":
	default:
		return fehler(501, lang.T("„Ordner zeigen“ gibt es nur unter Windows und auf dem Mac."))
	}
	// Pfade aus dem Datenordner enthalten unter Windows nie Anfuehrungszeichen
	if strings.Contains(abs, `"`) {
		return fehler(400, lang.T("Ungültiger Pfad."))
	}
	return s.o.Spawn("explorer.exe", `explorer.exe /select,"`+abs+`"`)
}

// --- Indexieren (Goroutine)

// JobInfo wie jobInfo()
type JobInfo struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Mode       string  `json:"mode"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	Stats      *Stats  `json:"stats"`
	Error      *string `json:"error"`
}

type jobState struct {
	JobInfo
	cancelRequested bool
}

func (s *Service) jobInfo() *JobInfo {
	if s.job == nil {
		return nil
	}
	j := s.job.JobInfo
	if j.Stats != nil {
		st := *j.Stats
		j.Stats = &st
	}
	return &j
}

// Job: Stand des letzten Index-Jobs (nil = noch keiner)
func (s *Service) Job() *JobInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobInfo()
}

// IsIndexing: laeuft gerade ein Index-Job?
func (s *Service) IsIndexing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil && s.job.Status == "running"
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// tauschen: fertigen Neuaufbau an die Stelle des Index setzen (unter Windows ggf. mehrmals versuchen)
func (s *Service) tauschen(target, file string) error {
	var last error
	for i := 0; i < 20; i++ {
		s.mu.Lock()
		s.closeDB()
		err := RemoveDBFiles(file)
		if err == nil {
			err = os.Rename(target, file)
		}
		if err == nil {
			RemoveDBFiles(target)
		}
		s.mu.Unlock()
		if err == nil {
			return nil
		}
		last = err
		time.Sleep(150 * time.Millisecond)
	}
	return last
}

// StartIndex: Index-Job starten, mode "aktualisieren" (Standard) oder "neu"
func (s *Service) StartIndex(mode string, accounts []string) (*JobInfo, error) {
	if mode == "" {
		mode = "aktualisieren"
	}
	if mode != "aktualisieren" && mode != "neu" {
		return nil, fehler(400, lang.T("Modus nur „aktualisieren“ oder „neu“."))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Status == "running" {
		return nil, fehler(409, lang.T("Der Suchindex wird gerade schon aufgebaut."))
	}
	file, err := s.file()
	if err != nil {
		return nil, err
	}
	dir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cur := &jobState{JobInfo: JobInfo{ID: uuid(), Status: "running", Mode: mode, StartedAt: isoNow()}}
	s.job, s.cancel = cur, cancel
	done, old := make(chan struct{}), s.stopOld()
	s.done = done
	ende := func(status string, msg string, stats *Stats) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if stats != nil {
			cur.Stats = stats
		}
		cur.Status = status
		if msg != "" {
			cur.Error = &msg
		}
		f := isoNow()
		cur.FinishedAt = &f
		s.invalidate()
		if status == "done" {
			s.startOld(true)
		}
	}
	go func() {
		defer close(done)
		defer cancel()
		if old != nil { // it writes to the same file
			<-old
		}
		opt := IndexOptions{DataDir: dir, DBFile: file, Mode: mode, Accounts: accounts, Workers: s.o.Workers, NewFileReader: s.o.NewFileReader, Cold: s.o.Cold,
			SenderChecks: s.o.SenderChecks, KeyLookup: s.o.KeyLookup, SenderNotes: s.o.SenderNotes,
			OnProgress: func(st Stats) {
				s.mu.Lock()
				cur.Stats = &st
				s.mu.Unlock()
			}}
		if s.o.Hosts != nil { // without them the notes would be judged wrongly, and that would stay in the index
			var err error
			if opt.Hosts, err = s.o.Hosts(); err != nil {
				ende("error", lang.T("Liste der Postfächer nicht lesbar: ")+err.Error(), nil)
				return
			}
		}
		res, err := RunIndex(ctx, opt)
		if err == nil && res.Swap && !res.Cancelled {
			if err := s.tauschen(res.Target, file); err != nil {
				ende("error", lang.T("Neuer Index fertig, aber nicht übernommen: ")+err.Error(), &res.Stats)
				return
			}
			// The search works again from here on, the attachments follow
			opt.Mode, opt.OnlyFiles = "aktualisieren", &res.Stats
			res, err = RunIndex(ctx, opt)
		}
		switch {
		case err != nil:
			ende("error", err.Error(), nil)
		case res.Cancelled:
			ende("cancelled", "", &res.Stats)
		default:
			ende("done", "", &res.Stats)
		}
	}()
	return s.jobInfo(), nil
}

// CancelIndex: laufenden Index-Job abbrechen (false = es lief keiner)
func (s *Service) CancelIndex() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || s.job.Status != "running" {
		return false
	}
	s.job.cancelRequested = true
	s.cancel()
	return true
}

// Idle wartet auf das Ende des Index-Jobs (Tests, Beenden).
func (s *Service) Idle() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Close bricht einen laufenden Job ab und schliesst die Verbindung.
func (s *Service) Close() {
	s.CancelIndex()
	s.Idle()
	s.PauseOld()
	s.mu.Lock()
	s.closeDB()
	s.mu.Unlock()
}

// Reopen: Verbindung neu oeffnen (nach einem Neuaufbau von aussen)
func (s *Service) Reopen() {
	s.mu.Lock()
	s.closeDB()
	s.mu.Unlock()
}
