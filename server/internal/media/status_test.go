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
	defer func(d time.Duration) { OfflineHold = d }(OfflineHold)
	OfflineHold = 0
	var online atomic.Bool
	online.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/paths/list" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `{"itemCount":3,"items":[
			{"name":"cam1_hi","available":%t,"recording":%t,"readerCount":2},
			{"name":"cam1_lo","available":true,"recording":true,"tracks":["H264","G711"]},
			{"name":"other","available":true}]}`, online.Load(), online.Load())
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

// Every MediaMTX reload or short network blip announced each camera
// offline and recording stopped, then back again seconds later, so
// "camera offline" rules fired for every camera at once. Now going off
// is announced only once it has lasted OfflineHold.
func TestMonitorHoldsOfflineBriefly(t *testing.T) {
	defer func(d time.Duration) { OfflineHold = d }(OfflineHold)
	OfflineHold = 200 * time.Millisecond
	var online atomic.Bool
	online.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/paths/list" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `{"items":[{"name":"cam1_hi","available":%t,"recording":%t}]}`, online.Load(), online.Load())
	}))
	defer api.Close()
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	m := &Monitor{APIURL: api.URL, Bus: bus}
	ctx := context.Background()
	quiet := func(when string) {
		t.Helper()
		select {
		case e := <-ch:
			t.Fatalf("%s: %+v", when, e)
		default:
		}
	}
	m.Poll(ctx)

	// A blip shorter than the hold raises nothing, going or coming back.
	online.Store(false)
	m.Poll(ctx)
	quiet("as soon as it went")
	if onlineCount(m, 1) {
		t.Error("the status should show it offline at once")
	}
	online.Store(true)
	m.Poll(ctx)
	quiet("back within the hold")

	// Off for longer: announced once, with when it went.
	online.Store(false)
	m.Poll(ctx)
	time.Sleep(OfflineHold)
	m.Poll(ctx)
	got := map[string]events.Event{}
	for range 2 {
		select {
		case e := <-ch:
			got[e.Type] = e
		case <-time.After(time.Second):
			t.Fatalf("missing event, got %v", got)
		}
	}
	if e, ok := got[events.CameraOffline]; !ok || e.Data["since"] == nil || got[events.RecordingStop].CameraID != 1 {
		t.Fatalf("events = %+v", got)
	}
	m.Poll(ctx)
	quiet("announced twice")
	online.Store(true)
	m.Poll(ctx)
	if e := <-ch; e.Type != events.CameraOnline && e.Type != events.RecordingStart {
		t.Errorf("back: %s", e.Type)
	}
}

// The monitor read only the first 1000 paths and sessions, so a large
// site's cameras past them had no state and no events, and viewers were
// undercounted. Now every page is read.
func TestMonitorReadsEveryPage(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch r.URL.Path {
		case "/v3/paths/list":
			fmt.Fprintf(w, `{"pageCount":3,"items":[{"name":"cam%s_hi","available":true,"recording":true}]}`, map[string]string{"0": "1", "1": "2", "2": "3"}[page])
		case "/v3/webrtcsessions/list":
			fmt.Fprintf(w, `{"pageCount":2,"items":[{"state":"read","user":"guard"}]}`)
		default:
			fmt.Fprint(w, `{"pageCount":0,"items":[]}`)
		}
	}))
	defer api.Close()
	m := &Monitor{APIURL: api.URL}
	if err := m.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !onlineCount(m, 3) {
		t.Errorf("status = %+v, want all three pages", m.Status())
	}
	if got := m.Load().PerUser["guard"]; got != 2 {
		t.Errorf("guard watches %d streams, want 2", got)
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
			{"name":"cam1_hi","available":true,"recording":true,"readerCount":1},
			{"name":"cam2_hi","available":%t,"recording":%t}]}`, cam2.Load(), cam2.Load())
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
		fmt.Fprintf(w, `{"items":[{"name":"cam1_hi","available":%t,"recording":%t}]}`, online.Load(), online.Load())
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

// MediaMTX 1.13 and later keep "online" true for a configured static
// source that can't connect (a camera that stopped sending video), so
// only "available" (or "ready" on older versions) says whether video
// is coming in. The JSON below is what v1.22.1 answers for such a path.
func TestMonitorReadsAvailableNotOnline(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if up.Load() {
			fmt.Fprint(w, `{"itemCount":1,"pageCount":1,"items":[{"name":"cam1_hi",
				"source":{"type":"rtspSource","id":""},"available":true,"onlineTime":"2026-12-16T18:00:00Z",
				"available":true,"availableTime":"2026-12-16T18:00:01Z",
				"ready":true,"readyTime":"2026-12-16T18:00:01Z","recording":true}]}`)
			return
		}
		fmt.Fprint(w, `{"itemCount":1,"pageCount":1,"items":[{"name":"cam1_hi",
			"source":{"type":"rtspSource","id":""},"available":true,"onlineTime":"0001-01-01T00:00:00Z",
			"available":false,"availableTime":null,"ready":false,"readyTime":null,"recording":true}]}`)
	}))
	defer api.Close()
	m := &Monitor{APIURL: api.URL, Bus: &events.Bus{}}
	if err := m.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := m.Status()[0]
	if !st.Online || st.Since == nil || !st.Since.Equal(time.Date(2026, 12, 16, 18, 0, 1, 0, time.UTC)) {
		t.Fatalf("available path: %+v", st)
	}
	up.Store(false)
	if err := m.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := m.Status()[0]; st.Online || st.Since != nil {
		t.Fatalf("a path that is online but not available must read offline, got %+v", st)
	}
}
