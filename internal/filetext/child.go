package filetext

import (
	"errors"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/klippa-app/go-pdfium"
)

// IsChild: was the program started as the reading process?
func IsChild(args []string) bool { return len(args) > 1 && args[1] == ChildArg }

// ChildMain reads files from stdin and writes their text to stdout until stdin ends (IsChild). args as in os.Args.
func ChildMain(args []string) {
	cache := ""
	if len(args) > 2 {
		cache = args[2]
	}
	if err := serve(os.Stdin, os.Stdout, cache); err != nil {
		os.Exit(1)
	}
}

// BeforeRead is for tests: called in the child with each file, so that it can hang or crash there.
var BeforeRead func(data []byte)

func serve(in io.Reader, out io.Writer, cache string) error {
	lib, err := library(cache)
	if err != nil {
		return err
	}
	ocr, err := newOCR()
	if err != nil {
		ocr = nil // no text recognition on this computer: the rest can be read all the same
	}
	if err := writeFrame(out, ansReady, nil); err != nil {
		return err
	}
	for {
		kind, data, err := readFrame(in, MaxSize)
		if err != nil {
			return nil // the parent is done
		}
		if BeforeRead != nil {
			BeforeRead(data)
		}
		res, err := extract(lib, ocr, Kind(kind), data)
		if err != nil {
			err = writeFrame(out, ansUnreadable, []byte(err.Error()))
		} else {
			err = writeFrame(out, res.answer(), []byte(res.Text))
		}
		if err != nil {
			return err
		}
	}
}

func extract(lib pdfium.Pdfium, ocr recognizer, kind Kind, data []byte) (res Result, err error) {
	switch kind {
	case PDF:
		return pdfText(lib, ocr, data)
	case Office:
		res.Text, res.Partly, err = officeText(data)
	case Text:
		res.Text, res.Partly, err = plainText(data)
	case Image:
		res.Text, err = imageText(ocr, data)
		res.Recognized = res.Text != ""
	default:
		err = errors.New("unbekannte Art")
	}
	res.Text = reControls.ReplaceAllString(strings.ToValidUTF8(res.Text, " "), " ")
	return res, err
}

var (
	// PDFium marks a hyphen at the end of a line as U+0002 or U+FFFE
	reMarked   = regexp.MustCompile(`[\x{02}\x{ad}\x{fffe}][ \t]*(?:\r?\n)?[ \t]*`)
	reHyphen   = regexp.MustCompile(`(\p{L})[-\x{2010}][ \t]*\r?\n[ \t]*(\p{Ll})`)
	reControls = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)
)

// clean: words split at the end of a line become whole again, control characters go
func clean(s string) string {
	s = strings.ToValidUTF8(s, " ")
	s = reMarked.ReplaceAllString(s, "")
	s = reHyphen.ReplaceAllString(s, "$1$2")
	return reControls.ReplaceAllString(s, " ")
}

func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
