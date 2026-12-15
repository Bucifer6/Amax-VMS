package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// twoFactorUser adds an admin with two-factor sign-in on, and returns a
// session and the authenticator secret.
func twoFactorUser(t *testing.T, ts *httptest.Server, name, password string) (session, secret string) {
	t.Helper()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": name, "password": password, "role": "admin"})
	session = loginAs(t, ts, name, password)
	_, body := doAs(t, ts, session, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": password})
	var setup struct{ Secret string }
	json.Unmarshal(body, &setup)
	if res, b := doAs(t, ts, session, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": codeAt(t, setup.Secret, -1)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("enable: %d %s", res.StatusCode, b)
	}
	return session, setup.Secret
}

// With two-factor sign-in, a stolen session and the password, but not the
// phone, could change the password, and the new session that came back
// counted as a fresh sign-in, so it passed every step-up (a backup with
// every secret) without a code. Changing the password now needs the code
// too, as signing in does (SEC-3).
func TestPasswordChangeNeedsTheCode(t *testing.T) {
	ts := newCameraServer(t)
	sess, secret := twoFactorUser(t, ts, "boss", "admin password 1")
	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago

	res, body := doAs(t, ts, sess, "POST", "/api/v1/me/password", map[string]string{"current": "admin password 1", "new": "attacker password 1"})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"two_factor_required":true`) {
		t.Fatalf("change password without the code: %d %s, want 403 two_factor_required", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, sess, "POST", "/api/v1/me/password", map[string]string{"current": "admin password 1", "new": "attacker password 1", "code": "000000"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("change password with a wrong code: %d %s", res.StatusCode, body)
	}
	loginWith := func(pass, code string) int {
		res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "boss", "password": pass, "code": code})
		return res.StatusCode
	}
	if got := loginWith("admin password 1", codeAt(t, secret, 0)); got != http.StatusOK {
		t.Fatalf("the password changed without the code: sign-in with the old one %d", got)
	}
	res, body = doAs(t, ts, sess, "POST", "/api/v1/me/password", map[string]string{"current": "admin password 1", "new": "a new password 2", "code": codeAt(t, secret, 1)})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password with the code: %d %s", res.StatusCode, body)
	}
}

// A user with two-factor sign-in could replace their authenticator with
// the password alone: setting it up again didn't ask for a code from the
// app in use, while turning it off did. Now it asks for one, so a stolen
// session and password can't swap in someone else's phone (SEC-3).
func TestReplacingTheAuthenticatorNeedsTheCurrentCode(t *testing.T) {
	ts := newCameraServer(t)
	sess, secret := twoFactorUser(t, ts, "boss", "admin password 1")

	res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "admin password 1"})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"two_factor_required":true`) {
		t.Fatalf("set up again without the current code: %d %s, want 403 two_factor_required", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "admin password 1", "code": "000000"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("set up again with a wrong code: %d %s", res.StatusCode, body)
	}
	// Enabling a secret nobody was shown can't happen either.
	if res, _ := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": codeAt(t, secret, 0)}); res.StatusCode != http.StatusConflict {
		t.Errorf("enable with nothing set up: %d, want 409", res.StatusCode)
	}

	res, body = doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "admin password 1", "code": codeAt(t, secret, 0)})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("set up again with the current code: %d %s", res.StatusCode, body)
	}
	var next struct{ Secret string }
	json.Unmarshal(body, &next)
	if res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": codeAt(t, next.Secret, 0)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("enable the new one: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "boss", "password": "admin password 1", "code": codeAt(t, next.Secret, 1)}); res.StatusCode != http.StatusOK {
		t.Errorf("sign in with the new authenticator: %d", res.StatusCode)
	}
}
