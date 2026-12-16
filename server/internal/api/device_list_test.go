package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// checkedDevices is a camera that says its MAC address and ports, counts
// how often it is asked, and takes a first user once.
type checkedDevices struct {
	fakeDevices
	mu      sync.Mutex
	reads   int
	down    bool
	mac     string
	users   map[string]string // device URL -> first user
	refuse  bool
	initErr error
}

func (f *checkedDevices) NetworkSettings(context.Context, store.Camera) (onvif.NetworkSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.down {
		return onvif.NetworkSettings{}, context.DeadlineExceeded
	}
	return onvif.NetworkSettings{MAC: f.mac, HTTPPort: 80, HTTPSPort: 443, RTSPPort: 554}, nil
}

func (f *checkedDevices) SetNetwork(context.Context, store.Camera, onvif.NetworkSettings, onvif.NetworkSettings) (bool, error) {
	return false, nil
}

func (f *checkedDevices) SetFirstUser(_ context.Context, deviceURL, username, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.initErr != nil {
		return f.initErr
	}
	if f.users[deviceURL] != "" || f.refuse {
		return onvif.ErrHasUsers
	}
	if f.users == nil {
		f.users = map[string]string{}
	}
	f.users[deviceURL] = username
	return nil
}

func (f *checkedDevices) userOf(deviceURL string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.users[deviceURL]
}

func (f *checkedDevices) set(refuse bool, initErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse, f.initErr = refuse, initErr
}

func (f *checkedDevices) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

type deviceList struct {
	Devices []struct {
		CameraID   int64      `json:"camera_id"`
		Kind       string     `json:"kind"`
		Name       string     `json:"name"`
		Address    string     `json:"address"`
		Model      string     `json:"model"`
		MAC        string     `json:"mac"`
		Secure     bool       `json:"secure"`
		HTTPSPort  int        `json:"https_port"`
		RTSPPort   int        `json:"rtsp_port"`
		Status     string     `json:"status"`
		CheckedAt  *time.Time `json:"checked_at"`
		CheckError string     `json:"check_error"`
		ReplacedAt *time.Time `json:"replaced_at"`
	} `json:"devices"`
	CheckMinutes int `json:"check_minutes"`
}

func listDevicesOf(t *testing.T, ts *httptest.Server) deviceList {
	t.Helper()
	res, body := do(t, ts, "GET", "/api/v1/devices", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("devices: %d %s", res.StatusCode, body)
	}
	var out deviceList
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// waitLong waits up to 5 s for ok, for checks a second apart.
func waitLong(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func checkedAt(s *Server, id int64) time.Time {
	devs, _ := s.Store.Devices(context.Background())
	for _, d := range devs {
		if d.CameraID == id {
			return d.CheckedAt
		}
	}
	return time.Time{}
}

// The devices table: a camera's MAC and ports are read when it is added
// and replaced, and the table itself is read from the store alone, by
// admins only.
func TestDevicesTable(t *testing.T) {
	s := newCameraAPI(t)
	fd := &checkedDevices{mac: "00:18:85:32:5c:33"}
	s.Devices = fd
	checks := s.StartDeviceChecks()
	defer checks.Stop()
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Front door"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var cam store.Camera
	json.Unmarshal(body, &cam)
	waitLong(t, "the new camera to be read", func() bool { return !checkedAt(s, cam.ID).IsZero() })

	reads := fd.count()
	got := listDevicesOf(t, ts)
	if fd.count() != reads {
		t.Fatal("opening the devices table asked the camera")
	}
	if len(got.Devices) != 1 || got.CheckMinutes != 60 {
		t.Fatalf("devices %+v", got)
	}
	d := got.Devices[0]
	if d.CameraID != cam.ID || d.Kind != "camera" || d.Name != "Front door" || d.Address != "10.0.0.5" || d.Model != "3.0C-H3A-BO1-IR" ||
		d.MAC != "00:18:85:32:5C:33" || d.Secure || d.HTTPSPort != 443 || d.RTSPPort != 554 || d.CheckedAt == nil || d.ReplacedAt != nil {
		t.Fatalf("device %+v", d)
	}
	// Without a media server to say, a camera that answered just now is
	// connected.
	if d.Status != deviceConnected {
		t.Fatalf("status %q", d.Status)
	}

	// Replace: the new device is read, and the table says when.
	fd.mu.Lock()
	fd.mac = "00:18:85:00:00:02"
	fd.mu.Unlock()
	if res, body := do(t, ts, "POST", "/api/v1/cameras/"+itoa(cam.ID)+"/replace", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "right"}); res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	waitLong(t, "the replacement to be read", func() bool { return !checkedAt(s, cam.ID).IsZero() })
	d = listDevicesOf(t, ts).Devices[0]
	if d.MAC != "00:18:85:00:00:02" || d.Address != "10.0.0.6" || d.ReplacedAt == nil || time.Since(*d.ReplacedAt) > time.Minute {
		t.Fatalf("after replace %+v", d)
	}

	// Only admins see the table or set up new cameras.
	for _, u := range []map[string]string{
		{"username": "olive", "password": "operator password 1", "role": "operator"},
		{"username": "vic", "password": "viewer password 1", "role": "viewer"},
	} {
		if res, body := do(t, ts, "POST", "/api/v1/users", u); res.StatusCode != http.StatusCreated {
			t.Fatalf("user: %d %s", res.StatusCode, body)
		}
		tok := loginAs(t, ts, u["username"], u["password"])
		if res, _ := doAs(t, ts, tok, "GET", "/api/v1/devices", nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s reads devices: %d", u["role"], res.StatusCode)
		}
		if res, _ := doAs(t, ts, tok, "POST", "/api/v1/devices/initialise", map[string]string{"address": "10.0.0.9", "username": "amax", "password": "First-pass1"}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s initialises: %d", u["role"], res.StatusCode)
		}
	}
}

// Every camera is read again each round once its last read is older
// than deviceCheckEvery, cameras from before the table included; a read
// that fails keeps what was read before.
func TestDevicesReadAgain(t *testing.T) {
	defer func(e, f time.Duration) { deviceCheckEvery, deviceCheckFirst = e, f }(deviceCheckEvery, deviceCheckFirst)
	deviceCheckEvery, deviceCheckFirst = time.Second, 0
	s := newCameraAPI(t)
	fd := &checkedDevices{mac: "00:18:85:32:5C:33"}
	s.Devices = fd
	// Added before this release: never read.
	old := store.Camera{Name: "Old", DeviceURL: "https://10.0.0.7/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &old); err != nil {
		t.Fatal(err)
	}
	checks := s.StartDeviceChecks()
	defer checks.Stop()
	waitLong(t, "the first round", func() bool { return fd.count() >= 1 })
	first := checkedAt(s, old.ID)
	waitLong(t, "a second read", func() bool { return fd.count() >= 2 })
	waitLong(t, "a second save", func() bool { return checkedAt(s, old.ID).After(first) })

	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	if d := listDevicesOf(t, ts).Devices[0]; !d.Secure || d.MAC != "00:18:85:32:5C:33" || d.Status != deviceConnected {
		t.Fatalf("read again: %+v", d)
	}

	fd.mu.Lock()
	fd.down = true
	n := fd.reads
	fd.mu.Unlock()
	waitLong(t, "a failed read", func() bool {
		devs, _ := s.Store.Devices(context.Background())
		return fd.count() > n && devs[0].Error != ""
	})
	if d := listDevicesOf(t, ts).Devices[0]; d.MAC != "00:18:85:32:5C:33" || d.CheckError != deviceNoAnswer || d.Status != deviceNotPresent {
		t.Fatalf("after a failed read: %+v", d)
	}
}

// What the table calls a camera: the media server's word first, then a
// recent check's.
func TestDeviceStatus(t *testing.T) {
	now := time.Now()
	recent := store.Device{CameraID: 1, CheckedAt: now.Add(-time.Minute)}
	for _, c := range []struct {
		name   string
		d      store.Device
		online map[int64]bool
		known  bool
		want   string
	}{
		{"media server says online", store.Device{CameraID: 1}, map[int64]bool{1: true}, true, deviceConnected},
		{"media server says offline", recent, map[int64]bool{1: false}, true, deviceNotPresent},
		{"media server doesn't know it, read just now", recent, map[int64]bool{}, true, deviceConnected},
		{"never read, no media server", store.Device{CameraID: 1}, nil, false, deviceNotChecked},
		{"read long ago", store.Device{CameraID: 1, CheckedAt: now.Add(-3 * time.Hour)}, nil, false, deviceNotChecked},
		{"didn't answer", store.Device{CameraID: 1, CheckedAt: now, Error: deviceNoAnswer}, nil, false, deviceNotPresent},
		{"unreachable", store.Device{CameraID: 1, CheckedAt: now, Error: deviceUnreachable}, nil, false, deviceNotPresent},
		{"wrong password", store.Device{CameraID: 1, CheckedAt: now, Error: deviceError(onvif.ErrUnauthorized)}, nil, false, deviceNotChecked},
	} {
		if got := deviceStatus(c.d, c.online, c.known, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Cameras found on the network say whether they are added, and as which
// camera.
func TestFoundDevicesMarkedAdded(t *testing.T) {
	s := newCameraAPI(t)
	s.Discover = func(context.Context, time.Duration) ([]onvif.Device, error) {
		return []onvif.Device{
			{EndpointID: "urn:uuid:1", XAddrs: []string{"http://10.0.0.5/onvif/device_service"}},
			{EndpointID: "urn:uuid:2", XAddrs: []string{"http://10.0.0.9:8080/onvif/device_service"}},
		}, nil
	}
	s.Scan = func(context.Context, []string, time.Duration) ([]onvif.Device, error) {
		return s.Discover(context.Background(), 0)
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	// Stored on HTTPS: the same device as its plain address.
	cam := store.Camera{Name: "Front door", DeviceURL: "https://10.0.0.5/onvif/device_service"}
	s.Store.AddCamera(context.Background(), &cam)
	for _, path := range []string{"/api/v1/cameras/discover", "/api/v1/cameras/scan"} {
		res, body := do(t, ts, "POST", path, map[string]string{"range": "10.0.0.5"})
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, body)
		}
		var out struct {
			Devices []struct {
				EndpointID string `json:"endpoint_id"`
				Added      bool   `json:"added"`
				CameraID   int64  `json:"camera_id"`
			} `json:"devices"`
		}
		json.Unmarshal(body, &out)
		if len(out.Devices) != 2 || !out.Devices[0].Added || out.Devices[0].CameraID != cam.ID || out.Devices[1].Added || out.Devices[1].CameraID != 0 ||
			strings.Count(string(body), `"camera_id"`) != 1 {
			t.Fatalf("%s: %s", path, body)
		}
	}
}

// A factory-new camera gets its first user, then is added with it.
func TestInitialiseDevice(t *testing.T) {
	s := newCameraAPI(t)
	fd := &checkedDevices{mac: "00:18:85:32:5C:33"}
	s.Devices = fd
	probe := s.Probe
	s.Probe = func(ctx context.Context, deviceURL, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
		if fd.userOf(deviceURL) == user && pass == "First-pass1" {
			pass = "right"
		}
		return probe(ctx, deviceURL, user, pass)
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	const path = "/api/v1/devices/initialise"

	for _, bad := range []map[string]string{
		{"address": "", "username": "amax", "password": "First-pass1"},
		{"address": "10.0.0.9", "username": "", "password": "First-pass1"},
		{"address": "10.0.0.9", "username": "a b", "password": "First-pass1"},
		{"address": "10.0.0.9", "username": strings.Repeat("a", 33), "password": "First-pass1"},
		{"address": "10.0.0.9", "username": "amax", "password": "short"},
		{"address": "10.0.0.9", "username": "amax", "password": "line\nbreak1"},
	} {
		if res, body := do(t, ts, "POST", path, bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, res.StatusCode, body)
		}
	}
	if fd.userOf("http://10.0.0.9/onvif/device_service") != "" {
		t.Fatal("a bad request reached the camera")
	}

	res, body := do(t, ts, "POST", path, map[string]string{"address": "10.0.0.9", "username": "amax", "password": "First-pass1", "name": "Gate"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("initialise: %d %s", res.StatusCode, body)
	}
	var cam store.Camera
	json.Unmarshal(body, &cam)
	if cam.Name != "Gate" || cam.Username != "amax" || fd.userOf("http://10.0.0.9/onvif/device_service") != "amax" {
		t.Fatalf("camera %+v", cam)
	}
	saved, _ := s.Store.Camera(context.Background(), cam.ID)
	if saved.Password != "First-pass1" {
		t.Fatalf("saved password %q", saved.Password)
	}
	entries, _, _ := s.Store.AuditEntries(context.Background(), store.AuditFilter{})
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Action+" "+e.Target)
	}
	if all := strings.Join(actions, "|"); !strings.Contains(all, "camera.initialise device at 10.0.0.9: first user amax") || !strings.Contains(all, "camera.add") ||
		strings.Contains(all, "First-pass1") {
		t.Fatalf("audit %q", all)
	}

	// Added already.
	if res, _ := do(t, ts, "POST", path, map[string]string{"address": "10.0.0.9", "username": "amax", "password": "First-pass1"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("again: %d", res.StatusCode)
	}
	// Not factory-new.
	fd.set(true, nil)
	res, body = do(t, ts, "POST", path, map[string]string{"address": "10.0.0.10", "username": "amax", "password": "First-pass1"})
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"has_users":true`) {
		t.Fatalf("has users: %d %s", res.StatusCode, body)
	}
	// Not there.
	fd.set(false, errors.New("dial tcp: no route to host"))
	if res, body = do(t, ts, "POST", path, map[string]string{"address": "10.0.0.11", "username": "amax", "password": "First-pass1"}); res.StatusCode != http.StatusBadGateway {
		t.Fatalf("unreachable: %d %s", res.StatusCode, body)
	}
	// The first user is set but the camera can't be added: it says so.
	fd.set(false, nil)
	res, body = do(t, ts, "POST", path, map[string]string{"address": "10.0.0.12", "username": "other", "password": "Other-pass1"})
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), `"initialised":true`) || !strings.Contains(string(body), "has its first user now") {
		t.Fatalf("set but not added: %d %s", res.StatusCode, body)
	}
}

// onvifUserDevice is an ONVIF device for the real first-user client: it
// lists users without a login (as one with authentication turned off
// does, or one with none yet) and answers CreateUsers with createFault
// when set.
type onvifUserDevice struct {
	mu          sync.Mutex
	users       []string
	listFault   bool
	createFault string
	asked       []string
}

func (d *onvifUserDevice) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 64<<10)
	n, _ := r.Body.Read(b)
	body := string(b[:n])
	d.mu.Lock()
	defer d.mu.Unlock()
	w.Header().Set("Content-Type", "application/soap+xml")
	const env = `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:ter="http://www.onvif.org/ver10/error" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>`
	fault := func(sub string) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(env + `<env:Fault><env:Code><env:Value>env:Sender</env:Value><env:Subcode><env:Value>ter:OperationProhibited</env:Value><env:Subcode><env:Value>ter:` +
			sub + `</env:Value></env:Subcode></env:Subcode></env:Code><env:Reason><env:Text>Refused</env:Text></env:Reason></env:Fault></env:Body></env:Envelope>`))
	}
	switch {
	case strings.Contains(body, "<tds:GetUsers/>"):
		d.asked = append(d.asked, "GetUsers")
		if d.listFault {
			fault("Busy")
			return
		}
		list := ""
		for _, u := range d.users {
			list += `<tds:User><tt:Username>` + u + `</tt:Username><tt:UserLevel>Administrator</tt:UserLevel></tds:User>`
		}
		w.Write([]byte(env + `<tds:GetUsersResponse>` + list + `</tds:GetUsersResponse></env:Body></env:Envelope>`))
	case strings.Contains(body, "<tds:CreateUsers>"):
		d.asked = append(d.asked, "CreateUsers")
		if d.createFault != "" {
			fault(d.createFault)
			return
		}
		d.users = append(d.users, "new")
		w.Write([]byte(env + `<tds:CreateUsersResponse/></env:Body></env:Envelope>`))
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (d *onvifUserDevice) log() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := strings.Join(d.asked, ",")
	d.asked = nil
	return s
}

// A camera that has users is not given another, even when it would take
// one without a login, and a camera that refuses the user says why.
func TestInitialiseRefusals(t *testing.T) {
	s := newCameraAPI(t) // the real ONVIF first-user client
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	cam := &onvifUserDevice{users: []string{"admin"}}
	srv := httptest.NewServer(cam)
	defer srv.Close()
	const path = "/api/v1/devices/initialise"
	req := map[string]string{"address": srv.URL + "/onvif/device_service", "username": "amax", "password": "password"}

	// ONVIF authentication off, with a user: not factory-new.
	res, body := do(t, ts, "POST", path, req)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"has_users":true`) {
		t.Fatalf("open camera with users: %d %s", res.StatusCode, body)
	}
	if got := cam.log(); got != "GetUsers" {
		t.Fatalf("the camera was asked %s", got)
	}

	// No users, but the password is too weak for it.
	cam.mu.Lock()
	cam.users, cam.createFault = nil, "PasswordTooWeak"
	cam.mu.Unlock()
	res, body = do(t, ts, "POST", path, req)
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), "wants a stronger one") || !strings.Contains(string(body), `"refused":"PasswordTooWeak"`) {
		t.Fatalf("weak password: %d %s", res.StatusCode, body)
	}
	// Some other refusal: its own words.
	cam.mu.Lock()
	cam.createFault = "FixedUser"
	cam.mu.Unlock()
	if res, body = do(t, ts, "POST", path, req); res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), `it says \"Refused\"`) {
		t.Fatalf("other refusal: %d %s", res.StatusCode, body)
	}
	// It won't list its users: it is not asked to take one.
	cam.mu.Lock()
	cam.listFault = true
	cam.mu.Unlock()
	cam.log()
	if res, body = do(t, ts, "POST", path, req); res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "can't tell whether it is factory-new") {
		t.Fatalf("cannot list: %d %s", res.StatusCode, body)
	}
	if got := cam.log(); got != "GetUsers" {
		t.Fatalf("the camera was asked %s", got)
	}
	entries, _, _ := s.Store.AuditEntries(context.Background(), store.AuditFilter{})
	if len(entries) != 0 {
		t.Fatalf("audited %+v", entries)
	}
}

// A camera added already at the same host, on another port or path, is
// not sent a first user.
func TestInitialiseAddedOnAnotherPort(t *testing.T) {
	s := newCameraAPI(t)
	fd := &checkedDevices{}
	s.Devices = fd
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	cam := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9:8000/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &cam); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"10.0.0.9", "https://10.0.0.9/onvif/device_service", "http://10.0.0.9:8080/onvif/device_service"} {
		res, body := do(t, ts, "POST", "/api/v1/devices/initialise", map[string]string{"address": addr, "username": "amax", "password": "First-pass1"})
		if res.StatusCode != http.StatusConflict || strings.Contains(string(body), "has_users") {
			t.Fatalf("%s: %d %s", addr, res.StatusCode, body)
		}
	}
	fd.mu.Lock()
	n := len(fd.users)
	fd.mu.Unlock()
	if n != 0 {
		t.Fatalf("the camera was sent a first user: %v", fd.users)
	}
}

// The app always asks for the password to remove a camera: a wrong one
// is refused even for a camera that is not recording, and even just
// after signing in; without one, it is asked for unless the admin
// signed in moments ago.
func TestRemoveCameraChecksThePassword(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	john := loginAs(t, ts, "john", "admin password 1")
	add := func(addr string) string {
		res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": addr, "username": "admin", "password": "right"})
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("add: %d %s", res.StatusCode, body)
		}
		var c store.Camera
		json.Unmarshal(body, &c)
		// Not recording, kept for the server's retention: removing it
		// loses no video.
		if res, body := do(t, ts, "PATCH", "/api/v1/cameras/"+itoa(c.ID), map[string]any{"recording_off": true}); res.StatusCode != http.StatusOK {
			t.Fatalf("recording off: %d %s", res.StatusCode, body)
		}
		return "/api/v1/cameras/" + itoa(c.ID)
	}
	first, second := add("10.0.0.5"), add("10.0.0.6")

	// Just signed in: a wrong password is still refused.
	if res, body := confirmAs(t, ts, john, "DELETE", first, nil, "totally wrong", ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong password just after signing in: %d %s", res.StatusCode, body)
	}
	// Without one, just after signing in, it is done (older apps).
	if res, body := confirmAs(t, ts, john, "DELETE", second, nil, "", ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("no password just after signing in: %d %s", res.StatusCode, body)
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	if res, body := confirmAs(t, ts, john, "DELETE", first, nil, "", ""); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
		t.Fatalf("no password: %d %s", res.StatusCode, body)
	}
	if res, body := confirmAs(t, ts, john, "DELETE", first, nil, "totally wrong", ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong password: %d %s", res.StatusCode, body)
	}
	if res, _ := do(t, ts, "GET", first, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("the camera went: %d", res.StatusCode)
	}
	if res, body := confirmAs(t, ts, john, "DELETE", first, nil, "admin password 1", ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("right password: %d %s", res.StatusCode, body)
	}
}

// slowDevices holds each read of a camera until let go, so a Replace can
// land while the hourly read of the old device is under way.
type slowDevices struct {
	checkedDevices
	hold    chan struct{}
	reading chan struct{}
	order   []string // device URLs, in the order their reads began
}

func (f *slowDevices) NetworkSettings(ctx context.Context, cam store.Camera) (onvif.NetworkSettings, error) {
	f.mu.Lock()
	mac := f.mac
	f.order = append(f.order, cam.DeviceURL)
	f.mu.Unlock()
	select {
	case f.reading <- struct{}{}:
	default:
	}
	select {
	case <-f.hold:
	case <-ctx.Done():
		return onvif.NetworkSettings{}, ctx.Err()
	}
	f.mu.Lock()
	f.reads++
	f.mu.Unlock()
	return onvif.NetworkSettings{MAC: mac, HTTPPort: 80}, nil
}

// A Replace while the old device is being read: what was read from the
// old device is not saved, and the new one is read when that read ends.
func TestReplaceDuringACheck(t *testing.T) {
	s := newCameraAPI(t)
	fd := &slowDevices{checkedDevices: checkedDevices{mac: "00:18:85:00:00:01"}, hold: make(chan struct{}), reading: make(chan struct{}, 1)}
	s.Devices = fd
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	cam := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", Username: "admin", Password: "right"}
	if err := s.Store.AddCamera(context.Background(), &cam); err != nil {
		t.Fatal(err)
	}
	checks := s.StartDeviceChecks()
	defer checks.Stop()
	s.checkDeviceSoon(cam.ID)
	<-fd.reading // the old device is being read

	fd.mu.Lock()
	fd.mac = "00:18:85:00:00:02"
	fd.mu.Unlock()
	if res, body := do(t, ts, "POST", "/api/v1/cameras/"+itoa(cam.ID)+"/replace", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "right"}); res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	fd.hold <- struct{}{} // the old read ends: not saved
	<-fd.reading          // the new device is read
	if at := checkedAt(s, cam.ID); !at.IsZero() {
		t.Fatalf("the old device's read was saved at %v", at)
	}
	fd.hold <- struct{}{}
	waitLong(t, "the new device to be read", func() bool { return !checkedAt(s, cam.ID).IsZero() })
	if d := listDevicesOf(t, ts).Devices[0]; d.MAC != "00:18:85:00:00:02" || d.Address != "10.0.0.6" || d.ReplacedAt == nil {
		t.Fatalf("after replace %+v", d)
	}
}

// Cameras just added or replaced go ahead of an hourly round that has
// every checker busy with cameras that don't answer, and the loop takes
// them while it waits.
func TestDeviceChecksPutNewCamerasFirst(t *testing.T) {
	q := &deviceQueue{queued: map[int64]bool{}}
	for _, id := range []int64{1, 2, 3} {
		q.add(id, false)
	}
	q.add(4, true)
	q.add(2, true) // due, and now asked for
	q.add(4, true)
	q.add(1, false)
	var got []int64
	for id, ok := q.next(); ok; id, ok = q.next() {
		got = append(got, id)
	}
	if !slices.Equal(got, []int64{4, 2, 1, 3}) {
		t.Fatalf("order %v", got)
	}

	defer func(e, f time.Duration) { deviceCheckEvery, deviceCheckFirst = e, f }(deviceCheckEvery, deviceCheckFirst)
	deviceCheckEvery, deviceCheckFirst = time.Hour, 0
	s := newCameraAPI(t)
	fd := &slowDevices{checkedDevices: checkedDevices{mac: "00:18:85:00:00:01"}, hold: make(chan struct{}), reading: make(chan struct{}, 16)}
	s.Devices = fd
	// More cameras than checkers, none answering yet.
	for i := range deviceCheckers + 2 {
		c := store.Camera{Name: "Old " + itoa(int64(i)), DeviceURL: "http://10.0.1." + itoa(int64(i+1)) + "/onvif/device_service"}
		if err := s.Store.AddCamera(context.Background(), &c); err != nil {
			t.Fatal(err)
		}
	}
	checks := s.StartDeviceChecks()
	defer checks.Stop()
	for range deviceCheckers {
		<-fd.reading // every checker busy with the round
	}
	added := store.Camera{Name: "New", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &added); err != nil {
		t.Fatal(err)
	}
	// Many wakes while every checker is busy: the loop takes them all.
	for range 200 {
		s.checkDeviceSoon(added.ID)
	}
	fd.hold <- struct{}{} // one checker comes free: the new camera is next
	<-fd.reading
	fd.mu.Lock()
	next := fd.order[deviceCheckers]
	fd.mu.Unlock()
	if next != added.DeviceURL {
		t.Fatalf("read next: %s", next)
	}
	close(fd.hold)
	waitLong(t, "the new camera to be read", func() bool { return !checkedAt(s, added.ID).IsZero() })
}
