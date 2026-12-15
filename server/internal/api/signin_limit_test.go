package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// signInFrom sends a sign-in from the address addr ("host:port").
func signInFrom(h http.Handler, addr, user, pass string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, user, pass)))
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func signInServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s := newCameraAPI(t)
	if _, err := s.Store.AddUser(t.Context(), "admin", "the real password", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	return s, s.Handler()
}

// One IPv6 /64 holds 2^64 addresses, and any host on it can take as
// many as it likes. Before, each address had its own 5 failures, so
// moving through a /64 guessed without limit (LIM-2).
func TestIPv6PrefixIsLimited(t *testing.T) {
	_, h := signInServer(t)
	checked := 0
	for i := 1; i <= 200; i++ {
		// A different username each time, so only the address limits apply.
		rec := signInFrom(h, fmt.Sprintf("[2001:db8:1:2::%x]:5000", 0x100+i), fmt.Sprintf("user%d", i), "guess")
		switch rec.Code {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("429 without Retry-After")
			}
		default:
			t.Fatalf("guess %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if checked > prefixMaxFails {
		t.Errorf("%d of 200 guesses from one /64 were checked, want at most %d", checked, prefixMaxFails)
	}
	// Another /64 is not affected.
	if rec := signInFrom(h, "[2001:db8:1:3::1]:5000", "admin", "the real password"); rec.Code != http.StatusOK {
		t.Errorf("sign-in from another /64: %d %s", rec.Code, rec.Body)
	}
}

// A /64 is often a whole office, so its budget is bigger than one
// address's: a few people mistyping their passwords on the same LAN
// doesn't lock the office out.
func TestIPv6OfficeTyposDoNotLockTheLAN(t *testing.T) {
	_, h := signInServer(t)
	for i := 1; i <= 6; i++ {
		if rec := signInFrom(h, fmt.Sprintf("[2001:db8:5:6::%d]:5000", i), fmt.Sprintf("user%d", i), "typo"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("typo %d: %d", i, rec.Code)
		}
	}
	if rec := signInFrom(h, "[2001:db8:5:6::99]:5000", "admin", "the real password"); rec.Code != http.StatusOK {
		t.Errorf("sign-in on the same LAN after a few typos: %d %s", rec.Code, rec.Body)
	}
}

// An IPv4 address and the same address written as IPv4-mapped IPv6
// (as a dual-stack listener can see it) are one address.
func TestIPv4MappedAddressSharesItsLimit(t *testing.T) {
	_, h := signInServer(t)
	for i := range loginMaxFails {
		addr := "10.0.0.9:5000"
		if i%2 == 1 {
			addr = "[::ffff:10.0.0.9]:5000"
		}
		if rec := signInFrom(h, addr, fmt.Sprintf("user%d", i), "guess"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d", i, rec.Code)
		}
	}
	if rec := signInFrom(h, "[::ffff:10.0.0.9]:5000", "admin", "the real password"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after 5 failures from one address in two spellings: %d, want 429", rec.Code)
	}
}

// Guesses at one account from many addresses are slowed down: after a
// few, each further one waits a short, growing time, so guessing an
// admin's password (or code) from a botnet or a large IPv6 range goes at
// about one a minute. The user, signing in from where they have signed
// in before, is not held up meanwhile; someone at a new address gets in
// once a wait passes, if they ask first.
func TestAccountBackOff(t *testing.T) {
	s, h := signInServer(t)
	if rec := signInFrom(h, "192.0.2.10:5000", "admin", "the real password"); rec.Code != http.StatusOK {
		t.Fatalf("first sign-in: %d", rec.Code)
	}
	checked, refused := 0, 0
	for i := 1; i <= 100; i++ {
		rec := signInFrom(h, fmt.Sprintf("198.51.100.%d:5000", i), "Admin", "guess")
		switch rec.Code {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
			refused++
			secs, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
			if secs < 1 || secs > int(accountMaxBackoff/time.Second)+1 {
				t.Errorf("Retry-After %q, want 1 to %v", rec.Header().Get("Retry-After"), accountMaxBackoff)
			}
		default:
			t.Fatalf("guess %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if checked > accountFreeFails+1 {
		t.Errorf("%d of 100 guesses at one account from 100 addresses were checked, want at most %d", checked, accountFreeFails+1)
	}
	// The user, at the address they signed in from before, gets straight in.
	if rec := signInFrom(h, "192.0.2.10:6000", "admin", "the real password"); rec.Code != http.StatusOK {
		t.Errorf("sign-in from a known address during the guessing: %d %s", rec.Code, rec.Body)
	}
	// At a new address, the wait is short: once it passes, they get in.
	if rec := signInFrom(h, "203.0.113.7:5000", "admin", "the real password"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("sign-in from a new address during the back-off: %d, want 429", rec.Code)
	}
	s.accounts.mu.Lock()
	s.accounts.acct["admin"].until = time.Now() // as if the back-off had passed
	s.accounts.mu.Unlock()
	if rec := signInFrom(h, "203.0.113.7:5000", "admin", "the real password"); rec.Code != http.StatusOK {
		t.Errorf("sign-in from a new address once the back-off passed: %d %s", rec.Code, rec.Body)
	}
	// An account that doesn't exist answers the same, so the back-off
	// doesn't tell which usernames are real.
	for i := 1; i <= 20; i++ {
		signInFrom(h, fmt.Sprintf("198.51.100.%d:5000", i), "nobody", "guess")
	}
	if rec := signInFrom(h, "198.51.100.77:5000", "nobody", "guess"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("guessing a username that doesn't exist: %d, want 429 like a real one", rec.Code)
	}
}

// The back-off grows with each failure, up to a minute.
func TestAccountBackOffGrows(t *testing.T) {
	var g accountGuard
	now := time.Now()
	var last time.Duration
	for n := 1; n <= 20; n++ {
		g.failed("admin", now)
		wait := g.acct["admin"].until.Sub(now)
		if n < accountFreeFails && wait > 0 {
			t.Errorf("failure %d already waits %v", n, wait)
		}
		if n >= accountFreeFails && (wait < last || wait <= 0 || wait > accountMaxBackoff) {
			t.Errorf("failure %d waits %v after %v", n, wait, last)
		}
		last = wait
	}
	if last != accountMaxBackoff {
		t.Errorf("longest wait %v, want %v", last, accountMaxBackoff)
	}
}

// Where a user signs in from is kept in the audit log, so a restart, or
// an upgrade, doesn't forget it: while someone keeps guessing at the
// account, the user still gets in from where they signed in before.
// Before, those places were kept only in memory, and after a restart the
// guesses kept the user out from everywhere for as long as they went on
// (LIM-2).
func TestAccountBackOffRemembersPlacesAfterRestart(t *testing.T) {
	s, h := signInServer(t)
	for _, addr := range []string{"192.0.2.10:5000", "[2001:db8:7:8::1]:5000"} {
		if rec := signInFrom(h, addr, "admin", "the real password"); rec.Code != http.StatusOK {
			t.Fatalf("sign-in from %s: %d", addr, rec.Code)
		}
	}
	// Someone failed from here, which doesn't make it a place the user
	// signs in from.
	if rec := signInFrom(h, "198.51.100.200:5000", "admin", "guess"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("guess: %d", rec.Code)
	}
	// The server restarts: a new server on the same database.
	s = &Server{testToken: token, Store: s.Store, Log: s.Log}
	h = s.Handler()
	for i := 1; i <= 20; i++ {
		signInFrom(h, fmt.Sprintf("198.51.100.%d:5000", i), "admin", "guess")
	}
	if rec := signInFrom(h, "198.51.100.200:6000", "admin", "the real password"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("sign-in from where only guesses came from: %d, want 429", rec.Code)
	}
	for _, addr := range []string{"192.0.2.10:6000", "[2001:db8:7:8::99]:5000"} {
		if rec := signInFrom(h, addr, "Admin", "the real password"); rec.Code != http.StatusOK {
			t.Errorf("sign-in from %s, known before the restart, during the guessing: %d %s", addr, rec.Code, rec.Body)
		}
	}
}

// A signed-in user's own checks (their password again for a step-up, a
// password change, two-factor sign-in) back off by their session, not
// with guesses at their username at sign-in. Before, someone guessing
// at the account kept a signed-in user whose address had changed since
// they signed in (from the office to home, say) from confirming their
// password, changing it or turning on two-factor sign-in, for as long as
// the guessing went on (LIM-2). Guessing the password with a stolen
// session from many addresses is still slowed down.
func TestSessionChecksBackOffBySession(t *testing.T) {
	_, h := signInServer(t)
	sessionAt := func(addr string) string {
		rec := signInFrom(h, addr, "admin", "the real password")
		var out struct{ Token string }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || out.Token == "" {
			t.Fatalf("sign-in from %s: %d %s", addr, rec.Code, rec.Body)
		}
		return out.Token
	}
	mine, stolen := sessionAt("192.0.2.10:5000"), sessionAt("192.0.2.10:5001")
	send := func(tok, addr, method, path, body, password string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = addr
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Confirm-Password", base64.URLEncoding.EncodeToString([]byte(password)))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // signed in long ago

	// Someone keeps guessing at the account at sign-in.
	for i := 1; i <= 20; i++ {
		signInFrom(h, fmt.Sprintf("198.51.100.%d:5000", i), "admin", "guess")
	}
	// Someone else guesses the password with a stolen session, from many
	// addresses: slowed down as before.
	checked := 0
	for i := 1; i <= 100; i++ {
		rec := send(stolen, fmt.Sprintf("203.0.113.%d:5000", 100+i), "POST", "/api/v1/users", `{"username":"mallory","password":"mallory password","role":"admin"}`, "guess")
		switch rec.Code {
		case http.StatusForbidden:
			checked++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("guess %d with a stolen session: %d %s", i, rec.Code, rec.Body)
		}
	}
	if checked > accountFreeFails+1 {
		t.Errorf("%d of 100 guesses with a stolen session from 100 addresses were checked, want at most %d", checked, accountFreeFails+1)
	}
	// The user, at a new address, confirms their password and changes it.
	if rec := send(mine, "203.0.113.7:5000", "POST", "/api/v1/users", `{"username":"jo","password":"jo's password 1","role":"viewer"}`, "the real password"); rec.Code != http.StatusCreated {
		t.Errorf("step-up from a new address during the guessing: %d %s", rec.Code, rec.Body)
	}
	if rec := send(mine, "203.0.113.7:5000", "POST", "/api/v1/me/password", `{"current":"the real password","new":"a new password 1"}`, ""); rec.Code != http.StatusOK {
		t.Errorf("password change from a new address during the guessing: %d %s", rec.Code, rec.Body)
	}
}
