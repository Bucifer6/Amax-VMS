package analytics

import (
	"sync"
	"time"
)

// LiveBox is one thing to outline on live video.
type LiveBox struct {
	// Kind is person, vehicle, motion, or a site model's own class.
	Kind  string  `json:"kind"`
	Class string  `json:"class,omitempty"`
	Score float64 `json:"score,omitempty"`
	// Box is x0, y0, x1, y1 as fractions of the picture.
	Box [4]float64 `json:"box"`
}

// LiveFrame is what the analytics saw in a camera's latest picture.
type LiveFrame struct {
	At    time.Time `json:"at"`
	Boxes []LiveBox `json:"boxes"`
}

// Live keeps the latest analytics outlines of each camera for a short
// while, so apps can draw them over live video. It is memory only:
// nothing here is recorded.
type Live struct {
	// Keep is how long a frame's outlines stay; default 3 s.
	Keep time.Duration
	Now  func() time.Time

	mu     sync.Mutex
	frames map[int64]LiveFrame
}

func (l *Live) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Live) keep() time.Duration {
	if l.Keep > 0 {
		return l.Keep
	}
	return 3 * time.Second
}

// Put records a camera's latest outlines; none clears them.
func (l *Live) Put(cam int64, boxes []LiveBox) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frames == nil {
		l.frames = map[int64]LiveFrame{}
	}
	if len(boxes) == 0 {
		delete(l.frames, cam)
		return
	}
	l.frames[cam] = LiveFrame{At: l.now().UTC(), Boxes: boxes}
}

// Frames returns the recent outlines of the cameras allow accepts (all
// cameras when allow is nil), by camera.
func (l *Live) Frames(allow func(cam int64) bool) map[int64]LiveFrame {
	out := map[int64]LiveFrame{}
	if l == nil {
		return out
	}
	cut := l.now().Add(-l.keep())
	l.mu.Lock()
	defer l.mu.Unlock()
	for cam, f := range l.frames {
		if f.At.Before(cut) {
			delete(l.frames, cam)
			continue
		}
		if allow == nil || allow(cam) {
			out[cam] = f
		}
	}
	return out
}

// liveBoxes turns a picture's motion and detections into outlines.
func liveBoxes(motion *Motion, moving bool, dets []Detection) []LiveBox {
	var out []LiveBox
	for _, d := range dets {
		kind := d.Kind
		if d.Custom {
			kind = d.Class
		}
		if kind == "" {
			continue // things people carry: not outlined on their own
		}
		out = append(out, LiveBox{Kind: kind, Class: d.Class, Score: d.Score, Box: d.Box})
	}
	if moving && len(out) == 0 && motion.Box[2] > motion.Box[0] {
		out = append(out, LiveBox{Kind: "motion", Box: motion.Box})
	}
	return out
}
