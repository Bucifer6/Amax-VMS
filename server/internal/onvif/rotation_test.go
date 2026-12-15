package onvif

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// rotCamera answers the calls rotation makes, over Media 1 at /media and,
// when media2 is set, Media2 at /media2. An empty answer is a SOAP fault.
type rotCamera struct {
	m1Configs, m1Options string
	media2               bool
	m2Configs, m2Options string
	profiles             string

	mu   sync.Mutex
	sets []string // path and body of each SetVideoSourceConfiguration
	srv  *httptest.Server
}

const rotConfig = `<trt:Configurations token="vsc"><tt:Name>Src</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/></trt:Configurations>`

func rotOptions(rotate string) string {
	return `<tt:BoundsRange/><tt:VideoSourceTokensAvailable>VS1</tt:VideoSourceTokensAvailable><tt:Extension>` + rotate + `</tt:Extension>`
}

func (rc *rotCamera) start(t *testing.T) *Client {
	t.Helper()
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		in := func(s string) bool { return strings.Contains(body, s) }
		base := rc.srv.URL
		var out string
		ok := true
		answer := func(s string) { out, ok = s, s != "" }
		switch {
		case in("GetCapabilities"):
			answer(`<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Media><tt:XAddr>` + base + `/media</tt:XAddr></tt:Media></tds:Capabilities></tds:GetCapabilitiesResponse>`)
		case in("GetServices"):
			m2 := ""
			if rc.media2 {
				m2 = `<tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>http://elsewhere/media2</tds:XAddr></tds:Service>`
			}
			answer(`<tds:GetServicesResponse>` + m2 + `</tds:GetServicesResponse>`)
		case in("<trt:GetProfiles"):
			answer(`<trt:GetProfilesResponse>` + rc.profiles + `</trt:GetProfilesResponse>`)
		case in("<trt:GetVideoSourceConfigurations"):
			answer(wrap("trt:GetVideoSourceConfigurationsResponse", rc.m1Configs))
		case in("<trt:GetVideoSourceConfigurationOptions"):
			answer(wrap("trt:GetVideoSourceConfigurationOptionsResponse", wrap("trt:Options", rc.m1Options)))
		case in("<tr2:GetVideoSourceConfigurations"):
			answer(wrap("tr2:GetVideoSourceConfigurationsResponse", strings.ReplaceAll(rc.m2Configs, "trt:", "tr2:")))
		case in("<tr2:GetVideoSourceConfigurationOptions"):
			answer(wrap("tr2:GetVideoSourceConfigurationOptionsResponse", wrap("tr2:Options", rc.m2Options)))
		case in("SetVideoSourceConfiguration"):
			i := strings.Index(body, "<s:Body>")
			rc.mu.Lock()
			rc.sets = append(rc.sets, r.URL.Path+" "+strings.TrimSuffix(body[i+len("<s:Body>"):], "</s:Body></s:Envelope>"))
			rc.mu.Unlock()
			answer(`<trt:SetVideoSourceConfigurationResponse/>`)
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			out = `<env:Fault><env:Code><env:Value>env:Receiver</env:Value></env:Code><env:Reason><env:Text>Action not supported at http://10.1.1.1</env:Text></env:Reason></env:Fault>`
		}
		io.WriteString(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tr2="http://www.onvif.org/ver20/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>`+out+`</env:Body></env:Envelope>`)
	}))
	t.Cleanup(rc.srv.Close)
	c := NewClient(rc.srv.URL+"/onvif/device_service", "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

// wrap puts inner in an element, or answers a fault when inner is empty.
func wrap(el, inner string) string {
	if inner == "" {
		return ""
	}
	return "<" + el + ">" + inner + "</" + el + ">"
}

func (rc *rotCamera) lastSet(t *testing.T) string {
	t.Helper()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.sets) == 0 {
		t.Fatal("no rotation was sent")
	}
	return rc.sets[len(rc.sets)-1]
}

// The shapes cameras answer with: ONVIF's own repeated Items, one Items
// with every angle, ON without angles (half a turn), a restart to apply,
// AUTO, and only OFF.
func TestRotationOptions(t *testing.T) {
	for _, tc := range []struct {
		name, config, rotate string
		want                 Rotation
		lens                 Lens
	}{
		{
			name:   "repeated items",
			rotate: `<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>0</tt:Items><tt:Items>90</tt:Items><tt:Items>180</tt:Items><tt:Items>270</tt:Items></tt:DegreeList></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "ON"}, Degrees: []int{90, 180, 270}},
		},
		{
			name:   "one items",
			rotate: `<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items> 90 180  270 </tt:Items></tt:DegreeList></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "ON"}, Degrees: []int{90, 180, 270}},
		},
		{
			name:   "unsorted, repeated and out of range",
			rotate: `<tt:Rotate><tt:Mode>ON</tt:Mode><tt:Mode>OFF</tt:Mode><tt:DegreeList><tt:Items>270 90</tt:Items><tt:Items>90</tt:Items><tt:Items>x 360 -90 0</tt:Items></tt:DegreeList></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "ON"}, Degrees: []int{90, 270}},
		},
		{
			name:   "on without angles",
			config: `<tt:Extension><tt:Rotate><tt:Mode>ON</tt:Mode></tt:Rotate></tt:Extension>`,
			rotate: `<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode></tt:Rotate>`,
			want:   Rotation{Mode: "ON", Degree: 180, Modes: []string{"OFF", "ON"}, Degrees: []int{180}},
		},
		{
			name:   "restarts to apply",
			rotate: `<tt:Rotate Reboot="true"><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>180</tt:Items></tt:DegreeList></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "ON"}, Degrees: []int{180}, Reboot: true},
		},
		{
			name:   "restarts, said in the extension",
			rotate: `<tt:Rotate Reboot="false"><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>180</tt:Items></tt:DegreeList><tt:Extension Reboot="1"/></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "ON"}, Degrees: []int{180}, Reboot: true},
		},
		{
			name:   "auto",
			config: `<tt:Extension><tt:Rotate><tt:Mode>auto</tt:Mode><tt:Degree>90</tt:Degree></tt:Rotate></tt:Extension>`,
			rotate: `<tt:Rotate><tt:Mode>auto</tt:Mode><tt:Mode>ON</tt:Mode><tt:Mode>OFF</tt:Mode><tt:DegreeList><tt:Items>90</tt:Items><tt:Items>270</tt:Items></tt:DegreeList></tt:Rotate>`,
			want:   Rotation{Mode: "AUTO", Degree: 90, Modes: []string{"OFF", "ON", "AUTO"}, Degrees: []int{90, 270}},
		},
		{
			name:   "auto without on",
			rotate: `<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>AUTO</tt:Mode></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Modes: []string{"OFF", "AUTO"}},
		},
		{
			name:   "only off",
			rotate: `<tt:Rotate><tt:Mode>OFF</tt:Mode></tt:Rotate>`,
			want:   Rotation{Mode: "OFF", Problem: RotationNotOffered},
		},
		{
			name: "no rotate options",
			want: Rotation{Mode: "OFF", Problem: RotationNotOffered},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := strings.Replace(rotConfig, "</trt:Configurations>", tc.config+"</trt:Configurations>", 1)
			rc := &rotCamera{m1Configs: config, m1Options: rotOptions(tc.rotate)}
			c := rc.start(t)
			got, err := c.Orientation(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got.Mode != tc.want.Mode || got.Degree != tc.want.Degree || !reflect.DeepEqual(got.Modes, tc.want.Modes) ||
				!reflect.DeepEqual(got.Degrees, tc.want.Degrees) || got.Reboot != tc.want.Reboot || got.Problem != tc.want.Problem || got.Media2 {
				t.Errorf("rotation = %+v, want %+v", got, tc.want)
			}
			l := c.Lens(context.Background(), "VS1")
			if l.Rotate != tc.want.Mode || !reflect.DeepEqual(l.RotateModes, tc.want.Modes) || !reflect.DeepEqual(l.Degrees, tc.want.Degrees) ||
				l.RotateReboot != tc.want.Reboot || l.RotateProblem != tc.want.Problem || l.RotateError() != nil {
				t.Errorf("lens = %+v", l)
			}
		})
	}
}

// ON is half a turn: a camera that lists no angles is sent ON alone, and
// one that lists them always gets the angle, 180 included.
func TestSetRotationAngle(t *testing.T) {
	ctx := context.Background()
	noList := &rotCamera{m1Configs: rotConfig, m1Options: rotOptions(`<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode></tt:Rotate>`)}
	c := noList.start(t)
	if err := c.SetOrientation(ctx, "ON", 180); err != nil {
		t.Fatal(err)
	}
	want := `/media <trt:SetVideoSourceConfiguration><trt:Configuration token="vsc"><tt:Name>Src</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/><tt:Extension><tt:Rotate><tt:Mode>ON</tt:Mode></tt:Rotate></tt:Extension></trt:Configuration><trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoSourceConfiguration>`
	if got := noList.lastSet(t); got != want {
		t.Errorf("ON without a list:\n got %s\nwant %s", got, want)
	}
	for _, bad := range []struct {
		mode   string
		degree int
	}{{"ON", 90}, {"AUTO", 0}, {"SIDEWAYS", 0}} {
		if err := c.SetOrientation(ctx, bad.mode, bad.degree); err == nil {
			t.Errorf("%s %d was sent", bad.mode, bad.degree)
		}
	}

	listed := &rotCamera{m1Configs: rotConfig, m1Options: rotOptions(`<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:Mode>AUTO</tt:Mode><tt:DegreeList><tt:Items>180</tt:Items></tt:DegreeList></tt:Rotate>`)}
	c = listed.start(t)
	if err := c.SetOrientation(ctx, "on", 180); err != nil {
		t.Fatal(err)
	}
	if got := listed.lastSet(t); !strings.Contains(got, `<tt:Rotate><tt:Mode>ON</tt:Mode><tt:Degree>180</tt:Degree></tt:Rotate>`) {
		t.Errorf("ON with a list: %s", got)
	}
	if err := c.SetOrientation(ctx, "AUTO", 0); err != nil {
		t.Fatal(err)
	}
	if got := listed.lastSet(t); !strings.Contains(got, `<tt:Rotate><tt:Mode>AUTO</tt:Mode></tt:Rotate>`) {
		t.Errorf("AUTO: %s", got)
	}
}

// Avigilon and other cameras offer rotation over Media2 only: it is read
// and set there, without Media 1's ForcePersistence.
func TestRotationOverMedia2(t *testing.T) {
	rc := &rotCamera{
		m1Configs: rotConfig, m1Options: rotOptions(""),
		media2:    true,
		m2Configs: strings.Replace(rotConfig, "</trt:Configurations>", `<tt:Extension><tt:Rotate><tt:Mode>ON</tt:Mode><tt:Degree>90</tt:Degree></tt:Rotate></tt:Extension></trt:Configurations>`, 1),
		m2Options: rotOptions(`<tt:Rotate Reboot="true"><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>90</tt:Items><tt:Items>180</tt:Items><tt:Items>270</tt:Items></tt:DegreeList></tt:Rotate>`),
	}
	c := rc.start(t)
	ctx := context.Background()
	l := c.Lens(ctx, "VS1")
	want := Lens{Rotate: "ON", Degree: 90, RotateModes: []string{"OFF", "ON"}, Degrees: []int{90, 180, 270}, RotateReboot: true}
	if !reflect.DeepEqual(l, want) {
		t.Fatalf("lens = %+v", l)
	}
	if err := c.SetOrientation(ctx, "OFF", 0); err != nil {
		t.Fatal(err)
	}
	// The camera's Media2 address is put on the host the server reached.
	wantSet := `/media2 <tr2:SetVideoSourceConfiguration><tr2:Configuration token="vsc"><tt:Name>Src</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/><tt:Extension><tt:Rotate><tt:Mode>OFF</tt:Mode></tt:Rotate></tt:Extension></tr2:Configuration></tr2:SetVideoSourceConfiguration>`
	if got := rc.lastSet(t); got != wantSet {
		t.Errorf("set:\n got %s\nwant %s", got, wantSet)
	}

	// Media 1's options failing doesn't stop Media2's being used.
	rc.m1Options = ""
	if l := c.Lens(ctx, "VS1"); len(l.RotateModes) != 2 || l.RotateProblem != "" {
		t.Errorf("Media 1 failing: %+v", l)
	}

	// Media2 without rotation either: the camera doesn't offer it.
	rc.m2Options = rotOptions("")
	if l := c.Lens(ctx, "VS1"); l.RotateModes != nil || l.RotateProblem != RotationNotOffered {
		t.Errorf("neither offers it: %+v", l)
	}
}

// When the camera's rotation can't be read, the lens says why in plain
// words, without the camera's message or address, and the rest of the
// lens is still read.
func TestRotationUnreadable(t *testing.T) {
	ctx := context.Background()
	rc := &rotCamera{m1Configs: rotConfig}
	c := rc.start(t)
	l := c.Lens(ctx, "VS1")
	if l.RotateModes != nil || l.RotateProblem != "Could not read the camera's rotation: the camera answered with an error." ||
		l.RotateError() == nil || !strings.Contains(l.RotateError().Error(), "Action not supported") {
		t.Errorf("options fail: %+v %v", l, l.RotateError())
	}
	rc.m1Configs = ""
	l = c.Lens(ctx, "VS1")
	if l.RotateProblem != "Could not read the camera's rotation: the camera answered with an error." || l.Rotate != "" {
		t.Errorf("configurations fail: %+v", l)
	}
	if strings.Contains(l.RotateProblem, "10.1.1.1") || strings.Contains(l.RotateProblem, "<") {
		t.Errorf("problem shows the camera's message: %s", l.RotateProblem)
	}
	if err := c.SetOrientation(ctx, "OFF", 0); err == nil {
		t.Error("rotation sent without a configuration")
	}

	rc.m1Configs = `<x/>`
	if l := c.Lens(ctx, "VS1"); l.RotateProblem != "Could not read the camera's rotation: the camera has no video source configuration." {
		t.Errorf("no configuration: %s", l.RotateProblem)
	}
}

// With several configurations, the one the camera streams from is turned,
// and what the camera returned beyond the rotation goes back unchanged.
func TestRotationKeepsTheConfiguration(t *testing.T) {
	other := `<trt:Configurations token="vsc0"><tt:Name>Other</tt:Name><tt:UseCount>1</tt:UseCount><tt:SourceToken>VS0</tt:SourceToken><tt:Bounds x="0" y="0" width="640" height="480"/></trt:Configurations>`
	main := `<trt:Configurations token="vsc1" ViewMode="tt:Original"><tt:Name>Main</tt:Name><tt:UseCount>3</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/>` +
		`<tt:Extension xmlns:av="urn:vendor:av"><tt:Rotate><tt:Mode>OFF</tt:Mode></tt:Rotate>` +
		`<tt:Extension><tt:LensDescription FocalLength="2.8"><tt:Offset x="0.1" y="-0.1"/><tt:XFactor>1.5</tt:XFactor></tt:LensDescription><tt:SceneOrientation><tt:Mode>MANUAL</tt:Mode><tt:Orientation>Ceiling &amp; wall</tt:Orientation></tt:SceneOrientation></tt:Extension>` +
		`<av:Corridor av:on="true">yes</av:Corridor></tt:Extension></trt:Configurations>`
	rc := &rotCamera{
		m1Configs: other + main,
		m1Options: rotOptions(`<tt:Rotate><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:DegreeList><tt:Items>90</tt:Items></tt:DegreeList></tt:Rotate>`),
		profiles: `<trt:Profiles token="audio"><tt:Name>Audio</tt:Name></trt:Profiles>` +
			`<trt:Profiles token="meta"><tt:Name>Meta</tt:Name><tt:VideoSourceConfiguration token="vsc0"><tt:SourceToken>VS0</tt:SourceToken></tt:VideoSourceConfiguration></trt:Profiles>` +
			`<trt:Profiles token="main"><tt:Name>Main</tt:Name><tt:VideoSourceConfiguration token="vsc1"><tt:SourceToken>VS1</tt:SourceToken></tt:VideoSourceConfiguration><tt:VideoEncoderConfiguration token="enc"/></trt:Profiles>`,
	}
	c := rc.start(t)
	if err := c.SetOrientation(context.Background(), "ON", 90); err != nil {
		t.Fatal(err)
	}
	got := rc.lastSet(t)
	want := `/media <trt:SetVideoSourceConfiguration><trt:Configuration token="vsc1" ViewMode="tt:Original"><tt:Name>Main</tt:Name><tt:UseCount>3</tt:UseCount><tt:SourceToken>VS1</tt:SourceToken><tt:Bounds x="0" y="0" width="1920" height="1080"/>` +
		`<tt:Extension><tt:Rotate><tt:Mode>ON</tt:Mode><tt:Degree>90</tt:Degree></tt:Rotate>` +
		`<tt:Extension><tt:LensDescription FocalLength="2.8"><tt:Offset x="0.1" y="-0.1"></tt:Offset><tt:XFactor>1.5</tt:XFactor></tt:LensDescription><tt:SceneOrientation><tt:Mode>MANUAL</tt:Mode><tt:Orientation>Ceiling &amp; wall</tt:Orientation></tt:SceneOrientation></tt:Extension>` +
		`<Corridor xmlns="urn:vendor:av" xmlns:a1="urn:vendor:av" a1:on="true">yes</Corridor></tt:Extension></trt:Configuration><trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoSourceConfiguration>`
	if got != want {
		t.Errorf("set:\n got %s\nwant %s", got, want)
	}
	// What is sent is well formed, with every prefix declared.
	body := strings.TrimPrefix(got, "/media ")
	d := xml.NewDecoder(strings.NewReader(`<s xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="` + ttNS + `">` + body + `</s>`))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("not well formed: %v", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Corridor" && se.Name.Space != "urn:vendor:av" {
			t.Errorf("vendor element in %q", se.Name.Space)
		}
	}

	// A camera whose profiles can't be read has its first one turned.
	rc.profiles = ""
	if err := c.SetOrientation(context.Background(), "OFF", 0); err != nil {
		t.Fatal(err)
	}
	if got := rc.lastSet(t); !strings.Contains(got, `token="vsc0"`) {
		t.Errorf("without profiles: %s", got)
	}
}

func TestShortReason(t *testing.T) {
	for err, want := range map[error]string{
		ErrUnauthorized:                           "the camera refused the saved username or password",
		context.DeadlineExceeded:                  "the camera did not answer in time",
		&FaultError{500, "secret thing"}:          "the camera answered with an error",
		xml.Unmarshal([]byte("<a>"), &struct{}{}): "the camera's answer could not be read",
	} {
		if got := shortReason(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
	c := NewClient("http://127.0.0.1:1/onvif/device_service", "", "")
	if got := shortReason(c.Connect(context.Background())); got != "the camera could not be reached" {
		t.Errorf("refused connection: %q", got)
	}
}
