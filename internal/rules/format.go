package rules

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Zurueckschreiben der Regeldateien (Grundlage fuer den Regel-Editor): Eine Datei wird als jsonx-Baum gelesen
// (Schluessel behalten ihre Reihenfolge, nichts wird uebersetzt) und im Hausformat geschrieben. Die Dateien im
// Repository stehen in diesem Format, Lesen und Schreiben ergibt also Byte fuer Byte dieselbe Datei.

// Width ist die Zeilenbreite des Hausformats (Zeichen).
const Width = 120

// Format schreibt eine Regeldatei im Hausformat: zwei Leerzeichen Einrueckung. Ein Objekt oder eine Liste steht
// auf einer Zeile ({ "a": 1, "b": [1, 2] }), wenn die Zeile samt Einrueckung und Schluessel (ohne Komma am Ende)
// hoechstens Width Zeichen hat. Sonst steht bei einem Objekt jeder Schluessel auf einer eigenen Zeile, bei einer
// Liste von Texten so viele Texte pro Zeile, wie hineinpassen (die Muster unter "lists" aber je auf einer Zeile),
// bei anderen Listen jeder Eintrag auf einer eigenen Zeile. Die oberste Ebene ist immer umgebrochen. Texte wie
// JSON.stringify (Umlaute direkt), am Ende ein Zeilenumbruch.
func Format(v any) []byte {
	var b bytes.Buffer
	writeBroken(&b, v, "", nil)
	b.WriteByte('\n')
	return b.Bytes()
}

func flat(v any) string {
	switch t := v.(type) {
	case *jsonx.Object:
		keys := t.Keys()
		if len(keys) == 0 {
			return "{}"
		}
		parts := make([]string, len(keys))
		for i, k := range keys {
			x, _ := t.Get(k)
			parts[i] = jsonx.Quote(k) + ": " + flat(x)
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case []any:
		if len(t) == 0 {
			return "[]"
		}
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = flat(x)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	out, _ := jsonx.Marshal(v, "")
	return string(out)
}

// writeValue schreibt v an eine Stelle, vor der in der Zeile schon used Zeichen stehen.
func writeValue(b *bytes.Buffer, v any, indent string, used int, at []string) {
	f := flat(v)
	if used+utf8.RuneCountInString(f) <= Width || !container(v) {
		b.WriteString(f)
		return
	}
	writeBroken(b, v, indent, at)
}

func container(v any) bool {
	switch t := v.(type) {
	case *jsonx.Object:
		return t.Len() > 0
	case []any:
		return len(t) > 0
	}
	return false
}

// writeBroken schreibt v umgebrochen. at ist der Weg von der obersten Ebene ("lists", "stark", "patterns").
func writeBroken(b *bytes.Buffer, v any, indent string, at []string) {
	inner := indent + "  "
	switch t := v.(type) {
	case *jsonx.Object:
		keys := t.Keys()
		b.WriteString("{\n")
		for i, k := range keys {
			x, _ := t.Get(k)
			prefix := jsonx.Quote(k) + ": "
			b.WriteString(inner + prefix)
			tail := comma(i, len(keys))
			writeValue(b, x, inner, utf8.RuneCountInString(inner+prefix), append(at[:len(at):len(at)], k))
			b.WriteString(tail + "\n")
		}
		b.WriteString(indent + "}")
	case []any:
		b.WriteString("[\n")
		if fill(t, at) {
			// Liste von Texten: so viele pro Zeile, wie hineinpassen
			line := 0
			for i, x := range t {
				s := flat(x) + comma(i, len(t))
				n := utf8.RuneCountInString(s)
				if line > 0 && line+1+n-len(comma(i, len(t))) > Width {
					b.WriteString("\n")
					line = 0
				}
				if line == 0 {
					b.WriteString(inner)
					line = len(inner)
				} else {
					b.WriteByte(' ')
					line++
				}
				b.WriteString(s)
				line += n
			}
			b.WriteString("\n" + indent + "]")
			return
		}
		for i, x := range t {
			b.WriteString(inner)
			tail := comma(i, len(t))
			writeValue(b, x, inner, len(inner), append(at[:len(at):len(at)], "[]"))
			b.WriteString(tail + "\n")
		}
		b.WriteString(indent + "]")
	default:
		b.WriteString(flat(v))
	}
}

// fill: Listen von Texten werden aufgefuellt (mehrere pro Zeile), ausser den Mustern einer Liste unter "lists":
// die stehen je auf einer Zeile.
func fill(a []any, at []string) bool {
	if len(at) == 3 && at[0] == "lists" && at[2] == "patterns" {
		return false
	}
	for _, x := range a {
		if _, ok := x.(string); !ok {
			return false
		}
	}
	return true
}

func comma(i, n int) string {
	if i < n-1 {
		return ","
	}
	return ""
}

// ReadFile liest eine Regeldatei als jsonx-Baum, ohne sie zu uebersetzen (zum Bearbeiten und Zurueckschreiben).
func ReadFile(file string) (*jsonx.Object, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return nil, lang.Errorf("%s: kein gueltiges JSON (%v)", filepath.Base(file), err)
	}
	o, ok := v.(*jsonx.Object)
	if !ok {
		return nil, lang.Errorf("%s: erwartet ein Objekt { \"rules\": [...] }", filepath.Base(file))
	}
	return o, nil
}

// WriteFile prueft eine Regeldatei wie beim Laden (name fuer Meldungen, z. B. "common/10-server.json") und
// schreibt sie im Hausformat. Hat die vorhandene Datei Windows-Zeilenenden (git mit autocrlf), bleiben sie.
// Erst in eine temporaere Datei daneben, dann umbenennen: eine halb geschriebene Regeldatei gibt es nie.
// Doppelte IDs ueber Dateien hinweg prueft erst Load.
func WriteFile(file, name string, data *jsonx.Object, folders Folders, kinds ...*Kind) error {
	if _, err := CompileFile(data, name, folders, kinds...); err != nil {
		return err
	}
	return writeFormatted(file, data)
}

// FormatFile brings a file of a rule folder into the house style, whatever else may be wrong with it.
func FormatFile(file string) (changed bool, err error) {
	data, err := ReadFile(file)
	if err != nil {
		return false, err
	}
	before, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	if checkStyle(file, before) == nil {
		return false, nil
	}
	return true, writeFormatted(file, data)
}

// FormatFolder brings the files of a rule folder into the house style and says which it changed. The cases keep their form.
func FormatFolder(dir string) (changed []string, err error) {
	files, err := readFolder(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	for _, n := range slices.Sorted(maps.Keys(files)) {
		if n == CasesFile {
			continue
		}
		did, err := FormatFile(filepath.Join(dir, filepath.FromSlash(n)))
		if err != nil {
			return changed, err
		}
		if did {
			changed = append(changed, n)
		}
	}
	return changed, nil
}

func writeFormatted(file string, data *jsonx.Object) error {
	out := Format(data)
	if old, err := os.ReadFile(file); err == nil && bytes.Contains(old, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".regeln-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
