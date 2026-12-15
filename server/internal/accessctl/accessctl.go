// Package accessctl connects the server to access control systems that it
// reaches itself, signing in with an integration user the installer makes
// on the system: 2N intercoms and access units (HTTP API), Paxton Net2
// (Local API) and Avigilon ACM (REST API). It finds their doors, pulls
// their events as they happen and opens doors on an operator's request.
package accessctl

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Event is something that happened at a door, in the server's terms.
type Event struct {
	// Door is the door's id in the system.
	Door       string
	Kind       string
	Person     string
	Credential string
	At         time.Time
}

// Connector talks to one access control system.
type Connector interface {
	// Info checks the connection and describes the system, such as its
	// model and firmware.
	Info(ctx context.Context) (string, error)
	// Doors lists the system's doors.
	Doors(ctx context.Context) ([]store.SystemDoor, error)
	// Events sends the system's events to emit as they happen, until ctx
	// ends or the connection fails. since is when the last event the
	// server recorded from the system happened: the connector first
	// reports what happened after it while the server was not connected,
	// going back at most MaxCatchUp. A zero since reports new events only.
	Events(ctx context.Context, since time.Time, emit func(Event)) error
	// Open opens a door for a moment, as a valid card would.
	Open(ctx context.Context, door string) error
}

// MaxCatchUp is how far back a connector looks for events it missed while
// the server was not connected. Older events are not reported: an alarm
// for a door forced hours ago would only be noise by now.
const MaxCatchUp = time.Hour

// catchUpFrom returns when a connector should report missed events from,
// given the last event the server recorded, and whether there is anything
// to catch up on. A last event after now, recorded while the system's
// clock was ahead, says nothing of what was missed: catching up from it
// would drop every event until real time passed it, so there is none.
func catchUpFrom(since, now time.Time) (time.Time, bool) {
	if since.IsZero() || since.After(now) {
		return time.Time{}, false
	}
	if oldest := now.Add(-MaxCatchUp); since.Before(oldest) {
		return oldest, true
	}
	return since, true
}

// ErrCannotOpen means the system does not let the server open doors.
var ErrCannotOpen = errors.New("this system does not let the server open its doors")

// ErrCertificateChanged means the system showed a different certificate
// from the one trusted when it was first reached.
var ErrCertificateChanged = errors.New("the system's certificate has changed since it was first reached; if it was replaced, use Trust new certificate")

// New makes the connector for a system. Its HTTP client trusts the
// certificate pinned for the system, or the first one it sees, which
// Seen then returns.
func New(sys store.AccessSystem) (Connector, *Pin, error) {
	p := &Pin{want: strings.ToLower(sys.Fingerprint)}
	h := &httpClient{
		base: strings.TrimRight(sys.Address, "/"),
		user: sys.Username, pass: sys.Password,
		c: &http.Client{Transport: outbound.Wrap(p.transport()), Timeout: 60 * time.Second,
			// Never follow a redirect with credentials somewhere else.
			CheckRedirect: outbound.NoRedirects},
	}
	switch sys.Kind {
	case store.Access2N:
		return &twoN{h: h, name: sys.Name}, p, nil
	case store.AccessNet2:
		return &net2{h: h, clientID: sys.ClientID}, p, nil
	case store.AccessACM:
		return &acm{h: h}, p, nil
	}
	return nil, nil, fmt.Errorf("unknown access system kind %q", sys.Kind)
}

// Pin holds the certificate a connector trusts.
type Pin struct {
	mu   sync.Mutex
	want string
	seen string
}

// Seen is the certificate the system showed, or "" before HTTPS was used.
func (p *Pin) Seen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen
}

func (p *Pin) verify(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("the system sent no certificate")
	}
	sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
	got := hex.EncodeToString(sum[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.want != "" && p.want != got {
		return ErrCertificateChanged
	}
	p.seen = got
	return nil
}

func (p *Pin) transport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{
		// Access systems sign their own certificates; the certificate is
		// checked by fingerprint instead (trust on first use).
		InsecureSkipVerify: true,
		VerifyConnection:   p.verify,
		MinVersion:         tls.VersionTLS12,
	}
	tr.MaxIdleConnsPerHost = 4
	return tr
}

// httpClient calls a system's API, answering Basic or Digest challenges.
type httpClient struct {
	base, user, pass string
	c                *http.Client
}

// maxBody is the most the server reads of an answer.
const maxBody = 8 << 20

// do sends a request and returns the status and body. Authorization
// says how to sign in: "basic", "digest" (answering the challenge) or ""
// for the caller's own headers.
func (h *httpClient) do(ctx context.Context, method, path string, body []byte, header http.Header, auth string) (int, []byte, error) {
	send := func(authz string) (*http.Response, error) {
		var rd io.Reader
		if body != nil {
			rd = strings.NewReader(string(body))
		}
		req, err := http.NewRequestWithContext(ctx, method, h.base+path, rd)
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		req.Header.Set("User-Agent", "amaxvms")
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		return h.c.Do(req)
	}
	var authz string
	if auth == "basic" {
		req, _ := http.NewRequest(method, h.base, nil)
		req.SetBasicAuth(h.user, h.pass)
		authz = req.Header.Get("Authorization")
	}
	res, err := send(authz)
	if err != nil {
		return 0, nil, cleanErr(err)
	}
	if res.StatusCode == http.StatusUnauthorized && auth == "digest" {
		ch := res.Header.Values("WWW-Authenticate")
		res.Body.Close()
		authz = ""
		for _, c := range ch {
			if strings.HasPrefix(strings.ToLower(c), "digest ") {
				authz = digestAuth(c, h.user, h.pass, method, h.base+path)
				break
			}
		}
		if authz == "" {
			for _, c := range ch {
				if strings.HasPrefix(strings.ToLower(c), "basic") {
					req, _ := http.NewRequest(method, h.base, nil)
					req.SetBasicAuth(h.user, h.pass)
					authz = req.Header.Get("Authorization")
				}
			}
		}
		if authz == "" {
			return http.StatusUnauthorized, nil, errors.New("the system refused the sign-in and offered no way to sign in")
		}
		if res, err = send(authz); err != nil {
			return 0, nil, cleanErr(err)
		}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return res.StatusCode, nil, cleanErr(err)
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return res.StatusCode, b, errors.New("the system refused the integration user's name or password, or the user lacks the rights it needs")
	}
	return res.StatusCode, b, nil
}

// cleanErr makes a transport error readable, keeping a certificate change.
func cleanErr(err error) error {
	if errors.Is(err, ErrCertificateChanged) {
		return ErrCertificateChanged
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return errors.New("the system did not answer in time")
		}
		return fmt.Errorf("cannot reach the system: %v", ue.Err)
	}
	return err
}

// digestAuth answers an HTTP digest challenge (RFC 7616, MD5, qop auth).
func digestAuth(challenge, user, pass, method, uri string) string {
	p := map[string]string{}
	for _, part := range splitParams(challenge[len("Digest "):]) {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			p[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	path := uri
	if u, err := url.Parse(uri); err == nil {
		path = u.RequestURI()
	}
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
	ha1 := h(user + ":" + p["realm"] + ":" + pass)
	ha2 := h(method + ":" + path)
	var b [8]byte
	_, _ = rand.Read(b[:])
	cnonce := hex.EncodeToString(b[:])
	const nc = "00000001"
	qop := ""
	for _, q := range strings.Split(p["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
		}
	}
	var resp string
	if qop != "" {
		resp = h(ha1 + ":" + p["nonce"] + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
	} else {
		resp = h(ha1 + ":" + p["nonce"] + ":" + ha2)
	}
	q := func(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) }
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s"`,
		q(user), q(p["realm"]), q(p["nonce"]), q(path), resp)
	if qop != "" {
		out += fmt.Sprintf(`, qop=%s, nc=%s, cnonce="%s"`, qop, nc, cnonce)
	}
	if o := p["opaque"]; o != "" {
		out += fmt.Sprintf(`, opaque="%s"`, q(o))
	}
	if a := p["algorithm"]; a != "" {
		out += ", algorithm=" + q(a)
	}
	return out
}

// splitParams splits a challenge on commas outside quotes.
func splitParams(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
			cur.WriteRune(r)
		case r == ',' && !quoted:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// sleep waits d or until ctx ends, and reports whether ctx is still live.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
