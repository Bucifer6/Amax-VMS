package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// simNetwork is a simulated camera's gateway, DNS servers and ports. They
// change when asked, but the camera keeps answering where it is: a change
// of address is accepted and then not followed, as if the camera were lost.
type simNetwork struct {
	set               bool
	gateway           string
	dns               []string
	dnsDHCP           bool
	http, https, rtsp int
	httpsOn           bool
}

var (
	reIPv4  = regexp.MustCompile(`<tt:IPv4Address>([^<]*)</tt:IPv4Address>`)
	reGW    = regexp.MustCompile(`<tds:IPv4Address>([^<]*)</tds:IPv4Address>`)
	reProto = regexp.MustCompile(`<tt:Name>([^<]*)</tt:Name><tt:Enabled>([^<]*)</tt:Enabled><tt:Port>([^<]*)</tt:Port>`)
)

func (n *simNetwork) init() {
	if !n.set {
		*n = simNetwork{set: true, gateway: "192.168.1.1", dns: []string{"192.168.1.1"}, http: 80, https: 443, rtsp: 554}
	}
}

// handle answers the network calls; the caller holds the camera's lock.
func (n *simNetwork) handle(w http.ResponseWriter, body string) {
	n.init()
	switch {
	case strings.Contains(body, "GetNetworkDefaultGateway"):
		reply(w, `<tds:GetNetworkDefaultGatewayResponse><tds:NetworkGateway><tt:IPv4Address>`+n.gateway+`</tt:IPv4Address></tds:NetworkGateway></tds:GetNetworkDefaultGatewayResponse>`)
	case strings.Contains(body, "GetDNS"):
		kind := "DNSManual"
		if n.dnsDHCP {
			kind = "DNSFromDHCP"
		}
		list := ""
		for _, d := range n.dns {
			list += `<tt:` + kind + `><tt:Type>IPv4</tt:Type><tt:IPv4Address>` + d + `</tt:IPv4Address></tt:` + kind + `>`
		}
		reply(w, `<tds:GetDNSResponse><tds:DNSInformation><tt:FromDHCP>`+strconv.FormatBool(n.dnsDHCP)+`</tt:FromDHCP>`+list+`</tds:DNSInformation></tds:GetDNSResponse>`)
	case strings.Contains(body, "GetNetworkProtocols"):
		p := func(name string, on bool, port int) string {
			return fmt.Sprintf(`<tds:NetworkProtocols><tt:Name>%s</tt:Name><tt:Enabled>%t</tt:Enabled><tt:Port>%d</tt:Port></tds:NetworkProtocols>`, name, on, port)
		}
		reply(w, `<tds:GetNetworkProtocolsResponse>`+p("HTTP", true, n.http)+p("HTTPS", n.httpsOn, n.https)+p("RTSP", true, n.rtsp)+`</tds:GetNetworkProtocolsResponse>`)
	case strings.Contains(body, "SetNetworkDefaultGateway"):
		if m := reGW.FindStringSubmatch(body); m != nil {
			n.gateway = m[1]
		}
		reply(w, `<tds:SetNetworkDefaultGatewayResponse/>`)
	case strings.Contains(body, "SetDNS"):
		n.dnsDHCP = strings.Contains(body, "<tds:FromDHCP>true</tds:FromDHCP>")
		n.dns = nil
		for _, m := range reIPv4.FindAllStringSubmatch(body, -1) {
			n.dns = append(n.dns, m[1])
		}
		reply(w, `<tds:SetDNSResponse/>`)
	case strings.Contains(body, "SetNetworkProtocols"):
		for _, m := range reProto.FindAllStringSubmatch(body, -1) {
			port, _ := strconv.Atoi(m[3])
			switch m[1] {
			case "HTTP":
				n.http = port
			case "HTTPS":
				n.https, n.httpsOn = port, m[2] == "true"
			case "RTSP":
				n.rtsp = port
			}
		}
		reply(w, `<tds:SetNetworkProtocolsResponse/>`)
	case strings.Contains(body, "SetNetworkInterfaces"):
		reply(w, `<tds:SetNetworkInterfacesResponse><tds:RebootNeeded>false</tds:RebootNeeded></tds:SetNetworkInterfacesResponse>`)
	}
}
