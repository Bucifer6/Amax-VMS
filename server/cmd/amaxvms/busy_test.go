package main

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

// A camera is busy while an alarm of it is open, and for two minutes
// after anything else happens at it; its own state changes don't count.
func TestBusyCameras(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	b := newBusyCameras()
	b.now = func() time.Time { return now }
	busy := func(want ...int64) {
		t.Helper()
		w := map[int64]bool{}
		for _, id := range want {
			w[id] = true
		}
		if got := b.busy(); !maps.Equal(got, w) {
			t.Fatalf("busy %v, want %v", got, w)
		}
	}
	b.note(events.New("camera.offline", 1, nil))
	b.note(events.New("recording.stopped", 1, nil))
	b.note(events.New("motion", 0, nil))
	busy()
	b.note(events.New("motion", 2, nil))
	b.note(events.New(events.AlarmStarted, 3, map[string]any{"alarm_id": int64(7)}))
	b.note(events.New(events.AlarmStarted, 3, map[string]any{"alarm_id": int64(8)}))
	busy(2, 3)
	now = now.Add(busyFor)
	busy(3)
	b.note(events.New(events.AlarmAcknowledged, 3, map[string]any{"alarm_id": int64(7)}))
	busy(3)
	b.note(events.New("alarm.resolved", 3, map[string]any{"alarm_id": int64(8)}))
	busy()
	b.note(events.New(events.AlarmStarted, 4, map[string]any{"alarm_id": int64(9)}))
	now = now.Add(time.Hour)
	busy(4)
	b.note(events.New("alarm.ended", 4, map[string]any{"alarm_id": int64(9)}))
	busy()
}

// An alarm closed without an event that says so (pruned unacknowledged,
// or its end missed by this subscriber) stops counting after a day, or
// at once when the bus says events were missed.
func TestBusyCamerasForgetAlarmsNotClosed(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	b := newBusyCameras()
	b.now = func() time.Time { return now }
	b.note(events.New(events.AlarmStarted, 1, map[string]any{"alarm_id": int64(1)}))
	now = now.Add(12 * time.Hour)
	b.note(events.New(events.AlarmStarted, 2, map[string]any{"alarm_id": int64(2)}))
	if got := b.busy(); !maps.Equal(got, map[int64]bool{1: true, 2: true}) {
		t.Fatalf("busy %v", got)
	}
	now = now.Add(12 * time.Hour)
	if got := b.busy(); !maps.Equal(got, map[int64]bool{2: true}) {
		t.Fatalf("a day on: busy %v, want only camera 2", got)
	}
	if len(b.open) != 1 {
		t.Errorf("open alarms kept: %v", b.open)
	}
	b.note(events.New(events.Resync, 0, map[string]any{"missed": int64(3)}))
	if got := b.busy(); len(got) != 0 || len(b.open) != 0 {
		t.Fatalf("after a resync: busy %v, open %v", got, b.open)
	}
}

// It follows the event bus.
func TestBusyCamerasFollowTheBus(t *testing.T) {
	bus := &events.Bus{}
	b := newBusyCameras()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { b.run(ctx, bus); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for !b.busy()[5] {
		if time.Now().After(deadline) {
			t.Fatal("camera 5 never busy")
		}
		bus.Publish(events.New("motion", 5, nil))
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}
