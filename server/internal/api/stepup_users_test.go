package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// confirmAs sends a request with the signed-in user's password (and code)
// in the X-Confirm-Password and X-Confirm-Code headers, as the user
// endpoints and restore take them.
func confirmAs(t *testing.T, ts *httptest.Server, tok, method, path string, body any, password, code string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if password != "" {
		req.Header.Set("X-Confirm-Password", base64.URLEncoding.EncodeToString([]byte(password)))
	}
	if code != "" {
		req.Header.Set("X-Confirm-Code", code)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func userID(t *testing.T, ts *httptest.Server, name string) int64 {
	t.Helper()
	_, body := doAs(t, ts, token, "GET", "/api/v1/users", nil)
	var list struct {
		Users []struct {
			ID       int64
			Username string
		}
	}
	json.Unmarshal(body, &list)
	for _, u := range list.Users {
		if u.Username == name {
			return u.ID
		}
	}
	t.Fatalf("no user %s", name)
	return 0
}

// The step-up for backups and shorter logs could be got round with an
// old admin token alone: make a new admin, or reset your own password
// and two-factor sign-in through PATCH /users/{id}, then sign in afresh
// and be inside the 10 minutes. Changing users and restoring a backup now
// ask for the password again too (AUTH-1).
func TestUserChangesAskForThePasswordAgain(t *testing.T) {
	s := newCameraAPI(t)
	s.DataDir = t.TempDir()
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "amy", "password": "operator password", "role": "operator"})
	john, amy := userID(t, ts, "john"), userID(t, ts, "amy")
	stolen := loginAs(t, ts, "john", "admin password 1")
	amySession := loginAs(t, ts, "amy", "operator password")

	// Signed in moments ago: no password needed.
	if res, body := doAs(t, ts, stolen, "PATCH", "/api/v1/users/"+itoa(amy), map[string]any{"role": "viewer"}); res.StatusCode != http.StatusOK {
		t.Fatalf("fresh session changes a role: %d %s", res.StatusCode, body)
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	amyPath := "/api/v1/users/" + itoa(amy)
	cases := []struct {
		name, method, path string
		body               any
	}{
		{"add an admin", "POST", "/api/v1/users", map[string]string{"username": "mallory", "password": "mallory password", "role": "admin"}},
		{"change a role", "PATCH", amyPath, map[string]any{"role": "admin"}},
		{"reset a password", "PATCH", amyPath, map[string]any{"password": "attacker chosen 1"}},
		{"disable", "PATCH", amyPath, map[string]any{"disabled": true}},
		{"turn off two-factor", "PATCH", amyPath, map[string]any{"two_factor": false}},
		{"change cameras", "PATCH", amyPath, map[string]any{"camera_access": map[string]any{"cameras": []int64{}}}},
		{"end sessions", "DELETE", amyPath + "/sessions", nil},
		{"delete", "DELETE", amyPath, nil},
		{"restore", "POST", "/api/v1/restore", []byte("not a backup")},
	}
	for i, c := range cases {
		res, body := confirmAs(t, ts, stolen, c.method, c.path, c.body, "", "")
		if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
			t.Errorf("%s with an old session and no password: %d %s, want 403 password_required", c.name, res.StatusCode, body)
		}
		if i%4 != 0 {
			continue // wrong passwords count towards the address's 5
		}
		res, body = confirmAs(t, ts, stolen, c.method, c.path, c.body, "guess", "")
		if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
			t.Errorf("%s with a wrong password: %d %s, want 403 password_required", c.name, res.StatusCode, body)
		}
	}
	// Nothing changed.
	if _, body := doAs(t, ts, token, "GET", "/api/v1/users", nil); strings.Contains(string(body), "mallory") {
		t.Errorf("mallory was added: %s", body)
	}
	if res, _ := doAs(t, ts, amySession, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK {
		t.Errorf("amy was signed out: %d", res.StatusCode)
	}

	// With the password they go ahead.
	if res, body := confirmAs(t, ts, stolen, "PATCH", amyPath, map[string]any{"role": "operator"}, "admin password 1", ""); res.StatusCode != http.StatusOK {
		t.Errorf("change a role with the password: %d %s", res.StatusCode, body)
	}
	if res, body := confirmAs(t, ts, stolen, "DELETE", amyPath+"/sessions", nil, "admin password 1", ""); res.StatusCode != http.StatusOK {
		t.Errorf("end sessions with the password: %d %s", res.StatusCode, body)
	}
	if res, body := confirmAs(t, ts, stolen, "POST", "/api/v1/restore", []byte("not a backup"), "admin password 1", ""); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("restore with the password: %d %s, want 422 for a file that isn't a backup", res.StatusCode, body)
	}

	// Your own password and two-factor sign-in are changed under your
	// account, with your current password or code, not here.
	for _, b := range []map[string]any{{"password": "attacker chosen 1"}, {"two_factor": false}} {
		res, body := confirmAs(t, ts, stolen, "PATCH", "/api/v1/users/"+itoa(john), b, "admin password 1", "")
		if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "/api/v1/me/") {
			t.Errorf("own account %v: %d %s, want 403 pointing to /api/v1/me/", b, res.StatusCode, body)
		}
	}
	loginAs(t, ts, "john", "admin password 1") // still the old password

	res, body := doAs(t, ts, token, "GET", "/api/v1/audit?action=password.confirm_failed", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "add a user") {
		t.Errorf("wrong passwords are not in the audit log: %s", body)
	}
}

// The password can come in the request's body, as before, or in the
// headers, on every endpoint that asks for it again.
func TestConfirmIdentityTakesHeaders(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "pässword with ünicode", "role": "admin"})
	admin := loginAs(t, ts, "john", "pässword with ünicode")
	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0
	if res, body := confirmAs(t, ts, admin, "POST", "/api/v1/backup", map[string]string{"passphrase": "correct horse"}, "pässword with ünicode", ""); res.StatusCode != http.StatusOK {
		t.Errorf("backup with the password in the headers: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, admin, "POST", "/api/v1/backup", map[string]string{"passphrase": "correct horse", "password": "pässword with ünicode"}); res.StatusCode != http.StatusOK {
		t.Errorf("backup with the password in the body: %d %s", res.StatusCode, body)
	}
}
