package analytics

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// scene draws a grey 640x360 picture with a dark box at x, y (pixels),
// or none when w is 0, at the given background brightness.
func scene(bright uint8, x, y, w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, 640, 360))
	for i := range img.Pix {
		img.Pix[i] = bright
	}
	for yy := y; yy < y+h && yy < 360; yy++ {
		for xx := x; xx < x+w && xx < 640; xx++ {
			img.SetGray(xx, yy, color.Gray{Y: 20})
		}
	}
	return img
}

func TestMotionSeesAMovingObject(t *testing.T) {
	m := &Motion{Sensitivity: 5}
	for range 5 {
		if m.Feed(scene(160, 0, 0, 0, 0)) {
			t.Fatal("motion in an empty scene")
		}
	}
	// A person-sized box walking across starts motion after two frames.
	var on []bool
	for i := range 4 {
		on = append(on, m.Feed(scene(160, 100+i*40, 150, 40, 120)))
	}
	if on[0] || !on[1] || !on[3] {
		t.Errorf("motion while walking = %v", on)
	}
	if m.Box[0] < 0.1 || m.Box[2] > 0.5 || m.Box[1] < 0.35 {
		t.Errorf("box = %v", m.Box)
	}
	// Then still: motion ends after the hold.
	for i := range 20 {
		if !m.Feed(scene(160, 0, 0, 0, 0)) {
			if i < 4 {
				t.Errorf("motion ended after %d still frames", i+1)
			}
			return
		}
	}
	t.Error("motion never ended")
}

func TestMotionIgnoresLightAndSmallChangesAndOutsideZones(t *testing.T) {
	m := &Motion{Sensitivity: 5}
	m.Feed(scene(160, 0, 0, 0, 0))
	// The whole picture brightening is light, not motion.
	for range 4 {
		if m.Feed(scene(230, 0, 0, 0, 0)) {
			t.Fatal("light change counted as motion")
		}
	}
	// A tiny change (a leaf) is below the area threshold.
	m2 := &Motion{Sensitivity: 5}
	m2.Feed(scene(160, 0, 0, 0, 0))
	for i := range 4 {
		if m2.Feed(scene(160, 300+i*6, 100, 6, 6)) {
			t.Fatal("tiny change counted as motion")
		}
	}
	// With a zone on the left half, movement on the right is ignored...
	left := store.Zone{Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}
	m3 := &Motion{Sensitivity: 5, Zones: []store.Zone{left}}
	m3.Feed(scene(160, 0, 0, 0, 0))
	for i := range 4 {
		if m3.Feed(scene(160, 400+i*40, 150, 40, 120)) {
			t.Fatal("motion outside the zone")
		}
	}
	// ...and seen on the left.
	seen := false
	for i := range 4 {
		seen = m3.Feed(scene(160, 40+i*40, 150, 40, 120)) || seen
	}
	if !seen {
		t.Error("no motion inside the zone")
	}
}

func TestZoneContains(t *testing.T) {
	tri := store.Zone{Points: [][2]float64{{0, 0}, {1, 0}, {0, 1}}}
	if !tri.Contains(0.2, 0.2) || tri.Contains(0.8, 0.8) {
		t.Error("triangle containment wrong")
	}
}

type fakeDetector struct {
	mu   sync.Mutex
	next [][]Detection
}

func (f *fakeDetector) Detect(context.Context, image.Image) ([]Detection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.next) == 0 {
		return nil, nil
	}
	d := f.next[0]
	f.next = f.next[1:]
	return d, nil
}

type fakeStore struct {
	mu   sync.Mutex
	cams []store.Camera
}

func (f *fakeStore) Cameras(context.Context) ([]store.Camera, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.Camera(nil), f.cams...), nil
}

func TestEngineReportsMotionAndObjects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Frames: empty, then a box moving for a while, then empty.
	var mu sync.Mutex
	frame := 0
	frames := func(ctx context.Context, cam store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			if frame == 2 {
				return nil, errors.New("camera busy") // a failure is skipped
			}
			if frame > 3 && frame < 10 {
				return scene(160, 40*(frame-3), 150, 40, 120), nil
			}
			return scene(160, 0, 0, 0, 0), nil
		}, nil
	}
	det := &fakeDetector{next: [][]Detection{
		{{Kind: "person", Score: 0.9, Box: [4]float64{0.1, 0.4, 0.2, 0.8}}},
		{{Kind: "person", Score: 0.9, Box: [4]float64{0.2, 0.4, 0.3, 0.8}}},
	}}
	var emu sync.Mutex
	var got []onvif.Alarm
	st := &fakeStore{cams: []store.Camera{{ID: 7, Analytics: &store.Analytics{Motion: true, Sensitivity: 5, Objects: true}}}}
	e := &Engine{
		Store: st, Frames: frames, Detector: det,
		Emit: func(_ context.Context, cam int64, a onvif.Alarm) {
			emu.Lock()
			defer emu.Unlock()
			if cam != 7 || a.Source != Source {
				t.Errorf("emit %d %+v", cam, a)
			}
			got = append(got, a)
		},
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval:  5 * time.Millisecond,
		Reconcile: 20 * time.Millisecond,
	}
	go e.Run(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		emu.Lock()
		n := len(got)
		emu.Unlock()
		if n >= 4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	emu.Lock()
	seq := []string{}
	for _, a := range got {
		s := a.Kind + "-off"
		if a.Active {
			s = a.Kind + "-on"
		}
		seq = append(seq, s)
	}
	emu.Unlock()
	want := map[string]bool{"motion-on": true, "person-on": true, "person-off": true, "motion-off": true}
	for _, s := range seq {
		delete(want, s)
	}
	if len(want) > 0 {
		t.Errorf("events %v, missing %v", seq, want)
	}

	// Turning analytics off stops the job.
	st.mu.Lock()
	st.cams[0].Analytics = nil
	st.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	e.mu.Lock()
	n := len(e.running)
	e.mu.Unlock()
	if n != 0 {
		t.Errorf("%d jobs still running", n)
	}
}

func TestObjectsWithoutMotionEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	frame := 0
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			if frame > 2 && frame < 8 {
				return scene(160, 40*frame, 150, 40, 120), nil
			}
			return scene(160, 0, 0, 0, 0), nil
		}, nil
	}
	det := &fakeDetector{next: [][]Detection{{{Kind: "vehicle", Score: 0.8, Box: [4]float64{0.1, 0.1, 0.4, 0.5}}}}}
	var emu sync.Mutex
	kinds := map[string]int{}
	e := &Engine{
		Store:    &fakeStore{cams: []store.Camera{{ID: 1, Analytics: &store.Analytics{Objects: true}}}},
		Frames:   frames,
		Detector: det,
		Emit: func(_ context.Context, _ int64, a onvif.Alarm) {
			emu.Lock()
			kinds[a.Kind]++
			emu.Unlock()
		},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 5 * time.Millisecond,
	}
	go e.Run(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		emu.Lock()
		done := kinds["vehicle"] >= 2
		emu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	emu.Lock()
	defer emu.Unlock()
	if kinds["vehicle"] != 2 || kinds["motion"] != 0 {
		t.Errorf("events %v; want a vehicle on and off and no motion", kinds)
	}
}

func TestSiteModelKinds(t *testing.T) {
	fork := Detection{Class: "forklift", Custom: true, Score: 0.9, Box: [4]float64{0.1, 0.1, 0.3, 0.3}}
	det := &fakeDetector{next: [][]Detection{{fork}, {fork}, nil, nil, nil}}
	o := newObjects(&store.Analytics{Objects: true}, det)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	var got []change
	for range 5 {
		ch, _, _ := o.feed(context.Background(), img, log, 1)
		got = append(got, ch...)
	}
	if len(got) != 2 || got[0] != (change{"forklift", true}) || got[1] != (change{"forklift", false}) {
		t.Fatalf("changes %+v", got)
	}
	if o.anyActive() {
		t.Fatal("still active")
	}
}

type countingDetector struct {
	mu sync.Mutex
	n  int
}

// Detect counts the whole pictures looked at, not closer looks at part
// of one.
func (c *countingDetector) Detect(_ context.Context, img image.Image) ([]Detection, error) {
	c.mu.Lock()
	if img.Bounds().Dx() == 640 {
		c.n++
	}
	c.mu.Unlock()
	return nil, nil
}

// With motion going on and nothing found, the detector looks at about
// every other picture after a few empty looks.
func TestDetectorLooksLessWhenNothingIsThere(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	frame, grabbed := 0, 0
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			grabbed++
			// A box that keeps moving back and forth.
			return scene(160, 40*(frame%14), 150, 40, 120), nil
		}, nil
	}
	det := &countingDetector{}
	e := &Engine{
		Store:    &fakeStore{cams: []store.Camera{{ID: 1, Analytics: &store.Analytics{Objects: true, Sensitivity: 5}}}},
		Frames:   frames,
		Detector: det,
		Emit:     func(context.Context, int64, onvif.Alarm) {},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 2 * time.Millisecond,
	}
	go e.Run(ctx)
	time.Sleep(300 * time.Millisecond)
	cancel()
	mu.Lock()
	g := grabbed
	mu.Unlock()
	det.mu.Lock()
	n := det.n
	det.mu.Unlock()
	if g < 40 {
		t.Skipf("only %d pictures", g)
	}
	if n == 0 || n > g*2/3 {
		t.Errorf("detector looked at %d of %d pictures", n, g)
	}
}
