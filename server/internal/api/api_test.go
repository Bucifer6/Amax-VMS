package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
)

func newTestServer() *httptest.Server {
	s := &Server{
		testToken: "secret-token-secret-token-secret-token",
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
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

// A client that sends a request body a byte at a time, to hold the
// connection open, is cut off; one that sends at a steady pace, however
// big the body, is not. Before, there was no limit at all once the
// headers had come, so thousands of such connections could use up the
// server's file descriptors.
func TestSlowRequestBodiesAreCutOff(t *testing.T) {
	defer func(g time.Duration, r int) { bodyGrace, bodyMinRate = g, r }(bodyGrace, bodyMinRate)
	bodyGrace, bodyMinRate = 300*time.Millisecond, 1<<10
	ts := httptest.NewTLSServer(newCameraAPI(t).Handler())
	defer ts.Close()
	addr := strings.TrimPrefix(ts.URL, "https://")

	t.Run("trickled", func(t *testing.T) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprint(conn, "POST /api/v1/auth/login HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{")
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		start := time.Now()
		_, err = io.ReadAll(conn) // the answer, then the connection closes
		if err != nil {
			t.Fatalf("the server kept a trickling connection open: %v", err)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("cut off after %v", d)
		}
	})

	t.Run("steady", func(t *testing.T) {
		// 1.5 KB a second for longer than the grace: within the rate.
		pr, pw := io.Pipe()
		go func() {
			pw.Write([]byte(`{"username":"nobody","password":"`))
			for range 6 {
				time.Sleep(100 * time.Millisecond)
				pw.Write(bytes.Repeat([]byte("x"), 150))
			}
			pw.Write([]byte(`"}`))
			pw.Close()
		}()
		req, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/login", pr)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("a steady upload: %d, want the body read (401)", res.StatusCode)
		}
	})
}
