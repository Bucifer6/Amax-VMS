package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"log/slog"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// TestMotionLevelAndNeed checks the share of the watched picture that
// changed and the share that must, and that motion is on exactly when
// the level reaches the need.
func TestMotionLevelAndNeed(t *testing.T) {
	m := &Motion{Sensitivity: 5}
	m.Feed(scene(160, 0, 0, 0, 0))
	if m.Level != 0 || math.Abs(m.Need-0.009) > 1e-9 {
		t.Fatalf("still picture: level %v need %v; want 0 and 0.9%%", m.Level, m.Need)
	}
	// A 64x72 box appearing on a 640x360 picture is 2% of it.
	m.Feed(scene(160, 100, 100, 64, 72))
	if m.Level < 0.018 || m.Level > 0.024 {
		t.Errorf("2%% box: level %v", m.Level)
	}
	if m.Level < m.Need || m.hits != 1 {
		t.Errorf("2%% box should count as moving: level %v need %v", m.Level, m.Need)
	}

	// The threshold sets the area apart from the change per spot: the
	// same box is not enough at threshold 10 (1.5%), and is at 1.
	for _, c := range []struct {
		threshold int
		moving    bool
	}{{1, true}, {10, false}} {
		m := &Motion{Sensitivity: 5, Threshold: c.threshold}
		m.Feed(scene(160, 0, 0, 0, 0))
		var on bool
		for range 3 {
			on = m.Feed(scene(160, 100, 100, 48, 54))
		}
		if math.Abs(m.Need-0.0015*float64(c.threshold)) > 1e-9 {
			t.Errorf("threshold %d: need %v", c.threshold, m.Need)
		}
		if on != c.moving {
			t.Errorf("threshold %d: motion %t (level %v, need %v)", c.threshold, on, m.Level, m.Need)
		}
	}

	// A light change counts as no level at all.
	m = &Motion{Sensitivity: 5}
	m.Feed(scene(160, 0, 0, 0, 0))
	m.Feed(scene(240, 0, 0, 0, 0))
	if m.Level != 0 {
		t.Errorf("light change: level %v", m.Level)
	}

	// In a tiny zone the need is at least 2 cells.
	m = &Motion{Sensitivity: 5, Zones: []store.Zone{{Points: [][2]float64{{0, 0}, {0.03, 0}, {0.03, 0.06}, {0, 0.06}}}}}
	m.Feed(scene(160, 0, 0, 0, 0))
	if m.maskCells == 0 || math.Abs(m.Need-2/float64(m.maskCells)) > 1e-9 {
		t.Errorf("tiny zone: need %v for %d cells", m.Need, m.maskCells)
	}
}

// TestThresholdZeroFollowsSensitivity checks that cameras saved before
// the threshold was set apart behave exactly as before.
func TestThresholdZeroFollowsSensitivity(t *testing.T) {
	for s := 0; s <= 11; s++ {
		old := s
		if old < 1 || old > 10 {
			old = 5
		}
		pixel, area := thresholds(s, 0)
		if pixel != float32(45-3*old) || math.Abs(area-0.0015*float64(11-old)) > 1e-12 {
			t.Errorf("sensitivity %d: pixel %v area %v; want %v and %v", s, pixel, area, 45-3*old, 0.0015*float64(11-old))
		}
		if _, a := thresholds(s, 11-old); math.Abs(a-area) > 1e-12 {
			t.Errorf("sensitivity %d: threshold %d gives %v, not the same as following", s, 11-old, a)
		}
	}
}

// TestIgnoreZonesInTheMask checks that areas to ignore are left out of
// motion, even inside a zone, and of person and vehicle events.
func TestIgnoreZonesInTheMask(t *testing.T) {
	left := store.Zone{Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}
	// The box moves at about x 0.16 to 0.3, y 0.28 to 0.6.
	box := store.Zone{Points: [][2]float64{{0.1, 0.2}, {0.4, 0.2}, {0.4, 0.7}, {0.1, 0.7}}}
	for _, c := range []struct {
		name          string
		zones, ignore []store.Zone
		moving        bool
	}{
		{"no zones", nil, nil, true},
		{"ignored, no zones", nil, []store.Zone{box}, false},
		{"ignored inside a zone", []store.Zone{left}, []store.Zone{box}, false},
		{"ignored elsewhere", []store.Zone{left}, []store.Zone{{Points: [][2]float64{{0.6, 0}, {1, 0}, {1, 1}}}}, true},
	} {
		m := &Motion{Sensitivity: 5, Zones: c.zones, Ignore: c.ignore}
		m.Feed(scene(160, 0, 0, 0, 0))
		var on bool
		for i := range 4 {
			on = m.Feed(scene(160, 100+i*10, 100, 90, 120))
		}
		if on != c.moving {
			t.Errorf("%s: motion %t, level %v", c.name, on, m.Level)
		}
		if !c.moving && m.Level != 0 {
			t.Errorf("%s: level %v in an ignored area", c.name, m.Level)
		}
	}
	// The whole picture ignored: nothing to watch, nothing moves.
	m := &Motion{Sensitivity: 5, Ignore: []store.Zone{{Points: [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}}}}
	m.Feed(scene(160, 0, 0, 0, 0))
	for range 3 {
		if m.Feed(scene(160, 100, 100, 200, 200)) {
			t.Fatal("motion with the whole picture ignored")
		}
	}

	o := newObjects(&store.Analytics{Objects: true, Zones: []store.Zone{left}, IgnoreZones: []store.Zone{box}}, &fakeDetector{})
	for _, c := range []struct {
		box [4]float64
		in  bool
	}{
		{[4]float64{0.2, 0.3, 0.3, 0.6}, false}, // stands in the ignored area
		{[4]float64{0.2, 0.6, 0.3, 0.9}, true},  // in the zone, below it
		{[4]float64{0.7, 0.3, 0.8, 0.9}, false}, // outside the zone
	} {
		if got := o.inZones(c.box); got != c.in {
			t.Errorf("object at %v: in %t, want %t", c.box, got, c.in)
		}
	}
}

// TestIgnoreZonesStillLookForPeople checks that movement in an area to
// ignore is no motion, but still makes the server look for people and
// vehicles, so an analytics rule whose area lies there still works.
func TestIgnoreZonesStillLookForPeople(t *testing.T) {
	left := store.Zone{Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}
	m := &Motion{Sensitivity: 5, Ignore: []store.Zone{left}}
	m.Feed(scene(160, 0, 0, 0, 0))
	for i := range 3 {
		m.Feed(scene(160, 60+i*40, 100, 60, 120))
	}
	if m.Active() || m.Level != 0 || !m.Moving() {
		t.Errorf("in an area to ignore: active %t level %v moving %t; want no motion but a look", m.Active(), m.Level, m.Moving())
	}
	// Without areas to ignore, Moving is Active, as before.
	m = &Motion{Sensitivity: 5, Zones: []store.Zone{left}}
	m.Feed(scene(160, 0, 0, 0, 0))
	for i := range 3 {
		m.Feed(scene(160, 400+i*40, 100, 60, 120))
		if m.Moving() != m.Active() || m.Moving() {
			t.Fatalf("outside the zone: moving %t active %t", m.Moving(), m.Active())
		}
	}

	// In the engine: an intrusion rule over the left half fires for a
	// person there, with or without an area to ignore over it.
	for _, ignore := range [][]store.Zone{nil, {left}} {
		starts := engineRuleStarts(t, store.Analytics{
			Objects:     true,
			IgnoreZones: ignore,
			Rules:       []store.AnalyticsRule{{Name: "Gate", Type: store.RuleIntrusion, Area: left.Points}},
		})
		if starts == 0 {
			t.Errorf("ignore %v: the rule never started", ignore)
		}
	}
}

// alwaysPerson is a detector that sees a person on the left every time.
type alwaysPerson struct{}

func (alwaysPerson) Detect(context.Context, image.Image) ([]Detection, error) {
	return []Detection{person(0.25, 0.7)}, nil
}

// engineRuleStarts runs the engine on a camera with a box moving on the
// left half, and counts the rule alarms that start.
func engineRuleStarts(t *testing.T, a store.Analytics) int {
	t.Helper()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	frame, starts := 0, 0
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			if frame > 2 {
				return scene(160, 40+(frame%4)*30, 150, 50, 120), nil
			}
			return scene(160, 0, 0, 0, 0), nil
		}, nil
	}
	e := &Engine{
		Store:    &fakeStore{cams: []store.Camera{{ID: 1, Analytics: &a}}},
		Frames:   frames,
		Detector: alwaysPerson{},
		Emit: func(_ context.Context, _ int64, al onvif.Alarm) {
			mu.Lock()
			defer mu.Unlock()
			if al.Kind == store.RuleIntrusion && al.Active {
				starts++
			}
		},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 5 * time.Millisecond,
	}
	go e.Run(ctx)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n, f := starts, frame
		mu.Unlock()
		if n > 0 || f > 60 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	return starts
}

// TestOlderAnalyticsWithoutIgnoreZones checks that analytics saved by an
// older server read as before, and that a save from an older app keeps
// the threshold and the areas to ignore.
func TestOlderAnalyticsWithoutIgnoreZones(t *testing.T) {
	var a store.Analytics
	if err := json.Unmarshal([]byte(`{"motion":true,"sensitivity":7,"zones":[{"name":"Gate","points":[[0,0],[1,0],[1,1]]}]}`), &a); err != nil {
		t.Fatal(err)
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if a.Threshold != 0 || a.IgnoreZones == nil || len(a.IgnoreZones) != 0 || len(a.Zones) != 1 {
		t.Fatalf("older analytics: %+v", a)
	}
	m := NewMotion(a, time.Second)
	if m.Threshold != 0 || len(m.Ignore) != 0 || len(m.Zones) != 1 {
		t.Errorf("motion from older analytics: %+v", m)
	}

	stored := &store.Analytics{Motion: true, Sensitivity: 5, Threshold: 8, IgnoreZones: []store.Zone{{Name: "Tree", Points: [][2]float64{{0, 0}, {0.2, 0}, {0.2, 0.2}}}}}
	got, err := store.PatchAnalytics(stored, []byte(`{"motion":true,"sensitivity":6,"zones":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Threshold != 8 || len(got.IgnoreZones) != 1 || got.IgnoreZones[0].Name != "Tree" || got.Sensitivity != 6 {
		t.Errorf("older app save: %+v", got)
	}
	got, err = store.PatchAnalytics(stored, []byte(`{"threshold":0,"ignore_zones":[]}`))
	if err != nil || got.Threshold != 0 || len(got.IgnoreZones) != 0 {
		t.Errorf("clearing them: %+v %v", got, err)
	}

	bad := []string{
		`{"threshold":11}`,
		`{"threshold":-1}`,
		`{"ignore_zones":[{"points":[[0,0],[1,0]]}]}`,
		`{"ignore_zones":[{"points":[[0,0],[1.5,0],[1,1]]}]}`,
	}
	for _, b := range bad {
		var a store.Analytics
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		if err := a.Validate(); !errors.Is(err, store.ErrBadAnalytics) {
			t.Errorf("%s: %v", b, err)
		}
	}
	nine := store.Analytics{}
	for range 9 {
		nine.IgnoreZones = append(nine.IgnoreZones, store.Zone{Points: [][2]float64{{0, 0}, {1, 0}, {1, 1}}})
	}
	if err := nine.Validate(); !errors.Is(err, store.ErrBadAnalytics) {
		t.Errorf("9 areas to ignore: %v", err)
	}
	two := store.Analytics{IgnoreZones: []store.Zone{{Points: [][2]float64{{0, 0}, {1, 0}, {1, 1}}}, {Name: " ", Points: [][2]float64{{0, 0}, {1, 0}, {1, 1}}}}}
	if err := two.Validate(); err != nil || two.IgnoreZones[0].Name != "Ignored 1" || two.IgnoreZones[1].Name != "Ignored 2" {
		t.Errorf("names: %+v %v", two.IgnoreZones, err)
	}
}

// TestLiveKeepsMotionApartFromOutlines checks that a camera's motion
// level is kept with or without outlines, and each expires on its own.
func TestLiveKeepsMotionApartFromOutlines(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	l := &Live{Now: func() time.Time { return now }}
	l.PutMotion(1, &LiveMotion{Level: 0.004, Need: 0.009})
	l.Put(2, []LiveBox{{Kind: "person"}})
	f := l.Frames(nil)
	if len(f) != 2 || f[1].Motion == nil || f[1].Motion.Level != 0.004 || f[1].Boxes == nil || len(f[1].Boxes) != 0 || f[2].Motion != nil {
		t.Fatalf("frames = %+v", f)
	}
	b, _ := json.Marshal(f[1])
	if string(b) != `{"at":"2026-12-16T12:00:00Z","boxes":[],"motion":{"level":0.004,"need":0.009,"active":false}}` {
		t.Errorf("json = %s", b)
	}
	// Outlines stay while pictures are skipped; motion comes each picture.
	now = now.Add(2 * time.Second)
	l.PutMotion(2, &LiveMotion{Level: 0.02, Need: 0.009, Active: true})
	now = now.Add(2 * time.Second)
	f = l.Frames(nil)
	if _, ok := f[1]; ok {
		t.Errorf("stale motion kept: %+v", f[1])
	}
	if len(f[2].Boxes) != 0 || f[2].Motion == nil || !f[2].Motion.Active {
		t.Errorf("camera 2: %+v", f[2])
	}
	l.Clear(2)
	if len(l.Frames(nil)) != 0 {
		t.Error("cleared camera kept")
	}
	l.PutMotion(3, &LiveMotion{})
	l.PutMotion(3, nil)
	if len(l.Frames(nil)) != 0 {
		t.Error("motion cleared but frame kept")
	}
}

// pictures is a camera for previews: a still scene, then a box moving
// once moving is set. It counts the connections and pictures taken.
type pictures struct {
	mu       sync.Mutex
	moving   bool
	connects int
	taken    int
	fail     error
}

func (p *pictures) frames(_ context.Context, _ store.Camera) (Grab, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connects++
	if p.fail != nil {
		return nil, p.fail
	}
	return func(context.Context) (image.Image, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.taken++
		if p.moving {
			return scene(160, 100+(p.taken%4)*60, 100, 64, 120), nil
		}
		return scene(160, 0, 0, 0, 0), nil
	}, nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestPreviewRunsOnePerCameraAndStops checks the motion preview: it
// reports the level and need with the draft settings, one runs on a
// camera at a time, and it stops after its time or when stopped.
func TestPreviewRunsOnePerCameraAndStops(t *testing.T) {
	var p Previews
	defer p.Close()
	cam := &pictures{}
	run := PreviewRun{Camera: store.Camera{ID: 7}, Analytics: store.Analytics{Sensitivity: 5, Threshold: 2}, Frames: cam.frames, Interval: 2 * time.Millisecond, For: time.Minute}
	st, err := p.Start(run)
	// The need is 0 until the first picture, as its 2-cell minimum
	// depends on the picture's shape; then it never jumps.
	if err != nil || !st.Running || st.Need != 0 || st.Pictures != 0 || st.Until.IsZero() {
		t.Fatalf("start: %+v %v", st, err)
	}
	waitFor(t, "still pictures", func() bool { s, _ := p.Status(7); return s.Pictures >= 3 })
	if s, _ := p.Status(7); s.Level != 0 || s.Active || math.Abs(s.Need-0.003) > 1e-9 {
		t.Errorf("still: %+v", s)
	}
	cam.mu.Lock()
	cam.moving = true
	cam.mu.Unlock()
	waitFor(t, "motion", func() bool { s, _ := p.Status(7); return s.Active })
	if s, _ := p.Status(7); s.Level < s.Need || s.Box[2] <= s.Box[0] {
		t.Errorf("moving: %+v", s)
	}

	// A second preview on the camera takes the first one's place, with
	// its own settings: still running, and only one.
	run.Analytics.Threshold = 10
	st, err = p.Start(run)
	if err != nil || !st.Running || st.Need != 0 || st.Pictures != 0 {
		t.Fatalf("restart: %+v %v", st, err)
	}
	p.mu.Lock()
	n := len(p.runs)
	p.mu.Unlock()
	if n != 1 {
		t.Errorf("%d previews on one camera", n)
	}
	waitFor(t, "new settings", func() bool { s, _ := p.Status(7); return s.Pictures >= 2 && math.Abs(s.Need-0.015) < 1e-9 })

	// Stopped, it is gone.
	if !p.Stop(7) {
		t.Error("stop found nothing")
	}
	if _, ok := p.Status(7); ok {
		t.Error("stopped preview still there")
	}
	cam.mu.Lock()
	taken := cam.taken
	cam.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	cam.mu.Lock()
	if cam.taken != taken {
		t.Errorf("pictures taken after stop: %d then %d", taken, cam.taken)
	}
	cam.mu.Unlock()

	// It stops on its own after its time, and says so.
	run.For = 30 * time.Millisecond
	if _, err := p.Start(run); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end", func() bool { s, _ := p.Status(7); return !s.Running })
	// No longer than 2 minutes, whatever is asked.
	run.For = time.Hour
	if st, _ := p.Start(run); st.Until.Sub(time.Now()) > MaxPreview+time.Second {
		t.Errorf("runs until %v", st.Until)
	}
	p.Stop(7)
}

func TestPreviewLimitsAndErrors(t *testing.T) {
	var p Previews
	defer p.Close()
	cam := &pictures{}
	for i := range MaxPreviews {
		if _, err := p.Start(PreviewRun{Camera: store.Camera{ID: int64(i + 1)}, Frames: cam.frames, Interval: 50 * time.Millisecond}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Start(PreviewRun{Camera: store.Camera{ID: 99}, Frames: cam.frames}); !errors.Is(err, ErrTooManyPreviews) {
		t.Errorf("one too many: %v", err)
	}
	// A camera already previewing can start again.
	if _, err := p.Start(PreviewRun{Camera: store.Camera{ID: 1}, Frames: cam.frames, Interval: 50 * time.Millisecond}); err != nil {
		t.Errorf("restart at the limit: %v", err)
	}
	p.Close()

	bad := &pictures{fail: errors.New("no route")}
	if _, err := p.Start(PreviewRun{Camera: store.Camera{ID: 1}, Frames: bad.frames, Interval: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the error", func() bool { s, _ := p.Status(1); return s.Error != "" })
	if s, _ := p.Status(1); s.Error != "the camera did not send a picture" || !s.Running {
		t.Errorf("error: %+v", s)
	}
}
