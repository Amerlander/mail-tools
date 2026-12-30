// Package accounts ist die zentrale Kontenliste fuer alle Werkzeuge: <Datenordner>/accounts.json (nicht im Git),
// portiert aus packages/core/src/accounts.js. Schluessel = Kontoname = Schluessel im Tresor. Passwoerter stehen
// NIE in dieser Datei.
//
//	{ "<name>": { "label": "", "method": "backup", "imap": { "host", "port", "user" },
//	              "sorter": { "enabled", "sources", "since", "folderPaths" }, "backup": { "enabled" } } }
//
// An account can also have "paused", "sorter" can have "newFolders" (Sorter.NewFolders), and "backup" can have "match", "stay" and "serverMonths" (Backup). The two "enabled" are for earlier versions (method.go).
//
// Node und Go lesen und schreiben dieselbe Datei gleich (Reihenfolge der Schluessel, Format, siehe jsonx).
// Eintraege, die ein Aufruf nicht aendert, schreibt Go so zurueck, wie sie in der Datei stehen.
package accounts

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Error ist ein Eingabefehler (KontoFehler): Field nennt das Feld der Oberflaeche (user, host, port) oder ist leer.
type Error struct {
	Msg   string
	Field string
}

func (e *Error) Error() string { return e.Msg }

func fail(msg, field string) error { return &Error{msg, field} }

// Account ist ein Konto in normalisierter Form (Felder immer gesetzt).
type Account struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Method Method `json:"method"`
	Paused bool   `json:"paused,omitempty"` // the method is kept meanwhile
	Imap   Imap   `json:"imap"`
	Sorter Sorter `json:"sorter"`
	Backup Backup `json:"backup"`

	// Display is the one name the interface and its messages use for the account: the label, else the address
	// (both, if two accounts have the same label). Not in the file.
	Display string `json:"-"`

	before *oldSwitches // it has no method yet (method.go)
}

type Imap struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

type Sorter struct {
	Enabled     bool          `json:"enabled"` // the mailbox is sorted on the server; follows from Method and Paused (setMethod)
	Sources     []string      `json:"sources"`
	Since       string        `json:"since"` // only mails from this day on are sorted, empty: the whole inbox
	FolderPaths *jsonx.Object `json:"folderPaths"`
	// NewFolders: those paths of FolderPaths that do not exist yet and are created with the first mail. Any other path of
	// FolderPaths that is not on the server is a folder that is gone. In the file only if there are any.
	NewFolders []string `json:"newFolders,omitempty"`
}

type Backup struct {
	Enabled bool `json:"enabled"` // unless it is paused, every mailbox is backed up; follows from Paused
	// Match: how often the whole mailbox is matched with the backup (backup.MatchDue). In the file only if it is not the one at first, MatchWeek
	Match MatchEvery `json:"match"`
	// Stay: mails that vanished from the server stay in their folder of the backup, instead of going to the one for them. In the file only if on
	Stay bool `json:"stay"`
	// ServerMonths: the full match deletes on the server what is older than so many months and provably in the backup (backup/clear.go). 0, and then not in
	// the file: nothing. It holds for this method and this mailbox only (setMethod, Update), and there is none without a match (Match)
	ServerMonths int `json:"serverMonths,omitempty"`
}

// MatchEvery is how often a mailbox is matched as a whole.
type MatchEvery string

const (
	MatchWeek  MatchEvery = "week"
	MatchMonth MatchEvery = "month"
	MatchNever MatchEvery = "never" // only by hand
)

// Valid: one of the three.
func (m MatchEvery) Valid() bool { return m == MatchWeek || m == MatchMonth || m == MatchNever }

// Store liest und schreibt eine Kontendatei. Alle Aufrufe laufen nacheinander.
type Store struct {
	File string // accounts.json

	mu sync.Mutex
}

// Open: Kontendatei im Datenordner, ueberschreibbar mit MAIL_TOOLS_ACCOUNTS.
func Open(home string) *Store {
	return &Store{File: envOr("MAIL_TOOLS_ACCOUNTS", filepath.Join(home, "accounts.json"))}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

var (
	nameRE  = regexp.MustCompile(`^[a-z0-9._-]+$`)
	labelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	notName = regexp.MustCompile(`[^a-z0-9._-]`)
)

// DeriveName: Kontoname aus der Adresse, kleingeschrieben, @ -> _, nur [a-z0-9._-].
func DeriveName(user string) string {
	return notName.ReplaceAllString(strings.ReplaceAll(jsLower(jsonx.TrimSpace(user)), "@", "_"), "")
}

// jsLower wie toLowerCase: Go bildet das grosse I mit Punkt (U+0130) auf "i" ab, JavaScript auf "i" plus U+0307.
func jsLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, string(rune(0x130)), "i"+string(rune(0x307))))
}

// validHost wie HOST_RE: Labels aus Buchstaben, Ziffern und Bindestrich, durch Punkte getrennt, hoechstens 253 Zeichen.
func validHost(host string) bool {
	n := len([]rune(host))
	if n < 1 || n > 253 {
		return false
	}
	for _, label := range strings.Split(strings.ToLower(host), ".") {
		if !labelRE.MatchString(label) {
			return false
		}
	}
	return true
}

func validateImap(user, host, port any) (Imap, error) {
	u := jsonx.TrimSpace(str(user))
	h := jsLower(jsonx.TrimSpace(str(host)))
	p := jsonx.ToNumber(port)
	if port == nil {
		p = math.NaN() // Number(undefined)
	}
	if u == "" {
		return Imap{}, fail(lang.T("Bitte die E-Mail-Adresse (IMAP-Benutzer) angeben."), "user")
	}
	if strings.IndexFunc(u, jsonx.IsSpace) >= 0 {
		return Imap{}, fail(lang.T("Der Benutzername darf keine Leerzeichen enthalten."), "user")
	}
	if h == "" {
		return Imap{}, fail(lang.T("Bitte den IMAP-Server angeben, z. B. imap.example.de."), "host")
	}
	if !validHost(h) {
		return Imap{}, fail(lang.T("Der Servername ist ungültig. Nur Buchstaben, Ziffern, Punkte und Bindestriche, z. B. imap.example.de."), "host")
	}
	if !jsonx.IsInteger(p) || p < 1 || p > 65535 {
		return Imap{}, fail(lang.T("Port muss eine Zahl zwischen 1 und 65535 sein (meist 993)."), "port")
	}
	return Imap{Host: h, Port: int(p), User: u}, nil
}

// str wie String(v ?? ”).
func str(v any) string {
	if v == nil {
		return ""
	}
	return jsonx.String(v)
}

// normalize wie normalize(entry) in Node, fuer einen Eintrag aus der Datei.
// remembered: the method written last, for an entry without one (method.go).
func normalize(name string, v any, remembered Method) Account {
	e, _ := v.(*jsonx.Object)
	imap, sorter := e.Obj("imap"), e.Obj("sorter")
	a := Account{Name: name, Label: str(get(e, "label"))}

	a.Imap.Host = str(get(imap, "host"))
	a.Imap.User = str(get(imap, "user"))
	a.Imap.Port = 993
	if p, ok := imap.Get("port"); ok {
		if f := jsonx.ToNumber(p); jsonx.Truthy(f) {
			a.Imap.Port = int(f)
		}
	}

	a.Sorter.Sources = []string{"INBOX"}
	if src, ok := get(sorter, "sources").([]any); ok && len(src) > 0 {
		a.Sorter.Sources = make([]string, len(src))
		for i, s := range src {
			a.Sorter.Sources[i] = jsonx.String(s)
		}
	}
	if s := get(sorter, "since"); s != nil { // without a date the whole inbox counts
		a.Sorter.Since = jsonx.String(s)
	}
	a.Sorter.FolderPaths = jsonx.NewObject()
	if fp := sorter.Obj("folderPaths"); fp != nil {
		a.Sorter.FolderPaths = fp
	}
	if list, ok := get(sorter, "newFolders").([]any); ok {
		for _, p := range list {
			a.Sorter.NewFolders = append(a.Sorter.NewFolders, jsonx.String(p))
		}
	}
	a.Backup.Match = MatchEvery(str(get(e.Obj("backup"), "match")))
	if !a.Backup.Match.Valid() {
		a.Backup.Match = MatchWeek
	}
	a.Backup.Stay = jsonx.Truthy(get(e.Obj("backup"), "stay"))
	sorts, saves := switches(e)
	method := Method(str(get(e, "method")))
	a.settle(method, remembered, jsonx.Truthy(get(e, "paused")), sorts, saves)
	// Only where nothing contradicts it: whoever changed the file otherwise did not mean to have mails deleted
	if n := get(e.Obj("backup"), "serverMonths"); n != nil && a.Method == method && a.before == nil && a.Backup.Match != MatchNever {
		if f := jsonx.ToNumber(n); jsonx.IsInteger(f) && slices.Contains(ServerMonths, int(f)) {
			a.Backup.ServerMonths = int(f)
		}
	}
	return a
}

// named fills in Display; data holds all accounts.
func (a Account) named(data *jsonx.Object) Account {
	a.Display = a.Label
	if a.Label == "" {
		if a.Display = a.Imap.User; a.Display == "" {
			a.Display = a.Name
		}
		return a
	}
	for _, n := range data.Keys() {
		if n != a.Name && strings.EqualFold(str(get(data.Obj(n), "label")), a.Label) {
			a.Display = fmt.Sprintf("%s (%s)", a.Label, a.Imap.User)
		}
	}
	return a
}

func get(o *jsonx.Object, k string) any {
	v, _ := o.Get(k)
	return v
}

// entry: das Konto in der Form der Datei (ohne Namen, Schluessel in der Reihenfolge von normalize).
func (a Account) entry() *jsonx.Object {
	sources := make([]any, len(a.Sorter.Sources))
	for i, s := range a.Sorter.Sources {
		sources[i] = s
	}
	fp := a.Sorter.FolderPaths
	if fp == nil {
		fp = jsonx.NewObject()
	}
	sorts, saves := a.Sorter.Enabled, a.Backup.Enabled
	e := jsonx.NewObject().Set("label", a.Label)
	if a.before != nil {
		sorts, saves = a.before.sorts, a.before.saves
	} else {
		e.Set("method", string(a.Method))
		if a.Paused {
			e.Set("paused", true)
		}
	}
	sorter := jsonx.NewObject().Set("enabled", sorts).Set("sources", sources).Set("since", a.Sorter.Since).Set("folderPaths", fp)
	if len(a.Sorter.NewFolders) > 0 {
		list := make([]any, len(a.Sorter.NewFolders))
		for i, p := range a.Sorter.NewFolders {
			list[i] = p
		}
		sorter.Set("newFolders", list)
	}
	backup := jsonx.NewObject().Set("enabled", saves)
	if a.Backup.Match.Valid() && a.Backup.Match != MatchWeek {
		backup.Set("match", string(a.Backup.Match))
	}
	if a.Backup.Stay {
		backup.Set("stay", true)
	}
	if a.Backup.ServerMonths > 0 {
		backup.Set("serverMonths", float64(a.Backup.ServerMonths))
	}
	return e.
		Set("imap", jsonx.NewObject().Set("host", a.Imap.Host).Set("port", float64(a.Imap.Port)).Set("user", a.Imap.User)).
		Set("sorter", sorter).
		Set("backup", backup)
}

// --- Datei lesen/schreiben (atomar)

func readRaw(file string) (*jsonx.Object, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, lang.Errorf("Postfachdatei %s ist nicht lesbar: %v", file, err)
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		return nil, lang.Errorf("Postfachdatei %s ist nicht lesbar: %v", file, err)
	}
	o, ok := v.(*jsonx.Object)
	if !ok {
		return nil, lang.Errorf("Postfachdatei %s ist nicht lesbar: kein JSON-Objekt", file)
	}
	return o, nil
}

func writeRaw(data *jsonx.Object, file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	b, err := jsonx.Stringify(data)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (s *Store) load() (*jsonx.Object, error) {
	data, err := readRaw(s.File)
	if data == nil && err == nil {
		data = jsonx.NewObject() // noch keine Kontendatei: keine Konten
	}
	return data, err
}

// --- Oeffentliche API

// List: alle Konten, nach Namen sortiert.
func (s *Store) List() ([]Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	names := data.Keys()
	sort.Strings(names)
	out := make([]Account, 0, len(names))
	for _, n := range names {
		out = append(out, s.account(data, n).named(data))
	}
	return out, nil
}

// Hosts: IMAP server per account name (search.Options.Hosts)
func (s *Store) Hosts() (map[string]string, error) {
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, a := range list {
		out[a.Name] = a.Imap.Host
	}
	return out, nil
}

func (s *Store) Get(name string) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return Account{}, err
	}
	if _, ok := data.Get(name); !ok {
		have := strings.Join(data.Keys(), ", ")
		if have == "" {
			have = lang.T("keine")
		}
		return Account{}, fail(lang.T("Postfach „%s“ gibt es nicht (vorhanden: %s).", name, have), "")
	}
	return s.account(data, name).named(data), nil
}

// NewInput: Eingaben fuer ein neues Konto. Port ist eine Zahl oder ein Text (wie aus JSON), nil = 993.
type NewInput struct {
	User, Host string
	Port       any
	Label      string
	Name       string // leer: aus der Adresse
	Method     Method // empty: BackupOnly
	Paused     bool
}

// CheckNew prueft die Eingaben fuer ein neues Konto, ohne zu schreiben. Rueckgabe: Name und Serverdaten.
func (s *Store) CheckNew(in NewInput) (string, Imap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return "", Imap{}, err
	}
	return checkNew(data, in)
}

func checkNew(data *jsonx.Object, in NewInput) (string, Imap, error) {
	port := in.Port
	if port == nil {
		port = 993.0
	}
	imap, err := validateImap(in.User, in.Host, port)
	if err != nil {
		return "", Imap{}, err
	}
	name := in.Name
	if name == "" {
		name = DeriveName(imap.User)
	}
	if name == "" || !nameRE.MatchString(name) {
		return "", Imap{}, fail(lang.T("Aus dieser Adresse lässt sich kein Postfachname bilden. Bitte eine E-Mail-Adresse angeben."), "user")
	}
	if _, ok := data.Get(name); ok {
		return "", Imap{}, fail(lang.T("Ein Postfach „%s“ gibt es schon.", name), "user")
	}
	for _, other := range data.Keys() {
		e := data.Obj(other).Obj("imap")
		if jsLower(e.Str("user")) == jsLower(imap.User) && e.Str("user") != "" && jsLower(e.Str("host")) == imap.Host {
			return "", Imap{}, fail(lang.T("Diese Adresse ist schon als Postfach „%s“ eingetragen.", other), "user")
		}
	}
	return name, imap, nil
}

// Add legt ein Konto an.
func (s *Store) Add(in NewInput) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return Account{}, err
	}
	name, imap, err := checkNew(data, in)
	if err != nil {
		return Account{}, err
	}
	a := Account{Name: name, Label: jsonx.TrimSpace(in.Label), Imap: imap, Sorter: Sorter{Sources: []string{"INBOX"}, FolderPaths: jsonx.NewObject()}, Backup: Backup{Match: MatchWeek}}
	a.setMethod(cmp.Or(in.Method, BackupOnly), in.Paused)
	data.Set(name, a.entry())
	if err := s.write(data); err != nil {
		return Account{}, err
	}
	return a.named(data), nil
}

// Patch: Aenderungen an einem Konto; nil = unveraendert. Imap-Werte wie aus JSON (Text oder Zahl).
type Patch struct {
	Label  *string
	Method *Method
	Paused *bool
	Imap   *ImapPatch
	Sorter *SorterPatch
	Match  *MatchEvery // Backup.Match
	Stay   *bool       // Backup.Stay
	// ServerMonths: Backup.ServerMonths. The caller has asked the owner. Where the full match was off, it is on again, or the period would do nothing;
	// and switching the match off later switches the period off
	ServerMonths *int
}

type ImapPatch struct{ Host, Port, User any }

type SorterPatch struct {
	Sources     []string
	Since       *string
	FolderPaths *jsonx.Object
	NewFolders  *[]string
}

// FoldersExist: these folders are on the server now, so if one of them is missing later, it is gone (Sorter.NewFolders).
func (s *Store) FoldersExist(name string, paths []string) error {
	a, err := s.Get(name)
	if err != nil {
		return err
	}
	rest := slices.DeleteFunc(slices.Clone(a.Sorter.NewFolders), func(p string) bool { return slices.Contains(paths, p) })
	if len(rest) == len(a.Sorter.NewFolders) {
		return nil
	}
	_, err = s.Update(name, Patch{Sorter: &SorterPatch{NewFolders: &rest}})
	return err
}

// FolderChoice is what the settings of an account say about its folders.
type FolderChoice struct {
	FolderPaths *jsonx.Object `json:"folderPaths"`
	NewFolders  []string      `json:"newFolders,omitempty"`
}

// Choose writes down the folders of several accounts in one step. choose hears of each account as it is now; ok: it gets what comes back.
func (s *Store) Choose(choose func(Account) (c FolderChoice, ok bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	changed := false
	for _, name := range data.Keys() {
		a := s.account(data, name)
		c, ok := choose(a.named(data))
		if !ok {
			continue
		}
		a.Sorter.FolderPaths, a.Sorter.NewFolders = c.FolderPaths, c.NewFolders
		data.Set(name, a.entry())
		changed = true
	}
	if !changed {
		return nil
	}
	return s.write(data)
}

// Update aendert ein Konto. Der Name bleibt.
func (s *Store) Update(name string, p Patch) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return Account{}, err
	}
	if _, ok := data.Get(name); !ok {
		return Account{}, fail(lang.T("Postfach „%s“ gibt es nicht.", name), "")
	}
	a := s.account(data, name)
	if p.Label != nil {
		a.Label = jsonx.TrimSpace(*p.Label)
	}
	if p.Method != nil {
		a.setMethod(*p.Method, a.Paused)
	}
	if p.Paused != nil {
		a.setMethod(a.Method, *p.Paused)
	}
	if p.Match != nil && p.Match.Valid() {
		a.Backup.Match = *p.Match
	}
	if p.Stay != nil {
		a.Backup.Stay = *p.Stay
	}
	if p.Imap != nil {
		user, host, port := any(a.Imap.User), any(a.Imap.Host), any(float64(a.Imap.Port))
		if p.Imap.User != nil {
			user = p.Imap.User
		}
		if p.Imap.Host != nil {
			host = p.Imap.Host
		}
		if p.Imap.Port != nil {
			port = p.Imap.Port
		}
		was := a.Imap
		if a.Imap, err = validateImap(user, host, port); err != nil {
			return Account{}, err
		}
		if a.Imap.Host != was.Host || a.Imap.User != was.User { // another mailbox
			a.Backup.ServerMonths = 0
		}
	}
	switch {
	case p.ServerMonths != nil && *p.ServerMonths > 0:
		if !slices.Contains(ServerMonths, *p.ServerMonths) {
			return Account{}, fail(lang.T("Auf dem Server behalten: nur alles oder die Mails von 1, 2, 3 oder 5 Jahren."), "serverMonths")
		}
		a.Backup.ServerMonths = *p.ServerMonths
		if a.Backup.Match == MatchNever {
			a.Backup.Match = MatchWeek
		}
	case p.ServerMonths != nil || a.Backup.Match == MatchNever:
		a.Backup.ServerMonths = 0
	}
	if p.Sorter != nil {
		if p.Sorter.Sources != nil {
			a.Sorter.Sources = p.Sorter.Sources
			if len(a.Sorter.Sources) == 0 {
				a.Sorter.Sources = []string{"INBOX"}
			}
		}
		if p.Sorter.Since != nil {
			a.Sorter.Since = *p.Sorter.Since
		}
		if p.Sorter.FolderPaths != nil {
			a.Sorter.FolderPaths = p.Sorter.FolderPaths
		}
		if p.Sorter.NewFolders != nil {
			a.Sorter.NewFolders = *p.Sorter.NewFolders
		}
	}
	data.Set(name, a.entry())
	if err := s.write(data); err != nil {
		return Account{}, err
	}
	return a.named(data), nil
}

// Remove entfernt ein Konto aus der Liste (Tresor, Mails und Backups bleiben unberuehrt).
func (s *Store) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := data.Get(name); !ok {
		return fail(lang.T("Postfach „%s“ gibt es nicht.", name), "")
	}
	data.Delete(name)
	return s.write(data)
}
