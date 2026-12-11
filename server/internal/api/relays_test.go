package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeRelays struct {
	mu    sync.Mutex
	calls []string
	fail  error
}

func (f *fakeRelays) Relays(context.Context, store.Camera) ([]onvif.Relay, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	return []onvif.Relay{{Token: "Gate", Mode: "Bistable", IdleState: "open"}}, nil
}

func (f *fakeRelays) SetRelay(_ context.Context, cam store.Camera, token string, active bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, fmt.Sprintf("%s %s %v", cam.Name, token, active))
	return nil
}

func (f *fakeRelays) Pulse(_ context.Context, cam store.Camera, token string, seconds int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, fmt.Sprintf("%s %s %ds", cam.Name, token, seconds))
	return nil
}

func TestRelays(t *testing.T) {
	s := newCameraAPI(t)
	fr := &fakeRelays{}
	s.Relays = fr
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	list := fmt.Sprintf("/api/v1/cameras/%d/relays", c.ID)
	if res, body := doAs(t, ts, token, "GET", list, nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"token":"Gate"`) {
		t.Errorf("list: %d %s", res.StatusCode, body)
	}
	set := list + "/Gate"
	for _, b := range []map[string]any{{"active": true}, {"active": false}, {"active": true, "seconds": 3}} {
		if res, body := doAs(t, ts, token, "POST", set, b); res.StatusCode != http.StatusOK {
			t.Errorf("set %v: %d %s", b, res.StatusCode, body)
		}
	}
	if got := strings.Join(fr.calls, ","); got != "Gate Gate true,Gate Gate false,Gate Gate 3s" {
		t.Errorf("calls = %s", got)
	}
	for _, b := range []map[string]any{{"active": true, "seconds": store.MaxRelaySeconds + 1}, {"active": false, "seconds": 3}, {"active": true, "seconds": -1}} {
		if res, _ := doAs(t, ts, token, "POST", set, b); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad %v: %d", b, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/cameras/999/relays/Gate", map[string]any{"active": true}); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}

	// A viewer can list outputs but not switch them.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	if res, _ := doAs(t, ts, guard, "POST", set, map[string]any{"active": true}); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer switched an output: %d", res.StatusCode)
	}

	// Camera faults: no outputs listed, and a failed switch is a 502.
	fr.fail = onvif.ErrUnauthorized
	if res, body := doAs(t, ts, token, "GET", list, nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"relays":[]`) || !strings.Contains(string(body), "error") {
		t.Errorf("list fault: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", set, map[string]any{"active": true}); res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "password") {
		t.Errorf("unauthorised: %d %s", res.StatusCode, body)
	}
	fr.fail = errors.New("timeout")
	if res, _ := doAs(t, ts, token, "POST", set, map[string]any{"active": true}); res.StatusCode != http.StatusBadGateway {
		t.Errorf("timeout: %d", res.StatusCode)
	}

	// Switching is in the audit log.
	if _, body := doAs(t, ts, token, "GET", "/api/v1/audit", nil); !strings.Contains(string(body), "relay.set") || !strings.Contains(string(body), "on for 3 s") {
		t.Errorf("audit: %s", body)
	}
}

func TestPulseTurnsOff(t *testing.T) {
	fr := &fakeRelays{}
	if err := pulse(context.Background(), fr, store.Camera{Name: "Gate"}, "1", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		fr.mu.Lock()
		n := len(fr.calls)
		fr.mu.Unlock()
		if n == 2 {
			break
		}
		if i > 1000 {
			t.Fatalf("calls = %v", fr.calls)
		}
		time.Sleep(time.Millisecond)
	}
	if strings.Join(fr.calls, ",") != "Gate 1 true,Gate 1 false" {
		t.Errorf("calls = %v", fr.calls)
	}
}
