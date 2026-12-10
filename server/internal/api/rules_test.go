package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestRulesAPI(t *testing.T) {
	s := newCameraAPI(t)
	var sent []string
	s.Mail = func(_ context.Context, m store.MailSettings, to []string, subject, _ string) error {
		if to[0] == "bounce@example.com" {
			return errors.New("550 no such user")
		}
		sent = append(sent, m.Host+" "+to[0]+" "+subject)
		return nil
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	rule := map[string]any{
		"name": "Night person", "enabled": true, "cooldown": 60,
		"when":    map[string]any{"event": "alarm.started", "kinds": []string{"person"}, "schedule": map[string]any{"from": "18:00", "to": "06:00", "days": []int{}}},
		"actions": []map[string]any{{"type": "email", "to": []string{"guard@example.com"}}},
	}
	res, body := doAs(t, ts, token, "POST", "/api/v1/rules", rule)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	rule["actions"] = []map[string]any{{"type": "http", "url": "ftp://x"}}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/rules", rule); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "http(s) URL") {
		t.Errorf("bad rule: %d %s", res.StatusCode, body)
	}
	rule["actions"] = []map[string]any{{"type": "ptz_preset", "preset": "1"}}
	rule["enabled"] = false
	if res, body := doAs(t, ts, token, "PUT", "/api/v1/rules/1", rule); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) {
		t.Errorf("update: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "PUT", "/api/v1/rules/9", rule); res.StatusCode != http.StatusNotFound {
		t.Errorf("update missing: %d", res.StatusCode)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/rules", nil); !strings.Contains(string(body), `"preset":"1"`) {
		t.Errorf("list: %s", body)
	}

	// Only admins manage rules and email.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	for _, path := range []string{"/api/v1/rules", "/api/v1/mail"} {
		if res, _ := doAs(t, ts, op, "GET", path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("operator %s: %d", path, res.StatusCode)
		}
	}

	// Email settings: the password is never sent back.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/mail/test", map[string]string{"to": "a@example.com"}); res.StatusCode != http.StatusConflict {
		t.Errorf("test before setup: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "PUT", "/api/v1/mail", map[string]any{"host": "smtp.example.com", "port": 587, "security": "starttls", "username": "vms", "password": "secret pw", "from": "vms@example.com"})
	if res.StatusCode != http.StatusOK || strings.Contains(string(body), "secret pw") || !strings.Contains(string(body), `"password_set":true`) {
		t.Fatalf("set mail: %d %s", res.StatusCode, body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/mail", nil); strings.Contains(string(body), "secret") || !strings.Contains(string(body), `"host":"smtp.example.com"`) {
		t.Errorf("get mail: %s", body)
	}
	if res, _ := doAs(t, ts, token, "PUT", "/api/v1/mail", map[string]any{"host": "smtp.example.com", "port": 587, "security": "rot13", "from": "vms@example.com"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad security: %d", res.StatusCode)
	}
	if _, body := doAs(t, ts, token, "POST", "/api/v1/mail/test", map[string]string{"to": "guard@example.com"}); !strings.Contains(string(body), `"ok":true`) || len(sent) != 1 {
		t.Errorf("test mail: %s %v", body, sent)
	}
	if _, body := doAs(t, ts, token, "POST", "/api/v1/mail/test", map[string]string{"to": "bounce@example.com"}); !strings.Contains(string(body), "550") {
		t.Errorf("failed test mail: %s", body)
	}

	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/rules/1", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/rules/1", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("delete again: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	for _, a := range []string{"rule.add", "rule.update", "rule.delete", "mail.update", "mail.test"} {
		if !strings.Contains(string(body), fmt.Sprintf("%q", a)) {
			t.Errorf("audit lacks %s", a)
		}
	}
}
