package search

import (
	"regexp"
	"sort"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// Spam- und Papierkorb-Erkennung am Mailordnerpfad und der zusammengefuehrte Ordnerbaum ueber alle Konten, wie
// packages/search/src/folders.js. Ein beliebiges Pfadsegment beginnt (Gross/Klein egal) mit einem der Woerter;
// Unterordner eines Spam-Ordners (z. B. "Spam/Werbung & Gewinnspiele") sind damit erfasst.

var (
	spamWoerter  = []string{"spam", "junk", "unerwünscht", "unerwuenscht"}
	trashWoerter = []string{"trash", "papierkorb", "deleted", "gelöscht", "geloescht"}
	reSlashes    = regexp.MustCompile(`[\\/]`)
)

// segmente: IMAP-Namen wie "INBOX.Spam" (Punkt als Trenner) zaehlen wie "INBOX/Spam".
func segmente(p string) []string {
	var out []string
	for _, s := range reSlashes.Split(p, -1) {
		s = norm.NFC.String(rules.JSLower(jsTrim(s)))
		parts := []string{s}
		if strings.HasPrefix(s, "inbox.") {
			parts = strings.Split(s, ".")
		}
		for _, x := range parts {
			if x != "" {
				out = append(out, x)
			}
		}
	}
	return out
}

func passt(p string, woerter []string) bool {
	for _, s := range segmente(p) {
		for _, w := range woerter {
			if strings.HasPrefix(s, w) {
				return true
			}
		}
	}
	return false
}

// IsSpamFolder wie isSpamFolder
func IsSpamFolder(p string) bool { return passt(p, spamWoerter) }

// IsTrashFolder wie isTrashFolder
func IsTrashFolder(p string) bool { return passt(p, trashWoerter) }

// IsJunkFolder: one of the two, by its usual names
func IsJunkFolder(p string) bool { return IsSpamFolder(p) || IsTrashFolder(p) }

// --- Zusammengefuehrter Ordnerbaum ueber alle Konten
// Gleiche Ordner verschiedener Konten (Gross/Klein egal, gefaltet) und gleichbedeutende Standardordner
// ("Sent", "Sent Items", "Gesendet" ...) bekommen denselben Schluessel. Schluessel = Segmente mit "/" verbunden.

type kanon struct {
	key, label string
	namen      []string
}

var kanonListe = []kanon{
	{"posteingang", "Posteingang", []string{"inbox", "posteingang"}},
	{"gesendet", "Gesendet", []string{"sent", "sent items", "sent messages", "sent mail", "gesendet", "gesendete elemente", "gesendete objekte", "gesendete nachrichten"}},
	{"papierkorb", "Papierkorb", []string{"trash", "deleted", "deleted items", "deleted messages", "papierkorb", "geloescht", "geloeschte elemente", "geloeschte objekte"}},
	{"spam", "Spam", []string{"spam", "junk", "junk e mail", "junk email", "junk mail", "unerwuenscht", "junk e mails"}},
	{"entwuerfe", "Entwürfe", []string{"drafts", "draft", "entwuerfe", "entwurf"}},
	{"archiv", "Archiv", []string{"archive", "archives", "archiv", "archiviert"}},
}

// Segment eines Ordnerpfads: Key, Label ("" = Originalschreibweise verwenden)
type FolderSegment struct{ Key, Label string }

var kanonMap = func() map[string]FolderSegment {
	m := map[string]FolderSegment{}
	for _, k := range kanonListe {
		for _, n := range k.namen {
			m[n] = FolderSegment{k.key, k.label}
		}
	}
	return m
}()

var reNichtWort = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func faltSeg(s string) string {
	f := removeMarks(norm.NFKD.String(umlautFold.Replace(rules.JSLower(s))))
	return jsTrim(reNichtWort.ReplaceAllString(f, " "))
}

// CanonSegment wie canonSegment
func CanonSegment(seg string) FolderSegment {
	f := faltSeg(seg)
	if k, ok := kanonMap[f]; ok {
		return k
	}
	key := f
	if key == "" {
		key = rules.JSLower(jsTrim(seg))
	}
	if key == "" {
		key = "_"
	}
	return FolderSegment{Key: key}
}

var (
	keyMu    sync.Mutex
	keyCache = map[string]string{}
)

// FolderKey: Schluessel eines Ordnerpfads ("INBOX/Projekte" -> "posteingang/projekte", "Sent Items" -> "gesendet").
func FolderKey(path string) string {
	keyMu.Lock()
	k, ok := keyCache[path]
	keyMu.Unlock()
	if ok {
		return k
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = CanonSegment(s).Key
	}
	k = strings.Join(segs, "/")
	keyMu.Lock()
	if len(keyCache) > 20000 {
		keyCache = map[string]string{}
	}
	keyCache[path] = k
	keyMu.Unlock()
	return k
}

// MergedAccount: Anzahl je Konto in einem zusammengefuehrten Ordner
type MergedAccount struct {
	Account string `json:"account"`
	Count   int    `json:"count"`
}

// Merged: ein zusammengefuehrter Ordner
type Merged struct {
	Key      string          `json:"key"`
	Label    string          `json:"label"`
	Count    int             `json:"count"`
	Accounts []MergedAccount `json:"accounts"`
}

// MergeFolders wie mergeFolders: Anzeigename je Segment = kanonisch oder haeufigste Schreibweise.
func MergeFolders(folders []Group) []Merged {
	type entry struct {
		m     Merged
		order []string
		accs  map[string]int
	}
	out := map[string]*entry{}
	var keysOrder []string
	type schreibweisen struct {
		order []string
		n     map[string]int
	}
	schreib := map[string]*schreibweisen{}
	for _, f := range folders {
		segs := strings.Split(f.Folder, "/")
		keys := make([]string, len(segs))
		for i, s := range segs {
			keys[i] = CanonSegment(s).Key
		}
		for i := range segs {
			pk := strings.Join(keys[:i+1], "/")
			m := schreib[pk]
			if m == nil {
				m = &schreibweisen{n: map[string]int{}}
				schreib[pk] = m
			}
			if _, ok := m.n[segs[i]]; !ok {
				m.order = append(m.order, segs[i])
			}
			m.n[segs[i]] += f.N
		}
		key := strings.Join(keys, "/")
		e := out[key]
		if e == nil {
			e = &entry{m: Merged{Key: key}, accs: map[string]int{}}
			out[key] = e
			keysOrder = append(keysOrder, key)
		}
		e.m.Count += f.N
		if _, ok := e.accs[f.Account]; !ok {
			e.order = append(e.order, f.Account)
		}
		e.accs[f.Account] += f.N
	}
	segLabel := func(pk string) string {
		last := pk[strings.LastIndex(pk, "/")+1:]
		for _, k := range kanonListe {
			if k.key == last {
				return lang.Word(k.label)
			}
		}
		best, bn, found := "", -1, false
		if m := schreib[pk]; m != nil {
			for _, s := range m.order {
				n := m.n[s]
				if n > bn || (n == bn && s < best) { // s < best wie in JavaScript (UTF-16-Reihenfolge)
					best, bn, found = s, n, true
				}
			}
		}
		if !found {
			return last
		}
		return best
	}
	res := make([]Merged, 0, len(out))
	for _, key := range keysOrder {
		e := out[key]
		keys := strings.Split(key, "/")
		labels := make([]string, len(keys))
		for i := range keys {
			labels[i] = segLabel(strings.Join(keys[:i+1], "/"))
		}
		e.m.Label = strings.Join(labels, "/")
		e.m.Accounts = make([]MergedAccount, 0, len(e.order))
		for _, a := range e.order {
			e.m.Accounts = append(e.m.Accounts, MergedAccount{a, e.accs[a]})
		}
		sort.SliceStable(e.m.Accounts, func(a, b int) bool { return localeCompare(e.m.Accounts[a].Account, e.m.Accounts[b].Account) < 0 })
		res = append(res, e.m)
	}
	sort.SliceStable(res, func(a, b int) bool { return localeCompare(res[a].Key, res[b].Key) < 0 })
	return res
}

// localeCompare wie String.prototype.localeCompare (ICU, Standardsortierung) ueber golang.org/x/text/collate
var (
	collMu sync.Mutex
	coll   = collate.New(language.Und)
)

func localeCompare(a, b string) int {
	collMu.Lock()
	defer collMu.Unlock()
	return coll.CompareString(a, b)
}
