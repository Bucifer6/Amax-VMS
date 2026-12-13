package alarms

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestEscalatorPublishes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	fire, _, _ := st.StartAlarm(ctx, 3, "fire", "Zone 1", t0)
	st.StartAlarm(ctx, 3, "motion", "", t0)

	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	now := t0
	e := &Escalator{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	for _, c := range []struct {
		after time.Duration
		want  int
	}{{time.Minute, 0}, {2*time.Minute + 5*time.Second, 1}, {3 * time.Minute, 0}, {4*time.Minute + 10*time.Second, 1}} {
		now = t0.Add(c.after)
		if got := e.Check(ctx); len(got) != c.want {
			t.Fatalf("after %s: %d escalated, want %d", c.after, len(got), c.want)
		}
	}
	var got []events.Event
	for len(got) < 2 {
		select {
		case ev := <-ch:
			got = append(got, ev)
		case <-time.After(time.Second):
			t.Fatalf("events: %+v", got)
		}
	}
	d := got[1].Data
	if got[1].Type != Escalated || got[1].CameraID != 3 || d["alarm_id"] != fire.ID || d["kind"] != "fire" || d["source"] != "Zone 1" ||
		d["priority"] != store.PriorityCritical || d["escalations"] != 2 || d["waiting_seconds"] != int64(250) ||
		!got[1].At.Equal(t0.Add(4*time.Minute+10*time.Second)) {
		t.Fatalf("event: %+v", got[1])
	}
}

func TestEscalatorRunStops(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	st.StartAlarm(ctx, 1, "panic", "", time.Now().Add(-10*time.Minute))
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(4)
	defer stop()
	done := make(chan struct{})
	go func() {
		(&Escalator{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Every: 10 * time.Millisecond}).Run(ctx)
		close(done)
	}()
	select {
	case ev := <-ch:
		if ev.Type != Escalated {
			t.Fatalf("event %s", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not escalated")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}
