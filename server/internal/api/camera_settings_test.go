package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
