package analytics

import (
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Mask covers a camera's privacy zones in a picture with black, so what
// live view hides is not in the pictures the server looks at, keeps or
// serves: object pictures, look-alike searches and stills. It covers them
// whether or not the camera hides them too, as a camera that says it does
// may still send its snapshots without. With nothing to cover it returns
// img itself.
func Mask(img image.Image, p *store.Privacy) image.Image {
	if p == nil || len(p.Zones) == 0 {
		return img
	}
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	w, h := b.Dx(), b.Dy()
	var xs []float64
	for _, z := range p.Zones {
		pts := z.Points
		if len(pts) < 3 {
			continue
		}
		for y := range h {
			// Where the zone's edges cross the middle of this row, as
			// store.Zone.Contains counts them: a pixel is covered when
			// its middle is in the zone.
			fy := (float64(y) + 0.5) / float64(h)
			xs = xs[:0]
			for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
				if (pts[i][1] > fy) != (pts[j][1] > fy) {
					xs = append(xs, (pts[j][0]-pts[i][0])*(fy-pts[i][1])/(pts[j][1]-pts[i][1])+pts[i][0])
				}
			}
			slices.Sort(xs)
			for k := 0; k+1 < len(xs); k += 2 {
				x0 := max(0, int(math.Ceil(xs[k]*float64(w)-0.5)))
				x1 := min(w, int(math.Ceil(xs[k+1]*float64(w)-0.5)))
				row := out.PixOffset(b.Min.X, b.Min.Y+y)
				for i := row + 4*x0; i < row+4*x1; i += 4 {
					out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = 0, 0, 0, 0xff
				}
			}
		}
	}
	return out
}
