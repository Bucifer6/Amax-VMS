package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakePTZ moves camera 1 only; every other camera is fixed.
type fakePTZ struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakePTZ) log(cam store.Camera, s string) error {
	if cam.Name != "Gate PTZ" {
		return onvif.ErrNoPTZ
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}

func (f *fakePTZ) Presets(_ context.Context, cam store.Camera) ([]onvif.Preset, error) {
	if err := f.log(cam, "presets"); err != nil {
		return nil, err
	}
	return []onvif.Preset{{Token: "1", Name: "Gate"}}, nil
}

func (f *fakePTZ) Move(_ context.Context, cam store.Camera, p, t, z float64) error {
	return f.log(cam, fmt.Sprintf("move %g %g %g", p, t, z))
}

func (f *fakePTZ) Stop(_ context.Context, cam store.Camera) error { return f.log(cam, "stop") }

func (f *fakePTZ) GotoPreset(_ context.Context, cam store.Camera, tok string) error {
	return f.log(cam, "goto "+tok)
}

func (f *fakePTZ) Point(_ context.Context, cam store.Camera, a onvif.Aim) (string, error) {
	return onvif.PointFOV, f.log(cam, fmt.Sprintf("point %g %g %g %g %v", a.X, a.Y, a.W, a.H, a.Out))
}

func TestPTZAPI(t *testing.T) {
	api := newCameraAPI(t)
	ptz := &fakePTZ{}
	api.PTZ = ptz
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	for _, name := range []string{"Gate PTZ", "Fixed"} {
		res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0." + fmt.Sprint(len(name)), "username": "u", "password": "right", "name": name})
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("add %s: %d %s", name, res.StatusCode, body)
		}
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	op := loginAs(t, ts, "op", "operator password 1")

	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/cameras/1/ptz/move", map[string]float64{"pan": 1}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer move: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, op, "GET", "/api/v1/cameras/1/ptz", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"supported":true`) || !strings.Contains(string(body), `"Gate"`) {
		t.Fatalf("info: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, op, "GET", "/api/v1/cameras/2/ptz", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"supported":false`) {
		t.Fatalf("fixed info: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/2/ptz/move", map[string]float64{"pan": 1}); res.StatusCode != http.StatusConflict {
		t.Fatalf("fixed move: %d", res.StatusCode)
	}
	for _, bad := range []map[string]float64{{"pan": 2}, {}} {
		if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/move", bad); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad move %v: %d", bad, res.StatusCode)
		}
	}
	for range 2 {
		if res, body := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/move", map[string]float64{"pan": -0.5, "zoom": 1}); res.StatusCode != http.StatusNoContent {
			t.Fatalf("move: %d %s", res.StatusCode, body)
		}
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/stop", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("stop: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/preset", map[string]string{"token": "1"}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("preset: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/point", map[string]any{"x": 0.25, "y": 0.75, "w": 0.1, "h": 0.2, "out": true}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"exact":true`) {
		t.Fatalf("point: %d %s", res.StatusCode, body)
	}
	for _, bad := range []map[string]float64{{"x": 1.5}, {"y": -0.1}, {"w": 2}} {
		if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/1/ptz/point", bad); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad point %v: %d", bad, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/cameras/1/ptz/point", map[string]float64{"x": 0.5}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer point: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/cameras/2/ptz/point", map[string]float64{"x": 0.5}); res.StatusCode != http.StatusConflict {
		t.Fatalf("fixed point: %d", res.StatusCode)
	}
	want := "presets,move -0.5 0 1,move -0.5 0 1,stop,goto 1,point 0.25 0.75 0.1 0.2 true"
	if got := strings.Join(ptz.calls, ","); got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}

	_, body := do(t, ts, "GET", "/api/v1/audit", nil)
	if n := strings.Count(string(body), `"ptz.move"`); n != 1 {
		t.Errorf("ptz.move audited %d times, want once: %s", n, body)
	}
	if !strings.Contains(string(body), `"ptz.preset"`) {
		t.Errorf("preset not audited: %s", body)
	}
}
