package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Turning a camera's picture in the apps: 0, 90, 180 or 270 degrees,
// admins only, audited, and told to open apps like any camera change. It
// loses no video, so it asks for no password and leaves the media alone.
func TestCameraTurn(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service",
		Streams: []store.Stream{{ProfileToken: "p1", Name: "Primary", Width: 1920, Height: 1080}}}
	if err := s.Store.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/turn", c.ID)

	// Every camera says how far it is turned, 0 until it is.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "op", "password": "operator password 1", "role": "operator"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "vi", "password": "viewer password 1", "role": "viewer"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "ad", "password": "admin password 1", "role": "admin"})
	op, viewer, admin := loginAs(t, ts, "op", "operator password 1"), loginAs(t, ts, "vi", "viewer password 1"), loginAs(t, ts, "ad", "admin password 1")
	for _, tok := range []string{token, viewer} {
		if _, b := doAs(t, ts, tok, "GET", "/api/v1/cameras", nil); !strings.Contains(string(b), `"turn":0`) {
			t.Fatalf("list: %s", b)
		}
	}

	// It asks for no password, even long after signing in.
	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0
	from := 0
	for _, turn := range []int{90, 180, 270, 0} {
		res, b := doAs(t, ts, admin, "PUT", path, map[string]any{"turn": turn})
		var got store.Camera
		if res.StatusCode != http.StatusOK || json.Unmarshal(b, &got) != nil || got.Turn != turn || got.ID != c.ID || got.Name != "Gate" {
			t.Fatalf("turn %d: %d %s", turn, res.StatusCode, b)
		}
		log, _ := s.Store.AuditLog(ctx, 1)
		if want := fmt.Sprintf("camera %d %d° to %d°", c.ID, from, turn); len(log) != 1 || log[0].Action != "camera.turn" || log[0].Target != want || log[0].Actor != "ad" {
			t.Errorf("audit: %+v, want %s", log, want)
		}
		e := turnEvent(t, sub, events.CameraChanged)
		if e.CameraID != c.ID || e.Data["what"] != "turn" || e.Data["turn"] != turn || e.Data["name"] != "Gate" {
			t.Errorf("event: %+v", e)
		}
		from = turn
	}
	doAs(t, ts, admin, "PUT", path, map[string]any{"turn": 270})
	turnEvent(t, sub, events.CameraChanged)
	if _, b := doAs(t, ts, viewer, "GET", fmt.Sprintf("/api/v1/cameras/%d", c.ID), nil); !strings.Contains(string(b), `"turn":270`) {
		t.Errorf("viewer's camera: %s", b)
	}

	for name, body := range map[string]any{
		"45":       map[string]any{"turn": 45},
		"360":      map[string]any{"turn": 360},
		"-90":      map[string]any{"turn": -90},
		"fraction": map[string]any{"turn": 90.5},
		"text":     map[string]any{"turn": "90"},
		"missing":  map[string]any{},
		"null":     map[string]any{"turn": nil},
	} {
		res, b := doAs(t, ts, admin, "PUT", path, body)
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), `"error":"turn must be 0, 90, 180 or 270"`) {
			t.Errorf("%s: %d %s", name, res.StatusCode, b)
		}
	}
	if res, _ := doAs(t, ts, admin, "PUT", "/api/v1/cameras/9999/turn", map[string]any{"turn": 90}); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown camera: %d", res.StatusCode)
	}
	for name, tok := range map[string]string{"operator": op, "viewer": viewer} {
		if res, _ := doAs(t, ts, tok, "PUT", path, map[string]any{"turn": 90}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if got, _ := s.Store.Camera(ctx, c.ID); got.Turn != 270 {
		t.Errorf("refused changes changed it: %d", got.Turn)
	}
	select {
	case e := <-sub:
		t.Errorf("refused change announced: %+v", e)
	default:
	}
}

// turnEvent returns the next event of a type, skipping others.
func turnEvent(t *testing.T, sub <-chan events.Event, typ string) events.Event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-sub:
			if e.Type == typ {
				return e
			}
		case <-timeout:
			t.Fatalf("no %s event", typ)
		}
	}
}

// rotLens is a camera lens with the rotation a test gives.
type rotLens struct {
	fakeLens
	lens onvif.Lens
}

func (f *rotLens) Lens(context.Context, store.Camera) (onvif.Lens, error) { return f.lens, nil }

// The rotation offered is what the ONVIF layer made of the camera's
// answer: 180 for ON without angles, AUTO when the camera offers it. Mode
// may come in any case.
func TestCameraRotationChecks(t *testing.T) {
	s := newCameraAPI(t)
	fl := &rotLens{lens: onvif.Lens{Rotate: "OFF", RotateModes: []string{"OFF", "ON", "AUTO"}, Degrees: []int{180}, RotateReboot: true}}
	s.Settings = fl
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/v1/cameras/%d/settings", c.ID)
	if _, b := doAs(t, ts, token, "GET", base, nil); !strings.Contains(string(b), `"degrees":[180],"rotate_reboot":true,"rotate_problem":""`) {
		t.Fatalf("get: %s", b)
	}
	for _, b := range []map[string]any{{"rotate": "ON", "degree": 180}, {"rotate": "AUTO"}, {"rotate": "auto"}, {"rotate": "OFF", "degree": 0}} {
		if res, body := doAs(t, ts, token, "PUT", base+"/orientation", b); res.StatusCode != http.StatusOK {
			t.Errorf("%v: %d %s", b, res.StatusCode, body)
		}
	}
	for _, b := range []map[string]any{{"rotate": "ON", "degree": 90}, {"rotate": "ON", "degree": 0}, {"rotate": "ON"}, {"rotate": ""}, {"rotate": "SIDEWAYS"}, {}} {
		if res, body := doAs(t, ts, token, "PUT", base+"/orientation", b); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s", b, res.StatusCode, body)
		}
	}
	if got := strings.Join(fl.set, ","); got != "rotate ON 180,rotate AUTO 0,rotate AUTO 0,rotate OFF 0" {
		t.Errorf("set = %s", got)
	}
	log, _ := s.Store.AuditLog(context.Background(), 1)
	if len(log) != 1 || log[0].Action != "camera.rotation" || log[0].Target != fmt.Sprintf("camera %d OFF 0", c.ID) {
		t.Errorf("audit: %+v", log)
	}

	// A camera that offers no rotation is refused; one whose rotation
	// can't be read says why.
	fl.lens = onvif.Lens{Rotate: "OFF", RotateProblem: onvif.RotationNotOffered}
	if res, body := doAs(t, ts, token, "PUT", base+"/orientation", map[string]any{"rotate": "OFF"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("not offered: %d %s", res.StatusCode, body)
	}
	fl.lens = onvif.Lens{RotateProblem: onvif.RotationUnreadable + "the camera did not answer in time."}
	res, body := doAs(t, ts, token, "PUT", base+"/orientation", map[string]any{"rotate": "OFF"})
	if res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), `"error":"Could not read the camera's rotation: the camera did not answer in time."`) {
		t.Errorf("unreadable: %d %s", res.StatusCode, body)
	}
	if got := strings.Join(fl.set, ","); got != "rotate ON 180,rotate AUTO 0,rotate AUTO 0,rotate OFF 0" {
		t.Errorf("refused rotations sent: %s", got)
	}
}
