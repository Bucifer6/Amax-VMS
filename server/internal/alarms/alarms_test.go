package alarms

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestWatcherRecordsAndPublishes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cam := store.Camera{Name: "Front", DeviceURL: "http://10.0.0.5/onvif/device_service", Username: "u", Password: "p",
		Streams: []store.Stream{{ProfileToken: "p1", Width: 640, Height: 480, RTSPURL: "rtsp://10.0.0.5/1"}}}
	if err := st.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}

	t0 := time.Now().UTC().Truncate(time.Millisecond)
	var connects atomic.Int32
	src := func(ctx context.Context, c store.Camera, emit func(onvif.Alarm)) error {
		if connects.Add(1) == 1 {
			emit(onvif.Alarm{Kind: onvif.AlarmMotion, Active: false, Time: t0, Initial: true}) // idle at start: nothing
			emit(onvif.Alarm{Kind: onvif.AlarmMotion, Active: true, Time: t0.Add(time.Second)})
			emit(onvif.Alarm{Kind: onvif.AlarmMotion, Active: true, Time: t0.Add(2 * time.Second)}) // repeat: nothing
			emit(onvif.Alarm{Kind: onvif.AlarmMotion, Active: false, Time: t0.Add(5 * time.Second)})
			return io.ErrUnexpectedEOF // connection drops: the watcher retries
		}
		<-ctx.Done()
		return nil
	}
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	w := &Watcher{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Source: src,
		Reconcile: 20 * time.Millisecond, MaxBackoff: 10 * time.Millisecond}
	go w.Run(ctx)

	var got []events.Event
	timeout := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case e := <-ch:
			got = append(got, e)
		case <-timeout:
			t.Fatalf("events so far: %+v", got)
		}
	}
	if got[0].Type != Started || got[1].Type != Ended || got[0].CameraID != cam.ID || got[0].Data["kind"] != "motion" ||
		got[0].Data["priority"] != store.PriorityLow || got[1].Data["priority"] != store.PriorityLow {
		t.Fatalf("events = %+v", got)
	}
	if !got[1].At.Equal(t0.Add(5 * time.Second)) {
		t.Fatalf("end event time %v", got[1].At)
	}
	list, _ := st.Alarms(ctx, store.AlarmFilter{CameraID: cam.ID, Before: time.Now().Add(time.Hour)})
	if len(list) != 1 || list[0].Ended == nil || list[0].Ended.Sub(list[0].Started) != 4*time.Second {
		t.Fatalf("history = %+v", list)
	}
	// It reconnected after the drop.
	deadline := time.Now().Add(time.Second)
	for connects.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if connects.Load() < 2 {
		t.Fatal("did not reconnect")
	}

	// Removing the camera stops its subscription.
	if err := st.DeleteCamera(ctx, cam.ID); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(time.Second)
	for {
		w.mu.Lock()
		n := len(w.running)
		w.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("subscription still running after the camera was removed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWatcherRecordsPulse(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	cam := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.6/onvif/device_service",
		Streams: []store.Stream{{ProfileToken: "p1", Width: 640, Height: 480, RTSPURL: "rtsp://10.0.0.6/1"}}}
	if err := st.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	w := &Watcher{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	at := time.Now().UTC().Truncate(time.Millisecond)
	w.handle(ctx, cam.ID, onvif.Alarm{Kind: onvif.AlarmPerson, Source: "Line 1", Active: true, Pulse: true, Time: at})
	w.handle(ctx, cam.ID, onvif.Alarm{Kind: onvif.AlarmPerson, Source: "Line 1", Active: true, Pulse: true, Time: at.Add(time.Second)})

	var types []string
	for len(types) < 4 {
		select {
		case e := <-ch:
			types = append(types, e.Type)
			if e.Data["kind"] != "person" || e.Data["source"] != "Line 1" {
				t.Fatalf("event %+v", e)
			}
		case <-time.After(time.Second):
			t.Fatalf("events so far: %v", types)
		}
	}
	if types[0] != Started || types[1] != Ended || types[2] != Started || types[3] != Ended {
		t.Fatalf("types = %v", types)
	}
	list, _ := st.Alarms(ctx, store.AlarmFilter{CameraID: cam.ID, Before: time.Now().Add(time.Hour)})
	if len(list) != 2 {
		t.Fatalf("history = %+v", list)
	}
	for _, a := range list {
		if a.Ended == nil || !a.Ended.Equal(a.Started) {
			t.Fatalf("pulse not a moment: %+v", a)
		}
	}
}
