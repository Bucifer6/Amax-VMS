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

func TestPrivacyMasks(t *testing.T) {
	var created, deleted []string
	media2 := true
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		reply := func(inner string) {
			fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tr2="http://www.onvif.org/ver20/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>%s</env:Body></env:Envelope>`, inner)
		}
		switch {
		case strings.Contains(body, "GetServices"):
			s := `<tds:Service><tds:Namespace>http://www.onvif.org/ver10/device/wsdl</tds:Namespace><tds:XAddr>` + srv.URL + `/onvif/device_service</tds:XAddr></tds:Service>`
			if media2 {
				s += `<tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>http://192.168.99.9/onvif/media2</tds:XAddr></tds:Service>`
			}
			reply(`<tds:GetServicesResponse>` + s + `</tds:GetServicesResponse>`)
		case strings.Contains(body, "GetVideoSourceConfigurations"):
			if r.URL.Path != "/onvif/media2" {
				t.Errorf("media2 call went to %s", r.URL.Path)
			}
			reply(`<tr2:GetVideoSourceConfigurationsResponse><tr2:Configurations token="vsc1"/></tr2:GetVideoSourceConfigurationsResponse>`)
		case strings.Contains(body, "GetMaskOptions"):
			reply(`<tr2:GetMaskOptionsResponse><tr2:Options MaxMasks="2" MaxPoints="8"><tt:Types>Color</tt:Types></tr2:Options></tr2:GetMaskOptionsResponse>`)
		case strings.Contains(body, "DeleteMask"):
			deleted = append(deleted, body[strings.Index(body, "<tr2:Token>")+11:strings.Index(body, "</tr2:Token>")])
			reply(`<tr2:DeleteMaskResponse/>`)
		case strings.Contains(body, "CreateMask"):
			created = append(created, body[strings.Index(body, "<tt:Polygon>"):strings.Index(body, "</tt:Polygon>")])
			reply(fmt.Sprintf(`<tr2:CreateMaskResponse><tr2:Token>m%d</tr2:Token></tr2:CreateMaskResponse>`, len(created)))
		default:
			t.Errorf("unexpected request %s", body)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL+"/onvif/device_service", "admin", "pw")
	tokens, err := c.SetPrivacyMasks(ctx, []string{"old1"}, []MaskArea{{{0, 0}, {0.5, 0}, {0.5, 0.5}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "m1" || len(deleted) != 1 || deleted[0] != "old1" {
		t.Fatalf("tokens %v deleted %v", tokens, deleted)
	}
	if want := `<tt:Polygon><tt:Point x="-1.0000" y="1.0000"/><tt:Point x="0.0000" y="1.0000"/><tt:Point x="0.0000" y="0.0000"/>`; created[0] != want {
		t.Fatalf("polygon %s", created[0])
	}
	three := []MaskArea{{{0, 0}, {1, 0}, {1, 1}}, {{0, 0}, {1, 0}, {1, 1}}, {{0, 0}, {1, 0}, {1, 1}}}
	if _, err := c.SetPrivacyMasks(ctx, nil, three); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Fatalf("too many masks: %v", err)
	}
	media2 = false
	if _, err := c.SetPrivacyMasks(ctx, nil, three); err != ErrNoMasks {
		t.Fatalf("no media2: %v", err)
	}
}
