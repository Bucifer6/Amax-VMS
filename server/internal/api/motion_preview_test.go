package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// movingJPEG is a grey picture with a dark box at x, or none at x < 0.
func movingJPEG(x int) []byte {
	img := image.NewGray(image.Rect(0, 0, 320, 180))
	for i := range img.Pix {
		img.Pix[i] = 160
	}
	if x >= 0 {
		for y := 40; y < 120; y++ {
			for xx := x; xx < x+40 && xx < 320; xx++ {
				img.SetGray(xx, y, color.Gray{Y: 20})
			}
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 90})
	return b.Bytes()
}

func TestMotionPreviewRoute(t *testing.T) {
	s := newCameraAPI(t)
	s.AnalyticsInterval = 5 * time.Millisecond
	var mu sync.Mutex
	moving, n := false, 0
	s.Snapshot = func(context.Context, store.Camera) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		if !moving {
			return movingJPEG(-1), nil
		}
		return movingJPEG(40 + (n%4)*50), nil
	}
	t.Cleanup(s.previews.Close)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service", Analytics: &store.Analytics{Motion: true, Sensitivity: 5, Threshold: 9}}
	if err := s.Store.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/motion/preview", c.ID)

	// Admins only.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add viewer: %d %s", res.StatusCode, body)
	}
	viewer := loginAs(t, ts, "guard", "viewer password 1")
	for _, m := range []string{"POST", "GET", "DELETE"} {
		if res, _ := doAs(t, ts, viewer, m, path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("viewer %s: %d", m, res.StatusCode)
		}
	}

	if res, body := doAs(t, ts, token, "GET", path, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("none yet: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/cameras/999/motion/preview", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, token, "POST", path, map[string]any{"threshold": 11}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad threshold: %d %s", res.StatusCode, body)
	}

	read := func() analytics.PreviewStatus {
		t.Helper()
		res, body := doAs(t, ts, token, "GET", path, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("read: %d %s", res.StatusCode, body)
		}
		var st analytics.PreviewStatus
		if err := json.Unmarshal(body, &st); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{`"level"`, `"need"`, `"active"`, `"box"`} {
			if !strings.Contains(string(body), k) {
				t.Errorf("no %s in %s", k, body)
			}
		}
		return st
	}
	wait := func(what string, ok func(analytics.PreviewStatus) bool) analytics.PreviewStatus {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			st := read()
			if ok(st) {
				return st
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: %+v", what, st)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// An empty body tries the saved settings: threshold 9 needs 1.35%,
	// from the first picture (0 before it).
	res, body := doAs(t, ts, token, "POST", path, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"running":true`) || !strings.Contains(string(body), `"need":0,`) {
		t.Fatalf("start: %d %s", res.StatusCode, body)
	}
	wait("saved settings", func(st analytics.PreviewStatus) bool { return st.Pictures >= 1 && math.Abs(st.Need-0.0135) < 1e-9 })
	// Draft settings are laid over the saved ones, and replace the
	// preview: threshold 2 needs 0.3%, with the saved sensitivity.
	if res, body := doAs(t, ts, token, "POST", path, map[string]any{"threshold": 2}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"pictures":0`) {
		t.Fatalf("draft: %d %s", res.StatusCode, body)
	}
	st := wait("still pictures", func(st analytics.PreviewStatus) bool { return st.Pictures >= 2 })
	if st.Active || st.Level != 0 || !st.Running || math.Abs(st.Need-0.003) > 1e-9 {
		t.Errorf("still: %+v", st)
	}
	mu.Lock()
	moving = true
	mu.Unlock()
	st = wait("motion", func(st analytics.PreviewStatus) bool { return st.Active })
	if st.Level < st.Need || st.Box[2] <= st.Box[0] {
		t.Errorf("moving: %+v", st)
	}
	// The saved settings are not changed by a preview.
	if got, _ := s.Store.Camera(ctx, c.ID); got.Analytics.Threshold != 9 {
		t.Errorf("saved threshold now %d", got.Analytics.Threshold)
	}

	if res, _ := doAs(t, ts, token, "DELETE", path, nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("stop: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "GET", path, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("after stop: %d", res.StatusCode)
	}
}

func TestLiveFramesCarryMotion(t *testing.T) {
	s := newCameraAPI(t)
	s.Live = &analytics.Live{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	s.Live.PutMotion(1, &analytics.LiveMotion{Level: 0.004, Need: 0.009})
	s.Live.Put(2, []analytics.LiveBox{{Kind: "person"}})
	s.Live.PutMotion(2, &analytics.LiveMotion{Level: 0.02, Need: 0.009, Active: true})
	var out struct {
		Cameras map[string]analytics.LiveFrame `json:"cameras"`
	}
	// As before, only cameras with outlines; theirs carry motion.
	_, body := doAs(t, ts, token, "GET", "/api/v1/analytics/live", nil)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Cameras) != 1 || out.Cameras["2"].Motion == nil || !out.Cameras["2"].Motion.Active {
		t.Errorf("live: %s", body)
	}
	// With motion=1, cameras with motion alone too.
	_, body = doAs(t, ts, token, "GET", "/api/v1/analytics/live?motion=1", nil)
	out.Cameras = nil
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Cameras) != 2 || out.Cameras["1"].Motion == nil || out.Cameras["1"].Motion.Level != 0.004 || !strings.Contains(string(body), `"boxes":[]`) {
		t.Errorf("live with motion: %s", body)
	}
}
