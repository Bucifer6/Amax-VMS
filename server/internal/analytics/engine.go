package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // cameras serve JPEG snapshots
	"log/slog"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Source is the alarm source the server's own analytics report as, so
// they are told apart from the camera's.
const Source = "server"

// Grab returns the camera's current picture.
type Grab func(ctx context.Context) (image.Image, error)

// FrameSource prepares to take pictures from a camera.
type FrameSource func(ctx context.Context, cam store.Camera) (Grab, error)

// Detector finds objects in a picture; nil when no model is installed.
type Detector interface {
	Detect(ctx context.Context, img image.Image) ([]Detection, error)
}

// Detection is an object found in a picture.
type Detection struct {
	// Kind is person or vehicle, or empty for things people carry.
	Kind string
	// Class is the detector's own class, such as car, truck or backpack.
	Class string
	// Custom marks something the site's own trained model found, such as
	// a forklift; Class is its name and it raises alarms of that kind.
	Custom bool
	Score  float64
	// Box is x0, y0, x1, y1 as fractions of the picture.
	Box [4]float64
}

// Engine runs analytics on every camera that has them turned on.
type Engine struct {
	Store interface {
		Cameras(ctx context.Context) ([]store.Camera, error)
	}
	// Emit records an alarm change; alarms.Watcher.Record in production.
	Emit   func(ctx context.Context, cameraID int64, a onvif.Alarm)
	Log    *slog.Logger
	Frames FrameSource
	// Detector finds people and vehicles; nil turns that off.
	Detector Detector
	// Found, when set, is given each person and vehicle once it has left
	// a camera's view, described, for searching footage.
	Found func(ctx context.Context, o store.Object)
	// Live, when set, keeps each picture's outlines (what moved, who and
	// what was found) for drawing over live video.
	Live *Live
	// Latest, when set, keeps each camera's newest picture, privacy zones
	// covered, for alarm pictures.
	Latest *Latest
	// Interval is the time between frames; default 1 s.
	Interval time.Duration
	// Reconcile is how often settings are read again; default 15 s.
	Reconcile time.Duration
	Now       func() time.Time

	mu      sync.Mutex
	running map[int64]job
}

type job struct {
	key  string
	stop context.CancelFunc
	done chan struct{}
}

// Run keeps analytics running until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	if e.Frames == nil {
		e.Frames = ONVIFFrames
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	every := e.Reconcile
	if every == 0 {
		every = 15 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		e.reconcile(ctx)
		select {
		case <-ctx.Done():
			e.mu.Lock()
			for _, j := range e.running {
				j.stop()
				<-j.done
			}
			e.running = nil
			e.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (e *Engine) reconcile(ctx context.Context) {
	cams, err := e.Store.Cameras(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.Log.Warn("analytics: cannot list cameras", "err", err)
		}
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running == nil {
		e.running = map[int64]job{}
	}
	want := map[int64]store.Camera{}
	for _, c := range cams {
		if a := c.Analytics; a != nil && (a.Motion || (a.Objects && e.Detector != nil)) {
			want[c.ID] = c
		}
	}
	for id, j := range e.running {
		if c, ok := want[id]; !ok || key(c) != j.key {
			j.stop()
			<-j.done
			delete(e.running, id)
		}
	}
	for id, c := range want {
		if _, ok := e.running[id]; ok {
			continue
		}
		jctx, stop := context.WithCancel(ctx)
		j := job{key: key(c), stop: stop, done: make(chan struct{})}
		e.running[id] = j
		go func() {
			defer close(j.done)
			e.watch(jctx, c)
		}()
	}
}

// key changes when anything the job depends on changes.
func key(c store.Camera) string {
	b, _ := json.Marshal(c.Analytics)
	var zones []byte
	if c.Privacy != nil {
		zones, _ = json.Marshal(c.Privacy.Zones)
	}
	return fmt.Sprint(c.DeviceURL, "\x00", c.Username, "\x00", c.Password, "\x00", string(b), "\x00", string(zones))
}

// watch analyses one camera's frames until ctx ends.
func (e *Engine) watch(ctx context.Context, cam store.Camera) {
	a := cam.Analytics
	interval := e.Interval
	if interval == 0 {
		interval = time.Second
	}
	// Motion always runs: with motion events off it still decides when
	// to look for objects, which is the costly part.
	m := NewMotion(*a, interval)
	report := a.Motion
	objects := newObjects(a, e.Detector)
	var fl *follower
	if objects != nil {
		fl = newFollower(a)
	}
	var tr *tracker
	if objects != nil && e.Found != nil {
		tr = newTracker(cam.ID)
	}
	found := func(ctx context.Context, list []store.Object) {
		for _, o := range list {
			e.Found(ctx, o)
		}
	}
	defer func() {
		// Settings changed or the camera went: end what was going on.
		end := context.WithoutCancel(ctx)
		if report && m.Active() {
			e.Emit(end, cam.ID, onvif.Alarm{Kind: onvif.AlarmMotion, Source: Source, Active: false, Time: e.Now()})
		}
		for _, kind := range objects.active() {
			e.Emit(end, cam.ID, onvif.Alarm{Kind: kind, Source: Source, Active: false, Time: e.Now()})
		}
		for _, ev := range fl.active() {
			e.Emit(end, cam.ID, onvif.Alarm{Kind: ev.kind, Source: ev.source, Active: false, Time: e.Now()})
		}
		if tr != nil {
			found(end, tr.flush())
		}
		e.Live.Clear(cam.ID)
		e.Latest.Put(cam.ID, nil, time.Time{})
	}()
	backoff := 5 * time.Second
	var grab Grab
	failures := 0
	// empty counts looks in a row that found nothing at all.
	empty, skip := 0, false
	tick := 0
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if grab == nil {
			g, err := e.Frames(ctx, cam)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				e.Log.Info("analytics: cannot take pictures from camera; retrying", "camera", cam.ID, "err", err, "in", backoff)
				if !sleep(ctx, backoff) {
					return
				}
				backoff = min(backoff*2, 5*time.Minute)
				continue
			}
			grab, backoff = g, 5*time.Second
		}
		fctx, cancel := context.WithTimeout(ctx, max(interval*3, 5*time.Second))
		img, err := grab(fctx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if failures++; failures == 3 {
				e.Log.Info("analytics: camera pictures failing", "camera", cam.ID, "err", err)
				grab = nil // connect again, in case the address changed
				failures = 0
			}
			continue
		}
		failures = 0
		// Privacy zones are covered before anything looks at the picture,
		// so nothing in them is detected or kept in an object's picture.
		img = Mask(img, cam.Privacy)
		now := e.Now()
		// Before any alarm this picture starts, so the alarm's picture is
		// the one that started it.
		e.Latest.Put(cam.ID, img, now)
		was := m.Active()
		if is := m.Feed(img); is != was && report {
			e.Emit(ctx, cam.ID, onvif.Alarm{Kind: onvif.AlarmMotion, Source: Source, Active: is, Time: now})
		}
		e.Live.PutMotion(cam.ID, &LiveMotion{Level: m.Level, Need: m.Need, Active: m.Active()})
		tick++
		look := objects != nil && (m.Moving() || objects.anyActive() || fl.busy(tick))
		var dets []Detection
		if look && empty >= quietAfter && !objects.anyActive() && tr.idle() && fl.idle() {
			// Something keeps moving but no one is there, such as trees
			// or rain: look every other picture until something shows up.
			skip = !skip
			look = !skip
		}
		if look {
			// Only look for objects while something moves, which keeps the
			// detector's work to the moments that matter. What the camera's
			// detection sensitivity counts as too unsure is dropped here,
			// before object events, rules, the search and live outlines.
			// Rules with a sensitivity of their own may want less sure
			// finds; each keeps what is sure enough for it.
			var changes []change
			var forRules []Detection
			objects.focus = nil
			if m.Moving() {
				box := m.Box
				objects.focus = &box
			}
			changes, dets, forRules = objects.feed(ctx, img, e.Log, cam.ID)
			if len(dets) == 0 {
				empty++
			} else {
				empty = 0
			}
			for _, ch := range changes {
				e.Emit(ctx, cam.ID, onvif.Alarm{Kind: ch.kind, Source: Source, Active: ch.active, Time: now})
			}
			for _, ev := range fl.feed(forRules, img, now) {
				e.Emit(ctx, cam.ID, onvif.Alarm{Kind: ev.kind, Source: ev.source, Active: ev.active, Pulse: ev.pulse, Time: now})
			}
			if tr != nil {
				found(ctx, tr.update(dets, img, now))
			}
		} else if tr != nil {
			found(ctx, tr.expire(now))
		}
		if e.Live != nil && (look || !objects.anyActive()) {
			// While objects are in view but this picture was skipped, the
			// last outlines stay until they expire.
			e.Live.Put(cam.ID, liveBoxes(m, m.Active(), dets))
		}
	}
}

// quietAfter is how many empty looks in a row, while something moves,
// halve how often the detector looks.
const quietAfter = 3

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// analysisWidth is the narrowest picture the analytics like to look at:
// in a smaller one, people far from the camera are too few pixels for
// the detector to know them, even with a closer look.
const analysisWidth = 960

// analysisProfile is the video profile whose snapshots the analytics
// look at: the smallest at least analysisWidth wide, so pictures stay
// quick to fetch and decode, else the largest there is.
func analysisProfile(streams []store.Stream) store.Stream {
	best := streams[0]
	for _, s := range streams[1:] {
		switch {
		case s.Width == 0:
		case best.Width == 0:
			best = s
		case best.Width < analysisWidth:
			// Too small: any wider one is better.
			if s.Width > best.Width {
				best = s
			}
		case s.Width >= analysisWidth && s.Width < best.Width:
			best = s
		}
	}
	return best
}

// ONVIFFrames takes pictures with the camera's ONVIF snapshot address,
// from the video profile analysisProfile picks.
func ONVIFFrames(ctx context.Context, cam store.Camera) (Grab, error) {
	if len(cam.Streams) == 0 {
		return nil, errors.New("camera has no video profiles")
	}
	profile := analysisProfile(cam.Streams)
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	if err := c.Connect(ctx); err != nil {
		return nil, err
	}
	uri, err := c.SnapshotURI(ctx, profile.ProfileToken)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (image.Image, error) {
		b, err := c.Snapshot(ctx, uri)
		if err != nil {
			return nil, err
		}
		return Decode(b)
	}, nil
}

// MaxPixels is the largest picture analysed: a little over 8K.
const MaxPixels = 40_000_000

// Decode reads a JPEG (or PNG) picture, refusing ones too big to handle.
func Decode(b []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("camera picture: %w", err)
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return nil, fmt.Errorf("camera picture is too big (%dx%d)", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}
