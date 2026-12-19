package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Agent is the server's side: it keeps Pool connections waiting at the
// relay and opens each one an app claims.
type Agent struct {
	// Relay is the relay's address: a host name, host:port or https URL.
	Relay   string
	JoinKey string
	// EnrolCode is a one-time code from the relay's admin page; with no
	// join key the server uses it to join the relay at once instead of
	// waiting for the owner's approval.
	EnrolCode string
	// Name is how the relay's admin page lists this server.
	Name string
	// PendingRetry is how often a server waiting for approval checks
	// again: default 10s.
	PendingRetry time.Duration
	// Cert is the server's own certificate, which names the site.
	Cert tls.Certificate
	// API receives connections for the server's API.
	API *Listener
	// Local maps the other ports to local addresses, such as
	// "webrtc": "127.0.0.1:8889". A port missing here is refused.
	Local map[string]string
	// Pool is how many connections wait at the relay: default 3.
	Pool int
	// RootCAs checks the relay's certificate; nil uses the system's.
	RootCAs *x509.CertPool
	Log     *slog.Logger

	mu        sync.Mutex
	waiting   int
	lastErr   string
	connected time.Time
	pending   bool
	enrolErr  string
	enrolled  time.Time // when enrol last asked
	enrolMu   sync.Mutex
}

// Status is how the agent's link to the relay is.
type Status struct {
	Relay   string `json:"relay"`
	SiteID  string `json:"site_id"`
	Waiting int    `json:"waiting"`
	// Connected is when the link last came up; zero if it never did.
	Connected time.Time `json:"connected_at,omitzero"`
	Error     string    `json:"error,omitempty"`
	// Pending says the relay is waiting for its owner to approve this
	// server; Match is the code the owner sees next to it.
	Pending bool   `json:"pending,omitempty"`
	Match   string `json:"match,omitempty"`
}

// Status reports the link.
func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := Status{Relay: a.Relay, Waiting: a.waiting, Connected: a.connected, Error: a.lastErr, Pending: a.pending && a.waiting == 0}
	if len(a.Cert.Certificate) > 0 {
		st.SiteID = SiteID(a.Cert.Certificate[0])
		if st.Pending {
			st.Match = MatchCode(st.SiteID)
		}
	}
	return st
}

func (a *Agent) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Run keeps the connections up until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	n := a.Pool
	if n <= 0 {
		n = 3
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.worker(ctx)
		}()
	}
	wg.Wait()
}

func (a *Agent) worker(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		conn, r, err := a.dial(ctx)
		if err != nil {
			wait := backoff
			backoff = min(backoff*2, time.Minute)
			var se *statusError
			if errors.As(err, &se) && se.code == http.StatusForbidden && a.JoinKey == "" {
				// Not let on yet: ask to join, with the enrolment code if
				// there is one.
				approved, eerr := a.enrol(ctx)
				if approved {
					backoff = time.Second
					continue
				}
				if eerr != nil {
					err = eerr
				} else {
					err = errors.New("waiting for the relay's owner to approve this server")
					// Check often, so approval shows within seconds.
					wait = a.pendingRetry()
				}
			}
			a.setErr(err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		backoff = time.Second
		a.wait(ctx, conn, r)
	}
}

func (a *Agent) setErr(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := err.Error()
	if a.lastErr != msg {
		a.log().Warn("relay: cannot connect", "relay", a.Relay, "err", err)
	}
	a.lastErr = msg
}

// wait holds a connection until the relay opens it or it dies.
func (a *Agent) wait(ctx context.Context, conn net.Conn, r *bufio.Reader) {
	a.mu.Lock()
	a.waiting++
	a.lastErr = ""
	a.pending = false
	a.connected = time.Now()
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.waiting--
		a.mu.Unlock()
	}()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	for {
		// The relay pings every 25 s; silence means the link is gone.
		conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		line, err := r.ReadString('\n')
		if err != nil {
			conn.Close()
			return
		}
		line = strings.TrimSpace(line)
		if line == "PING" {
			continue
		}
		port, from, ok := parseOpen(line)
		if !ok {
			a.log().Warn("relay: unexpected message", "line", line)
			conn.Close()
			return
		}
		conn.SetReadDeadline(time.Time{})
		stop()
		piped := &bufferedConn{Conn: conn, r: r}
		go a.open(port, from, piped)
		return
	}
}

func parseOpen(line string) (port, from string, ok bool) {
	f := strings.Fields(line)
	if len(f) != 3 || f[0] != "OPEN" || !validPort(f[1]) {
		return "", "", false
	}
	return f[1], f[2], true
}

func (a *Agent) open(port, from string, conn net.Conn) {
	if port == "api" {
		if a.API == nil || !a.API.push(&appConn{Conn: conn, from: tcpAddr(from)}) {
			conn.Close()
		}
		return
	}
	addr, ok := a.Local[port]
	if !ok {
		conn.Close()
		return
	}
	local, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		a.log().Warn("relay: cannot open local port", "port", port, "err", err)
		conn.Close()
		return
	}
	join(conn, local)
}

// dial opens one waiting connection at the relay.
func (a *Agent) dial(ctx context.Context) (net.Conn, *bufio.Reader, error) {
	host, err := Address(a.Relay)
	if err != nil {
		return nil, nil, err
	}
	name, _, _ := net.SplitHostPort(host)
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second},
		Config: &tls.Config{
			ServerName:   name,
			RootCAs:      a.RootCAs,
			Certificates: []tls.Certificate{a.Cert},
			MinVersion:   tls.VersionTLS12,
			NextProtos:   []string{"http/1.1"},
		},
	}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, nil, err
	}
	hdr := "Upgrade: " + Protocol + "\r\nConnection: Upgrade\r\n"
	if a.JoinKey != "" {
		hdr += "Authorization: Bearer " + a.JoinKey + "\r\n"
	}
	r, err := handshake(conn, "/v1/site", name, hdr)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, r, nil
}

// handshake sends an upgrade request and reads the 101 answer.
func handshake(conn net.Conn, path, host, headers string) (*bufio.Reader, error) {
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	defer conn.SetDeadline(time.Time{})
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", path, host, headers); err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		res.Body.Close()
		return nil, &statusError{code: res.StatusCode, msg: strings.TrimSpace(string(msg))}
	}
	return r, nil
}

// statusError is a relay's refusal.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return fmt.Sprintf("relay answered %d: %s", e.code, e.msg) }

// enrol asks the relay to let this server on without the join key, and
// says whether it did. Workers share one answer for a few seconds.
func (a *Agent) enrol(ctx context.Context) (bool, error) {
	a.enrolMu.Lock()
	defer a.enrolMu.Unlock()
	a.mu.Lock()
	code, recent, last := a.EnrolCode, time.Since(a.enrolled) < min(8*time.Second, a.pendingRetry()/2), a.enrolErr
	a.mu.Unlock()
	if recent && code == "" {
		if last != "" {
			return false, errors.New(last)
		}
		return false, nil
	}
	host, err := Address(a.Relay)
	if err != nil {
		return false, err
	}
	name, _, _ := net.SplitHostPort(host)
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			ServerName:   name,
			RootCAs:      a.RootCAs,
			Certificates: []tls.Certificate{a.Cert},
			MinVersion:   tls.VersionTLS12,
		},
		ForceAttemptHTTP2: false,
	}
	defer tr.CloseIdleConnections()
	body, _ := json.Marshal(map[string]string{"name": a.Name, "code": code})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/v1/enrol", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Transport: tr}).Do(req)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.enrolled = time.Now()
	if err != nil {
		a.enrolErr = ""
		return false, err
	}
	defer res.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
	switch res.StatusCode {
	case http.StatusOK:
		a.pending, a.enrolErr, a.EnrolCode = false, "", ""
		a.log().Info("relay: this server may use the relay", "relay", a.Relay)
		return true, nil
	case http.StatusAccepted:
		a.pending, a.enrolErr = true, ""
		return false, nil
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		a.enrolErr = "this relay needs its join key: ask the relay's owner for it"
	default:
		a.enrolErr = strings.TrimSpace(string(msg))
		if a.enrolErr == "" {
			a.enrolErr = res.Status
		}
		if res.StatusCode == http.StatusForbidden && code != "" {
			// A bad code stays bad: wait for approval instead.
			a.EnrolCode = ""
			a.pending = true
		}
	}
	return false, errors.New(a.enrolErr)
}

// Dial opens a pipe to a site's port through a relay, as an app does. The
// caller then speaks TLS to the server over it.
func Dial(ctx context.Context, relay, site, port string, roots *x509.CertPool) (net.Conn, error) {
	host, err := Address(relay)
	if err != nil {
		return nil, err
	}
	name, _, _ := net.SplitHostPort(host)
	d := tls.Dialer{Config: &tls.Config{ServerName: name, RootCAs: roots, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	r, err := handshake(conn, "/v1/connect/"+url.PathEscape(site)+"/"+url.PathEscape(port), name, "Upgrade: "+Protocol+"\r\nConnection: Upgrade\r\n")
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &bufferedConn{Conn: conn, r: r}, nil
}

// Address turns a relay address into host:port, port 443 by default.
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return "", errors.New("the relay address must be a host name or an https:// address")
		}
		s = u.Host
	}
	if s == "" || strings.ContainsAny(s, "/ ") {
		return "", errors.New("the relay address must be a host name, such as relay.example.com")
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		s = net.JoinHostPort(strings.Trim(s, "[]"), "443")
	}
	return s, nil
}

// Listener hands the API's relayed connections to an http.Server.
type Listener struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

// NewListener makes a Listener.
func NewListener() *Listener {
	return &Listener{ch: make(chan net.Conn), done: make(chan struct{})}
}

func (l *Listener) push(c net.Conn) bool {
	select {
	case l.ch <- c:
		return true
	case <-l.done:
		return false
	case <-time.After(10 * time.Second):
		return false
	}
}

// Accept waits for the next relayed connection.
func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close stops Accept.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

// Addr names the listener.
func (l *Listener) Addr() net.Addr { return relayAddr{} }

type relayAddr struct{}

func (relayAddr) Network() string { return "relay" }
func (relayAddr) String() string  { return "relay" }

// appConn is a relayed connection that reports the app's address, so
// sign-in limits and the audit log see the app, not the relay.
type appConn struct {
	net.Conn
	from net.Addr
}

func (c *appConn) RemoteAddr() net.Addr { return c.from }

func tcpAddr(s string) net.Addr {
	// Never loopback: a relayed app must not pass for this computer.
	if ap, err := netip.ParseAddrPort(s); err == nil && !ap.Addr().IsLoopback() && !ap.Addr().IsUnspecified() {
		return net.TCPAddrFromAddrPort(ap)
	}
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1)}
}

func (a *Agent) pendingRetry() time.Duration {
	if a.PendingRetry > 0 {
		return a.PendingRetry
	}
	return 10 * time.Second
}
