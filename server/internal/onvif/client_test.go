package onvif

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeCamera is a minimal ONVIF device and media service. Its clock runs one
// hour ahead to check that the client corrects for clock skew.
type fakeCamera struct {
	t          *testing.T
	user       string
	pass       string
	skew       time.Duration
	// jump moves the camera's clock while it runs; anyCreated accepts a
	// password whatever its timestamp, as some cameras do.
	jump       atomic.Int64
	anyCreated atomic.Bool
	srv        *httptest.Server
	authSeen   int
	pulls      int
	ptz        bool     // offers a PTZ service on its first profile
	ptzCalls   []string // PTZ request bodies, in order
	relayCalls []string
	imaging    bool     // offers an imaging service
	setCalls   []string // Set* request bodies for picture and encoder settings
	nodes      string   // GetNodesResponse body; empty for a camera without GetNodes
	isapi      http.HandlerFunc
}

var (
	reUser    = regexp.MustCompile(`<Username>([^<]*)</Username>`)
	rePass    = regexp.MustCompile(`#PasswordDigest">([^<]*)</Password>`)
	reNonce   = regexp.MustCompile(`#Base64Binary">([^<]*)</Nonce>`)
	reCreated = regexp.MustCompile(`<Created[^>]*>([^<]*)</Created>`)
	reToken   = regexp.MustCompile(`<trt:ProfileToken>([^<]*)</trt:ProfileToken>`)
)

func newFakeCamera(t *testing.T) *fakeCamera {
	f := &fakeCamera{t: t, user: "admin", pass: "p@ss<word>", skew: time.Hour}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// now is the camera's clock.
func (f *fakeCamera) now() time.Time {
	return time.Now().UTC().Add(f.skew + time.Duration(f.jump.Load()))
}

func (f *fakeCamera) authorised(body string) bool {
	u, p, n, c := reUser.FindStringSubmatch(body), rePass.FindStringSubmatch(body), reNonce.FindStringSubmatch(body), reCreated.FindStringSubmatch(body)
	if u == nil || p == nil || n == nil || c == nil {
		return false
	}
	created, err := time.Parse("2006-01-02T15:04:05.000Z", c[1])
	if err != nil {
		return false
	}
	if d := created.Sub(f.now()); !f.anyCreated.Load() && (d > 5*time.Second || d < -5*time.Second) {
		return false // real cameras reject tokens outside their clock window
	}
	nonce, _ := base64.StdEncoding.DecodeString(n[1])
	return u[1] == "admin" && p[1] == PasswordDigest(nonce, c[1], f.pass)
}

func (f *fakeCamera) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/onvif/snapshot.jpg" {
		f.snapshot(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/ISAPI/") {
		if f.isapi == nil {
			http.NotFound(w, r)
			return
		}
		f.isapi(w, r)
		return
	}
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	reply := func(inner string) {
		w.Header().Set("Content-Type", "application/soap+xml")
		fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>%s</env:Body></env:Envelope>`, inner)
	}
	if strings.Contains(body, "GetSystemDateAndTime") {
		now := f.now()
		reply(fmt.Sprintf(`<tds:GetSystemDateAndTimeResponse><tds:SystemDateAndTime><tt:UTCDateTime><tt:Time><tt:Hour>%d</tt:Hour><tt:Minute>%d</tt:Minute><tt:Second>%d</tt:Second></tt:Time><tt:Date><tt:Year>%d</tt:Year><tt:Month>%d</tt:Month><tt:Day>%d</tt:Day></tt:Date></tt:UTCDateTime></tds:SystemDateAndTime></tds:GetSystemDateAndTimeResponse>`,
			now.Hour(), now.Minute(), now.Second(), now.Year(), int(now.Month()), now.Day()))
		return
	}
	if !f.authorised(body) {
		w.WriteHeader(http.StatusBadRequest)
		reply(`<env:Fault><env:Code><env:Value>env:Sender</env:Value><env:Subcode><env:Value>ter:NotAuthorized</env:Value></env:Subcode></env:Code><env:Reason><env:Text>Sender not authorized</env:Text></env:Reason></env:Fault>`)
		return
	}
	f.authSeen++
	switch {
	case strings.Contains(body, "GetCapabilities"):
		// The camera reports an internal address; the client must keep using the one it reached.
		ptz := ""
		if f.ptz {
			ptz = `<tt:PTZ><tt:XAddr>http://10.99.99.99/onvif/ptz_service</tt:XAddr></tt:PTZ>`
		}
		if f.imaging {
			ptz += `<tt:Imaging><tt:XAddr>http://10.99.99.99/onvif/imaging_service</tt:XAddr></tt:Imaging>`
		}
		reply(`<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Events><tt:XAddr>http://10.99.99.99/onvif/event_service</tt:XAddr></tt:Events><tt:Media><tt:XAddr>http://10.99.99.99/onvif/media_service</tt:XAddr></tt:Media>` + ptz + `</tds:Capabilities></tds:GetCapabilitiesResponse>`)
	case strings.Contains(body, "<tptz:"):
		if r.URL.Path != "/onvif/ptz_service" {
			f.t.Errorf("PTZ request sent to %s", r.URL.Path)
		}
		f.ptzCalls = append(f.ptzCalls, body[strings.Index(body, "<s:Body>")+8:strings.Index(body, "</s:Body>")])
		if strings.Contains(body, "GetNodes") {
			if f.nodes == "" {
				w.WriteHeader(http.StatusBadRequest)
				reply(`<env:Fault><env:Code><env:Value>env:Receiver</env:Value></env:Code><env:Reason><env:Text>not supported</env:Text></env:Reason></env:Fault>`)
				return
			}
			reply(f.nodes)
			return
		}
		if strings.Contains(body, "GetStatus") {
			reply(`<tptz:GetStatusResponse xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"><tptz:PTZStatus><tt:Position><tt:PanTilt x="0.1" y="0.2"/><tt:Zoom x="0"/></tt:Position></tptz:PTZStatus></tptz:GetStatusResponse>`)
			return
		}
		if strings.Contains(body, "GetPresets") {
			reply(`<tptz:GetPresetsResponse xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"><tptz:Preset token="1"><tt:Name>Gate</tt:Name></tptz:Preset><tptz:Preset token="2"></tptz:Preset></tptz:GetPresetsResponse>`)
			return
		}
		reply(`<tptz:OkResponse xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"/>`)
	case strings.Contains(body, "CreatePullPointSubscription"):
		if !strings.HasSuffix(r.URL.Path, "/event_service") {
			f.t.Errorf("subscription sent to %s", r.URL.Path)
		}
		reply(`<tev:CreatePullPointSubscriptionResponse xmlns:tev="http://www.onvif.org/ver10/events/wsdl" xmlns:wsa5="http://www.w3.org/2005/08/addressing"><tev:SubscriptionReference><wsa5:Address>http://10.99.99.99/onvif/pullpoint/7</wsa5:Address><wsa5:ReferenceParameters><dom:SubscriptionId xmlns:dom="urn:example">7</dom:SubscriptionId></wsa5:ReferenceParameters></tev:SubscriptionReference></tev:CreatePullPointSubscriptionResponse>`)
	case strings.Contains(body, "PullMessages"):
		f.pulls++
		if r.URL.Path != "/onvif/pullpoint/7" || !strings.Contains(body, "/onvif/pullpoint/7</wsa:To>") || !strings.Contains(body, "<dom:SubscriptionId") {
			f.t.Errorf("pull sent to %s without the subscription headers: %s", r.URL.Path, body)
		}
		at := f.now().Format(time.RFC3339)
		reply(`<tev:PullMessagesResponse xmlns:tev="http://www.onvif.org/ver10/events/wsdl" xmlns:wsnt="http://docs.oasis-open.org/wsn/b-2"><wsnt:NotificationMessage><wsnt:Topic Dialect="http://www.onvif.org/ver10/tev/topicExpression/ConcreteSet">tns1:VideoSource/MotionAlarm</wsnt:Topic><wsnt:Message><tt:Message UtcTime="` + at + `" PropertyOperation="Changed"><tt:Source><tt:SimpleItem Name="Source" Value="VideoSource_1"/></tt:Source><tt:Data><tt:SimpleItem Name="State" Value="true"/></tt:Data></tt:Message></wsnt:Message></wsnt:NotificationMessage>` +
			`<wsnt:NotificationMessage><wsnt:Topic>tns1:Device/Trigger/Relay</wsnt:Topic><wsnt:Message><tt:Message UtcTime="` + at + `" PropertyOperation="Changed"><tt:Data><tt:SimpleItem Name="LogicalState" Value="active"/></tt:Data></tt:Message></wsnt:Message></wsnt:NotificationMessage></tev:PullMessagesResponse>`)
	case strings.Contains(body, "wsnt:Renew"), strings.Contains(body, "wsnt:Unsubscribe"):
		reply(`<wsnt:RenewResponse xmlns:wsnt="http://docs.oasis-open.org/wsn/b-2"/>`)
	case strings.Contains(body, "GetDeviceInformation"):
		reply(`<tds:GetDeviceInformationResponse><tds:Manufacturer>AXIS</tds:Manufacturer><tds:Model>P3268-LVE</tds:Model><tds:FirmwareVersion>11.11.73</tds:FirmwareVersion><tds:SerialNumber>B8A44F000001</tds:SerialNumber><tds:HardwareId>9C1</tds:HardwareId></tds:GetDeviceInformationResponse>`)
	case strings.Contains(body, "GetProfiles"):
		if !strings.HasSuffix(r.URL.Path, "/media_service") {
			f.t.Errorf("GetProfiles sent to %s, want the media service", r.URL.Path)
		}
		ptzConf := ""
		if f.ptz {
			ptzConf = `<tt:PTZConfiguration token="ptz0"><tt:Name>PTZ</tt:Name></tt:PTZConfiguration>`
		}
		reply(`<trt:GetProfilesResponse>` +
			`<trt:Profiles token="profile_1_h265" fixed="true">` + ptzConf + `<tt:Name>High</tt:Name><tt:VideoEncoderConfiguration token="v1"><tt:Name>v1</tt:Name><tt:Encoding>H265</tt:Encoding><tt:Resolution><tt:Width>3840</tt:Width><tt:Height>2160</tt:Height></tt:Resolution><tt:RateControl><tt:FrameRateLimit>25</tt:FrameRateLimit><tt:BitrateLimit>8000</tt:BitrateLimit></tt:RateControl></tt:VideoEncoderConfiguration></trt:Profiles>` +
			`<trt:Profiles token="profile_2_h264" fixed="true"><tt:Name>Low</tt:Name><tt:VideoEncoderConfiguration token="v2"><tt:Name>v2</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>640</tt:Width><tt:Height>360</tt:Height></tt:Resolution><tt:RateControl><tt:FrameRateLimit>15</tt:FrameRateLimit><tt:BitrateLimit>512</tt:BitrateLimit></tt:RateControl></tt:VideoEncoderConfiguration></trt:Profiles>` +
			`<trt:Profiles token="audio_only"><tt:Name>Audio</tt:Name></trt:Profiles>` +
			`</trt:GetProfilesResponse>`)
	case strings.Contains(body, "<timg:"):
		if r.URL.Path != "/onvif/imaging_service" {
			f.t.Errorf("imaging request sent to %s", r.URL.Path)
		}
		switch {
		case strings.Contains(body, "GetImagingSettings"):
			reply(`<timg:GetImagingSettingsResponse xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl"><timg:ImagingSettings><tt:BacklightCompensation><tt:Mode>OFF</tt:Mode></tt:BacklightCompensation><tt:Brightness>50</tt:Brightness><tt:ColorSaturation>60</tt:ColorSaturation><tt:Contrast>45</tt:Contrast><tt:IrCutFilter>AUTO</tt:IrCutFilter><tt:Sharpness>30</tt:Sharpness><tt:WideDynamicRange><tt:Mode>ON</tt:Mode><tt:Level>70</tt:Level></tt:WideDynamicRange></timg:ImagingSettings></timg:GetImagingSettingsResponse>`)
		case strings.Contains(body, "GetOptions"):
			reply(`<timg:GetOptionsResponse xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl"><timg:ImagingOptions><tt:BacklightCompensation><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode></tt:BacklightCompensation><tt:Brightness><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Brightness><tt:ColorSaturation><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:ColorSaturation><tt:Contrast><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Contrast><tt:IrCutFilterModes>ON</tt:IrCutFilterModes><tt:IrCutFilterModes>OFF</tt:IrCutFilterModes><tt:IrCutFilterModes>AUTO</tt:IrCutFilterModes><tt:Sharpness><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Sharpness><tt:WideDynamicRange><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:Level><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Level></tt:WideDynamicRange></timg:ImagingOptions></timg:GetOptionsResponse>`)
		case strings.Contains(body, "SetImagingSettings"):
			f.setCalls = append(f.setCalls, body[strings.Index(body, "<s:Body>")+8:strings.Index(body, "</s:Body>")])
			reply(`<timg:SetImagingSettingsResponse xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl"/>`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	case strings.Contains(body, "GetVideoSources"):
		reply(`<trt:GetVideoSourcesResponse><trt:VideoSources token="VideoSource_1"><tt:Framerate>25</tt:Framerate></trt:VideoSources></trt:GetVideoSourcesResponse>`)
	case strings.Contains(body, "GetVideoEncoderConfigurationOptions"):
		reply(`<trt:GetVideoEncoderConfigurationOptionsResponse><trt:Options><tt:QualityRange><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:QualityRange><tt:H264><tt:ResolutionsAvailable><tt:Width>1920</tt:Width><tt:Height>1080</tt:Height></tt:ResolutionsAvailable><tt:ResolutionsAvailable><tt:Width>640</tt:Width><tt:Height>360</tt:Height></tt:ResolutionsAvailable><tt:GovLengthRange><tt:Min>1</tt:Min><tt:Max>250</tt:Max></tt:GovLengthRange><tt:FrameRateRange><tt:Min>1</tt:Min><tt:Max>30</tt:Max></tt:FrameRateRange></tt:H264><tt:Extension><tt:H264><tt:BitrateRange><tt:Min>64</tt:Min><tt:Max>16000</tt:Max></tt:BitrateRange></tt:H264></tt:Extension></trt:Options></trt:GetVideoEncoderConfigurationOptionsResponse>`)
	case strings.Contains(body, "SetVideoEncoderConfiguration"):
		f.setCalls = append(f.setCalls, body[strings.Index(body, "<s:Body>")+8:strings.Index(body, "</s:Body>")])
		reply(`<trt:SetVideoEncoderConfigurationResponse/>`)
	case strings.Contains(body, "GetRelayOutputs"):
		reply(`<tds:GetRelayOutputsResponse><tds:RelayOutputs token="RelayOutput_0"><tt:Properties><tt:Mode>Bistable</tt:Mode><tt:DelayTime>PT0S</tt:DelayTime><tt:IdleState>open</tt:IdleState></tt:Properties></tds:RelayOutputs></tds:GetRelayOutputsResponse>`)
	case strings.Contains(body, "SetRelayOutputState"):
		f.relayCalls = append(f.relayCalls, body[strings.Index(body, "<tds:SetRelayOutputState>"):strings.Index(body, "</tds:SetRelayOutputState>")])
		reply(`<tds:SetRelayOutputStateResponse/>`)
	case strings.Contains(body, "GetSnapshotUri"):
		reply(`<trt:GetSnapshotUriResponse><trt:MediaUri><tt:Uri>http://10.99.99.99/onvif/snapshot.jpg?token=` + reToken.FindStringSubmatch(body)[1] + `</tt:Uri></trt:MediaUri></trt:GetSnapshotUriResponse>`)
	case strings.Contains(body, "GetStreamUri"):
		tok := reToken.FindStringSubmatch(body)
		reply(`<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri>rtsp://10.99.99.99:554/axis-media/media.amp?profile=` + tok[1] + `</tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func TestClientReadsCamera(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := c.DeviceInformation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Manufacturer != "AXIS" || info.Model != "P3268-LVE" || info.SerialNumber != "B8A44F000001" {
		t.Errorf("info = %+v", info)
	}
	profiles, err := c.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("got %d profiles, want 2 (audio-only skipped): %+v", len(profiles), profiles)
	}
	hi, lo := profiles[0], profiles[1]
	if hi.Encoding != "H265" || hi.Width != 3840 || hi.FrameRate != 25 || lo.Encoding != "H264" || lo.Width != 640 {
		t.Errorf("profiles = %+v", profiles)
	}
	camHost := strings.TrimPrefix(cam.srv.URL, "http://")
	camHost = camHost[:strings.LastIndex(camHost, ":")]
	want := "rtsp://" + camHost + ":554/axis-media/media.amp?profile=profile_2_h264"
	if lo.StreamURI != want {
		t.Errorf("StreamURI = %q, want %q", lo.StreamURI, want)
	}
}

func TestClientWrongPassword(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "wrong")
	if err := c.Connect(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestPasswordDigestKnownValue(t *testing.T) {
	// Worked example from the WS-Security UsernameToken profile style:
	// Base64(SHA1(nonce + created + password)).
	nonce, _ := base64.StdEncoding.DecodeString("LKqI6G/AikKCQrN0zqZFlg==")
	got := PasswordDigest(nonce, "2010-09-16T07:50:45Z", "userpassword")
	if got != "tuOSpGlFlIXsozq4HFNeeGeFLEI=" {
		t.Errorf("digest = %s", got)
	}
}

func TestDeviceURLForHost(t *testing.T) {
	cases := map[string]string{
		"192.168.1.20":                   "http://192.168.1.20/onvif/device_service",
		"192.168.1.20:8080":              "http://192.168.1.20:8080/onvif/device_service",
		"https://cam.local/onvif/device": "https://cam.local/onvif/device",
	}
	for in, want := range cases {
		if got := DeviceURLForHost(in); got != want {
			t.Errorf("DeviceURLForHost(%q) = %q, want %q", in, got, want)
		}
	}
}

// A camera set to take only HTTP digest for ONVIF (which every ONVIF
// device must offer) answered the WS-Security token with a 401, and the
// camera could not be added though its password was right. Now the
// challenge is answered, and later calls use digest straight away.
func TestSOAPAnswersADigestChallenge(t *testing.T) {
	const realm, nonce, pass = "Login to camera", "abc123", "s3cret"
	var challenges, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Digest ") {
			challenges.Add(1)
			w.Header().Set("WWW-Authenticate", `Digest realm="`+realm+`", nonce="`+nonce+`", qop="auth", algorithm=MD5`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(string(body), "<Security") {
			t.Error("the WS-Security token was sent with digest")
		}
		p := map[string]string{}
		for _, part := range splitParams(auth[len("Digest "):]) {
			k, v, _ := strings.Cut(part, "=")
			p[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
		h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
		want := h(h("admin:"+realm+":"+pass) + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":auth:" + h("POST:"+r.URL.RequestURI()))
		if p["response"] != want {
			w.Header().Set("WWW-Authenticate", `Digest realm="`+realm+`", nonce="`+nonce+`", qop="auth"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl"><env:Body><tds:GetDeviceInformationResponse><tds:Manufacturer>Acme</tds:Manufacturer></tds:GetDeviceInformationResponse></env:Body></env:Envelope>`)
	}))
	defer srv.Close()
	c := NewClient(srv.URL+"/onvif/device_service", "admin", pass)
	info, err := c.DeviceInformation(context.Background())
	if err != nil || info.Manufacturer != "Acme" {
		t.Fatalf("first call: %+v %v", info, err)
	}
	if _, err := c.DeviceInformation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if challenges.Load() != 1 || calls.Load() != 3 {
		t.Errorf("%d challenges in %d requests, want 1 in 3", challenges.Load(), calls.Load())
	}
	// A wrong password is still refused as one.
	if _, err := NewClient(srv.URL+"/onvif/device_service", "admin", "wrong").DeviceInformation(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("wrong password: %v", err)
	}
}
