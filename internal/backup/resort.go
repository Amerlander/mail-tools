package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// Backup nachsortieren (resort.js): die Regeln auf die bereits gesicherten Mails im Datenordner anwenden. Aendert
// nur die Ordnung im Backup (Mail-Ordner werden umbenannt), nie den Mailserver. Nichts wird geloescht.
//
// Dateien pro Konto im Datenordner (alle nur angehaengt):
//
//	<konto>_sortmap.jsonl    Ueberlagerung: {key, origin, current, prev, rule, at, runId} pro Verschiebung, dazu
//	                         Meta-Zeilen {meta: 'resort'|'undo', runId, at, fingerprint, ...}
//	<konto>_sortlog.jsonl    Protokoll aller Pfadaenderungen: {runId, account, key, from, to, rule, origin, at[, undoOf]}
//	<konto>_sortundone.jsonl rueckgaengig gemachte Laeufe: {runId, undoRunId, at, total, restored}
//
// Pfade sind relativ zu <dataDir>/<konto>/ und mit "/" getrennt (wie im Duplikat-Index).

func SortmapFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_sortmap.jsonl")
}
func SortlogFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_sortlog.jsonl")
}
func SortundoneFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_sortundone.jsonl")
}

const beispiele = 5

func lc(s string) string { return rules.JSLower(s) }

func pfadGleich(a, b string) bool {
	if foldsCase {
		return lc(a) == lc(b)
	}
	return a == b
}

func pfadSchluessel(p string) string {
	if foldsCase {
		return lc(p)
	}
	return p
}

// ErrResortAborted: moving mails in the backup, or working out what would move, was cancelled.
var ErrResortAborted = lang.Error("Sortieren abgebrochen")

// --- Pfade und Schutz

var reKonto = regexp.MustCompile(`^[a-z0-9._-]+$`)

// AccountRoot: Kontoordner; nur gueltige Kontonamen (wie in accounts), nie "." oder "..".
func AccountRoot(dataDir, name string) (string, error) {
	if !reKonto.MatchString(name) || strings.Trim(name, ".") == "" {
		return "", lang.Errorf("Ungültiger Postfachname: %s", jsonx.Quote(name))
	}
	return filepath.Abs(filepath.Join(dataDir, name))
}

// SafeJoin loest einen relativen Pfad (mit "/") sicher unter root auf. "" bei leeren Segmenten, ".", "..",
// Laufwerks- oder Backslash-Anteilen oder wenn das Ergebnis nicht echt unterhalb von root liegt.
func SafeJoin(root, rel string) string {
	if rel == "" || len(rel) > 4096 {
		return ""
	}
	segs := strings.Split(rel, "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "\\:\x00") {
			return ""
		}
	}
	r, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	abs := filepath.Join(append([]string{r}, segs...)...)
	if !strings.HasPrefix(abs, r+string(filepath.Separator)) {
		return ""
	}
	return abs
}

func relVon(root, abs string) string {
	r, err := filepath.Rel(root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(r)
}

var (
	reUnsafeSeg = regexp.MustCompile(`[<>:"|?*\x00-\x1F/\\]`)
	reTrailDots = regexp.MustCompile(`[. ]+$`)
)

// SanitizeSegment: Ordnername fuer Windows; nur <>:"|?* (und Steuerzeichen, Trenner) ersetzen, keine Punkte oder
// Leerzeichen am Ende.
func SanitizeSegment(s string) string {
	t := reTrailDots.ReplaceAllString(reUnsafeSeg.ReplaceAllString(s, "_"), "")
	if t == "" || strings.Trim(t, ".") == "" {
		t = "_"
	}
	return t
}

// TargetMailbox: Zielordner im Backup fuer den Pfad eines Ordners (die Ebenen mit "/", bereinigt).
func TargetMailbox(folder []string) string {
	out := make([]string, len(folder))
	for i, s := range folder {
		out[i] = SanitizeSegment(s)
	}
	return strings.Join(out, "/")
}

var reInboxPrefix = regexp.MustCompile(`^inbox[./](.)`)

// NormMailbox: Mailordner vergleichbar machen (ohne Gross/Klein, "\" -> "/", ohne Praefix "INBOX." bzw. "INBOX/").
func NormMailbox(p string) string {
	return reInboxPrefix.ReplaceAllString(strings.ReplaceAll(lc(p), `\`, "/"), "$1")
}

func istOrdner(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// mailDateien: erste .eml im Mail-Ordner und ob es eine .md gibt; ok false, wenn der Ordner fehlt.
func mailDateien(folder string) (eml string, md bool, ok bool) {
	f, err := os.Open(folder)
	if err != nil {
		return "", false, false
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return "", false, false
	}
	sort.Strings(names)
	for _, n := range names {
		l := lc(n)
		if eml == "" && strings.HasSuffix(l, ".eml") {
			eml = n
		}
		md = md || strings.HasSuffix(l, ".md")
	}
	return eml, md, true
}

// --- JSONL

func readJsonl(file string) ([]*jsonx.Object, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []*jsonx.Object
	for _, zeile := range strings.Split(string(b), "\n") {
		if jsonx.TrimSpace(zeile) == "" {
			continue
		}
		v, err := jsonx.Parse([]byte(zeile))
		if err != nil {
			continue // unvollstaendige Zeile (Absturz)
		}
		if o, ok := v.(*jsonx.Object); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// anhaenger: zum Anhaengen geoeffnete Datei; beginnt bei Bedarf mit einem Zeilenumbruch (letzte Zeile unvollstaendig).
type anhaenger struct {
	f      *os.File
	prefix string
}

func oeffneAnhaenger(file string) (*anhaenger, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	a := &anhaenger{f: f}
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			a.prefix = "\n"
		}
	}
	return a, nil
}

func (a *anhaenger) write(o *jsonx.Object) error {
	b, err := jsonx.Marshal(o, "")
	if err != nil {
		return err
	}
	if _, err := a.f.WriteString(a.prefix + string(b) + "\n"); err != nil {
		return err
	}
	a.prefix = ""
	return nil
}

func (a *anhaenger) close() error { return a.f.Close() }

// orderedMap wie eine Map in JavaScript (Reihenfolge des ersten Einfuegens, Loeschen und neu Einfuegen ans Ende).
type orderedMap[V any] struct {
	keys []string
	m    map[string]V
}

func newOrderedMap[V any]() *orderedMap[V] { return &orderedMap[V]{m: map[string]V{}} }

func (o *orderedMap[V]) set(k string, v V) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

func (o *orderedMap[V]) del(k string) {
	if _, ok := o.m[k]; !ok {
		return
	}
	delete(o.m, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *orderedMap[V]) get(k string) (V, bool) {
	v, ok := o.m[k]
	return v, ok
}

func (o *orderedMap[V]) values() []V {
	out := make([]V, 0, len(o.keys))
	for _, k := range o.keys {
		out = append(out, o.m[k])
	}
	return out
}

// Sortmap: aktueller Ort jeder verschobenen Mail (Schluessel = aktueller Pfad). The meta lines, by which rules a run went, are only written.
type Sortmap struct {
	byCurrent *orderedMap[*jsonx.Object]
}

// Current: die Zeile der Mail, die jetzt unter rel liegt.
func (s *Sortmap) Current(rel string) (*jsonx.Object, bool) {
	return s.byCurrent.get(pfadSchluessel(rel))
}

// Entries: alle aktuellen Zeilen.
func (s *Sortmap) Entries() []*jsonx.Object { return s.byCurrent.values() }

func isString(o *jsonx.Object, k string) bool {
	v, _ := o.Get(k)
	_, ok := v.(string)
	return ok
}

// ReadSortmap liest die Ueberlagerung eines Kontos. The origins are what those folders are called today (folders.go).
func ReadSortmap(dataDir, name string) (*Sortmap, error) {
	zeilen, err := readJsonl(SortmapFileFor(dataDir, name))
	if err != nil {
		return nil, err
	}
	names, err := readFolders(dataDir, name)
	if err != nil {
		return nil, err
	}
	s := &Sortmap{byCurrent: newOrderedMap[*jsonx.Object]()}
	for _, z := range zeilen {
		if !isString(z, "current") || !isString(z, "origin") {
			continue
		}
		if isString(z, "prev") {
			s.byCurrent.del(pfadSchluessel(z.Str("prev")))
		}
		if at := z.Str("origin"); names.now(at) != at {
			z.Set("origin", names.now(at))
		}
		s.byCurrent.set(pfadSchluessel(z.Str("current")), z)
	}
	return s, nil
}

// --- Regeln

// RulesFingerprint wie rulesFingerprint: sha256 ueber Namen und Inhalt aller Regeldateien eines Kontos und
// folders.js, and kinds.json as far as it counts (rules.Source.KindsText), and lists.json. Aendert sich eine Regel, ein Dateiname oder ein Ordner-Pfad, aendert sich der Wert.
//
// The own rules that apply to the account count as well, but only if there are any: without them the value stays the
// one it was before own rules existed, or every backup would seem to be sorted by other rules. For the same reason the
// folders go in as the text of folders.js (rules.Folders.JS), although they come from folders.json, and of the rule groups
// only those that are switched off count, by the folders they fill.
func RulesFingerprint(src rules.Source, account string) (string, error) {
	files, err := src.Files(account)
	if err != nil {
		return "", err
	}
	folders, err := src.Folders()
	if err != nil {
		return "", err
	}
	own, err := src.OwnText(account)
	if err != nil {
		return "", err
	}
	off, err := src.OffFolders()
	if err != nil {
		return "", err
	}
	kinds, err := src.KindsText(account)
	if err != nil {
		return "", err
	}
	lists, err := src.ListsText()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if own != nil {
		h.Write([]byte(rules.OwnFileName + "\x00"))
		h.Write(own)
		h.Write([]byte{0})
	}
	for _, f := range files {
		b, err := src.FingerprintText(f)
		if err != nil {
			return "", err
		}
		h.Write([]byte(f + "\x00"))
		h.Write(b)
		h.Write([]byte{0})
	}
	if kinds != nil {
		h.Write([]byte(rules.KindsFile + "\x00"))
		h.Write(kinds)
		h.Write([]byte{0})
	}
	if lists != nil { // a set without the file keeps the value it had before there was one
		h.Write([]byte(rules.ListsFile + "\x00"))
		h.Write(lists)
		h.Write([]byte{0})
	}
	h.Write([]byte("folders.js\x00"))
	h.Write(folders.JS())
	if off != nil {
		h.Write([]byte("\x00" + rules.ChoiceFileName + "\x00" + strings.Join(off, "\x00")))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Rules: woher das Nachsortieren die Regeln nimmt. FolderPaths: the folders the owner chose for targets, by account
// (accounts.Sorter.FolderPaths). DataDir: the backup folder, where it says how their servers write a path; without, the levels are
// separated by "/".
type Rules struct {
	Source      rules.Source
	FolderPaths map[string]*jsonx.Object
	DataDir     string
}

// Chosen: where a target lies in the backup of the account because the owner chose a folder for it, by key; only where that is
// another one than the rules say. It is the folder the mails of the one on the server are backed up into.
func (r Rules) Chosen(account string) (map[string]string, error) {
	paths := r.FolderPaths[account]
	if len(paths.Keys()) == 0 {
		return nil, nil
	}
	folders, err := r.Source.Folders()
	if err != nil {
		return nil, err
	}
	var names folderNames
	if r.DataDir != "" {
		if names, err = readFolders(r.DataDir, account); err != nil {
			return nil, err
		}
	}
	out := map[string]string{}
	for _, f := range folders {
		if p := paths.Str(f.Key); p != "" {
			if to := FolderPath(names.Layout, p); to != TargetMailbox(f.Path) {
				out[f.Key] = to
			}
		}
	}
	return out, nil
}

// Fingerprint: RulesFingerprint, and the chosen folders if there are any: without them it stays the one it was.
func (r Rules) Fingerprint(account string) (string, error) {
	fp, err := RulesFingerprint(r.Source, account)
	if err != nil {
		return "", err
	}
	chosen, err := r.Chosen(account)
	if err != nil || len(chosen) == 0 {
		return fp, err
	}
	h := sha256.New()
	h.Write([]byte(fp))
	for _, key := range slices.Sorted(maps.Keys(chosen)) {
		h.Write([]byte("\x00" + key + "\x00" + chosen[key]))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// --- Plan

// ResortItem ist eine geplante Verschiebung.
type ResortItem struct {
	Rel       string  `json:"rel"`
	Key       string  `json:"key"`
	Origin    string  `json:"origin"`
	Rule      *string `json:"rule"`
	ToMailbox string  `json:"toMailbox"`
	From      string  `json:"from"`
	Subject   string  `json:"subject"`

	// Only of a plan by the rules (byrules.go)
	Date      time.Time `json:"-"`
	ByContent bool      `json:"-"`
	Offered   bool      `json:"-"` // it moves only if the owner picks it
}

// Example: Beispiel einer Regel im Plan.
type Example struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
}

// ResortPlan ist der Plan eines Kontos.
type ResortPlan struct {
	Account       string               `json:"account"`
	Fingerprint   *string              `json:"fingerprint"`
	CreatedAt     string               `json:"createdAt"`
	SourceDirs    []string             `json:"sourceDirs"` // stay also if they are empty after it
	Items         []ResortItem         `json:"items"`
	Considered    int                  `json:"considered"`
	Unmatched     int                  `json:"unmatched"`
	Back          int                  `json:"back"`
	AlreadySorted int                  `json:"alreadySorted"`
	Off           int                  `json:"groupOff"` // stay where they are, because the group of their rule is switched off
	Known         int                  `json:"known"`    // were not asked about: the owner filed them
	Offered       int                  `json:"offered"`  // of Items: move only if the owner picks them
	Spared        int                  `json:"spared"`   // of Unmatched: a spam rule matches, but the owner knows the sender (search.Senders.Spares)
	NoEml         int                  `json:"noEml"`
	Missing       int                  `json:"missing"`
	Errors        int                  `json:"errors"`
	BodyChecked   int                  `json:"bodyChecked"`
	BodyErrors    int                  `json:"bodyErrors"`
	ContentRules  []string             `json:"contentRules"`
	Summary       sorter.Counts        `json:"summary"`
	Examples      map[string][]Example `json:"examples"`
	Folders       map[string]string    `json:"folders"`
	Ms            int64                `json:"ms"`
	NoBackup      bool                 `json:"noBackup,omitempty"`

	compares bool     // the moves come from the server, not from the rules (reconcile.go): the run says nothing about those
	files    bool     // new mails are filed while they are saved (filing.go): that is no run of its own
	open     []string // the keys of mails whose origin matters and is still being checked
}

// ResortProgress: Fortschritt eines Kontos (Phase "lesen" oder "verschieben").
type ResortProgress struct {
	Account string `json:"account"`
	Phase   string `json:"phase"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
}

// einordnen: the rule for a mail file whose head is read already. text: its body was read for the content rules;
// unlesbar: it could not be read. spared: the spam rule passed over because the owner knows the sender.
func einordnen(file string, head []byte, msg *rules.Message, senders *search.Senders, rs []*rules.Rule, source string, inhalt bool) (r, spared *rules.Rule, text, unlesbar bool) {
	r, spared = senders.FirstPass(rs, msg, source)
	// 2. Durchgang: Inhaltsregeln nur fuer Mails ohne Treffer im 1. Durchgang; Text nur hier lesen
	if r != nil || !inhalt {
		return r, spared, false, false
	}
	ende := mailparse.HeadEnd(head)
	if ende < 0 {
		ende = len(head)
	}
	if msg.Body == nil { // else read already, for other rules (measure.go)
		body, err := mailparse.ReadMailBody(file, ende, mailparse.BodyFetchBytes)
		if err != nil {
			return nil, spared, false, true // Text unlesbar: Mail bleibt ohne Inhaltsregel
		}
		msg.Body, msg.Links, msg.LinksCut = &body.Text, body.Links, body.LinksCut
	}
	if senders.AsksLinks(rs, msg, source) {
		if more, err := mailparse.ReadMailBody(file, ende, mailparse.LinkFetchBytes); err == nil {
			msg.Links, msg.LinksCut = more.Links, false
		}
	}
	r, byText := senders.SecondPass(rs, msg, source)
	if spared == nil {
		spared = byText
	}
	return r, spared, true, false
}

// ClassifyFile: the rule for a mail file (.eml) of the backup, as for a mail in the inbox that was read (nil: none). judge, senders: of its
// account.
func ClassifyFile(file string, judge *search.Judge, senders *search.Senders, rs []*rules.Rule) (msg *rules.Message, rule *rules.Rule, err error) {
	return classifyFile(file, judge, senders, rs, false, 0)
}

// ClassifyAged is ClassifyFile for the mail as it was when it had been in the inbox for so long.
func ClassifyAged(file string, judge *search.Judge, senders *search.Senders, rs []*rules.Rule, age time.Duration) (msg *rules.Message, rule *rules.Rule, err error) {
	return classifyFile(file, judge, senders, rs, false, age)
}

// ClassifyUnread is ClassifyFile for the mail as it was before it was read.
func ClassifyUnread(file string, judge *search.Judge, senders *search.Senders, rs []*rules.Rule) (msg *rules.Message, rule *rules.Rule, err error) {
	return classifyFile(file, judge, senders, rs, true, 0)
}

// age: 0 if it does not matter, then the mail counts as old enough for every rule.
func classifyFile(file string, judge *search.Judge, senders *search.Senders, rs []*rules.Rule, unread bool, age time.Duration) (msg *rules.Message, rule *rules.Rule, err error) {
	defer func() {
		if recover() != nil {
			msg, rule, err = nil, nil, lang.Error("Mail nicht lesbar")
		}
	}()
	head, msg, err := readMessage(file, judge)
	if err != nil {
		return nil, nil, err
	}
	msg.Unread = unread
	if age > 0 {
		msg.Now = time.Now()
		msg.Arrived = msg.Now.Add(-age)
	}
	rule, _, _, _ = einordnen(file, head, msg, senders, rs, "INBOX", rules.HasContentRules(rs))
	return msg, rule, nil
}

func readMessage(file string, judge *search.Judge) (head []byte, msg *rules.Message, err error) {
	if head, _, err = mailparse.ReadMailHead(file); err != nil {
		return nil, nil, err
	}
	if msg, _, err = mailparse.HeadMessage(head); err != nil {
		return nil, nil, err
	}
	msg.Origin = judge.RuleOrigin(head, msg)
	return head, msg, nil
}

// WholeMessage: a mail as the rules see it in the inbox, read and with its text and links, and its Message-ID (empty without one). raw is all of
// it. judge: of its account.
func WholeMessage(raw []byte, judge *search.Judge) (msg *rules.Message, messageID string, err error) {
	defer func() {
		if recover() != nil {
			msg, messageID, err = nil, "", lang.Error("Mail nicht lesbar")
		}
	}()
	end := mailparse.HeadEnd(raw)
	if end < 0 {
		end = len(raw)
	}
	msg, id, err := mailparse.HeadMessage(raw[:end])
	if err != nil {
		return nil, "", err
	}
	if id != nil {
		messageID = *id
	}
	msg.Origin = judge.RuleOrigin(raw[:end], msg)
	part := func(size int) (mailparse.Body, error) {
		n := min(len(raw), end+size)
		return mailparse.ReadBody(raw[:n], rules.BodyMaxChars, n < len(raw))
	}
	body, err := part(mailparse.BodyFetchBytes)
	if err != nil { // then no rule by the text matches, as in a run
		return msg, messageID, nil
	}
	msg.Body, msg.Links, msg.LinksCut = &body.Text, body.Links, body.LinksCut
	if body.LinksCut {
		if more, err := part(mailparse.LinkFetchBytes); err == nil {
			msg.Links, msg.LinksCut = more.Links, false
		}
	}
	return msg, messageID, nil
}

// ReadMessage: a mail file (.eml) of the backup as the rules see a new mail, without its text. judge: of its account.
func ReadMessage(file string, judge *search.Judge) (msg *rules.Message, err error) {
	defer func() {
		if recover() != nil {
			msg, err = nil, lang.Error("Mail nicht lesbar")
		}
	}()
	_, msg, err = readMessage(file, judge)
	return msg, err
}

// LoadRules: Regeln und Fingerabdruck eines Kontos.
func (r Rules) Load(account string) ([]*rules.Rule, *string, error) {
	rs, err := r.Source.Load(account)
	if err != nil {
		return nil, nil, err
	}
	var fp *string
	if f, err := r.Fingerprint(account); err == nil {
		fp = &f
	}
	return rs, fp, nil
}

// Plan is PlanAccount by these rules: it fills in Rules, Chosen and Fingerprint.
func (r Rules) Plan(ctx context.Context, o PlanOptions) (_ *ResortPlan, err error) {
	if o.Rules, o.Fingerprint, err = r.Load(o.Account); err != nil {
		return nil, err
	}
	if o.Chosen, err = r.Chosen(o.Account); err != nil {
		return nil, err
	}
	return PlanAccount(ctx, o)
}

// --- Verschieben

// taken: names in use although nothing lies there (nil: none).
func freierName(dirAbs, name string, taken func(string) bool) (string, bool, error) {
	kandidat := name
	for n := 2; ; n++ {
		_, err := os.Lstat(filepath.Join(dirAbs, kandidat))
		if errors.Is(err, os.ErrNotExist) && (taken == nil || !taken(kandidat)) {
			return kandidat, kandidat != name, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false, err
		}
		kandidat = fmt.Sprintf("%s %d", name, n)
	}
}

// leereOrdnerEntfernen: leere Ordner von jedem dir aufwaerts entfernen, nur echt unterhalb von root; geschuetzte
// Ordner (relativ) bleiben.
func leereOrdnerEntfernen(root string, dirs []string, geschuetzt []string) int {
	schutz := map[string]bool{}
	for _, g := range geschuetzt {
		schutz[pfadSchluessel(g)] = true
	}
	seen := map[string]bool{}
	var liste []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			liste = append(liste, d)
		}
	}
	sort.SliceStable(liste, func(i, j int) bool { return len(liste[i]) > len(liste[j]) })
	entfernt := 0
	prefix := root + string(filepath.Separator)
	for _, d := range liste {
		for strings.HasPrefix(d, prefix) && !schutz[pfadSchluessel(relVon(root, d))] {
			fi, err := os.Lstat(d)
			if err != nil || !fi.IsDir() || os.Remove(d) != nil {
				break // nicht leer oder schon weg: aufhoeren
			}
			entfernt++
			d = filepath.Dir(d)
		}
	}
	return entfernt
}

// openStates: the records of the files, if the account has any (otherwise the first check makes them).
func openStates(dataDir, name string) *StateLog {
	file := StatesFileFor(dataDir, name)
	if !exists(file) {
		return nil
	}
	return &StateLog{File: file}
}

func oeffneIndex(dataDir, name, root string) *Index {
	x := NewIndex(IndexFileFor(dataDir, name), root)
	if ok, err := x.Load(); err != nil || !ok {
		return nil
	}
	return x
}

// pruefeMail: Enthaelt der Mail-Ordner noch die erwartete Mail? "ok", "fehlt" oder "geaendert".
func pruefeMail(abs, key string) string {
	if abs == "" {
		return "fehlt"
	}
	eml, _, _ := mailDateien(abs)
	if eml == "" {
		return "fehlt"
	}
	head, size, err := mailparse.ReadMailHead(filepath.Join(abs, eml))
	if err != nil {
		return "fehlt"
	}
	if KeyFromHead(head, size) == key {
		return "ok"
	}
	return "geaendert"
}

// verschiebe: einen Mail-Ordner nach toMailbox/name verschieben (bei Belegung mit Zaehler). A mail that is only in the
// second copy (cold) keeps its path there, so its name is taken here too.
func verschiebe(root, fromAbs, toMailbox, name string, cold map[string]MailState) (dest, toRel string, umbenannt bool, err error) {
	zielDir := SafeJoin(root, toMailbox)
	if zielDir == "" {
		return "", "", false, lang.Errorf("Ungültiger Zielordner: %s", toMailbox)
	}
	if err := os.MkdirAll(zielDir, 0o755); err != nil {
		return "", "", false, err
	}
	frei, umbenannt, err := freierName(zielDir, name, func(n string) bool {
		_, ok := cold[pfadSchluessel(toMailbox+"/"+n)]
		return ok
	})
	if err != nil {
		return "", "", false, err
	}
	dest = filepath.Join(zielDir, frei)
	if !strings.HasPrefix(dest, root+string(filepath.Separator)) {
		return "", "", false, lang.Error("Ziel außerhalb des Postfachs")
	}
	if err := os.Rename(fromAbs, dest); err != nil {
		return "", "", false, err
	}
	return dest, relVon(root, dest), umbenannt, nil
}

// ApplyResult: Ergebnis von ApplyAccount.
type ApplyResult struct {
	Account        string        `json:"account"`
	RunID          string        `json:"runId"`
	Planned        int           `json:"planned"`
	Moved          int           `json:"moved"`
	SkippedMissing int           `json:"skippedMissing"`
	SkippedChanged int           `json:"skippedChanged"`
	SkippedCold    int           `json:"skippedCold"` // only in the second copy by now
	Failed         int           `json:"failed"`
	Renamed        int           `json:"renamed"`
	IndexUpdated   int           `json:"indexUpdated"`
	IndexMissing   bool          `json:"indexMissing"`
	RemovedDirs    int           `json:"removedDirs"`
	Cancelled      bool          `json:"cancelled"`
	Summary        sorter.Counts `json:"summary"`
	Back           int           `json:"back"`

	failed []string // the keys of the mails that could not be moved
}

func strVal(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// ApplyAccount fuehrt genau den Plan eines Kontos aus. Fehlende oder veraenderte Mails werden uebersprungen und
// gezaehlt. Ein abgebrochener ctx wirkt nach der laufenden Verschiebung.
func ApplyAccount(ctx context.Context, dataDir string, plan *ResortPlan, runID string, onProgress func(ResortProgress)) (*ApplyResult, error) {
	account := plan.Account
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	r := &ApplyResult{Account: account, RunID: runID, Planned: len(plan.Items)}
	meta := func(m *anhaenger) error {
		if plan.compares || plan.files {
			return nil
		}
		o := jsonx.NewObject().Set("meta", "resort").Set("runId", runID).Set("at", isoNow())
		if r.Cancelled {
			o.Set("fingerprint", nil)
		} else {
			o.Set("fingerprint", strVal(plan.Fingerprint))
		}
		o.Set("moved", r.Moved)
		if r.Cancelled {
			o.Set("cancelled", true)
		} else if plan.Fingerprint != nil {
			o.Set("seen", plan.CreatedAt)
		}
		return m.write(o)
	}
	if len(plan.Items) == 0 {
		m, err := oeffneAnhaenger(SortmapFileFor(dataDir, account))
		if err != nil {
			return nil, err
		}
		defer m.close()
		return r, meta(m)
	}
	cold, err := loadCold(dataDir, account)
	if err != nil {
		return nil, err
	}
	index := oeffneIndex(dataDir, account, root)
	r.IndexMissing = index == nil
	states := openStates(dataDir, account)
	if states != nil {
		defer states.Close()
	}
	log, err := oeffneAnhaenger(SortlogFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	defer log.close()
	m, err := oeffneAnhaenger(SortmapFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	defer m.close()
	var geleert []string
	for i, item := range plan.Items {
		if ctx.Err() != nil {
			r.Cancelled = true
			break
		}
		if i%100 == 0 && onProgress != nil {
			onProgress(ResortProgress{account, "verschieben", i, len(plan.Items)})
		}
		fromAbs := SafeJoin(root, item.Rel)
		if _, ok := cold[pfadSchluessel(item.Rel)]; ok { // went to the second copy since the dry run
			r.SkippedCold++
			continue
		}
		switch pruefeMail(fromAbs, item.Key) {
		case "fehlt":
			r.SkippedMissing++
			continue
		case "geaendert":
			r.SkippedChanged++
			continue
		}
		dest, toRel, umbenannt, err := verschiebe(root, fromAbs, item.ToMailbox, path.Base(item.Rel), cold)
		if err != nil {
			r.Failed++
			r.failed = append(r.failed, item.Key)
			continue
		}
		at := isoNow()
		line := jsonx.NewObject().Set("runId", runID).Set("account", account).Set("key", item.Key).Set("from", item.Rel).
			Set("to", toRel).Set("rule", strVal(item.Rule)).Set("origin", item.Origin).Set("at", at)
		if plan.files {
			line.Set("filed", true)
		}
		if err := log.write(line); err != nil {
			return r, err
		}
		if err := m.write(jsonx.NewObject().Set("key", item.Key).Set("origin", item.Origin).Set("current", toRel).Set("prev", item.Rel).
			Set("rule", strVal(item.Rule)).Set("at", at).Set("runId", runID)); err != nil {
			return r, err
		}
		if index != nil {
			if ok, _ := index.Moved(item.Key, fromAbs, dest); ok {
				r.IndexUpdated++
			}
		}
		if states != nil {
			states.Moved(item.Rel, toRel) // without this line the next check recognises the mail by its key
		}
		geleert = append(geleert, filepath.Dir(fromAbs))
		r.Moved++
		if umbenannt {
			r.Renamed++
		}
		if item.Rule != nil {
			r.Summary.Add(*item.Rule, 1)
		} else {
			r.Back++
		}
	}
	if onProgress != nil {
		onProgress(ResortProgress{account, "verschieben", len(plan.Items), len(plan.Items)})
	}
	r.RemovedDirs = leereOrdnerEntfernen(root, geleert, plan.SourceDirs)
	return r, meta(m)
}

// --- Rueckgaengig und fruehere Laeufe

// UndoResult: Ergebnis von UndoResort.
type UndoResult struct {
	Account   string `json:"account"`
	RunID     string `json:"runId"`
	UndoRunID string `json:"undoRunId"`
	Total     int    `json:"total"`
	Restored  int    `json:"restored"`
	Missing   int    `json:"missing"`
	Cold      int    `json:"cold"` // only in the second copy by now: stays there as it is
}

// UndoResort macht einen Lauf rueckgaengig: Mails gehen an den Ort vor dem Lauf zurueck (bei Belegung mit
// Zaehler). Fehler mit Status: *StatusError (400 unbekannter Lauf, 409 schon rueckgaengig gemacht).
func UndoResort(ctx context.Context, dataDir, account, runID string) (*UndoResult, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	zeilen, err := readJsonl(SortlogFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	names, err := readFolders(dataDir, account)
	if err != nil {
		return nil, err
	}
	cold, err := loadCold(dataDir, account)
	if err != nil {
		return nil, err
	}
	places, err := readJsonl(SortmapFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	had := map[string]any{} // by the path of a mail, the rule that had put it there: with the mail that comes back
	for _, z := range places {
		had[pfadSchluessel(z.Str("current"))] = get(z, "rule")
	}
	eintraege := names.linesOf(zeilen, root, cold, func(e *jsonx.Object) bool {
		undoOf, _ := e.Get("undoOf")
		return e.Str("runId") == runID && isString(e, "runId") && !jsonx.Truthy(undoOf) && isString(e, "from") && isString(e, "to")
	})
	if len(eintraege) == 0 {
		return nil, &StatusError{400, lang.T("Lauf nicht gefunden.")}
	}
	undone, err := readJsonl(SortundoneFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	for _, u := range undone {
		if u.Str("runId") == runID && isString(u, "runId") {
			return nil, &StatusError{409, lang.T("Dieser Lauf wurde schon rückgängig gemacht.")}
		}
	}
	undoRunID := isoNow()
	index := oeffneIndex(dataDir, account, root)
	states := openStates(dataDir, account)
	if states != nil {
		defer states.Close()
	}
	log, err := oeffneAnhaenger(SortlogFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	m, err := oeffneAnhaenger(SortmapFileFor(dataDir, account))
	if err != nil {
		log.close()
		return nil, err
	}
	res := &UndoResult{Account: account, RunID: runID, UndoRunID: undoRunID, Total: len(eintraege)}
	var geleert []string
	err = func() error {
		for i := len(eintraege) - 1; i >= 0; i-- {
			e := eintraege[i]
			if ctx.Err() != nil {
				break
			}
			if _, ok := cold[pfadSchluessel(e.to)]; ok {
				res.Cold++
				continue
			}
			toAbs := SafeJoin(root, e.to)
			zurueck := path.Dir(e.from)
			if toAbs == "" || SafeJoin(root, e.from) == "" || pruefeMail(toAbs, e.key) != "ok" {
				res.Missing++
				continue
			}
			if pfadGleich(zurueck, path.Dir(e.to)) { // the run took it from one path of a folder to the other
				res.Restored++
				continue
			}
			dest, toRel, _, err := verschiebe(root, toAbs, zurueck, path.Base(e.from), cold)
			if err != nil {
				res.Missing++
				continue
			}
			origin, key := get(e.line, "origin"), get(e.line, "key")
			if e.origin != "" {
				origin = e.origin
			}
			at := isoNow()
			if err := log.write(jsonx.NewObject().Set("runId", undoRunID).Set("account", account).Set("key", key).Set("from", e.to).
				Set("to", toRel).Set("rule", nil).Set("origin", origin).Set("at", at).Set("undoOf", runID)); err != nil {
				return err
			}
			if err := m.write(jsonx.NewObject().Set("key", key).Set("origin", origin).Set("current", toRel).Set("prev", e.to).
				Set("rule", had[pfadSchluessel(e.from)]).Set("at", at).Set("runId", undoRunID).Set("undoOf", runID)); err != nil {
				return err
			}
			if index != nil {
				index.Moved(e.key, toAbs, dest)
			}
			if states != nil {
				states.Moved(e.to, toRel)
			}
			geleert = append(geleert, filepath.Dir(toAbs))
			res.Restored++
		}
		// Quellordner (Ursprung) nie entfernen
		var schutz []string
		for _, e := range eintraege {
			if e.origin != "" {
				schutz = append(schutz, e.origin)
			}
		}
		leereOrdnerEntfernen(root, geleert, schutz)
		if byServer(eintraege[0].line.Str("rule")) { // a comparison says nothing about the rules, nor does taking it back
			if slices.ContainsFunc(eintraege, func(e *logged) bool { return e.line.Str("rule") == LookRule }) {
				return askAgain(dataDir, account)
			}
			return nil
		}
		return m.write(jsonx.NewObject().Set("meta", "undo").Set("runId", undoRunID).Set("undoOf", runID).Set("at", isoNow()).
			Set("fingerprint", nil).Set("restored", res.Restored))
	}()
	log.close()
	m.close()
	if err != nil {
		return nil, err
	}
	u, err := oeffneAnhaenger(SortundoneFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	defer u.close()
	if err := u.write(jsonx.NewObject().Set("runId", runID).Set("undoRunId", undoRunID).Set("at", isoNow()).Set("total", res.Total).
		Set("restored", res.Restored)); err != nil {
		return nil, err
	}
	return res, nil
}

// ResortRun ist ein frueherer Lauf (ohne Rueckgaengig-Laeufe).
type ResortRun struct {
	Account string        `json:"account"`
	RunID   string        `json:"runId"`
	Count   int           `json:"count"`
	Back    int           `json:"back"`
	Rules   sorter.Counts `json:"rules"`
	Undone  *RunUndone    `json:"undone,omitempty"`
	Compare bool          `json:"compare,omitempty"` // the mails went where they are on the server (reconcile.go)
	Dests   sorter.Counts `json:"-"`                 // mails by target folder in the backup
}

// RunUndone: wann und wie ein Lauf rueckgaengig gemacht wurde.
type RunUndone struct {
	At       any `json:"at"`
	Total    any `json:"total"`
	Restored any `json:"restored"`
}

// ListResortRuns: fruehere Laeufe, neueste zuerst (hoechstens limit).
func ListResortRuns(dataDir string, accounts []string, limit int) ([]*ResortRun, error) {
	runs := []*ResortRun{}
	for _, name := range accounts {
		if _, err := AccountRoot(dataDir, name); err != nil {
			return nil, err
		}
		m := newOrderedMap[*ResortRun]()
		zeilen, err := readJsonl(SortlogFileFor(dataDir, name))
		if err != nil {
			return nil, err
		}
		for _, e := range zeilen {
			undoOf, _ := e.Get("undoOf")
			runID, _ := e.Get("runId")
			if jsonx.Truthy(undoOf) || !jsonx.Truthy(runID) || isFollowed(e) || isJoined(e) || isFiled(e) {
				continue // the followed ones are undone with the run on the server (follow.go)
			}
			id := jsonx.String(runID)
			r, ok := m.get(id)
			if !ok {
				r = &ResortRun{Account: name, RunID: id, Compare: byServer(e.Str("rule"))}
				m.set(id, r)
			}
			r.Count++
			r.Dests.Add(path.Dir(e.Str("to")), 1)
			if rule := get(e, "rule"); jsonx.Truthy(rule) {
				r.Rules.Add(jsonx.String(rule), 1)
			} else {
				r.Back++
			}
		}
		undone, err := readJsonl(SortundoneFileFor(dataDir, name))
		if err != nil {
			return nil, err
		}
		for _, u := range undone {
			if r, ok := m.get(jsonx.String(get(u, "runId"))); ok {
				r.Undone = &RunUndone{get(u, "at"), get(u, "total"), get(u, "restored")}
			}
		}
		runs = append(runs, m.values()...)
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].RunID > runs[j].RunID })
	if limit > 0 && len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, nil
}
