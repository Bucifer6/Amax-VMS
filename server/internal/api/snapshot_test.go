package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestSnapshotAndAnalyticsSettings(t *testing.T) {
	s := newCameraAPI(t)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}
	fail := error(nil)
	s.Snapshot = func(_ context.Context, cam store.Camera) ([]byte, error) {
		if fail != nil {
			return nil, fail
		}
		return jpeg, nil
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service", Group: "Site A"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/snapshot", c.ID)
	res, body := doAs(t, ts, token, "GET", path, nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" || string(body) != string(jpeg) {
		t.Errorf("snapshot: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	fail = onvif.ErrUnauthorized
	if res, body := doAs(t, ts, token, "GET", path, nil); res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "password") {
		t.Errorf("unauthorised: %d %s", res.StatusCode, body)
	}
	fail = errors.New("timeout")
	if res, _ := doAs(t, ts, token, "GET", "/api/v1/cameras/999/snapshot", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}

	// Analytics settings: validated, saved, and null turns them off.
	p := fmt.Sprintf("/api/v1/cameras/%d", c.ID)
	if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"motion": true, "sensitivity": 11}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad sensitivity: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"motion": true, "zones": []any{map[string]any{"points": [][2]float64{{0, 0}, {1, 0}}}}}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("two-corner zone: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"motion": true, "zones": []any{map[string]any{"points": [][2]float64{{0, 0}, {1, 0}, {1, 1}}}}}})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"sensitivity":5`) || !strings.Contains(string(body), `"name":"Zone 1"`) {
		t.Errorf("save analytics: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"name": "Gate 2"}); !strings.Contains(string(body), `"motion":true`) {
		t.Errorf("rename lost analytics: %d %s", res.StatusCode, body)
	}
	if _, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": nil}); !strings.Contains(string(body), `"analytics":null`) {
		t.Errorf("turn off: %s", body)
	}
}

// TestSnapshotCoversPrivacyZones checks that a still from a camera with
// privacy zones has them covered, as live view does, for stills shown in
// the app and for training pictures.
func TestSnapshotCoversPrivacyZones(t *testing.T) {
	s := newCameraAPI(t)
	s.Snapshot = func(context.Context, store.Camera) ([]byte, error) { return testJPEG(640, 360), nil }
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SetPrivacy(ctx, c.ID, &store.Privacy{Zones: []store.Zone{{Name: "Window", Points: [][2]float64{{0.5, 0}, {1, 0}, {1, 1}, {0.5, 1}}}}}); err != nil {
		t.Fatal(err)
	}
	check := func(what string, b []byte) {
		t.Helper()
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		left, _, _, _ := img.At(100, 180).RGBA()
		right, _, _, _ := img.At(500, 180).RGBA()
		if left>>8 < 150 || right>>8 > 30 {
			t.Errorf("%s: outside the zone %d, inside %d; want the zone covered", what, left>>8, right>>8)
		}
	}
	res, body := doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/cameras/%d/snapshot", c.ID), nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("snapshot: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	check("snapshot", body)

	res, body = doAs(t, ts, token, "POST", "/api/v1/ai/training", map[string]any{"camera_id": c.ID})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("training picture: %d %s", res.StatusCode, body)
	}
	pics, err := s.Store.TrainingPictures(ctx, true)
	if err != nil || len(pics) != 1 {
		t.Fatalf("training pictures %d (%v)", len(pics), err)
	}
	check("training picture", pics[0].Picture)
}
