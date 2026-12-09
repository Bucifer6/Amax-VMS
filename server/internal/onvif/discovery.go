// Package onvif finds and talks to ONVIF cameras.
package onvif

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"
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

	msgID, err := newUUID()
	if err != nil {
		return nil, err
	}
	if _, err := conn.WriteToUDP(probeMessage(msgID), group); err != nil {
		return nil, fmt.Errorf("send probe: %w", err)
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
	for {
		if ctx.Err() != nil {
			break
		}
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break
			}
			return nil, fmt.Errorf("read probe reply: %w", err)
		}
		devices, err := ParseProbeMatches(buf[:n], msgID)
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
	}

	out := make([]Device, 0, len(found))
	for _, d := range found {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host() < out[j].Host() })
	return out, nil
}

func probeMessage(msgID string) []byte {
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
		`<s:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types></d:Probe></s:Body>` +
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
