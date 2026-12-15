package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// syncBuffer is a log that tests read while timers write to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor polls cond until it holds or a second passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// A pulse's switch-off that fails, as when the camera reboots or its
// network drops just then, is kept and tried again until it works, with
// the output listed as stuck on meanwhile, rather than leaving a gate
// open with nothing said (QUAL-4).
func TestPulseSwitchOffIsRetriedUntilItWorks(t *testing.T) {
	defer func(d time.Duration) { relaySecond = d }(relaySecond)
	relaySecond = 2 * time.Millisecond
	var logs syncBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	var offTries atomic.Int32
	var failOff atomic.Bool
	failOff.Store(true)
	var mu sync.Mutex
	var saved []store.RelayOff
	rt := &relayTimers{
		switchTo: func(_ context.Context, _ store.Camera, _ string, active bool) error {
			if !active {
				offTries.Add(1)
				if failOff.Load() {
					return errors.New("dial tcp 10.0.0.9:80: i/o timeout")
				}
			}
			return nil
		},
		save: func(_ context.Context, offs []store.RelayOff) error {
			mu.Lock()
			defer mu.Unlock()
			saved = offs
			return nil
		},
	}
	gate := store.Camera{ID: 7, Name: "Gate"}
	if err := rt.pulse(context.Background(), gate, "relay1", 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a second round of tries", func() bool { return offTries.Load() >= 4 })

	stuck := rt.stuckList()
	if len(stuck) != 1 || stuck[0].Camera.ID != 7 || stuck[0].Token != "relay1" || stuck[0].Tries < 2 || stuck[0].Err == nil || stuck[0].Since.IsZero() {
		t.Fatalf("stuck %+v", stuck)
	}
	mu.Lock()
	kept := len(saved)
	mu.Unlock()
	if kept != 1 {
		t.Errorf("the switch-off is not kept for after a restart: %v", saved)
	}
	if out := logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "relay1") {
		t.Errorf("nothing logged: %q", out)
	}

	// The camera answers again: the output goes off and is no longer stuck.
	failOff.Store(false)
	waitFor(t, "the switch-off", func() bool { return len(rt.stuckList()) == 0 })
	rt.mu.Lock()
	pending := len(rt.pending)
	rt.mu.Unlock()
	mu.Lock()
	left := len(saved)
	mu.Unlock()
	if pending != 0 || left != 0 {
		t.Errorf("still pending %d, saved %d", pending, left)
	}
	if !strings.Contains(logs.String(), "switched off") {
		t.Errorf("not logged that it went off: %q", logs.String())
	}
}

// Switching a stuck output by hand settles it, and a camera that has
// been removed is not tried for ever.
func TestStuckOutputEnds(t *testing.T) {
	defer func(d time.Duration) { relaySecond = d }(relaySecond)
	relaySecond = 2 * time.Millisecond
	var fail atomic.Bool
	fail.Store(true)
	var gone atomic.Bool
	rt := &relayTimers{
		switchTo: func(_ context.Context, _ store.Camera, _ string, active bool) error {
			if !active && fail.Load() {
				return errors.New("no answer")
			}
			return nil
		},
		camera: func(_ context.Context, id int64) (store.Camera, error) {
			if gone.Load() {
				return store.Camera{}, store.ErrNotFound
			}
			return store.Camera{ID: id, Name: fmt.Sprint("camera ", id)}, nil
		},
	}
	ctx := context.Background()
	rt.pulse(ctx, store.Camera{ID: 1}, "gate", 1)
	waitFor(t, "the gate to be stuck", func() bool { return len(rt.stuckList()) == 1 })
	// The latest camera settings are used, such as a corrected password.
	if s := rt.stuckList(); s[0].Camera.Name != "camera 1" {
		t.Errorf("tried with %+v", s[0].Camera)
	}
	fail.Store(false)
	if err := rt.set(ctx, store.Camera{ID: 1}, "gate", true); err != nil {
		t.Fatal(err)
	}
	if s := rt.stuckList(); len(s) != 0 {
		t.Errorf("latched on by hand, still stuck: %+v", s)
	}

	fail.Store(true)
	rt.pulse(ctx, store.Camera{ID: 2}, "light", 1)
	waitFor(t, "the light to be stuck", func() bool { return len(rt.stuckList()) == 1 })
	gone.Store(true)
	waitFor(t, "the removed camera to be dropped", func() bool {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return len(rt.pending) == 0
	})
	if s := rt.stuckList(); len(s) != 0 {
		t.Errorf("a removed camera is still stuck: %+v", s)
	}
}

// fakeStuck is a RelayController with outputs it could not switch off.
type fakeStuck struct {
	fakeRelays
	stuck []StuckRelay
}

func (f *fakeStuck) StuckRelays() []StuckRelay { return f.stuck }

// System health lists an output left on, as critical, until it is off.
func TestHealthListsStuckOutputs(t *testing.T) {
	ht := newHealthTest(t)
	cam, err := ht.api.Store.Camera(context.Background(), ht.camA)
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-5 * time.Minute)
	ht.api.Relays = &fakeStuck{stuck: []StuckRelay{{Camera: cam, Token: "relay1", Since: since, Tries: 6, Err: errors.New("i/o timeout")}}}
	key := fmt.Sprintf("relay.stuck:%d:relay1", ht.camA)
	ov := ht.overview(t, ht.op)
	var p *HealthProblem
	for i := range ov.Problems {
		if ov.Problems[i].Key == key {
			p = &ov.Problems[i]
		}
	}
	if p == nil || p.Severity != SeverityCritical || p.CameraID != ht.camA || p.Area != store.HealthCameras ||
		!strings.Contains(p.Title, "relay1") || !strings.Contains(p.Detail, "trying") || p.Since == nil {
		t.Fatalf("problem %+v in %q", p, keys(ov.Problems))
	}
	ht.api.Relays = &fakeStuck{}
	if ov := ht.overview(t, ht.op); strings.Contains(keys(ov.Problems), "relay.stuck") {
		t.Errorf("still listed once off: %q", keys(ov.Problems))
	}
}
