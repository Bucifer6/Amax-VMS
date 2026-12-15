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

// relayLog is a fake output switch that notes each switch.
type relayLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *relayLog) switchTo(_ context.Context, cam store.Camera, token string, active bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, fmt.Sprintf("%s %v", token, active))
	return nil
}

func (l *relayLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.calls, ",")
}

func TestPulseTurnsOff(t *testing.T) {
	defer func(d time.Duration) { relaySecond = d }(relaySecond)
	relaySecond = time.Millisecond
	l := &relayLog{}
	var saved [][]store.RelayOff
	var mu sync.Mutex
	rt := &relayTimers{switchTo: l.switchTo, save: func(_ context.Context, offs []store.RelayOff) error {
		mu.Lock()
		defer mu.Unlock()
		saved = append(saved, offs)
		return nil
	}}
	if err := rt.pulse(context.Background(), store.Camera{ID: 1}, "1", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; l.String() != "1 true,1 false"; i++ {
		if i > 1000 {
			t.Fatalf("calls = %s", l)
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(saved) < 2 || len(saved[0]) != 1 || saved[0][0].Token != "1" || len(saved[len(saved)-1]) != 0 {
		t.Errorf("saved = %v", saved)
	}
}

// Each pulse had its own timer, so a second pulse was cut short when the
// first one ended, and an output switched on by hand during a pulse was
// switched off when the pulse ran out. Now one switch-off is kept per
// output: a later pulse moves it later, and switching by hand cancels it.
func TestPulsesShareOneSwitchOff(t *testing.T) {
	defer func(d time.Duration) { relaySecond = d }(relaySecond)
	relaySecond = 50 * time.Millisecond
	l := &relayLog{}
	rt := &relayTimers{switchTo: l.switchTo}
	ctx := context.Background()
	gate := store.Camera{ID: 1}

	// Floodlight on for 3 at 0 and again at 2: off at 5, not 3.
	rt.pulse(ctx, gate, "light", 3)
	time.Sleep(2 * relaySecond)
	rt.pulse(ctx, gate, "light", 3)
	time.Sleep(2 * relaySecond)
	if got := l.String(); got != "light true,light true" {
		t.Fatalf("switched off when the first pulse ended: %s", got)
	}
	// A shorter pulse doesn't bring the switch-off forward.
	rt.pulse(ctx, gate, "light", 0)
	time.Sleep(relaySecond / 2)
	if strings.Contains(l.String(), "false") {
		t.Fatalf("a short pulse cut a long one: %s", l)
	}
	time.Sleep(3 * relaySecond)
	if got := l.String(); got != "light true,light true,light true,light false" {
		t.Fatalf("after the pulses: %s", got)
	}

	// A gate pulsed open, then latched open by hand, stays open.
	rt.pulse(ctx, gate, "gate", 1)
	rt.set(ctx, gate, "gate", true)
	time.Sleep(3 * relaySecond)
	if strings.Contains(l.String(), "gate false") {
		t.Fatalf("the pulse closed a gate latched open: %s", l)
	}

	// A switch-off kept from before a restart, already due, happens now.
	rt.resume(store.Camera{ID: 2}, "siren", time.Now().Add(-time.Minute))
	time.Sleep(relaySecond)
	if !strings.Contains(l.String(), "siren false") {
		t.Errorf("a switch-off due during a restart was not made: %s", l)
	}
}
