package search

import (
	"unicode/utf16"

	"mail-tools/internal/rules"
)

// Nachbau des Teils vom fuzzysort-Fork (github:Amerlander/fuzzysort#e6265d9), den die Teilfolge-Stufe nutzt:
// fuzzysort.prepare und fuzzysort.go(search, prepared, { limit, threshold, allowTypo: false }), also
// algorithmNoTypo samt Rangfolge ueber dieselbe Prioritaetswarteschlange (gleiche Reihenfolge bei Gleichstand).

// prepared wie fuzzysort.prepare(target): Zeichen als UTF-16-Einheiten, kleingeschrieben
type prepared struct {
	i       int // Nummer des Vokabelworts
	target  []uint16
	lower   []uint16
	nextBeg []int // _nextBeginningIndexes, beim ersten Gebrauch berechnet
	score   int
	indexes []int
}

// lowerCodes wie prepareLowerCodes: str.toLowerCase(), so viele Einheiten wie str lang ist (-1 = undefined)
func lowerCodes(s []uint16) []uint16 {
	lower := utf16.Encode([]rune(rules.JSLower(string(utf16.Decode(s)))))
	out := make([]uint16, len(s))
	for i := range out {
		if i < len(lower) {
			out[i] = lower[i]
		} else {
			out[i] = 0xFFFF // undefined: trifft nie (Suchzeichen sind kleingeschriebene Buchstaben/Ziffern)
		}
	}
	return out
}

func prepareTarget(i int, word string) *prepared {
	t := utf16.Encode([]rune(word))
	return &prepared{i: i, target: t, lower: lowerCodes(t)}
}

// beginningIndexes wie prepareBeginningIndexes
func beginningIndexes(target []uint16) []int {
	var out []int
	wasUpper, wasAlnum := false, false
	for i, c := range target {
		isUpper := c >= 65 && c <= 90
		isAlnum := isUpper || c >= 97 && c <= 122 || c >= 48 && c <= 57
		if isUpper && !wasUpper || !wasAlnum || !isAlnum {
			out = append(out, i)
		}
		wasUpper, wasAlnum = isUpper, isAlnum
	}
	return out
}

// nextBeginningIndexes wie prepareNextBeginningIndexes
func nextBeginningIndexes(target []uint16) []int {
	n := len(target)
	beg := beginningIndexes(target)
	at := func(k int) int { // undefined = -1
		if k < len(beg) {
			return beg[k]
		}
		return -1
	}
	out := make([]int, n)
	last, k := at(0), 0
	for i := 0; i < n; i++ {
		if last >= 0 && last > i {
			out[i] = last
		} else {
			k++
			last = at(k)
			if last < 0 {
				out[i] = n
			} else {
				out[i] = last
			}
		}
	}
	return out
}

// algorithmNoTypo; false = kein Treffer (null)
func algorithmNoTypo(search []uint16, p *prepared, simple, strict []int) bool {
	tl := p.lower
	searchLen, targetLen := len(search), len(tl)
	searchI, targetI, simpleLen := 0, 0, 0
	code := search[0]
	for {
		if targetI < targetLen && code == tl[targetI] {
			simple[simpleLen] = targetI
			simpleLen++
			searchI++
			if searchI == searchLen {
				break
			}
			code = search[searchI]
		}
		targetI++
		if targetI >= targetLen {
			return false
		}
	}

	searchI = 0
	successStrict := false
	strictLen := 0
	if p.nextBeg == nil {
		p.nextBeg = nextBeginningIndexes(p.target)
	}
	next := p.nextBeg
	if simple[0] == 0 {
		targetI = 0
	} else {
		targetI = next[simple[0]-1]
	}
	if targetI != targetLen {
		for {
			if targetI >= targetLen {
				if searchI <= 0 {
					break
				}
				searchI--
				strictLen--
				targetI = next[strict[strictLen]]
			} else if search[searchI] == tl[targetI] {
				strict[strictLen] = targetI
				strictLen++
				searchI++
				if searchI == searchLen {
					successStrict = true
					break
				}
				targetI++
			} else {
				targetI = next[targetI]
			}
		}
	}

	best, bestLen := simple, simpleLen
	if successStrict {
		best, bestLen = strict, strictLen
	}
	score, last := 0, -1
	for i := 0; i < searchLen; i++ {
		t := best[i]
		if last != t-1 {
			score -= t
		}
		last = t
	}
	if !successStrict {
		score *= 1000
	}
	score -= targetLen - searchLen
	p.score = score
	p.indexes = append([]int(nil), best[:bestLen]...)
	return true
}

// fuzzyGo wie fuzzysort.go(search, targets, { limit, threshold, allowTypo: false }): Ergebnisse nach score absteigend
func fuzzyGo(search string, targets []*prepared, limit, threshold int) []*prepared {
	if search == "" {
		return nil
	}
	s := lowerCodes(utf16.Encode([]rune(search)))
	simple := make([]int, len(s)+1)
	strict := make([]int, len(s)+1)
	var q heap
	n := 0
	for i := len(targets) - 1; i >= 0; i-- {
		t := targets[i]
		if t == nil || !algorithmNoTypo(s, t, simple, strict) || t.score < threshold {
			continue
		}
		if n < limit {
			q.add(t)
			n++
		} else if t.score > q.peek().score {
			q.replaceTop(t)
		}
	}
	out := make([]*prepared, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = q.poll()
	}
	return out
}

// heap: die "gehackte" FastPriorityQueue aus fuzzysort (Minimum oben), Schritt fuer Schritt nachgebaut
type heap struct{ r []*prepared }

func (h *heap) siftDown() {
	o := len(h.r)
	e, n := 0, h.r[0]
	for c := 1; c < o; {
		f := c + 1
		e = c
		if f < o && h.r[f].score < h.r[c].score {
			e = f
		}
		h.r[(e-1)>>1] = h.r[e]
		c = 1 + (e << 1)
	}
	for a := (e - 1) >> 1; e > 0 && n.score < h.r[a].score; a = (e - 1) >> 1 {
		h.r[e] = h.r[a]
		e = a
	}
	h.r[e] = n
}

func (h *heap) add(x *prepared) {
	n := len(h.r)
	h.r = append(h.r, x)
	for c := (n - 1) >> 1; n > 0 && x.score < h.r[c].score; c = (n - 1) >> 1 {
		h.r[n] = h.r[c]
		n = c
	}
	h.r[n] = x
}

func (h *heap) poll() *prepared {
	e := h.r[0]
	last := len(h.r) - 1
	h.r[0] = h.r[last]
	h.r = h.r[:last]
	if last > 0 {
		h.siftDown()
	}
	return e
}

func (h *heap) peek() *prepared { return h.r[0] }

func (h *heap) replaceTop(x *prepared) {
	h.r[0] = x
	h.siftDown()
}
