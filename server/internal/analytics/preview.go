package analytics

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MaxPreview is the longest a motion preview runs.
const MaxPreview = 2 * time.Minute

// MaxPreviews is how many motion previews run at once, on all cameras.
const MaxPreviews = 16

// ErrTooManyPreviews is returned when MaxPreviews are running.
var ErrTooManyPreviews = errors.New("too many motion previews at once")

// PreviewStatus is what a motion preview saw in its latest picture.
type PreviewStatus struct {
	// Level is the share of the watched picture that changed, Need the
	// share that must; see Motion.Level and Motion.Need. Both are 0 until
	// the first picture, as the need's 2-cell minimum depends on the
	// picture's shape.
	Level float64 `json:"level"`
	Need  float64 `json:"need"`
	// Active is whether the draft settings would call it motion now.
	Active bool `json:"active"`
	// Box is the area that changed, x0, y0, x1, y1 as fractions of the
	// picture; all 0 when nothing has.
	Box [4]float64 `json:"box"`
	// Running is false once the preview has stopped: its time is up, it
	// was stopped, or another took its place.
	Running bool `json:"running"`
	// Pictures counts the pictures looked at; the first only starts the
	// comparison.
	Pictures int `json:"pictures"`
	// Until is when the preview stops.
	Until time.Time `json:"until"`
	// Error says why the camera's pictures can't be had, while they
	// can't.
	Error string `json:"error,omitempty"`
}

// PreviewRun is a motion preview to start.
type PreviewRun struct {
	// Camera is the camera, with its privacy zones, which are covered
	// before motion is looked for, as the engine does.
	Camera store.Camera
	// Analytics are the draft settings to try.
	Analytics store.Analytics
	// Frames takes the camera's pictures.
	Frames FrameSource
	// Interval is the time between pictures, as the engine's; For how
	// long the preview runs, at most MaxPreview. 0 means 1 s and
	// MaxPreview.
	Interval, For time.Duration
}

// Previews runs short motion previews: a camera's pixel motion with
// draft settings, on its own pictures, so an admin sees the level
// against the threshold before saving. At most one runs on a camera; a
// new one takes its place. Each stops after its time, at most
// MaxPreview. The zero value is ready to use.
type Previews struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu   sync.Mutex
	runs map[int64]*preview
}

type preview struct {
	stop   context.CancelFunc
	done   chan struct{}
	ended  time.Time
	status PreviewStatus
}

func (p *Previews) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Start starts a preview on run.Camera, in place of any running there,
// and returns its status. It returns ErrTooManyPreviews when
// MaxPreviews run on other cameras.
func (p *Previews) Start(run PreviewRun) (PreviewStatus, error) {
	if run.Interval <= 0 {
		run.Interval = time.Second
	}
	if run.For <= 0 || run.For > MaxPreview {
		run.For = MaxPreview
	}
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.runs == nil {
		p.runs = map[int64]*preview{}
	}
	running := 0
	for cam, r := range p.runs {
		switch {
		case !r.status.Running && now.Sub(r.ended) > 10*time.Minute:
			delete(p.runs, cam) // long stopped: nobody is asking
		case r.status.Running && cam != run.Camera.ID:
			running++
		}
	}
	if running >= MaxPreviews {
		return PreviewStatus{}, ErrTooManyPreviews
	}
	if old := p.runs[run.Camera.ID]; old != nil {
		old.stop()
	}
	ctx, stop := context.WithTimeout(context.Background(), run.For)
	r := &preview{stop: stop, done: make(chan struct{}), status: PreviewStatus{Running: true, Until: now.Add(run.For).UTC()}}
	m := NewMotion(run.Analytics, run.Interval)
	p.runs[run.Camera.ID] = r
	go func() {
		defer close(r.done)
		defer stop()
		p.run(ctx, r, m, run)
		p.mu.Lock()
		r.status.Running = false
		r.ended = p.now()
		p.mu.Unlock()
	}()
	return r.status, nil
}

// Status returns a camera's preview, running or stopped; false when
// there is none.
func (p *Previews) Status(cam int64) (PreviewStatus, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.runs[cam]
	if r == nil {
		return PreviewStatus{}, false
	}
	return r.status, true
}

// Stop stops a camera's preview, waits for it to end and forgets it;
// false when the camera had none.
func (p *Previews) Stop(cam int64) bool {
	p.mu.Lock()
	r := p.runs[cam]
	delete(p.runs, cam)
	p.mu.Unlock()
	if r == nil {
		return false
	}
	r.stop()
	<-r.done
	return true
}

// Close stops every preview and waits for them to end.
func (p *Previews) Close() {
	p.mu.Lock()
	runs := p.runs
	p.runs = nil
	p.mu.Unlock()
	for _, r := range runs {
		r.stop()
		<-r.done
	}
}

// run takes the camera's pictures until ctx ends, feeding them to m.
func (p *Previews) run(ctx context.Context, r *preview, m *Motion, run PreviewRun) {
	set := func(f func(s *PreviewStatus)) {
		p.mu.Lock()
		defer p.mu.Unlock()
		f(&r.status)
	}
	fail := func(err error) {
		msg := "the camera did not send a picture"
		if errors.Is(err, onvif.ErrUnauthorized) {
			msg = "the camera rejected its saved username or password"
		}
		set(func(s *PreviewStatus) { s.Error = msg })
	}
	var grab Grab
	t := time.NewTicker(run.Interval)
	defer t.Stop()
	for first := true; ; first = false {
		if !first {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
		if grab == nil {
			g, err := run.Frames(ctx, run.Camera)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				fail(err)
				// Try again a little later, not every picture.
				if !sleep(ctx, max(5*run.Interval, 2*time.Second)) {
					return
				}
				continue
			}
			grab = g
		}
		fctx, cancel := context.WithTimeout(ctx, max(run.Interval*3, 5*time.Second))
		img, err := grab(fctx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fail(err)
			continue
		}
		active := m.Feed(Mask(img, run.Camera.Privacy))
		set(func(s *PreviewStatus) {
			s.Level, s.Need, s.Active, s.Error = m.Level, m.Need, active, ""
			s.Box = [4]float64{}
			if m.Level >= m.Need && m.Level > 0 {
				s.Box = m.Box
			}
			s.Pictures++
		})
	}
}
