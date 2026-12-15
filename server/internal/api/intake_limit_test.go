package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// intakeTokens adds an HTTP integration and an access system and returns
// their tokens.
func intakeTokens(t *testing.T, ts *httptest.Server) (integration, accessSystem string) {
	t.Helper()
	res, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "http", "name": "Intruder panel", "enabled": true, "config": map[string]any{"kind": "intruder"}})
	var in store.Integration
	json.Unmarshal(body, &in)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add integration: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "POST", "/api/v1/access/systems", map[string]string{"name": "Main ACS"})
	var sys store.AccessSystem
	json.Unmarshal(body, &sys)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add access system: %d %s", res.StatusCode, body)
	}
	return in.Token, sys.Token
}

// Someone mistyping their password at a workstation that shares an
// address with an alarm panel (a branch behind NAT, a bridge on the
// server computer, a reverse proxy) must not silence the panel: before,
// five wrong passwords made the server refuse its alarms for 15 minutes,
// valid token or not (LIM-1, INT-1).
func TestWrongPasswordsDoNotBlockAlarmIntake(t *testing.T) {
	ts := newCameraServer(t)
	intTok, acsTok := intakeTokens(t, ts)
	for range loginMaxFails + 1 {
		doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "typo"})
	}
	if res, body := doAs(t, ts, intTok, "POST", "/api/v1/points/events", map[string]any{"point": "zone 2", "state": "active"}); res.StatusCode != http.StatusNoContent {
		t.Errorf("panel event with a valid token after wrong passwords: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, intTok, "POST", "/api/v1/data", map[string]any{"text": "AB12 CDE"}); res.StatusCode != http.StatusCreated {
		t.Errorf("data with a valid token after wrong passwords: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, acsTok, "POST", "/api/v1/access/events", map[string]any{"door": "1", "event": "forced"}); res.StatusCode != http.StatusCreated {
		t.Errorf("door event with a valid token after wrong passwords: %d %s", res.StatusCode, body)
	}
}

// The other way round: a bridge left on an old token must not lock
// people out of signing in from its address.
func TestBadIntakeTokensDoNotBlockSignIn(t *testing.T) {
	ts := newCameraServer(t)
	intakeTokens(t, ts)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password", "role": "operator"})
	for range loginMaxFails + 1 {
		doAs(t, ts, "acs_wrong", "POST", "/api/v1/access/events", map[string]any{"door": "1", "event": "forced"})
		doAs(t, ts, "int_wrong", "POST", "/api/v1/points/events", map[string]any{"point": "1", "state": "active"})
	}
	if res, body := doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "op", "password": "operator password"}); res.StatusCode != http.StatusOK {
		t.Errorf("a correct sign-in after bad intake tokens: %d %s", res.StatusCode, body)
	}
}

// Bad intake tokens are still throttled, on their own budget, and are
// reported like a failed sign-in, so a guessing address is noticed. A
// valid token from that address still gets through.
func TestBadIntakeTokensAreThrottledAndReported(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	intTok, acsTok := intakeTokens(t, ts)
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()

	for i := range intakeMaxFails {
		res, _ := doAs(t, ts, "acs_wrong", "POST", "/api/v1/access/events", map[string]any{"door": "1", "event": "forced"})
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("bad token %d: %d", i, res.StatusCode)
		}
	}
	res, _ := doAs(t, ts, "int_wrong", "POST", "/api/v1/points/events", map[string]any{"point": "1", "state": "active"})
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Errorf("bad token past the limit: %d, Retry-After %q; want 429 with a Retry-After", res.StatusCode, res.Header.Get("Retry-After"))
	}
	res, _ = doAs(t, ts, "", "POST", "/api/v1/access/events", map[string]any{"door": "1", "event": "forced"})
	if res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("no token past the limit: %d, want 429", res.StatusCode)
	}
	if res, body := doAs(t, ts, intTok, "POST", "/api/v1/points/events", map[string]any{"point": "zone 1", "state": "active"}); res.StatusCode != http.StatusNoContent {
		t.Errorf("valid integration token from a throttled address: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, acsTok, "POST", "/api/v1/access/events", map[string]any{"door": "1", "event": "forced"}); res.StatusCode != http.StatusCreated {
		t.Errorf("valid access system token from a throttled address: %d %s", res.StatusCode, body)
	}

	failed, blocked := 0, 0
	deadline := time.After(2 * time.Second)
	for failed < intakeMaxFails || blocked < 1 {
		select {
		case e := <-sub:
			switch e.Type {
			case events.LoginFailed:
				failed++
				if e.Data["ip"] == "" || e.Data["token"] != "access system" {
					t.Errorf("failed event data %v", e.Data)
				}
			case events.LoginRateLimit:
				blocked++
			}
		case <-deadline:
			t.Fatalf("got %d failed and %d blocked events, want %d and 1", failed, blocked, intakeMaxFails)
		}
	}
	res, body := doAs(t, ts, token, "GET", "/api/v1/audit?action=intake.", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"action":"intake.failed"`) {
		t.Errorf("bad intake tokens are not in the audit log: %s", body)
	}
}
