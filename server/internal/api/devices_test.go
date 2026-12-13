package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeDevices struct {
	mu       sync.Mutex
	reboots  int
	password string
	noMasks  bool
	oldMasks []string
}

func (f *fakeDevices) Network(context.Context, store.Camera) ([]onvif.NetworkInterface, error) {
	return []onvif.NetworkInterface{{Name: "eth0", MAC: "00:18:85:32:5C:33", IPv4: "10.2.25.28"}}, nil
}

func (f *fakeDevices) Reboot(context.Context, store.Camera) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reboots++
	return nil
}

func (f *fakeDevices) SetPrivacyMasks(_ context.Context, _ store.Camera, old []string, zones []store.Zone) ([]string, error) {
	if f.noMasks {
		return old, onvif.ErrNoMasks
	}
	f.oldMasks = old
	out := make([]string, len(zones))
	for i := range zones {
		out[i] = fmt.Sprintf("mask%d", i+1)
	}
	return out, nil
}

func (f *fakeDevices) SetPassword(_ context.Context, _ store.Camera, pw string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.password = pw
	return nil
}

func TestDevices(t *testing.T) {
	s := newCameraAPI(t)
	fd := &fakeDevices{}
	s.Devices = fd
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Boat house"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var cam store.Camera
	json.Unmarshal(body, &cam)
	id := "/api/v1/cameras/" + itoa(cam.ID)

	res, body = do(t, ts, "GET", id+"/device", nil)
	if res.StatusCode != 200 || !strings.Contains(string(body), "00:18:85:32:5C:33") || !strings.Contains(string(body), `"address":"10.0.0.5"`) {
		t.Fatalf("device: %d %s", res.StatusCode, body)
	}
	if res, body = do(t, ts, "POST", id+"/reboot", nil); res.StatusCode != 200 || fd.reboots != 1 {
		t.Fatalf("reboot: %d %s", res.StatusCode, body)
	}
	if res, _ = do(t, ts, "POST", id+"/password", map[string]string{"password": "short"}); res.StatusCode != 400 {
		t.Fatalf("short password: %d", res.StatusCode)
	}
	if res, body = do(t, ts, "POST", id+"/password", map[string]string{"password": "N3w-camera-pass"}); res.StatusCode != 200 {
		t.Fatalf("password: %d %s", res.StatusCode, body)
	}
	saved, _ := s.Store.Camera(context.Background(), cam.ID)
	if fd.password != "N3w-camera-pass" || saved.Password != "N3w-camera-pass" {
		t.Fatalf("camera got %q, saved %q", fd.password, saved.Password)
	}

	// Replacing keeps the camera's id and name and takes the new device's details.
	if res, _ = do(t, ts, "POST", id+"/replace", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "wrong"}); res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("replace with wrong password: %d", res.StatusCode)
	}
	res, body = do(t, ts, "POST", id+"/replace", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "right"})
	if res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	var got store.Camera
	json.Unmarshal(body, &got)
	if got.ID != cam.ID || got.Name != "Boat house" || !strings.Contains(got.DeviceURL, "10.0.0.6") || len(got.Streams) != 1 {
		t.Fatalf("replaced camera %+v", got)
	}
	// Another camera can't take a device already in use.
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.7", "username": "admin", "password": "right"})
	if res, _ = do(t, ts, "POST", id+"/replace", map[string]string{"address": "10.0.0.7", "username": "admin", "password": "right"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("replace onto a used device: %d", res.StatusCode)
	}
	// Nor one stored on the other scheme: a camera that moved to HTTPS
	// is the same device as its plain address.
	secure := store.Camera{Name: "Secure", DeviceURL: "https://10.0.0.8/onvif/device_service"}
	s.Store.AddCamera(context.Background(), &secure)
	if res, _ = do(t, ts, "POST", id+"/replace", map[string]string{"address": "10.0.0.8", "username": "admin", "password": "right"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("replace onto a device stored as HTTPS: %d", res.StatusCode)
	}
	// Replacing a camera with its own device is fine.
	if res, body = do(t, ts, "POST", id+"/replace", map[string]string{"address": "10.0.0.6", "username": "admin", "password": "right"}); res.StatusCode != http.StatusOK {
		t.Fatalf("replace with the same device: %d %s", res.StatusCode, body)
	}
}

func TestEmailGroups(t *testing.T) {
	ts := newCameraServer(t)
	res, body := do(t, ts, "PUT", "/api/v1/email-groups", map[string]any{"groups": []map[string]any{
		{"name": " Monitoring ", "to": []string{"arc@example.com", "Guard <guard@example.com>", "arc@example.com"}},
		{"name": "Facilities", "to": []string{"fm@example.com"}},
	}})
	if res.StatusCode != 200 {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	_, body = do(t, ts, "GET", "/api/v1/email-groups", nil)
	if want := `{"groups":[{"name":"Facilities","to":["fm@example.com"]},{"name":"Monitoring","to":["arc@example.com","guard@example.com"]}]}`; strings.TrimSpace(string(body)) != want {
		t.Fatalf("groups = %s", body)
	}
	for _, bad := range []any{
		[]map[string]any{{"name": "A", "to": []string{"nope"}}},
		[]map[string]any{{"name": "A", "to": []string{"a@x.com"}}, {"name": "a", "to": []string{"b@x.com"}}},
		[]map[string]any{{"name": "", "to": []string{"a@x.com"}}},
	} {
		if res, _ := do(t, ts, "PUT", "/api/v1/email-groups", map[string]any{"groups": bad}); res.StatusCode != 400 {
			t.Errorf("%v: status %d", bad, res.StatusCode)
		}
	}
}

func TestBackupRestore(t *testing.T) {
	s := newCameraAPI(t)
	dir := t.TempDir()
	// The server's own data directory, with a key and certificate.
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	os.WriteFile(filepath.Join(dir, "server.crt"), []byte("CERT"), 0o600)
	s.Store, s.DataDir = st, dir
	restarted := make(chan struct{})
	s.Restart = func() { close(restarted) }
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})

	if res, _ := do(t, ts, "POST", "/api/v1/backup", map[string]string{"passphrase": "short"}); res.StatusCode != 400 {
		t.Fatalf("short passphrase: %d", res.StatusCode)
	}
	res, file := do(t, ts, "POST", "/api/v1/backup", map[string]string{"passphrase": "correct horse"})
	if res.StatusCode != 200 || !bytes.HasPrefix(file, []byte("AMAXVMS-BACKUP-1")) || bytes.Contains(file, []byte("Gate")) {
		t.Fatalf("backup: %d, %d bytes", res.StatusCode, len(file))
	}

	upload := func(phrase, query string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", ts.URL+"/api/v1/restore"+query, bytes.NewReader(file))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Backup-Passphrase", base64.URLEncoding.EncodeToString([]byte(phrase)))
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	if res, body := upload("wrong phrase", ""); res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("wrong passphrase: %d %s", res.StatusCode, body)
	}
	if store.RestorePending(dir) {
		t.Fatal("a failed restore was staged")
	}
	res, body := upload("correct horse", "?restart=1")
	if res.StatusCode != 200 || !strings.Contains(string(body), `"cameras":1`) || !strings.Contains(string(body), `"restarting":true`) {
		t.Fatalf("restore: %d %s", res.StatusCode, body)
	}
	<-restarted

	// At the next start the backup's files replace the server's.
	st.Close()
	key, _ := os.ReadFile(filepath.Join(dir, "secret.key"))
	os.WriteFile(filepath.Join(dir, "secret.key"), make([]byte, 32), 0o600) // as if a new machine
	ok, err := store.ApplyRestore(dir)
	if err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "secret.key")); !bytes.Equal(after, key) {
		t.Fatal("the key was not restored")
	}
	re, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer re.Close()
	cams, err := re.Cameras(context.Background())
	if err != nil || len(cams) != 1 || cams[0].Name != "Gate" || cams[0].Password != "right" {
		t.Fatalf("restored cameras %+v %v", cams, err)
	}
	if olds, _ := filepath.Glob(filepath.Join(dir, "before-restore-*", "amaxvms.db")); len(olds) != 1 {
		t.Fatalf("the old database was not kept: %v", olds)
	}
}

// A camera whose encoder answered with an http:// stream address was
// saved as it was, and from then on the media server's configuration
// could not be written for any camera. Now such addresses are left out,
// and a camera with no usable stream is refused.
func TestCamerasNeedARecordableStream(t *testing.T) {
	s := newCameraAPI(t)
	s.Probe = func(_ context.Context, deviceURL, _, _ string) (onvif.DeviceInfo, []onvif.Profile, error) {
		profiles := []onvif.Profile{{Token: "p1", Name: "Main", StreamURI: "http://10.0.0.9/mjpeg"}}
		if !strings.Contains(deviceURL, "10.0.0.9") {
			profiles = append(profiles, onvif.Profile{Token: "p2", Name: "Sub", StreamURI: "rtsp://10.0.0.8/sub"})
		}
		return onvif.DeviceInfo{Manufacturer: "Acme", Model: "X"}, profiles, nil
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.9", "username": "admin", "password": "pw"})
	if res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "no video stream the server can record") {
		t.Fatalf("add with no usable stream: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.8", "username": "admin", "password": "pw"})
	var cam store.Camera
	json.Unmarshal(body, &cam)
	if res.StatusCode != http.StatusCreated || len(cam.Streams) != 1 || cam.Streams[0].RTSPURL != "rtsp://10.0.0.8/sub" {
		t.Fatalf("add with one usable stream: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "POST", "/api/v1/cameras/"+itoa(cam.ID)+"/replace", map[string]string{"address": "10.0.0.9", "username": "admin", "password": "pw"})
	if res.StatusCode != http.StatusBadGateway {
		t.Fatalf("replace with no usable stream: %d %s", res.StatusCode, body)
	}
	if saved, _ := s.Store.Camera(context.Background(), cam.ID); !strings.Contains(saved.DeviceURL, "10.0.0.8") {
		t.Errorf("the camera changed anyway: %+v", saved)
	}
}
