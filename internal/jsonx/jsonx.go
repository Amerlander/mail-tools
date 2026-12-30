// Package jsonx liest und schreibt JSON so wie Node (JSON.parse, JSON.stringify(x, null, 2)).
//
// Gebraucht fuer Dateien, die Node und Go beide schreiben (accounts.json, vault.json): Schluessel behalten ihre
// Reihenfolge, Zahlen und Zeichen werden geschrieben wie von JavaScript. So bleibt eine Datei Byte fuer Byte
// gleich, egal welche Seite sie zuletzt geschrieben hat.
//
// Werte nach Parse: nil, bool, float64, string, []any und *Object.
package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object ist ein JSON-Objekt mit der Schluesselreihenfolge von JavaScript: Schluessel, die wie ein
// Array-Index aussehen ("0", "17"), aufsteigend zuerst, danach alle anderen in Einfuegereihenfolge.
type Object struct {
	keys []string
	vals map[string]any
}

func NewObject() *Object { return &Object{vals: map[string]any{}} }

// Keys in der Reihenfolge von Object.keys().
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	var idx, rest []string
	for _, k := range o.keys {
		if isArrayIndex(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(idx) == 0 {
		return rest
	}
	sort.Slice(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 32)
		b, _ := strconv.ParseUint(idx[j], 10, 32)
		return a < b
	})
	return append(idx, rest...)
}

func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

func (o *Object) Get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[k]
	return v, ok
}

// Set setzt einen Wert; ein neuer Schluessel kommt ans Ende, ein vorhandener behaelt seinen Platz.
func (o *Object) Set(k string, v any) *Object {
	if o.vals == nil {
		o.vals = map[string]any{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
	return o
}

func (o *Object) Delete(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Obj liefert den Wert unter k als Objekt (nil, wenn er fehlt oder kein Objekt ist).
func (o *Object) Obj(k string) *Object {
	v, _ := o.Get(k)
	obj, _ := v.(*Object)
	return obj
}

// Str liefert den Wert unter k als Text ("" , wenn er fehlt oder kein Text ist).
func (o *Object) Str(k string) string {
	v, _ := o.Get(k)
	s, _ := v.(string)
	return s
}

func (o *Object) MarshalJSON() ([]byte, error) { return Marshal(o, "") }

func (o *Object) UnmarshalJSON(b []byte) error {
	v, err := Parse(b)
	if err != nil {
		return err
	}
	obj, ok := v.(*Object)
	if !ok {
		return fmt.Errorf("kein JSON-Objekt")
	}
	*o = *obj
	return nil
}

func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < math.MaxUint32
}

// Parse liest JSON wie JSON.parse (doppelte Schluessel: der letzte Wert gilt, am Platz des ersten).
func Parse(data []byte) (any, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // BOM: readFile(.., 'utf8') laesst es stehen, JSON.parse scheitert; hier tolerant
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unerwartete Zeichen nach dem JSON-Wert")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := NewObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				o.Set(kt.(string), v)
			}
			_, err := dec.Token()
			return o, err
		case '[':
			a := []any{}
			for dec.More() {
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			_, err := dec.Token()
			return a, err
		}
		return nil, fmt.Errorf("unerwartetes %v", t)
	case json.Number:
		return strconv.ParseFloat(string(t), 64)
	default: // string, bool, nil
		return t, nil
	}
}

// Stringify wie JSON.stringify(v, null, 2) plus Zeilenende, so wie Node die Dateien schreibt.
func Stringify(v any) ([]byte, error) {
	b, err := Marshal(v, "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Marshal wie JSON.stringify(v, null, indent). Erlaubt sind die Werte von Parse, dazu int, []string,
// map[string]string (sortiert) und alles, was json.Marshaler kann (wird ueber Parse uebernommen).
func Marshal(v any, indent string) ([]byte, error) {
	var b bytes.Buffer
	if err := write(&b, v, indent, ""); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func write(b *bytes.Buffer, v any, indent, prefix string) error {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case float64:
		b.WriteString(Number(t))
	case int:
		b.WriteString(strconv.Itoa(t))
	case string:
		b.WriteString(Quote(t))
	case []string:
		a := make([]any, len(t))
		for i, s := range t {
			a[i] = s
		}
		return write(b, a, indent, prefix)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return nil
		}
		inner := prefix + indent
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, indent, inner)
			if err := write(b, e, indent, inner); err != nil {
				return err
			}
		}
		newline(b, indent, prefix)
		b.WriteByte(']')
	case *Object:
		keys := t.Keys()
		if len(keys) == 0 {
			b.WriteString("{}")
			return nil
		}
		inner := prefix + indent
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, indent, inner)
			b.WriteString(Quote(k))
			b.WriteByte(':')
			if indent != "" {
				b.WriteByte(' ')
			}
			if err := write(b, t.vals[k], indent, inner); err != nil {
				return err
			}
		}
		newline(b, indent, prefix)
		b.WriteByte('}')
	case map[string]string:
		o := NewObject()
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			o.Set(k, t[k])
		}
		return write(b, o, indent, prefix)
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return err
		}
		p, err := Parse(raw)
		if err != nil {
			return err
		}
		return write(b, p, indent, prefix)
	}
	return nil
}

func newline(b *bytes.Buffer, indent, prefix string) {
	if indent != "" {
		b.WriteByte('\n')
		b.WriteString(prefix)
	}
}

// Number schreibt eine Zahl wie JavaScript (Number.prototype.toString); NaN und Unendlich werden null.
func Number(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	if f == 0 {
		return "0" // auch -0
	}
	abs := math.Abs(f)
	format := byte('f')
	if abs < 1e-6 || abs >= 1e21 {
		format = 'e'
	}
	s := strconv.FormatFloat(f, format, -1, 64)
	if format == 'e' {
		// 1e-07 -> 1e-7, 1e+21 bleibt
		if i := strings.IndexByte(s, 'e'); i >= 0 && len(s) > i+3 && s[i+2] == '0' {
			s = s[:i+2] + s[i+3:]
		}
	}
	return s
}

// Quote schreibt einen Text wie JSON.stringify: nur ", \ und Steuerzeichen werden maskiert.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		case r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError) // wie Node beim Lesen ungueltiger Bytes
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
	return b.String()
}
