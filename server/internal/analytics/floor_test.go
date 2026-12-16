package analytics

import (
	"context"
	"image"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// sameDetector finds the same things in every picture.
type sameDetector struct{ dets []Detection }

func (s sameDetector) Detect(context.Context, image.Image) ([]Detection, error) {
	return append([]Detection(nil), s.dets...), nil
}

// A camera's detection floor is applied after detection, to every user
// of what the detector found: object events, rule followers, the
// footage search and live outlines. A camera left at 0 keeps the old
// 0.45, so an unsure person (0.40) counts only where detection
// sensitivity is 10 (0.30).
func TestDetectionFloorAppliesOnEveryPath(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	frame := map[int64]int{}
	frames := func(_ context.Context, cam store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame[cam.ID]++
			// A box that keeps moving, so motion stays on.
			return scene(160, 40*(frame[cam.ID]%14), 150, 40, 120), nil
		}, nil
	}
	unsure := Detection{Kind: "person", Class: "person", Score: 0.40, Box: [4]float64{0.4, 0.3, 0.5, 0.8}}
	rule := store.AnalyticsRule{Name: "Yard", Type: store.RuleIntrusion}
	cams := []store.Camera{
		{ID: 1, Analytics: &store.Analytics{Motion: true, Objects: true, Rules: []store.AnalyticsRule{rule}}},
		{ID: 2, Analytics: &store.Analytics{Motion: true, Objects: true, DetectSensitivity: 10, Rules: []store.AnalyticsRule{rule}}},
	}
	var emu sync.Mutex
	events := map[int64]map[string]int{1: {}, 2: {}}
	found := map[int64]int{}
	live := &Live{}
	e := &Engine{
		Store:    &fakeStore{cams: cams},
		Frames:   frames,
		Detector: sameDetector{[]Detection{unsure}},
		Emit: func(_ context.Context, cam int64, a onvif.Alarm) {
			emu.Lock()
			defer emu.Unlock()
			if a.Active {
				events[cam][a.Kind]++
			}
		},
		Found: func(_ context.Context, o store.Object) {
			emu.Lock()
			defer emu.Unlock()
			found[o.CameraID]++
		},
		Live:     live,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 5 * time.Millisecond,
	}
	done := make(chan struct{})
	go func() {
		e.Run(ctx)
		close(done)
	}()
	outlined := map[int64]bool{}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for cam, f := range live.Frames(nil) {
			for _, b := range f.Boxes {
				if b.Kind == "person" {
					outlined[cam] = true
				}
			}
		}
		emu.Lock()
		ready := events[2]["person"] > 0 && events[2][store.RuleIntrusion] > 0 && events[1]["motion"] > 0
		emu.Unlock()
		if ready && outlined[2] {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done // the search entries are saved as the jobs end
	emu.Lock()
	defer emu.Unlock()
	if events[2]["person"] == 0 || events[2][store.RuleIntrusion] == 0 || found[2] == 0 || !outlined[2] {
		t.Errorf("sensitivity 10: events %v, found %d, outlined %t; want the person everywhere", events[2], found[2], outlined[2])
	}
	if events[1]["motion"] == 0 {
		t.Fatalf("camera 1 never saw motion: %v", events[1])
	}
	if events[1]["person"] != 0 || events[1][store.RuleIntrusion] != 0 || found[1] != 0 || outlined[1] {
		t.Errorf("sensitivity 0: events %v, found %d, outlined %t; want the unsure person nowhere", events[1], found[1], outlined[1])
	}
}

func TestAboveFloor(t *testing.T) {
	dets := []Detection{{Class: "a", Score: 0.3}, {Class: "b", Score: 0.45}, {Class: "c", Score: 0.44}, {Class: "d", Score: 0.9}}
	got := AboveFloor(dets, store.DefaultDetectFloor)
	if len(got) != 2 || got[0].Class != "b" || got[1].Class != "d" {
		t.Errorf("above 0.45 = %+v", got)
	}
	if len(AboveFloor(dets, store.LowestDetectFloor)) != 4 {
		t.Error("0.30 dropped something")
	}
	if dets[1].Class != "b" || dets[2].Class != "c" {
		t.Error("the detector's list was changed")
	}
	if AboveFloor(nil, 0.45) != nil {
		t.Error("nothing found should stay nothing")
	}
}

func TestStartFramesFollowTheInterval(t *testing.T) {
	for _, c := range []struct {
		seconds  int
		interval time.Duration
		want     int
	}{
		{0, time.Second, 0}, // the default: 2 pictures
		{2, time.Second, 2},
		{1, time.Second, 1},
		{10, time.Second, 10},
		{1, 200 * time.Millisecond, 5},
		{3, 400 * time.Millisecond, 8}, // 7.5 rounded up
		{2, 3 * time.Second, 1},        // never less than one picture
		{5, 0, 0},
	} {
		if got := StartFrames(c.seconds, c.interval); got != c.want {
			t.Errorf("StartFrames(%d, %v) = %d; want %d", c.seconds, c.interval, got, c.want)
		}
	}
}

// Movement that must last longer starts motion later, but people and
// vehicles are still looked for from the second changed picture.
func TestMotionWaitsForItsSeconds(t *testing.T) {
	for _, c := range []struct {
		start   int
		startAt int // the walking picture motion starts on, from 1
	}{{0, 2}, {2, 2}, {1, 1}, {4, 4}} {
		m := &Motion{Sensitivity: 5, Start: c.start}
		for range 3 {
			m.Feed(scene(160, 0, 0, 0, 0))
		}
		at := 0
		for i := range 6 {
			on := m.Feed(scene(160, 100+i*40, 150, 40, 120))
			if on && at == 0 {
				at = i + 1
			}
			if i+1 >= 2 && !m.Moving() {
				t.Errorf("start %d: not moving on picture %d", c.start, i+1)
			}
			if i == 0 && c.start != 1 && m.Moving() {
				t.Errorf("start %d: moving on the first picture", c.start)
			}
		}
		if at != c.startAt {
			t.Errorf("start %d: motion on at picture %d; want %d", c.start, at, c.startAt)
		}
	}
}

// Movement with gaps (someone who stops now and then) keeps people and
// vehicles looked for through the same still pictures with a long Start
// as with the default, because the look holds like motion does.
func TestMovingHoldsThroughGapsWithALongStart(t *testing.T) {
	looks := func(start int) (n int, pattern []bool) {
		m := &Motion{Sensitivity: 5, Start: start}
		for range 3 {
			m.Feed(scene(160, 0, 0, 0, 0))
		}
		// moved, moved, then still and moved in turn.
		for i := range 13 {
			if i < 2 || i%2 == 1 {
				m.Feed(scene(160, 100+i*30, 150, 40, 120))
			} else {
				m.Feed(scene(160, 0, 0, 0, 0))
			}
			pattern = append(pattern, m.Moving())
			if m.Moving() {
				n++
			}
		}
		return n, pattern
	}
	def, defPattern := looks(0)
	if def < 12 {
		t.Fatalf("default start looks on %d of 13 pictures: %v", def, defPattern)
	}
	for _, start := range []int{4, 10} {
		if got, pattern := looks(start); got != def {
			t.Errorf("start %d looks on %d of 13 pictures (%v); default %d (%v)", start, got, pattern, def, defPattern)
		}
	}
	// And the look still ends after the hold, as motion does.
	m := &Motion{Sensitivity: 5, Start: 10}
	for range 3 {
		m.Feed(scene(160, 0, 0, 0, 0))
	}
	for i := range 3 {
		m.Feed(scene(160, 100+i*40, 150, 40, 120))
	}
	if !m.Moving() {
		t.Fatal("not moving after 3 changed pictures")
	}
	for range 5 {
		m.Feed(scene(160, 0, 0, 0, 0))
	}
	if m.Moving() || m.Active() {
		t.Errorf("still looking after 5 still pictures: moving %t, active %t", m.Moving(), m.Active())
	}
}

// The engine counts a camera's motion_seconds in its analytics interval.
func TestEngineMotionSecondsFollowTheInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	frame, onAt := 0, 0
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			if frame <= 3 {
				return scene(160, 0, 0, 0, 0), nil
			}
			return scene(160, 40*(frame%14), 150, 40, 120), nil
		}, nil
	}
	e := &Engine{
		// 1 second at 100 ms a picture is 10 changed pictures in a row.
		Store:  &fakeStore{cams: []store.Camera{{ID: 1, Analytics: &store.Analytics{Motion: true, MotionSeconds: 1}}}},
		Frames: frames,
		Emit: func(_ context.Context, _ int64, a onvif.Alarm) {
			mu.Lock()
			defer mu.Unlock()
			if a.Active && onAt == 0 {
				onAt = frame
			}
		},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 100 * time.Millisecond,
	}
	go e.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := onAt
		mu.Unlock()
		if got > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	// Picture 4 is the background's first change; the 10th changed
	// picture in a row is picture 13.
	if onAt != 13 {
		t.Errorf("motion started on picture %d; want 13", onAt)
	}
}
