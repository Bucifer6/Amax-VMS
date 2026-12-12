package media

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

func TestMonitorPublishesChanges(t *testing.T) {
	var online atomic.Bool
	online.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/paths/list" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `{"itemCount":3,"items":[
			{"name":"cam1_hi","online":%t,"recording":%t,"readerCount":2},
			{"name":"cam1_lo","online":true,"recording":true,"tracks":["H264","G711"]},
			{"name":"other","online":true}]}`, online.Load(), online.Load())
	}))
	defer api.Close()

	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	m := &Monitor{APIURL: api.URL, Bus: bus}
	ctx := context.Background()

	if err := m.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.Status()) != 2 {
		t.Fatalf("status = %+v (non-camera path should be ignored)", m.Status())
	}
	for _, st := range m.Status() {
		if want := map[string]string{"hi": "", "lo": "G711"}[st.Role]; st.Audio != want {
			t.Fatalf("%s audio = %q, want %q", st.Path, st.Audio, want)
		}
	}
	select {
	case e := <-ch:
		t.Fatalf("first poll should be silent, got %+v", e)
	default:
	}

	online.Store(false)
	if err := m.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for i := 0; i < 2; i++ {
		select {
		case e := <-ch:
			got[e.Type] = e.CameraID
		case <-time.After(time.Second):
			t.Fatal("missing event")
		}
	}
	if got[events.CameraOffline] != 1 || got[events.RecordingStop] != 1 {
		t.Errorf("events = %v", got)
	}

	online.Store(true)
	m.Poll(ctx)
	e := <-ch
	if e.Type != events.CameraOnline {
		t.Errorf("want camera.online first, got %s", e.Type)
	}
}

func TestBusDropsForSlowSubscriber(t *testing.T) {
	bus := &events.Bus{}
	_, stop := bus.Subscribe(1)
	bus.Publish(events.New("a", 0, nil))
	bus.Publish(events.New("b", 0, nil)) // must not block
	stop()
	stop() // safe twice
	bus.Publish(events.New("c", 0, nil))
}
