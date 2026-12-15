package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// RelayController switches cameras' digital outputs.
type RelayController interface {
	Relays(ctx context.Context, cam store.Camera) ([]onvif.Relay, error)
	SetRelay(ctx context.Context, cam store.Camera, token string, active bool) error
	// Pulse switches an output on, and off again after seconds.
	Pulse(ctx context.Context, cam store.Camera, token string, seconds int) error
}

// ONVIFRelays is the production RelayController. Outputs are used rarely,
// so it connects for each request. Use one value (a pointer) for the API
// and the rules, so their pulses share timers.
type ONVIFRelays struct {
	// Store keeps the outputs waiting to be switched off, so a restart
	// in the middle of a pulse still switches them off; nil keeps them
	// only in memory.
	Store  *store.Store
	timers relayTimers
}

func (*ONVIFRelays) client(ctx context.Context, cam store.Camera) (*onvif.Client, error) {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	c.HTTP.Timeout = 5 * time.Second
	return c, c.Connect(ctx)
}

// Relays lists a camera's outputs.
func (o *ONVIFRelays) Relays(ctx context.Context, cam store.Camera) ([]onvif.Relay, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return nil, err
	}
	return c.RelayOutputs(ctx)
}

// SetRelay switches an output on or off. It cancels a pulse's pending
// switch-off: an output latched on stays on.
func (o *ONVIFRelays) SetRelay(ctx context.Context, cam store.Camera, token string, active bool) error {
	return o.pulses().set(ctx, cam, token, active)
}

// Pulse switches an output on now and off after seconds, in the
// background, so a gate opens for a while and closes again.
func (o *ONVIFRelays) Pulse(ctx context.Context, cam store.Camera, token string, seconds int) error {
	return o.pulses().pulse(ctx, cam, token, seconds)
}

// Resume switches off the outputs a pulse left on when the server
// stopped: at the time they were due, or now if that has passed.
func (o *ONVIFRelays) Resume(ctx context.Context) {
	if o.Store == nil {
		return
	}
	offs, err := o.Store.RelayOffs(ctx)
	if err != nil {
		slog.Warn("cannot read the camera outputs waiting to be switched off", "err", err)
		return
	}
	t := o.pulses()
	for _, off := range offs {
		cam, err := o.Store.Camera(ctx, off.CameraID)
		if err != nil {
			continue // the camera has gone
		}
		t.resume(cam, off.Token, off.At)
	}
}

// StuckRelays lists the outputs a pulse could not switch off, which
// are being tried again.
func (o *ONVIFRelays) StuckRelays() []StuckRelay { return o.pulses().stuckList() }

func (o *ONVIFRelays) pulses() *relayTimers {
	o.timers.once.Do(func() {
		o.timers.switchTo = func(ctx context.Context, cam store.Camera, token string, active bool) error {
			c, err := o.client(ctx, cam)
			if err != nil {
				return err
			}
			return c.SetRelay(ctx, token, active)
		}
		if o.Store != nil {
			o.timers.save = o.Store.SetRelayOffs
			o.timers.camera = o.Store.Camera
		}
	})
	return &o.timers
}

// StuckRelay is a camera output a pulse could not switch off: it may
// still be on.
type StuckRelay struct {
	Camera store.Camera
	Token  string
	// Since is when the pulse was to end; Tries how many times switching
	// it off failed since, and Err the last reason.
	Since time.Time
	Tries int
	Err   error
}

// relayWatcher is a RelayController that knows the outputs it could not
// switch off, for System health.
type relayWatcher interface {
	StuckRelays() []StuckRelay
}

// relayTimers keeps one pending switch-off for each camera output. A new
// pulse on an output already pulsed moves its switch-off later, never
// earlier, and switching the output on or off by hand cancels it: an
// untracked timer per pulse turned a floodlight off when the first pulse
// ended, and closed a gate latched open for an evacuation. Requests to
// one output are made one at a time. A switch-off that fails is kept and
// tried again, ever less often, until it works or the output is switched
// by hand: a gate must not be left open with nothing said.
type relayTimers struct {
	once sync.Once
	// switchTo switches an output on the camera.
	switchTo func(ctx context.Context, cam store.Camera, token string, active bool) error
	// save keeps the pending switch-offs; nil keeps none.
	save func(ctx context.Context, offs []store.RelayOff) error
	// camera reads a camera's current settings; nil uses the ones the
	// pulse had.
	camera func(ctx context.Context, id int64) (store.Camera, error)

	mu      sync.Mutex
	pending map[relayKey]*relayOff
	locks   map[relayKey]*sync.Mutex
	// saveMu keeps saves in order, so the last one saved is the latest.
	saveMu sync.Mutex
}

// relaySecond is how long a pulse's second lasts; tests shorten it.
var relaySecond = time.Second

type relayKey struct {
	camera int64
	token  string
}

type relayOff struct {
	cam   store.Camera
	at    time.Time
	timer *time.Timer
	// tries counts the switch-offs that failed; err is the last reason.
	tries int
	err   error
}

// relayRetry is how long after its tries-th failure a switch-off is
// tried again: 5 s, doubling, then every minute.
func relayRetry(tries int) time.Duration {
	return time.Duration(min(5<<min(tries-1, 4), 60)) * relaySecond
}

// lock serialises requests to one output.
func (t *relayTimers) lock(k relayKey) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.locks == nil {
		t.locks = map[relayKey]*sync.Mutex{}
	}
	l, ok := t.locks[k]
	if !ok {
		l = &sync.Mutex{}
		t.locks[k] = l
	}
	return l
}

// set switches an output by hand, cancelling its pending switch-off.
func (t *relayTimers) set(ctx context.Context, cam store.Camera, token string, active bool) error {
	k := relayKey{cam.ID, token}
	l := t.lock(k)
	l.Lock()
	defer l.Unlock()
	if err := t.switchTo(ctx, cam, token, active); err != nil {
		return err
	}
	t.schedule(k, nil)
	return nil
}

// pulse switches an output on and schedules it off.
func (t *relayTimers) pulse(ctx context.Context, cam store.Camera, token string, seconds int) error {
	k := relayKey{cam.ID, token}
	l := t.lock(k)
	l.Lock()
	defer l.Unlock()
	if err := t.switchTo(ctx, cam, token, true); err != nil {
		return err
	}
	at := time.Now().Add(time.Duration(seconds) * relaySecond)
	t.mu.Lock()
	cur := t.pending[k]
	t.mu.Unlock()
	if cur != nil && cur.at.After(at) {
		return nil // a longer pulse is still running
	}
	t.schedule(k, &relayOff{cam: cam, at: at})
	return nil
}

// resume schedules a switch-off kept from before a restart.
func (t *relayTimers) resume(cam store.Camera, token string, at time.Time) {
	t.schedule(relayKey{cam.ID, token}, &relayOff{cam: cam, at: at})
}

// schedule replaces an output's pending switch-off with off (nil for
// none) and saves the list.
func (t *relayTimers) schedule(k relayKey, off *relayOff) {
	t.mu.Lock()
	if t.pending == nil {
		t.pending = map[relayKey]*relayOff{}
	}
	if cur := t.pending[k]; cur != nil {
		cur.timer.Stop()
		delete(t.pending, k)
	}
	if off != nil {
		off.timer = time.AfterFunc(max(time.Until(off.at), 0), func() { t.fire(k, off) })
		t.pending[k] = off
	}
	t.mu.Unlock()
	t.persist()
}

// fire switches an output off when its pulse ends, unless the pulse was
// replaced or cancelled meanwhile. If the camera doesn't do it, the
// switch-off is kept, here and in the store, and tried again later.
func (t *relayTimers) fire(k relayKey, off *relayOff) {
	l := t.lock(k)
	l.Lock()
	defer l.Unlock()
	t.mu.Lock()
	if t.pending[k] != off {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cam := off.cam
	if t.camera != nil {
		// Its current settings, such as a password corrected since.
		c, err := t.camera(ctx, k.camera)
		if errors.Is(err, store.ErrNotFound) {
			slog.Warn("a camera output a pulse switched on is not switched off: the camera has been removed",
				"camera", k.camera, "output", k.token)
			t.drop(k, off)
			return
		}
		if err == nil {
			cam = c
		}
	}
	// Try twice: leaving a gate open is worse than one extra request.
	err := t.switchTo(ctx, cam, k.token, false)
	if err != nil {
		err = t.switchTo(ctx, cam, k.token, false)
	}
	if err == nil {
		if off.tries > 0 {
			slog.Info("a camera output a pulse left on is switched off at last",
				"camera", cam.ID, "name", cam.Name, "output", k.token, "failed_tries", off.tries)
		}
		t.drop(k, off)
		return
	}
	t.mu.Lock()
	if t.pending[k] != off {
		t.mu.Unlock()
		return
	}
	off.cam = cam
	off.tries++
	off.err = err
	wait := relayRetry(off.tries)
	off.timer = time.AfterFunc(wait, func() { t.fire(k, off) })
	t.mu.Unlock()
	slog.Error("a camera output could not be switched off after its pulse, so it may still be on; trying again",
		"camera", cam.ID, "name", cam.Name, "output", k.token, "tries", off.tries, "again_in", wait, "err", err)
}

// drop forgets an output's switch-off, if it is still off, and saves the
// list.
func (t *relayTimers) drop(k relayKey, off *relayOff) {
	t.mu.Lock()
	if t.pending[k] != off {
		t.mu.Unlock()
		return
	}
	delete(t.pending, k)
	t.mu.Unlock()
	t.persist()
}

// stuckList returns the outputs whose switch-off has failed and is being
// tried again.
func (t *relayTimers) stuckList() []StuckRelay {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []StuckRelay
	for k, off := range t.pending {
		if off.tries > 0 {
			out = append(out, StuckRelay{Camera: off.cam, Token: k.token, Since: off.at, Tries: off.tries, Err: off.err})
		}
	}
	slices.SortFunc(out, func(a, b StuckRelay) int {
		return cmp.Or(cmp.Compare(a.Camera.ID, b.Camera.ID), strings.Compare(a.Token, b.Token))
	})
	return out
}

// persist saves the pending switch-offs as they are now.
func (t *relayTimers) persist() {
	if t.save == nil {
		return
	}
	t.saveMu.Lock()
	defer t.saveMu.Unlock()
	t.mu.Lock()
	list := make([]store.RelayOff, 0, len(t.pending))
	for k, off := range t.pending {
		list = append(list, store.RelayOff{CameraID: k.camera, Token: k.token, At: off.at.UTC()})
	}
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := t.save(ctx, list); err != nil {
		slog.Warn("cannot save the camera outputs waiting to be switched off", "err", err)
	}
}

// listRelays lists a camera's outputs (relays). A camera without any gives
// an empty list.
func (s *Server) listRelays(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if s.Relays == nil {
		writeJSON(w, http.StatusOK, map[string]any{"relays": []onvif.Relay{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := s.Relays.Relays(ctx, cam)
	if err != nil {
		s.Log.Info("cannot list camera outputs", "camera", id, "err", err)
		// Many cameras have no outputs and answer with a fault.
		writeJSON(w, http.StatusOK, map[string]any{"relays": []onvif.Relay{}, "error": "the camera did not list any outputs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"relays": list})
}

// setRelay switches an output: {"active": true} or false, or with
// "seconds" on for that long.
func (s *Server) setRelay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	token := r.PathValue("token")
	var req struct {
		Active  bool `json:"active"`
		Seconds int  `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if token == "" || len(token) > 64 || req.Seconds < 0 || req.Seconds > store.MaxRelaySeconds || (req.Seconds > 0 && !req.Active) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("switch an output on, off, or on for 1 to %d seconds", store.MaxRelaySeconds)})
		return
	}
	if s.Relays == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera outputs are not available"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var err error
	what := "off"
	switch {
	case req.Seconds > 0:
		err = s.Relays.Pulse(ctx, cam, token, req.Seconds)
		what = "on for " + strconv.Itoa(req.Seconds) + " s"
	default:
		err = s.Relays.SetRelay(ctx, cam, token, req.Active)
		if req.Active {
			what = "on"
		}
	}
	if err != nil {
		s.Log.Info("camera output failed", "camera", id, "output", token, "err", err)
		msg := "the camera did not switch the output"
		if errors.Is(err, onvif.ErrUnauthorized) {
			msg = "the camera rejected its saved username or password"
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	s.audit(r, "", "relay.set", fmt.Sprintf("camera %d output %q %s", id, token, what))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
