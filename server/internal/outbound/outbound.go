// Package outbound makes the HTTP clients the server uses to call
// addresses an admin typed in: webhooks, rule actions and chats, door
// unlock addresses and access control systems.
//
// The server usually sits on the camera network, so such an address must
// not let someone who got hold of an admin session reach what only the
// server can: its own services on this computer (the media server's API,
// for one) and link-local addresses, which include the cloud metadata
// service at 169.254.169.254. Clients from this package refuse to connect
// to those, checking the address actually dialled so a name that changes
// what it points to cannot get round it, and never follow a redirect.
// Private addresses (10.x, 192.168.x and so on) are allowed: sirens, I/O
// boxes and access systems live there.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"syscall"
	"time"
)

// AllowLoopback lets clients call this computer itself (127.0.0.1, ::1),
// such as a Node-RED on the same machine. The server sets it from its
// -allow-local-calls option; tests set it to reach their test servers.
var AllowLoopback bool

// ErrRefused is returned for an address the server will not call.
var ErrRefused = errors.New("the server does not call its own or link-local addresses")

// metadata are cloud metadata services outside the link-local range.
var metadata = []net.IP{
	net.ParseIP("fd00:ec2::254"),   // Amazon EC2 over IPv6
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
}

// Allowed reports whether the server may connect to ip.
func Allowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, m := range metadata {
		if ip.Equal(m) {
			return false
		}
	}
	switch {
	case ip.IsLoopback():
		return AllowLoopback
	case ip.IsUnspecified(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast(), ip.IsMulticast():
		return false
	}
	// IPv4 written inside IPv6, such as ::ffff:169.254.169.254, is
	// checked as the IPv4 address it is.
	if v4 := ip.To4(); v4 != nil && len(ip) == net.IPv6len && !ip.Equal(v4) {
		return Allowed(v4)
	}
	return true
}

// control refuses a connection to an address that is not Allowed. The
// dialer calls it with the address it resolved, just before connecting.
func control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); !Allowed(ip) {
		return refused(host, ip)
	}
	return nil
}

// refused says why host, at ip, is not called, and how to allow it when
// it is this computer.
func refused(host string, ip net.IP) error {
	what := host
	if ip != nil && ip.String() != host {
		what = host + " is " + ip.String()
	}
	if ip != nil && ip.IsLoopback() {
		return fmt.Errorf("%w (%s); start the server with -allow-local-calls to let it call this computer", ErrRefused, what)
	}
	return fmt.Errorf("%w (%s)", ErrRefused, what)
}

// proxyFor picks the proxy for a request; tests replace it, as
// http.ProxyFromEnvironment reads the environment only once.
var proxyFor = http.ProxyFromEnvironment

// Transport returns a transport like http.DefaultTransport whose
// connections are checked. A proxy set in the environment is still used:
// the proxy itself may be anywhere, and the request's own host is checked
// before it goes there, as the proxy is what resolves it.
func Transport() *http.Transport {
	return Wrap(http.DefaultTransport.(*http.Transport).Clone())
}

// Wrap checks the connections of a transport made elsewhere, such as one
// with its own TLS settings, and returns it. It replaces the transport's
// Proxy and DialContext.
func Wrap(tr *http.Transport) *http.Transport {
	guarded := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	plain := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	var proxies sync.Map // host:port of the proxies in use
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		u, err := proxyFor(r)
		if err != nil || u == nil {
			return u, err
		}
		if err := Check(r.Context(), r.URL.Hostname()); err != nil {
			return nil, err
		}
		proxies.Store(hostPort(u), true)
		return u, nil
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if _, ok := proxies.Load(addr); ok {
			return plain.DialContext(ctx, network, addr)
		}
		return guarded.DialContext(ctx, network, addr)
	}
	return tr
}

func hostPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	port := "80"
	if u.Scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// Check reports an error when host is, or has an address that is, one the
// server will not call. A name that does not resolve is left for the
// connection to fail on.
func Check(ctx context.Context, host string) error {
	if ip := net.ParseIP(host); ip != nil {
		if !Allowed(ip) {
			return refused(host, ip)
		}
		return nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if !Allowed(a.IP) {
			return refused(host, a.IP)
		}
	}
	return nil
}

// NoRedirects answers a redirect with the redirect itself, so a call
// never ends up somewhere other than the address that was set.
func NoRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// shared is the transport of every Client, so calls reuse connections
// as they did with http.DefaultTransport.
var shared = sync.OnceValue(Transport)

// Client returns a checked client with a timeout that does not follow
// redirects.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: shared(), Timeout: timeout, CheckRedirect: NoRedirects}
}
