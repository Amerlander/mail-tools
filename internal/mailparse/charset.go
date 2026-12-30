package mailparse

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// Zeichensaetze wie libmime (normalizeCharset, charset.decode) und iconv-lite (Namen und Einbyte-Tabellen aus
// iconv_gen.go). Mehrbyte-Zeichensaetze (GBK, Big5, Shift_JIS, EUC-JP, EUC-KR) dekodiert golang.org/x/text.

var (
	reUTF       = regexp.MustCompile(`^utf[-_]?(\d+)`)
	reUSASCII   = regexp.MustCompile(`^(?:us[-_]?)ascii`)
	reWin       = regexp.MustCompile(`^win(?:dows)?[-_]?(\d+)`)
	reLatin     = regexp.MustCompile(`^(?:latin|iso[-_]?8859)?[-_]?(\d+)`)
	reL         = regexp.MustCompile(`^l[-_]?(\d+)`)
	reUTF8Short = regexp.MustCompile(`(?i)^(?:(?:us-)?ascii|utf-8|7bit)$`)
	reJapanese  = regexp.MustCompile(`(?i)^jis|^iso-?2022-?jp|^EUCJP`)
	reJapanese2 = regexp.MustCompile(`(?i)^jis|^iso-?2022-?jp`)
	reIconvName = regexp.MustCompile(`:\d{4}$|[^0-9a-z]`)
	reNonAlnum  = regexp.MustCompile(`[^a-z0-9]+`)
)

// normalizeCharset wie libmime.normalizeCharset
func normalizeCharset(cs string) string {
	if cs == "" {
		cs = "UTF-8"
	}
	cs = jsTrim(strings.ToLower(cs))
	if v, ok := charsetNames[cs]; ok {
		return v
	}
	cs = reUTF.ReplaceAllString(cs, "utf-$1")
	cs = reUSASCII.ReplaceAllString(cs, "windows-1252")
	cs = reWin.ReplaceAllString(cs, "windows-$1")
	cs = reLatin.ReplaceAllString(cs, "iso-8859-$1")
	cs = reL.ReplaceAllString(cs, "iso-8859-$1")
	if v, ok := charsetNames[cs]; ok {
		return v
	}
	return strings.ToUpper(cs)
}

var errUnknownCharset = errors.New("Encoding not recognized")

// iconvDecode wie iconv.decode(buf, name); Fehler, wenn iconv-lite den Namen nicht kennt.
func iconvDecode(b []byte, name string) (string, error) {
	codec, ok := iconvCodecs[reIconvName.ReplaceAllString(strings.ToLower(name), "")]
	if !ok {
		return "", errUnknownCharset
	}
	if strings.HasPrefix(codec, "sbcs:") {
		return decodeSBCS(b, sbcsTables[codec[5:]]), nil
	}
	switch codec {
	case "utf8", "cesu8":
		return strings.TrimPrefix(decodeUTF8(b), bom), nil
	case "binary":
		return binaryString(b), nil
	case "ucs2":
		return strings.TrimPrefix(decodeUTF16(b, false), bom), nil
	case "utf16be":
		return strings.TrimPrefix(decodeUTF16(b, true), bom), nil
	case "utf16":
		return decodeUTF16Auto(b), nil
	case "gbk", "cp936":
		return decodeX(b, simplifiedchinese.GBK), nil
	case "gb18030":
		return decodeX(b, simplifiedchinese.GB18030), nil
	case "cp949":
		return decodeX(b, korean.EUCKR), nil
	case "cp950", "big5hkscs":
		return decodeX(b, traditionalchinese.Big5), nil
	case "shiftjis":
		return decodeX(b, japanese.ShiftJIS), nil
	case "eucjp":
		return decodeX(b, japanese.EUCJP), nil
	}
	// utf32, utf7, base64, hex: kommen in Mails praktisch nicht vor; wie unbekannt behandeln
	return "", errUnknownCharset
}

func decodeSBCS(b []byte, table string) string {
	chars := []rune(table)
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		sb.WriteRune(chars[c])
	}
	return sb.String()
}

func decodeX(b []byte, enc encoding.Encoding) string {
	out, err := enc.NewDecoder().Bytes(b)
	if err != nil {
		return decodeUTF8(b)
	}
	return string(out)
}

func decodeUTF16(b []byte, bigEndian bool) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if bigEndian {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	s := string(utf16.Decode(u))
	if len(b)%2 == 1 {
		s += "�"
	}
	return s
}

// decodeUTF16Auto wie der utf16-Codec von iconv-lite: BOM, sonst Schaetzung ueber Nullbytes, sonst LE
func decodeUTF16Auto(b []byte) string {
	if len(b) >= 2 {
		if b[0] == 0xFE && b[1] == 0xFF {
			return decodeUTF16(b[2:], true)
		}
		if b[0] == 0xFF && b[1] == 0xFE {
			return decodeUTF16(b[2:], false)
		}
	}
	asciiLE, asciiBE := 0, 0
	for i := 0; i+1 < len(b) && i < 200; i += 2 {
		if b[i] == 0 && b[i+1] != 0 {
			asciiBE++
		}
		if b[i] != 0 && b[i+1] == 0 {
			asciiLE++
		}
	}
	if asciiBE > asciiLE {
		return decodeUTF16(b, true)
	}
	return decodeUTF16(b, false)
}

// decodeCharset wie libmime charset.decode(buf, fromCharset): fuer Kopfzeilen und kodierte Woerter.
func decodeCharset(b []byte, from string) string {
	from = normalizeCharset(from)
	if reUTF8Short.MatchString(from) {
		return decodeUTF8(b)
	}
	if reJapanese.MatchString(from) {
		if s, ok := decodeJapanese(b, from); ok {
			return s
		}
	}
	s, err := iconvDecode(b, from)
	if err != nil {
		return decodeUTF8(b)
	}
	return s
}

func decodeJapanese(b []byte, name string) (string, bool) {
	var enc encoding.Encoding = japanese.ISO2022JP
	if strings.HasPrefix(strings.ToLower(name), "eucjp") || strings.HasPrefix(strings.ToLower(name), "euc-jp") {
		enc = japanese.EUCJP
	}
	out, err := enc.NewDecoder().Bytes(b)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// decodeBody wie der Zeichensatz-Schritt in mailparser fuer Text-Teile (decodeStream): ascii/us-ascii/utf8
// bleiben UTF-8, sonst iconv-lite; ein unbekannter Zeichensatz bleibt undekodiert (dann als UTF-8 gelesen).
func decodeBody(b []byte, charset string) string {
	if charset == "" {
		charset = "utf-8"
	}
	key := reNonAlnum.ReplaceAllString(strings.ToLower(charset), "")
	if key == "ascii" || key == "usascii" || key == "utf8" {
		return decodeUTF8(b)
	}
	name := normalizeCharset(charset)
	if reJapanese2.MatchString(name) {
		if s, ok := decodeJapanese(b, name); ok {
			return s
		}
		return decodeUTF8(b)
	}
	s, err := iconvDecode(b, name)
	if err != nil {
		return decodeUTF8(b)
	}
	return s
}

// bom ist U+FEFF (als Literal im Quelltext lehnt Go es ab)
var bom = string(rune(0xFEFF))
