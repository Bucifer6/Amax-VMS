package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

// rotLens is a camera lens with the rotation a test gives, or fail when
// the camera can't be read.
type rotLens struct {
	fakeLens
	lens onvif.Lens
	fail error
}

func (f *rotLens) Lens(context.Context, store.Camera) (onvif.Lens, error) {
	if f.fail != nil {
		return onvif.Lens{}, f.fail
	}
	return f.lens, nil
}

// The rotation offered is what the ONVIF layer made of the camera's
// answer: 180 for ON without angles, AUTO when the camera offers it. Mode
// may come in any case.
func TestCameraRotationChecks(t *testing.T) {
	// No reads of the stream sizes left waiting after the test.
	defer func(w []time.Duration) { TurnRereadWaits = w }(TurnRereadWaits)
	TurnRereadWaits = nil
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

// A camera that can't be read at all still sends a lens, whose rotation
// says it could not be read, so the app doesn't say the camera has none.
func TestCameraLensUnreadable(t *testing.T) {
	s := newCameraAPI(t)
	s.Settings = &rotLens{fail: fmt.Errorf("connect: %w", context.DeadlineExceeded)}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	_, b := doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/cameras/%d/settings", c.ID), nil)
	var got struct {
		Lens *struct {
			RotateModes   []string `json:"rotate_modes"`
			RotateProblem *string  `json:"rotate_problem"`
		} `json:"lens"`
	}
	if err := json.Unmarshal(b, &got); err != nil || got.Lens == nil || got.Lens.RotateProblem == nil {
		t.Fatalf("no lens: %s", b)
	}
	if p := *got.Lens.RotateProblem; p != "Could not read the camera's rotation: the camera did not answer in time." || got.Lens.RotateModes != nil {
		t.Errorf("lens: %s", b)
	}
}

// turningCamera turns its picture over ONVIF and, turned a quarter, swaps
// its streams' width and height, as cameras do. One that restarts to
// turn doesn't answer for its first reads afterwards.
type turningCamera struct {
	fakeLens
	lock      sync.Mutex
	lens      onvif.Lens
	sizes     map[string]onvif.Size
	reads     int
	away      int  // reads left that the restarting camera doesn't answer
	noReshape bool // keeps its sizes whatever the turn, as a few cameras do
}

func (f *turningCamera) Lens(context.Context, store.Camera) (onvif.Lens, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	return f.lens, nil
}

func (f *turningCamera) SetOrientation(_ context.Context, _ store.Camera, mode string, degree int) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	angle := func(mode string, degree int) int {
		if mode == "ON" {
			return degree
		}
		return 0
	}
	if (angle(f.lens.Rotate, f.lens.Degree)/90)%2 != (angle(mode, degree)/90)%2 && !f.noReshape {
		for p, sz := range f.sizes {
			f.sizes[p] = onvif.Size{Width: sz.Height, Height: sz.Width}
		}
	}
	f.lens.Rotate, f.lens.Degree = mode, degree
	if f.lens.RotateReboot {
		f.away = 1
	}
	return nil
}

func (f *turningCamera) Encoders(context.Context, store.Camera) ([]onvif.Encoder, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.reads++
	if f.away > 0 {
		f.away--
		return nil, context.DeadlineExceeded
	}
	return []onvif.Encoder{
		{Token: "v1", Profile: "p1", Width: f.sizes["p1"].Width, Height: f.sizes["p1"].Height},
		{Token: "v2", Profile: "p2", Width: f.sizes["p2"].Width, Height: f.sizes["p2"].Height},
	}, nil
}

func (f *turningCamera) readCount() int {
	f.lock.Lock()
	defer f.lock.Unlock()
	return f.reads
}

// Turning a camera's picture a quarter swaps its width and height. The
// apps place privacy covers, detection boxes and click to centre by the
// stream sizes the server keeps, so the server reads them again and tells
// open apps: at once, or once a camera that restarts to turn is back.
func TestCameraRotationRereadsStreamSizes(t *testing.T) {
	defer func(w []time.Duration) { TurnRereadWaits = w }(TurnRereadWaits)
	TurnRereadWaits = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 10 * time.Millisecond}
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	fc := &turningCamera{
		lens:  onvif.Lens{Rotate: "OFF", RotateModes: []string{"OFF", "ON", "AUTO"}, Degrees: []int{90, 180, 270}},
		sizes: map[string]onvif.Size{"p1": {Width: 1920, Height: 1080}, "p2": {Width: 640, Height: 360}},
	}
	s.Settings = fc
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service", Streams: []store.Stream{
		{ProfileToken: "p1", Name: "Primary", Width: 1920, Height: 1080, FrameRate: 25, BitrateKbps: 4000},
		{ProfileToken: "p2", Name: "Secondary", Width: 640, Height: 360, FrameRate: 15, BitrateKbps: 512},
	}}
	if err := s.Store.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	orientation := fmt.Sprintf("/api/v1/cameras/%d/settings/orientation", c.ID)
	sizes := func() string {
		t.Helper()
		got, err := s.Store.Camera(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, st := range got.Streams {
			out = append(out, fmt.Sprintf("%s %dx%d %d fps %d kbps", st.ProfileToken, st.Width, st.Height, st.FrameRate, st.BitrateKbps))
		}
		return strings.Join(out, ", ")
	}
	turn := func(mode string, degree int) {
		t.Helper()
		if res, b := doAs(t, ts, token, "PUT", orientation, map[string]any{"rotate": mode, "degree": degree}); res.StatusCode != http.StatusOK {
			t.Fatalf("%s %d: %d %s", mode, degree, res.StatusCode, b)
		}
	}
	// No camera change told; the audit's own events don't count.
	quiet := func(what string) {
		t.Helper()
		for {
			select {
			case e := <-sub:
				if e.Type == events.CameraChanged {
					t.Errorf("%s: %+v", what, e)
				}
			default:
				return
			}
		}
	}
	upright := "p1 1920x1080 25 fps 4000 kbps, p2 640x360 15 fps 512 kbps"
	sideways := "p1 1080x1920 25 fps 4000 kbps, p2 360x640 15 fps 512 kbps"

	// A quarter turn: read at once, before the answer, and told.
	turn("ON", 90)
	if got := sizes(); got != sideways {
		t.Errorf("after 90: %s", got)
	}
	if e := turnEvent(t, sub, events.CameraChanged); e.CameraID != c.ID || e.Data["what"] != "rotation" || e.Data["name"] != "Gate" {
		t.Errorf("event: %+v", e)
	}
	// From one side to the other the shape stays: nothing is read.
	reads := fc.readCount()
	turn("ON", 270)
	if fc.readCount() != reads || sizes() != sideways {
		t.Errorf("270: %d reads, %s", fc.readCount()-reads, sizes())
	}
	quiet("270")
	turn("OFF", 0)
	if got := sizes(); got != upright {
		t.Errorf("after OFF: %s", got)
	}
	turnEvent(t, sub, events.CameraChanged)
	reads = fc.readCount()
	turn("ON", 180)
	if fc.readCount() != reads || sizes() != upright {
		t.Errorf("180: %d reads, %s", fc.readCount()-reads, sizes())
	}
	quiet("180")
	// Auto may turn it either way, so it is read; the same sizes change
	// nothing and tell nobody.
	turn("AUTO", 0)
	if fc.readCount() != reads+1 || sizes() != upright {
		t.Errorf("auto: %d reads, %s", fc.readCount()-reads, sizes())
	}
	quiet("auto")
	turn("OFF", 0)

	// A camera that restarts to turn is read once it is back, not at once.
	fc.lock.Lock()
	fc.lens.RotateReboot = true
	fc.lock.Unlock()
	reads = fc.readCount()
	turn("ON", 270)
	if got := sizes(); got != upright {
		t.Errorf("read before the camera was back: %s", got)
	}
	if e := turnEvent(t, sub, events.CameraChanged); e.Data["what"] != "rotation" {
		t.Errorf("event: %+v", e)
	}
	if got := sizes(); got != sideways {
		t.Errorf("after the restart: %s", got)
	}
	if n := fc.readCount() - reads; n != 2 {
		t.Errorf("%d reads, want one unanswered and one with the new sizes", n)
	}

	// One whose sizes never change is read until the waits run out.
	fc.lock.Lock()
	fc.noReshape = true
	fc.lock.Unlock()
	reads = fc.readCount()
	turn("OFF", 0)
	deadline := time.Now().Add(5 * time.Second)
	for fc.readCount()-reads < len(TurnRereadWaits) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := fc.readCount() - reads; n != len(TurnRereadWaits) {
		t.Errorf("%d reads, want %d", n, len(TurnRereadWaits))
	}
	if got := sizes(); got != sideways {
		t.Errorf("sizes the camera did not give: %s", got)
	}
	quiet("unchanged sizes")
}
