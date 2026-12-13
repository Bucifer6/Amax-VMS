package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeRecorder struct {
	mu    sync.Mutex
	until map[int64]time.Time
}

func (f *fakeRecorder) RecordFor(id int64, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.until == nil {
		f.until = map[int64]time.Time{}
	}
	f.until[id] = time.Now().Add(d)
	return nil
}

func (f *fakeRecorder) StopRecordingFor(id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.until, id)
	return nil
}

func (f *fakeRecorder) RecordingUntil() map[int64]time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int64]time.Time{}
	for k, v := range f.until {
		out[k] = v
	}
	return out
}

func TestManualRecording(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/record", c.ID)
	if res, _ := doAs(t, ts, token, "POST", path, map[string]any{"minutes": 5}); res.StatusCode != http.StatusConflict {
		t.Errorf("no recorder: %d", res.StatusCode)
	}
	fr := &fakeRecorder{}
	s.Recorder = fr
	for _, b := range []map[string]any{{"minutes": 0}, {"minutes": MaxManualMinutes + 1}, {}} {
		if res, _ := doAs(t, ts, token, "POST", path, b); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad %v: %d", b, res.StatusCode)
		}
	}
	res, body := doAs(t, ts, token, "POST", path, map[string]any{"minutes": 10})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"until":"`) {
		t.Fatalf("start: %d %s", res.StatusCode, body)
	}
	if got := fr.RecordingUntil()[c.ID]; time.Until(got) < 9*time.Minute {
		t.Errorf("until = %v", got)
	}
	res, body = doAs(t, ts, token, "GET", "/api/v1/recording/manual", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"%d":`, c.ID)) {
		t.Errorf("list: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", path, map[string]any{"stop": true}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"until":null`) {
		t.Errorf("stop: %d %s", res.StatusCode, body)
	}
	if len(fr.RecordingUntil()) != 0 {
		t.Error("still recording after stop")
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/cameras/999/record", map[string]any{"minutes": 1}); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}
}

// An operator starting or stopping a recording by hand is seen at once
// by everyone watching that camera, not only by admins, and not by users
// who can't see the camera.
func TestManualRecordingReachesViewers(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	s.Recorder = &fakeRecorder{}
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	gate := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A"}
	yard := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site B"}
	s.Store.AddCamera(ctx, &gate)
	s.Store.AddCamera(ctx, &yard)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "a", "password": "operator password 1", "role": "operator"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "b", "password": "operator password 2", "role": "operator"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site B"}}})
	a := loginAs(t, ts, "a", "operator password 1")
	b := openStream(t, ts, loginAs(t, ts, "b", "operator password 2"))
	guard := openStream(t, ts, loginAs(t, ts, "guard", "viewer password 1"))

	path := fmt.Sprintf("/api/v1/cameras/%d/record", gate.ID)
	if res, body := doAs(t, ts, a, "POST", path, map[string]any{"minutes": 30}); res.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, a, "POST", path, map[string]any{"stop": true}); res.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", res.StatusCode, body)
	}
	s.publish(events.CameraOnline, yard.ID, nil)
	if got := readEvents(t, b, 2); strings.Join(got, ",") != "recording.manual,recording.manual" {
		t.Errorf("operator b's stream = %v, want the start and the stop", got)
	}
	if got := readEvents(t, guard, 1); strings.Join(got, ",") != "camera.online" {
		t.Errorf("a guard who can't see the camera got %v", got)
	}
}

func TestRaiseAlarm(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/alarm", c.ID)
	res, body := doAs(t, ts, token, "POST", path, map[string]any{"note": "  man at the fence "})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"kind":"manual"`) || !strings.Contains(string(body), "Raised by system: man at the fence") {
		t.Fatalf("raise: %d %s", res.StatusCode, body)
	}
	// A second one with the same note is a new alarm, not the first again.
	if res, _ := doAs(t, ts, token, "POST", path, map[string]any{"note": "man at the fence"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("raise again: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "POST", path, nil); res.StatusCode != http.StatusCreated {
		t.Errorf("no body: %d", res.StatusCode)
	}
	list, err := s.Store.Alarms(context.Background(), store.AlarmFilter{Unacked: true, Limit: 10, Before: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("alarms = %d, want 3", len(list))
	}
	for _, a := range list {
		if a.Ended == nil || a.Acked != nil {
			t.Errorf("alarm %+v: want ended and waiting for acknowledgement", a)
		}
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/cameras/999/alarm", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}
}
