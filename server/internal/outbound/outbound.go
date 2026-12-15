// Package outbound makes the HTTP clients the server uses to call
// addresses an admin typed in: webhooks, rule actions and chats, door
// unlock addresses and access control systems.
//
// The server usually sits on the camera network, so such an address must
// not let someone who got hold of an admin session reach what only the
// server can: its own services on this computer (the media server's API,
// for one) and the cloud metadata services, such as 169.254.169.254.
// Clients from this package refuse to connect to those, checking the
// address actually dialled so a name that changes what it points to
// cannot get round it, and don't follow a redirect to another host.
// Private and other link-local addresses (10.x, 192.168.x, 169.254.x and
// so on) are allowed: sirens, I/O boxes and access systems live there,
// some with the address a device gives itself without DHCP.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// AllowLoopback lets clients call this computer itself (127.0.0.1, ::1),
// such as a Node-RED on the same machine. The server sets it from its
// -allow-local-calls option; tests set it to reach their test servers.
var AllowLoopback bool

// ErrRefused is returned for an address the server will not call.
var ErrRefused = errors.New("the server does not call its own addresses or cloud metadata services")

// metadata are the addresses of cloud metadata and credential services.
// Devices that give themselves a link-local address without DHCP take
// one from 169.254.1.0 to 169.254.254.255, outside 169.254.0.x.
var metadata = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, s := range []string{
		"169.254.169.0/24",   // Amazon, Google, Azure, Oracle, OpenStack and most others
		"169.254.170.0/24",   // Amazon ECS and EKS credentials
		"169.254.0.0/24",     // Tencent Cloud
		"fd00:ec2::254/128",  // Amazon EC2 over IPv6
		"fd20:ce::254/128",   // Google Cloud over IPv6
		"100.100.100.200/32", // Alibaba Cloud
		"168.63.129.16/32",   // Azure's host services
	} {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic(err)
		}
		nets = append(nets, n)
	}
	return nets
}()

// Allowed reports whether the server may connect to ip.
func Allowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, m := range metadata {
		if m.Contains(ip) {
			return false
		}
	}
	switch {
	case ip.IsLoopback():
		return AllowLoopback
	case ip.IsUnspecified(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast(), ip.IsMulticast():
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
func Wrap(tr *http.Transport) *http.Transport { return wrap(tr, "") }

// WrapDevice is Wrap for the transport of one device the server was set
// up with, such as a camera at host. Connections to host itself, as it
// was entered, are made as they always were, whatever it is: cameras live
// on private and link-local networks, and test cameras on this computer.
// Any other address, which only a redirect or an address the device
// reports could lead to, is checked as Wrap's are.
func WrapDevice(tr *http.Transport, host string) *http.Transport {
	return wrap(tr, sameName(host))
}

// sameName writes a host name one way for comparing.
func sameName(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

func wrap(tr *http.Transport, own string) *http.Transport {
	guarded := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	plain := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	ours := func(host string) bool { return own != "" && sameName(host) == own }
	var proxies sync.Map // host:port of the proxies in use
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		u, err := proxyFor(r)
		if err != nil || u == nil {
			return u, err
		}
		if !ours(r.URL.Hostname()) {
			if err := Check(r.Context(), r.URL.Hostname()); err != nil {
				return nil, err
			}
		}
		proxies.Store(hostPort(u), true)
		return u, nil
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if _, ok := proxies.Load(addr); ok {
			return plain.DialContext(ctx, network, addr)
		}
		if host, _, err := net.SplitHostPort(addr); err == nil && ours(host) {
			return plain.DialContext(ctx, network, addr)
		}
		return guarded.DialContext(ctx, network, addr)
	}
	return tr
}

// Dialer returns a dialer for the servers an admin sets up for the server
// to use over their own protocols: an email server, an MQTT broker, a
// serial converter's TCP port. Like the HTTP clients it refuses cloud
// metadata services, but it connects to this computer whatever
// -allow-local-calls says, as it always has: a mail relay or broker
// installed alongside is a usual setup, and these protocols wait for the
// other side to speak first or send fixed packets, so they can't drive a
// web service on this computer.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: serviceControl}
}

func serviceControl(network, address string, c syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return control(network, address, c)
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

// maxRedirects bounds the redirects SameHost follows on one call.
const maxRedirects = 5

// SameHost follows a redirect that stays on the host called, such as from
// http to https, or to a result page after a POST, as the web interfaces
// of I/O boxes and door controllers often answer. A redirect to another
// host, or from https to http, comes back as it is, as with NoRedirects:
// the call and its headers never go beyond the address set. Each
// connection is checked as the first one is.
func SameHost(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	first := via[0].URL
	if !strings.EqualFold(req.URL.Hostname(), first.Hostname()) || first.Scheme == "https" && req.URL.Scheme != "https" {
		return http.ErrUseLastResponse
	}
	return nil
}

// Status describes a response that isn't a success, for an error: its
// status, and where a redirect the client didn't follow pointed.
func Status(res *http.Response) string {
	loc := res.Header.Get("Location")
	if res.StatusCode/100 != 3 || loc == "" {
		return res.Status
	}
	if res.Request != nil {
		if u, err := res.Request.URL.Parse(loc); err == nil {
			loc = u.Redacted()
		}
	}
	return fmt.Sprintf("%s, sending the server to %s, which it doesn't follow as it is another address; if that one is right, set it instead", res.Status, loc)
}

// shared is the transport of every Client, so calls reuse connections
// as they did with http.DefaultTransport.
var shared = sync.OnceValue(Transport)

// Client returns a checked client with a timeout that does not follow
// redirects.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: shared(), Timeout: timeout, CheckRedirect: NoRedirects}
}

// DeviceClient returns a checked client with a timeout that follows
// redirects on the same host only (see SameHost), for door unlock
// addresses and rule actions.
func DeviceClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: shared(), Timeout: timeout, CheckRedirect: SameHost}
}
