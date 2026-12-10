package analytics

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"
)

// street is a grey picture with a red-topped, black-legged person at x and
// a blue car.
func street(x int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for i := range img.Pix {
		img.Pix[i] = 128
	}
	fill := func(r image.Rectangle, c color.RGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for xx := r.Min.X; xx < r.Max.X; xx++ {
				img.Set(xx, y, c)
			}
		}
	}
	fill(image.Rect(x, 40, x+40, 100), color.RGBA{200, 30, 30, 255})
	fill(image.Rect(x, 100, x+40, 160), color.RGBA{15, 15, 20, 255})
	fill(image.Rect(250, 100, 370, 170), color.RGBA{30, 60, 200, 255})
	return img
}

func tbox(x0, y0, x1, y1 int) [4]float64 {
	return [4]float64{float64(x0) / 400, float64(y0) / 200, float64(x1) / 400, float64(y1) / 200}
}

func TestTrackerFollowsAndDescribes(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	tr := newTracker(7)
	var got []struct {
		kind, class, colour, upper, lower string
		carrying                          []string
		pic                               []byte
		start, end                        time.Time
	}
	for i := range 7 {
		x := 20 + i*15
		var dets []Detection
		if i < 4 {
			dets = []Detection{
				{Kind: "person", Class: "person", Score: 0.8, Box: tbox(x, 30, x+40, 165)},
				{Class: "backpack", Score: 0.6, Box: tbox(x+5, 50, x+35, 90)},
				{Kind: "vehicle", Class: "car", Score: 0.9, Box: tbox(245, 95, 375, 175)},
			}
		}
		for _, o := range tr.update(dets, street(min(x, 65)), t0.Add(time.Duration(i)*time.Second)) {
			got = append(got, struct {
				kind, class, colour, upper, lower string
				carrying                          []string
				pic                               []byte
				start, end                        time.Time
			}{o.Kind, o.Class, o.Colour, o.Upper, o.Lower, o.Carrying, o.Picture, o.Started, o.Ended})
		}
	}
	if len(got) != 2 {
		t.Fatalf("ended %d objects", len(got))
	}
	for _, o := range got {
		if !o.start.Equal(t0) || !o.end.Equal(t0.Add(3*time.Second)) {
			t.Errorf("%s seen %v to %v", o.kind, o.start, o.end)
		}
		if _, err := jpeg.Decode(bytes.NewReader(o.pic)); err != nil {
			t.Errorf("%s picture: %v", o.kind, err)
		}
		switch o.kind {
		case "person":
			if o.upper != "red" || o.lower != "black" || len(o.carrying) != 1 || o.carrying[0] != "backpack" {
				t.Errorf("person %+v", o)
			}
		case "vehicle":
			if o.class != "car" || o.colour != "blue" {
				t.Errorf("vehicle %+v", o)
			}
		}
	}
}

func TestTrackerReportsLongStayOnce(t *testing.T) {
	tr := newTracker(1)
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	car := []Detection{{Kind: "vehicle", Class: "car", Score: 0.9, Box: tbox(245, 95, 375, 175)}}
	n := 0
	for i := range 400 {
		n += len(tr.update(car, street(0), t0.Add(time.Duration(i)*time.Second)))
	}
	if n != 1 {
		t.Fatalf("reported %d times", n)
	}
	if len(tr.flush()) != 0 {
		t.Fatal("reported again when flushed")
	}
	// Not seen for a while (no motion, so no detections): it ends.
	tr = newTracker(1)
	tr.update(car, street(0), t0)
	if len(tr.expire(t0.Add(10*time.Second))) != 0 {
		t.Fatal("ended too soon")
	}
	if len(tr.expire(t0.Add(20*time.Second))) != 1 {
		t.Fatal("did not end")
	}
}
