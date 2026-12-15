package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func doAs(t *testing.T, ts *httptest.Server, tok, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rd)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func loginAs(t *testing.T, ts *httptest.Server, user, pass string) string {
	t.Helper()
	res, body := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pass})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login %s: %d %s", user, res.StatusCode, body)
	}
	var out struct {
		Token string `json:"token"`
	}
	json.Unmarshal(body, &out)
	return out.Token
}

func TestRolesAndAudit(t *testing.T) {
	ts := newCameraServer(t)

	// The bootstrap token creates the first users.
	for _, u := range []map[string]string{
		{"username": "john", "password": "admin password 1", "role": "admin"},
		{"username": "guard", "password": "viewer password 1", "role": "viewer"},
	} {
		if res, body := doAs(t, ts, token, "POST", "/api/v1/users", u); res.StatusCode != http.StatusCreated {
			t.Fatalf("add user: %d %s", res.StatusCode, body)
		}
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "x", "password": "short", "role": "viewer"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("weak password: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "y", "password": "long enough 1", "role": "boss"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad role: %d", res.StatusCode)
	}

	admin := loginAs(t, ts, "john", "admin password 1")
	guard := loginAs(t, ts, "guard", "viewer password 1")

	// A viewer can watch but not change anything.
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/cameras", nil); res.StatusCode != http.StatusOK {
		t.Errorf("viewer list cameras: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "password": "right"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer add camera: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/users", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer list users: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, guard, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"role":"viewer"`) {
		t.Errorf("me: %d %s", res.StatusCode, body)
	}

	// An admin can.
	if res, body := doAs(t, ts, admin, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Errorf("admin add camera: %d %s", res.StatusCode, body)
	}

	// Logging out ends the session.
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/auth/logout", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("logout: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/cameras", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("after logout: %d", res.StatusCode)
	}

	// The audit log names who did what.
	res, body := doAs(t, ts, admin, "GET", "/api/v1/audit", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("audit: %d", res.StatusCode)
	}
	for _, want := range []string{`"actor":"system","action":"user.add"`, `"actor":"john","action":"camera.add"`, `"actor":"guard","action":"logout"`, `"action":"login"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("audit log missing %s", want)
		}
	}
	if strings.Contains(string(body), "password 1") {
		t.Error("audit log contains a password")
	}

	// The last admin is protected through the API too.
	var users struct {
		Users []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"users"`
	}
	_, body = doAs(t, ts, admin, "GET", "/api/v1/users", nil)
	json.Unmarshal(body, &users)
	for _, u := range users.Users {
		if u.Username == "john" {
			res, _ := doAs(t, ts, admin, "PATCH", "/api/v1/users/"+itoa(u.ID), map[string]string{"role": "viewer"})
			if res.StatusCode != http.StatusConflict {
				t.Errorf("demote last admin: %d", res.StatusCode)
			}
		}
	}
}

func TestLoginLimiter(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	for i := 0; i < loginMaxFails; i++ {
		res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "john", "password": "nope"})
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "john", "password": "admin password 1"})
	if res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("after %d failures: %d, want 429", loginMaxFails, res.StatusCode)
	}
}

// Wrong passwords sent all at once must not get past the limit: before,
// every request checked the limit before any had failed, so 57 of 60
// parallel guesses from one address had their password checked.
func TestLoginLimiterHoldsAgainstParallelGuesses(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	const guesses = 40
	codes := make(chan int, guesses)
	var wg sync.WaitGroup
	for range guesses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "john", "password": "nope"})
			codes <- res.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	checked := 0
	for c := range codes {
		switch c {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
		default:
			t.Errorf("unexpected answer %d", c)
		}
	}
	if checked > loginMaxFails {
		t.Errorf("%d of %d parallel guesses had their password checked, want at most %d", checked, guesses, loginMaxFails)
	}
	res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "john", "password": "admin password 1"})
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Errorf("after the guesses: %d, Retry-After %q; want 429 with a Retry-After", res.StatusCode, res.Header.Get("Retry-After"))
	}
}

// An attempt holds its place while it is checked: with as many under
// way as the address has left, the next waits, and is refused once they
// all fail.
func TestLoginLimiterReservesAttempts(t *testing.T) {
	defer func(d time.Duration) { loginWait = d }(loginWait)
	loginWait = 50 * time.Millisecond
	var l loginLimiter
	ctx := context.Background()
	for i := range loginMaxFails {
		if !l.begin(ctx, "10.0.0.9") {
			t.Fatalf("attempt %d refused", i)
		}
	}
	if l.begin(ctx, "10.0.0.9") {
		t.Fatal("a sixth attempt went ahead while five were being checked")
	}
	if !l.begin(ctx, "10.0.0.10") {
		t.Fatal("another address had to wait")
	}
	l.done("10.0.0.10")

	// One finishes well: a waiting attempt goes ahead.
	go func() {
		time.Sleep(10 * time.Millisecond)
		l.done("10.0.0.9")
	}()
	if !l.begin(ctx, "10.0.0.9") {
		t.Fatal("a waiting attempt was refused when a place came free")
	}
	// All five fail: the address is blocked, and the fifth failure says so.
	for i := range loginMaxFails {
		if blocks := l.failed("10.0.0.9", time.Now()); blocks != (i == loginMaxFails-1) {
			t.Errorf("failure %d: blocks %v", i, blocks)
		}
		l.done("10.0.0.9")
	}
	if l.begin(ctx, "10.0.0.9") {
		t.Fatal("a blocked address went ahead")
	}
	if wait := l.retryAfter("10.0.0.9", time.Now()); wait < loginWindow-time.Minute || wait > loginWindow {
		t.Errorf("retry after %v, want about %v", wait, loginWindow)
	}
}

// When the server is already checking as many passwords as it allows,
// a sign-in is told to try again soon rather than queue without end.
func TestLoginWhenBusy(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	release := store.HoldPasswordChecksForTests()
	res, body := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "john", "password": "admin password 1"})
	release()
	if res.StatusCode != http.StatusServiceUnavailable || res.Header.Get("Retry-After") == "" {
		t.Errorf("busy: %d %s, want 503 with a Retry-After", res.StatusCode, body)
	}
	if tok := loginAs(t, ts, "john", "admin password 1"); tok == "" {
		t.Error("no sign-in once the server had time again")
	}
}

func TestMediaAuth(t *testing.T) {
	s := newCameraAPI(t)
	s.MediaAPIUser, s.MediaAPIPass = "amaxvms-server", "secret-1"
	api := httptest.NewTLSServer(s.Handler())
	defer api.Close()
	doAs(t, api, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	tok := loginAs(t, api, "guard", "viewer password 1")
	doAs(t, api, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	opTok := loginAs(t, api, "op", "operator password 1")

	auth := httptest.NewServer(s.MediaAuthHandler())
	defer auth.Close()
	ask := func(req map[string]string) int {
		b, _ := json.Marshal(req)
		res, err := http.Post(auth.URL, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	cases := []struct {
		name string
		req  map[string]string
		want int
	}{
		{"viewer token as password", map[string]string{"ip": "10.0.0.9", "user": "guard", "password": tok, "action": "read", "path": "cam1_lo"}, 200},
		{"viewer token as bearer", map[string]string{"ip": "10.0.0.9", "token": tok, "action": "playback", "path": "cam1_hi"}, 200},
		// A viewer plays clips of up to 30 minutes, but can't take two
		// hours away from the playback port: that is an export.
		{"viewer plays a clip", map[string]string{"ip": "10.0.0.9", "token": tok, "action": "playback", "path": "cam1_hi", "query": "path=cam1_hi&start=2026-12-10T09:00:00Z&duration=1800&format=fmp4"}, 200},
		{"viewer downloads two hours", map[string]string{"ip": "10.0.0.9", "token": tok, "action": "playback", "path": "cam1_hi", "query": "path=cam1_hi&start=2026-12-10T09:00:00Z&duration=7200&format=mp4"}, 401},
		{"viewer with a bad duration", map[string]string{"ip": "10.0.0.9", "token": tok, "action": "playback", "path": "cam1_hi", "query": "duration=1h"}, 401},
		{"operator downloads two hours", map[string]string{"ip": "10.0.0.9", "token": opTok, "action": "playback", "path": "cam1_hi", "query": "path=cam1_hi&duration=7200"}, 200},
		{"wrong token", map[string]string{"ip": "10.0.0.9", "password": strings.Repeat("a", 64), "action": "read"}, 401},
		{"no token", map[string]string{"ip": "10.0.0.9", "action": "read"}, 401},
		{"publish never", map[string]string{"ip": "127.0.0.1", "token": tok, "action": "publish"}, 401},
		{"viewer under another name", map[string]string{"ip": "10.0.0.9", "user": "admin", "password": tok, "action": "read", "path": "cam1_lo"}, 401},
		{"api from localhost with the server's login", map[string]string{"ip": "127.0.0.1", "user": "amaxvms-server", "password": "secret-1", "action": "api"}, 200},
		{"api from localhost without it", map[string]string{"ip": "127.0.0.1", "action": "api"}, 401},
		{"api from localhost, wrong password", map[string]string{"ip": "127.0.0.1", "user": "amaxvms-server", "password": "guess", "action": "api"}, 401},
		{"api from network", map[string]string{"ip": "10.0.0.9", "user": "amaxvms-server", "password": "secret-1", "action": "api"}, 401},
	}
	for _, c := range cases {
		if got := ask(c.req); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }

// A backup holds the key to every camera password and the server's TLS
// key, so a session token alone, stolen and days old, can't make one:
// the admin's password is asked for again unless they signed in moments
// ago.
func TestBackupAsksForThePasswordAgain(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	admin := loginAs(t, ts, "john", "admin password 1")

	// Just signed in: the password was checked moments ago.
	if res, body := doAs(t, ts, admin, "POST", "/api/v1/backup", map[string]string{"passphrase": "correct horse"}); res.StatusCode != http.StatusOK {
		t.Fatalf("fresh session: %d %s", res.StatusCode, body)
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	cases := []struct {
		name string
		body map[string]string
		want int
	}{
		{"no password", map[string]string{"passphrase": "correct horse"}, http.StatusForbidden},
		{"wrong password", map[string]string{"passphrase": "correct horse", "password": "guess"}, http.StatusForbidden},
		{"right password", map[string]string{"passphrase": "correct horse", "password": "admin password 1"}, http.StatusOK},
		{"short passphrase is checked first", map[string]string{"passphrase": "short"}, http.StatusBadRequest},
	}
	for _, c := range cases {
		res, body := doAs(t, ts, admin, "POST", "/api/v1/backup", c.body)
		if res.StatusCode != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, res.StatusCode, body, c.want)
		}
		if c.want == http.StatusForbidden && !strings.Contains(string(body), `"password_required":true`) {
			t.Errorf("%s: %s doesn't say a password is needed", c.name, body)
		}
	}
	res, body := doAs(t, ts, admin, "GET", "/api/v1/audit", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"action":"password.confirm_failed"`) {
		t.Errorf("the wrong password isn't in the audit log: %s", body)
	}
}

// A user can sign out every other device, and an admin can sign a user
// out everywhere (a lost laptop), without changing the password.
func TestEndingSessions(t *testing.T) {
	ts := newCameraServer(t)
	_, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "amy", "password": "operator password", "role": "operator"})
	var amy struct{ ID int64 }
	json.Unmarshal(body, &amy)
	here := loginAs(t, ts, "amy", "operator password")
	laptop := loginAs(t, ts, "amy", "operator password")

	res, body := doAs(t, ts, here, "DELETE", "/api/v1/me/sessions", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ended":1`) {
		t.Fatalf("end my other sessions: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, laptop, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("the laptop is still signed in: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, here, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK {
		t.Errorf("this device was signed out: %d", res.StatusCode)
	}

	if res, _ := doAs(t, ts, here, "DELETE", "/api/v1/users/"+itoa(amy.ID)+"/sessions", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("an operator ended sessions for a user: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, token, "DELETE", "/api/v1/users/"+itoa(amy.ID)+"/sessions", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ended":1`) {
		t.Fatalf("admin ends amy's sessions: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, here, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("amy is still signed in: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/users/999/sessions", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown user: %d", res.StatusCode)
	}
	loginAs(t, ts, "amy", "operator password") // the account still works
}

// TestFailedSignInUsernameIsCut checks that the username a failed sign-in
// event carries, which anyone can type, is cut short before rules, emails
// and chats see it.
func TestFailedSignInUsernameIsCut(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	sub, unsub := s.Bus.Subscribe(16)
	defer unsub()
	long := strings.Repeat("<!channel> ", 50)
	if res, _ := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": long, "password": "nope"}); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login: %d", res.StatusCode)
	}
	e := nextEvent(t, sub)
	name, _ := e.Data["username"].(string)
	if e.Type != events.LoginFailed || len(name) > 64 || !strings.HasPrefix(name, "<!channel>") {
		t.Errorf("event %s username %q", e.Type, name)
	}
}
