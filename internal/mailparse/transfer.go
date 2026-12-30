package mailparse

import (
	"bytes"
	"regexp"
	"strings"
)

// Transferkodierungen wie libbase64 und libqp (die Decoder in mailsplit) und format=flowed wie libmime.

// nodeBase64 wie Buffer.from(s, 'base64'): ueberspringt fremde Zeichen, kennt auch - und _, endet am ersten "=";
// ein einzelnes Restzeichen faellt weg.
func nodeBase64(s []byte) []byte {
	out := make([]byte, 0, len(s)*3/4+3)
	var acc uint32
	n := 0
	for _, c := range s {
		var v byte
		switch {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			return finishBase64(out, acc, n)
		default:
			continue
		}
		acc = acc<<6 | uint32(v)
		n++
		if n == 4 {
			out = append(out, byte(acc>>16), byte(acc>>8), byte(acc))
			acc, n = 0, 0
		}
	}
	return finishBase64(out, acc, n)
}

func finishBase64(out []byte, acc uint32, n int) []byte {
	switch n {
	case 2:
		out = append(out, byte(acc>>4))
	case 3:
		out = append(out, byte(acc>>10), byte(acc>>2))
	}
	return out
}

func isB64Char(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '='
}

func isB64Any(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '-' || c == '_'
}

// libBase64Decode wie decode in libbase64 (die Fassung in mailparser): Eingabe aus mehreren aufgefuellten
// Abschnitten (jede Zeile mit eigenem "=") wird Abschnitt fuer Abschnitt dekodiert.
func libBase64Decode(s []byte) []byte {
	pad := bytes.IndexByte(s, '=')
	if pad >= 0 && bytes.IndexFunc(s[pad:], func(r rune) bool { return r < 0x80 && isB64Any(byte(r)) }) >= 0 {
		var out []byte
		for _, seg := range bytes.Split(s, []byte("=")) {
			if len(seg) > 0 {
				out = append(out, nodeBase64(seg)...)
			}
		}
		return out
	}
	return nodeBase64(s)
}

// base64Decoder wie libbase64.Decoder: je Stueck wird alles bis zum letzten "=" in Abschnitten dekodiert, danach
// nur ganze Vierergruppen; der Rest wandert ins naechste Stueck.
type base64Decoder struct {
	cur []byte
	out []byte
}

func (d *base64Decoder) write(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	b64 := append([]byte(nil), d.cur...)
	for _, c := range chunk {
		if isB64Char(c) {
			b64 = append(b64, c)
		}
	}
	d.cur = nil
	var padded []byte
	if last := bytes.LastIndexByte(b64, '='); last >= 0 {
		padded, b64 = b64[:last+1], b64[last+1:]
	}
	if len(b64) < 4 {
		d.cur = append([]byte(nil), b64...)
		b64 = nil
	} else if r := len(b64) % 4; r != 0 {
		d.cur = append([]byte(nil), b64[len(b64)-r:]...)
		b64 = b64[:len(b64)-r]
	}
	all := append(append([]byte(nil), padded...), b64...)
	if len(all) > 0 {
		d.out = append(d.out, libBase64Decode(all)...)
	}
}

func (d *base64Decoder) end() []byte {
	if len(d.cur) > 0 {
		d.out = append(d.out, libBase64Decode(d.cur)...)
		d.cur = nil
	}
	return d.out
}

var reQPSoftBreak = regexp.MustCompile(`=(?:\r?\n|$)`)

// decodeQP wie libqp.decode auf den Bytes (binary): Leerraum am Zeilenende und weiche Umbrueche weg, =XX dekodieren
func decodeQP(b []byte) []byte {
	b = qpTrimLineEnds(b)
	b = reQPSoftBreak.ReplaceAll(b, nil)
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '=' && i < len(b)-2 && isHexByte(b[i+1]) && isHexByte(b[i+2]) {
			out = append(out, hexVal(b[i+1])<<4|hexVal(b[i+2]))
			i += 2
			continue
		}
		out = append(out, c)
	}
	return out
}

// qpTrimLineEnds wie .replace(/(^|[^ \t])[ \t]+(?=[\n\r  ]|$)/g, '$1') auf einer binary-Zeichenkette
func qpTrimLineEnds(b []byte) []byte {
	if bytes.IndexAny(b, " \t") < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	i := 0
	for i < len(b) {
		c := b[i]
		if c == ' ' || c == '\t' {
			j := i
			for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
				j++
			}
			if j == len(b) || b[j] == '\n' || b[j] == '\r' {
				i = j
				continue
			}
			out = append(out, b[i:j]...)
			i = j
			continue
		}
		out = append(out, c)
		i++
	}
	return out
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexVal(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// decodeFlowed wie libmime.decodeFlowed (5.5) auf einer binary-Zeichenkette (hier: Bytes)
func decodeFlowed(b []byte, delSp bool) []byte {
	lines := splitCRLF(binaryString(b))
	var result []string
	var parts []string
	partsLen := 0
	push := func(p string) {
		if p != "" {
			parts = append(parts, p)
			partsLen += len(p)
		}
	}
	for i, line := range lines {
		last := ""
		if len(parts) > 0 {
			last = parts[len(parts)-1]
		}
		soft := strings.HasSuffix(last, " ") && !(strings.Join(parts, "") == "-- ")
		if soft {
			if delSp {
				parts = parts[:len(parts)-1]
				partsLen -= len(last)
				push(last[:len(last)-1])
				push(line)
			} else {
				push(strings.TrimPrefix(line, " "))
			}
			continue
		}
		if i > 0 {
			result = append(result, strings.Join(parts, ""))
		}
		parts, partsLen = nil, 0
		push(line)
	}
	if partsLen > 0 {
		result = append(result, strings.Join(parts, ""))
	}
	joined := strings.Join(result, "\n")
	// .replace(/^ /gm, ''): ein Leerzeichen am Zeilenanfang (am Anfang oder nach \n bzw. \r) entfernen
	var sb strings.Builder
	atStart := true
	for _, r := range joined {
		if atStart && r == ' ' {
			atStart = false
			continue
		}
		atStart = r == '\n' || r == '\r'
		sb.WriteRune(r)
	}
	return binaryBytes(sb.String())
}

// splitCRLF wie str.split(/\r?\n/)
func splitCRLF(s string) []string {
	parts := strings.Split(s, "\n")
	for i := range parts[:len(parts)-1] {
		parts[i] = strings.TrimSuffix(parts[i], "\r")
	}
	return parts
}
