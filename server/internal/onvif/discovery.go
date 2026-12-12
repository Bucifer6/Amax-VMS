// Package onvif finds and talks to ONVIF cameras.
package onvif

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/ipv4"
)

// multicastAddr is the WS-Discovery multicast group and port used by ONVIF devices.
const multicastAddr = "239.255.255.250:3702"

// Device is one camera or encoder that answered a discovery probe.
type Device struct {
	// EndpointID is the device's stable WS-Discovery address, usually urn:uuid:...
	EndpointID string `json:"endpoint_id"`
	// XAddrs are the device service URLs, for example http://192.168.1.20/onvif/device_service.
	XAddrs []string `json:"xaddrs"`
	// Name, Hardware and Location come from the device's ONVIF scopes, when it sends them.
	Name     string `json:"name,omitempty"`
	Hardware string `json:"hardware,omitempty"`
	Location string `json:"location,omitempty"`
	// Profiles lists the ONVIF profiles the device advertises, such as "Streaming" (S) or "T".
	Profiles []string `json:"profiles,omitempty"`
	// Scopes holds every scope URI exactly as received.
	Scopes []string `json:"scopes,omitempty"`
}

// Host returns the host of the first device service URL, or "" when there is none.
func (d Device) Host() string {
	for _, x := range d.XAddrs {
		if u, err := url.Parse(x); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return ""
}

// Discover sends a WS-Discovery probe for ONVIF video devices and collects
// the answers until timeout. It returns devices sorted by host.
func Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	return discoverTo(ctx, timeout, multicastAddr)
}

// discoverTo sends the probe to target, which is the multicast group in
// normal use and a local address in tests.
//
// A multicast packet leaves by one network card only, the one the routing
// table picks, so a server with a second card for a camera network (or a
// VPN or virtual switch, common on Windows) never reached the cameras.
// The probe now goes out of every card that has an IPv4 address, twice,
// for both the video-device and the plain ONVIF-device types, which some
// older cameras answer instead.
func discoverTo(ctx context.Context, timeout time.Duration, target string) ([]Device, error) {
	group, err := net.ResolveUDPAddr("udp4", target)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, fmt.Errorf("open UDP socket: %w", err)
	}
	defer conn.Close()

	var ids []string
	var msgs [][]byte
	for _, types := range probeTypes {
		id, err := newUUID()
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		msgs = append(msgs, probeFor(id, types))
	}
	cards := []*net.Interface{nil} // nil: the card the routing table picks
	if group.IP.IsMulticast() {
		cards = append(cards, multicastCards()...)
	}
	pc := ipv4.NewPacketConn(conn)
	sent := 0
	for round := 0; round < 2; round++ {
		if round > 0 {
			time.Sleep(150 * time.Millisecond) // a second try, in case one was lost
		}
		for _, card := range cards {
			if card != nil && pc.SetMulticastInterface(card) != nil {
				continue
			}
			for _, m := range msgs {
				if _, err := pc.WriteTo(m, nil, group); err == nil {
					sent++
				}
			}
		}
	}
	if sent == 0 {
		return nil, errors.New("send probe: no network card could send it; check the server is connected to the camera network")
	}

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return nil, err
	}

	found := map[string]Device{}
	buf := make([]byte, 64*1024)
	for ctx.Err() == nil {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break
			}
			continue // such as ICMP port unreachable reported on Windows
		}
		for _, id := range ids {
			devices, err := ParseProbeMatches(buf[:n], id)
			if err != nil {
				continue // ignore malformed or unrelated packets
			}
			for _, d := range devices {
				key := d.EndpointID
				if key == "" {
					key = strings.Join(d.XAddrs, " ")
				}
				found[key] = d
			}
			break
		}
	}

	out := make([]Device, 0, len(found))
	for _, d := range found {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host() < out[j].Host() })
	return out, nil
}

// multicastCards lists the network cards that are up, can multicast and
// have an IPv4 address, leaving out loopback.
func multicastCards() []*net.Interface {
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.Interface
	for i := range all {
		c := &all[i]
		if c.Flags&net.FlagUp == 0 || c.Flags&net.FlagMulticast == 0 || c.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := c.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// probeTypes are the device types asked for: ONVIF video devices, and
// ONVIF devices in general, which some older cameras answer instead.
var probeTypes = []string{
	`<d:Types>dn:NetworkVideoTransmitter</d:Types>`,
	`<d:Types xmlns:tds="http://www.onvif.org/ver10/device/wsdl">tds:Device</d:Types>`,
}

func probeMessage(msgID string) []byte { return probeFor(msgID, probeTypes[0]) }

func probeFor(msgID, types string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" ` +
		`xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" ` +
		`xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" ` +
		`xmlns:dn="http://www.onvif.org/ver10/network/wsdl">` +
		`<s:Header>` +
		`<a:Action s:mustUnderstand="1">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</a:Action>` +
		`<a:MessageID>urn:uuid:` + msgID + `</a:MessageID>` +
		`<a:ReplyTo><a:Address>http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous</a:Address></a:ReplyTo>` +
		`<a:To s:mustUnderstand="1">urn:schemas-xmlsoap-org:ws:2005:04:discovery</a:To>` +
		`</s:Header>` +
		`<s:Body><d:Probe>` + types + `</d:Probe></s:Body>` +
		`</s:Envelope>`)
}

type probeEnvelope struct {
	Header struct {
		RelatesTo string `xml:"RelatesTo"`
	} `xml:"Header"`
	Body struct {
		ProbeMatches struct {
			Matches []struct {
				EndpointReference struct {
					Address string `xml:"Address"`
				} `xml:"EndpointReference"`
				Types  string `xml:"Types"`
				Scopes string `xml:"Scopes"`
				XAddrs string `xml:"XAddrs"`
			} `xml:"ProbeMatch"`
		} `xml:"ProbeMatches"`
	} `xml:"Body"`
}

// ParseProbeMatches parses a WS-Discovery ProbeMatches reply. When msgID is
// not empty, a reply whose RelatesTo names a different probe is rejected.
func ParseProbeMatches(data []byte, msgID string) ([]Device, error) {
	var env probeEnvelope
	if err := xml.Unmarshal(data, &env); err != nil {
		return nil, err
	}
	if msgID != "" && env.Header.RelatesTo != "" &&
		strings.TrimPrefix(strings.TrimSpace(env.Header.RelatesTo), "urn:uuid:") != msgID {
		return nil, fmt.Errorf("reply relates to another probe")
	}
	matches := env.Body.ProbeMatches.Matches
	if len(matches) == 0 {
		return nil, fmt.Errorf("no probe matches")
	}
	devices := make([]Device, 0, len(matches))
	for _, m := range matches {
		d := Device{
			EndpointID: strings.TrimSpace(m.EndpointReference.Address),
			XAddrs:     strings.Fields(m.XAddrs),
			Scopes:     strings.Fields(m.Scopes),
		}
		applyScopes(&d)
		devices = append(devices, d)
	}
	return devices, nil
}

// applyScopes fills Name, Hardware, Location and Profiles from ONVIF scope URIs
// such as onvif://www.onvif.org/name/AXIS%20P3268-LVE.
func applyScopes(d *Device) {
	const prefix = "onvif://www.onvif.org/"
	for _, s := range d.Scopes {
		if !strings.HasPrefix(strings.ToLower(s), prefix) {
			continue
		}
		rest := s[len(prefix):]
		kind, value, ok := strings.Cut(rest, "/")
		if !ok {
			continue
		}
		if v, err := url.PathUnescape(value); err == nil {
			value = v
		}
		switch strings.ToLower(kind) {
		case "name":
			d.Name = value
		case "hardware":
			d.Hardware = value
		case "location":
			if d.Location == "" {
				d.Location = value
			}
		case "profile":
			d.Profiles = append(d.Profiles, value)
		}
	}
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
