package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/accessctl"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// TestConnectedAccessSystem adds a 2N device with an integration user and
// follows it: doors appear linked to the 2N's own camera, its events come
// in, and an operator opens the door through it.
func TestConnectedAccessSystem(t *testing.T) {
	var mu sync.Mutex
	var ctrl []string
	pulls := 0
	dev := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "vms" || p != "pw" {
			w.Header().Set("WWW-Authenticate", `Basic realm="2N"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
		switch r.URL.Path {
		case "/api/system/info":
			ok(map[string]any{"variant": "2N IP Verso", "swVersion": "2.50"})
		case "/api/switch/caps":
			ok(map[string]any{"switches": []map[string]any{{"switch": 1, "enabled": true}}})
		case "/api/switch/ctrl":
			ctrl = append(ctrl, r.URL.RawQuery)
			ok(nil)
		case "/api/log/caps":
			ok(map[string]any{"events": []string{}})
		case "/api/log/subscribe":
			ok(map[string]any{"id": 7})
		case "/api/log/pull":
			pulls++
			if pulls == 1 {
				ok(map[string]any{"events": []map[string]any{
					{"utcTime": time.Now().Unix(), "event": "CardEntered", "params": map[string]any{"valid": false}},
				}})
				return
			}
			ok(map[string]any{"events": []any{}})
		default:
			ok(nil)
		}
	}))
	defer dev.Close()

	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := &accessctl.Manager{Store: s.Store, Sink: s.AccessSink(), Log: s.Log}
	mgr.Start(ctx)
	s.Access = mgr
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	// The 2N is also a camera on the system.
	cam := store.Camera{Name: "Gate camera", DeviceURL: strings.Replace(dev.URL, "https://", "http://", 1) + "/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}

	// Testing first shows what the server would find.
	res, body := doAs(t, ts, token, "POST", "/api/v1/access/systems/test", map[string]any{"kind": "2n", "address": dev.URL, "username": "vms", "password": "wrong"})
	if res.StatusCode != http.StatusBadGateway {
		t.Errorf("test with wrong password: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "POST", "/api/v1/access/systems/test", map[string]any{"kind": "2n", "name": "Gate", "address": dev.URL, "username": "vms", "password": "pw"})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"id":"switch1"`) || !strings.Contains(string(body), "2N IP Verso") {
		t.Fatalf("test: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/access/systems", map[string]any{"name": "Gate", "kind": "2n", "address": dev.URL, "username": "vms"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("no password: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "POST", "/api/v1/access/systems", map[string]any{"name": "Gate", "kind": "2n", "address": dev.URL, "username": "vms", "password": "pw"})
	var sys store.AccessSystem
	json.Unmarshal(body, &sys)
	if res.StatusCode != http.StatusCreated || sys.Token != "" || !sys.PasswordSet || strings.Contains(string(body), `"pw"`) {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/access/systems/"+itoa(sys.ID)+"/token", nil); res.StatusCode != http.StatusConflict {
		t.Errorf("token for a connected system: %d", res.StatusCode)
	}

	// The server connects, finds the door, links the camera and records
	// the denied card.
	var door store.Door
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		doors, _ := s.Store.Doors(ctx)
		if len(doors) == 1 && doors[0].Last != nil {
			door = doors[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if door.ID == 0 || door.Name != "Gate" || !door.CanOpen || len(door.Cameras) != 1 || door.Cameras[0] != cam.ID ||
		door.Last.Kind != store.DoorDenied || door.Last.Credential != "unknown card" {
		t.Fatalf("door %+v last %+v", door, door.Last)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/access/systems", nil)
	if !strings.Contains(string(body), `"connected":true`) || !strings.Contains(string(body), `"tls_fingerprint"`) || !strings.Contains(string(body), `"last_event_at"`) {
		t.Errorf("list: %s", body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/doors", nil); !strings.Contains(string(body), `"can_open":true`) {
		t.Errorf("doors: %s", body)
	}

	// An operator opens it.
	res, body = doAs(t, ts, token, "POST", "/api/v1/doors/"+itoa(door.ID)+"/unlock", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("unlock: %d %s", res.StatusCode, body)
	}
	mu.Lock()
	if strings.Join(ctrl, ";") != "action=trigger&switch=1" {
		t.Errorf("ctrl %v", ctrl)
	}
	mu.Unlock()

	// Turned off, the server lets go and the door can't be opened.
	res, body = doAs(t, ts, token, "PATCH", "/api/v1/access/systems/"+itoa(sys.ID), map[string]any{"disabled": true})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"disabled":true`) {
		t.Fatalf("disable: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/doors/"+itoa(door.ID)+"/unlock", nil); res.StatusCode != http.StatusBadGateway {
		t.Errorf("unlock while off: %d", res.StatusCode)
	}
	// The saved password is never sent to another address: a test or a
	// change of address needs it typed again.
	var heard int
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		heard++
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	res, body = doAs(t, ts, token, "POST", "/api/v1/access/systems/test", map[string]any{"id": sys.ID, "address": other.URL})
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "enter the integration user's password again") {
		t.Errorf("test saved password at a new address: %d %s", res.StatusCode, body)
	}
	mu.Lock()
	if heard != 0 {
		t.Errorf("the other address was reached %d times", heard)
	}
	mu.Unlock()
	if entries, _, _ := s.Store.AuditEntries(ctx, store.AuditFilter{Action: "access.system.test.refused"}); len(entries) != 1 {
		t.Errorf("refused test audited %d times", len(entries))
	}
	res, body = doAs(t, ts, token, "PATCH", "/api/v1/access/systems/"+itoa(sys.ID), map[string]any{"address": "10.0.0.9:8443"})
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "enter the integration user's password again") {
		t.Errorf("new address without the password: %d %s", res.StatusCode, body)
	}
	// With it, a new address forgets the pinned certificate.
	res, body = doAs(t, ts, token, "PATCH", "/api/v1/access/systems/"+itoa(sys.ID), map[string]any{"address": "10.0.0.9:8443", "password": "pw"})
	if res.StatusCode != http.StatusOK || strings.Contains(string(body), "tls_fingerprint") || !strings.Contains(string(body), `"address":"https://10.0.0.9:8443"`) {
		t.Errorf("new address: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PATCH", "/api/v1/access/systems/"+itoa(sys.ID), map[string]any{"kind": "net2", "address": "x"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("change kind: %d %s", res.StatusCode, body)
	}
}
