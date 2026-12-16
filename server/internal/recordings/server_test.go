package recordings

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewChecksConfig(t *testing.T) {
	ok := Config{Folders: oneRoot("/x"), Authorize: allowAll}
	if _, err := New(ok); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]Config{
		"no folders":         {Authorize: allowAll},
		"no authoriser":      {Folders: oneRoot("/x")},
		"negative stall":     {Folders: oneRoot("/x"), Authorize: allowAll, RootStall: -1},
		"negative reads":     {Folders: oneRoot("/x"), Authorize: allowAll, ReadsPerRoot: -1},
		"negative read time": {Folders: oneRoot("/x"), Authorize: allowAll, ReadTimeout: -1},
		"negative write":     {Folders: oneRoot("/x"), Authorize: allowAll, WriteTimeout: -1},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	s, _ := New(ok)
	if s.rootStall != 5*time.Second || s.readsPerRoot != 8 || s.readTimeout != 10*time.Second ||
		s.writeTimeout != 10*time.Second || len(s.allowOrigins) != 1 || s.allowOrigins[0] != "*" || s.log == nil {
		t.Errorf("defaults %+v", s)
	}
}

// recordingAuth refuses everything and remembers what it was asked.
type recordingAuth struct {
	mu   sync.Mutex
	reqs []AuthRequest
}

func (a *recordingAuth) authorize(_ context.Context, req AuthRequest) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reqs = append(a.reqs, req)
	return errors.New("refused")
}

func TestAuthWithoutCredentialsAnswersAtOnce(t *testing.T) {
	a := &recordingAuth{}
	s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) { c.Authorize = a.authorize })
	delayed := false
	s.authDelay = func() time.Duration { delayed = true; return 10 * time.Second }

	began := time.Now()
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if time.Since(began) > 2*time.Second || delayed {
		t.Errorf("no-credentials answer was delayed")
	}
	if ans.status != http.StatusUnauthorized || ans.header.Get("WWW-Authenticate") != `Basic realm="mediamtx"` {
		t.Errorf("%d %v", ans.status, ans.header)
	}
	if string(ans.body) != `{"status":"error","error":"authentication error"}` {
		t.Errorf("body %s", ans.body)
	}
}

func TestAuthWithWrongCredentialsIsDelayed(t *testing.T) {
	a := &recordingAuth{}
	s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) { c.Authorize = a.authorize })
	s.authDelay = func() time.Duration { return 150 * time.Millisecond }

	target := getURL("path", "cam1_hi", "start", "2008-11-07T11:22:00Z", "duration", "3")
	began := time.Now()
	ans := do(t, s, "GET", target, map[string]string{"Authorization": basicAuth("user", "wrong")})
	if took := time.Since(began); took < 150*time.Millisecond {
		t.Errorf("answered after %v", took)
	}
	if ans.status != http.StatusUnauthorized || ans.header.Get("WWW-Authenticate") != "" {
		t.Errorf("%d %v", ans.status, ans.header)
	}
	if string(ans.body) != `{"status":"error","error":"authentication error"}` {
		t.Errorf("body %s", ans.body)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.reqs) != 1 {
		t.Fatalf("asked %d times", len(a.reqs))
	}
	r := a.reqs[0]
	if r.Action != "playback" || r.Path != "cam1_hi" || r.Query != strings.TrimPrefix(target, "/get?") ||
		!r.IP.Equal(net.IPv4(127, 0, 0, 1)) || r.Credentials != (Credentials{User: "user", Pass: "wrong"}) {
		t.Errorf("auth request %+v", r)
	}
}

func TestAuthCredentialForms(t *testing.T) {
	for header, want := range map[string]Credentials{
		"Bearer myuser:mypass": {User: "myuser", Pass: "mypass"},
		"Bearer some.jwt.here": {Token: "some.jwt.here"},
		basicAuth("u", "p:q"):  {User: "u", Pass: "p:q"},
	} {
		a := &recordingAuth{}
		s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) { c.Authorize = a.authorize })
		do(t, s, "GET", listURL("path", "cam1_hi"), map[string]string{"Authorization": header})
		a.mu.Lock()
		if len(a.reqs) != 1 || a.reqs[0].Credentials != want {
			t.Errorf("%s: %+v", header, a.reqs)
		}
		a.mu.Unlock()
	}
}

func TestAuthDelayEndsWithTheRequest(t *testing.T) {
	a := &recordingAuth{}
	s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) { c.Authorize = a.authorize })
	s.authDelay = func() time.Duration { return time.Minute }

	done := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		s.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+listURL("path", "cam1_hi"), nil)
	req.Header.Set("Authorization", basicAuth("a", "b"))
	if res, err := ts.Client().Do(req); err == nil {
		res.Body.Close()
		t.Fatal("request did not time out")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler still waiting after the client left")
	}
}

func TestNoAuthoriserDenies(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	s := newTestServer(t, roots(a), nil)
	s.authorize = nil

	for _, h := range []map[string]string{nil, {"Authorization": basicAuth("admin", "admin")}} {
		for _, target := range []string{
			listURL("path", "cam1_hi"),
			getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "3"),
		} {
			if ans := do(t, s, "GET", target, h); ans.status != http.StatusUnauthorized {
				t.Errorf("%s %v: %d", target, h, ans.status)
			}
		}
	}
}

func TestRandomAuthDelay(t *testing.T) {
	for range 50 {
		if d := randomAuthDelay(); d < 0 || d >= 4*time.Second {
			t.Fatalf("delay %v", d)
		}
	}
}

func TestErrorsWrap(t *testing.T) {
	if !errors.Is(&notConfiguredError{"x"}, ErrNotConfigured) {
		t.Error("not configured")
	}
	if errors.Is(&notConfiguredError{"x"}, ErrNotFound) {
		t.Error("not configured is not found")
	}
	_, err := newMuxer("avi", io.Discard)
	if !errors.Is(err, ErrBadFormat) || err.Error() != "invalid format: avi" {
		t.Errorf("format: %v", err)
	}
}

func TestFormatUnavailable(t *testing.T) {
	if got := formatUnavailable(nil); got != "" {
		t.Errorf("empty: %q", got)
	}
	got := formatUnavailable([]Unavailable{
		{DiskID: 3},
		{DiskID: 4, From: time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 7200))},
		{DiskID: 5, To: time.Date(2024, 1, 2, 3, 4, 5, 6000, time.UTC)},
	})
	if got != "3, 4;from=2024-01-02T01:04:05Z, 5;to=2024-01-02T03:04:05.000006Z" {
		t.Errorf("got %q", got)
	}

	h := http.Header{}
	setAmaxHeaders(h, nil, 0)
	if len(h) != 0 {
		t.Errorf("headers without anything missing: %v", h)
	}
}

func TestCORS(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) {
		c.AllowOrigins = []string{"https://*.example.com"}
	})

	ans := do(t, s, "OPTIONS", "/list", map[string]string{
		"Origin": "https://app.example.com", "Access-Control-Request-Method": "GET",
	})
	if ans.status != http.StatusNoContent || ans.header.Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Errorf("allowed origin: %d %v", ans.status, ans.header)
	}

	ans = do(t, s, "OPTIONS", "/list", map[string]string{
		"Origin": "https://evil.test", "Access-Control-Request-Method": "GET",
	})
	if ans.header.Get("Access-Control-Allow-Origin") != "" || ans.header.Get("Access-Control-Expose-Headers") != "" {
		t.Errorf("other origin: %v", ans.header)
	}

	ans = do(t, s, "POST", "/list", map[string]string{"Origin": "https://evil.test", "Sec-Fetch-Site": "cross-site"})
	if ans.status != http.StatusForbidden {
		t.Errorf("cross-site POST: %d", ans.status)
	}

	ans = do(t, s, "GET", "/list/", nil)
	if ans.status != http.StatusNotFound || string(ans.body) != "404 page not found" {
		t.Errorf("trailing slash: %d %s", ans.status, ans.body)
	}
}

func TestRejectsEmptyRequestPath(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("OPTIONS", "*", nil)
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d", rec.Code)
	}
}

func selfSigned(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}, pool
}

func TestServeTLSWithHTTP2AndShutdown(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	s := newTestServer(t, roots(a), nil)

	tlsConfig, pool := selfSigned(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, ln, tlsConfig) }()

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2: true,
	}}
	res, err := client.Get("https://" + ln.Addr().String() + listURL("path", "cam1_hi"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.ProtoMajor != 2 {
		t.Errorf("protocol %s, want HTTP/2", res.Proto)
	}
	if res.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"url":"https://`)) {
		t.Errorf("%d %s", res.StatusCode, body)
	}
	if len(tlsConfig.NextProtos) != 0 {
		t.Error("the caller's TLS config was changed")
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
}

// syncBuffer is a log sink that can be read while it is written.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestListenAndServeWaitsForThePort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := busy.Addr().String()

	var logs syncBuffer
	s := newTestServer(t, oneRoot(t.TempDir()), func(c *Config) {
		c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	})
	s.retryEvery = 20 * time.Millisecond
	if l := s.Listening(); l.Up || l.Err != nil || !l.Since.IsZero() {
		t.Errorf("before listening: %+v", l)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- s.ListenAndServe(ctx, addr, nil) }()

	// While it waits for the port, it says why it can't be reached, since
	// it first tried.
	waitFor(t, "the port in use to be reported", func() bool { return s.Listening().Err != nil })
	waiting := s.Listening()
	if waiting.Up || waiting.Addr != addr || !isAddrInUse(waiting.Err) || waiting.Since.IsZero() {
		t.Errorf("while the port is in use: %+v", waiting)
	}
	time.Sleep(150 * time.Millisecond) // several tries
	if n := strings.Count(logs.String(), "port is in use"); n != 1 {
		t.Errorf("logged %d times:\n%s", n, logs.String())
	}
	if l := s.Listening(); l.Up || !l.Since.Equal(waiting.Since) || l.Err == nil {
		t.Errorf("after more tries: %+v, first failed %v", l, waiting.Since)
	}
	busy.Close()

	waitFor(t, "the server to take the port", func() bool {
		res, err := http.Get("http://" + addr + "/nothing")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.Header.Get("Server") == "amaxvms"
	})
	if l := s.Listening(); !l.Up || l.Err != nil || l.Addr != addr || l.Since.Before(waiting.Since) {
		t.Errorf("serving: %+v", l)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("ListenAndServe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not stop")
	}
	// Stopped on purpose: down, but nothing wrong.
	if l := s.Listening(); l.Up || l.Err != nil {
		t.Errorf("stopped: %+v", l)
	}

	// an address that can never work is an error, not a retry.
	err = s.ListenAndServe(context.Background(), "127.0.0.1:notaport", nil)
	if err == nil {
		t.Error("bad address accepted")
	}
	if l := s.Listening(); l.Up || l.Err == nil || l.Err.Error() != err.Error() || l.Addr != "127.0.0.1:notaport" {
		t.Errorf("after a bad address: %+v", l)
	}

	// Stopped while it waits for the port: nothing is wrong any more.
	busy, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	ctx, cancel = context.WithCancel(context.Background())
	go func() { served <- s.ListenAndServe(ctx, busy.Addr().String(), nil) }()
	waitFor(t, "the port in use to be reported", func() bool { return isAddrInUse(s.Listening().Err) })
	cancel()
	if err := <-served; err != nil {
		t.Errorf("ListenAndServe: %v", err)
	}
	if l := s.Listening(); l.Up || l.Err != nil {
		t.Errorf("stopped while waiting: %+v", l)
	}
}

// MediaMTXVersion must name the MediaMTX release the installers ship, and
// no workflow may bundle MediaMTX's newest release ("latest") instead: the
// server serves the recordings that release writes, so a MediaMTX upgrade
// means checking this package in the same change.
func TestMediaMTXVersionMatchesWorkflows(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	workflows, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if len(workflows) == 0 {
		t.Skip("no workflows folder")
	}
	// The script the workflows bundle MediaMTX with, given the version.
	scripts, _ := filepath.Glob(filepath.Join(root, "packaging", "*.sh"))
	pins, latest, err := readMediaMTXPins(append(workflows, scripts...))
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) == 0 {
		t.Error("no MEDIAMTX_VERSION found in the workflows")
	}
	for _, p := range pins {
		if p.version != MediaMTXVersion {
			t.Errorf("%s pins MediaMTX %s, this package follows %s", p.file, p.version, MediaMTXVersion)
		}
	}
	for _, l := range latest {
		t.Errorf("%s can bundle MediaMTX's newest release instead of %s", l, MediaMTXVersion)
	}
}

// The check finds a workflow that can resolve "latest", as release.yml
// could until build step 3a, and leaves other uses of the word alone.
func TestReadMediaMTXPinsFindsLatest(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "release.yml")
	os.WriteFile(release, []byte(`env:
  # Not "latest": pinned to the version the server follows.
  MEDIAMTX_VERSION: v1.22.1
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - run: |
          if [ "$MEDIAMTX_VERSION" = latest ]; then
            MEDIAMTX_VERSION=$(gh api repos/bluenviron/mediamtx/releases/latest --jq .tag_name)
          fi
`), 0o600)
	other := filepath.Join(dir, "client.yml")
	os.WriteFile(other, []byte("env:\n  MEDIAMTX_VERSION: \"latest\"\n"), 0o600)

	pins, latest, err := readMediaMTXPins([]string{release, other})
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 2 || pins[0] != (mtxPin{"release.yml", "v1.22.1"}) || pins[1] != (mtxPin{"client.yml", "latest"}) {
		t.Errorf("pins: %+v", pins)
	}
	want := []string{
		`release.yml:9: if [ "$MEDIAMTX_VERSION" = latest ]; then`,
		`release.yml:10: MEDIAMTX_VERSION=$(gh api repos/bluenviron/mediamtx/releases/latest --jq .tag_name)`,
		`client.yml:2: MEDIAMTX_VERSION: "latest"`,
	}
	if strings.Join(latest, "\n") != strings.Join(want, "\n") {
		t.Errorf("latest:\n%s\nwant:\n%s", strings.Join(latest, "\n"), strings.Join(want, "\n"))
	}

	if _, _, err := readMediaMTXPins([]string{filepath.Join(dir, "missing.yml")}); err == nil {
		t.Error("a file that can't be read was passed over")
	}
}

// mtxPin is a MEDIAMTX_VERSION: line.
type mtxPin struct{ file, version string }

// readMediaMTXPins reads the MEDIAMTX_VERSION: pins in files, and the
// lines that can make them bundle MediaMTX's "latest" release instead.
// Comments are passed over.
func readMediaMTXPins(files []string) (pins []mtxPin, latest []string, err error) {
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, nil, err
		}
		base := filepath.Base(name)
		sc := bufio.NewScanner(bytes.NewReader(b))
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "#") {
				continue
			}
			if v, ok := strings.CutPrefix(line, "MEDIAMTX_VERSION:"); ok {
				pins = append(pins, mtxPin{base, strings.Trim(strings.TrimSpace(v), `"'`)})
			}
			if lower := strings.ToLower(line); strings.Contains(lower, "mediamtx") && strings.Contains(lower, "latest") {
				latest = append(latest, base+":"+strconv.Itoa(n)+": "+line)
			}
		}
		if err := sc.Err(); err != nil {
			return nil, nil, err
		}
	}
	return pins, latest, nil
}
