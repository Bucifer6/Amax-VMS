package api

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

// fakeSecureCamera is an ONVIF camera on plain HTTP (on a port other
// than 80, so its control can't move to HTTPS) that offers its video
// over RTSPS at whatever address rtsps holds.
type fakeSecureCamera struct {
	srv   *httptest.Server
	mu    sync.Mutex
	rtsps string
}

func newFakeSecureCamera(t *testing.T) *fakeSecureCamera {
	f := &fakeSecureCamera{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSecureCamera) setRTSPS(u string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rtsps = u
}

func (f *fakeSecureCamera) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	w.Header().Set("Content-Type", "application/soap+xml")
	reply := func(inner string) {
		fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tr2="http://www.onvif.org/ver20/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><s:Body>%s</s:Body></s:Envelope>`, inner)
	}
	switch {
	case strings.Contains(body, "GetSystemDateAndTime"):
		reply(`<tds:GetSystemDateAndTimeResponse/>`)
	case strings.Contains(body, "GetCapabilities"):
		reply(`<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Media><tt:XAddr>http://` + r.Host + `/onvif/media</tt:XAddr></tt:Media></tds:Capabilities></tds:GetCapabilitiesResponse>`)
	case strings.Contains(body, "GetServices"):
		reply(`<tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>http://` + r.Host + `/onvif/media2</tds:XAddr></tds:Service></tds:GetServicesResponse>`)
	case strings.Contains(body, "GetProfiles"):
		reply(`<trt:GetProfilesResponse><trt:Profiles token="p1"><tt:Name>Main</tt:Name><tt:VideoEncoderConfiguration><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>1920</tt:Width><tt:Height>1080</tt:Height></tt:Resolution></tt:VideoEncoderConfiguration></trt:Profiles></trt:GetProfilesResponse>`)
	case strings.Contains(body, "RtspsUnicast"):
		f.mu.Lock()
		u := f.rtsps
		f.mu.Unlock()
		reply(`<tr2:GetStreamUriResponse><tr2:Uri>` + u + `</tr2:Uri></tr2:GetStreamUriResponse>`)
	case strings.Contains(body, "GetStreamUri"):
		reply(`<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri>rtsp://127.0.0.1:554/main</tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`)
	default:
		http.Error(w, "unknown call", http.StatusBadRequest)
	}
}

// rtspsServer answers RTSP over TLS with a new certificate of its own.
// It returns its address and that certificate's fingerprint.
func rtspsServer(t *testing.T) (string, string) {
	t.Helper()
	cert, _, err := tlsutil.EnsureCertificate(t.TempDir(), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	fp := onvif.Fingerprint(cert.Certificate[0])
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					if line, err := r.ReadString('\n'); err != nil || line == "\r\n" {
						break
					}
				}
				io.WriteString(c, "RTSP/1.0 401 Unauthorized\r\nCSeq: 1\r\n\r\n")
			}(c)
		}
	}()
	return "rtsps://" + ln.Addr().String() + "/main", fp
}

// The check at each start never lowers a camera's security: before, a
// camera with RTSPS video and HTTP control whose RTSPS port was busy (or
// blocked) at a restart was moved to plain RTSP, and one showing another
// certificate had it pinned without question. Only an admin's own check
// takes a new certificate, and only the admin can move video to plain.
func TestCameraEncryptionCheckNeverLowersSecurity(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	camera := newFakeSecureCamera(t)
	good, goodPin := rtspsServer(t)
	cam := store.Camera{Name: "Gate", DeviceURL: camera.srv.URL + "/onvif/device_service", Username: "admin", Password: "pass",
		Streams: []store.Stream{{ProfileToken: "p1", Name: "Main", RTSPURL: good, TLSFingerprint: goodPin}}}
	if err := s.Store.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	stream := func() store.Stream {
		t.Helper()
		c, err := s.Store.Camera(ctx, cam.ID)
		if err != nil {
			t.Fatal(err)
		}
		return c.Streams[0]
	}

	// RTSPS answers as before: nothing changes.
	camera.setRTSPS(good)
	s.SecureCameras(ctx)
	if st := stream(); st.RTSPURL != good || st.TLSFingerprint != goodPin {
		t.Fatalf("a working camera changed: %+v", st)
	}

	// The RTSPS port doesn't answer at a restart: the stream stays RTSPS.
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone.Close() // a port nothing listens on now
	camera.setRTSPS("rtsps://" + gone.Addr().String() + "/main")
	s.SecureCameras(ctx)
	if st := stream(); st.RTSPURL != good || st.TLSFingerprint != goodPin {
		t.Errorf("RTSPS that didn't answer was replaced: %+v", st)
	}

	// Another certificate (an impostor in the way) is not learnt.
	other, otherPin := rtspsServer(t)
	camera.setRTSPS(other)
	s.SecureCameras(ctx)
	if st := stream(); st.RTSPURL != good || st.TLSFingerprint != goodPin {
		t.Errorf("an automatic check took another certificate: %+v", st)
	}

	// The admin asks for a check: the certificate the camera shows now
	// is taken, and the audit log says so.
	path := fmt.Sprintf("/api/v1/cameras/%d/encryption", cam.ID)
	if res, body := do(t, ts, "POST", path, map[string]any{"video": true}); res.StatusCode != http.StatusOK {
		t.Fatalf("admin check: %d %s", res.StatusCode, body)
	}
	if st := stream(); st.RTSPURL != other || st.TLSFingerprint != otherPin {
		t.Errorf("the admin's check didn't take the new certificate: %+v", st)
	}
	if log, _ := s.Store.AuditLog(ctx, 1); len(log) == 0 || log[0].Action != "camera.encryption" {
		t.Errorf("audit: %+v", log)
	}

	// Only the admin moves video back to plain RTSP.
	if res, body := do(t, ts, "POST", path, map[string]any{"video": false}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"plain_video":true`) {
		t.Fatalf("admin plain: %d %s", res.StatusCode, body)
	}
	if st := stream(); st.RTSPURL != "rtsp://127.0.0.1:554/main" || st.TLSFingerprint != "" {
		t.Errorf("plain video: %+v", st)
	}
}
