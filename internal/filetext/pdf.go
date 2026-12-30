package filetext

import (
	"bytes"
	"errors"
	"image"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

const (
	pageDPI = 200 // a page is drawn like this for text recognition
	fewText = 20  // a page with fewer letters and digits may be a scan with only a page number or a stamp as text
)

// library: PDFium in its sandbox, without access to files (by default the package would mount the whole drive)
func library(cache string) (pdfium.Pdfium, error) {
	cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(wasmPages)
	if cache != "" {
		if c, err := wazero.NewCompilationCacheWithDir(cache); err == nil {
			cfg = cfg.WithCompilationCache(c)
		}
	}
	pool, err := webassembly.Init(webassembly.Config{MinIdle: 1, MaxIdle: 1, MaxTotal: 1,
		RuntimeConfig: cfg, FSConfig: wazero.NewFSConfig(), Stdout: io.Discard, Stderr: io.Discard})
	if err != nil {
		return nil, err
	}
	return pool.GetInstance(startLimit)
}

// pdfText: the text of a PDF. On a page without any (scanned) o recognises it, if there is one; Recognized says so.
func pdfText(lib pdfium.Pdfium, o recognizer, pdf []byte) (res Result, err error) {
	// The PDF header may have some bytes in front of it, more than 1,024 not even Acrobat accepts
	if !bytes.Contains(pdf[:min(len(pdf), 1024)], []byte("%PDF-")) {
		return res, errors.New("kein PDF")
	}
	end := time.Now().Add(softLimit)
	doc, err := lib.OpenDocument(&requests.OpenDocument{File: &pdf})
	if err != nil {
		return res, err
	}
	defer lib.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})
	n, err := lib.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return res, err
	}
	var sb strings.Builder
	var last error
	chars, bad := 0, 0
	for i := 0; i < n.PageCount; i++ {
		if time.Now().After(end) || chars >= TextMax {
			res.Partly = true
			break
		}
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i}}
		p, err := lib.GetPageText(&requests.GetPageText{Page: page})
		if err != nil {
			last = err
			bad++
			continue
		}
		t := clean(p.Text)
		if o != nil && !enough(t) {
			switch found, err := scanned(lib, o, page, end); {
			case err != nil:
				res.Partly = true // this page is missing
			case letters(found) > letters(t): // otherwise it only repeats the few words of the page
				t += "\n" + found
				res.Recognized = true
			}
		}
		chars += utf8.RuneCountInString(t)
		sb.WriteString(t)
		sb.WriteByte('\n')
	}
	if bad > 0 && bad == n.PageCount {
		return res, last
	}
	res.Text, res.Partly = cut(sb.String(), TextMax), res.Partly || bad > 0
	return res, nil
}

// enough: is there so much text on a page that nobody needs to look at its picture?
func enough(text string) bool { return letters(text) >= fewText }

// letters counts the letters and digits
func letters(text string) int {
	n := 0
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// scanned draws a page and recognises its text
func scanned(lib pdfium.Pdfium, o recognizer, page requests.Page, end time.Time) (string, error) {
	size, err := lib.GetPageSize(&requests.GetPageSize{Page: page})
	if err != nil {
		return "", err
	}
	side := o.maxSide()
	w, h := min(side, int(size.Width*pageDPI/72)), min(side, int(size.Height*pageDPI/72))
	if min(w, h) < sideMin {
		return "", nil
	}
	r, err := lib.RenderPageInPixels(&requests.RenderPageInPixels{Page: page, Width: w, Height: h})
	if err != nil {
		return "", err
	}
	rgba := r.Result.Image // lies in the memory of PDFium until Cleanup
	img := image.NewGray(image.Rect(0, 0, rgba.Rect.Dx(), rgba.Rect.Dy()))
	greyPix(img.Pix, rgba.Pix)
	r.Cleanup()
	return recognize(o, img, end)
}
