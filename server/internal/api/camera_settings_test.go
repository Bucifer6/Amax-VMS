package api

import (
	"context"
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

type fakeSettings struct {
	picture onvif.Picture
	set     []string
	noImg   bool
}

func (f *fakeSettings) Picture(context.Context, store.Camera) (onvif.Picture, onvif.PictureOptions, error) {
	if f.noImg {
		return onvif.Picture{}, onvif.PictureOptions{}, onvif.ErrNoImaging
	}
	r := &onvif.Range{Min: 0, Max: 100}
	return f.picture, onvif.PictureOptions{Brightness: r, Contrast: r, IRCut: []string{"ON", "OFF", "AUTO"}}, nil
}

func (f *fakeSettings) SetPicture(_ context.Context, _ store.Camera, p onvif.Picture) error {
	f.set = append(f.set, fmt.Sprintf("picture %v %s", *p.Brightness, p.IRCut))
	return nil
}

func (f *fakeSettings) Encoders(context.Context, store.Camera) ([]onvif.Encoder, error) {
	return []onvif.Encoder{{
		Token: "v1", Profile: "p1", Name: "Primary", Encoding: "H264", Width: 2048, Height: 1536, FrameRate: 20, Bitrate: 4000,
		Options: onvif.EncoderOptions{
			Sizes:     []onvif.Size{{Width: 2048, Height: 1536}, {Width: 1280, Height: 960}},
			FrameRate: &onvif.Range{Min: 1, Max: 30},
		},
	}}, nil
}

func (f *fakeSettings) SetEncoder(_ context.Context, _ store.Camera, token string, ch onvif.EncoderChange) error {
	f.set = append(f.set, fmt.Sprintf("stream %s %dx%d %d", token, ch.Width, ch.Height, ch.FrameRate))
	return nil
}

func TestCameraSettings(t *testing.T) {
	s := newCameraAPI(t)
	fs := &fakeSettings{picture: onvif.Picture{IRCut: "AUTO"}}
	s.Settings = fs
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9:8080/onvif/device_service",
		Streams: []store.Stream{{ProfileToken: "p1", Name: "Primary", Width: 2048, Height: 1536, FrameRate: 20}}}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/v1/cameras/%d/settings", c.ID)
	res, body := doAs(t, ts, token, "GET", base, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"web_page":"http://10.0.0.9:8080/"`) ||
		!strings.Contains(string(body), `"ir_cut":"AUTO"`) || !strings.Contains(string(body), `"token":"v1"`) {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}

	if res, body := doAs(t, ts, token, "PUT", base+"/picture", map[string]any{"brightness": 70, "ir_cut": "OFF"}); res.StatusCode != http.StatusOK {
		t.Errorf("picture: %d %s", res.StatusCode, body)
	}
	for _, b := range []map[string]any{{"brightness": 170}, {"ir_cut": "MAYBE"}, {"sharpness": 10}} {
		if res, _ := doAs(t, ts, token, "PUT", base+"/picture", b); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad picture %v: %d", b, res.StatusCode)
		}
	}
	if res, body := doAs(t, ts, token, "PUT", base+"/streams/v1", map[string]any{"width": 1280, "height": 960, "frame_rate": 12}); res.StatusCode != http.StatusOK {
		t.Errorf("stream: %d %s", res.StatusCode, body)
	}
	for _, b := range []map[string]any{{"width": 999, "height": 1}, {"frame_rate": 60}, {"width": 1280}} {
		if res, _ := doAs(t, ts, token, "PUT", base+"/streams/v1", b); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad stream %v: %d", b, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, token, "PUT", base+"/streams/nope", map[string]any{"frame_rate": 10}); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown stream: %d", res.StatusCode)
	}
	if got := strings.Join(fs.set, ","); got != "picture 70 OFF,stream v1 1280x960 12" {
		t.Errorf("set = %s", got)
	}
	got, err := s.Store.Camera(context.Background(), c.ID)
	if err != nil || got.Streams[0].Width != 1280 || got.Streams[0].FrameRate != 12 {
		t.Errorf("stream not recorded: %+v %v", got.Streams, err)
	}

	// No imaging service: the picture part says so, streams still come.
	fs.noImg = true
	if _, body := doAs(t, ts, token, "GET", base, nil); !strings.Contains(string(body), "web page") || !strings.Contains(string(body), `"streams"`) {
		t.Errorf("no imaging: %s", body)
	}

	// Only admins.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	if res, _ := doAs(t, ts, op, "GET", base, nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator read settings: %d", res.StatusCode)
	}
}

func TestCheckEncoderQuality(t *testing.T) {
	o := onvif.EncoderOptions{Quality: &onvif.Range{Min: 1, Max: 10}}
	q := func(v float64) *float64 { return &v }
	if msg := checkEncoderChange(onvif.EncoderChange{Quality: q(6)}, o); msg != "" {
		t.Fatal(msg)
	}
	if msg := checkEncoderChange(onvif.EncoderChange{Quality: q(11)}, o); msg == "" {
		t.Fatal("quality above the camera's range accepted")
	}
}

// fakeLens is a camera with a motorised lens, rotation and an IR lamp.
type fakeLens struct {
	fakeSettings
	mu sync.Mutex
}

func (f *fakeLens) Lens(context.Context, store.Camera) (onvif.Lens, error) {
	return onvif.Lens{FocusMove: "continuous", FocusAuto: true, Rotate: "OFF", RotateModes: []string{"OFF", "ON"},
		Degrees: []int{180}, IRLamp: []string{"On", "Off", "Auto"}}, nil
}

func (f *fakeLens) Focus(_ context.Context, _ store.Camera, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set = append(f.set, "focus "+action)
	return nil
}

func (f *fakeLens) actions() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.set, ",")
}

// A focus move ran until the app sent stop, so an app that lost its
// connection left the lens running to its end and the camera recording
// blurred video. Now the server stops it unless another move renews it.
func TestFocusMoveStopsByItself(t *testing.T) {
	defer func(d time.Duration) { FocusMoveTimeout = d }(FocusMoveTimeout)
	FocusMoveTimeout = 100 * time.Millisecond
	s := newCameraAPI(t)
	fl := &fakeLens{}
	s.Settings = fl
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	s.Store.AddCamera(context.Background(), &c)
	focus := fmt.Sprintf("/api/v1/cameras/%d/settings/focus", c.ID)

	doAs(t, ts, token, "POST", focus, map[string]any{"action": "near"})
	time.Sleep(FocusMoveTimeout / 2)
	doAs(t, ts, token, "POST", focus, map[string]any{"action": "near"}) // still held
	time.Sleep(FocusMoveTimeout * 3 / 4)
	if got := fl.actions(); got != "focus near,focus near" {
		t.Fatalf("stopped while still held: %s", got)
	}
	time.Sleep(FocusMoveTimeout)
	if got := fl.actions(); got != "focus near,focus near,focus stop" {
		t.Fatalf("the move was not stopped: %s", got)
	}

	// The app's own stop leaves nothing for the server to do.
	doAs(t, ts, token, "POST", focus, map[string]any{"action": "far"})
	doAs(t, ts, token, "POST", focus, map[string]any{"action": "stop"})
	time.Sleep(2 * FocusMoveTimeout)
	if got := fl.actions(); got != "focus near,focus near,focus stop,focus far,focus stop" {
		t.Errorf("after the app stopped: %s", got)
	}
}

func (f *fakeLens) SetOrientation(_ context.Context, _ store.Camera, mode string, degree int) error {
	f.set = append(f.set, fmt.Sprintf("rotate %s %d", mode, degree))
	return nil
}

func (f *fakeLens) SetIRLamp(_ context.Context, _ store.Camera, state string) error {
	f.set = append(f.set, "ir "+state)
	return nil
}

func TestCameraLens(t *testing.T) {
	s := newCameraAPI(t)
	fl := &fakeLens{fakeSettings: fakeSettings{picture: onvif.Picture{IRCut: "AUTO"}}}
	s.Settings = fl
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/v1/cameras/%d/settings", c.ID)
	if _, body := doAs(t, ts, token, "GET", base, nil); !strings.Contains(string(body), `"focus_move":"continuous"`) ||
		!strings.Contains(string(body), `"ir_lamp":["On","Off","Auto"]`) {
		t.Fatalf("get: %s", body)
	}
	for _, a := range []string{"near", "stop", "auto"} {
		if res, body := doAs(t, ts, token, "POST", base+"/focus", map[string]any{"action": a}); res.StatusCode != http.StatusOK {
			t.Errorf("focus %s: %d %s", a, res.StatusCode, body)
		}
	}
	if res, body := doAs(t, ts, token, "PUT", base+"/orientation", map[string]any{"rotate": "ON", "degree": 180}); res.StatusCode != http.StatusOK {
		t.Errorf("rotate: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PUT", base+"/ir-lamp", map[string]any{"state": "Auto"}); res.StatusCode != http.StatusOK {
		t.Errorf("ir: %d %s", res.StatusCode, body)
	}
	bad := []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/focus", map[string]any{"action": "spin"}},
		{"POST", "/focus", map[string]any{}},
		{"PUT", "/orientation", map[string]any{"rotate": "ON", "degree": 90}},
		{"PUT", "/orientation", map[string]any{"rotate": "AUTO"}},
		{"PUT", "/ir-lamp", map[string]any{"state": "Bright"}},
	}
	for _, b := range bad {
		if res, _ := doAs(t, ts, token, b.method, base+b.path, b.body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s %v: %d", b.method, b.path, b.body, res.StatusCode)
		}
	}
	if got := strings.Join(fl.set, ","); got != "focus near,focus stop,focus auto,rotate ON 180,ir Auto" {
		t.Errorf("set = %s", got)
	}

	// Without lens control the endpoints say so.
	s.Settings = &fakeSettings{}
	if res, _ := doAs(t, ts, token, "POST", base+"/focus", map[string]any{"action": "near"}); res.StatusCode != http.StatusConflict {
		t.Errorf("no lens: %d", res.StatusCode)
	}
}
