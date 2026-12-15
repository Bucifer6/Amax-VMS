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
	tokens, err := c.SetPrivacyMasks(ctx, []string{"old1"}, nil, []MaskArea{{{0, 0}, {0.5, 0}, {0.5, 0.5}}})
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
	if _, err := c.SetPrivacyMasks(ctx, nil, nil, three); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Fatalf("too many masks: %v", err)
	}
	media2 = false
	if _, err := c.SetPrivacyMasks(ctx, nil, nil, three); err != ErrNoMasks {
		t.Fatalf("no media2: %v", err)
	}
}

// Updating masks deleted the old ones first, and a camera refusing one
// new mask left it hiding nothing: live video, recordings and exports
// showed the private area. Now the old masks stay until the new ones are
// made, or are drawn again when the camera had to make room.
func TestPrivacyMasksKeepTheOldOnesOnFailure(t *testing.T) {
	var log []string
	maxMasks, next := 4, 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		reply := func(inner string) {
			fmt.Fprintf(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tr2="http://www.onvif.org/ver20/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body>%s</env:Body></env:Envelope>`, inner)
		}
		switch {
		case strings.Contains(body, "GetServices"):
			reply(`<tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver20/media/wsdl</tds:Namespace><tds:XAddr>` + srv.URL + `/onvif/media2</tds:XAddr></tds:Service></tds:GetServicesResponse>`)
		case strings.Contains(body, "GetVideoSourceConfigurations"):
			reply(`<tr2:GetVideoSourceConfigurationsResponse><tr2:Configurations token="vsc1"/></tr2:GetVideoSourceConfigurationsResponse>`)
		case strings.Contains(body, "GetMaskOptions"):
			reply(fmt.Sprintf(`<tr2:GetMaskOptionsResponse><tr2:Options MaxMasks="%d" MaxPoints="8"/></tr2:GetMaskOptionsResponse>`, maxMasks))
		case strings.Contains(body, "DeleteMask"):
			log = append(log, "delete "+body[strings.Index(body, "<tr2:Token>")+11:strings.Index(body, "</tr2:Token>")])
			reply(`<tr2:DeleteMaskResponse/>`)
		case strings.Contains(body, "CreateMask"):
			if strings.Contains(body, `x="0.8000"`) { // the camera refuses this one
				w.WriteHeader(http.StatusBadRequest)
				reply(`<env:Fault><env:Code><env:Value>env:Sender</env:Value></env:Code><env:Reason><env:Text>Invalid polygon</env:Text></env:Reason></env:Fault>`)
				return
			}
			next++
			log = append(log, fmt.Sprintf("create m%d", next))
			reply(fmt.Sprintf(`<tr2:CreateMaskResponse><tr2:Token>m%d</tr2:Token></tr2:CreateMaskResponse>`, next))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL+"/onvif/device_service", "admin", "pw")
	ctx := context.Background()
	oldAreas := []MaskArea{{{0, 0}, {0.2, 0}, {0.2, 0.2}}, {{0.5, 0.5}, {0.6, 0.5}, {0.6, 0.6}}}
	bad := []MaskArea{{{0, 0}, {0.3, 0}, {0.3, 0.3}}, {{0.9, 0.9}, {1, 0.9}, {1, 1}}}

	// Room for both: the old masks are never touched.
	left, err := c.SetPrivacyMasks(ctx, []string{"old1", "old2"}, oldAreas, bad)
	if err == nil || strings.Join(left, ",") != "old1,old2" {
		t.Fatalf("left %v, err %v", left, err)
	}
	if got := strings.Join(log, ", "); got != "create m1, delete m1" {
		t.Errorf("room for both: %s", got)
	}

	// No room for both: the old ones go first and come back.
	log, maxMasks = nil, 2
	left, err = c.SetPrivacyMasks(ctx, []string{"old1", "old2"}, oldAreas, bad)
	if err == nil || strings.Join(left, ",") != "m3,m4" {
		t.Fatalf("left %v, err %v", left, err)
	}
	if got := strings.Join(log, ", "); got != "delete old1, delete old2, create m2, delete m2, create m3, create m4" {
		t.Errorf("no room: %s", got)
	}

	// A good update makes the new masks, then deletes the old ones.
	log, maxMasks = nil, 4
	made, err := c.SetPrivacyMasks(ctx, []string{"m3", "m4"}, oldAreas, oldAreas[:1])
	if err != nil || strings.Join(made, ",") != "m5" || strings.Join(log, ", ") != "create m5, delete m3, delete m4" {
		t.Errorf("made %v, %v: %s", made, err, strings.Join(log, ", "))
	}
}
