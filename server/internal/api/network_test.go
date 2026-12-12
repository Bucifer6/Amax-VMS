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

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeNetwork is a camera's network settings that change when asked.
type fakeNetwork struct {
	fakeDevices
	mu   sync.Mutex
	now  onvif.NetworkSettings
	sets int
}

func (f *fakeNetwork) NetworkSettings(context.Context, store.Camera) (onvif.NetworkSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now, nil
}

func (f *fakeNetwork) SetNetwork(_ context.Context, _ store.Camera, old, want onvif.NetworkSettings) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets++
	f.now = want
	return want.Address != old.Address, nil
}

func TestCameraNetwork(t *testing.T) {
	followEvery, followFor = 10*time.Millisecond, 2*time.Second
	defer func() { followEvery, followFor = 5*time.Second, 4*time.Minute }()
	s := newCameraAPI(t)
	fn := &fakeNetwork{now: onvif.NetworkSettings{Interface: "eth0", MAC: "00:18:85:32:5C:33", Address: "10.0.0.5", Prefix: 24,
		Gateway: "10.0.0.1", DNS: []string{"10.0.0.1"}, HTTPPort: 80, RTSPPort: 554}}
	s.Devices = fn
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	_, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})
	var cam store.Camera
	json.Unmarshal(body, &cam)
	id := "/api/v1/cameras/" + itoa(cam.ID)
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.9", "username": "admin", "password": "right", "name": "Door"})

	res, body := do(t, ts, "PATCH", id, map[string]string{"location": "  Above the   gate "})
	if res.StatusCode != 200 || !strings.Contains(string(body), `"location":"Above the gate"`) {
		t.Fatalf("location: %d %s", res.StatusCode, body)
	}
	if res, _ := do(t, ts, "PATCH", id, map[string]string{"location": strings.Repeat("x", 201)}); res.StatusCode != 400 {
		t.Fatalf("long location: %d", res.StatusCode)
	}

	res, body = do(t, ts, "GET", id+"/network", nil)
	if res.StatusCode != 200 || !strings.Contains(string(body), `"address":"10.0.0.5"`) || !strings.Contains(string(body), `"rtsp_port":554`) {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}

	want := fn.now
	for name, bad := range map[string]func(*onvif.NetworkSettings){
		"gateway outside subnet": func(n *onvif.NetworkSettings) { n.Gateway = "10.9.0.1" },
		"bad address":            func(n *onvif.NetworkSettings) { n.Address = "nope" },
	} {
		n := want
		bad(&n)
		if res, body := do(t, ts, "PUT", id+"/network", n); res.StatusCode != 400 {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	taken := want
	taken.Address = "10.0.0.9"
	if res, _ := do(t, ts, "PUT", id+"/network", taken); res.StatusCode != http.StatusConflict {
		t.Fatalf("address of another camera: %d", res.StatusCode)
	}
	if fn.sets != 0 {
		t.Fatal("a refused change reached the camera")
	}

	// A DNS change needs no follow-up.
	dns := want
	dns.DNS = []string{" 1.1.1.1 ", ""}
	res, body = do(t, ts, "PUT", id+"/network", dns)
	if res.StatusCode != 200 || !strings.Contains(string(body), `"status":"changed"`) || fn.now.DNS[0] != "1.1.1.1" || len(fn.now.DNS) != 1 {
		t.Fatalf("dns: %d %s %+v", res.StatusCode, body, fn.now)
	}

	// A new address: the server finds the camera there and points at it.
	moved := fn.now
	moved.Address = "10.0.0.50"
	res, body = do(t, ts, "PUT", id+"/network", moved)
	if res.StatusCode != 200 || !strings.Contains(string(body), `"status":"moving"`) || !strings.Contains(string(body), `"reboot":true`) {
		t.Fatalf("move: %d %s", res.StatusCode, body)
	}
	if fn.reboots != 1 {
		t.Fatalf("the camera asked for a restart; reboots %d", fn.reboots)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, _ := s.Store.Camera(context.Background(), cam.ID)
		if strings.Contains(c.DeviceURL, "10.0.0.50") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("camera still at %s", c.DeviceURL)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for s.moveOf(cam.ID).State != "done" {
		time.Sleep(5 * time.Millisecond)
	}
	_, body = do(t, ts, "GET", id+"/network", nil)
	if !strings.Contains(string(body), `"state":"done"`) {
		t.Fatalf("after move: %s", body)
	}
	log, _ := s.Store.AuditLog(context.Background(), 20)
	found := false
	for _, e := range log {
		if e.Action == "camera.network" && strings.Contains(e.Target, "address 10.0.0.50/24 (was 10.0.0.5/24)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit entry: %+v", log)
	}
}

func TestCameraNetworkLost(t *testing.T) {
	followEvery, followFor = 10*time.Millisecond, 80*time.Millisecond
	defer func() { followEvery, followFor = 5*time.Second, 4*time.Minute }()
	s := newCameraAPI(t)
	fn := &fakeNetwork{now: onvif.NetworkSettings{Interface: "eth0", Address: "10.0.0.5", Prefix: 24, HTTPPort: 80}}
	s.Devices = fn
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	_, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	var cam store.Camera
	json.Unmarshal(body, &cam)
	probe := s.Probe
	s.Probe = func(ctx context.Context, u, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
		if strings.Contains(u, "10.0.0.77") {
			return onvif.DeviceInfo{}, nil, context.DeadlineExceeded
		}
		return probe(ctx, u, user, pass)
	}
	to := fn.now
	to.Address = "10.0.0.77"
	if res, body := do(t, ts, "PUT", "/api/v1/cameras/"+itoa(cam.ID)+"/network", to); res.StatusCode != 200 {
		t.Fatalf("move: %d %s", res.StatusCode, body)
	}
	if res, _ := do(t, ts, "PUT", "/api/v1/cameras/"+itoa(cam.ID)+"/network", to); res.StatusCode != http.StatusConflict {
		t.Fatalf("second change while waiting: %d", res.StatusCode)
	}
	for m := s.moveOf(cam.ID); m.State == "waiting"; m = s.moveOf(cam.ID) {
		time.Sleep(5 * time.Millisecond)
	}
	if m := s.moveOf(cam.ID); m.State != "lost" || !strings.Contains(m.Message, "Replace") {
		t.Fatalf("move %+v", m)
	}
	c, _ := s.Store.Camera(context.Background(), cam.ID)
	if !strings.Contains(c.DeviceURL, "10.0.0.5") {
		t.Fatalf("a lost camera was moved to %s", c.DeviceURL)
	}
}
