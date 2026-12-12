package onvif

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPSDeviceURL(t *testing.T) {
	cases := map[string]string{
		"http://10.0.0.5/onvif/device_service":      "https://10.0.0.5/onvif/device_service",
		"http://10.0.0.5:80/onvif/device_service":   "https://10.0.0.5/onvif/device_service",
		"http://10.0.0.5:8080/onvif/device_service": "",
		"https://10.0.0.5/onvif/device_service":     "",
		"http://[fe80::1]/onvif/device_service":     "https://[fe80::1]/onvif/device_service",
	}
	for in, want := range cases {
		if got := HTTPSDeviceURL(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// A camera over HTTPS with its own certificate: the first connection
// trusts and records it; a client pinned to another one is refused.
func TestPinnedHTTPS(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/soap+xml")
		w.Write([]byte(`<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><GetDeviceInformationResponse><Manufacturer>Axis</Manufacturer></GetDeviceInformationResponse></s:Body></s:Envelope>`))
	}))
	defer ts.Close()
	want := Fingerprint(ts.Certificate().Raw)

	c := NewClient(ts.URL+"/onvif/device_service", "u", "p")
	info, err := c.DeviceInformation(context.Background())
	if err != nil || info.Manufacturer != "Axis" {
		t.Fatalf("first use: %v %+v", err, info)
	}
	if c.SeenFingerprint() != want {
		t.Errorf("seen %q, want %q", c.SeenFingerprint(), want)
	}
	if _, err := NewClient(c.DeviceURL, "u", "p").Pin(strings.ToUpper(want)).DeviceInformation(context.Background()); err != nil {
		t.Errorf("pinned to the right certificate: %v", err)
	}
	_, err = NewClient(c.DeviceURL, "u", "p").Pin(strings.Repeat("ab", 32)).DeviceInformation(context.Background())
	if !errors.Is(err, ErrCertificateChanged) {
		t.Errorf("pinned to another certificate: %v, want ErrCertificateChanged", err)
	}
}

// fakeRTSPS answers one RTSP request over TLS.
func fakeRTSPS(t *testing.T, answer string) (string, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.StartTLS() // only to borrow a certificate
	cert := srv.TLS.Certificates[0]
	fp := Fingerprint(srv.Certificate().Raw)
	srv.Close()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				c.Write([]byte(answer))
			}(conn)
		}
	}()
	return "rtsps://" + ln.Addr().String() + "/stream1", fp
}

func TestCheckRTSPS(t *testing.T) {
	u, fp := fakeRTSPS(t, "RTSP/1.0 401 Unauthorized\r\nCSeq: 1\r\n\r\n")
	got, err := CheckRTSPS(context.Background(), u, "")
	if err != nil || got != fp {
		t.Fatalf("first use: %q %v, want %q", got, err, fp)
	}
	if _, err := CheckRTSPS(context.Background(), u, fp); err != nil {
		t.Errorf("pinned: %v", err)
	}
	if _, err := CheckRTSPS(context.Background(), u, strings.Repeat("0", 64)); err == nil {
		t.Error("another certificate accepted")
	}
	h, _ := fakeRTSPS(t, "HTTP/1.1 400 Bad Request\r\n\r\n")
	if _, err := CheckRTSPS(context.Background(), h, ""); err == nil {
		t.Error("an HTTP server taken for RTSP")
	}
	if _, err := CheckRTSPS(context.Background(), "rtsp://127.0.0.1:1/x", ""); err == nil {
		t.Error("plain rtsp accepted")
	}
}

func TestSecureStreamURI(t *testing.T) {
	var asked string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		body := string(b[:n])
		w.Header().Set("Content-Type", "application/soap+xml")
		env := func(inner string) {
			w.Write([]byte(`<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tr2="http://www.onvif.org/ver20/media/wsdl"><s:Body>` + inner + `</s:Body></s:Envelope>`))
		}
		switch {
		case strings.Contains(body, "GetServices"):
			env(`<tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>http://` + r.Host + `/onvif/media2</tds:XAddr></tds:Service></tds:GetServicesResponse>`)
		case strings.Contains(body, "GetStreamUri"):
			asked = body
			env(`<tr2:GetStreamUriResponse><tr2:Uri>rtsps://192.168.0.99:322/axis-media/media.amp?camera=1</tr2:Uri></tr2:GetStreamUriResponse>`)
		}
	}))
	defer ts.Close()
	c := NewClient(ts.URL+"/onvif/device_service", "u", "p")
	got, err := c.SecureStreamURI(context.Background(), "profile_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked, "<tr2:Protocol>RtspsUnicast</tr2:Protocol>") {
		t.Errorf("request did not ask for RTSPS: %s", asked)
	}
	// The camera's own idea of its address is replaced by the one we reached.
	if want := "rtsps://127.0.0.1:322/axis-media/media.amp?camera=1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
