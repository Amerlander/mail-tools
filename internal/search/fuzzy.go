package search

import (
	"math"
	"math/bits"
	"sort"
	"strings"
	"unicode/utf16"
)

// Unscharfe Suche ueber Betreff, Absender, Empfaenger, Ordner und Dateinamen im Speicher, in Stufen auf Wortebene, wie
// packages/search/src/fuzzy.js:
//   1 exaktes Wort, 2 Wortanfang, 3 Teilstring im Wort, 4 Tippfehler (Damerau-Levenshtein 1),
//   5 Tippfehler (Abstand 2, nur ab 8 Zeichen), 6 strenge Teilfolge (fuzzysort, verstreute Buchstaben).
// Ein Treffer bekommt pro Anfragewort die beste Stufe; die Stufe des Treffers ist die schlechteste davon.
// Vokabular und Wort->Mail-Listen werden einmal pro Index-Stand gebaut (BuildTargets).

const (
	StufeExakt   = 1
	StufePraefix = 2
	StufeTeil    = 3
	StufeTipp1   = 4
	StufeTipp2   = 5
	StufeFolge   = 6
)

// Felder: Rang (kleiner = wichtiger) und Gewicht fuer die Reihenfolge innerhalb einer Stufe (wie die bm25-Gewichte)
const (
	feldS = iota // Betreff
	feldF        // Absender
	feldD        // Dateinamen der Anhaenge
	feldB        // Mailtext
	feldR        // Empfaenger
	feldO        // Ordner
)

var (
	feldKey  = [6]string{"s", "f", "d", "b", "r", "o"}
	gewicht  = [6]float64{5, 3, 2, 1, 1, 0.5}
	postFeld = [5]uint8{feldS, feldF, feldR, feldO, feldD} // Kodierung in den Wortlisten (3 Bit)
)

const (
	kein      = 255
	tippMax   = 10   // Kandidatenwoerter je Anfragewort und Tippfehler-Abstand
	folgeMax  = 10   // Kandidatenwoerter je Anfragewort fuer die Teilfolge-Stufe
	empfMax   = 2000 // Zeichen der Empfaengerliste, die ins Vokabular gehen
	wortMax   = 48
	p20       = 1 << 20
	stundeMax = p20 - 1 // reicht bis 2089
)

// DocRow ist eine Zeile aus docs (ohne Empfaenger und Dateinamen, die nur ins Vokabular gehen)
type DocRow struct {
	ID         int64
	Account    string
	Folder     string
	Subject    string
	SenderName string
	SenderAddr string
	Recipients string
	Files      string // names of the attachments
	DateTs     *int64
	HasAtt     int64
	Spam       int64
	Trash      int64
}

type gruppe struct{ account, folder string }

// Targets: Vokabular aus Woertern (gefaltet) mit Wort->Mail-Listen (Mail-Nummer * 8 + Feld).
type Targets struct {
	rows     []*DocRow
	n        int
	idx      []int32 // Mail-id -> Nummer
	gid      []int32 // Nummer -> Gruppe (Konto + Ordner)
	gruppen  []gruppe
	stunde   []int32
	words    []string
	coll     []string
	w16, c16 [][]uint16
	masks    []uint32
	cmasks   []uint32
	post     [][]int32
	prepared []*prepared
	cache    map[string][]kandidat
}

// BuildTargets wie buildTargets: Zeilen in der Reihenfolge der Datenbank
func BuildTargets(rows []*DocRow) *Targets {
	n := len(rows)
	var maxID int64
	for _, r := range rows {
		if r.ID > maxID {
			maxID = r.ID
		}
	}
	T := &Targets{rows: rows, n: n, idx: make([]int32, maxID+1), gid: make([]int32, n), stunde: make([]int32, n), cache: map[string][]kandidat{}}
	for i := range T.idx {
		T.idx[i] = -1
	}
	wordID := map[string]int{}
	var lists [][]int32
	add := func(ws []string, doc, feld int) {
		code := int32(doc*8 + feld)
		for _, w := range ws {
			if jsLen(w) > wortMax {
				continue
			}
			id, ok := wordID[w]
			if !ok {
				id = len(T.words)
				wordID[w] = id
				T.words = append(T.words, w)
				lists = append(lists, nil)
			}
			l := lists[id]
			if len(l) > 0 && l[len(l)-1] == code {
				continue
			}
			lists[id] = append(l, code)
		}
	}
	gruppeVon := map[gruppe]int32{}
	ordnerWorte := map[string][]string{}
	for i, r := range rows {
		T.idx[r.ID] = int32(i)
		gk := gruppe{r.Account, r.Folder}
		g, ok := gruppeVon[gk]
		if !ok {
			g = int32(len(T.gruppen))
			gruppeVon[gk] = g
			T.gruppen = append(T.gruppen, gk)
		}
		T.gid[i] = g
		var ts int64
		if r.DateTs != nil {
			ts = *r.DateTs
		}
		h := math.Floor(float64(ts) / 3_600_000)
		T.stunde[i] = int32(math.Max(0, math.Min(stundeMax, h)))
		if r.Subject != "" {
			add(Words(Fold(r.Subject)), i, 0)
		}
		add(Words(Fold(r.SenderName+" "+r.SenderAddr)), i, 1)
		if r.Recipients != "" {
			add(Words(Fold(cutUTF16(r.Recipients, empfMax))), i, 2)
		}
		ow, ok := ordnerWorte[r.Folder]
		if !ok {
			ow = Words(Fold(r.Folder))
			ordnerWorte[r.Folder] = ow
		}
		add(ow, i, 3)
		if r.Files != "" {
			add(Words(Fold(r.Files)), i, 4)
		}
		r.Recipients, r.Files = "", "" // nur fuers Vokabular gebraucht
	}
	nw := len(T.words)
	T.post = lists
	T.coll = make([]string, nw)
	T.w16 = make([][]uint16, nw)
	T.c16 = make([][]uint16, nw)
	T.masks = make([]uint32, nw)
	T.cmasks = make([]uint32, nw)
	T.prepared = make([]*prepared, nw)
	for i, w := range T.words {
		T.coll[i] = Collapse(w)
		T.w16[i] = utf16.Encode([]rune(w))
		T.masks[i] = maske(T.w16[i])
		if T.coll[i] == w {
			T.c16[i], T.cmasks[i] = T.w16[i], T.masks[i]
		} else {
			T.c16[i] = utf16.Encode([]rune(T.coll[i]))
			T.cmasks[i] = maske(T.c16[i])
		}
		T.prepared[i] = prepareTarget(i, w)
	}
	return T
}

func maske(w []uint16) uint32 {
	var m uint32
	for _, c := range w {
		m |= 1 << (c & 31)
	}
	return m
}

// EditDistance: Damerau-Levenshtein (Variante "optimal string alignment") ueber UTF-16-Einheiten mit Abbruch:
// liefert max+1, sobald der Abstand groesser ist.
func EditDistance(a, b string, max int) int {
	return editDistance16(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)), max)
}

func editDistance16(a, b []uint16, max int) int {
	la, lb := len(a), len(b)
	if la-lb > max || lb-la > max {
		return max + 1
	}
	if la > wortMax || lb > wortMax {
		return max + 1
	}
	var B0, B1, B2 [wortMax + 2]int
	pp, p, c := &B0, &B1, &B2
	for j := 0; j <= lb; j++ {
		p[j] = j
	}
	for i := 1; i <= la; i++ {
		c[0] = i
		min := i
		ai := a[i-1]
		for j := 1; j <= lb; j++ {
			bj := b[j-1]
			v := p[j-1]
			if ai != bj {
				v++
			}
			if p[j]+1 < v {
				v = p[j] + 1
			}
			if c[j-1]+1 < v {
				v = c[j-1] + 1
			}
			if i > 1 && j > 1 && ai == b[j-2] && a[i-2] == bj && pp[j-2]+1 < v {
				v = pp[j-2] + 1
			}
			c[j] = v
			if v < min {
				min = v
			}
		}
		if min > max {
			return max + 1
		}
		pp, p, c = p, c, pp
	}
	return p[lb]
}

// StrengeFolge: mindestens 60 % der Zeichen am Stueck und alle in einem Fenster von hoechstens 1,5 x Anfragelaenge.
func StrengeFolge(indexes []int, n int) bool {
	if len(indexes) < n || n < 1 {
		return false
	}
	lauf, best := 1, 1
	for i := 1; i < n; i++ {
		if indexes[i] == indexes[i-1]+1 {
			lauf++
		} else {
			lauf = 1
		}
		if lauf > best {
			best = lauf
		}
	}
	return best >= int(math.Ceil(float64(n)*0.6)) && indexes[n-1]-indexes[0]+1 <= int(math.Floor(float64(n)*1.5))
}

type kandidat struct{ id, stufe int }

// kandidaten wie kandidaten(T, w, { folge }): je Vokabelwort die beste Stufe, zwischengespeichert
func (T *Targets) kandidaten(w string, folge bool) []kandidat {
	key := "0" + w
	if folge {
		key = "1" + w
	}
	if c, ok := T.cache[key]; ok {
		return c
	}
	w16 := utf16.Encode([]rune(w))
	L := len(w16)
	cw := Collapse(w)
	cw16 := w16
	if cw != w {
		cw16 = utf16.Encode([]rune(cw))
	}
	mw := maske(w16)
	mcw := mw
	if cw != w {
		mcw = maske(cw16)
	}
	out := []kandidat{}
	type tippT struct{ id, d int }
	var tipp []tippT
	maxD := 0
	if L >= 8 {
		maxD = 2
	} else if L >= 4 {
		maxD = 1
	}
	mx := 2 * maxD // jede Aenderung schaltet hoechstens 2 Bits der Zeichenmaske um
	gefunden := make([]bool, len(T.words))
	abs := func(x int) int {
		if x < 0 {
			return -x
		}
		return x
	}
	for i, v := range T.words {
		cv := T.coll[i]
		stufe := 0
		switch {
		case v == w || cv == cw:
			stufe = StufeExakt
		case L >= 2 && (strings.HasPrefix(v, w) || strings.HasPrefix(cv, cw)):
			stufe = StufePraefix
		case L >= 3 && (strings.Contains(v, w) || strings.Contains(cv, cw)):
			stufe = StufeTeil
		}
		if stufe != 0 {
			out = append(out, kandidat{i, stufe})
			gefunden[i] = true
			continue
		}
		if maxD == 0 {
			continue
		}
		d := maxD + 1
		if abs(len(T.w16[i])-L) <= maxD && bits.OnesCount32(T.masks[i]^mw) <= mx {
			d = editDistance16(w16, T.w16[i], maxD)
		}
		if d > 1 && (cv != v || cw != w) && abs(len(T.c16[i])-len(cw16)) <= maxD && bits.OnesCount32(T.cmasks[i]^mcw) <= mx {
			if d2 := editDistance16(cw16, T.c16[i], maxD); d2 < d {
				d = d2
			}
		}
		if d <= maxD {
			tipp = append(tipp, tippT{i, d})
		}
	}
	// Tippfehler: je Abstand hoechstens tippMax Woerter, haeufige zuerst
	for _, d := range []int{1, 2} {
		var l []tippT
		for _, x := range tipp {
			if x.d == d {
				l = append(l, x)
			}
		}
		sort.SliceStable(l, func(a, b int) bool { return len(T.post[l[a].id]) > len(T.post[l[b].id]) })
		if len(l) > tippMax {
			l = l[:tippMax]
		}
		for _, x := range l {
			s := StufeTipp1
			if d == 2 {
				s = StufeTipp2
			}
			out = append(out, kandidat{x.id, s})
			gefunden[x.id] = true
		}
	}
	// Teilfolge (verstreute Buchstaben) nur streng und nur ab 3 Zeichen, innerhalb eines Wortes, mit fuzzysort
	if folge && L >= 3 {
		k := 0
		for _, r := range fuzzyGo(w, T.prepared, 200, -20000) {
			if k >= folgeMax {
				break
			}
			if gefunden[r.i] || !StrengeFolge(r.indexes, L) {
				continue
			}
			out = append(out, kandidat{r.i, StufeFolge})
			k++
		}
	}
	if len(T.cache) > 300 {
		T.cache = map[string][]kandidat{}
	}
	T.cache[key] = out
	return out
}

// ExtraHits: Zusatztreffer im Mailtext (Feld b) fuer eine Stufe
type ExtraHits struct {
	Stufe int
	IDs   []int64
}

// FuzzyOptions wie die Optionen von fuzzySearch
type FuzzyOptions struct {
	Filter func(*DocRow) bool                // Spam, Zeitraum, Ausschluss
	Scope  func(account, folder string) bool // Konto/Ordner fuer die Liste; die Facetten zaehlen ohne
	// Extra(k, bisStufe): Zusatztreffer fuer Wort k im Mailtext (z. B. aus FTS5), nur Stufen <= bisStufe noetig
	Extra   func(k, bis int) []ExtraHits
	Limit   int  // Standard 2000
	NoFolge bool // ohne Teilfolge-Stufe
}

// FuzzyResult ist ein Treffer der unscharfen Suche
type FuzzyResult struct {
	Row    *DocRow
	Stufe  int
	Felder []string
}

// Group: Treffer je Konto und Ordner
type Group struct {
	Account string `json:"account"`
	Folder  string `json:"folder"`
	N       int    `json:"n"`
}

// FuzzyOut wie die Rueckgabe von fuzzySearch
type FuzzyOut struct {
	Total   int
	Results []FuzzyResult
	Groups  []Group
	Woerter map[string]bool // getroffene Vokabelwoerter
	Partial bool            // Mailtext uebersprungen, Total/Groups sind Untergrenzen
}

type wortCodes struct {
	codes   []uint8
	touched []int32
}

// FuzzySearch wie fuzzySearch: ws sind gefaltete Anfragewoerter (UND-verknuepft). Reihenfolge: Stufe (schlechteste
// Wortstufe), dann Feldgewicht (Betreff 5, Absender 3, Dateiname 2, Text/Empfaenger 1, Ordner 0,5), dann neuere zuerst.
func FuzzySearch(qWords []string, T *Targets, o FuzzyOptions) FuzzyOut {
	limit := o.Limit
	if limit == 0 {
		limit = 2000
	}
	var ws []string
	for _, w := range qWords {
		if w != "" {
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 || T.n == 0 {
		return FuzzyOut{Results: []FuzzyResult{}, Groups: []Group{}, Woerter: map[string]bool{}}
	}
	n := T.n
	woerter := map[string]bool{}
	per := make([]*wortCodes, len(ws))
	for k, w := range ws {
		x := &wortCodes{codes: make([]uint8, n)}
		for i := range x.codes {
			x.codes[i] = kein
		}
		for _, c := range T.kandidaten(w, !o.NoFolge) {
			woerter[T.words[c.id]] = true
			basis := uint8(c.stufe * 8)
			for _, pc := range T.post[c.id] {
				doc := pc >> 3
				code := basis + postFeld[pc&7]
				alt := x.codes[doc]
				if alt == kein {
					x.touched = append(x.touched, doc)
				}
				if code < alt {
					x.codes[doc] = code
				}
			}
		}
		per[k] = x
	}
	gScope := make([]int8, len(T.gruppen)) // 0 unbekannt, 1 ja, -1 nein
	imScope := func(doc int32) bool {
		if o.Scope == nil {
			return true
		}
		g := T.gid[doc]
		if gScope[g] == 0 {
			if o.Scope(T.gruppen[g].account, T.gruppen[g].folder) {
				gScope[g] = 1
			} else {
				gScope[g] = -1
			}
		}
		return gScope[g] > 0
	}
	kleinste := func() *wortCodes {
		f := per[0]
		for _, x := range per {
			if len(x.touched) < len(f.touched) {
				f = x
			}
		}
		return f
	}
	// Mailtext (Extra) nur abfragen, wenn er die Liste veraendern kann: Gibt es schon >= limit Mails, in denen jedes
	// Wort exakt (bzw. exakt/Wortanfang) im Betreff steht, kommen Text-Treffer nicht mehr nach vorn.
	textBis := 0
	if o.Extra != nil {
		textBis = StufePraefix
		f := kleinste()
		c1, c2 := 0, 0
		for t := 0; t < len(f.touched) && c1 < limit; t++ {
			doc := f.touched[t]
			best, gut := true, true
			for _, x := range per {
				c := x.codes[doc]
				if c != StufeExakt*8+feldS {
					best = false
				}
				if c != StufeExakt*8+feldS && c != StufePraefix*8+feldS {
					gut = false
					break
				}
			}
			if !gut || (o.Filter != nil && !o.Filter(T.rows[doc])) || !imScope(doc) {
				continue
			}
			c2++
			if best {
				c1++
			}
		}
		switch {
		case c1 >= limit:
			textBis = 0
		case c2 >= limit:
			textBis = StufeExakt
		}
	}
	for k := 0; textBis != 0 && k < len(ws); k++ {
		x := per[k]
		for _, e := range o.Extra(k, textBis) {
			if e.Stufe > textBis {
				continue
			}
			code := uint8(e.Stufe*8 + feldB)
			for _, id := range e.IDs {
				if id < 0 || id >= int64(len(T.idx)) || T.idx[id] < 0 {
					continue
				}
				doc := T.idx[id]
				alt := x.codes[doc]
				if alt == kein {
					x.touched = append(x.touched, doc)
				}
				if code < alt {
					x.codes[doc] = code
				}
			}
		}
	}
	partial := o.Extra != nil && textBis < StufePraefix
	// die kleinste Liste treibt die UND-Verknuepfung
	fuehrend := kleinste()
	gZahl := make([]int, len(T.gruppen))
	type keyT struct {
		k   uint64
		doc int32
	}
	keys := make([]keyT, 0, len(fuehrend.touched))
	for _, doc := range fuehrend.touched {
		stufe := 0
		score := 0.0
		ok := true
		for _, x := range per {
			c := x.codes[doc]
			if c == kein {
				ok = false
				break
			}
			if int(c>>3) > stufe {
				stufe = int(c >> 3)
			}
			score += gewicht[c&7]
		}
		if !ok || (o.Filter != nil && !o.Filter(T.rows[doc])) {
			continue
		}
		gZahl[T.gid[doc]]++
		if !imScope(doc) {
			continue
		}
		vorn := uint64(stufe*1024 + (1023 - int(math.Min(1023, math.Round(score*2)))))
		keys = append(keys, keyT{vorn*p20 + uint64(stundeMax-T.stunde[doc]), doc})
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].k != keys[b].k {
			return keys[a].k < keys[b].k
		}
		return keys[a].doc < keys[b].doc
	})
	results := []FuzzyResult{}
	for i := 0; i < len(keys) && i < limit; i++ {
		doc := keys[i].doc
		var felder []string
		seen := map[string]bool{}
		stufe := 0
		for _, x := range per {
			c := x.codes[doc]
			if f := feldKey[c&7]; !seen[f] {
				seen[f] = true
				felder = append(felder, f)
			}
			if int(c>>3) > stufe {
				stufe = int(c >> 3)
			}
		}
		results = append(results, FuzzyResult{T.rows[doc], stufe, felder})
	}
	groups := []Group{}
	for g, z := range gZahl {
		if z > 0 {
			groups = append(groups, Group{T.gruppen[g].account, T.gruppen[g].folder, z})
		}
	}
	return FuzzyOut{Total: len(keys), Results: results, Groups: groups, Woerter: woerter, Partial: partial}
}

// WordMatcher: Hervorhebung ganzer Woerter, das gefaltete Wort ist eines der getroffenen Vokabelwoerter (oder basis trifft).
func WordMatcher(woerter map[string]bool, basis Matcher) Matcher {
	if len(woerter) == 0 {
		return basis
	}
	cache := map[string]bool{}
	return func(word string) bool {
		if r, ok := cache[word]; ok {
			return r
		}
		r := woerter[Fold(word)] || basis != nil && basis(word)
		if len(cache) < 5000 {
			cache[word] = r
		}
		return r
	}
}
