package analytics

import (
	"sync"
	"time"
)

// LiveBox is one thing to outline on live video.
type LiveBox struct {
	// Kind is person, vehicle, or a site model's own class. Servers up
	// to 0.24 also sent motion.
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
	// Motion is the camera's pixel motion in its latest picture; nil
	// when not known.
	Motion *LiveMotion `json:"motion,omitempty"`
}

// LiveMotion is how much of a camera's picture changed in its latest
// picture, against how much must change for motion.
type LiveMotion struct {
	// Level is the share of the watched picture that changed, 0 to 1;
	// Need the share that must. See Motion.Level and Motion.Need.
	Level float64 `json:"level"`
	Need  float64 `json:"need"`
	// Active is whether motion is going on.
	Active bool `json:"active"`
}

// liveEntry keeps a camera's outlines and motion, each with its time, as
// outlines can stay while pictures are skipped and motion can't.
type liveEntry struct {
	boxesAt, motionAt time.Time
	boxes             []LiveBox
	motion            *LiveMotion
}

// Live keeps the latest analytics outlines of each camera for a short
// while, so apps can draw them over live video, with each camera's
// motion level. It is memory only: nothing here is recorded.
type Live struct {
	// Keep is how long a frame's outlines stay; default 3 s.
	Keep time.Duration
	Now  func() time.Time

	mu     sync.Mutex
	frames map[int64]liveEntry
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
	l.change(cam, func(e *liveEntry, now time.Time) {
		e.boxes, e.boxesAt = boxes, now
	})
}

// PutMotion records a camera's latest motion level; nil clears it.
func (l *Live) PutMotion(cam int64, m *LiveMotion) {
	l.change(cam, func(e *liveEntry, now time.Time) {
		e.motion, e.motionAt = m, now
	})
}

// Clear forgets a camera's outlines and motion.
func (l *Live) Clear(cam int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.frames, cam)
}

func (l *Live) change(cam int64, f func(e *liveEntry, now time.Time)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frames == nil {
		l.frames = map[int64]liveEntry{}
	}
	e := l.frames[cam]
	f(&e, l.now().UTC())
	if len(e.boxes) == 0 && e.motion == nil {
		delete(l.frames, cam)
		return
	}
	l.frames[cam] = e
}

// Frames returns the recent outlines and motion of the cameras allow
// accepts (all cameras when allow is nil), by camera. A camera with
// motion but no outlines has a frame with no boxes.
func (l *Live) Frames(allow func(cam int64) bool) map[int64]LiveFrame {
	out := map[int64]LiveFrame{}
	if l == nil {
		return out
	}
	cut := l.now().Add(-l.keep())
	l.mu.Lock()
	defer l.mu.Unlock()
	for cam, e := range l.frames {
		if len(e.boxes) > 0 && e.boxesAt.Before(cut) {
			e.boxes = nil
		}
		if e.motion != nil && e.motionAt.Before(cut) {
			e.motion = nil
		}
		if len(e.boxes) == 0 && e.motion == nil {
			delete(l.frames, cam)
			continue
		}
		l.frames[cam] = e
		if allow != nil && !allow(cam) {
			continue
		}
		f := LiveFrame{At: e.boxesAt, Boxes: e.boxes, Motion: e.motion}
		if len(e.boxes) == 0 {
			f.At, f.Boxes = e.motionAt, []LiveBox{}
		}
		out[cam] = f
	}
	return out
}

// liveBoxes turns a picture's detections into outlines: people,
// vehicles and a site model's own classes. Motion is not outlined: it
// shows as the camera's motion level, and outlining every change, such
// as leaves and shadows, only distracts.
func liveBoxes(dets []Detection) []LiveBox {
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
	return out
}
