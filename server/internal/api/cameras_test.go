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
		testToken: token,
		Store:     st,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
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

// Viewers and operators watch through the server. The camera list must
// not give them what would let them go round it: the camera's username,
// its own address, its certificates, its direct stream addresses, or the
// firmware and serial number. Admins still see everything.
func TestCameraDetailsBelowAdmin(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "https://10.0.0.1/onvif/device_service", Username: "admin", Password: "camera-pass",
		TLSFingerprint: "ab12", Manufacturer: "Axis", Model: "P3245", Firmware: "10.1", Serial: "SN-99",
		Streams: []store.Stream{{ProfileToken: "p1", Name: "Main", RTSPURL: "rtsps://10.0.0.1/main", TLSFingerprint: "cd34", Width: 1920}}}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	secret := []string{`"username"`, `"device_url"`, `"tls_fingerprint"`, `"rtsp_url"`, `"firmware"`, `"serial"`, "10.0.0.1", "camera-pass", "SN-99"}
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": role, "password": role + " password 1", "role": role})
			tok := loginAs(t, ts, role, role+" password 1")
			for _, path := range []string{"/api/v1/cameras", fmt.Sprintf("/api/v1/cameras/%d", c.ID)} {
				res, body := doAs(t, ts, tok, "GET", path, nil)
				if res.StatusCode != http.StatusOK {
					t.Fatalf("%s: %d %s", path, res.StatusCode, body)
				}
				for _, s := range secret {
					if strings.Contains(string(body), s) {
						t.Errorf("%s shows a %s %s: %s", path, role, s, body)
					}
				}
				// What they need to watch and find the camera is still there.
				for _, want := range []string{`"name":"Gate"`, `"model":"P3245"`, `"profile_token":"p1"`, `"width":1920`, `"encryption":`} {
					if !strings.Contains(string(body), want) {
						t.Errorf("%s is missing %s: %s", path, want, body)
					}
				}
			}
		})
	}
	_, body := doAs(t, ts, token, "GET", "/api/v1/cameras", nil)
	for _, want := range []string{`"username":"admin"`, `"device_url":"https://10.0.0.1/onvif/device_service"`, `"rtsp_url":"rtsps://10.0.0.1/main"`, `"serial":"SN-99"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("an admin's list is missing %s: %s", want, body)
		}
	}
}
