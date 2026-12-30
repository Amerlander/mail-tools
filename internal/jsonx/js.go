package jsonx

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Umwandlungen wie in JavaScript, fuer Werte aus Parse. Gebraucht, wo der Node-Code lose typisierte Eingaben
// annimmt (String(x), Number(x), !!x), damit Go dieselben Dateien und Eingaben gleich behandelt.

// Truthy wie !!v.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case int:
		return t != 0
	case string:
		return t != ""
	default:
		return true
	}
}

// String wie String(v).
func String(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(t)
	case float64:
		switch {
		case math.IsNaN(t):
			return "NaN"
		case math.IsInf(t, 1):
			return "Infinity"
		case math.IsInf(t, -1):
			return "-Infinity"
		}
		return Number(t)
	case int:
		return strconv.Itoa(t)
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if e != nil {
				parts[i] = String(e)
			}
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(t, ",")
	default:
		return "[object Object]"
	}
}

var decimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// ToNumber wie Number(v). Ein fehlender Wert (undefined) ist Sache des Aufrufers: Number(undefined) = NaN.
func ToNumber(v any) float64 {
	switch t := v.(type) {
	case nil:
		return 0
	case bool:
		if t {
			return 1
		}
		return 0
	case float64:
		return t
	case int:
		return float64(t)
	case string:
		s := TrimSpace(t)
		switch {
		case s == "":
			return 0
		case s == "Infinity" || s == "+Infinity":
			return math.Inf(1)
		case s == "-Infinity":
			return math.Inf(-1)
		case len(s) > 2 && s[0] == '0' && strings.ContainsRune("xXoObB", rune(s[1])):
			base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[s[1]]
			n, err := strconv.ParseUint(s[2:], base, 64)
			if err != nil || strings.ContainsRune(s[2:], '_') {
				return math.NaN()
			}
			return float64(n)
		case decimal.MatchString(s):
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		return math.NaN()
	case []any:
		switch len(t) {
		case 0:
			return 0
		case 1:
			return ToNumber(String(t[0]))
		}
	}
	return math.NaN()
}

// IsInteger wie Number.isInteger.
func IsInteger(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f)
}

// IsSpace: Leerraum im Sinne von JavaScript (\s, trim): Unicode-Leerzeichen, Zeilenenden und BOM.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// TrimSpace wie String.prototype.trim.
func TrimSpace(s string) string { return strings.TrimFunc(s, IsSpace) }

// WS ist die Zeichenklasse \s von JavaScript fuer Go-Regex (Go kennt bei \s nur ASCII).
const WS = `[\t\n\v\f\r \x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}]`
