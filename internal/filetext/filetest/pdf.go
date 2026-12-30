package filetest

import (
	"bytes"
	"fmt"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

type pdf struct {
	bytes.Buffer
	offsets []int
}

func (p *pdf) obj(body string) {
	p.offsets = append(p.offsets, p.Len())
	fmt.Fprintf(p, "%d 0 obj\n%s\nendobj\n", len(p.offsets), body)
}

// newPDF: the first three objects (3 is the font). The pages follow, each with that many objects, itself first.
func newPDF(pages, objects int) *pdf {
	p := &pdf{}
	p.WriteString("%PDF-1.4\n")
	var kids []string
	for i := range pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+objects*i))
	}
	p.obj("<< /Type /Catalog /Pages 2 0 R >>")
	p.obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages))
	p.obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	return p
}

func (p *pdf) end() []byte {
	start := p.Len()
	fmt.Fprintf(p, "xref\n0 %d\n0000000000 65535 f \n", len(p.offsets)+1)
	for _, o := range p.offsets {
		fmt.Fprintf(p, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(p, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(p.offsets)+1, start)
	return p.Bytes()
}

// PDF with one page per argument, its lines as text
func PDF(pages ...string) []byte {
	b := newPDF(len(pages), 2)
	esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)
	for i, p := range pages {
		s := "BT /F1 12 Tf 16 TL 60 780 Td\n"
		for _, line := range strings.Split(p, "\n") {
			l, _ := charmap.Windows1252.NewEncoder().String(line)
			s += "(" + esc.Replace(l) + ") Tj T*\n"
		}
		s += "ET"
		b.obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i))
		b.obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s))
	}
	return b.end()
}

// ScannedPDF: a PDF whose pages are only pictures of these texts
func ScannedPDF(pages ...string) []byte {
	b := newPDF(len(pages), 3)
	for i, text := range pages {
		img := Page(text)
		data := JPEG(img)
		s := "q 420 0 0 595 0 0 cm /Im0 Do Q"
		b.obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 595] /Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>", 6+3*i, 5+3*i))
		b.obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s))
		b.obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream",
			img.Rect.Dx(), img.Rect.Dy(), len(data), data))
	}
	return b.end()
}
