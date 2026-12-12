package onvif

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNetworkReadAndChange(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		reply := func(inner string) {
			fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>%s</env:Body></env:Envelope>`, inner)
		}
		switch {
		case strings.Contains(body, "GetNetworkInterfaces"):
			reply(`<tds:GetNetworkInterfacesResponse><tds:NetworkInterfaces token="eth0"><tt:Info><tt:Name>eth0</tt:Name><tt:HwAddress>00:18:85:32:5c:33</tt:HwAddress></tt:Info><tt:IPv4><tt:Config><tt:Manual><tt:Address>192.168.1.64</tt:Address><tt:PrefixLength>24</tt:PrefixLength></tt:Manual><tt:DHCP>false</tt:DHCP></tt:Config></tt:IPv4></tds:NetworkInterfaces></tds:GetNetworkInterfacesResponse>`)
		case strings.Contains(body, "GetNetworkDefaultGateway"):
			reply(`<tds:GetNetworkDefaultGatewayResponse><tds:NetworkGateway><tt:IPv4Address>192.168.1.1</tt:IPv4Address></tds:NetworkGateway></tds:GetNetworkDefaultGatewayResponse>`)
		case strings.Contains(body, "GetDNS"):
			reply(`<tds:GetDNSResponse><tds:DNSInformation><tt:FromDHCP>false</tt:FromDHCP><tt:DNSManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>8.8.8.8</tt:IPv4Address></tt:DNSManual></tds:DNSInformation></tds:GetDNSResponse>`)
		case strings.Contains(body, "GetNetworkProtocols"):
			reply(`<tds:GetNetworkProtocolsResponse><tds:NetworkProtocols><tt:Name>HTTP</tt:Name><tt:Enabled>true</tt:Enabled><tt:Port>80</tt:Port></tds:NetworkProtocols><tds:NetworkProtocols><tt:Name>HTTPS</tt:Name><tt:Enabled>false</tt:Enabled><tt:Port>443</tt:Port></tds:NetworkProtocols><tds:NetworkProtocols><tt:Name>RTSP</tt:Name><tt:Enabled>true</tt:Enabled><tt:Port>554</tt:Port></tds:NetworkProtocols></tds:GetNetworkProtocolsResponse>`)
		case strings.Contains(body, "SetNetworkInterfaces"):
			sent = append(sent, body)
			reply(`<tds:SetNetworkInterfacesResponse><tds:RebootNeeded>true</tds:RebootNeeded></tds:SetNetworkInterfacesResponse>`)
		case strings.Contains(body, "<tds:Set"):
			sent = append(sent, body)
			reply(`<tds:SetResponse/>`)
		default:
			t.Errorf("unexpected request %s", body)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL, "admin", "pw")
	n, err := c.Network(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := NetworkSettings{Interface: "eth0", Name: "eth0", MAC: "00:18:85:32:5C:33", Address: "192.168.1.64", Prefix: 24,
		Gateway: "192.168.1.1", DNS: []string{"8.8.8.8"}, HTTPPort: 80, RTSPPort: 554}
	if fmt.Sprint(n) != fmt.Sprint(want) {
		t.Fatalf("read %+v\nwant %+v", n, want)
	}

	// Nothing changed: nothing is sent.
	if reboot, err := c.SetNetwork(ctx, n, n); err != nil || reboot || len(sent) != 0 {
		t.Fatalf("unchanged: %v %v %d", reboot, err, len(sent))
	}

	to := n
	to.Address, to.Gateway, to.DNS, to.RTSPPort = "192.168.1.80", "192.168.1.254", []string{"1.1.1.1", "8.8.4.4"}, 8554
	reboot, err := c.SetNetwork(ctx, n, to)
	if err != nil || !reboot {
		t.Fatalf("change: %v %v", reboot, err)
	}
	if len(sent) != 4 {
		t.Fatalf("sent %d requests", len(sent))
	}
	for i, frag := range []string{
		`<tds:FromDHCP>false</tds:FromDHCP><tds:DNSManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>1.1.1.1</tt:IPv4Address></tds:DNSManual><tds:DNSManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>8.8.4.4</tt:IPv4Address>`,
		`<tds:SetNetworkDefaultGateway><tds:IPv4Address>192.168.1.254</tds:IPv4Address>`,
		`<tds:NetworkProtocols><tt:Name>RTSP</tt:Name><tt:Enabled>true</tt:Enabled><tt:Port>8554</tt:Port></tds:NetworkProtocols></tds:SetNetworkProtocols>`,
		`<tds:InterfaceToken>eth0</tds:InterfaceToken><tds:NetworkInterface><tt:Enabled>true</tt:Enabled><tt:IPv4><tt:Enabled>true</tt:Enabled><tt:Manual><tt:Address>192.168.1.80</tt:Address><tt:PrefixLength>24</tt:PrefixLength></tt:Manual><tt:DHCP>false</tt:DHCP>`,
	} {
		if !strings.Contains(sent[i], frag) {
			t.Errorf("request %d lacks %s:\n%s", i, frag, sent[i])
		}
	}

	sent = nil
	to = n
	to.DHCP, to.DNSFromDHCP = true, true
	if _, err := c.SetNetwork(ctx, n, to); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || !strings.Contains(sent[1], `<tt:IPv4><tt:Enabled>true</tt:Enabled><tt:DHCP>true</tt:DHCP></tt:IPv4>`) {
		t.Fatalf("dhcp: %q", sent)
	}
}

func TestCheckNetwork(t *testing.T) {
	ok := NetworkSettings{Address: "10.0.0.20", Prefix: 24, Gateway: "10.0.0.1", DNS: []string{"10.0.0.1"}, HTTPPort: 80, RTSPPort: 554}
	if err := CheckNetwork(ok); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*NetworkSettings){
		"bad address":     func(n *NetworkSettings) { n.Address = "10.0.0" },
		"ipv6":            func(n *NetworkSettings) { n.Address = "fe80::1" },
		"network address": func(n *NetworkSettings) { n.Address = "10.0.0.0" },
		"bad mask":        func(n *NetworkSettings) { n.Prefix = 0 },
		"gateway outside": func(n *NetworkSettings) { n.Gateway = "10.0.1.1" },
		"gateway is self": func(n *NetworkSettings) { n.Gateway = "10.0.0.20" },
		"bad dns":         func(n *NetworkSettings) { n.DNS = []string{"dns.local"} },
		"same ports":      func(n *NetworkSettings) { n.RTSPPort = 80 },
		"port too big":    func(n *NetworkSettings) { n.HTTPPort = 70000 },
	} {
		n := ok
		change(&n)
		if CheckNetwork(n) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	dhcp := NetworkSettings{DHCP: true, DNSFromDHCP: true, HTTPPort: 80}
	if err := CheckNetwork(dhcp); err != nil {
		t.Fatalf("dhcp: %v", err)
	}
}

func TestMovedDeviceURL(t *testing.T) {
	old := NetworkSettings{Address: "192.168.1.64", HTTPPort: 80, HTTPSPort: 443}
	for _, c := range []struct {
		url  string
		want NetworkSettings
		out  string
	}{
		{"http://192.168.1.64/onvif/device_service", NetworkSettings{Address: "192.168.1.80", HTTPPort: 80}, "http://192.168.1.80/onvif/device_service"},
		{"http://192.168.1.64:80/onvif/device_service", NetworkSettings{Address: "192.168.1.80", HTTPPort: 8080}, "http://192.168.1.80:8080/onvif/device_service"},
		{"https://192.168.1.64/onvif/device_service", NetworkSettings{Address: "192.168.1.64", HTTPPort: 8080, HTTPSPort: 443}, "https://192.168.1.64/onvif/device_service"},
		{"https://192.168.1.64:8443/onvif/device_service", NetworkSettings{Address: "10.1.1.5", HTTPSPort: 443}, "https://10.1.1.5:8443/onvif/device_service"},
		{"http://192.168.1.64/onvif/device_service", NetworkSettings{DHCP: true, HTTPPort: 80}, "http://192.168.1.64/onvif/device_service"},
	} {
		if got := MovedDeviceURL(c.url, old, c.want); got != c.out {
			t.Errorf("%s -> %s, want %s", c.url, got, c.out)
		}
	}
}
