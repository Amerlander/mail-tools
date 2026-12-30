package desktop

import "image"

// Template is the envelope for the menu bar of the Mac: a shape without colour, which macOS fills with that of the bar.
// Busy with a dot, as in Symbol.
func Template(size int, busy bool) *image.NRGBA {
	const ss = 4 // samples per pixel and direction, for smooth edges
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			n := 0
			for sy := range ss {
				for sx := range ss {
					if inTemplate((float64(x)+(float64(sx)+0.5)/ss)/float64(size), (float64(y)+(float64(sy)+0.5)/ss)/float64(size), busy) {
						n++
					}
				}
			}
			img.Pix[img.PixOffset(x, y)+3] = byte(n * 255 / (ss * ss))
		}
	}
	return img
}

// inTemplate: is there ink at (x, y) in the unit square?
func inTemplate(x, y float64, busy bool) bool {
	const left, right, top, bottom, round = 0.05, 0.95, 0.18, 0.82, 0.1
	if busy {
		d := (x-0.8)*(x-0.8) + (y-0.76)*(y-0.76)
		if d <= 0.17*0.17 {
			return true
		}
		if d <= 0.25*0.25 { // a gap around the dot
			return false
		}
	}
	dx := max(0, left+round-x, x-(right-round))
	dy := max(0, top+round-y, y-(bottom-round))
	if dx*dx+dy*dy > round*round || x < left || x > right || y < top || y > bottom {
		return false
	}
	flap := top + 0.08 + (0.45-abs(x-0.5))*0.34/0.45 // from the upper corners to the middle
	return abs(y-flap) >= 0.045
}
