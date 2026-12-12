package onvif

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

const fovNodes = `<tptz:GetNodesResponse xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"><tptz:PTZNode token="n1"><tt:SupportedPTZSpaces>` +
	`<tt:RelativePanTiltTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationGenericSpace</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange><tt:YRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:YRange></tt:RelativePanTiltTranslationSpace>` +
	`<tt:RelativePanTiltTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationSpaceFov</tt:URI><tt:XRange><tt:Min>-100</tt:Min><tt:Max>100</tt:Max></tt:XRange><tt:YRange><tt:Min>-INF</tt:Min><tt:Max>INF</tt:Max></tt:YRange></tt:RelativePanTiltTranslationSpace>` +
	`<tt:RelativeZoomTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/ZoomSpaces/TranslationGenericSpace</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange></tt:RelativeZoomTranslationSpace>` +
	`</tt:SupportedPTZSpaces></tptz:PTZNode></tptz:GetNodesResponse>`

func connectPTZ(t *testing.T, cam *fakeCamera) (*Client, string) {
	t.Helper()
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	prof, err := c.PTZProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cam.ptzCalls = nil
	return c, prof
}

func TestAimZoom(t *testing.T) {
	for _, tc := range []struct {
		a    Aim
		want float64
	}{
		{Aim{X: 0.5, Y: 0.5}, 1},
		{Aim{W: 0.25, H: 0.1}, 4},
		{Aim{W: 0.001, H: 0.001}, maxAimZoom},
		{Aim{W: 1, H: 1}, 1},
	} {
		if got := tc.a.Zoom(); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%+v zoom = %g, want %g", tc.a, got, tc.want)
		}
	}
}

func TestPointFOV(t *testing.T) {
	cam := newFakeCamera(t)
	cam.ptz = true
	cam.nodes = fovNodes
	c, prof := connectPTZ(t, cam)
	ctx := context.Background()
	sp, err := c.Spaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sp.FOVPanTilt != "http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationSpaceFov" || sp.FOVX != (SpaceRange{-100, 100}) || sp.FOVY != (SpaceRange{-1, 1}) || !sp.GenericZoom || sp.FOVZoom != "" {
		t.Fatalf("spaces = %+v", sp)
	}
	cam.ptzCalls = nil
	// A click at three quarters across, a quarter down: right and up.
	if err := c.PointFOV(ctx, prof, sp, Aim{X: 0.75, Y: 0.25}); err != nil {
		t.Fatal(err)
	}
	want := `<tptz:RelativeMove><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:Translation><tt:PanTilt x="50.0000" y="0.5000" space="http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationSpaceFov"/></tptz:Translation></tptz:RelativeMove>`
	if len(cam.ptzCalls) != 1 || cam.ptzCalls[0] != want {
		t.Fatalf("calls = %q", cam.ptzCalls)
	}
	// A box a fifth of the picture wide zooms in by log(5)/log(20).
	cam.ptzCalls = nil
	if err := c.PointFOV(ctx, prof, sp, Aim{X: 0.5, Y: 0.5, W: 0.2, H: 0.1}); err != nil {
		t.Fatal(err)
	}
	if len(cam.ptzCalls) != 1 || !strings.Contains(cam.ptzCalls[0], `<tt:PanTilt x="0.0000" y="0.0000"`) || !strings.Contains(cam.ptzCalls[0], `<tt:Zoom x="0.5372"/>`) {
		t.Fatalf("box calls = %q", cam.ptzCalls)
	}
	cam.ptzCalls = nil
	if err := c.PointFOV(ctx, prof, sp, Aim{X: 0.5, Y: 0.5, W: 0.2, H: 0.1, Out: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cam.ptzCalls[0], `<tt:Zoom x="-0.5372"/>`) {
		t.Fatalf("zoom out = %q", cam.ptzCalls)
	}
}

func TestPointFOVZoomRatio(t *testing.T) {
	sp := PTZSpaces{FOVPanTilt: "fov", FOVX: SpaceRange{-1, 1}, FOVY: SpaceRange{-1, 1}, FOVZoom: "zfov", FOVZoomRange: SpaceRange{0.01, 100}}
	c := &Client{}
	ok, space, z := c.zoomStep(sp, Aim{W: 0.25, H: 0.25})
	if !ok || space != "zfov" || z != 0.25 {
		t.Fatalf("zoom in = %v %q %g", ok, space, z)
	}
	if _, _, z = c.zoomStep(sp, Aim{W: 0.25, H: 0.25, Out: true}); z != 4 {
		t.Fatalf("zoom out = %g", z)
	}
	// A field-of-view zoom space with a signed range isn't a ratio: no zoom.
	sp.FOVZoomRange = SpaceRange{-1, 1}
	if ok, _, _ = c.zoomStep(sp, Aim{W: 0.25, H: 0.25}); ok {
		t.Fatal("signed field-of-view zoom range used as a ratio")
	}
}

func TestPointEstimate(t *testing.T) {
	cam := newFakeCamera(t)
	cam.ptz = true
	c, prof := connectPTZ(t, cam)
	ctx := context.Background()
	sp, err := c.Spaces(ctx)
	if err == nil {
		t.Fatalf("spaces from a camera without GetNodes = %+v", sp)
	}
	cam.ptzCalls = nil
	// At wide angle (zoom 0) the view is 60 degrees across: a click at the
	// right edge turns 30 degrees, 30/180 of a generic unit.
	if err := c.PointEstimate(ctx, prof, PTZSpaces{GenericZoom: true}, Aim{X: 1, Y: 0.5, Aspect: 16.0 / 9}); err != nil {
		t.Fatal(err)
	}
	if len(cam.ptzCalls) != 2 || !strings.Contains(cam.ptzCalls[0], "GetStatus") ||
		cam.ptzCalls[1] != `<tptz:RelativeMove><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:Translation><tt:PanTilt x="0.1667" y="0.0000"/></tptz:Translation></tptz:RelativeMove>` {
		t.Fatalf("calls = %q", cam.ptzCalls)
	}
}

func TestPointHikvision(t *testing.T) {
	cam := newFakeCamera(t)
	cam.ptz = true
	var puts []string
	cam.isapi = func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Digest ") {
			w.Header().Set("WWW-Authenticate", `Digest realm="IP Camera", qop="auth", nonce="abc"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(auth, `username="admin"`) || !strings.Contains(auth, `uri="`+r.URL.Path+`"`) {
			t.Errorf("auth = %s", auth)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/ISAPI/PTZCtrl/channels/1/capabilities":
			io.WriteString(w, `<?xml version="1.0"?><PTZChanelCap version="2.0" xmlns="http://www.hikvision.com/ver20/XMLSchema"><isSupportPosition3D>true</isSupportPosition3D></PTZChanelCap>`)
		case r.Method == http.MethodPut && r.URL.Path == "/ISAPI/PTZCtrl/channels/1/position3D":
			b, _ := io.ReadAll(r.Body)
			puts = append(puts, string(b))
			io.WriteString(w, `<ResponseStatus><statusCode>1</statusCode><statusString>OK</statusString></ResponseStatus>`)
		default:
			http.NotFound(w, r)
		}
	}
	c, _ := connectPTZ(t, cam)
	ctx := context.Background()
	ok, err := c.HikvisionHas3D(ctx)
	if err != nil || !ok {
		t.Fatalf("Has3D = %v, %v", ok, err)
	}
	if err := c.PointHikvision(ctx, Aim{X: 0.25, Y: 0.25}); err != nil {
		t.Fatal(err)
	}
	if err := c.PointHikvision(ctx, Aim{X: 0.5, Y: 0.5, W: 0.2, H: 0.2}); err != nil {
		t.Fatal(err)
	}
	if err := c.PointHikvision(ctx, Aim{X: 0.5, Y: 0.5, W: 0.2, H: 0.2, Out: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		// Y runs up from the bottom: a quarter down is 191.
		`<StartPoint><positionX>64</positionX><positionY>191</positionY></StartPoint><EndPoint><positionX>64</positionX><positionY>191</positionY></EndPoint>`,
		`<StartPoint><positionX>102</positionX><positionY>153</positionY></StartPoint><EndPoint><positionX>153</positionX><positionY>102</positionY></EndPoint>`,
		`<StartPoint><positionX>153</positionX><positionY>102</positionY></StartPoint><EndPoint><positionX>102</positionX><positionY>153</positionY></EndPoint>`,
	}
	if len(puts) != len(want) {
		t.Fatalf("puts = %q", puts)
	}
	for i := range want {
		if !strings.Contains(puts[i], want[i]) {
			t.Errorf("put %d = %s\nwant %s", i, puts[i], want[i])
		}
	}

	// A camera without ISAPI says no, without an error.
	cam.isapi = nil
	if ok, err := c.HikvisionHas3D(ctx); ok || err != nil {
		t.Fatalf("no ISAPI: %v %v", ok, err)
	}
}
