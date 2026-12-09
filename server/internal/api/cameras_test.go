package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

const token = "secret-token-secret-token-secret-token"

func newCameraServer(t *testing.T) *httptest.Server {
	ts := httptest.NewTLSServer(newCameraAPI(t).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func newCameraAPI(t *testing.T) *Server {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{
		AdminToken: token,
		Store:      st,
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Probe: func(_ context.Context, deviceURL, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
			if pass != "right" {
				return onvif.DeviceInfo{}, nil, onvif.ErrUnauthorized
			}
			return onvif.DeviceInfo{Manufacturer: "Avigilon", Model: "3.0C-H3A-BO1-IR", SerialNumber: "X1"},
				[]onvif.Profile{{Token: "p1", Name: "Primary", Encoding: "H264", Width: 2048, Height: 1536, FrameRate: 20, StreamURI: "rtsp://10.0.0.5/defaultPrimary"}}, nil
		},
	}
	return s
}

func do(t *testing.T, ts *httptest.Server, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func TestCameraLifecycle(t *testing.T) {
	ts := newCameraServer(t)

	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "wrong"})
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("wrong password: status %d %s", res.StatusCode, body)
	}

	res, body = do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: status %d %s", res.StatusCode, body)
	}
	if strings.Contains(string(body), "right") {
		t.Error("response leaks the camera password")
	}
	var cam store.Camera
	json.Unmarshal(body, &cam)
	if cam.Name != "Avigilon 3.0C-H3A-BO1-IR" || cam.DeviceURL != "http://10.0.0.5/onvif/device_service" || len(cam.Streams) != 1 {
		t.Errorf("camera = %+v", cam)
	}

	res, _ = do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	if res.StatusCode != http.StatusConflict {
		t.Errorf("duplicate: status %d", res.StatusCode)
	}

	res, body = do(t, ts, "GET", "/api/v1/cameras", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "defaultPrimary") {
		t.Errorf("list: %d %s", res.StatusCode, body)
	}

	path := fmt.Sprintf("/api/v1/cameras/%d", cam.ID)
	if res, _ = do(t, ts, "GET", path, nil); res.StatusCode != http.StatusOK {
		t.Errorf("get: %d", res.StatusCode)
	}
	if res, _ = do(t, ts, "DELETE", path, nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res, _ = do(t, ts, "GET", path, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("get after delete: %d", res.StatusCode)
	}
	if res, _ = do(t, ts, "GET", "/api/v1/cameras/abc", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	if res, body = do(t, ts, "GET", "/api/v1/cameras", nil); !strings.Contains(string(body), `"cameras":[]`) {
		t.Errorf("empty list: %s", body)
	}
}

func init() { storeFastHash() }
