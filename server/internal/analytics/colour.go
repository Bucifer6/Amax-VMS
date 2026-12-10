package analytics

import (
	"image"
	"math"
)

// Colours are the names the footage search knows, in a fixed order.
var Colours = []string{"black", "white", "grey", "red", "orange", "yellow", "green", "blue", "purple", "pink", "brown"}

// colourName names an RGB colour (0 to 255 each) with one of Colours.
func colourName(r, g, b float64) string {
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	v := mx / 255
	s := 0.0
	if mx > 0 {
		s = (mx - mn) / mx
	}
	// Dark, light and unsaturated colours first: camera pictures are often
	// dull, so saturation needs to be fairly clear to count.
	switch {
	case v < 0.2:
		return "black"
	case s < 0.18 && v > 0.75:
		return "white"
	case s < 0.18:
		if v < 0.32 {
			return "black"
		}
		return "grey"
	}
	var h float64
	switch mx {
	case r:
		h = math.Mod((g-b)/(mx-mn), 6)
	case g:
		h = (b-r)/(mx-mn) + 2
	default:
		h = (r-g)/(mx-mn) + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	switch {
	case h < 15 || h >= 340:
		if s < 0.45 && v > 0.7 {
			return "pink"
		}
		if v < 0.45 {
			return "brown"
		}
		return "red"
	case h < 40:
		if v < 0.6 {
			return "brown"
		}
		return "orange"
	case h < 70:
		if v < 0.45 {
			return "brown"
		}
		return "yellow"
	case h < 170:
		return "green"
	case h < 255:
		return "blue"
	case h < 290:
		return "purple"
	default:
		return "pink"
	}
}

// dominantColour names the commonest colour in part of a picture, given
// as fractions of rect (x0, y0, x1, y1), or "" when no colour has a clear
// share. Colours seen often in the background of most pictures (greys)
// need a bigger share than strong colours to win.
func dominantColour(img image.Image, rect image.Rectangle, part [4]float64) string {
	w, h := rect.Dx(), rect.Dy()
	r := image.Rect(rect.Min.X+int(part[0]*float64(w)), rect.Min.Y+int(part[1]*float64(h)),
		rect.Min.X+int(part[2]*float64(w)), rect.Min.Y+int(part[3]*float64(h))).Intersect(img.Bounds())
	if r.Empty() {
		return ""
	}
	counts := map[string]int{}
	total := 0
	step := max(1, min(r.Dx(), r.Dy())/24)
	for y := r.Min.Y; y < r.Max.Y; y += step {
		for x := r.Min.X; x < r.Max.X; x += step {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			counts[colourName(float64(cr>>8), float64(cg>>8), float64(cb>>8))]++
			total++
		}
	}
	best, bestN := "", 0
	for _, c := range Colours {
		n := counts[c]
		if c == "grey" || c == "black" || c == "white" {
			n = n * 2 / 3
		}
		if n > bestN {
			best, bestN = c, n
		}
	}
	if total == 0 || counts[best]*100 < total*25 {
		return ""
	}
	return best
}
