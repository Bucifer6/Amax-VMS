package onvif

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
)

// MaxScan is the most addresses one range scan covers.
const MaxScan = 1024

// ExpandRange turns a range into addresses. It takes the forms people
// type: one address (192.168.1.20), a subnet (192.168.1.0/24), a span
// (192.168.1.10-192.168.1.60, also with "to", an en dash or a /24 on
// either end, as in "192.168.1.10/24 - 192.168.1.60/24"), a span in the
// last part (192.168.1.10-60), a whole subnet by wildcard (192.168.1.*,
// 192.168.1.x or just 192.168.1), and several of these separated by
// commas or spaces. IPv4 only.
func ExpandRange(s string) ([]string, error) {
	in := strings.TrimSpace(s)
	bad := fmt.Errorf("%q is not an address range; use 192.168.1.0/24, 192.168.1.10-60, 192.168.1.10-192.168.1.60 or one address", in)
	t := strings.NewReplacer("\u2013", "-", "\u2014", "-", "\u2212", "-", "..", "-", " to ", "-", " TO ", "-", " To ", "-").Replace(in)
	t = spacedDash.ReplaceAllString(t, "-")
	parts := strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' })
	if len(parts) == 0 {
		return nil, bad
	}
	seen := map[uint32]bool{}
	var all []uint32
	for _, p := range parts {
		first, last, err := spanOf(p)
		if err != nil {
			if err == errBadRange {
				return nil, bad
			}
			return nil, err
		}
		// Count in 64 bits: the whole IPv4 space has 2^32 addresses,
		// which wraps to 0 in 32 bits.
		if n := uint64(last) - uint64(first) + 1; n > MaxScan || uint64(len(all))+n > MaxScan {
			return nil, fmt.Errorf("the range %q has more than %d addresses; scan at most %d (a /22) at a time", in, MaxScan, MaxScan)
		}
		for n := first; ; n++ {
			if !seen[n] {
				seen[n] = true
				all = append(all, n)
			}
			if n == last {
				break
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	out := make([]string, len(all))
	for i, n := range all {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], n)
		out[i] = netip.AddrFrom4(b).String()
	}
	return out, nil
}

var (
	spacedDash  = regexp.MustCompile(`\s*-\s*`)
	errBadRange = errors.New("not a range")
)

// spanOf turns one part of a range into its first and last address.
func spanOf(p string) (first, last uint32, err error) {
	if a, b, ok := strings.Cut(p, "-"); ok {
		from, err := parseV4(stripBits(a))
		if err != nil {
			return 0, 0, errBadRange
		}
		b = stripBits(b)
		var to netip.Addr
		if n, err := strconv.Atoi(b); err == nil && n >= 0 && n <= 255 {
			x := from.As4()
			x[3] = byte(n)
			to = netip.AddrFrom4(x)
		} else if to, err = parseV4(b); err != nil {
			return 0, 0, errBadRange
		}
		first, last = v4(from), v4(to)
		if last < first {
			return 0, 0, fmt.Errorf("the range %q ends before it starts", p)
		}
		return first, last, nil
	}
	low := strings.ToLower(p)
	if strings.HasSuffix(low, ".*") || strings.HasSuffix(low, ".x") {
		p = p[:len(p)-2] + ".0/24"
	} else if strings.Count(p, ".") == 2 && !strings.Contains(p, "/") {
		p += ".0/24" // 192.168.1 means the whole subnet
	}
	if strings.Contains(p, "/") {
		pre, err := netip.ParsePrefix(p)
		if err != nil || !pre.Addr().Is4() {
			return 0, 0, errBadRange
		}
		if pre.Bits() < 32-10 { // more than MaxScan addresses
			return 0, 0, fmt.Errorf("the subnet %s has %d addresses; scan at most %d (a /22) at a time", p, uint64(1)<<(32-pre.Bits()), MaxScan)
		}
		pre = pre.Masked()
		first = v4(pre.Addr())
		last = first | (1<<(32-pre.Bits()) - 1)
		if pre.Bits() <= 30 {
			// Leave out the network and broadcast addresses.
			first, last = first+1, last-1
		}
		return first, last, nil
	}
	a, err := parseV4(p)
	if err != nil {
		return 0, 0, errBadRange
	}
	return v4(a), v4(a), nil
}

// stripBits drops a /24 typed after an address that ends a span.
func stripBits(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '/'); i >= 0 {
		return s[:i]
	}
	return s
}

func parseV4(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || !a.Is4() {
		return netip.Addr{}, errBadRange
	}
	return a, nil
}

func v4(a netip.Addr) uint32 {
	b := a.As4()
	return binary.BigEndian.Uint32(b[:])
}

// Scan looks for ONVIF devices at the given addresses, for cameras that
// don't answer the network-wide discovery (another subnet, or multicast
// blocked). Each address gets a WS-Discovery probe of its own; those that
// don't answer are asked for the time over HTTP, which ONVIF devices
// answer without a login.
func Scan(ctx context.Context, hosts []string, timeout time.Duration) ([]Device, error) {
	return scan(ctx, hosts, timeout, 3702, func(h string) string { return "http://" + h + "/onvif/device_service" })
}

func scan(ctx context.Context, hosts []string, timeout time.Duration, probePort int, serviceURL func(string) string) ([]Device, error) {
	if len(hosts) > MaxScan {
		return nil, errors.New("too many addresses")
	}
	found, err := probeEach(ctx, hosts, timeout, probePort)
	if err != nil {
		return nil, err
	}
	answered := map[string]bool{}
	for _, d := range found {
		answered[d.Host()] = true
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 64)
	// A device that redirects is followed on itself only, as in Client.
	hc := &http.Client{Timeout: timeout, CheckRedirect: outbound.SameHost}
	for _, h := range hosts {
		if answered[h] {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			u := serviceURL(h)
			if answersONVIF(ctx, hc, u) {
				mu.Lock()
				found = append(found, Device{EndpointID: u, XAddrs: []string{u}})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return hostLess(found[i].Host(), found[j].Host()) })
	return found, nil
}

func hostLess(a, b string) bool {
	x, errx := netip.ParseAddr(a)
	y, erry := netip.ParseAddr(b)
	if errx == nil && erry == nil {
		return x.Less(y)
	}
	return a < b
}

// probeEach sends a WS-Discovery probe to port on each host from one
// socket and collects the answers until timeout.
func probeEach(ctx context.Context, hosts []string, timeout time.Duration, port int) ([]Device, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, fmt.Errorf("open UDP socket: %w", err)
	}
	defer conn.Close()
	msgID, err := newUUID()
	if err != nil {
		return nil, err
	}
	msg := probeMessage(msgID)
	for _, h := range hosts {
		ip := net.ParseIP(h)
		if ip == nil {
			continue
		}
		// An unreachable address fails on some systems; carry on.
		conn.WriteToUDP(msg, &net.UDPAddr{IP: ip, Port: port})
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetReadDeadline(deadline)
	seen := map[string]Device{}
	buf := make([]byte, 64*1024)
	for ctx.Err() == nil {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				break
			}
			continue // such as ICMP port unreachable reported on Windows
		}
		devices, err := ParseProbeMatches(buf[:n], msgID)
		if err != nil {
			continue
		}
		for _, d := range devices {
			key := d.EndpointID
			if key == "" {
				key = strings.Join(d.XAddrs, " ")
			}
			seen[key] = d
		}
	}
	out := make([]Device, 0, len(seen))
	for _, d := range seen {
		out = append(out, d)
	}
	return out, nil
}

const timeRequest = `<?xml version="1.0" encoding="UTF-8"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" ` +
	`xmlns:tds="http://www.onvif.org/ver10/device/wsdl"><s:Body><tds:GetSystemDateAndTime/></s:Body></s:Envelope>`

// answersONVIF reports whether url is an ONVIF device service: it answers
// GetSystemDateAndTime with a SOAP envelope.
func answersONVIF(ctx context.Context, hc *http.Client, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(timeRequest))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", `application/soap+xml; charset=utf-8`)
	res, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return bytes.Contains(body, []byte("Envelope")) &&
		(bytes.Contains(body, []byte("GetSystemDateAndTimeResponse")) || res.StatusCode == http.StatusUnauthorized || bytes.Contains(body, []byte("Fault")))
}
