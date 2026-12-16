package onvif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
)

// ErrUnauthorized means the camera rejected the username or password.
var ErrUnauthorized = errors.New("camera rejected the username or password")

// Client talks to one ONVIF device. Create it with NewClient, then call Connect.
type Client struct {
	DeviceURL string
	Username  string
	Password  string
	HTTP      *http.Client

	mediaURL   string
	eventsURL  string
	ptzURL     string
	imagingURL string
	clockSkew  time.Duration // camera clock minus our clock
	now        func() time.Time
	pin        *pin

	// mu guards digest: the camera's last HTTP digest challenge, once
	// it asked for HTTP digest instead of the WS-Security token.
	mu     sync.Mutex
	digest string
}

// NewClient returns a client for the device service at deviceURL
// (for example http://192.168.1.20/onvif/device_service).
// Over HTTPS it trusts the camera's own certificate: see Pin.
//
// It follows redirects on the camera only, and connects to the camera's
// own address whatever it is, but to no other address the outbound rules
// refuse (this computer, cloud metadata services): a camera, or whatever
// answers at its address, can't send the server elsewhere.
func NewClient(deviceURL, username, password string) *Client {
	p := &pin{}
	host := ""
	if u, err := url.Parse(deviceURL); err == nil {
		host = u.Hostname()
	}
	return &Client{
		DeviceURL: deviceURL,
		Username:  username,
		Password:  password,
		HTTP:      &http.Client{Timeout: 10 * time.Second, Transport: outbound.WrapDevice(newTransport(p), host), CheckRedirect: outbound.SameHost},
		now:       time.Now,
		pin:       p,
	}
}

// DeviceURLForHost turns a host or host:port into the standard ONVIF device service URL.
// A full http(s) URL is returned unchanged.
func DeviceURLForHost(host string) string {
	if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return host
	}
	return "http://" + host + "/onvif/device_service"
}

// DeviceInfo is the result of GetDeviceInformation.
type DeviceInfo struct {
	Manufacturer    string `xml:"Manufacturer" json:"manufacturer"`
	Model           string `xml:"Model" json:"model"`
	FirmwareVersion string `xml:"FirmwareVersion" json:"firmware_version"`
	SerialNumber    string `xml:"SerialNumber" json:"serial_number"`
	HardwareID      string `xml:"HardwareId" json:"hardware_id"`
	// DeviceURL is the address the camera answered on, which may be the
	// HTTPS form of the one asked for, and Fingerprint its pinned HTTPS
	// certificate; ProbeCamera fills them in.
	DeviceURL   string `xml:"-" json:"-"`
	Fingerprint string `xml:"-" json:"-"`
}

// Profile is one media profile with its video encoder settings and RTSP URL.
type Profile struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	Encoding  string `json:"encoding"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	FrameRate int    `json:"frame_rate"`
	Bitrate   int    `json:"bitrate_kbps"`
	StreamURI string `json:"stream_uri"`
	// Fingerprint pins the certificate when StreamURI is rtsps.
	Fingerprint string `json:"-"`
}

// Connect reads the camera's clock (to correct for skew in the password
// digest) and finds its media service.
func (c *Client) Connect(ctx context.Context) error {
	// GetSystemDateAndTime is allowed without credentials on ONVIF
	// devices. A camera that doesn't report its time is taken to be right.
	_, _ = c.ReadClock(ctx)

	var caps struct {
		Body struct {
			Resp struct {
				Caps struct {
					Media struct {
						XAddr string `xml:"XAddr"`
					} `xml:"Media"`
					Events struct {
						XAddr string `xml:"XAddr"`
					} `xml:"Events"`
					PTZ struct {
						XAddr string `xml:"XAddr"`
					} `xml:"PTZ"`
					Imaging struct {
						XAddr string `xml:"XAddr"`
					} `xml:"Imaging"`
				} `xml:"Capabilities"`
			} `xml:"GetCapabilitiesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetCapabilities><tds:Category>All</tds:Category></tds:GetCapabilities>`, &caps); err != nil {
		return err
	}
	c.mediaURL = c.sameHost(strings.TrimSpace(caps.Body.Resp.Caps.Media.XAddr))
	c.eventsURL = c.sameHost(strings.TrimSpace(caps.Body.Resp.Caps.Events.XAddr))
	c.ptzURL = c.sameHost(strings.TrimSpace(caps.Body.Resp.Caps.PTZ.XAddr))
	c.imagingURL = c.sameHost(strings.TrimSpace(caps.Body.Resp.Caps.Imaging.XAddr))
	if c.mediaURL == "" {
		return fmt.Errorf("camera did not report a media service")
	}
	return nil
}

// sameHost rewrites a service URL to use the host we reached the device on.
// Cameras behind NAT or with several interfaces often report an address
// that is not reachable from the server.
func (c *Client) sameHost(service string) string {
	su, err := url.Parse(service)
	if err != nil || su.Host == "" {
		return service
	}
	du, err := url.Parse(c.DeviceURL)
	if err != nil || du.Host == "" {
		return service
	}
	su.Scheme, su.Host = du.Scheme, du.Host
	return su.String()
}

// DeviceInformation returns the manufacturer, model, firmware and serial number.
func (c *Client) DeviceInformation(ctx context.Context) (DeviceInfo, error) {
	var r struct {
		Body struct {
			Resp DeviceInfo `xml:"GetDeviceInformationResponse"`
		} `xml:"Body"`
	}
	err := c.call(ctx, c.DeviceURL, true, `<tds:GetDeviceInformation/>`, &r)
	return r.Body.Resp, err
}

// Profiles returns the camera's media profiles with an RTSP URL for each.
func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	if c.mediaURL == "" {
		return nil, fmt.Errorf("call Connect first")
	}
	var r struct {
		Body struct {
			Resp struct {
				Profiles []struct {
					Token string `xml:"token,attr"`
					Name  string `xml:"Name"`
					Video *struct {
						Encoding   string `xml:"Encoding"`
						Resolution struct {
							Width  int `xml:"Width"`
							Height int `xml:"Height"`
						} `xml:"Resolution"`
						RateControl struct {
							FrameRateLimit int `xml:"FrameRateLimit"`
							BitrateLimit   int `xml:"BitrateLimit"`
						} `xml:"RateControl"`
					} `xml:"VideoEncoderConfiguration"`
				} `xml:"Profiles"`
			} `xml:"GetProfilesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.mediaURL, true, `<trt:GetProfiles/>`, &r); err != nil {
		return nil, err
	}
	var out []Profile
	for _, p := range r.Body.Resp.Profiles {
		if p.Video == nil {
			continue // audio-only or metadata profile
		}
		prof := Profile{
			Token:     p.Token,
			Name:      p.Name,
			Encoding:  p.Video.Encoding,
			Width:     p.Video.Resolution.Width,
			Height:    p.Video.Resolution.Height,
			FrameRate: p.Video.RateControl.FrameRateLimit,
			Bitrate:   p.Video.RateControl.BitrateLimit,
		}
		uri, err := c.streamURI(ctx, p.Token)
		if err != nil {
			return nil, fmt.Errorf("stream URL for profile %q: %w", p.Name, err)
		}
		prof.StreamURI = uri
		out = append(out, prof)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("camera has no video profiles")
	}
	return out, nil
}

func (c *Client) streamURI(ctx context.Context, token string) (string, error) {
	var r struct {
		Body struct {
			Resp struct {
				MediaURI struct {
					URI string `xml:"Uri"`
				} `xml:"MediaUri"`
			} `xml:"GetStreamUriResponse"`
		} `xml:"Body"`
	}
	req := `<trt:GetStreamUri><trt:StreamSetup>` +
		`<tt:Stream>RTP-Unicast</tt:Stream><tt:Transport><tt:Protocol>RTSP</tt:Protocol></tt:Transport>` +
		`</trt:StreamSetup><trt:ProfileToken>` + xmlEscape(token) + `</trt:ProfileToken></trt:GetStreamUri>`
	if err := c.call(ctx, c.mediaURL, true, req, &r); err != nil {
		return "", err
	}
	uri := strings.TrimSpace(r.Body.Resp.MediaURI.URI)
	if uri == "" {
		return "", fmt.Errorf("empty stream URL")
	}
	// Point the RTSP URL at the host we reached, keeping the camera's port.
	uri = c.onDeviceHost(uri)
	return uri, nil
}

func (c *Client) call(ctx context.Context, endpoint string, auth bool, body string, out any) error {
	return c.callWith(ctx, c.HTTP, endpoint, auth, "", body, out)
}

// callWith sends a SOAP request with extra header elements (such as
// WS-Addressing) using the given HTTP client.
//
// It signs in with a WS-Security token. A camera set to take only HTTP
// digest (which every ONVIF device must offer) answers that with a 401
// digest challenge: the request is sent again with digest, and the
// client keeps using digest with the camera's latest challenge.
func (c *Client) callWith(ctx context.Context, hc *http.Client, endpoint string, auth bool, extraHeader, body string, out any) error {
	auth = auth && c.Username != ""
	c.mu.Lock()
	challenge := c.digest
	c.mu.Unlock()
	if !auth {
		challenge = ""
	}
	res, data, err := c.post(ctx, hc, endpoint, auth && challenge == "", challenge, extraHeader, body)
	if err != nil {
		return err
	}
	if auth && res.StatusCode == http.StatusUnauthorized {
		if fresh := digestChallenge(res.Header); fresh != "" {
			c.mu.Lock()
			c.digest = fresh
			c.mu.Unlock()
			if res, data, err = c.post(ctx, hc, endpoint, false, fresh, extraHeader, body); err != nil {
				return err
			}
		}
	}
	if res.StatusCode == http.StatusUnauthorized || isAuthFault(data) {
		return ErrUnauthorized
	}
	if res.StatusCode != http.StatusOK {
		return &FaultError{Status: res.StatusCode, Reason: faultReason(data), Code: faultCode(data)}
	}
	return xml.Unmarshal(data, out)
}

// FaultError is a camera's answer other than 200 OK, with the reason its
// SOAP fault gives (or "no reason given") and its most precise fault
// code without the namespace prefix, such as "PasswordTooWeak" (or "").
type FaultError struct {
	Status int
	Reason string
	Code   string
}

func (e *FaultError) Error() string {
	return fmt.Sprintf("camera returned HTTP %d: %s", e.Status, e.Reason)
}

// digestChallenge returns a response's HTTP digest challenge, if any.
func digestChallenge(h http.Header) string {
	for _, ch := range h.Values("WWW-Authenticate") {
		if strings.HasPrefix(strings.ToLower(ch), "digest ") {
			return ch
		}
	}
	return ""
}

// post sends one SOAP envelope, signed with a WS-Security token when
// wsse is true and with HTTP digest when challenge is set, and reads the
// answer.
func (c *Client) post(ctx context.Context, hc *http.Client, endpoint string, wsse bool, challenge, extraHeader, body string) (*http.Response, []byte, error) {
	header := extraHeader
	if wsse {
		header = c.securityHeader() + header
	}
	env := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" ` +
		`xmlns:tds="http://www.onvif.org/ver10/device/wsdl" ` +
		`xmlns:trt="http://www.onvif.org/ver10/media/wsdl" ` +
		`xmlns:tr2="http://www.onvif.org/ver20/media/wsdl" ` +
		`xmlns:tev="http://www.onvif.org/ver10/events/wsdl" ` +
		`xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl" ` +
		`xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl" ` +
		`xmlns:wsnt="http://docs.oasis-open.org/wsn/b-2" ` +
		`xmlns:wsa="http://www.w3.org/2005/08/addressing" ` +
		`xmlns:tt="http://www.onvif.org/ver10/schema">` +
		`<s:Header>` + header + `</s:Header><s:Body>` + body + `</s:Body></s:Envelope>`

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(env))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", `application/soap+xml; charset=utf-8`)
	if challenge != "" {
		req.Header.Set("Authorization", digestAuth(challenge, c.Username, c.Password, http.MethodPost, endpoint))
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res, data, err
}

// securityHeader builds a WS-Security UsernameToken with a password digest:
// Base64(SHA1(nonce + created + password)).
func (c *Client) securityHeader() string {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	created := c.now().UTC().Add(c.clockSkew).Format("2006-01-02T15:04:05.000Z")
	return `<Security s:mustUnderstand="1" xmlns="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd">` +
		`<UsernameToken><Username>` + xmlEscape(c.Username) + `</Username>` +
		`<Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest">` +
		PasswordDigest(nonce, created, c.Password) + `</Password>` +
		`<Nonce EncodingType="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary">` +
		base64.StdEncoding.EncodeToString(nonce) + `</Nonce>` +
		`<Created xmlns="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd">` + created + `</Created>` +
		`</UsernameToken></Security>`
}

// PasswordDigest computes the WS-Security UsernameToken password digest.
func PasswordDigest(nonce []byte, created, password string) string {
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(password))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func isAuthFault(data []byte) bool {
	s := string(data)
	return strings.Contains(s, "NotAuthorized") || strings.Contains(s, "FailedAuthentication")
}

func faultReason(data []byte) string {
	var f struct {
		Body struct {
			Fault struct {
				Reason struct {
					Text string `xml:"Text"`
				} `xml:"Reason"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}
	if xml.Unmarshal(data, &f) == nil && f.Body.Fault.Reason.Text != "" {
		return f.Body.Fault.Reason.Text
	}
	return "no reason given"
}

// faultCode is a SOAP 1.2 fault's innermost subcode (or its code when it
// has none), without the namespace prefix: ONVIF puts its own errors,
// such as ter:PasswordTooWeak, in the subcodes.
func faultCode(data []byte) string {
	type code struct {
		Value   string `xml:"Value"`
		Subcode *code  `xml:"Subcode"`
	}
	var f struct {
		Body struct {
			Fault struct {
				Code code `xml:"Code"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}
	if xml.Unmarshal(data, &f) != nil {
		return ""
	}
	v := ""
	for c := &f.Body.Fault.Code; c != nil; c = c.Subcode {
		if t := strings.TrimSpace(c.Value); t != "" {
			v = t
		}
	}
	if _, local, ok := strings.Cut(v, ":"); ok {
		v = local
	}
	return v
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
