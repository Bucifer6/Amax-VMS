package analytics

import (
	"context"
	"image"
	"math"
)

// People and vehicles far from the camera are small: the detector sees
// the whole picture shrunk to 416 pixels wide, where someone 60 pixels
// tall in a 1080p picture is 23 pixels, too few for it to know them.
// While something moves in a small part of the picture, the detector
// also looks at a square around the movement at full size, where they
// are several times bigger, and what it finds there is added to what it
// found in the whole picture.

// closerMaxShare is the largest share of the picture a closer look may
// cover; past it the closer look gains too little to be worth the time.
const closerMaxShare = 0.45

// closerFrom is the smallest side of a closer look as a share of the
// picture's longer side, so the detector still sees what is around the
// movement (a walking person's legs move more than their head).
const closerFrom = 0.25

// closerArea is the square to look at closer for movement in box (as
// fractions of the picture), in pixels of b; ok is false when the
// movement is too big for a closer look to help.
func closerArea(b image.Rectangle, box [4]float64) (r image.Rectangle, ok bool) {
	W, H := float64(b.Dx()), float64(b.Dy())
	if W < 64 || H < 64 || box[2] <= box[0] || box[3] <= box[1] {
		return image.Rectangle{}, false
	}
	bw, bh := (box[2]-box[0])*W, (box[3]-box[1])*H
	side := math.Max(math.Max(bw, bh)*1.6, closerFrom*math.Max(W, H))
	side = math.Min(side, math.Min(W, H))
	if side*side > closerMaxShare*W*H {
		return image.Rectangle{}, false
	}
	cx, cy := (box[0]+box[2])/2*W, (box[1]+box[3])/2*H
	x0 := math.Min(math.Max(cx-side/2, 0), W-side)
	y0 := math.Min(math.Max(cy-side/2, 0), H-side)
	r = image.Rect(int(x0), int(y0), int(x0+side), int(y0+side)).Add(b.Min)
	return r.Intersect(b), true
}

type subImager interface {
	SubImage(r image.Rectangle) image.Image
}

// detectCloser runs det on the whole picture and, when focus is set, on
// a closer look around it, and joins what both found.
func detectCloser(ctx context.Context, det Detector, img image.Image, focus *[4]float64) ([]Detection, error) {
	found, err := det.Detect(ctx, img)
	if err != nil || focus == nil {
		return found, err
	}
	sub, ok := img.(subImager)
	if !ok {
		return found, nil
	}
	b := img.Bounds()
	r, ok := closerArea(b, *focus)
	if !ok || r.Empty() {
		return found, nil
	}
	more, err := det.Detect(ctx, sub.SubImage(r))
	if err != nil || len(more) == 0 {
		// The whole picture's finds stand on their own.
		return found, nil
	}
	W, H := float64(b.Dx()), float64(b.Dy())
	ox, oy := float64(r.Min.X-b.Min.X), float64(r.Min.Y-b.Min.Y)
	rw, rh := float64(r.Dx()), float64(r.Dy())
	out := found
	for _, d := range more {
		d.Box = [4]float64{
			(ox + d.Box[0]*rw) / W, (oy + d.Box[1]*rh) / H,
			(ox + d.Box[2]*rw) / W, (oy + d.Box[3]*rh) / H,
		}
		dup := -1
		for i, f := range out {
			if f.Kind == d.Kind && f.Custom == d.Custom && (f.Kind != "" || f.Class == d.Class) && sameThing(f.Box, d.Box) {
				dup = i
				break
			}
		}
		switch {
		case dup < 0:
			out = append(out, d)
		case d.Score > out[dup].Score:
			// The closer look sees it better: its outline and score win.
			out[dup] = d
		}
	}
	return out, nil
}

// sameThing reports whether two outlines of the same kind are one thing:
// they overlap mostly, or one lies mostly inside the other, as the whole
// picture's rough outline often holds the closer look's tighter one.
func sameThing(a, b [4]float64) bool {
	if iou(a, b) > 0.4 {
		return true
	}
	inter := math.Max(0, math.Min(a[2], b[2])-math.Max(a[0], b[0])) * math.Max(0, math.Min(a[3], b[3])-math.Max(a[1], b[1]))
	smaller := math.Min((a[2]-a[0])*(a[3]-a[1]), (b[2]-b[0])*(b[3]-b[1]))
	return smaller > 0 && inter/smaller > 0.7
}
