// Package nodegold haelt fuer Vergleichstests die Ergebnisse der frueheren Node-Fassung fest. Bis zum Umschalten
// auf Go riefen diese Tests Node mit derselben Eingabe auf (Paket nodecmp); fuer Aufrufe mit festen Eingaben sind
// Aufrufe und Ergebnisse in einer Datei unter testdata/ festgehalten, und Go muss weiter dasselbe liefern.
//
// Node gibt es im Repository nicht mehr, die Werte lassen sich also nicht neu erzeugen. Aendert ein Test seine
// Eingaben, schlaegt Call fehl; neue Faelle gehoeren in einen gewoehnlichen Test mit erwartetem Wert.
package nodegold

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Windows has none of its own
)

// InBerlin sets the time zone in which Node's results were taken, for this test: a date without a zone is read as local time.
func InBerlin(t testing.TB) {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	was := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = was })
}

// Fn ist ein Aufruf einer Funktion des Node-Moduls.
type Fn struct {
	Name string
	Args []any
}

func F(name string, args ...any) Fn { return Fn{name, args} }

// Result ist das Ergebnis eines Aufrufs: Value (JSON) oder Error (Meldung) mit Field.
type Result struct {
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
	Field string          `json:"field,omitempty"`
}

type call struct {
	Fn   string `json:"fn"`
	Args []any  `json:"args"`
}

type file struct {
	Module  string   `json:"module"`
	Calls   []call   `json:"calls"`
	Results []Result `json:"results"`
}

func calls(fns []Fn) []call {
	var out []call
	for _, f := range fns {
		args := f.Args
		if args == nil {
			args = []any{}
		}
		out = append(out, call{f.Name, args})
	}
	return out
}

// Call liefert die festgehaltenen Node-Ergebnisse der Aufrufe aus golden (Pfad relativ zum Paketordner). Die
// Aufrufe muessen dieselben sein wie beim Festhalten (module ist das Node-Modul von damals).
func Call(t testing.TB, golden, module string, fns ...Fn) []Result {
	t.Helper()
	want := calls(fns)
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", golden, err)
	}
	if f.Module != module || !reflect.DeepEqual(normalize(t, f.Calls), normalize(t, want)) || len(f.Results) != len(want) {
		t.Fatalf("%s: die Aufrufe weichen von den festgehaltenen ab (Node-Werte lassen sich nicht neu erzeugen)", golden)
	}
	return f.Results
}

// Equal vergleicht zwei Werte als JSON (Go-Werte werden mit encoding/json umgewandelt, Reihenfolge der
// Schluessel egal) und meldet beide bei Abweichung.
func Equal(t testing.TB, what string, node, goValue any) bool {
	t.Helper()
	a, b := normalize(t, node), normalize(t, goValue)
	if reflect.DeepEqual(a, b) {
		return true
	}
	t.Errorf("%s weicht ab:\n  Node: %s\n  Go:   %s", what, show(a), show(b))
	return false
}

func normalize(t testing.TB, v any) any {
	t.Helper()
	var raw []byte
	switch x := v.(type) {
	case json.RawMessage:
		raw = x
	case []byte:
		raw = x
	default:
		var err error
		if raw, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("kein JSON: %v: %s", err, raw)
	}
	return out
}

func show(v any) string {
	b, _ := json.Marshal(v)
	s := string(b)
	if len(s) > 2000 {
		s = s[:2000] + "…"
	}
	return strings.TrimSpace(fmt.Sprint(s))
}
