package mailparse

import (
	"io"
	"strings"
)

// Hilfen fuer den IMAP-Client (internal/sorter/imap.go), der Umschlag und Kopfzeilen so lesen soll wie imapflow:
// Texte wie Buffer#toString('utf8'), kodierte Woerter wie libmime.decodeWords.

// DecodeUTF8 wie buf.toString('utf8'): ungueltige Bytefolgen werden zu U+FFFD (WHATWG).
func DecodeUTF8(b []byte) string { return decodeUTF8(b) }

// DecodeWords wie libmime.decodeWords.
func DecodeWords(s string) string { return decodeWords(s) }

// CharsetReader fuer mime.WordDecoder: Zeichensaetze wie libmime (iconv-lite), damit kodierte Woerter im
// IMAP-Umschlag so dekodiert werden wie in Node. UTF-8, ISO-8859-1 und US-ASCII dekodiert mime.WordDecoder selbst.
func CharsetReader(charset string, input io.Reader) (io.Reader, error) {
	b, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	return strings.NewReader(decodeCharset(b, charset)), nil
}
