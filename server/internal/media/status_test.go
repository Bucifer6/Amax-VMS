package media

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

// When MediaMTX stops answering, the status stopped there: every camera
// stayed online and recording, and nothing said otherwise. Now, after
// DownAfter failed polls, every stream is off and one media.down says so,
// without a camera.offline per camera; when it is back, media.up comes,
// and once cameras have had time to reconnect only those still off are
// announced.
func TestMonitorNoticesMediaMTXStopping(t *testing.T) {
	defer func(d time.Duration) { mediaSettle = d }(mediaSettle)
	mediaSettle = 0
	var down, cam2 atomic.Bool
	cam2.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/v3/paths/list" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `{"items":[
			{"name":"cam1_hi","online":true,"recording":true,"readerCount":1},
			{"name":"cam2_hi","online":%t,"recording":%t}]}`, cam2.Load(), cam2.Load())
	}))
	defer api.Close()
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	m := &Monitor{APIURL: api.URL, Bus: bus}
	ctx := context.Background()
	next := func() []events.Event {
		var got []events.Event
		for {
			select {
			case e := <-ch:
				got = append(got, e)
			default:
				return got
			}
		}
	}

	if st := m.State(); st.Running {
		t.Fatalf("running before any poll: %+v", st)
	}
	if err := m.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if st := m.State(); !st.Running || st.CheckedAt.IsZero() || !st.DownSince.IsZero() {
		t.Fatalf("after a poll: %+v", st)
	}
	checked := m.State().CheckedAt

	down.Store(true)
	for i := 1; i < DownAfter; i++ {
		if m.Poll(ctx) == nil {
			t.Fatal("a failed poll returned no error")
		}
	}
	// Not yet: one or two failures can be a restart.
	if st := m.State(); !st.Running || st.Error == "" || len(next()) != 0 || !onlineCount(m, 2) {
		t.Fatalf("down too soon: %+v", st)
	}
	m.Poll(ctx)
	st := m.State()
	if st.Running || st.DownSince.IsZero() || !st.CheckedAt.Equal(checked) || !strings.Contains(st.Error, "503") {
		t.Fatalf("after %d failures: %+v", DownAfter, st)
	}
	for _, s := range m.Status() {
		if s.Online || s.Recording || s.Viewers != 0 || s.Since != nil {
			t.Fatalf("still on while MediaMTX is down: %+v", s)
		}
	}
	got := next()
	if len(got) != 1 || got[0].Type != events.MediaDown || got[0].Data["error"] == "" {
		t.Fatalf("events when it stopped: %+v", got)
	}
	m.Poll(ctx)
	if got := next(); len(got) != 0 {
		t.Fatalf("media.down again: %+v", got)
	}

	// Back, but camera 2 doesn't reconnect: media.up, then camera 2 alone.
	down.Store(false)
	cam2.Store(false)
	if err := m.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	got = next()
	types := map[string]int64{}
	for _, e := range got {
		types[e.Type] = e.CameraID
	}
	if len(got) != 3 || types[events.MediaUp] != 0 || types[events.CameraOffline] != 2 || types[events.RecordingStop] != 2 {
		t.Fatalf("events when it came back: %+v", got)
	}
	if !m.State().Running || !onlineCount(m, 1) {
		t.Fatalf("after coming back: %+v %+v", m.State(), m.Status())
	}
}

// Cameras reconnecting in the moments after MediaMTX comes back raise no
// events.
func TestMonitorWaitsForCamerasAfterMediaMTXIsBack(t *testing.T) {
	defer func(d time.Duration) { mediaSettle = d }(mediaSettle)
	mediaSettle = time.Hour
	var down, online atomic.Bool
	online.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"items":[{"name":"cam1_hi","online":%t,"recording":%t}]}`, online.Load(), online.Load())
	}))
	defer api.Close()
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	m := &Monitor{APIURL: api.URL, Bus: bus}
	ctx := context.Background()
	m.Poll(ctx)
	down.Store(true)
	for range DownAfter {
		m.Poll(ctx)
	}
	if e := <-ch; e.Type != events.MediaDown {
		t.Fatalf("got %s", e.Type)
	}
	down.Store(false)
	online.Store(false) // still connecting
	m.Poll(ctx)
	online.Store(true)
	m.Poll(ctx)
	if e := <-ch; e.Type != events.MediaUp {
		t.Fatalf("got %s", e.Type)
	}
	select {
	case e := <-ch:
		t.Fatalf("a camera event while cameras reconnect: %+v", e)
	default:
	}
	if !onlineCount(m, 1) {
		t.Fatalf("status %+v", m.Status())
	}
}

// A MediaMTX that never answers is down too.
func TestMonitorMediaMTXNeverAnswers(t *testing.T) {
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(4)
	defer stop()
	m := &Monitor{APIURL: "http://127.0.0.1:1", Bus: bus}
	for range DownAfter {
		m.Poll(context.Background())
	}
	if st := m.State(); st.Running || st.DownSince.IsZero() || st.Error == "" || !st.CheckedAt.IsZero() {
		t.Fatalf("state %+v", st)
	}
	if e := <-ch; e.Type != events.MediaDown {
		t.Fatalf("got %s", e.Type)
	}
}

func onlineCount(m *Monitor, want int) bool {
	n := 0
	for _, s := range m.Status() {
		if s.Online {
			n++
		}
	}
	return n == want
}
