package desktop

import "image"

// The symbol of Mail-Tools: an envelope of paper on ink, as in packages/ui/public/favicon.svg; busy with a dot in the green
// that says "runs" on ink, and with a larger one in amber while an agent waits for an answer (DESIGN.md). Drawn at run time for the notification area; cmd/mail-tools/winres/symbol.go makes the
// program file's icon of it.

type rgba struct{ r, g, b, a float64 }

var (
	tinte  = rgba{0x1b, 0x1c, 0x1d, 255}
	papier = rgba{0xfa, 0xfa, 0xfa, 255}
	gruen  = rgba{0x79, 0xc3, 0xa5, 255}
	gelb   = rgba{0xf0, 0xb7, 0x61, 255}
)

// Dot at the symbol.
type Dot int

const (
	NoDot Dot = iota
	BusyDot
	AskingDot
)

// farbe an der Stelle (x, y) im Einheitsquadrat
func farbe(x, y float64, dot Dot) rgba {
	var c rgba
	// abgerundetes Quadrat
	r := 0.22
	dx := max(0, max(0.04+r-x, x-(0.96-r)))
	dy := max(0, max(0.04+r-y, y-(0.96-r)))
	if dx*dx+dy*dy <= r*r && x >= 0.04 && x <= 0.96 && y >= 0.04 && y <= 0.96 {
		c = tinte
	}
	// Umschlag
	if x >= 0.2 && x <= 0.8 && y >= 0.3 && y <= 0.72 {
		c = papier
		// Lasche: V von den oberen Ecken zur Mitte
		ly := 0.3 + (0.3-abs(x-0.5))*0.22/0.3
		if abs(y-ly) < 0.06 {
			c = tinte
		}
	}
	if dot != NoDot {
		at, r, voll := 0.78, 0.18, gruen
		if dot == AskingDot {
			at, r, voll = 0.72, 0.27, gelb
		}
		d := (x-at)*(x-at) + (y-at)*(y-at)
		if d <= (r+0.07)*(r+0.07) {
			c = tinte
		}
		if d <= r*r {
			c = voll
		}
	}
	return c
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// Symbol zeichnet das Symbol in size x size Pixeln.
func Symbol(size int, dot Dot) *image.NRGBA {
	const ss = 4 // Unterabtastung fuer glatte Kanten
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			var sum rgba
			for sy := range ss {
				for sx := range ss {
					c := farbe((float64(x)+(float64(sx)+0.5)/ss)/float64(size), (float64(y)+(float64(sy)+0.5)/ss)/float64(size), dot)
					sum.r += c.r * c.a
					sum.g += c.g * c.a
					sum.b += c.b * c.a
					sum.a += c.a
				}
			}
			px := img.Pix[img.PixOffset(x, y):]
			if sum.a > 0 {
				px[0], px[1], px[2] = byte(sum.r/sum.a), byte(sum.g/sum.a), byte(sum.b/sum.a)
			}
			px[3] = byte(sum.a / (ss * ss))
		}
	}
	return img
}
