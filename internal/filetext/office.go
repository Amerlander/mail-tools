package filetext

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// unpackMax: so much is unpacked of one file at most; a small zip can hold far more than fits into memory
const unpackMax = 100 << 20

// The parts with text, in the order they are read; a spreadsheet keeps most of its words in sharedStrings
var reParts = []*regexp.Regexp{
	regexp.MustCompile(`^word/document\d*\.xml$`),
	regexp.MustCompile(`^word/(?:footnotes|endnotes|comments|header\d*|footer\d*)\.xml$`),
	regexp.MustCompile(`^xl/(?:workbook|sharedStrings)\.xml$`),
	regexp.MustCompile(`^xl/worksheets/[^/]+\.xml$`),
	regexp.MustCompile(`^ppt/slides/[^/]+\.xml$`),
	regexp.MustCompile(`^ppt/notesSlides/[^/]+\.xml$`),
	regexp.MustCompile(`^content\.xml$`), // OpenDocument
}

var errFull = errors.New("genug gelesen")

// officeText: the text of a Word, Excel, PowerPoint or OpenDocument file. With a password they are no zip, or their
// content is not XML; then there is an error.
func officeText(data []byte) (text string, partly bool, err error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", false, err
	}
	w := &textWriter{}
	left := int64(unpackMax)
	found := false
	for _, re := range reParts {
		var parts []*zip.File
		for _, f := range z.File {
			if re.MatchString(f.Name) {
				parts = append(parts, f)
			}
		}
		slices.SortFunc(parts, func(a, b *zip.File) int { // slide2 before slide10
			if d := len(a.Name) - len(b.Name); d != 0 {
				return d
			}
			return strings.Compare(a.Name, b.Name)
		})
		for _, f := range parts {
			found = true
			r, err := f.Open()
			if err != nil {
				return "", false, err
			}
			limited := &io.LimitedReader{R: r, N: left}
			err = xmlText(limited, strings.HasPrefix(f.Name, "content"), w)
			r.Close()
			left = limited.N
			if errors.Is(err, errFull) || left <= 0 {
				return w.String(), true, nil
			}
			if err != nil {
				return "", false, err
			}
		}
	}
	if !found {
		return "", false, errors.New("kein Dokument")
	}
	return w.String(), false, nil
}

// textWriter takes at most TextMax characters
type textWriter struct {
	strings.Builder
	chars int
}

func (w *textWriter) add(s string) error {
	n := utf8.RuneCountInString(s)
	if w.chars+n > TextMax {
		w.WriteString(cut(s, TextMax-w.chars))
		w.chars = TextMax
		return errFull
	}
	w.chars += n
	w.WriteString(s)
	return nil
}

// xmlText: the text of one part. all: of all elements (OpenDocument); else only of those that hold text in Office, so
// neither formulas nor words that tracked changes have deleted.
func xmlText(r io.Reader, all bool, w *textWriter) error {
	d := xml.NewDecoder(r)
	inside := 0         // in an element with text
	var cellType string // of the cell in a worksheet
	var open []xml.Name // to know what ends
	text := func(n xml.Name) bool {
		return all && n.Local == "body" || !all && (n.Local == "t" || n.Local == "v" && cellType != "s")
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			if len(open) > 0 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		s := ""
		switch t := tok.(type) {
		case xml.StartElement:
			open = append(open, t.Name)
			switch t.Name.Local {
			case "c": // <c t="s"><v>12</v>: the 12th of the shared strings
				cellType = attr(t, "t")
			case "sheet": // name of a table of the workbook
				s = attr(t, "name") + "\n"
			case "table":
				if all {
					s = attr(t, "name") + "\n"
				}
			case "tab", "br", "cr", "s", "line-break":
				s = " "
			}
			if text(t.Name) {
				inside++
			}
		case xml.EndElement:
			if text(t.Name) {
				inside--
			}
			open = open[:len(open)-1]
			switch t.Name.Local {
			case "p", "h", "si", "row", "table-row":
				s = "\n"
			case "c", "tc", "table-cell":
				s = " "
			}
		case xml.CharData:
			if inside > 0 {
				s = string(t)
			}
		}
		if s != "" {
			if err := w.add(s); err != nil {
				return err
			}
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// plainText: a text file in UTF-8, UTF-16 (with its mark in front) or else the old encoding of Windows
func plainText(data []byte) (text string, partly bool, err error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		text = utf16Text(data[2:], binary.LittleEndian)
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		text = utf16Text(data[2:], binary.BigEndian)
	case bytes.IndexByte(data, 0) >= 0:
		return "", false, errors.New("kein Text")
	case utf8.Valid(data):
		text = strings.TrimPrefix(string(data), "\ufeff")
	default:
		b, err := charmap.Windows1252.NewDecoder().Bytes(data)
		if err != nil {
			return "", false, err
		}
		text = string(b)
	}
	short := cut(text, TextMax)
	return short, len(short) < len(text), nil
}

func utf16Text(data []byte, order binary.ByteOrder) string {
	u := make([]uint16, len(data)/2)
	for i := range u {
		u[i] = order.Uint16(data[2*i:])
	}
	return string(utf16.Decode(u))
}
