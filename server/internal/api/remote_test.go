package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/relay"
)

type fakeRemote struct{ address, key, code string }

func (f *fakeRemote) Apply(address, key, code string) { f.address, f.key, f.code = address, key, code }
func (f *fakeRemote) Status() relay.Status {
	return relay.Status{Relay: f.address, SiteID: "0123456789abcdef0123", Waiting: 3}
}

func TestRemoteAccessSettings(t *testing.T) {
	s := newCameraAPI(t)
	fr := &fakeRemote{}
	s.Remote = fr
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	if res, body := doAs(t, ts, token, "GET", "/api/v1/remote", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"address":""`) || strings.Contains(string(body), "app_address") {
		t.Errorf("off: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "relay.example.com/x"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad address: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "https://relay.example.com", "join_key": "secret key"})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"app_address":"relay.example.com/0123456789abcdef0123"`) ||
		!strings.Contains(string(body), `"join_key_set":true`) || strings.Contains(string(body), "secret key") {
		t.Errorf("set: %d %s", res.StatusCode, body)
	}
	if fr.address != "relay.example.com" || fr.key != "secret key" {
		t.Errorf("applied %q %q", fr.address, fr.key)
	}
	// Saving the same relay without a key keeps it; another port is
	// another relay, which needs it again (SEC-4). The media info offers
	// the relay's STUN.
	doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "relay.example.com:443"})
	if fr.key != "secret key" || fr.address != "relay.example.com:443" {
		t.Errorf("kept key: %q %q", fr.address, fr.key)
	}
	doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "relay.example.com:8443", "join_key": "secret key"})
	if fr.key != "secret key" || fr.address != "relay.example.com:8443" {
		t.Errorf("new port: %q %q", fr.address, fr.key)
	}
	if got := s.iceServers(context.Background()); len(got) != 1 || got[0] != "stun:relay.example.com:3478" {
		t.Errorf("ice servers = %v", got)
	}
	// An enrolment code goes to the relay once and is not saved; the
	// page gets the QR code's link and the relay's admin page.
	res, body = doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "relay.example.com:8443", "enrol_code": "ABCD-EFGH"})
	if fr.code != "ABCD-EFGH" || !strings.Contains(string(body), `"pair_link":"amaxvms://add?`) ||
		!strings.Contains(string(body), `site=0123456789abcdef0123`) || !strings.Contains(string(body), `"relay_admin":"https://relay.example.com:8443/admin"`) {
		t.Errorf("enrol: %q %s", fr.code, body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/remote", nil); strings.Contains(string(body), "ABCD") || !strings.Contains(string(body), `"default_relay":"`) {
		t.Errorf("code kept: %s", body)
	}
	// Turning it off.
	doAs(t, ts, token, "PUT", "/api/v1/remote", map[string]any{"address": "", "clear_join_key": true})
	if fr.address != "" || fr.key != "" {
		t.Errorf("off: %q %q", fr.address, fr.key)
	}

	// Only admins.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	if res, _ := doAs(t, ts, op, "GET", "/api/v1/remote", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator: %d", res.StatusCode)
	}
}
