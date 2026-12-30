package jsonx

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Erwartete Werte in testdata/node.json: einmal mit Node erzeugt (JSON.stringify(JSON.parse(text), null, 2),
// Number(v), String(v)), bevor die Node-Fassung entfernt wurde. Reihenfolge wie texts und numberInputs.
type nodeWerte struct {
	Stringify []string   `json:"stringify"`
	Number    []*float64 `json:"number"` // NaN und Unendlich als null
	String    []string   `json:"string"`
}

func loadNodeWerte(t *testing.T) nodeWerte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "node.json"))
	if err != nil {
		t.Fatal(err)
	}
	var w nodeWerte
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	if len(w.Stringify) != len(texts) || len(w.Number) != len(numberInputs) || len(w.String) != len(numberInputs) {
		t.Fatal("testdata/node.json passt nicht zu texts und numberInputs")
	}
	return w
}

var texts = []string{
	`{}`, `[]`, `{"a":[]}`, `{"b":1,"a":2,"10":3,"2":4,"01":5,"-1":6,"4294967295":7,"4294967294":8}`,
	`{"a":1,"a":2,"b":3}`,
	`["ä", "%u00e4", "%u2028%u2029", "%"%%%/", "%b%f%n%r%t%u0001%u001f%u007f", "😀", "%ud83d%ude00", "<>&"]`,
	`["ä", "%u00e4", "%u2028%u2029", "\"\%/", "\b\f\n\r\t%u0001%u001f%u007f", "😀", "%ud83d%ude00", "<>&"]`,
	`{"x":{"y":{"z":[true,false,null,{"k":"v"}]}}}`,
	`"nur Text"`, `42`, `null`,
}

var numberInputs = []any{"", " 993 ", "0x3E1", "0o17", "0b101", "1e3", ".5", "5.", "+7", "-0", "abc", "Infinity", "-Infinity", "inf",
	"1_000", "0x", "12px", string(rune(0xA0)) + " 42 " + string(rune(0xFEFF)), true, false, nil, 993.0, 993.5, []any{}, []any{"7"}, []any{1.0, 2.0}, map[string]any{}}

func TestStringifyWieNode(t *testing.T) {
	w := loadNodeWerte(t)
	for i, s := range texts {
		want := w.Stringify[i]
		v, err := Parse([]byte(esc(s)))
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		got, err := Marshal(v, "  ")
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s\n  Node: %s\n  Go:   %s", s, want, got)
		}
	}
}

func TestStringUndNumberWieNode(t *testing.T) {
	w := loadNodeWerte(t)
	for i, in := range numberInputs {
		var v any = in
		if m, ok := in.(map[string]any); ok && len(m) == 0 {
			v = NewObject()
		}
		n := ToNumber(v)
		if want := w.Number[i]; math.IsNaN(n) || math.IsInf(n, 0) {
			if want != nil {
				t.Errorf("Number(%#v): Node %v, Go %v", in, *want, n)
			}
		} else if want == nil || *want != n {
			t.Errorf("Number(%#v): Node %v, Go %v", in, want, n)
		}
		if s := String(v); s != w.String[i] {
			t.Errorf("String(%#v): Node %q, Go %q", in, w.String[i], s)
		}
	}
}

func TestObjectReihenfolge(t *testing.T) {
	o := NewObject().Set("b", 1.0).Set("a", 2.0).Set("1", 3.0)
	o.Set("b", 4.0)
	o.Delete("a")
	got, _ := Marshal(o, "")
	if string(got) != `{"1":3,"b":4}` {
		t.Errorf("%s", got)
	}
}

// esc setzt die JSON-Maskierungen ein: %u = Backslash-u, %" %% %/ %b %f %n %r %t entsprechend. Im Quelltext so
// geschrieben, damit kein Werkzeug sie unterwegs in Zeichen umwandelt.
func esc(s string) string {
	bs := string(rune(92))
	return strings.NewReplacer("%%", bs+bs, "%u", bs+"u", `%"`, bs+`"`, "%/", bs+"/", "%b", bs+"b", "%f", bs+"f",
		"%n", bs+"n", "%r", bs+"r", "%t", bs+"t").Replace(s)
}
