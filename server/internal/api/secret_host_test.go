package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A saved password or key is only sent to the server it was typed for.
// Moving the email server, an MQTT broker or the relay to another
// address needs it again, as for access systems: before, an admin token
// alone could send the site's SMTP login, broker password or relay join
// key to a host of its choosing (SEC-4).
func TestSavedSecretsStayWithTheirServer(t *testing.T) {
	s := newCameraAPI(t)
	var sentTo []string
	s.Mail = func(_ context.Context, m store.MailSettings, _ []string, _, _ string) error {
		sentTo = append(sentTo, m.Host+" "+m.Password)
		return nil
	}
	fr := &fakeRemote{}
	s.Remote = fr
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	audit := func(action string) bool {
		_, b := doAs(t, ts, token, "GET", "/api/v1/audit", nil)
		return strings.Contains(string(b), `"action":"`+action+`"`)
	}

	// Email.
	mail := func(host string, port int, security, password string) (int, string) {
		t.Helper()
		body := map[string]any{"host": host, "port": port, "security": security, "username": "vms@corp.example", "from": "vms@corp.example"}
		if password != "" {
			body["password"] = password
		}
		res, b := doAs(t, ts, token, "PUT", "/api/v1/mail", body)
		return res.StatusCode, string(b)
	}
	if code, b := mail("smtp.office365.com", 587, "starttls", "REAL-SMTP-PASSWORD"); code != http.StatusOK {
		t.Fatalf("set mail: %d %s", code, b)
	}
	for _, c := range []struct {
		host     string
		port     int
		security string
	}{{"mail.attacker.example", 465, "tls"}, {"smtp.office365.com", 2525, "starttls"}, {"smtp.office365.com", 587, "none"}, {"smtp.office365.com", 587, "tls"}} {
		if code, b := mail(c.host, c.port, c.security, ""); code != http.StatusBadRequest || !strings.Contains(b, "enter its password again") {
			t.Errorf("mail to %s:%d %s without the password: %d %s", c.host, c.port, c.security, code, b)
		}
	}
	if !audit("mail.update.refused") {
		t.Error("the refusal is not in the audit log")
	}
	doAs(t, ts, token, "POST", "/api/v1/mail/test", map[string]string{"to": "me@corp.example"})
	if len(sentTo) != 1 || sentTo[0] != "smtp.office365.com REAL-SMTP-PASSWORD" {
		t.Errorf("mail sent with %v", sentTo)
	}
	// The same server written another way, other settings, and turning
	// email off and on again, keep it.
	for _, host := range []string{"SMTP.Office365.com.", "smtp.office365.com"} {
		if code, b := mail(host, 587, "starttls", ""); code != http.StatusOK || !strings.Contains(b, `"password_set":true`) {
			t.Errorf("same server %s: %d %s", host, code, b)
		}
	}
	doAs(t, ts, token, "PUT", "/api/v1/mail", map[string]any{"host": "", "from": ""})
	if code, b := mail("smtp.office365.com", 587, "starttls", ""); code != http.StatusOK || !strings.Contains(b, `"password_set":true`) {
		t.Errorf("on again: %d %s", code, b)
	}
	if code, b := mail("smtp.new.example", 587, "starttls", "NEW-PASSWORD"); code != http.StatusOK {
		t.Errorf("new server with its password: %d %s", code, b)
	}

	// MQTT.
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationMQTT, Name: "BMS", Config: store.IntegrationConfig{Address: "broker.corp.example:8883", TLS: true, Username: "vms", Password: "REAL-MQTT-PASSWORD", Topics: []string{"site/#"}}})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/integrations/%d", in.ID)
	broker := func(address string, tls bool, password string) (int, string) {
		t.Helper()
		config := map[string]any{"address": address, "tls": tls, "username": "vms", "topics": []string{"site/#"}}
		if password != "" {
			config["password"] = password
		}
		res, b := doAs(t, ts, token, "PUT", path, map[string]any{"name": "BMS", "config": config})
		return res.StatusCode, string(b)
	}
	for _, c := range []struct {
		address string
		tls     bool
	}{{"broker.attacker.example:8883", true}, {"broker.corp.example:1883", true}, {"broker.corp.example:8883", false}} {
		if code, b := broker(c.address, c.tls, ""); code != http.StatusBadRequest || !strings.Contains(b, "enter its password again") {
			t.Errorf("broker %s tls %v without the password: %d %s", c.address, c.tls, code, b)
		}
	}
	if !audit("integration.update.refused") {
		t.Error("the refusal is not in the audit log")
	}
	if code, b := broker("Broker.Corp.Example:8883", true, ""); code != http.StatusOK {
		t.Errorf("same broker: %d %s", code, b)
	}
	if got, _ := s.Store.Integration(ctx, in.ID, true); got.Config.Password != "REAL-MQTT-PASSWORD" {
		t.Errorf("password now %q", got.Config.Password)
	}
	if code, b := broker("broker.new.example:1883", false, "NEW-PASSWORD"); code != http.StatusOK {
		t.Errorf("new broker with its password: %d %s", code, b)
	}

	// Relay.
	relay := func(body map[string]any) (int, string) {
		t.Helper()
		res, b := doAs(t, ts, token, "PUT", "/api/v1/remote", body)
		return res.StatusCode, string(b)
	}
	if code, b := relay(map[string]any{"address": "relay.corp.example", "join_key": "REAL-JOIN-KEY"}); code != http.StatusOK {
		t.Fatalf("set relay: %d %s", code, b)
	}
	for _, address := range []string{"relay.attacker.example", "relay.corp.example:8443"} {
		if code, b := relay(map[string]any{"address": address}); code != http.StatusBadRequest || !strings.Contains(b, "enter its join key again") {
			t.Errorf("relay %s without the key: %d %s", address, code, b)
		}
	}
	if fr.address != "relay.corp.example" || fr.key != "REAL-JOIN-KEY" {
		t.Errorf("applied %q %q", fr.address, fr.key)
	}
	if !audit("remote.update.refused") {
		t.Error("the refusal is not in the audit log")
	}
	relay(map[string]any{"address": ""})
	if code, b := relay(map[string]any{"address": "https://Relay.Corp.Example:443"}); code != http.StatusOK || fr.key != "REAL-JOIN-KEY" {
		t.Errorf("on again: %d %s, key %q", code, b, fr.key)
	}
}
