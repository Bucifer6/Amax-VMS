// Package alarms subscribes to each camera's ONVIF events and turns
// motion, tampering and input changes into alarm history and live events.
package alarms

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Event types for alarms; webhooks can subscribe to "alarm.*".
const (
	Started = "alarm.started"
	Ended   = "alarm.ended"
)

// Source yields a camera's alarms until ctx ends or the connection fails.
// It is onvif in production and a fake in tests.
type Source func(ctx context.Context, cam store.Camera, emit func(onvif.Alarm)) error

// Store is what the watcher records alarms in.
type Store interface {
	Cameras(ctx context.Context) ([]store.Camera, error)
	StartAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (store.Alarm, bool, error)
	EndAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (store.Alarm, bool, error)
}

// Watcher keeps one event subscription per camera, starting and stopping
// them as cameras are added and removed.
type Watcher struct {
	Store  Store
	Bus    *events.Bus
	Log    *slog.Logger
	Source Source
	// Reconcile is how often the camera list is checked; default 15 s.
	Reconcile time.Duration
	// MaxBackoff caps the wait between reconnects; default 5 min.
	MaxBackoff time.Duration

	mu      sync.Mutex
	running map[int64]running
}

type running struct {
	deviceURL, user, pass string
	stop                  context.CancelFunc
}

// Run watches cameras until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	if w.Source == nil {
		w.Source = ONVIF
	}
	every := w.Reconcile
	if every == 0 {
		every = 15 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.reconcile(ctx)
		select {
		case <-ctx.Done():
			w.mu.Lock()
			for _, r := range w.running {
				r.stop()
			}
			w.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (w *Watcher) reconcile(ctx context.Context) {
	cams, err := w.Store.Cameras(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.Log.Warn("alarms: cannot list cameras", "err", err)
		}
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running == nil {
		w.running = map[int64]running{}
	}
	want := map[int64]store.Camera{}
	for _, c := range cams {
		want[c.ID] = c
	}
	for id, r := range w.running {
		c, ok := want[id]
		if !ok || c.DeviceURL != r.deviceURL || c.Username != r.user || c.Password != r.pass {
			r.stop()
			delete(w.running, id)
		}
	}
	for id, c := range want {
		if _, ok := w.running[id]; ok {
			continue
		}
		cctx, stop := context.WithCancel(ctx)
		w.running[id] = running{deviceURL: c.DeviceURL, user: c.Username, pass: c.Password, stop: stop}
		go w.watch(cctx, c)
	}
}

// watch keeps a camera's subscription alive, reconnecting with backoff.
func (w *Watcher) watch(ctx context.Context, cam store.Camera) {
	maxBackoff := w.MaxBackoff
	if maxBackoff == 0 {
		maxBackoff = 5 * time.Minute
	}
	backoff := 5 * time.Second
	if backoff > maxBackoff {
		backoff = maxBackoff
	}
	for {
		start := time.Now()
		err := w.Source(ctx, cam, func(a onvif.Alarm) { w.handle(ctx, cam.ID, a) })
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		w.Log.Info("alarms: camera events stopped; retrying", "camera", cam.ID, "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// Record records an alarm change from another source, such as the
// server's own analytics, as if the camera had reported it.
func (w *Watcher) Record(ctx context.Context, cameraID int64, a onvif.Alarm) {
	w.handle(ctx, cameraID, a)
}

func (w *Watcher) handle(ctx context.Context, cameraID int64, a onvif.Alarm) {
	if a.Pulse {
		// A moment: recorded as an alarm that starts and ends at once.
		w.handle(ctx, cameraID, onvif.Alarm{Kind: a.Kind, Source: a.Source, Active: true, Time: a.Time, Topic: a.Topic})
		w.handle(ctx, cameraID, onvif.Alarm{Kind: a.Kind, Source: a.Source, Active: false, Time: a.Time, Topic: a.Topic})
		return
	}
	var (
		rec   store.Alarm
		isNew bool
		err   error
		typ   string
	)
	if a.Active {
		// A camera reports the current state when a subscription starts.
		// An alarm already active then is recorded too, since it is real.
		rec, isNew, err = w.Store.StartAlarm(ctx, cameraID, a.Kind, a.Source, a.Time)
		typ = Started
	} else {
		rec, isNew, err = w.Store.EndAlarm(ctx, cameraID, a.Kind, a.Source, a.Time)
		typ = Ended
	}
	if err != nil {
		w.Log.Warn("alarms: cannot record alarm", "camera", cameraID, "err", err)
		return
	}
	if !isNew || w.Bus == nil {
		return
	}
	data := map[string]any{"alarm_id": rec.ID, "kind": a.Kind, "priority": rec.Priority}
	if a.Source != "" {
		data["source"] = a.Source
	}
	if rec.Ended != nil {
		data["started_at"] = rec.Started
	}
	if typ == Started {
		w.Bus.PublishAlarmStarted(rec, a.Time, data)
		return
	}
	e := events.New(typ, cameraID, data)
	e.At = a.Time.UTC()
	w.Bus.Publish(e)
}

// ONVIF is the production Source: a PullPoint subscription, renewed every
// minute, pulled continuously.
func ONVIF(ctx context.Context, cam store.Camera, emit func(onvif.Alarm)) error {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	if err := c.Connect(ctx); err != nil {
		return err
	}
	sub, err := c.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sub.Unsubscribe(uctx)
	}()
	renewed := time.Now()
	ignored := map[string]bool{}
	for ctx.Err() == nil {
		if time.Since(renewed) > time.Minute {
			// Some cameras refuse Renew and extend the subscription on each
			// pull instead; if it really expired, the next pull fails.
			_ = sub.Renew(ctx)
			renewed = time.Now()
		}
		msgs, err := sub.Pull(ctx)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if a, ok := onvif.Classify(m); ok {
				emit(a)
			} else if !ignored[m.Topic] {
				// Once per topic, so a camera's other events can be found
				// when setting up analytics.
				ignored[m.Topic] = true
				slog.Info("alarms: camera event not used", "camera", cam.ID, "topic", m.Topic, "data", m.Data)
			}
		}
	}
	return nil
}
