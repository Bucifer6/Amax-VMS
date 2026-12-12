package onvif

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Cameras sign their HTTPS and RTSPS certificates themselves, so no
// certificate authority vouches for them. The server trusts the
// certificate a camera shows when it is added (trust on first use) and,
// from then on, only that one: its SHA-256 fingerprint is pinned.

// ErrCertificateChanged means a camera showed a different certificate
// from the one pinned when it was added: it was reset or replaced, or
// something is pretending to be it.
var ErrCertificateChanged = errors.New("the camera's certificate has changed since it was added; if it was reset or replaced, use Replace device to trust the new one")

// Fingerprint is the SHA-256 of a certificate in lower-case hex, the form
// MediaMTX's sourceFingerprint takes.
func Fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return hex.EncodeToString(h[:])
}

// pin holds the certificate a client trusts, or records the first one it
// sees when none is pinned yet.
type pin struct {
	mu   sync.Mutex
	want string
	seen string
}

func (p *pin) verify(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("camera sent no certificate")
	}
	got := Fingerprint(cs.PeerCertificates[0].Raw)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.want != "" && !strings.EqualFold(p.want, got) {
		return ErrCertificateChanged
	}
	p.seen = got
	return nil
}

func (p *pin) tlsConfig() *tls.Config {
	return &tls.Config{
		// The certificate is checked by fingerprint instead.
		InsecureSkipVerify: true,
		VerifyConnection:   p.verify,
		// Older cameras only speak TLS 1.0/1.1; video over those is still
		// far better than plain text, so they are allowed for cameras.
		MinVersion: tls.VersionTLS10,
	}
}

func newTransport(p *pin) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = p.tlsConfig()
	tr.MaxIdleConnsPerHost = 2
	return tr
}

// Pin makes the client trust only the camera certificate with this
// fingerprint over HTTPS. Without a pin the client trusts the first
// certificate it sees; SeenFingerprint returns it so it can be saved.
func (c *Client) Pin(fingerprint string) *Client {
	c.pin.mu.Lock()
	c.pin.want = strings.ToLower(strings.TrimSpace(fingerprint))
	c.pin.mu.Unlock()
	return c
}

// SeenFingerprint is the certificate the camera showed over HTTPS, or ""
// when the client has not used HTTPS.
func (c *Client) SeenFingerprint() string {
	c.pin.mu.Lock()
	defer c.pin.mu.Unlock()
	return c.pin.seen
}

// Secure reports whether the client talks to the camera over HTTPS.
func (c *Client) Secure() bool { return strings.HasPrefix(c.DeviceURL, "https://") }

// HTTPSDeviceURL returns the HTTPS form of a plain HTTP device URL on
// the standard port, or "" when there is none to try (it is HTTPS
// already, or uses its own port, which is HTTP only).
func HTTPSDeviceURL(deviceURL string) string {
	u, err := url.Parse(deviceURL)
	if err != nil || u.Scheme != "http" || (u.Port() != "" && u.Port() != "80") {
		return ""
	}
	u.Scheme = "https"
	u.Host = u.Hostname()
	if strings.Contains(u.Host, ":") {
		u.Host = "[" + u.Host + "]"
	}
	return u.String()
}

// SecureStreamURI asks the camera's Media2 service for an RTSPS (RTSP
// over TLS) address for a profile. Cameras without Media2 or without
// RTSPS return an error or a plain rtsp address; the caller then keeps
// plain RTSP.
func (c *Client) SecureStreamURI(ctx context.Context, token string) (string, error) {
	m2, err := c.media2URL(ctx)
	if err != nil {
		return "", err
	}
	var r struct {
		Body struct {
			Resp struct {
				URI string `xml:"Uri"`
			} `xml:"GetStreamUriResponse"`
		} `xml:"Body"`
	}
	req := `<tr2:GetStreamUri><tr2:Protocol>RtspsUnicast</tr2:Protocol><tr2:ProfileToken>` + xmlEscape(token) + `</tr2:ProfileToken></tr2:GetStreamUri>`
	if err := c.call(ctx, m2, true, req, &r); err != nil {
		return "", err
	}
	uri := strings.TrimSpace(r.Body.Resp.URI)
	if !strings.HasPrefix(strings.ToLower(uri), "rtsps://") {
		return "", fmt.Errorf("camera offers no RTSPS address")
	}
	return c.onDeviceHost(uri), nil
}

// onDeviceHost points a stream URL at the host the camera was reached
// on, keeping its port and dropping any credentials in it.
func (c *Client) onDeviceHost(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	du, err := url.Parse(c.DeviceURL)
	if err != nil || du.Hostname() == "" {
		return uri
	}
	port := u.Port()
	u.Host = du.Hostname()
	if strings.Contains(u.Host, ":") {
		u.Host = "[" + u.Host + "]"
	}
	if port != "" {
		u.Host += ":" + port
	}
	u.User = nil
	return u.String()
}

// CheckRTSPS connects to an rtsps address and asks the RTSP server what
// it supports, to be sure the camera really serves video over TLS before
// switching to it. It returns the certificate's fingerprint, which must
// match pinned when that is not "".
func CheckRTSPS(ctx context.Context, rtspsURL, pinned string) (string, error) {
	u, err := url.Parse(rtspsURL)
	if err != nil {
		return "", err
	}
	if u.Scheme != "rtsps" {
		return "", fmt.Errorf("not an rtsps address")
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "322")
	}
	p := &pin{want: strings.ToLower(pinned)}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: p.tlsConfig()}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	clean := *u
	clean.User = nil
	if _, err := fmt.Fprintf(conn, "OPTIONS %s RTSP/1.0\r\nCSeq: 1\r\nUser-Agent: amaxvms\r\n\r\n", clean.String()); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", err
	}
	// Any RTSP answer, even 401, shows an RTSP server speaks TLS there.
	if !strings.HasPrefix(line, "RTSP/1.0 ") {
		return "", fmt.Errorf("no RTSP answer over TLS")
	}
	return p.seen, nil
}
