package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/totp"
)

func codeAt(t *testing.T, secret string, offset int64) string {
	t.Helper()
	c, err := totp.Code(secret, totp.StepAt(time.Now())+offset)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTwoFactorSignIn(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	sess := loginAs(t, ts, "guard", "viewer password 1")

	// Setting up needs the password, and changes nothing until confirmed.
	if res, _ := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "wrong"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("setup with wrong password: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": "123456"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("enable before setup: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "viewer password 1"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d %s", res.StatusCode, body)
	}
	var setup struct{ Secret, URI string }
	json.Unmarshal(body, &setup)
	if setup.Secret == "" || !strings.HasPrefix(setup.URI, "otpauth://totp/Amax%20VMS:guard?") {
		t.Fatalf("setup = %s", body)
	}
	loginAs(t, ts, "guard", "viewer password 1") // not on yet

	// (Each failure here counts towards the 5 that block an address.)
	if res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": codeAt(t, setup.Secret, 0)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("enable: %d %s", res.StatusCode, body)
	}
	if _, body := doAs(t, ts, sess, "GET", "/api/v1/me", nil); !strings.Contains(string(body), `"two_factor":true`) {
		t.Fatalf("me = %s", body)
	}

	// The password alone now asks for a code.
	res, body = doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "viewer password 1"})
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), `"two_factor_required":true`) {
		t.Fatalf("login without code: %d %s", res.StatusCode, body)
	}
	// A wrong password with a code is still a wrong password.
	res, body = doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "wrong", "code": codeAt(t, setup.Secret, 1)})
	if res.StatusCode != http.StatusUnauthorized || strings.Contains(string(body), "two_factor_required") {
		t.Fatalf("wrong password: %d %s", res.StatusCode, body)
	}
	// The code used to turn it on can't be used again.
	login := func(code string) int {
		res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "viewer password 1", "code": code})
		return res.StatusCode
	}
	if got := login(codeAt(t, setup.Secret, 0)); got != http.StatusUnauthorized {
		t.Fatalf("reused code: %d", got)
	}
	next := codeAt(t, setup.Secret, 1)
	if got := login(next); got != http.StatusOK {
		t.Fatalf("login with code: %d", got)
	}
	if got := login(next); got != http.StatusUnauthorized {
		t.Fatalf("same code twice: %d", got)
	}

	// An admin can turn it off for someone who lost their phone.
	var users struct {
		Users []struct {
			ID        int64  `json:"id"`
			Username  string `json:"username"`
			TwoFactor bool   `json:"two_factor"`
		} `json:"users"`
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/users", nil)
	json.Unmarshal(body, &users)
	var id int64
	for _, u := range users.Users {
		if u.Username == "guard" {
			id = u.ID
			if !u.TwoFactor {
				t.Fatal("users list doesn't show two-factor")
			}
		}
	}
	path := "/api/v1/users/" + itoa(id)
	if res, _ := doAs(t, ts, token, "PATCH", path, map[string]any{"two_factor": true}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("admin turning it on: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, token, "PATCH", path, map[string]any{"two_factor": false}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"two_factor":false`) {
		t.Fatalf("admin turning it off: %d %s", res.StatusCode, body)
	}
	loginAs(t, ts, "guard", "viewer password 1")
}

func TestTwoFactorTurnOffOwn(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password", "role": "operator"})
	sess := loginAs(t, ts, "op", "operator password")
	_, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "operator password"})
	var setup struct{ Secret string }
	json.Unmarshal(body, &setup)
	doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/enable", map[string]string{"code": codeAt(t, setup.Secret, -1)})

	if res, _ := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/disable", map[string]string{"code": "000000"}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("disable with wrong code: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, sess, "POST", "/api/v1/me/two-factor/disable", map[string]string{"code": codeAt(t, setup.Secret, 0)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("disable: %d %s", res.StatusCode, body)
	}
	loginAs(t, ts, "op", "operator password")
	// The bootstrap token has no account.
	if res, _ := do(t, ts, "POST", "/api/v1/me/two-factor/setup", map[string]string{"password": "x"}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("admin token: %d", res.StatusCode)
	}
}
