// Package analytics runs the server's own video analytics on still frames
// from each camera: motion detection in zones, and object detection when
// a model is installed.
package analytics

import (
	"image"
	"math"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// gridWidth is how many cells wide a frame is compared at; small enough
// to be quick and to ignore noise, big enough for a person at 30 m.
const gridWidth = 96

// Motion finds movement by comparing each frame with a slowly updated
// background, on a coarse grey grid, inside the zones.
type Motion struct {
	Sensitivity int
	Zones       []store.Zone
	// Start is how many changed frames in a row start motion; Hold how many
	// still frames end it. Defaults 2 and 5.
	Start, Hold int

	w, h      int
	bg        []float32
	mask      []bool
	maskCells int
	on        bool
	hits      int
	misses    int
	// Box is the area that changed in the last frame, as fractions of the
	// picture: x0, y0, x1, y1.
	Box [4]float64
}

// thresholds returns the grey difference a cell must change by, and the
// share of the zone cells that must change, for a sensitivity.
func thresholds(s int) (pixel float32, area float64) {
	if s < 1 || s > 10 {
		s = 5
	}
	return float32(45 - 3*s), 0.0015 * float64(11-s)
}

// Feed takes the next frame and reports whether there is motion now.
func (m *Motion) Feed(img image.Image) bool {
	b := img.Bounds()
	if b.Dx() < 2 || b.Dy() < 2 {
		return m.on
	}
	w := gridWidth
	h := int(math.Round(float64(gridWidth) * float64(b.Dy()) / float64(b.Dx())))
	h = min(max(h, 8), 128)
	if w != m.w || h != m.h {
		m.reset(w, h)
	}
	cells := grey(img, w, h)
	if m.bg == nil {
		m.bg = cells
		return m.on
	}
	pixel, area := thresholds(m.Sensitivity)
	changed, changedAll := 0, 0
	x0, y0, x1, y1 := w, h, -1, -1
	for i, v := range cells {
		d := v - m.bg[i]
		if d < 0 {
			d = -d
		}
		moved := d > pixel
		if moved {
			changedAll++
			if m.mask[i] {
				changed++
				x, y := i%w, i/w
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			}
		}
		// Learn slowly where things change, so a parked car becomes
		// background in a minute or two rather than at once.
		rate := float32(0.1)
		if moved {
			rate = 0.02
		}
		m.bg[i] += (v - m.bg[i]) * rate
	}
	// Most of the picture changing at once is light, not movement: lights
	// on, the IR filter switching, a cloud. Start again from this frame.
	if float64(changedAll) > 0.6*float64(len(cells)) {
		copy(m.bg, cells)
		m.hits = 0
		return m.on
	}
	if m.maskCells > 0 && float64(changed) >= area*float64(m.maskCells) && changed >= 2 {
		m.hits++
		m.misses = 0
		m.Box = [4]float64{float64(x0) / float64(w), float64(y0) / float64(h), float64(x1+1) / float64(w), float64(y1+1) / float64(h)}
	} else {
		m.hits = 0
		m.misses++
	}
	start, hold := m.Start, m.Hold
	if start <= 0 {
		start = 2
	}
	if hold <= 0 {
		hold = 5
	}
	if !m.on && m.hits >= start {
		m.on = true
	} else if m.on && m.misses >= hold {
		m.on = false
	}
	return m.on
}

// Active reports whether motion is going on.
func (m *Motion) Active() bool { return m.on }

func (m *Motion) reset(w, h int) {
	m.w, m.h, m.bg = w, h, nil
	m.mask = make([]bool, w*h)
	m.maskCells = 0
	for i := range m.mask {
		x := (float64(i%w) + 0.5) / float64(w)
		y := (float64(i/w) + 0.5) / float64(h)
		in := len(m.Zones) == 0
		for _, z := range m.Zones {
			if z.Contains(x, y) {
				in = true
				break
			}
		}
		m.mask[i] = in
		if in {
			m.maskCells++
		}
	}
}

// grey shrinks a frame to w by h cells of average brightness, sampling up
// to 4 by 4 pixels a cell.
func grey(img image.Image, w, h int) []float32 {
	b := img.Bounds()
	out := make([]float32, w*h)
	yc, isYCbCr := img.(*image.YCbCr)
	gray, isGray := img.(*image.Gray)
	for cy := range h {
		py0 := b.Min.Y + cy*b.Dy()/h
		py1 := b.Min.Y + (cy+1)*b.Dy()/h
		for cx := range w {
			px0 := b.Min.X + cx*b.Dx()/w
			px1 := b.Min.X + (cx+1)*b.Dx()/w
			sx := max(1, (px1-px0)/4)
			sy := max(1, (py1-py0)/4)
			var sum, n float32
			for y := py0; y < py1; y += sy {
				for x := px0; x < px1; x += sx {
					var v uint8
					switch {
					case isYCbCr:
						v = yc.Y[yc.YOffset(x, y)]
					case isGray:
						v = gray.Pix[gray.PixOffset(x, y)]
					default:
						r, g, bb, _ := img.At(x, y).RGBA()
						v = uint8((19595*r + 38470*g + 7471*bb + 1<<15) >> 24)
					}
					sum += float32(v)
					n++
				}
			}
			if n > 0 {
				out[cy*w+cx] = sum / n
			}
		}
	}
	return out
}
