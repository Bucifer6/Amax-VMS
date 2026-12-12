package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/timesync"
)

type fakeClocks struct {
	st     *store.Store
	all    int
	kicked int
}

func (f *fakeClocks) SyncAll(context.Context) { f.all++ }
func (f *fakeClocks) SyncCamera(ctx context.Context, cam store.Camera) store.CameraClock {
	k, _ := f.st.CameraClock(ctx, cam.ID)
	off := int64(1200)
	k.OffsetMs, k.Method = &off, store.ClockDirect
	if !k.Sync {
		k.Method = ""
	}
	f.st.SaveCameraClock(ctx, k)
	k, _ = f.st.CameraClock(ctx, cam.ID)
	return k
}
func (f *fakeClocks) NTPStatus(context.Context) timesync.NTPStatus {
	return timesync.NTPStatus{Serving: true, By: "amaxvms", Port: 123}
}
func (f *fakeClocks) ServerZone() (string, string) { return "Europe/London", "GMT0BST,M3.5.0/1,M10.5.0" }
func (f *fakeClocks) Kick()                        { f.kicked++ }

func TestClocks(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	// Without a clock keeper the page is off.
	if res, _ := do(t, ts, "GET", "/api/v1/clocks", nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("no keeper: %d", res.StatusCode)
	}
	fc := &fakeClocks{st: s.Store}
	s.Clocks = fc
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var cam store.Camera
	json.Unmarshal(body, &cam)

	res, body = do(t, ts, "GET", "/api/v1/clocks", nil)
	if res.StatusCode != 200 || !strings.Contains(string(body), `"mode":"auto"`) || !strings.Contains(string(body), `"name":"Gate"`) ||
		!strings.Contains(string(body), `"sync":true`) || !strings.Contains(string(body), `"by":"amaxvms"`) {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}
	if res, _ = do(t, ts, "PUT", "/api/v1/clocks", map[string]any{"mode": "sometimes"}); res.StatusCode != 400 {
		t.Fatalf("bad mode: %d", res.StatusCode)
	}
	if res, _ = do(t, ts, "PUT", "/api/v1/clocks", map[string]any{"mode": "direct", "interval_minutes": 1}); res.StatusCode != 400 {
		t.Fatalf("bad interval: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PUT", "/api/v1/clocks", map[string]any{"mode": "direct", "interval_minutes": 30, "max_drift_seconds": 3, "set_time_zone": false})
	if res.StatusCode != 200 || fc.kicked != 1 || !strings.Contains(string(body), `"interval_minutes":30`) {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	if set, _ := s.Store.TimeSync(context.Background()); set.Mode != "direct" || set.SetTimeZone {
		t.Fatalf("saved %+v", set)
	}
	if res, _ = do(t, ts, "POST", "/api/v1/clocks/sync", nil); res.StatusCode != 200 || fc.all != 1 {
		t.Fatalf("sync all: %d", res.StatusCode)
	}
	id := "/api/v1/cameras/" + itoa(cam.ID) + "/clock"
	if res, _ = do(t, ts, "PUT", id, map[string]any{}); res.StatusCode != 400 {
		t.Fatalf("no sync field: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PUT", id, map[string]any{"sync": false})
	if res.StatusCode != 200 || !strings.Contains(string(body), `"sync":false`) || !strings.Contains(string(body), `"offset_ms":1200`) {
		t.Fatalf("opt out: %d %s", res.StatusCode, body)
	}
	if res, body = do(t, ts, "POST", id+"/sync", nil); res.StatusCode != 200 || !strings.Contains(string(body), `"sync":false`) {
		t.Fatalf("sync one: %d %s", res.StatusCode, body)
	}
	if res, _ = do(t, ts, "PUT", "/api/v1/cameras/999/clock", map[string]any{"sync": true}); res.StatusCode != 404 {
		t.Fatalf("missing camera: %d", res.StatusCode)
	}
}
