package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChangeOwnPassword(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	old := loginAs(t, ts, "guard", "viewer password 1")
	other := loginAs(t, ts, "guard", "viewer password 1") // a second device

	if res, _ := doAs(t, ts, old, "POST", "/api/v1/me/password", map[string]string{"current": "wrong password", "new": "a new password 2"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong current: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, old, "POST", "/api/v1/me/password", map[string]string{"current": "viewer password 1", "new": "short"}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("weak: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, old, "POST", "/api/v1/me/password", map[string]string{"current": "viewer password 1", "new": "a new password 2"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change: %d %s", res.StatusCode, body)
	}
	var out struct {
		Token string `json:"token"`
	}
	json.Unmarshal(body, &out)
	if res, _ := doAs(t, ts, out.Token, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK {
		t.Errorf("new token: %d", res.StatusCode)
	}
	for _, tok := range []string{old, other} {
		if res, _ := doAs(t, ts, tok, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("old session still works: %d", res.StatusCode)
		}
	}
	loginAs(t, ts, "guard", "a new password 2")
	if res, _ := do(t, ts, "POST", "/api/v1/me/password", map[string]string{"current": "x", "new": "a new password 3"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("admin token: %d", res.StatusCode)
	}
}
