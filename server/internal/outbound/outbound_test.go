package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	cases := []struct {
		ip       string
		loopback bool // the answer with AllowLoopback set
		want     bool
	}{
		{"169.254.169.254", false, false},
		{"::ffff:169.254.169.254", false, false},
		{"169.254.170.2", false, false},
		{"169.254.0.23", false, false},
		{"fd00:ec2::254", false, false},
		{"fd20:ce::254", false, false},
		{"100.100.100.200", false, false},
		{"168.63.129.16", false, false},
		// Devices that gave themselves an address without DHCP.
		{"169.254.12.34", true, true},
		{"::ffff:169.254.12.34", true, true},
		{"fe80::1", true, true},
		{"0.0.0.0", false, false},
		{"::", false, false},
		{"224.0.0.1", false, false},
		{"127.0.0.1", true, false},
		{"127.1.2.3", true, false},
		{"::1", true, false},
		{"::ffff:127.0.0.1", true, false},
		{"10.1.2.3", true, true},
		{"192.168.1.50", true, true},
		{"172.16.0.9", true, true},
		{"fd12:3456::1", true, true},
		{"8.8.8.8", true, true},
		{"2001:4860:4860::8888", true, true},
	}
	for _, c := range cases {
		AllowLoopback = false
		if got := Allowed(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("Allowed(%s) = %v, want %v", c.ip, got, c.want)
		}
		AllowLoopback = true
		if got := Allowed(net.ParseIP(c.ip)); got != c.loopback {
			t.Errorf("with loopback allowed, Allowed(%s) = %v, want %v", c.ip, got, c.loopback)
		}
	}
	if Allowed(nil) {
		t.Error("no address allowed")
	}
}

func TestClientRefusesThisComputer(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()

	AllowLoopback = false
	// By number and by a name that resolves to this computer.
	for _, u := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		_, err := Client(5 * time.Second).Get(u)
		if !errors.Is(err, ErrRefused) {
			t.Fatalf("GET %s: got %v, want refused", u, err)
		}
		if !strings.Contains(err.Error(), "-allow-local-calls") {
			t.Errorf("the error does not say how to allow it: %v", err)
		}
	}
	if hit {
		t.Fatal("the request reached this computer")
	}

	AllowLoopback = true
	resp, err := Client(5 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !hit {
		t.Fatal("the request did not arrive with loopback allowed")
	}
}

func TestClientRefusesMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if _, err := Client(5 * time.Second).Do(req); !errors.Is(err, ErrRefused) {
		t.Fatalf("got %v, want refused before connecting", err)
	}
	if err := Check(ctx, "169.254.169.254"); !errors.Is(err, ErrRefused) {
		t.Fatalf("Check: got %v", err)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	AllowLoopback = true
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	resp, err := Client(5 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if followed || resp.StatusCode != http.StatusFound {
		t.Fatalf("status %d, followed %v: a redirect must come back as it is", resp.StatusCode, followed)
	}
}

// A device client follows a redirect on the same device, as an I/O box
// answering a POST with a result page does, but not one to another host,
// and says where that one pointed.
func TestDeviceClientFollowsRedirectsOnTheSameHost(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	AllowLoopback = true
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/relay":
			http.Redirect(w, r, "/done", http.StatusSeeOther)
		case "/away":
			http.Redirect(w, r, "http://203.0.113.9/login?token=secret", http.StatusFound)
		}
	}))
	defer srv.Close()
	resp, err := DeviceClient(5*time.Second).Post(srv.URL+"/relay", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.Join(paths, ",") != "POST /relay,GET /done" {
		t.Errorf("status %d after %q", resp.StatusCode, paths)
	}
	resp, err = DeviceClient(5*time.Second).Post(srv.URL+"/away", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("status %d: a redirect to another host must come back as it is", resp.StatusCode)
	}
	if got := Status(resp); !strings.Contains(got, "302 Found, sending the server to http://203.0.113.9/login?token=secret") {
		t.Errorf("Status = %q", got)
	}
}

func TestSameHost(t *testing.T) {
	req := func(u string) *http.Request {
		r, _ := http.NewRequest(http.MethodGet, u, nil)
		return r
	}
	for _, c := range []struct {
		from, to string
		follow   bool
	}{
		{"http://10.0.0.5/relay", "http://10.0.0.5/done", true},
		{"http://10.0.0.5/relay", "https://10.0.0.5/relay", true},
		{"http://io-box.local/relay", "https://IO-BOX.local:8443/relay", true},
		{"https://10.0.0.5/relay", "http://10.0.0.5/relay", false},
		{"http://10.0.0.5/relay", "http://10.0.0.6/relay", false},
		{"http://10.0.0.5/relay", "http://169.254.169.254/latest/meta-data/", false},
	} {
		err := SameHost(req(c.to), []*http.Request{req(c.from)})
		if got := err == nil; got != c.follow {
			t.Errorf("%s to %s: followed %v, want %v (%v)", c.from, c.to, got, c.follow, err)
		}
	}
	via := []*http.Request{req("http://10.0.0.5/a"), req("http://10.0.0.5/b"), req("http://10.0.0.5/c"), req("http://10.0.0.5/d"), req("http://10.0.0.5/e")}
	if err := SameHost(req("http://10.0.0.5/f"), via); err == nil {
		t.Error("followed a sixth redirect")
	}
}

func TestProxiedHostIsChecked(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	defer func(f func(*http.Request) (*url.URL, error)) { proxyFor = f }(proxyFor)
	AllowLoopback = false
	// A proxy on this computer is fine; what it is asked to fetch is
	// checked, as the proxy is what resolves and connects to it.
	var proxied []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied = append(proxied, r.URL.String())
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	proxyFor = func(*http.Request) (*url.URL, error) { return pu, nil }

	c := &http.Client{Transport: Transport(), Timeout: 5 * time.Second}
	if _, err := c.Get("http://169.254.169.254/latest/meta-data/"); !errors.Is(err, ErrRefused) {
		t.Fatalf("metadata through the proxy: got %v, want refused", err)
	}
	resp, err := c.Get("http://10.20.30.40/siren")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(proxied) != 1 || proxied[0] != "http://10.20.30.40/siren" {
		t.Fatalf("the proxy got %q, want only the siren", proxied)
	}
}
