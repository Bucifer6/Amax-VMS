package onvif

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// lensCamera answers the calls the lens code makes, and keeps the
// requests that change something.
type lensCamera struct {
	mu    sync.Mutex
	focus string
	sets  []string
	srv   *httptest.Server
}

func newLensCamera(t *testing.T) *lensCamera {
	l := &lensCamera{focus: "AUTO"}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		l.mu.Lock()
		defer l.mu.Unlock()
		in := func(s string) bool { return strings.Contains(body, s) }
		var out string
		base := l.srv.URL
		switch {
		case in("GetCapabilities"):
			out = `<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Imaging><tt:XAddr>` + base + `/img</tt:XAddr></tt:Imaging><tt:Media><tt:XAddr>` + base + `/media</tt:XAddr></tt:Media></tds:Capabilities></tds:GetCapabilitiesResponse>`
		case in("GetServiceCapabilities"):
			out = `<tds:GetServiceCapabilitiesResponse><tds:Capabilities><tds:Misc AuxiliaryCommands="tt:Wiper|On tt:IRLamp|Auto tt:IRLamp|On tt:IRLamp|Off"/></tds:Capabilities></tds:GetServiceCapabilitiesResponse>`
		case in("GetVideoSourceConfigurationOptions"):
			out = `<trt:GetVideoSourceConfigurationOptionsResponse><trt:Options><tt:Extension><tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>90 180 270</tt:Items></tt:DegreeList></tt:Rotate></tt:Extension></trt:Options></trt:GetVideoSourceConfigurationOptionsResponse>`
		case in("GetVideoSourceConfigurations"):
			out = `<trt:GetVideoSourceConfigurationsResponse><trt:Configurations token="vsc"><tt:Name>Src</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/></trt:Configurations></trt:GetVideoSourceConfigurationsResponse>`
		case in("GetMoveOptions"):
			out = `<timg:GetMoveOptionsResponse><timg:MoveOptions><tt:Continuous><tt:Speed><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:Speed></tt:Continuous></timg:MoveOptions></timg:GetMoveOptionsResponse>`
		case in("GetImagingSettings"):
			out = `<timg:GetImagingSettingsResponse><timg:ImagingSettings><tt:Focus><tt:AutoFocusMode>` + l.focus + `</tt:AutoFocusMode></tt:Focus><tt:WhiteBalance><tt:Mode>AUTO</tt:Mode></tt:WhiteBalance><tt:Extension><tt:ImageStabilization><tt:Mode>OFF</tt:Mode></tt:ImageStabilization><tt:Extension><tt:Extension><tt:Defogging><tt:Mode>AUTO</tt:Mode></tt:Defogging><tt:NoiseReduction><tt:Level>0.5</tt:Level></tt:NoiseReduction></tt:Extension></tt:Extension></tt:Extension></timg:ImagingSettings></timg:GetImagingSettingsResponse>`
		case in("timg:GetOptions"):
			out = `<timg:GetOptionsResponse><timg:ImagingOptions><tt:Focus><tt:AutoFocusModes>AUTO</tt:AutoFocusModes><tt:AutoFocusModes>MANUAL</tt:AutoFocusModes></tt:Focus><tt:WhiteBalance><tt:Mode>AUTO</tt:Mode><tt:Mode>MANUAL</tt:Mode></tt:WhiteBalance><tt:Extension><tt:ImageStabilization><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode></tt:ImageStabilization><tt:Extension><tt:Extension><tt:DefoggingOptions><tt:Mode>OFF</tt:Mode><tt:Mode>AUTO</tt:Mode></tt:DefoggingOptions><tt:NoiseReductionOptions><tt:Level>true</tt:Level></tt:NoiseReductionOptions></tt:Extension></tt:Extension></tt:Extension></timg:ImagingOptions></timg:GetOptionsResponse>`
		case in("SetImagingSettings"):
			if i := strings.Index(body, "<tt:AutoFocusMode>"); i >= 0 {
				l.focus = body[i+len("<tt:AutoFocusMode>") : i+len("<tt:AutoFocusMode>")+strings.Index(body[i+len("<tt:AutoFocusMode>"):], "<")]
			}
			fallthrough
		case in("<timg:Move>"), in("<timg:Stop>"), in("SetVideoSourceConfiguration"), in("SendAuxiliaryCommand"):
			i := strings.Index(body, "<s:Body>")
			l.sets = append(l.sets, strings.TrimSuffix(body[i+len("<s:Body>"):], "</s:Body></s:Envelope>"))
			out = `<x/>`
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		io.WriteString(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema" xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl"><env:Body>`+out+`</env:Body></env:Envelope>`)
	}))
	t.Cleanup(l.srv.Close)
	return l
}

func TestLens(t *testing.T) {
	cam := newLensCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "pw")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	l := c.Lens(ctx, "VS1")
	want := Lens{FocusMove: "continuous", FocusAuto: true, Rotate: "OFF", RotateModes: []string{"OFF", "ON"}, Degrees: []int{90, 180, 270}, IRLamp: []string{"On", "Off", "Auto"}}
	if !reflect.DeepEqual(l, want) {
		t.Errorf("lens = %+v", l)
	}
	p, o, err := c.Picture(ctx, "VS1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Focus != "AUTO" || p.WhiteBalance != "AUTO" || p.Stabilization != "OFF" || p.Defog != "AUTO" || p.NoiseReduction == nil || *p.NoiseReduction != 0.5 {
		t.Errorf("picture = %+v", p)
	}
	if len(o.Focus) != 2 || len(o.Stabilization) != 2 || len(o.Defog) != 2 || o.NoiseReduction == nil {
		t.Errorf("options = %+v", o)
	}

	// Moving the focus by hand turns auto focus off first.
	if err := c.FocusMove(ctx, "VS1", -1); err != nil {
		t.Fatal(err)
	}
	if err := c.FocusStop(ctx, "VS1"); err != nil {
		t.Fatal(err)
	}
	if err := c.FocusOnce(ctx, "VS1", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := c.SetOrientation(ctx, "ON", 180); err != nil {
		t.Fatal(err)
	}
	if err := c.SetIRLamp(ctx, "auto"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPicture(ctx, "VS1", Picture{Defog: "OFF", Stabilization: "ON", NoiseReduction: f64(0.3)}); err != nil {
		t.Fatal(err)
	}
	wantSets := []string{
		`<timg:SetImagingSettings><timg:VideoSourceToken>VS1</timg:VideoSourceToken><timg:ImagingSettings><tt:Focus><tt:AutoFocusMode>MANUAL</tt:AutoFocusMode></tt:Focus></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`,
		`<timg:Move><timg:VideoSourceToken>VS1</timg:VideoSourceToken><timg:Focus><tt:Continuous><tt:Speed>-0.5</tt:Speed></tt:Continuous></timg:Focus></timg:Move>`,
		`<timg:Stop><timg:VideoSourceToken>VS1</timg:VideoSourceToken></timg:Stop>`,
		`<timg:SetImagingSettings><timg:VideoSourceToken>VS1</timg:VideoSourceToken><timg:ImagingSettings><tt:Focus><tt:AutoFocusMode>AUTO</tt:AutoFocusMode></tt:Focus></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`,
		`<timg:SetImagingSettings><timg:VideoSourceToken>VS1</timg:VideoSourceToken><timg:ImagingSettings><tt:Focus><tt:AutoFocusMode>MANUAL</tt:AutoFocusMode></tt:Focus></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`,
		`<trt:SetVideoSourceConfiguration><trt:Configuration token="vsc"><tt:Name>Src</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/><tt:Extension><tt:Rotate><tt:Mode>ON</tt:Mode><tt:Degree>180</tt:Degree></tt:Rotate></tt:Extension></trt:Configuration><trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoSourceConfiguration>`,
		`<tds:SendAuxiliaryCommand><tds:AuxiliaryCommand>tt:IRLamp|Auto</tds:AuxiliaryCommand></tds:SendAuxiliaryCommand>`,
		`<timg:SetImagingSettings><timg:VideoSourceToken>VS1</timg:VideoSourceToken><timg:ImagingSettings><tt:Extension><tt:ImageStabilization><tt:Mode>ON</tt:Mode></tt:ImageStabilization><tt:Extension><tt:Extension><tt:Defogging><tt:Mode>OFF</tt:Mode></tt:Defogging><tt:NoiseReduction><tt:Level>0.3</tt:Level></tt:NoiseReduction></tt:Extension></tt:Extension></tt:Extension></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`,
	}
	if !reflect.DeepEqual(cam.sets, wantSets) {
		for i, s := range cam.sets {
			t.Errorf("set %d = %s", i, s)
		}
	}
}

func TestIRLampStates(t *testing.T) {
	if got := irLampStates([]string{"IRLamp|off", "tt:Wiper|On"}); !reflect.DeepEqual(got, []string{"Off"}) {
		t.Errorf("states = %v", got)
	}
	if got := irLampStates(nil); got != nil {
		t.Errorf("states = %v", got)
	}
}
