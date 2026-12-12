package onvif

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// NetworkSettings are a camera's IP settings on its first network port:
// how it gets its address, its gateway and DNS servers, and the ports it
// serves web pages (ONVIF) and video on.
type NetworkSettings struct {
	// Interface is the camera's token for the port; it is sent back
	// unchanged.
	Interface string `json:"interface"`
	Name      string `json:"name"`
	MAC       string `json:"mac"`
	// DHCP is true when the camera asks the network for its address.
	DHCP bool `json:"dhcp"`
	// Address and Prefix are the IPv4 address in use and its subnet as a
	// prefix length (24 is 255.255.255.0).
	Address string `json:"address"`
	Prefix  int    `json:"prefix"`
	Gateway string `json:"gateway"`
	// DNSFromDHCP is true when the DNS servers come from the network.
	DNSFromDHCP bool     `json:"dns_from_dhcp"`
	DNS         []string `json:"dns"`
	// Ports are 0 when the camera did not say, or the protocol is off.
	HTTPPort  int `json:"http_port"`
	HTTPSPort int `json:"https_port"`
	RTSPPort  int `json:"rtsp_port"`
}

// Network reads the camera's IP settings. Only the network ports
// themselves must be readable; a camera that will not give its gateway,
// DNS or protocol ports gets those left empty.
func (c *Client) Network(ctx context.Context) (NetworkSettings, error) {
	var nics struct {
		Body struct {
			Resp struct {
				List []struct {
					Token string `xml:"token,attr"`
					Info  struct {
						Name string `xml:"Name"`
						MAC  string `xml:"HwAddress"`
					} `xml:"Info"`
					IPv4 struct {
						Config struct {
							Manual []struct {
								Address string `xml:"Address"`
								Prefix  int    `xml:"PrefixLength"`
							} `xml:"Manual"`
							FromDHCP struct {
								Address string `xml:"Address"`
								Prefix  int    `xml:"PrefixLength"`
							} `xml:"FromDHCP"`
							DHCP string `xml:"DHCP"`
						} `xml:"Config"`
					} `xml:"IPv4"`
				} `xml:"NetworkInterfaces"`
			} `xml:"GetNetworkInterfacesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetNetworkInterfaces/>`, &nics); err != nil {
		return NetworkSettings{}, err
	}
	if len(nics.Body.Resp.List) == 0 {
		return NetworkSettings{}, fmt.Errorf("the camera listed no network ports")
	}
	// The port the server reaches the camera on, if it lists several.
	host := hostOf(c.DeviceURL)
	pick := 0
	for i, n := range nics.Body.Resp.List {
		for _, m := range n.IPv4.Config.Manual {
			if strings.TrimSpace(m.Address) == host {
				pick = i
			}
		}
		if strings.TrimSpace(n.IPv4.Config.FromDHCP.Address) == host {
			pick = i
		}
	}
	n := nics.Body.Resp.List[pick]
	out := NetworkSettings{
		Interface: strings.TrimSpace(n.Token),
		Name:      strings.TrimSpace(n.Info.Name),
		MAC:       strings.ToUpper(strings.TrimSpace(n.Info.MAC)),
		DHCP:      strings.EqualFold(strings.TrimSpace(n.IPv4.Config.DHCP), "true"),
		DNS:       []string{},
	}
	if out.DHCP && n.IPv4.Config.FromDHCP.Address != "" {
		out.Address = strings.TrimSpace(n.IPv4.Config.FromDHCP.Address)
		out.Prefix = n.IPv4.Config.FromDHCP.Prefix
	} else if len(n.IPv4.Config.Manual) > 0 {
		out.Address = strings.TrimSpace(n.IPv4.Config.Manual[0].Address)
		out.Prefix = n.IPv4.Config.Manual[0].Prefix
	}

	var gw struct {
		Body struct {
			Resp struct {
				GW struct {
					IPv4 []string `xml:"IPv4Address"`
				} `xml:"NetworkGateway"`
			} `xml:"GetNetworkDefaultGatewayResponse"`
		} `xml:"Body"`
	}
	if c.call(ctx, c.DeviceURL, true, `<tds:GetNetworkDefaultGateway/>`, &gw) == nil && len(gw.Body.Resp.GW.IPv4) > 0 {
		out.Gateway = strings.TrimSpace(gw.Body.Resp.GW.IPv4[0])
	}

	type dnsAddr struct {
		IPv4 string `xml:"IPv4Address"`
	}
	var dns struct {
		Body struct {
			Resp struct {
				Info struct {
					FromDHCP string    `xml:"FromDHCP"`
					DHCP     []dnsAddr `xml:"DNSFromDHCP"`
					Manual   []dnsAddr `xml:"DNSManual"`
				} `xml:"DNSInformation"`
			} `xml:"GetDNSResponse"`
		} `xml:"Body"`
	}
	if c.call(ctx, c.DeviceURL, true, `<tds:GetDNS/>`, &dns) == nil {
		info := dns.Body.Resp.Info
		out.DNSFromDHCP = strings.EqualFold(strings.TrimSpace(info.FromDHCP), "true")
		list := info.Manual
		if out.DNSFromDHCP {
			list = info.DHCP
		}
		for _, a := range list {
			if ip := strings.TrimSpace(a.IPv4); ip != "" {
				out.DNS = append(out.DNS, ip)
			}
		}
	}

	protos, err := c.protocols(ctx)
	if err == nil {
		for _, p := range protos {
			if !p.Enabled || len(p.Ports) == 0 {
				continue
			}
			switch strings.ToUpper(p.Name) {
			case "HTTP":
				out.HTTPPort = p.Ports[0]
			case "HTTPS":
				out.HTTPSPort = p.Ports[0]
			case "RTSP":
				out.RTSPPort = p.Ports[0]
			}
		}
	}
	return out, nil
}

type protocol struct {
	Name    string `xml:"Name"`
	Enabled bool   `xml:"Enabled"`
	Ports   []int  `xml:"Port"`
}

func (c *Client) protocols(ctx context.Context) ([]protocol, error) {
	var r struct {
		Body struct {
			Resp struct {
				List []protocol `xml:"NetworkProtocols"`
			} `xml:"GetNetworkProtocolsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetNetworkProtocols/>`, &r); err != nil {
		return nil, err
	}
	return r.Body.Resp.List, nil
}

// CheckNetwork says what is wrong with network settings before they are
// sent to a camera; nil means they look sound.
func CheckNetwork(n NetworkSettings) error {
	if !n.DHCP {
		a, err := netip.ParseAddr(n.Address)
		if err != nil || !a.Is4() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() {
			return fmt.Errorf("the IP address must be an IPv4 address such as 192.168.1.50")
		}
		if n.Prefix < 1 || n.Prefix > 30 {
			return fmt.Errorf("the subnet mask is not valid")
		}
		pre := netip.PrefixFrom(a, n.Prefix).Masked()
		if a == pre.Addr() {
			return fmt.Errorf("%s is the network's own address, not one for a camera", a)
		}
		if n.Gateway != "" {
			g, err := netip.ParseAddr(n.Gateway)
			if err != nil || !g.Is4() {
				return fmt.Errorf("the gateway must be an IPv4 address")
			}
			if !pre.Contains(g) {
				return fmt.Errorf("the gateway %s is not in the camera's subnet %s", g, pre)
			}
			if g == a {
				return fmt.Errorf("the gateway can't be the camera's own address")
			}
		}
	}
	if !n.DNSFromDHCP {
		if len(n.DNS) > 3 {
			return fmt.Errorf("give at most 3 DNS servers")
		}
		for _, d := range n.DNS {
			if a, err := netip.ParseAddr(d); err != nil || !a.Is4() {
				return fmt.Errorf("the DNS server %q is not an IPv4 address", d)
			}
		}
	}
	ports := map[int]string{}
	for _, p := range []struct {
		name string
		port int
	}{{"HTTP", n.HTTPPort}, {"HTTPS", n.HTTPSPort}, {"RTSP", n.RTSPPort}} {
		if p.port == 0 {
			continue
		}
		if p.port < 1 || p.port > 65535 {
			return fmt.Errorf("the %s port must be from 1 to 65535", p.name)
		}
		if other, ok := ports[p.port]; ok {
			return fmt.Errorf("the %s and %s ports can't both be %d", other, p.name, p.port)
		}
		ports[p.port] = p.name
	}
	return nil
}

// SetNetwork changes the camera's IP settings from old to want, sending
// only what differs. The address goes last, since the camera may stop
// answering on the old one at once. It reports whether the camera said it
// must restart for the change to take effect.
func (c *Client) SetNetwork(ctx context.Context, old, want NetworkSettings) (rebootNeeded bool, err error) {
	if err := CheckNetwork(want); err != nil {
		return false, err
	}
	var empty struct{}
	if want.DNSFromDHCP != old.DNSFromDHCP || (!want.DNSFromDHCP && !slices.Equal(want.DNS, old.DNS)) {
		body := `<tds:SetDNS><tds:FromDHCP>` + strconv.FormatBool(want.DNSFromDHCP) + `</tds:FromDHCP>`
		if !want.DNSFromDHCP {
			for _, d := range want.DNS {
				body += `<tds:DNSManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>` + xmlEscape(d) + `</tt:IPv4Address></tds:DNSManual>`
			}
		}
		body += `</tds:SetDNS>`
		if err := c.call(ctx, c.DeviceURL, true, body, &empty); err != nil {
			return false, fmt.Errorf("DNS: %w", err)
		}
	}
	if !want.DHCP && want.Gateway != old.Gateway && want.Gateway != "" {
		body := `<tds:SetNetworkDefaultGateway><tds:IPv4Address>` + xmlEscape(want.Gateway) + `</tds:IPv4Address></tds:SetNetworkDefaultGateway>`
		if err := c.call(ctx, c.DeviceURL, true, body, &empty); err != nil {
			return false, fmt.Errorf("gateway: %w", err)
		}
	}
	if want.HTTPPort != old.HTTPPort || want.HTTPSPort != old.HTTPSPort || want.RTSPPort != old.RTSPPort {
		body := `<tds:SetNetworkProtocols>`
		for _, p := range []struct {
			name     string
			from, to int
		}{{"HTTP", old.HTTPPort, want.HTTPPort}, {"HTTPS", old.HTTPSPort, want.HTTPSPort}, {"RTSP", old.RTSPPort, want.RTSPPort}} {
			// A port of 0 leaves the protocol as it is: we never turn one off.
			if p.to == 0 || p.to == p.from {
				continue
			}
			body += `<tds:NetworkProtocols><tt:Name>` + p.name + `</tt:Name><tt:Enabled>true</tt:Enabled><tt:Port>` +
				strconv.Itoa(p.to) + `</tt:Port></tds:NetworkProtocols>`
		}
		body += `</tds:SetNetworkProtocols>`
		if strings.Contains(body, "<tt:Name>") {
			if err := c.call(ctx, c.DeviceURL, true, body, &empty); err != nil {
				return false, fmt.Errorf("ports: %w", err)
			}
		}
	}
	if want.DHCP != old.DHCP || (!want.DHCP && (want.Address != old.Address || want.Prefix != old.Prefix)) {
		ipv4 := `<tt:IPv4><tt:Enabled>true</tt:Enabled>`
		if want.DHCP {
			ipv4 += `<tt:DHCP>true</tt:DHCP>`
		} else {
			ipv4 += `<tt:Manual><tt:Address>` + xmlEscape(want.Address) + `</tt:Address><tt:PrefixLength>` +
				strconv.Itoa(want.Prefix) + `</tt:PrefixLength></tt:Manual><tt:DHCP>false</tt:DHCP>`
		}
		ipv4 += `</tt:IPv4>`
		body := `<tds:SetNetworkInterfaces><tds:InterfaceToken>` + xmlEscape(old.Interface) +
			`</tds:InterfaceToken><tds:NetworkInterface><tt:Enabled>true</tt:Enabled>` + ipv4 +
			`</tds:NetworkInterface></tds:SetNetworkInterfaces>`
		var r struct {
			Body struct {
				Resp struct {
					RebootNeeded string `xml:"RebootNeeded"`
				} `xml:"SetNetworkInterfacesResponse"`
			} `xml:"Body"`
		}
		if err := c.call(ctx, c.DeviceURL, true, body, &r); err != nil {
			return false, fmt.Errorf("address: %w", err)
		}
		rebootNeeded = strings.EqualFold(strings.TrimSpace(r.Body.Resp.RebootNeeded), "true")
	}
	return rebootNeeded, nil
}

// MovedDeviceURL is where a camera's device service will be after its
// address or ports change: the same URL on the new host and, if that
// port changed, the new port. An https URL follows the HTTPS port, a
// plain one the HTTP port.
func MovedDeviceURL(deviceURL string, old, want NetworkSettings) string {
	scheme, rest, ok := strings.Cut(deviceURL, "://")
	if !ok {
		return deviceURL
	}
	hostport, path, _ := strings.Cut(rest, "/")
	host, port := hostport, ""
	if h, p, err := splitHostPortLoose(hostport); err == nil {
		host, port = h, p
	}
	if !want.DHCP && want.Address != "" {
		host = want.Address
	}
	from, to := old.HTTPPort, want.HTTPPort
	def := "80"
	if scheme == "https" {
		from, to, def = old.HTTPSPort, want.HTTPSPort, "443"
	}
	if to != 0 && to != from {
		port = strconv.Itoa(to)
		if port == def {
			port = ""
		}
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host + "/" + path
}

func splitHostPortLoose(hp string) (string, string, error) {
	i := strings.LastIndex(hp, ":")
	if i < 0 || strings.Contains(hp[i+1:], "]") {
		return hp, "", nil
	}
	return hp[:i], hp[i+1:], nil
}

func hostOf(deviceURL string) string {
	_, rest, ok := strings.Cut(deviceURL, "://")
	if !ok {
		return ""
	}
	hp, _, _ := strings.Cut(rest, "/")
	h, _, _ := splitHostPortLoose(hp)
	return h
}
