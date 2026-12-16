package analytics

import (
	"image"
	"sync"
	"time"
)

// Latest keeps the newest picture the analytics looked at from each
// camera, with its privacy zones already covered, for a short while. An
// alarm's picture is taken from it when it is fresh, rather than asking
// the camera for another. It is memory only, one picture per camera.
type Latest struct {
	// Keep is how long a picture stays fresh; default 3 s.
	Keep time.Duration
	Now  func() time.Time

	mu     sync.Mutex
	frames map[int64]latestFrame
}

type latestFrame struct {
	img image.Image
	at  time.Time
}

func (l *Latest) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Latest) keep() time.Duration {
	if l.Keep > 0 {
		return l.Keep
	}
	return 3 * time.Second
}

// Put records a camera's newest picture, taken at at; nil forgets it.
// The picture must not change afterwards.
func (l *Latest) Put(cam int64, img image.Image, at time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if img == nil {
		delete(l.frames, cam)
		return
	}
	if l.frames == nil {
		l.frames = map[int64]latestFrame{}
	}
	l.frames[cam] = latestFrame{img: img, at: at}
}

// Get returns a camera's newest picture and when it was taken, if it is
// still fresh.
func (l *Latest) Get(cam int64) (image.Image, time.Time, bool) {
	if l == nil {
		return nil, time.Time{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.frames[cam]
	if !ok {
		return nil, time.Time{}, false
	}
	if age := l.now().Sub(f.at); age > l.keep() || age < -l.keep() {
		delete(l.frames, cam)
		return nil, time.Time{}, false
	}
	return f.img, f.at, true
}
