package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestCameraActivity(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()

	// A camera with the server's motion detection, recording around
	// detections only; one that sends its own motion; one with none.
	cams := map[string]*store.Camera{
		"server": {Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A", RecordMode: store.RecordDetections,
			Analytics: &store.Analytics{Motion: true, Zones: []store.Zone{}}},
		"camera": {Name: "Car park", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site A"},
		"none":   {Name: "Yard", DeviceURL: "http://10.0.0.3/onvif/device_service", Group: "Site B"},
	}
	for _, c := range cams {
		if err := s.Store.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	gate, park, yard := cams["server"].ID, cams["camera"].ID, cams["none"].ID

	now := time.Now().UTC().Truncate(time.Second)
	from := now.Add(-2 * time.Hour)
	start := func(cam int64, kind, source string, at time.Time) store.Alarm {
		a, _, err := s.Store.StartAlarm(ctx, cam, kind, source, at)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	end := func(cam int64, kind, source string, at time.Time) {
		if _, _, err := s.Store.EndAlarm(ctx, cam, kind, source, at); err != nil {
			t.Fatal(err)
		}
	}
	start(gate, "motion", "server", now.Add(-90*time.Minute))
	end(gate, "motion", "server", now.Add(-89*time.Minute))
	start(gate, "person", "server", now.Add(-60*time.Minute))
	end(gate, "person", "server", now.Add(-59*time.Minute))
	// The camera keeps only detections' video since it was added, just
	// now: plain motion since then is not kept.
	start(gate, "motion", "server", now.Add(-20*time.Second))
	end(gate, "motion", "server", now.Add(2*time.Second))
	tamper := start(gate, "tamper", "", now.Add(-30*time.Minute))
	start(park, "motion", "VideoSource_1", now.Add(-10*time.Minute))

	// A guard limited to Site A.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	window := func(cam int64, a, b time.Time) string {
		return fmt.Sprintf("/api/v1/cameras/%d/activity?from=%s&to=%s", cam, url.QueryEscape(a.Format(time.RFC3339Nano)), url.QueryEscape(b.Format(time.RFC3339Nano)))
	}

	res, body := doAs(t, ts, guard, "GET", window(gate, from, now.Add(time.Hour)), nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("activity: %d %s", res.StatusCode, body)
	}
	var got struct {
		Activity []struct {
			Kind       string
			Start, End time.Time
			Kept, Open bool
		}
		Alarms []struct {
			ID       int64
			Kind     string
			Start    time.Time
			End      *time.Time
			Priority int
		}
		RecordMode       string     `json:"record_mode"`
		PreEventSeconds  int        `json:"pre_event_seconds"`
		PostEventSeconds int        `json:"post_event_seconds"`
		MotionSource     string     `json:"motion_source"`
		HistoryFrom      *time.Time `json:"history_from"`
		HistoryDays      int        `json:"history_days"`
		Truncated        bool
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Activity) != 3 || got.Activity[0].Kind != "motion" || !got.Activity[0].Kept || got.Activity[1].Kind != "person" || !got.Activity[1].Kept ||
		!got.Activity[1].End.Equal(now.Add(-59*time.Minute)) || got.Activity[2].Kind != "motion" || got.Activity[2].Kept {
		t.Errorf("activity: %s", body)
	}
	if len(got.Alarms) != 1 || got.Alarms[0].ID != tamper.ID || got.Alarms[0].End != nil || got.Alarms[0].Priority != tamper.Priority {
		t.Errorf("alarms: %s", body)
	}
	if got.RecordMode != "detections" || got.PreEventSeconds != store.DefaultPreEventSeconds || got.PostEventSeconds != store.DefaultPostEventSeconds ||
		got.MotionSource != "server" || got.Truncated {
		t.Errorf("camera: %s", body)
	}
	// History follows the video, kept until the disk needs the space:
	// a year.
	if got.HistoryDays != store.DefaultHistoryDays || got.HistoryFrom == nil || got.HistoryFrom.After(now.AddDate(0, 0, -store.DefaultHistoryDays+1)) {
		t.Errorf("history: %s", body)
	}

	// The camera's own motion, still going, ends now.
	_, body = doAs(t, ts, guard, "GET", window(park, from, now.Add(time.Hour)), nil)
	got.Activity, got.Alarms = nil, nil
	json.Unmarshal(body, &got)
	if got.MotionSource != "camera" || len(got.Activity) != 1 || !got.Activity[0].Open || got.RecordMode != "" {
		t.Errorf("camera motion: %s", body)
	}
	// Seen before the window, the camera still reports motion.
	_, body = doAs(t, ts, guard, "GET", window(park, from, from.Add(time.Hour)), nil)
	json.Unmarshal(body, &got)
	if got.MotionSource != "camera" {
		t.Errorf("camera motion earlier: %s", body)
	}

	// The admin sees a camera with no motion; the guard is told it isn't there.
	if err := s.Store.SetHistorySettings(ctx, store.HistorySettings{RetentionDays: 30}); err != nil {
		t.Fatal(err)
	}
	res, body = do(t, ts, "GET", fmt.Sprintf("/api/v1/cameras/%d/activity", yard), nil)
	json.Unmarshal(body, &got)
	if res.StatusCode != http.StatusOK || got.MotionSource != "none" || got.HistoryDays != 30 {
		t.Errorf("no motion: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/cameras/%d/activity", yard), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("guard, other site: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/cameras/99/activity", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}

	for name, path := range map[string]string{
		"bad time":  fmt.Sprintf("/api/v1/cameras/%d/activity?from=yesterday", gate),
		"backwards": window(gate, now, from),
		"too long":  window(gate, now.Add(-8*24*time.Hour), now),
	} {
		if res, body := doAs(t, ts, guard, "GET", path, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	// Seven days is allowed.
	if res, body := doAs(t, ts, guard, "GET", window(gate, now.Add(-7*24*time.Hour), now), nil); res.StatusCode != http.StatusOK {
		t.Errorf("seven days: %d %s", res.StatusCode, body)
	}
}
