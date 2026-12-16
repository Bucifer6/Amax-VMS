// Package analytics runs the server's own video analytics on still frames
// from each camera: motion detection in zones, and object detection when
// a model is installed.
package analytics

import (
	"image"
	"math"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// gridWidth is how many cells wide a frame is compared at; small enough
// to be quick and to ignore noise, big enough for a person at 30 m.
const gridWidth = 96

// Motion finds movement by comparing each frame with a slowly updated
// background, on a coarse grey grid, inside the zones.
type Motion struct {
	Sensitivity int
	// Threshold is how much of the zones must change, 1 to 10; 0 follows
	// Sensitivity. See store.MotionArea.
	Threshold int
	Zones     []store.Zone
	// Ignore are areas to ignore, even inside a zone.
	Ignore []store.Zone
	// Start is how many changed frames in a row start motion; Hold how many
	// still frames end it. Defaults 2 and 5. See StartFrames.
	Start, Hold int

	w, h      int
	bg        []float32
	mask      []bool
	maskCells int
	// lookMask is the zones without the areas to ignore taken out, where
	// movement makes the server look for people and vehicles: areas to
	// ignore are for pixel motion only, and the analytics rules keep
	// their own areas. It is mask when there are no areas to ignore.
	lookMask  []bool
	lookCells int
	on        bool
	// seen is on and off like on, but starts after the default start and
	// counts movement in lookMask, so people and vehicles are looked for
	// while a longer Start runs, and in areas to ignore.
	seen   bool
	hits   int
	misses int
	// lookHits and lookMisses are hits and misses in lookMask.
	lookHits, lookMisses int
	// Box is the area that changed in the last frame, as fractions of the
	// picture: x0, y0, x1, y1.
	Box [4]float64
	// Level is the share of the watched cells (in a zone, or anywhere
	// without zones, and in no area to ignore) that changed in the last
	// frame, 0 to 1. A frame where most of the picture changed at once,
	// which is light rather than movement, counts as 0.
	Level float64
	// Need is the share of the watched cells that must change for the
	// frame to count as moving: the threshold, but at least 2 cells.
	Need float64
}

// NewMotion is pixel motion with a camera's settings, on pictures
// interval apart.
func NewMotion(a store.Analytics, interval time.Duration) *Motion {
	return &Motion{Sensitivity: a.Sensitivity, Threshold: a.Threshold, Zones: a.Zones, Ignore: a.IgnoreZones, Start: StartFrames(a.MotionSeconds, interval)}
}

// defaultStart is how many changed frames in a row start motion when
// Start is 0.
const defaultStart = 2

// StartFrames is Motion.Start for movement that must last seconds, with
// pictures interval apart: the seconds divided by the interval, rounded
// up. 0 seconds keeps the default of 2 pictures in a row.
func StartFrames(seconds int, interval time.Duration) int {
	if seconds <= 0 || interval <= 0 {
		return 0
	}
	d := time.Duration(seconds) * time.Second
	return max(1, int((d+interval-1)/interval))
}

func (m *Motion) start() int {
	if m.Start <= 0 {
		return defaultStart
	}
	return m.Start
}

// thresholds returns the grey difference a cell must change by, and the
// share of the zone cells that must change, for a sensitivity and
// threshold.
func thresholds(s, t int) (pixel float32, area float64) {
	return store.MotionPixel(s), store.MotionArea(s, t)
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
	pixel, area := thresholds(m.Sensitivity, m.Threshold)
	m.Need = area
	if m.maskCells > 0 {
		m.Need = max(area, 2/float64(m.maskCells))
	}
	cells := grey(img, w, h)
	if m.bg == nil {
		m.bg = cells
		return m.on
	}
	changed, changedAll, changedLook := 0, 0, 0
	x0, y0, x1, y1 := w, h, -1, -1
	for i, v := range cells {
		d := v - m.bg[i]
		if d < 0 {
			d = -d
		}
		moved := d > pixel
		if moved {
			changedAll++
			if m.lookMask[i] {
				changedLook++
			}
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
		m.hits, m.lookHits = 0, 0
		m.Level = 0
		return m.on
	}
	m.Level = 0
	if m.maskCells > 0 {
		m.Level = float64(changed) / float64(m.maskCells)
	}
	if m.maskCells > 0 && float64(changed) >= area*float64(m.maskCells) && changed >= 2 {
		m.hits++
		m.misses = 0
		m.Box = [4]float64{float64(x0) / float64(w), float64(y0) / float64(h), float64(x1+1) / float64(w), float64(y1+1) / float64(h)}
	} else {
		m.hits = 0
		m.misses++
	}
	if m.lookCells > 0 && float64(changedLook) >= area*float64(m.lookCells) && changedLook >= 2 {
		m.lookHits++
		m.lookMisses = 0
	} else {
		m.lookHits = 0
		m.lookMisses++
	}
	start, hold := m.start(), m.Hold
	if hold <= 0 {
		hold = 5
	}
	if !m.on && m.hits >= start {
		m.on = true
	} else if m.on && m.misses >= hold {
		m.on = false
	}
	if !m.seen && m.lookHits >= min(start, defaultStart) {
		m.seen = true
	} else if m.seen && m.lookMisses >= hold {
		m.seen = false
	}
	return m.on
}

// Active reports whether motion is going on.
func (m *Motion) Active() bool { return m.on }

// Moving reports whether something has moved long enough to look for
// people and vehicles: motion is on, or motion would be on with the
// default start. It comes on after the default start's changed frames in
// a row and, like motion, stays on until Hold still frames, even while a
// longer Start has not yet passed. So a camera whose movement must last
// 10 seconds still sees a person who walks through in 5, or who stops
// now and then. Movement in an area to ignore counts here, as it does
// not for Active, so a rule whose area lies in one still sees people.
// With the default Start and no areas to ignore it is the same as
// Active.
func (m *Motion) Moving() bool { return m.on || m.seen }

func (m *Motion) reset(w, h int) {
	m.w, m.h, m.bg = w, h, nil
	m.mask, m.maskCells = mask(w, h, m.Zones, m.Ignore)
	m.lookMask, m.lookCells = m.mask, m.maskCells
	if len(m.Ignore) > 0 {
		m.lookMask, m.lookCells = mask(w, h, m.Zones, nil)
	}
}

// mask marks the cells of a w by h grid that are watched, and counts
// them.
func mask(w, h int, zones, ignore []store.Zone) ([]bool, int) {
	out := make([]bool, w*h)
	n := 0
	for i := range out {
		x := (float64(i%w) + 0.5) / float64(w)
		y := (float64(i/w) + 0.5) / float64(h)
		if store.Watches(zones, ignore, x, y) {
			out[i] = true
			n++
		}
	}
	return out, n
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
