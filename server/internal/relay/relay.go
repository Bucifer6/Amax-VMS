// Package relay lets apps reach a server from outside its site without a
// VPN or an open port. The server keeps a few outbound connections open to
// a relay; an app asks the relay for the site, and the relay joins the
// app's connection to one of them. The app then speaks TLS straight to the
// server through that pipe, so the relay carries only encrypted bytes and
// the app checks the server's own certificate.
//
// A site is named by its ID: the start of the SHA-256 fingerprint of the
// server's certificate, which the server proves it holds by presenting
// that certificate to the relay. An app that knows the ID can therefore
// check, without asking anyone, that it reached the right server.
package relay

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SiteIDLength is how many hex characters of the fingerprint name a site.
const SiteIDLength = 20

// Protocol is the Upgrade token of relay connections.
const Protocol = "amax-relay"

// Ports an app may open through the relay: the server's API, and the
// media server's WebRTC sign-in, HLS and playback.
var Ports = []string{"api", "webrtc", "hls", "playback"}

// SiteID names the site of a certificate (DER bytes).
func SiteID(certDER []byte) string {
	sum := sha256.Sum256(certDER)
	return hex.EncodeToString(sum[:])[:SiteIDLength]
}

var siteIDPattern = regexp.MustCompile(`^[0-9a-f]{20}$`)

// ValidSiteID reports whether id looks like a site ID.
func ValidSiteID(id string) bool { return siteIDPattern.MatchString(id) }

// Relay is the relay service. Serve it over TLS with client certificates
// requested (tls.RequestClientCert), so servers can present theirs.
type Relay struct {
	// JoinKey is the secret servers need to use this relay; empty lets
	// any server on.
	JoinKey string
	// Sites lists servers approved to use the relay without the join key;
	// nil lets on only servers with the key.
	Sites *Sites
	// AdminKey opens the admin page (/admin), where the owner approves
	// servers and makes enrolment codes; empty turns the page off.
	AdminKey string
	Log      *slog.Logger
	// MaxIdle is how many waiting connections a site may keep: default 8.
	MaxIdle int
	// Wait is how long an app waits for a free connection: default 10s.
	Wait time.Duration
	// Ping is how often waiting connections are checked: default 25s.
	Ping time.Duration

	mu    sync.Mutex
	sites map[string]*site
	limit *rateLimit
}

type site struct {
	idle    []*idleConn
	ready   chan struct{} // closed and replaced when a connection arrives
	waiting int           // apps waiting in take
}

// forget drops a site's record once nothing uses it, so apps asking for
// sites that never connect can't fill the relay's memory. Call with r.mu
// held.
func (r *Relay) forget(id string) {
	if s := r.sites[id]; s != nil && len(s.idle) == 0 && s.waiting == 0 {
		delete(r.sites, id)
	}
}

type idleConn struct {
	conn  net.Conn
	mu    sync.Mutex
	taken bool
	dead  bool
	stop  chan struct{}
}

func (r *Relay) maxIdle() int {
	if r.MaxIdle > 0 {
		return r.MaxIdle
	}
	return 8
}

func (r *Relay) wait() time.Duration {
	if r.Wait > 0 {
		return r.Wait
	}
	return 10 * time.Second
}

func (r *Relay) ping() time.Duration {
	if r.Ping > 0 {
		return r.Ping
	}
	return 25 * time.Second
}

func (r *Relay) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Handler serves the relay's routes.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/site", r.serveSite)
	mux.HandleFunc("GET /v1/connect/{site}/{port}", r.serveConnect)
	mux.HandleFunc("POST /v1/enrol", r.serveEnrol)
	r.adminRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ok\n")
	})
	return mux
}

// serveSite takes a waiting connection from a server.
func (r *Relay) serveSite(w http.ResponseWriter, req *http.Request) {
	if req.TLS == nil || len(req.TLS.PeerCertificates) == 0 {
		http.Error(w, "present the server's certificate", http.StatusUnauthorized)
		return
	}
	id := SiteID(req.TLS.PeerCertificates[0].Raw)
	if r.JoinKey != "" {
		key, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
		switch {
		case key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(r.JoinKey)) == 1:
		case r.Sites != nil && r.Sites.Approved(id):
		case key != "":
			http.Error(w, "wrong join key", http.StatusForbidden)
			return
		default:
			http.Error(w, "this server is not approved on this relay yet", http.StatusForbidden)
			return
		}
	}
	if !upgradeRequested(req) {
		http.Error(w, "upgrade to "+Protocol, http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	s := r.site(id)
	full := len(s.idle) >= r.maxIdle()
	r.mu.Unlock()
	if full {
		http.Error(w, "too many waiting connections", http.StatusTooManyRequests)
		return
	}
	conn, err := upgrade(w)
	if err != nil {
		r.log().Info("relay: cannot take server connection", "err", err)
		return
	}
	ic := &idleConn{conn: conn, stop: make(chan struct{})}
	r.mu.Lock()
	s = r.site(id)
	s.idle = append(s.idle, ic)
	close(s.ready)
	s.ready = make(chan struct{})
	r.mu.Unlock()
	go r.keepAlive(id, ic)
}

// keepAlive pings a waiting connection, so a dead one is noticed and the
// server sees the relay is still there.
func (r *Relay) keepAlive(id string, ic *idleConn) {
	t := time.NewTicker(r.ping())
	defer t.Stop()
	for {
		select {
		case <-ic.stop:
			return
		case <-t.C:
		}
		ic.mu.Lock()
		if ic.taken {
			ic.mu.Unlock()
			return
		}
		ic.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := io.WriteString(ic.conn, "PING\n")
		ic.conn.SetWriteDeadline(time.Time{})
		if err != nil {
			ic.dead = true
			ic.conn.Close()
		}
		ic.mu.Unlock()
		if err != nil {
			r.remove(id, ic)
			return
		}
	}
}

func (r *Relay) remove(id string, ic *idleConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sites[id]
	if s == nil {
		return
	}
	for i, c := range s.idle {
		if c == ic {
			s.idle = append(s.idle[:i], s.idle[i+1:]...)
			break
		}
	}
	r.forget(id)
}

// site returns a site's record, making it. Call with r.mu held.
func (r *Relay) site(id string) *site {
	if r.sites == nil {
		r.sites = map[string]*site{}
	}
	s := r.sites[id]
	if s == nil {
		s = &site{ready: make(chan struct{})}
		r.sites[id] = s
	}
	return s
}

// take waits for a site's waiting connection and claims it.
func (r *Relay) take(ctx context.Context, id string) (*idleConn, error) {
	ctx, cancel := context.WithTimeout(ctx, r.wait())
	defer cancel()
	r.mu.Lock()
	r.site(id).waiting++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if s := r.sites[id]; s != nil {
			s.waiting--
		}
		r.forget(id)
		r.mu.Unlock()
	}()
	for {
		r.mu.Lock()
		s := r.site(id)
		var ic *idleConn
		if n := len(s.idle); n > 0 {
			// The newest is the least likely to have died.
			ic = s.idle[n-1]
			s.idle = s.idle[:n-1]
		}
		ready := s.ready
		r.mu.Unlock()
		if ic != nil {
			ic.mu.Lock()
			ok := !ic.dead
			ic.taken = true
			ic.mu.Unlock()
			close(ic.stop)
			if ok {
				return ic, nil
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("the site is not connected to this relay")
		case <-ready:
		}
	}
}

// serveConnect joins an app to one of the site's waiting connections.
func (r *Relay) serveConnect(w http.ResponseWriter, req *http.Request) {
	id, port := req.PathValue("site"), req.PathValue("port")
	if !ValidSiteID(id) || !validPort(port) {
		http.Error(w, "unknown site or port", http.StatusNotFound)
		return
	}
	if !upgradeRequested(req) {
		http.Error(w, "upgrade to "+Protocol, http.StatusBadRequest)
		return
	}
	ip := remoteIP(req.RemoteAddr)
	if r.limiter().tooMany(ip) {
		http.Error(w, "too many connections; try again in a minute", http.StatusTooManyRequests)
		return
	}
	ic, err := r.take(req.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	// Tell the server what to open and for whom, then join the two.
	ic.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = fmt.Fprintf(ic.conn, "OPEN %s %s\n", port, req.RemoteAddr)
	ic.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		ic.conn.Close()
		http.Error(w, "the site's connection dropped; try again", http.StatusBadGateway)
		return
	}
	app, err := upgrade(w)
	if err != nil {
		ic.conn.Close()
		return
	}
	join(app, ic.conn)
}

func validPort(p string) bool {
	for _, q := range Ports {
		if p == q {
			return true
		}
	}
	return false
}

func upgradeRequested(req *http.Request) bool {
	return strings.EqualFold(req.Header.Get("Upgrade"), Protocol)
}

// upgrade answers 101 and takes the connection over from net/http.
func upgrade(w http.ResponseWriter) (net.Conn, error) {
	h, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("connection cannot be taken over")
	}
	conn, buf, err := h.Hijack()
	if err != nil {
		return nil, err
	}
	// Deadlines net/http set for reading the request no longer apply.
	conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: "+Protocol+"\r\nConnection: Upgrade\r\n\r\n"); err != nil {
		conn.Close()
		return nil, err
	}
	if buf.Reader.Buffered() > 0 {
		// Bytes the client sent after its request belong to the pipe.
		return &bufferedConn{Conn: conn, r: buf.Reader}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// join copies both ways until either side ends, then closes both.
func join(a, b net.Conn) {
	var once sync.Once
	done := func() {
		once.Do(func() {
			a.Close()
			b.Close()
		})
	}
	go func() {
		io.Copy(a, b)
		done()
	}()
	io.Copy(b, a)
	done()
}

func remoteIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func (r *Relay) limiter() *rateLimit {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.limit == nil {
		r.limit = &rateLimit{max: 120, window: time.Minute, seen: map[string][]time.Time{}}
	}
	return r.limit
}

// rateLimit allows max connections per IP in a window: an app opens a few
// at a time, a scanner many.
type rateLimit struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	seen   map[string][]time.Time
}

func (l *rateLimit) tooMany(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	recent := l.seen[ip][:0]
	for _, t := range l.seen[ip] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.max {
		l.seen[ip] = recent
		return true
	}
	l.seen[ip] = append(recent, now)
	if len(l.seen) > 10000 {
		// Forget everyone rather than grow without end.
		l.seen = map[string][]time.Time{}
	}
	return false
}

// CertificateSiteID names the site of a parsed certificate.
func CertificateSiteID(c *x509.Certificate) string { return SiteID(c.Raw) }
