package onvif

import (
	"context"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"
)

const sampleReply = `<?xml version="1.0" encoding="UTF-8"?>
<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://www.w3.org/2003/05/soap-envelope"
  xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing"
  xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"
  xmlns:dn="http://www.onvif.org/ver10/network/wsdl">
 <SOAP-ENV:Header>
  <wsa:MessageID>urn:uuid:aaaa</wsa:MessageID>
  <wsa:RelatesTo>urn:uuid:{{ID}}</wsa:RelatesTo>
 </SOAP-ENV:Header>
 <SOAP-ENV:Body>
  <d:ProbeMatches>
   <d:ProbeMatch>
    <wsa:EndpointReference><wsa:Address>urn:uuid:5f5a69c2-e0ae-504f-829b-00408c000001</wsa:Address></wsa:EndpointReference>
    <d:Types>dn:NetworkVideoTransmitter</d:Types>
    <d:Scopes>onvif://www.onvif.org/type/video_encoder onvif://www.onvif.org/Profile/Streaming onvif://www.onvif.org/Profile/T onvif://www.onvif.org/name/AXIS%20P3268-LVE onvif://www.onvif.org/hardware/P3268-LVE onvif://www.onvif.org/location/country/uk</d:Scopes>
    <d:XAddrs>http://192.168.1.20/onvif/device_service http://[fe80::1]/onvif/device_service</d:XAddrs>
    <d:MetadataVersion>1</d:MetadataVersion>
   </d:ProbeMatch>
  </d:ProbeMatches>
 </SOAP-ENV:Body>
</SOAP-ENV:Envelope>`

func reply(id string) []byte { return []byte(strings.ReplaceAll(sampleReply, "{{ID}}", id)) }

func TestParseProbeMatches(t *testing.T) {
	devices, err := ParseProbeMatches(reply("1234"), "1234")
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 {
		t.Fatalf("got %d devices, want 1", len(devices))
	}
	d := devices[0]
	if d.EndpointID != "urn:uuid:5f5a69c2-e0ae-504f-829b-00408c000001" {
		t.Errorf("EndpointID = %q", d.EndpointID)
	}
	if d.Name != "AXIS P3268-LVE" || d.Hardware != "P3268-LVE" || d.Location != "country/uk" {
		t.Errorf("scopes parsed as name=%q hardware=%q location=%q", d.Name, d.Hardware, d.Location)
	}
	if strings.Join(d.Profiles, ",") != "Streaming,T" {
		t.Errorf("Profiles = %v", d.Profiles)
	}
	if len(d.XAddrs) != 2 || d.Host() != "192.168.1.20" {
		t.Errorf("XAddrs = %v, Host = %q", d.XAddrs, d.Host())
	}
}

func TestParseProbeMatchesRejectsOtherProbe(t *testing.T) {
	if _, err := ParseProbeMatches(reply("other"), "1234"); err == nil {
		t.Fatal("expected a reply to another probe to be rejected")
	}
}

func TestParseProbeMatchesRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "not xml", "<Envelope><Body/></Envelope>"} {
		if _, err := ParseProbeMatches([]byte(in), ""); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}

// TestDiscoverWithFakeCamera runs a fake ONVIF device on localhost that
// answers the probe, so the whole send/receive path is exercised.
func TestDiscoverWithFakeCamera(t *testing.T) {
	cam, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skipf("cannot open UDP socket: %v", err)
	}
	defer cam.Close()

	idRe := regexp.MustCompile(`MessageID>urn:uuid:([0-9a-f-]+)<`)
	go func() {
		buf := make([]byte, 8192)
		n, from, err := cam.ReadFromUDP(buf)
		if err != nil {
			return
		}
		m := idRe.FindSubmatch(buf[:n])
		if m == nil {
			return
		}
		cam.WriteToUDP([]byte("noise"), from)         // must be ignored
		cam.WriteToUDP(reply("not-this-probe"), from) // must be ignored
		cam.WriteToUDP(reply(string(m[1])), from)     // the real answer
		cam.WriteToUDP(reply(string(m[1])), from)     // duplicate, must be merged
	}()

	devices, err := discoverTo(context.Background(), 500*time.Millisecond, cam.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "AXIS P3268-LVE" {
		t.Fatalf("devices = %+v", devices)
	}
}
