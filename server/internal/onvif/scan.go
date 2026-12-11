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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxScan is the most addresses one range scan covers.
const MaxScan = 1024

// ExpandRange turns a range into addresses: one address (192.168.1.20),
// a subnet (192.168.1.0/24), a span (192.168.1.10-192.168.1.60) or a
// span in the last part (192.168.1.10-60). IPv4 only.
func ExpandRange(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	bad := fmt.Errorf("%q is not an address range; use 192.168.1.0/24, 192.168.1.10-60 or one address", s)
	var first, last uint32
	switch {
	case strings.Contains(s, "/"):
		p, err := netip.ParsePrefix(s)
		if err != nil || !p.Addr().Is4() {
			return nil, bad
		}
		p = p.Masked()
		first = v4(p.Addr())
		last = first | (1<<(32-p.Bits()) - 1)
		if p.Bits() <= 30 {
			// Leave out the network and broadcast addresses.
			first, last = first+1, last-1
		}
	case strings.Contains(s, "-"):
		a, b, _ := strings.Cut(s, "-")
		from, err := netip.ParseAddr(strings.TrimSpace(a))
		if err != nil || !from.Is4() {
			return nil, bad
		}
		b = strings.TrimSpace(b)
		var to netip.Addr
		if n, err := strconv.Atoi(b); err == nil && n >= 0 && n <= 255 {
			x := from.As4()
			x[3] = byte(n)
			to = netip.AddrFrom4(x)
		} else if to, err = netip.ParseAddr(b); err != nil || !to.Is4() {
			return nil, bad
		}
		first, last = v4(from), v4(to)
	default:
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is4() {
			return nil, bad
		}
		first, last = v4(a), v4(a)
	}
	if last < first {
		return nil, fmt.Errorf("the range %q ends before it starts", s)
	}
	if last-first+1 > MaxScan {
		return nil, fmt.Errorf("the range %q has %d addresses; scan at most %d (a /22) at a time", s, last-first+1, MaxScan)
	}
	out := make([]string, 0, last-first+1)
	for n := first; ; n++ {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], n)
		out = append(out, netip.AddrFrom4(b).String())
		if n == last {
			break
		}
	}
	return out, nil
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
	hc := &http.Client{Timeout: timeout}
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
