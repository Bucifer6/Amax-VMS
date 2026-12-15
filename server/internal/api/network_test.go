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

// otherCard is a camera network whose network card reads differently at
// one address, as another device there would.
type otherCard struct {
	*fakeNetwork
	at, mac string
}

func (o otherCard) NetworkSettings(ctx context.Context, cam store.Camera) (onvif.NetworkSettings, error) {
	n, err := o.fakeNetwork.NetworkSettings(ctx, cam)
	if strings.Contains(cam.DeviceURL, o.at) {
		n.MAC = o.mac
	}
	return n, err
}

// waitMove waits until the server stops looking for a camera.
func waitMove(t *testing.T, s *Server, id int64) networkMove {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if m := s.moveOf(id); m != nil && m.State != "waiting" {
			return *m
		}
	}
	t.Fatal("still looking for the camera")
	return networkMove{}
}

// TestCameraNetworkFollowsOnlyTheSameCamera checks that after a network
// change the server moves a camera only to a device that shows it is the
// same camera (its serial number, or with none, its network card), and
// otherwise asks an admin to confirm, in System health too (G-S4).
func TestCameraNetworkFollowsOnlyTheSameCamera(t *testing.T) {
	followEvery, followFor = 10*time.Millisecond, 150*time.Millisecond
	defer func() { followEvery, followFor = 5*time.Second, 4*time.Minute }()
	ctx := context.Background()
	s := newCameraAPI(t)
	fn := &fakeNetwork{now: onvif.NetworkSettings{Interface: "eth0", MAC: "00:18:85:32:5C:33", Address: "10.0.0.5", Prefix: 24, HTTPPort: 80}}
	s.Devices = fn
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	probe := s.Probe
	s.Probe = func(ctx context.Context, u, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
		info, profiles, err := probe(ctx, u, user, pass)
		if strings.Contains(u, "10.0.0.66") {
			info.SerialNumber = "" // says nothing about which camera it is
		}
		return info, profiles, err
	}
	s.Discover = func(context.Context, time.Duration) ([]onvif.Device, error) {
		return []onvif.Device{{XAddrs: []string{"http://10.0.0.66/onvif/device_service"}}}, nil
	}
	_, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})
	var cam store.Camera
	json.Unmarshal(body, &cam)
	if cam.Serial != "X1" {
		t.Fatalf("serial %q", cam.Serial)
	}

	// To DHCP: the only device that takes the login gives no serial number.
	dhcp := fn.now
	dhcp.DHCP, dhcp.Address = true, ""
	if res, body := do(t, ts, "PUT", "/api/v1/cameras/"+itoa(cam.ID)+"/network", dhcp); res.StatusCode != 200 {
		t.Fatalf("to DHCP: %d %s", res.StatusCode, body)
	}
	m := waitMove(t, s, cam.ID)
	if c, _ := s.Store.Camera(ctx, cam.ID); !strings.Contains(c.DeviceURL, "10.0.0.5") {
		t.Fatalf("moved to a device that gave no serial number: %s", c.DeviceURL)
	}
	if m.State != "unconfirmed" || m.Address != "10.0.0.66" || !strings.Contains(m.Message, "Replace") {
		t.Fatalf("move %+v", m)
	}
	ov, err := s.checkHealth(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var problem *HealthProblem
	for i, p := range ov.Problems {
		if p.Key == "camera.unconfirmed:"+itoa(cam.ID) {
			problem = &ov.Problems[i]
		}
	}
	if problem == nil || problem.CameraID != cam.ID || !strings.Contains(problem.Detail, "10.0.0.66") || !strings.Contains(problem.Detail, "Replace") {
		t.Fatalf("problems %+v", ov.Problems)
	}

	// Replace, with the login typed in, is the admin confirming it.
	if res, body := do(t, ts, "POST", "/api/v1/cameras/"+itoa(cam.ID)+"/replace", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	ov, _ = s.checkHealth(ctx, time.Now())
	for _, p := range ov.Problems {
		if strings.HasPrefix(p.Key, "camera.unconfirmed:") {
			t.Fatalf("still a problem after Replace: %+v", p)
		}
	}

	// A camera that gives no serial number shows its network card instead.
	s.Probe = func(ctx context.Context, u, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
		info, profiles, err := probe(ctx, u, user, pass)
		info.SerialNumber = ""
		return info, profiles, err
	}
	_, body = do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "right", "name": "Yard"})
	var yard store.Camera
	json.Unmarshal(body, &yard)
	s.Devices = otherCard{fakeNetwork: fn, at: "10.0.0.70", mac: "00:18:85:00:00:01"}
	to := fn.now
	to.DHCP, to.Address = false, "10.0.0.70"
	if res, body := do(t, ts, "PUT", "/api/v1/cameras/"+itoa(yard.ID)+"/network", to); res.StatusCode != 200 {
		t.Fatalf("move: %d %s", res.StatusCode, body)
	}
	if m := waitMove(t, s, yard.ID); m.State != "unconfirmed" {
		t.Fatalf("another network card: %+v", m)
	}
	if c, _ := s.Store.Camera(ctx, yard.ID); strings.Contains(c.DeviceURL, "10.0.0.70") {
		t.Fatalf("moved to a device with another network card: %s", c.DeviceURL)
	}
	to.Address = "10.0.0.71"
	if res, body := do(t, ts, "PUT", "/api/v1/cameras/"+itoa(yard.ID)+"/network", to); res.StatusCode != 200 {
		t.Fatalf("move: %d %s", res.StatusCode, body)
	}
	if m := waitMove(t, s, yard.ID); m.State != "done" {
		t.Fatalf("same network card: %+v", m)
	}
	if c, _ := s.Store.Camera(ctx, yard.ID); !strings.Contains(c.DeviceURL, "10.0.0.71") {
		t.Fatalf("not moved: %s", c.DeviceURL)
	}
}
