package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
)

func newTestServer() *httptest.Server {
	s := &Server{
		AdminToken: "secret-token-secret-token-secret-token",
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Discover: func(context.Context, time.Duration) ([]onvif.Device, error) {
			return []onvif.Device{{EndpointID: "urn:uuid:1", Name: "Test cam", XAddrs: []string{"http://10.0.0.2/onvif/device_service"}}}, nil
		},
	}
	return httptest.NewTLSServer(s.Handler())
}

func TestHealthNeedsNoAuth(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()
	res, err := ts.Client().Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	if res.Header.Get("Strict-Transport-Security") == "" {
		t.Error("missing HSTS header")
	}
}

func TestDiscoverRequiresToken(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()
	for _, auth := range []string{"", "Bearer wrong", "secret-token-secret-token-secret-token"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/cameras/discover", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("auth %q: status = %d, want 401", auth, res.StatusCode)
		}
	}
}

func TestDiscoverWithToken(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/cameras/discover", nil)
	req.Header.Set("Authorization", "Bearer secret-token-secret-token-secret-token")
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body struct {
		Devices []onvif.Device `json:"devices"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Devices) != 1 || body.Devices[0].Name != "Test cam" {
		t.Fatalf("devices = %+v", body.Devices)
	}
}
