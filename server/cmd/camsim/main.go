// Command camsim pretends to be a site of ONVIF cameras, for trying Amax
// VMS without real ones. Each camera answers ONVIF on its own port (device,
// media, events, PTZ, imaging and relay services) and streams a moving
// test picture over RTSP from a MediaMTX that camsim starts itself.
//
//	go run ./cmd/camsim -mediamtx /path/to/mediamtx
//
// Then add http://127.0.0.1:8081/onvif/device_service (8082, ...) in the
// app with user admin and password camsim-pass. Cameras send motion every
// half minute and camera 2 a person detection every minute; camera 1 has
// PTZ. Needs ffmpeg on the PATH. Not shipped; for testing only.
//
// With -tls each camera also answers ONVIF over HTTPS on port+100
// (https://127.0.0.1:8181/onvif/device_service, ...) and offers RTSPS
// through Media2, like a camera with encryption turned on; the
// certificate is self-signed, as cameras' own are.
//
// -size sets the main stream's picture size, to load-test with heavier video.
//
// -rotation sets how the cameras offer to turn their picture over ONVIF,
// as a list given to the cameras in turn (-rotation media2,items gives
// camera 1 media2, camera 2 items, camera 3 media2...): "list" (the
// default: one Items with 90 180 270), "items" (ONVIF's repeated Items,
// 0 90 180 270), "on" (ON without angles, which is half a turn), "reboot"
// (restarts to turn), "media2" (only over Media2), "auto" (OFF, ON and
// AUTO) or "none".
package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

var models = []struct{ make, model string }{
	{"Avigilon", "3.0C-H3A-BO1-IR"},
	{"AXIS", "P3268-LVE"},
	{"Hanwha", "XNV-8080R"},
	{"Hikvision", "DS-2CD2386G2-ISU"},
}

func main() {
	n := flag.Int("n", 4, "number of cameras")
	base := flag.Int("port", 8081, "ONVIF port of the first camera; the others follow")
	rtspPort := flag.Int("rtsp-port", 8654, "RTSP port of the test pictures")
	user := flag.String("user", "admin", "camera user name")
	pass := flag.String("pass", "camsim-pass", "camera password")
	mtx := flag.String("mediamtx", "mediamtx", "path to the mediamtx binary that streams the test pictures")
	every := flag.Duration("motion", 30*time.Second, "how often cameras report motion")
	useTLS := flag.Bool("tls", false, "also answer ONVIF over HTTPS on port+100 and offer RTSPS (on rtsp-port+1)")
	size := flag.String("size", "960x540", "main stream picture size")
	rate := flag.Int("fps", 10, "frames per second")
	rotation := flag.String("rotation", "list", "how cameras offer rotation, given to them in turn: list, items, on, reboot, media2, auto or none")
	flag.Parse()
	rotations := strings.Split(*rotation, ",")
	for _, r := range rotations {
		if !slices.Contains(rotationKinds, r) {
			log.Fatalf("-rotation %q: use %s", r, strings.Join(rotationKinds, ", "))
		}
	}

	dir, err := os.MkdirTemp("", "camsim")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
	defer stop()

	var cert tlsCert
	if *useTLS {
		c, _, err := tlsutil.EnsureCertificate(dir, []string{"127.0.0.1", "localhost"})
		if err != nil {
			log.Fatal(err)
		}
		cert = tlsCert{c, filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")}
		log.Printf("camera certificate %s", onvif.Fingerprint(c.Certificate[0]))
	}
	w, h := 960, 540
	fmt.Sscanf(*size, "%dx%d", &w, &h)
	video, err := startVideo(ctx, dir, *mtx, *n, *rtspPort, cert, w, h, *rate)
	if err != nil {
		log.Fatal(err)
	}
	for i := 1; i <= *n; i++ {
		c := &camera{n: i, user: *user, pass: *pass, rtsp: fmt.Sprintf("rtsp://127.0.0.1:%d", *rtspPort), every: *every,
			ptz: i == 1, relay: map[string]bool{"RelayOutput_0": false}, w: w, h: h, fps: *rate, rotation: rotations[(i-1)%len(rotations)]}
		if *useTLS {
			c.rtsps = fmt.Sprintf("rtsps://127.0.0.1:%d", *rtspPort+1)
			tln, err := tls.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *base+100+i-1), &tls.Config{Certificates: []tls.Certificate{cert.cert}})
			if err != nil {
				log.Fatal(err)
			}
			log.Printf("camera %d: https://%s/onvif/device_service", i, tln.Addr())
			go http.Serve(tln, c)
		}
		addr := fmt.Sprintf("127.0.0.1:%d", *base+i-1)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("camera %d: http://%s/onvif/device_service (%s %s)", i, addr, c.make(), c.model())
		go http.Serve(ln, c)
	}
	<-ctx.Done()
	stopVideo(stop, video)
}

// stopSignals stop camsim, and its MediaMTX with it: Ctrl+C, and the
// SIGTERM of kill or a service manager. Without SIGTERM, kill left
// MediaMTX running and still streaming, so an offline test saw its
// cameras online.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// stopVideo waits, after a stop signal, for MediaMTX to end (the
// context's end kills it), at most 5 seconds; stop lets a second signal
// end camsim at once.
func stopVideo(stop context.CancelFunc, video <-chan struct{}) {
	stop()
	select {
	case <-video:
	case <-time.After(5 * time.Second):
		log.Print("MediaMTX did not stop within 5 seconds")
	}
}

type tlsCert struct {
	cert          tls.Certificate
	certFile, key string
}

// startVideo runs MediaMTX with one moving test picture per stream, until
// ctx ends. The channel closes once MediaMTX has ended.
func startVideo(ctx context.Context, dir, bin string, n, port int, cert tlsCert, w, h, fps int) (<-chan struct{}, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "logLevel: warn\nrtspAddress: 127.0.0.1:%d\nrtspTransports: [tcp]\nrtmp: false\nhls: false\nwebrtc: false\nsrt: false\nmoq: false\nplayback: false\napi: false\n", port)
	if cert.certFile != "" {
		fmt.Fprintf(&b, "rtspEncryption: optional\nrtspsAddress: 127.0.0.1:%d\nrtspServerCert: %q\nrtspServerKey: %q\n", port+1, cert.certFile, cert.key)
	}
	b.WriteString("paths:\n")
	for i := 1; i <= n; i++ {
		for _, s := range []struct {
			name, size string
		}{{"hi", fmt.Sprintf("%dx%d", w, h)}, {"lo", "480x270"}} {
			fmt.Fprintf(&b, "  sim%d_%s:\n    runOnInit: >-\n      ffmpeg -hide_banner -loglevel error -re -f lavfi -i testsrc2=size=%s:rate=%d\n      -vf \"drawtext=text='Camera %d  %%{localtime}':fontcolor=white:fontsize=24:x=12:y=12:box=1:boxcolor=black@0.6\"\n      -c:v libx264 %s -g %d -pix_fmt yuv420p -f rtsp -rtsp_transport tcp rtsp://127.0.0.1:%d/$MTX_PATH\n    runOnInitRestart: yes\n",
				i, s.name, s.size, fps, i, h264Options(i), fps*2, port)
		}
	}
	cfg := filepath.Join(dir, "mediamtx.yml")
	if err := os.WriteFile(cfg, []byte(b.String()), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, cfg)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	dieWithParent(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start mediamtx: %w", err)
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	return done, nil
}

type camera struct {
	n          int
	masks      int
	user, pass string
	rtsp       string
	rtsps      string // "" without -tls
	w, h, fps  int
	every      time.Duration
	ptz        bool
	rotation   string // how it offers rotation: one of rotationKinds

	mu       sync.Mutex
	net      simNetwork
	relay    map[string]bool
	picture  map[string]string
	rotate   string // rotation mode; "" is OFF
	degree   int
	focusPos float64
	pullFrom time.Time
}

func (c *camera) make() string  { return models[(c.n-1)%len(models)].make }
func (c *camera) model() string { return models[(c.n-1)%len(models)].model }

var (
	reUser    = regexp.MustCompile(`<Username>([^<]*)</Username>`)
	rePass    = regexp.MustCompile(`#PasswordDigest">([^<]*)</Password>`)
	reNonce   = regexp.MustCompile(`#Base64Binary">([^<]*)</Nonce>`)
	reCreated = regexp.MustCompile(`<Created[^>]*>([^<]*)</Created>`)
	reToken   = regexp.MustCompile(`<tr[t2]:ProfileToken>([^<]*)</tr[t2]:ProfileToken>`)
	reRelay   = regexp.MustCompile(`<tds:RelayOutputToken>([^<]*)</tds:RelayOutputToken>\s*<tds:LogicalState>([^<]*)</tds:LogicalState>`)
	reNewPass = regexp.MustCompile(`<tt:Password>([^<]*)</tt:Password>`)
	reMode    = regexp.MustCompile(`<tt:(WhiteBalance|Defogging)><tt:Mode>([^<]*)</tt:Mode>`)
	reNumber  = regexp.MustCompile(`<tt:(Brightness|ColorSaturation|Contrast|Sharpness)>([^<]*)</tt:`)
)

func (c *camera) authorised(body string) bool {
	u, p, nn, cr := reUser.FindStringSubmatch(body), rePass.FindStringSubmatch(body), reNonce.FindStringSubmatch(body), reCreated.FindStringSubmatch(body)
	if u == nil || p == nil || nn == nil || cr == nil {
		return false
	}
	nonce, _ := base64.StdEncoding.DecodeString(nn[1])
	return u[1] == c.user && p[1] == onvif.PasswordDigest(nonce, cr[1], c.pass)
}

func reply(w http.ResponseWriter, inner string) {
	w.Header().Set("Content-Type", "application/soap+xml")
	fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema" xmlns:tev="http://www.onvif.org/ver10/events/wsdl" xmlns:wsnt="http://docs.oasis-open.org/wsn/b-2" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl" xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl" xmlns:wsa5="http://www.w3.org/2005/08/addressing"><env:Body>%s</env:Body></env:Envelope>`, inner)
}

// ServeHTTP answers ONVIF requests as a camera would, after checking the
// WS-Security sign-in, and serves the picture at /snapshot.jpg.
func (c *camera) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/snapshot.jpg" {
		c.snapshot(w, r)
		return
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	body := string(b)
	base := "http://" + r.Host
	if r.TLS != nil {
		base = "https://" + r.Host
	}
	if strings.Contains(body, "GetSystemDateAndTime") {
		clockFor(c.n).get(w)
		return
	}
	if !c.authorised(body) {
		w.WriteHeader(http.StatusBadRequest)
		reply(w, `<env:Fault><env:Code><env:Value>env:Sender</env:Value><env:Subcode><env:Value>ter:NotAuthorized</env:Value></env:Subcode></env:Code><env:Reason><env:Text>Sender not authorized</env:Text></env:Reason></env:Fault>`)
		return
	}
	if clockFor(c.n).handle(w, body) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case strings.Contains(body, "GetNetworkInterfaces"):
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		reply(w, fmt.Sprintf(`<tds:GetNetworkInterfacesResponse><tds:NetworkInterfaces token="eth0"><tt:Enabled>true</tt:Enabled><tt:Info><tt:Name>eth0</tt:Name><tt:HwAddress>02:00:5e:00:00:%02x</tt:HwAddress></tt:Info><tt:IPv4><tt:Enabled>true</tt:Enabled><tt:Config><tt:Manual><tt:Address>%s</tt:Address><tt:PrefixLength>24</tt:PrefixLength></tt:Manual><tt:DHCP>false</tt:DHCP></tt:Config></tt:IPv4></tds:NetworkInterfaces></tds:GetNetworkInterfacesResponse>`, c.n, host))
	case strings.Contains(body, "GetNetworkDefaultGateway"), strings.Contains(body, "GetDNS"), strings.Contains(body, "GetNetworkProtocols"),
		strings.Contains(body, "SetNetworkDefaultGateway"), strings.Contains(body, "SetDNS"), strings.Contains(body, "SetNetworkProtocols"),
		strings.Contains(body, "SetNetworkInterfaces"):
		c.net.handle(w, body)
	case strings.Contains(body, "SystemReboot"):
		reply(w, `<tds:SystemRebootResponse><tds:Message>Rebooting (simulated)</tds:Message></tds:SystemRebootResponse>`)
	case strings.Contains(body, "GetUsers"):
		reply(w, `<tds:GetUsersResponse><tds:User><tt:Username>`+c.user+`</tt:Username><tt:UserLevel>Administrator</tt:UserLevel></tds:User></tds:GetUsersResponse>`)
	case strings.Contains(body, "SetUser"):
		if m := reNewPass.FindStringSubmatch(body); m != nil {
			c.pass = html.UnescapeString(m[1])
		}
		reply(w, `<tds:SetUserResponse/>`)
	case strings.Contains(body, "GetServices"):
		reply(w, `<tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver10/device/wsdl</tds:Namespace><tds:XAddr>`+base+`/onvif/device_service</tds:XAddr></tds:Service><tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>`+base+`/onvif/media2_service</tds:XAddr></tds:Service></tds:GetServicesResponse>`)
	case strings.Contains(body, "GetVideoSourceConfigurationOptions"):
		reply(w, c.rotationOptions(strings.Contains(body, "<tr2:")))
	case strings.Contains(body, "GetVideoSourceConfigurations"):
		reply(w, c.sourceConfigs(strings.Contains(body, "<tr2:")))
	case strings.Contains(body, "SetVideoSourceConfiguration"):
		c.setRotation(w, strings.Contains(body, "<tr2:"), body)
	case strings.Contains(body, "GetServiceCapabilities") && strings.Contains(body, "<tds:"):
		reply(w, `<tds:GetServiceCapabilitiesResponse><tds:Capabilities><tds:Network/><tds:Security/><tds:System/><tds:Misc AuxiliaryCommands="tt:IRLamp|On tt:IRLamp|Off tt:IRLamp|Auto tt:Wiper|On"/></tds:Capabilities></tds:GetServiceCapabilitiesResponse>`)
	case strings.Contains(body, "SendAuxiliaryCommand"):
		log.Printf("camera %d: auxiliary command %s", c.n, between(body, "<tds:AuxiliaryCommand>", "<"))
		reply(w, `<tds:SendAuxiliaryCommandResponse><tds:AuxiliaryCommandResponse>OK</tds:AuxiliaryCommandResponse></tds:SendAuxiliaryCommandResponse>`)
	case strings.Contains(body, "GetMaskOptions"):
		reply(w, `<tr2:GetMaskOptionsResponse xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"><tr2:Options MaxMasks="4" MaxPoints="8"><tt:Types>Color</tt:Types></tr2:Options></tr2:GetMaskOptionsResponse>`)
	case strings.Contains(body, "CreateMask"):
		c.masks++
		log.Printf("camera %d: privacy mask %d drawn (simulated)", c.n, c.masks)
		reply(w, fmt.Sprintf(`<tr2:CreateMaskResponse xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"><tr2:Token>mask%d</tr2:Token></tr2:CreateMaskResponse>`, c.masks))
	case strings.Contains(body, "DeleteMask"):
		reply(w, `<tr2:DeleteMaskResponse xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"/>`)
	case strings.Contains(body, "GetCapabilities"):
		ptz := ""
		if c.ptz {
			ptz = `<tt:PTZ><tt:XAddr>` + base + `/onvif/ptz_service</tt:XAddr></tt:PTZ>`
		}
		reply(w, `<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Events><tt:XAddr>`+base+`/onvif/event_service</tt:XAddr></tt:Events><tt:Imaging><tt:XAddr>`+base+`/onvif/imaging_service</tt:XAddr></tt:Imaging><tt:Media><tt:XAddr>`+base+`/onvif/media_service</tt:XAddr></tt:Media>`+ptz+`</tds:Capabilities></tds:GetCapabilitiesResponse>`)
	case strings.Contains(body, "GetDeviceInformation"):
		reply(w, fmt.Sprintf(`<tds:GetDeviceInformationResponse><tds:Manufacturer>%s</tds:Manufacturer><tds:Model>%s</tds:Model><tds:FirmwareVersion>sim-1.0</tds:FirmwareVersion><tds:SerialNumber>SIM%06d</tds:SerialNumber><tds:HardwareId>sim</tds:HardwareId></tds:GetDeviceInformationResponse>`, c.make(), c.model(), c.n))
	case strings.Contains(body, "GetProfiles"):
		ptzConf := ""
		if c.ptz {
			ptzConf = `<tt:PTZConfiguration token="ptz0"><tt:Name>PTZ</tt:Name></tt:PTZConfiguration>`
		}
		reply(w, `<trt:GetProfilesResponse>`+
			`<trt:Profiles token="hi" fixed="true">`+ptzConf+`<tt:Name>High</tt:Name><tt:VideoSourceConfiguration token="vs"><tt:SourceToken>VideoSource_1</tt:SourceToken></tt:VideoSourceConfiguration><tt:VideoEncoderConfiguration token="enc_hi"><tt:Name>enc_hi</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>`+strconv.Itoa(c.w)+`</tt:Width><tt:Height>`+strconv.Itoa(c.h)+`</tt:Height></tt:Resolution><tt:Quality>70</tt:Quality><tt:RateControl><tt:FrameRateLimit>10</tt:FrameRateLimit><tt:BitrateLimit>2000</tt:BitrateLimit></tt:RateControl><tt:H264><tt:GovLength>20</tt:GovLength><tt:H264Profile>Main</tt:H264Profile></tt:H264></tt:VideoEncoderConfiguration></trt:Profiles>`+
			`<trt:Profiles token="lo" fixed="true"><tt:Name>Low</tt:Name><tt:VideoSourceConfiguration token="vs"><tt:SourceToken>VideoSource_1</tt:SourceToken></tt:VideoSourceConfiguration><tt:VideoEncoderConfiguration token="enc_lo"><tt:Name>enc_lo</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>480</tt:Width><tt:Height>270</tt:Height></tt:Resolution><tt:Quality>50</tt:Quality><tt:RateControl><tt:FrameRateLimit>10</tt:FrameRateLimit><tt:BitrateLimit>512</tt:BitrateLimit></tt:RateControl><tt:H264><tt:GovLength>20</tt:GovLength><tt:H264Profile>Main</tt:H264Profile></tt:H264></tt:VideoEncoderConfiguration></trt:Profiles>`+
			`</trt:GetProfilesResponse>`)
	case strings.Contains(body, "GetStreamUri") && strings.Contains(body, "RtspsUnicast"):
		tok := "hi"
		if m := reToken.FindStringSubmatch(body); m != nil {
			tok = m[1]
		}
		if c.rtsps == "" {
			w.WriteHeader(http.StatusBadRequest)
			reply(w, `<env:Fault><env:Code><env:Value>env:Sender</env:Value></env:Code><env:Reason><env:Text>RTSPS not supported</env:Text></env:Reason></env:Fault>`)
			return
		}
		reply(w, fmt.Sprintf(`<tr2:GetStreamUriResponse xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"><tr2:Uri>%s/sim%d_%s</tr2:Uri></tr2:GetStreamUriResponse>`, c.rtsps, c.n, tok))
	case strings.Contains(body, "GetStreamUri"):
		tok := "hi"
		if m := reToken.FindStringSubmatch(body); m != nil {
			tok = m[1]
		}
		reply(w, fmt.Sprintf(`<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri>%s/sim%d_%s</tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`, c.rtsp, c.n, tok))
	case strings.Contains(body, "GetSnapshotUri"):
		reply(w, `<trt:GetSnapshotUriResponse><trt:MediaUri><tt:Uri>`+base+`/snapshot.jpg</tt:Uri></trt:MediaUri></trt:GetSnapshotUriResponse>`)
	case strings.Contains(body, "GetVideoSources"):
		reply(w, `<trt:GetVideoSourcesResponse><trt:VideoSources token="VideoSource_1"><tt:Framerate>10</tt:Framerate></trt:VideoSources></trt:GetVideoSourcesResponse>`)
	case strings.Contains(body, "GetVideoEncoderConfigurations"):
		reply(w, `<trt:GetVideoEncoderConfigurationsResponse><trt:Configurations token="enc_hi"><tt:Name>enc_hi</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>`+strconv.Itoa(c.w)+`</tt:Width><tt:Height>`+strconv.Itoa(c.h)+`</tt:Height></tt:Resolution><tt:Quality>70</tt:Quality><tt:RateControl><tt:FrameRateLimit>10</tt:FrameRateLimit><tt:BitrateLimit>2000</tt:BitrateLimit></tt:RateControl><tt:H264><tt:GovLength>20</tt:GovLength><tt:H264Profile>Main</tt:H264Profile></tt:H264></trt:Configurations><trt:Configurations token="enc_lo"><tt:Name>enc_lo</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>480</tt:Width><tt:Height>270</tt:Height></tt:Resolution><tt:Quality>50</tt:Quality><tt:RateControl><tt:FrameRateLimit>10</tt:FrameRateLimit><tt:BitrateLimit>512</tt:BitrateLimit></tt:RateControl><tt:H264><tt:GovLength>20</tt:GovLength><tt:H264Profile>Main</tt:H264Profile></tt:H264></trt:Configurations></trt:GetVideoEncoderConfigurationsResponse>`)
	case strings.Contains(body, "GetVideoEncoderConfigurationOptions"):
		reply(w, `<trt:GetVideoEncoderConfigurationOptionsResponse><trt:Options><tt:QualityRange><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:QualityRange><tt:H264><tt:ResolutionsAvailable><tt:Width>`+strconv.Itoa(c.w)+`</tt:Width><tt:Height>`+strconv.Itoa(c.h)+`</tt:Height></tt:ResolutionsAvailable><tt:ResolutionsAvailable><tt:Width>480</tt:Width><tt:Height>270</tt:Height></tt:ResolutionsAvailable><tt:GovLengthRange><tt:Min>1</tt:Min><tt:Max>250</tt:Max></tt:GovLengthRange><tt:FrameRateRange><tt:Min>1</tt:Min><tt:Max>30</tt:Max></tt:FrameRateRange><tt:H264ProfilesSupported>Main</tt:H264ProfilesSupported></tt:H264><tt:Extension><tt:H264><tt:BitrateRange><tt:Min>64</tt:Min><tt:Max>16000</tt:Max></tt:BitrateRange></tt:H264></tt:Extension></trt:Options></trt:GetVideoEncoderConfigurationOptionsResponse>`)
	case strings.Contains(body, "SetVideoEncoderConfiguration"):
		log.Printf("camera %d: stream settings changed", c.n)
		reply(w, `<trt:SetVideoEncoderConfigurationResponse/>`)
	case strings.Contains(body, "<timg:"):
		c.imaging(w, body)
	case strings.Contains(body, "<tptz:"):
		if !c.ptz {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.Contains(body, "GetNodes") {
			// Offers moves in field-of-view units, for click to point.
			reply(w, `<tptz:GetNodesResponse><tptz:PTZNode token="node0"><tt:SupportedPTZSpaces>`+
				`<tt:RelativePanTiltTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationGenericSpace</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange><tt:YRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:YRange></tt:RelativePanTiltTranslationSpace>`+
				`<tt:RelativePanTiltTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationSpaceFov</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange><tt:YRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:YRange></tt:RelativePanTiltTranslationSpace>`+
				`<tt:RelativeZoomTranslationSpace><tt:URI>http://www.onvif.org/ver10/tptz/ZoomSpaces/TranslationGenericSpace</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange></tt:RelativeZoomTranslationSpace>`+
				`</tt:SupportedPTZSpaces></tptz:PTZNode></tptz:GetNodesResponse>`)
			return
		}
		if strings.Contains(body, "RelativeMove") {
			move := body
			if i, j := strings.Index(body, "<tptz:Translation>"), strings.Index(body, "</tptz:Translation>"); i >= 0 && j > i {
				move = body[i+len("<tptz:Translation>") : j]
			}
			log.Printf("camera %d: PTZ RelativeMove %s", c.n, move)
			reply(w, `<tptz:RelativeMoveResponse/>`)
			return
		}
		if strings.Contains(body, "GetPresets") {
			reply(w, `<tptz:GetPresetsResponse><tptz:Preset token="1"><tt:Name>Gate</tt:Name></tptz:Preset><tptz:Preset token="2"><tt:Name>Car park</tt:Name></tptz:Preset></tptz:GetPresetsResponse>`)
			return
		}
		log.Printf("camera %d: PTZ %s", c.n, between(body, "<tptz:", " "))
		reply(w, `<tptz:OkResponse/>`)
	case strings.Contains(body, "GetRelayOutputs"):
		reply(w, `<tds:GetRelayOutputsResponse><tds:RelayOutputs token="RelayOutput_0"><tt:Properties><tt:Mode>Bistable</tt:Mode><tt:DelayTime>PT0S</tt:DelayTime><tt:IdleState>open</tt:IdleState></tt:Properties></tds:RelayOutputs></tds:GetRelayOutputsResponse>`)
	case strings.Contains(body, "SetRelayOutputState"):
		if m := reRelay.FindStringSubmatch(body); m != nil {
			c.relay[m[1]] = m[2] == "active"
			log.Printf("camera %d: relay %s %s", c.n, m[1], m[2])
		}
		reply(w, `<tds:SetRelayOutputStateResponse/>`)
	case strings.Contains(body, "CreatePullPointSubscription"):
		c.pullFrom = time.Now()
		reply(w, `<tev:CreatePullPointSubscriptionResponse><tev:SubscriptionReference><wsa5:Address>`+base+`/onvif/pullpoint</wsa5:Address></tev:SubscriptionReference><tev:CurrentTime>`+time.Now().UTC().Format(time.RFC3339)+`</tev:CurrentTime><tev:TerminationTime>`+time.Now().UTC().Add(time.Minute).Format(time.RFC3339)+`</tev:TerminationTime></tev:CreatePullPointSubscriptionResponse>`)
	case strings.Contains(body, "PullMessages"):
		c.mu.Unlock()
		msgs := c.pull()
		c.mu.Lock()
		reply(w, `<tev:PullMessagesResponse><tev:CurrentTime>`+time.Now().UTC().Format(time.RFC3339)+`</tev:CurrentTime><tev:TerminationTime>`+time.Now().UTC().Add(time.Minute).Format(time.RFC3339)+`</tev:TerminationTime>`+msgs+`</tev:PullMessagesResponse>`)
	case strings.Contains(body, "wsnt:Renew"), strings.Contains(body, "Renew>"):
		reply(w, `<wsnt:RenewResponse><wsnt:TerminationTime>`+time.Now().UTC().Add(time.Minute).Format(time.RFC3339)+`</wsnt:TerminationTime></wsnt:RenewResponse>`)
	case strings.Contains(body, "Unsubscribe"):
		reply(w, `<wsnt:UnsubscribeResponse/>`)
	default:
		log.Printf("camera %d: unhandled request %.200s", c.n, body)
		w.WriteHeader(http.StatusBadRequest)
	}
}

// rotationKinds are the ways a simulated camera can offer to turn its
// picture (see -rotation).
var rotationKinds = []string{"list", "items", "on", "reboot", "media2", "auto", "none"}

// sourceConfigs answers GetVideoSourceConfigurations over Media 1, or
// Media2 when media2, with the camera's rotation. A camera that offers
// rotation only over Media2 doesn't show it over Media 1; one that turns
// by ON alone gives no angle.
func (c *camera) sourceConfigs(media2 bool) string {
	p, ns := "trt", ""
	if media2 {
		p, ns = "tr2", ` xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"`
	}
	rot := ""
	if c.rotation != "none" && (media2 || c.rotation != "media2") {
		mode := c.rotate
		if mode == "" {
			mode = "OFF"
		}
		rot = `<tt:Mode>` + mode + `</tt:Mode>`
		if c.rotation != "on" {
			rot += `<tt:Degree>` + strconv.Itoa(c.degree) + `</tt:Degree>`
		}
		rot = `<tt:Extension><tt:Rotate>` + rot + `</tt:Rotate></tt:Extension>`
	}
	return `<` + p + `:GetVideoSourceConfigurationsResponse` + ns + `><` + p + `:Configurations token="vs"><tt:Name>vs</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>VideoSource_1</tt:SourceToken><tt:Bounds x="0" y="0" width="` +
		strconv.Itoa(c.w) + `" height="` + strconv.Itoa(c.h) + `"/>` + rot + `</` + p + `:Configurations></` + p + `:GetVideoSourceConfigurationsResponse>`
}

// rotationOptions answers GetVideoSourceConfigurationOptions over Media 1,
// or Media2 when media2, the way the camera's -rotation kind says.
func (c *camera) rotationOptions(media2 bool) string {
	p, ns := "trt", ""
	if media2 {
		p, ns = "tr2", ` xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"`
	}
	const onOff = `<tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode>`
	items := `<tt:DegreeList><tt:Items>0</tt:Items><tt:Items>90</tt:Items><tt:Items>180</tt:Items><tt:Items>270</tt:Items></tt:DegreeList>`
	rot := ""
	switch c.rotation {
	case "list":
		rot = `<tt:Rotate>` + onOff + `<tt:DegreeList><tt:Items>90 180 270</tt:Items></tt:DegreeList></tt:Rotate>`
	case "items":
		rot = `<tt:Rotate>` + onOff + items + `</tt:Rotate>`
	case "on":
		rot = `<tt:Rotate>` + onOff + `</tt:Rotate>`
	case "reboot":
		rot = `<tt:Rotate Reboot="true">` + onOff + items + `</tt:Rotate>`
	case "auto":
		rot = `<tt:Rotate>` + onOff + `<tt:Mode>AUTO</tt:Mode>` + items + `</tt:Rotate>`
	case "media2":
		if media2 {
			rot = `<tt:Rotate>` + onOff + items + `</tt:Rotate>`
		}
	}
	if rot != "" {
		rot = `<tt:Extension>` + rot + `</tt:Extension>`
	}
	return `<` + p + `:GetVideoSourceConfigurationOptionsResponse` + ns + `><` + p + `:Options><tt:BoundsRange/><tt:VideoSourceTokensAvailable>VideoSource_1</tt:VideoSourceTokensAvailable>` +
		rot + `</` + p + `:Options></` + p + `:GetVideoSourceConfigurationOptionsResponse>`
}

// setRotation answers SetVideoSourceConfiguration over Media 1, or Media2
// when media2. ON without an angle is half a turn. A camera that offers
// rotation only over Media2 refuses it over Media 1.
func (c *camera) setRotation(w http.ResponseWriter, media2 bool, body string) {
	if c.rotation == "none" || c.rotation == "media2" && !media2 {
		w.WriteHeader(http.StatusBadRequest)
		reply(w, `<env:Fault><env:Code><env:Value>env:Sender</env:Value></env:Code><env:Reason><env:Text>Rotation not supported here</env:Text></env:Reason></env:Fault>`)
		return
	}
	c.rotate = between(body, "<tt:Mode>", "<")
	c.degree = 0
	if d := between(body, "<tt:Degree>", "<"); d != "" {
		c.degree, _ = strconv.Atoi(d)
	} else if c.rotate == "ON" {
		c.degree = 180
	}
	service := "Media 1"
	if media2 {
		service = "Media2"
	}
	log.Printf("camera %d: rotation %s %d over %s", c.n, c.rotate, c.degree, service)
	if c.rotation == "reboot" {
		log.Printf("camera %d: restarting to turn the picture (simulated)", c.n)
	}
	if media2 {
		reply(w, `<tr2:SetVideoSourceConfigurationResponse xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"/>`)
		return
	}
	reply(w, `<trt:SetVideoSourceConfigurationResponse/>`)
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	if j := strings.IndexAny(s, end+">/"); j >= 0 {
		return s[:j]
	}
	return s
}

func (c *camera) imaging(w http.ResponseWriter, body string) {
	if c.picture == nil {
		c.picture = map[string]string{"Brightness": "50", "ColorSaturation": "50", "Contrast": "50", "Sharpness": "50",
			"Focus": "AUTO", "WhiteBalance": "AUTO", "Defogging": "OFF"}
	}
	switch {
	case strings.Contains(body, "GetMoveOptions"):
		reply(w, `<timg:GetMoveOptionsResponse><timg:MoveOptions><tt:Continuous><tt:Speed><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:Speed></tt:Continuous></timg:MoveOptions></timg:GetMoveOptionsResponse>`)
	case strings.Contains(body, "<timg:Move>"):
		log.Printf("camera %d: focus moving at %s", c.n, between(body, "<tt:Speed>", "<"))
		reply(w, `<timg:MoveResponse/>`)
	case strings.Contains(body, "<timg:Stop>"):
		log.Printf("camera %d: focus stopped", c.n)
		reply(w, `<timg:StopResponse/>`)
	case strings.Contains(body, "GetImagingSettings"):
		p := c.picture
		reply(w, `<timg:GetImagingSettingsResponse><timg:ImagingSettings><tt:BacklightCompensation><tt:Mode>OFF</tt:Mode></tt:BacklightCompensation><tt:Brightness>`+p["Brightness"]+`</tt:Brightness><tt:ColorSaturation>`+p["ColorSaturation"]+`</tt:ColorSaturation><tt:Contrast>`+p["Contrast"]+`</tt:Contrast><tt:Focus><tt:AutoFocusMode>`+p["Focus"]+`</tt:AutoFocusMode></tt:Focus><tt:IrCutFilter>AUTO</tt:IrCutFilter><tt:Sharpness>`+p["Sharpness"]+`</tt:Sharpness><tt:WideDynamicRange><tt:Mode>OFF</tt:Mode><tt:Level>50</tt:Level></tt:WideDynamicRange><tt:WhiteBalance><tt:Mode>`+p["WhiteBalance"]+`</tt:Mode></tt:WhiteBalance><tt:Extension><tt:Extension><tt:Extension><tt:Defogging><tt:Mode>`+p["Defogging"]+`</tt:Mode></tt:Defogging></tt:Extension></tt:Extension></tt:Extension></timg:ImagingSettings></timg:GetImagingSettingsResponse>`)
	case strings.Contains(body, "GetOptions"):
		reply(w, `<timg:GetOptionsResponse><timg:ImagingOptions><tt:BacklightCompensation><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode></tt:BacklightCompensation><tt:Brightness><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Brightness><tt:ColorSaturation><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:ColorSaturation><tt:Contrast><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Contrast><tt:Focus><tt:AutoFocusModes>AUTO</tt:AutoFocusModes><tt:AutoFocusModes>MANUAL</tt:AutoFocusModes></tt:Focus><tt:IrCutFilterModes>ON</tt:IrCutFilterModes><tt:IrCutFilterModes>OFF</tt:IrCutFilterModes><tt:IrCutFilterModes>AUTO</tt:IrCutFilterModes><tt:Sharpness><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Sharpness><tt:WideDynamicRange><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:Level><tt:Min>0</tt:Min><tt:Max>100</tt:Max></tt:Level></tt:WideDynamicRange><tt:WhiteBalance><tt:Mode>AUTO</tt:Mode><tt:Mode>MANUAL</tt:Mode></tt:WhiteBalance><tt:Extension><tt:Extension><tt:Extension><tt:DefoggingOptions><tt:Mode>OFF</tt:Mode><tt:Mode>ON</tt:Mode><tt:Mode>AUTO</tt:Mode></tt:DefoggingOptions></tt:Extension></tt:Extension></tt:Extension></timg:ImagingOptions></timg:GetOptionsResponse>`)
	case strings.Contains(body, "SetImagingSettings"):
		for _, m := range reNumber.FindAllStringSubmatch(body, -1) {
			c.picture[m[1]] = m[2]
		}
		for _, m := range reMode.FindAllStringSubmatch(body, -1) {
			c.picture[m[1]] = m[2]
		}
		if m := between(body, "<tt:AutoFocusMode>", "<"); m != "" && strings.Contains(body, "AutoFocusMode") {
			c.picture["Focus"] = m
		}
		log.Printf("camera %d: picture settings changed: %v", c.n, c.picture)
		reply(w, `<timg:SetImagingSettingsResponse/>`)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// pull answers a PullMessages call: it waits a little, like a camera with
// nothing to say, then reports the motion and detections due.
func (c *camera) pull() string {
	time.Sleep(2 * time.Second)
	now := time.Now().UTC()
	at := now.Format(time.RFC3339)
	phase := int(now.Unix()/int64(c.every.Seconds())) + c.n
	sec := now.Unix() % int64(c.every.Seconds())
	var b strings.Builder
	msg := func(topic, data string) {
		fmt.Fprintf(&b, `<wsnt:NotificationMessage><wsnt:Topic Dialect="http://www.onvif.org/ver10/tev/topicExpression/ConcreteSet">%s</wsnt:Topic><wsnt:Message><tt:Message UtcTime="%s" PropertyOperation="Changed"><tt:Source><tt:SimpleItem Name="VideoSourceConfigurationToken" Value="VideoSource_1"/></tt:Source><tt:Data>%s</tt:Data></tt:Message></wsnt:Message></wsnt:NotificationMessage>`, topic, at, data)
	}
	// Motion starts at the start of each period on every other period, for
	// cameras in turn, and stops ten seconds later.
	if phase%2 == 0 {
		switch {
		case sec < 2:
			msg("tns1:VideoSource/MotionAlarm", `<tt:SimpleItem Name="State" Value="true"/>`)
		case sec >= 10 && sec < 12:
			msg("tns1:VideoSource/MotionAlarm", `<tt:SimpleItem Name="State" Value="false"/>`)
		}
	}
	if c.n == 2 && now.Unix()%60 < 2 {
		msg("tns1:RuleEngine/FieldDetector/ObjectsInside", `<tt:SimpleItem Name="ClassTypes" Value="Human"/>`)
	}
	return b.String()
}

// snapshot takes a picture from the camera's own test stream.
func (c *camera) snapshot(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-rtsp_transport", "tcp",
		"-i", fmt.Sprintf("%s/sim%d_hi", c.rtsp, c.n), "-frames:v", "1", "-f", "mjpeg", "-").Output()
	if err != nil || len(out) == 0 {
		http.Error(w, "no picture", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(out)
}

// h264Options encodes the cameras the way real ones do: camera 1 in
// Constrained Baseline (like a phone), camera 2 in High profile (most
// fixed cameras, such as Avigilon and Hikvision) and camera 3 in Main
// profile with B-frames, which some cameras send and WebRTC can't play.
func h264Options(camera int) string {
	switch camera % 3 {
	case 2:
		return "-preset veryfast -profile:v high -bf 0"
	case 0:
		return "-preset veryfast -profile:v main -bf 2"
	default:
		return "-preset ultrafast -tune zerolatency"
	}
}
