package filetext

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	pixelsMax = 60_000_000 // larger images are not decoded
	sideMin   = 40         // smaller ones hold no words
	sideSmall = 1000       // smaller ones (screenshots) are doubled, small letters are recognised better then
	sideMax   = 3500       // larger ones are made smaller: A4 at 300 dpi
)

// recognizer finds the text in an image, one line per line. It is what the system brings along (ocr_windows.go, ocr_darwin.go);
// elsewhere there is none.
type recognizer interface {
	text(img *image.Gray, end time.Time) (string, error) // until end it has time
	maxSide() int                                        // at most sideMax; Windows 10 takes only 2,600
}

// imageText: what text recognition finds in a picture, a scan or a photo
func imageText(o recognizer, data []byte) (string, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if o == nil || min(c.Width, c.Height) < sideMin {
		return "", nil
	}
	if c.Width*c.Height > pixelsMax {
		return "", errors.New("Bild zu groß")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	return recognize(o, turn(fit(grey(img), o.maxSide()), orientation(data)), time.Now().Add(softLimit))
}

var reRealWord = regexp.MustCompile(`[\p{L}\p{N}]{3}`)

// recognize: the text of an image, "" if it holds none. In photos single letters are found where there are none.
func recognize(o recognizer, img *image.Gray, end time.Time) (string, error) {
	s, err := o.text(img, end)
	if err != nil || !reRealWord.MatchString(s) {
		return "", err
	}
	return clean(s), nil
}

// grey: the image in shades of grey, what is transparent becomes white
func grey(img image.Image) *image.Gray {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewGray(image.Rect(0, 0, w, h))
	switch m := img.(type) {
	case *image.YCbCr: // photos: the brightness stands there already
		for y := range h {
			o := m.YOffset(b.Min.X, b.Min.Y+y)
			copy(out.Pix[y*w:(y+1)*w], m.Y[o:o+w])
		}
		return out
	case *image.Gray:
		for y := range h {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			copy(out.Pix[y*w:(y+1)*w], m.Pix[o:o+w])
		}
		return out
	}
	rgba := image.NewRGBA(out.Rect)
	draw.Draw(rgba, rgba.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(rgba, rgba.Rect, img, b.Min, draw.Over)
	greyPix(out.Pix, rgba.Pix)
	return out
}

// greyPix: RGBA, 4 bytes per pixel, on white. Opaque pixels are the same with and without premultiplied alpha, and for
// the others (pages of a PDF) the difference does not matter here.
func greyPix(dst, src []byte) {
	for i := range dst {
		p := src[4*i : 4*i+4 : 4*i+4]
		v := (299*uint32(p[0]) + 587*uint32(p[1]) + 114*uint32(p[2])) / 1000
		a := uint32(p[3])
		dst[i] = byte(min(255, v*a/255+255-a))
	}
}

// fit: into the size text recognition works best with
func fit(img *image.Gray, limit int) *image.Gray {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	switch side := max(w, h); {
	case side > limit:
		w, h = max(1, w*limit/side), max(1, h*limit/side)
	case side < sideSmall:
		w, h = 2*w, 2*h
	default:
		return img
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(rgba, rgba.Rect, img, img.Rect, draw.Src, nil)
	out := image.NewGray(rgba.Rect)
	for i := range out.Pix {
		out.Pix[i] = rgba.Pix[4*i]
	}
	return out
}

// turn: the image upright. o as in Exif: 1 upright, 3 upside down, 6 and 8 on its side, 2, 4, 5 and 7 mirrored too
func turn(img *image.Gray, o int) *image.Gray {
	if o < 2 || o > 8 {
		return img
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	tw, th := w, h
	if o >= 5 {
		tw, th = h, w
	}
	out := image.NewGray(image.Rect(0, 0, tw, th))
	for y := range h {
		for x := range w {
			var tx, ty int
			switch o {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			out.Pix[ty*tw+tx] = img.Pix[y*w+x]
		}
	}
	return out
}

// orientation of a photo as the camera noted it in the JPEG (Exif, tag 0x0112): phones store a page photographed
// upright lying on its side. 1 if there is no note.
func orientation(jpeg []byte) int {
	if len(jpeg) < 4 || jpeg[0] != 0xff || jpeg[1] != 0xd8 {
		return 1
	}
	for b := jpeg[2:]; len(b) >= 4 && b[0] == 0xff; {
		n := int(binary.BigEndian.Uint16(b[2:]))
		if b[1] == 0xda || n < 2 || len(b) < 2+n { // the picture itself begins
			break
		}
		if s := b[4 : 2+n]; b[1] == 0xe1 && bytes.HasPrefix(s, []byte("Exif\x00\x00")) {
			return tiffOrientation(s[6:])
		}
		b = b[2+n:]
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.LittleEndian
	if t[0] == 'M' {
		order = binary.BigEndian
	}
	at := int64(order.Uint32(t[4:]))
	if at+2 > int64(len(t)) {
		return 1
	}
	n := int(order.Uint16(t[at:]))
	for e := t[at+2:]; n > 0 && len(e) >= 12; n, e = n-1, e[12:] {
		if order.Uint16(e) == 0x0112 {
			return int(order.Uint16(e[8:]))
		}
	}
	return 1
}
