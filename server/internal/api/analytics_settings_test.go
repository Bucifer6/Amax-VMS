package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A save that leaves analytics fields out, as an app from before they
// existed does, keeps their stored values; one that sends them changes
// them, and they are checked.
func TestCameraPatchKeepsAbsentAnalyticsFields(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	p := fmt.Sprintf("/api/v1/cameras/%d", c.ID)
	read := func(body []byte) store.Analytics {
		t.Helper()
		var cam store.Camera
		if err := json.Unmarshal(body, &cam); err != nil || cam.Analytics == nil {
			t.Fatalf("camera %s (%v)", body, err)
		}
		return *cam.Analytics
	}
	res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{
		"motion": true, "objects": true, "motion_seconds": 5, "detect_sensitivity": 8, "targets": []string{"person"},
	}})
	if a := read(body); res.StatusCode != http.StatusOK || a.MotionSeconds != 5 || a.DetectSensitivity != 8 {
		t.Fatalf("save: %d %+v", res.StatusCode, a)
	}
	// An older app sends all it knows, and nothing new.
	res, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{
		"motion": true, "sensitivity": 7, "objects": true, "zones": []any{}, "targets": []string{"person"}, "rules": []any{},
	}})
	if a := read(body); res.StatusCode != http.StatusOK || a.Sensitivity != 7 || a.MotionSeconds != 5 || a.DetectSensitivity != 8 {
		t.Errorf("older app's save: %d %+v; want the new fields kept", res.StatusCode, a)
	}
	// Fields sent are changed, whatever their case; 0 is the default.
	res, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"motion": true, "Motion_Seconds": 0, "detect_sensitivity": 2}})
	if a := read(body); res.StatusCode != http.StatusOK || a.MotionSeconds != 0 || a.DetectSensitivity != 2 || a.Sensitivity != 7 || !a.Objects {
		t.Errorf("change: %d %+v", res.StatusCode, a)
	}
	got, _ := s.Store.Camera(context.Background(), c.ID)
	if got.Analytics.MotionSeconds != 0 || got.Analytics.DetectSensitivity != 2 {
		t.Errorf("stored %+v", got.Analytics)
	}
	for _, bad := range []map[string]any{{"motion_seconds": 11}, {"motion_seconds": -1}, {"detect_sensitivity": 11}, {"detect_sensitivity": -2}} {
		if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": bad}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, res.StatusCode, body)
		}
	}
	if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": 5}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("not an object: %d %s", res.StatusCode, body)
	}
	// Off is still off, and on again starts from the defaults.
	doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": nil})
	_, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"motion": true}})
	if a := read(body); a.MotionSeconds != 0 || a.DetectSensitivity != 0 || a.Sensitivity != 5 || a.Objects {
		t.Errorf("on again: %+v", a)
	}
}

// The media info says how often the analytics look, which tells the app
// the server knows motion_seconds and detect_sensitivity.
func TestMediaGivesTheAnalyticsInterval(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	for _, c := range []struct {
		set  time.Duration
		want int64
	}{{0, 1000}, {500 * time.Millisecond, 500}} {
		s.AnalyticsInterval = c.set
		res, body := do(t, ts, "GET", "/api/v1/media", nil)
		var info struct {
			Interval *int64 `json:"analytics_interval_ms"`
		}
		json.Unmarshal(body, &info)
		if res.StatusCode != http.StatusOK || info.Interval == nil || *info.Interval != c.want {
			t.Errorf("interval %v: %d %s", c.set, res.StatusCode, body)
		}
	}
}
