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

func TestDeviceCalls(t *testing.T) {
	var setUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		w.Header().Set("Content-Type", "application/soap+xml")
		reply := func(inner string) {
			fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>%s</env:Body></env:Envelope>`, inner)
		}
		switch {
		case strings.Contains(body, "GetNetworkInterfaces"):
			reply(`<tds:GetNetworkInterfacesResponse><tds:NetworkInterfaces token="eth0"><tt:Info><tt:Name>eth0</tt:Name><tt:HwAddress>00:18:85:32:5c:33</tt:HwAddress></tt:Info><tt:IPv4><tt:Config><tt:Manual><tt:Address>10.2.25.28</tt:Address></tt:Manual><tt:FromDHCP><tt:Address>10.9.9.9</tt:Address></tt:FromDHCP><tt:DHCP>false</tt:DHCP></tt:Config></tt:IPv4></tds:NetworkInterfaces></tds:GetNetworkInterfacesResponse>`)
		case strings.Contains(body, "SystemReboot"):
			reply(`<tds:SystemRebootResponse><tds:Message>ok</tds:Message></tds:SystemRebootResponse>`)
		case strings.Contains(body, "GetUsers"):
			reply(`<tds:GetUsersResponse><tds:User><tt:Username>viewer</tt:Username><tt:UserLevel>User</tt:UserLevel></tds:User><tds:User><tt:Username>admin</tt:Username><tt:UserLevel>Administrator</tt:UserLevel></tds:User></tds:GetUsersResponse>`)
		case strings.Contains(body, "SetUser"):
			setUser = body[strings.Index(body, "<tds:SetUser>"):strings.Index(body, "</tds:SetUser>")]
			reply(`<tds:SetUserResponse/>`)
		default:
			t.Errorf("unexpected request %s", body)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL, "admin", "old")
	nics, err := c.NetworkInterfaces(ctx)
	if err != nil || len(nics) != 1 || nics[0].MAC != "00:18:85:32:5C:33" || nics[0].IPv4 != "10.2.25.28" || nics[0].DHCP {
		t.Fatalf("interfaces %+v %v", nics, err)
	}
	if err := c.Reboot(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPassword(ctx, "new<&pass"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(setUser, "<tt:Username>admin</tt:Username><tt:Password>new&lt;&amp;pass</tt:Password><tt:UserLevel>Administrator</tt:UserLevel>") || c.Password != "new<&pass" {
		t.Fatalf("SetUser = %s", setUser)
	}
	if err := NewClient(srv.URL, "nobody", "x").SetPassword(ctx, "whatever1"); err != ErrNoSuchUser {
		t.Fatalf("unknown user: %v", err)
	}
}
