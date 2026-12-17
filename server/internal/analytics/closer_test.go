package analytics

import (
	"context"
	"image"
	"math"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestCloserArea(t *testing.T) {
	b := image.Rect(0, 0, 1920, 1080)
	// A person walking far away: a square around them, a quarter of the
	// picture's width, with them in the middle.
	r, ok := closerArea(b, [4]float64{0.5, 0.5, 0.52, 0.58})
	if !ok || r.Dx() != 480 || r.Dy() != 480 {
		t.Fatalf("small movement: %v %v", r, ok)
	}
	if cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2; math.Abs(float64(cx)-0.51*1920) > 2 || math.Abs(float64(cy)-0.54*1080) > 2 {
		t.Errorf("not centred: %v", r)
	}
	// At the edge it stays inside the picture.
	r, ok = closerArea(b, [4]float64{0.97, 0.9, 1, 1})
	if !ok || !r.In(b) || r.Dx() != 480 || r.Dy() != 480 {
		t.Errorf("edge: %v %v", r, ok)
	}
	// Movement over much of the picture: the whole picture does.
	if _, ok := closerArea(b, [4]float64{0.1, 0.1, 0.6, 0.9}); ok {
		t.Error("big movement got a closer look")
	}
	if _, ok := closerArea(b, [4]float64{}); ok {
		t.Error("no movement got a closer look")
	}
	// Pictures that don't start at 0, 0.
	off := image.Rect(100, 50, 2020, 1130)
	r, ok = closerArea(off, [4]float64{0, 0, 0.02, 0.02})
	if !ok || r.Min != off.Min {
		t.Errorf("offset picture: %v", r)
	}
}

// smallOnly finds a person only in pictures under 1000 pixels wide, as
// the detector misses people who are small in a big picture.
type smallOnly struct{ calls []image.Rectangle }

func (d *smallOnly) Detect(_ context.Context, img image.Image) ([]Detection, error) {
	d.calls = append(d.calls, img.Bounds())
	out := []Detection{{Kind: "vehicle", Class: "car", Score: 0.8, Box: [4]float64{0, 0, 0.2, 0.2}}}
	if img.Bounds().Dx() < 1000 {
		// In the middle of whatever it was shown, and a second look at
		// the car (which the whole picture also saw) less sure.
		out = []Detection{
			{Kind: "person", Class: "person", Score: 0.7, Box: [4]float64{0.45, 0.4, 0.55, 0.6}},
		}
	}
	return out, nil
}

func TestDetectCloserFindsSmallPeople(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	det := &smallOnly{}
	got, err := detectCloser(context.Background(), det, img, nil)
	if err != nil || len(got) != 1 || len(det.calls) != 1 {
		t.Fatalf("without movement: %v %v", got, err)
	}
	det.calls = nil
	focus := [4]float64{0.5, 0.5, 0.52, 0.58}
	got, err = detectCloser(context.Background(), det, img, &focus)
	if err != nil || len(det.calls) != 2 || len(got) != 2 {
		t.Fatalf("with movement: %v %v (%v)", got, err, det.calls)
	}
	p := got[1]
	if p.Kind != "person" {
		t.Fatalf("got %v", got)
	}
	// The person is in the middle of the closer look, which is in the
	// middle of the movement: back on the whole picture.
	cx, cy := (p.Box[0]+p.Box[2])/2, (p.Box[1]+p.Box[3])/2
	if math.Abs(cx-0.51) > 0.01 || math.Abs(cy-0.54) > 0.01 {
		t.Errorf("person at %.3f, %.3f; box %v", cx, cy, p.Box)
	}
	if w := (p.Box[2] - p.Box[0]) * 1920; math.Abs(w-48) > 1 {
		t.Errorf("person %v pixels wide, want 48", w)
	}
}

// both finds the same person in the whole picture and the closer look.
type both struct{}

func (both) Detect(_ context.Context, img image.Image) ([]Detection, error) {
	b := img.Bounds()
	if b.Dx() == 1920 {
		return []Detection{{Kind: "person", Class: "person", Score: 0.5, Box: [4]float64{0.49, 0.49, 0.53, 0.59}}}, nil
	}
	// The same person in the closer look.
	r, _ := closerArea(image.Rect(0, 0, 1920, 1080), [4]float64{0.5, 0.5, 0.52, 0.58})
	x := func(v float64) float64 { return (v*1920 - float64(r.Min.X)) / float64(r.Dx()) }
	y := func(v float64) float64 { return (v*1080 - float64(r.Min.Y)) / float64(r.Dy()) }
	return []Detection{{Kind: "person", Class: "person", Score: 0.9, Box: [4]float64{x(0.5), y(0.5), x(0.52), y(0.58)}}}, nil
}

func TestDetectCloserKeepsOneOfTheSame(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	focus := [4]float64{0.5, 0.5, 0.52, 0.58}
	got, err := detectCloser(context.Background(), both{}, img, &focus)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v %v", got, err)
	}
	if got[0].Score != 0.9 || math.Abs(got[0].Box[0]-0.5) > 0.002 {
		t.Errorf("the closer look's sharper find should win: %v", got[0])
	}
}

func TestAnalysisProfile(t *testing.T) {
	s := func(w int) store.Stream { return store.Stream{Width: w} }
	for _, c := range []struct {
		in   []store.Stream
		want int
	}{
		{[]store.Stream{s(1920), s(640)}, 1920},
		{[]store.Stream{s(3840), s(1280), s(640)}, 1280},
		{[]store.Stream{s(640), s(1024), s(2560)}, 1024},
		{[]store.Stream{s(352), s(704)}, 704},
		{[]store.Stream{s(0), s(1280)}, 1280},
		{[]store.Stream{s(0)}, 0},
	} {
		if got := analysisProfile(c.in).Width; got != c.want {
			t.Errorf("%v: got %d, want %d", c.in, got, c.want)
		}
	}
}
