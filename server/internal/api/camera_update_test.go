package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

func TestUpdateCamera(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "group": " Head office / Car park "})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"group":"Head office/Car park"`) {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	path := "/api/v1/cameras/1"
	if res, _ := doAs(t, ts, op, "PATCH", path, map[string]string{"name": "Gate"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("operator rename: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PATCH", path, map[string]string{"name": "North gate"})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"North gate"`) || !strings.Contains(string(body), `"group":"Head office/Car park"`) {
		t.Fatalf("rename: %d %s", res.StatusCode, body)
	}
	if res, body = do(t, ts, "PATCH", path, map[string]string{"group": ""}); !strings.Contains(string(body), `"group":""`) {
		t.Fatalf("ungroup: %d %s", res.StatusCode, body)
	}
	for _, bad := range []map[string]string{{"name": ""}, {"group": "a//b"}} {
		if res, _ := do(t, ts, "PATCH", path, bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, res.StatusCode)
		}
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/9", map[string]string{"name": "x"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing: %d", res.StatusCode)
	}
	_, body = do(t, ts, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), "camera.update") {
		t.Errorf("not audited: %s", body)
	}
}

func TestUpdateCameraRecording(t *testing.T) {
	dir := t.TempDir()
	mgr, err := media.NewManager(media.Settings{DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	api := newCameraAPI(t)
	api.Media = mgr
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	res, body := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"recording_off": true, "retention_days": 7})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"recording_off":true`) || !strings.Contains(string(body), `"retention_days":7`) {
		t.Fatalf("update: %d %s", res.StatusCode, body)
	}
	cfg, _ := os.ReadFile(mgr.ConfigPath())
	if !strings.Contains(string(cfg), "record: false") || strings.Contains(string(cfg), "record: true") {
		t.Errorf("recording still on in media config:\n%s", cfg)
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"retention_days": 5000}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("too long: %d", res.StatusCode)
	}
	do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"recording_off": false})
	cfg, _ = os.ReadFile(mgr.ConfigPath())
	if !strings.Contains(string(cfg), "record: true") {
		t.Errorf("recording not back on:\n%s", cfg)
	}

	// A schedule that never includes now (a window on no matching day is
	// not possible, so use one minute that has just passed) stops recording.
	now := time.Now()
	past := now.Add(-2 * time.Minute)
	window := map[string]any{"from": past.Format("15:04"), "to": past.Add(time.Minute).Format("15:04"), "days": []int{}}
	res, body = do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_schedule": window})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"record_schedule":{"days":[]`) {
		t.Fatalf("schedule: %d %s", res.StatusCode, body)
	}
	cfg, _ = os.ReadFile(mgr.ConfigPath())
	if strings.Contains(string(cfg), "record: true") {
		t.Errorf("recording on outside its schedule:\n%s", cfg)
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_schedule": map[string]any{"from": "9am", "to": "5pm"}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad schedule: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_schedule": nil})
	if !strings.Contains(string(body), `"record_schedule":null`) {
		t.Errorf("clear schedule: %s", body)
	}
	cfg, _ = os.ReadFile(mgr.ConfigPath())
	if !strings.Contains(string(cfg), "record: true") {
		t.Errorf("recording not on after clearing the schedule:\n%s", cfg)
	}
}

func TestUpdateCameraRecordStreams(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	res, body := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_streams": "hi"})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"record_streams":"hi"`) {
		t.Fatalf("main only: %d %s", res.StatusCode, body)
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_streams": "lo"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("low only must be refused, the main stream is always recorded: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_streams": ""})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"record_streams":""`) {
		t.Errorf("both: %d %s", res.StatusCode, body)
	}
}
