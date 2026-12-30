package rules

import (
	"encoding/json"
	"strings"
	"testing"

	"mail-tools/internal/nodegold"
)

// Vergleiche mit der Node-Engine (engine.js der Node-Fassung), festgehaltene Ergebnisse in testdata/node-*.json.
// Bis zum Umschalten liefen hier auch die Regelliste und die Treffer aller Fixtures gegen Node; die haengen an den
// Regeln und lassen sich nicht festhalten.

const engineMjs = "internal/rules/testdata/engine.mjs"

// Texte fuer die Faltung: Sonderfaelle (bis zum Umschalten dazu die Texte aller Fixtures)
var foldSamples = []string{
	"RUECKERSTATTUNGS\u00adQUOTE\n30 Tage\nGeld-zurück-\u200bGarantie *fett*",
	"  Größe\u00a0 Ä-Ö  \t\r\n", "a\u0308o\u0308u\u0308 A\u0308", "ΟΔΟΣ ΣΑ ΣΣ Σ. aΣb", "İstanbul ẞ", "x\u2028y\u2029z\u3000w\u205fv",
	"Strich\u2010\u2011\u2012\u2013\u2014\u2015\u2212-ende", "\u2060\u2061\u2062\u2063\u2064\ufeff\u200c\u200d\u200e\u200f",
	strings.Repeat("ab ", 7000) + "Ende", strings.Repeat("x", BodyMaxChars-1) + "😀y", "Ǆemal ǅ ǆ Ⅻ ⓐ Ⓐ",
}

func TestCompareFold(t *testing.T) {
	out := nodegold.Call(t, "testdata/node-fold.json", engineMjs, nodegold.F("fold", foldSamples))
	var node [][2]string
	if err := json.Unmarshal(out[0].Value, &node); err != nil {
		t.Fatal(err)
	}
	for i, s := range foldSamples {
		// Ein Ersatzzeichen, das in JavaScript nach der Kappung allein stehen bleibt, gibt es in Go nicht
		want := node[i]
		want[0], want[1] = strings.TrimSuffix(want[0], "�"), strings.TrimSuffix(want[1], "�")
		if got := BodyPlain(s); got != want[0] {
			t.Errorf("BodyPlain(%.60q)\n  Node: %.200q\n  Go:   %.200q", s, want[0], got)
		}
		if got := FoldText(s); got != want[1] {
			t.Errorf("FoldText(%.60q)\n  Node: %.200q\n  Go:   %.200q", s, want[1], got)
		}
	}
}

// nodeFehlerfaelle: so viele Faelle aus fehlerfaelle sind mit Node festgehalten.
const nodeFehlerfaelle = 24

func deref(s *string) string {
	if s == nil {
		return "(keine)"
	}
	return *s
}

// Fehlermeldungen beim Laden: wie in Node. Bei einer kaputten Regex unterscheidet sich nur die Erklaerung
// am Ende (Meldung von V8 bzw. regexp2).
func TestCompareErrors(t *testing.T) {
	var files []any
	for _, f := range fehlerfaelle[:nodeFehlerfaelle] {
		var v any
		json.Unmarshal([]byte(f.data), &v)
		files = append(files, v)
	}
	out := nodegold.Call(t, "testdata/node-errors.json", engineMjs, nodegold.F("compileErrors", files))
	var node []*string
	if err := json.Unmarshal(out[0].Value, &node); err != nil {
		t.Fatal(err)
	}
	for i, f := range fehlerfaelle {
		_, err := CompileFile(parse(t, f.data), "common/99-test.json", testFolders)
		if node[i] == nil || err == nil {
			t.Errorf("%s: Node %v, Go %v", f.name, deref(node[i]), err)
			continue
		}
		want, got := *node[i], err.Error()
		if strings.Contains(want, "kaputte Regex") {
			want, got = want[:strings.Index(want, "kaputte Regex")], got[:strings.Index(got, "kaputte Regex")]
		}
		if strings.Contains(want, "unbekannter Matcher") || strings.Contains(want, "unbekannter Schluessel") { // there are more of them now
			want, _, _ = strings.Cut(want, " (erlaubt")
			got, _, _ = strings.Cut(got, " (erlaubt")
		}
		if want != got {
			t.Errorf("%s\n  Node: %s\n  Go:   %s", f.name, want, got)
		}
	}
}
