package relay

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

// setup starts a relay, a site whose API says who called it, and an agent
// linking them.
func setup(t *testing.T, joinKey, agentKey string) (relayAddr string, roots *x509.CertPool, site string, cert tls.Certificate, agent *Agent) {
	t.Helper()
	rel := &Relay{JoinKey: joinKey, Wait: 2 * time.Second, Ping: 50 * time.Millisecond}
	ts := httptest.NewUnstartedServer(rel.Handler())
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	roots = x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	relayAddr = strings.TrimPrefix(ts.URL, "https://")

	cert, _, err := tlsutil.EnsureCertificate(t.TempDir(), []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	site = SiteID(cert.Certificate[0])

	ln := NewListener()
	api := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello "+r.RemoteAddr)
	})}
	go api.Serve(tls.NewListener(ln, tlsutil.ServerConfig(cert)))
	t.Cleanup(func() { api.Close() })

	// A plain local port, standing in for the media server.
	local, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	go func() {
		for {
			c, err := local.Accept()
			if err != nil {
				return
			}
			go func() {
				line, _ := bufio.NewReader(c).ReadString('\n')
				io.WriteString(c, "echo "+line)
				c.Close()
			}()
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	agent = &Agent{Relay: ts.URL, JoinKey: agentKey, Cert: cert, API: ln, Pool: 2, RootCAs: roots,
		Local: map[string]string{"webrtc": local.Addr().String()}}
	go agent.Run(ctx)
	return relayAddr, roots, site, cert, agent
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestAppReachesSiteThroughRelay(t *testing.T) {
	addr, roots, site, cert, agent := setup(t, "join me", "join me")
	waitFor(t, func() bool { return agent.Status().Waiting == 2 })
	if st := agent.Status(); st.SiteID != site || st.Error != "" || st.Connected.IsZero() {
		t.Errorf("status = %+v", st)
	}

	// Several requests in a row, each taking a waiting connection, which
	// the agent replaces.
	for i := 0; i < 4; i++ {
		pipe, err := Dial(context.Background(), addr, site, "api", roots)
		if err != nil {
			t.Fatal(err)
		}
		// TLS goes straight to the server: the app checks its certificate
		// against the site ID it asked for.
		tc := tls.Client(pipe, &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if !strings.HasPrefix(hex.EncodeToString(sum[:]), site) {
				return errors.New("wrong server")
			}
			return nil
		}})
		hc := &http.Client{Transport: &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return tc, nil }}}
		res, err := hc.Get("https://site/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		// The API sees the app's address, never loopback.
		if !strings.HasPrefix(string(body), "hello ") || strings.Contains(string(body), "127.0.0.1") || strings.Contains(string(body), "relay") {
			t.Errorf("body = %q", body)
		}
		if got := tc.ConnectionState().PeerCertificates[0].Raw; string(got) != string(cert.Certificate[0]) {
			t.Error("not the site's certificate")
		}
		hc.CloseIdleConnections()
	}

	// Other ports are joined to the local address.
	pipe, err := Dial(context.Background(), addr, site, "webrtc", roots)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(pipe, "offer\n")
	got, _ := io.ReadAll(pipe)
	if string(got) != "echo offer\n" {
		t.Errorf("webrtc = %q", got)
	}
	// A port the site doesn't serve is closed at once.
	if pipe, err := Dial(context.Background(), addr, site, "hls", roots); err == nil {
		if b, _ := io.ReadAll(pipe); len(b) != 0 {
			t.Errorf("hls = %q", b)
		}
	}
}

func TestRelayRefusals(t *testing.T) {
	addr, roots, site, _, agent := setup(t, "right key", "wrong key")
	waitFor(t, func() bool { return strings.Contains(agent.Status().Error, "403") })
	if _, err := Dial(context.Background(), addr, site, "api", roots); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("site not connected: %v", err)
	}
	if _, err := Dial(context.Background(), addr, "nothex", "api", roots); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("bad site: %v", err)
	}
	if _, err := Dial(context.Background(), addr, site, "ssh", roots); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("bad port: %v", err)
	}
}

func TestAddressAndOpen(t *testing.T) {
	for in, want := range map[string]string{
		"relay.example.com":           "relay.example.com:443",
		"https://relay.example.com/":  "relay.example.com:443",
		"relay.example.com:8443":      "relay.example.com:8443",
		"https://relay.example.com:9": "relay.example.com:9",
	} {
		if got, err := Address(in); err != nil || got != want {
			t.Errorf("Address(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "http://relay.example.com", "relay.example.com/x"} {
		if _, err := Address(bad); err == nil {
			t.Errorf("Address(%q) accepted", bad)
		}
	}
	if p, from, ok := parseOpen("OPEN api 203.0.113.5:4000"); !ok || p != "api" || from != "203.0.113.5:4000" {
		t.Errorf("parseOpen = %q %q %v", p, from, ok)
	}
	if _, _, ok := parseOpen("OPEN ssh 1.2.3.4:5"); ok {
		t.Error("ssh port accepted")
	}
	if a := tcpAddr("127.0.0.1:5"); strings.HasPrefix(a.String(), "127.") {
		t.Errorf("loopback passed through: %v", a)
	}
	if a := tcpAddr("[2001:db8::1]:5"); a.String() != "[2001:db8::1]:5" {
		t.Errorf("v6 = %v", a)
	}
}

func TestRelayForgetsUnknownSites(t *testing.T) {
	r := &Relay{Wait: 20 * time.Millisecond}
	for i := 0; i < 50; i++ {
		if _, err := r.take(context.Background(), fmt.Sprintf("%020x", i)); err == nil {
			t.Fatal("took a connection from a site that never connected")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sites) != 0 {
		t.Errorf("%d site records kept for sites that never connected", len(r.sites))
	}
}
