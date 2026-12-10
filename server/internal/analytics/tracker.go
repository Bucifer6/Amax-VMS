package analytics

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// carried are the detector classes a person can be seen with.
var carried = []string{"backpack", "handbag", "suitcase", "umbrella"}

// track is one person or vehicle followed from picture to picture.
type track struct {
	kind     string
	classes  map[string]float64 // score per class seen, for the vote
	box      [4]float64
	first    time.Time
	last     time.Time
	misses   int
	peak     float64
	best     float64 // score times area of the clearest sighting
	picture  []byte
	colour   string
	upper    string
	lower    string
	carrying map[string]bool
	reported bool
}

// tracker follows people and vehicles through one camera's pictures and
// hands each one over, described, when it leaves.
type tracker struct {
	cam    int64
	tracks []*track
	// MaxMisses is how many pictures without an object end it; default 3.
	maxMisses int
	// Gone ends an object not seen for this long, as when the detector
	// stops with the motion; default 15 s.
	gone time.Duration
	// Longest reports an object that stays this long (a parked car) and
	// keeps following it without reporting again; default 5 min.
	longest time.Duration
}

func newTracker(cam int64) *tracker {
	return &tracker{cam: cam, maxMisses: 3, gone: 15 * time.Second, longest: 5 * time.Minute}
}

// update matches a picture's detections to the objects followed so far
// and returns objects that have ended.
func (t *tracker) update(dets []Detection, img image.Image, now time.Time) []store.Object {
	var mains, extras []Detection
	for _, d := range dets {
		switch {
		case d.Kind != "":
			mains = append(mains, d)
		case slices.Contains(carried, d.Class):
			extras = append(extras, d)
		}
	}
	type pair struct {
		ti, di int
		score  float64
	}
	var pairs []pair
	for ti, tr := range t.tracks {
		for di, d := range mains {
			if d.Kind != tr.kind {
				continue
			}
			if s := closeness(tr.box, d.Box); s > 0 {
				pairs = append(pairs, pair{ti, di, s})
			}
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].score > pairs[j].score })
	usedT := make([]bool, len(t.tracks))
	usedD := make([]bool, len(mains))
	var seen []*track
	for _, p := range pairs {
		if usedT[p.ti] || usedD[p.di] {
			continue
		}
		usedT[p.ti], usedD[p.di] = true, true
		tr := t.tracks[p.ti]
		tr.see(mains[p.di], img, now)
		seen = append(seen, tr)
	}
	for ti, tr := range t.tracks {
		if !usedT[ti] {
			tr.misses++
		}
	}
	for di, d := range mains {
		if usedD[di] {
			continue
		}
		tr := &track{kind: d.Kind, classes: map[string]float64{}, first: now, carrying: map[string]bool{}}
		tr.see(d, img, now)
		t.tracks = append(t.tracks, tr)
		seen = append(seen, tr)
	}
	// Things carried belong to the person whose box holds their middle.
	for _, e := range extras {
		cx, cy := (e.Box[0]+e.Box[2])/2, (e.Box[1]+e.Box[3])/2
		for _, tr := range seen {
			if tr.kind != "person" {
				continue
			}
			w, h := tr.box[2]-tr.box[0], tr.box[3]-tr.box[1]
			if cx >= tr.box[0]-0.15*w && cx <= tr.box[2]+0.15*w && cy >= tr.box[1] && cy <= tr.box[3]+0.05*h {
				tr.carrying[e.Class] = true
				break
			}
		}
	}
	return t.expire(now)
}

// expire returns objects that have ended, and long-stayers to report.
func (t *tracker) expire(now time.Time) []store.Object {
	var out []store.Object
	keep := t.tracks[:0]
	for _, tr := range t.tracks {
		ended := tr.misses >= t.maxMisses || now.Sub(tr.last) > t.gone
		if ended || (!tr.reported && now.Sub(tr.first) >= t.longest) {
			if !tr.reported {
				out = append(out, tr.object(t.cam))
				tr.reported = true
			}
		}
		if !ended {
			keep = append(keep, tr)
		}
	}
	t.tracks = keep
	return out
}

// flush ends every object, as when the camera's analytics stop.
func (t *tracker) flush() []store.Object {
	var out []store.Object
	for _, tr := range t.tracks {
		if !tr.reported {
			out = append(out, tr.object(t.cam))
		}
	}
	t.tracks = nil
	return out
}

func (tr *track) see(d Detection, img image.Image, now time.Time) {
	tr.box, tr.last, tr.misses = d.Box, now, 0
	tr.classes[d.Class] += d.Score
	tr.peak = math.Max(tr.peak, d.Score)
	area := (d.Box[2] - d.Box[0]) * (d.Box[3] - d.Box[1])
	// Boxes cut off by the edge of the picture show only part of the object.
	edge := 1.0
	if d.Box[0] < 0.01 || d.Box[1] < 0.01 || d.Box[2] > 0.99 || d.Box[3] > 0.99 {
		edge = 0.5
	}
	if v := d.Score * math.Sqrt(area) * edge; v > tr.best || tr.picture == nil {
		tr.best = v
		tr.describe(d, img)
	}
}

// describe keeps a picture of the object and its colours.
func (tr *track) describe(d Detection, img image.Image) {
	b := img.Bounds()
	px := func(f float64, n int, o int) int { return o + int(math.Round(f*float64(n))) }
	box := image.Rect(px(d.Box[0], b.Dx(), b.Min.X), px(d.Box[1], b.Dy(), b.Min.Y), px(d.Box[2], b.Dx(), b.Min.X), px(d.Box[3], b.Dy(), b.Min.Y))
	if box.Dx() < 4 || box.Dy() < 4 {
		return
	}
	if tr.kind == "vehicle" {
		tr.colour = dominantColour(img, box, [4]float64{0.15, 0.25, 0.85, 0.75})
	} else {
		tr.upper = dominantColour(img, box, [4]float64{0.25, 0.18, 0.75, 0.5})
		tr.lower = dominantColour(img, box, [4]float64{0.3, 0.55, 0.7, 0.88})
	}
	padX, padY := box.Dx()/10, box.Dy()/10
	tr.picture = thumbnail(img, image.Rect(box.Min.X-padX, box.Min.Y-padY, box.Max.X+padX, box.Max.Y+padY).Intersect(b), 192)
}

func (tr *track) object(cam int64) store.Object {
	class, best := "", 0.0
	for c, s := range tr.classes {
		if s > best || (s == best && c < class) {
			class, best = c, s
		}
	}
	o := store.Object{CameraID: cam, Kind: tr.kind, Class: class, Started: tr.first, Ended: tr.last,
		Colour: tr.colour, Upper: tr.upper, Lower: tr.lower, Score: tr.peak, Picture: tr.picture}
	for _, c := range carried {
		if tr.carrying[c] {
			o.Carrying = append(o.Carrying, c)
		}
	}
	return o
}

// closeness scores how likely two boxes, a picture apart, are the same
// object: their overlap, or for boxes that moved apart, a small score
// that falls with the distance between their middles.
func closeness(a, b [4]float64) float64 {
	if v := iou(a, b); v > 0.1 {
		return v
	}
	ax, ay := (a[0]+a[2])/2, (a[1]+a[3])/2
	bx, by := (b[0]+b[2])/2, (b[1]+b[3])/2
	diag := math.Hypot(a[2]-a[0], a[3]-a[1])
	d := math.Hypot(ax-bx, ay-by)
	if diag == 0 || d > diag {
		return 0
	}
	return 0.1 * (1 - d/diag)
}

func iou(a, b [4]float64) float64 {
	x0, y0 := math.Max(a[0], b[0]), math.Max(a[1], b[1])
	x1, y1 := math.Min(a[2], b[2]), math.Min(a[3], b[3])
	inter := math.Max(0, x1-x0) * math.Max(0, y1-y0)
	union := (a[2]-a[0])*(a[3]-a[1]) + (b[2]-b[0])*(b[3]-b[1]) - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

// thumbnail cuts r out of img, scales it so its longer side is at most
// size pixels, and returns it as a JPEG.
func thumbnail(img image.Image, r image.Rectangle, size int) []byte {
	if r.Empty() {
		return nil
	}
	scale := math.Min(1, float64(size)/float64(max(r.Dx(), r.Dy())))
	w, h := max(1, int(float64(r.Dx())*scale)), max(1, int(float64(r.Dy())*scale))
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		sy := r.Min.Y + min(int((float64(y)+0.5)/scale), r.Dy()-1)
		for x := range w {
			sx := r.Min.X + min(int((float64(x)+0.5)/scale), r.Dx()-1)
			out.Set(x, y, color.RGBAModel.Convert(img.At(sx, sy)))
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 80}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// idle reports whether no object is being followed; a nil tracker is idle.
func (t *tracker) idle() bool { return t == nil || len(t.tracks) == 0 }
