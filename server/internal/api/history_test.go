package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHistorySettingsAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	admin := loginAs(t, ts, "john", "admin password 1")

	// Without a media server here, video counts as kept until the disk is
	// full, so history follows it for the default year.
	res, body := doAs(t, ts, admin, "GET", "/api/v1/history/settings", nil)
	if res.StatusCode != http.StatusOK || string(body) != `{"retention_days":0,"kept_days":365,"default_retention_days":365,"min_retention_days":7,"max_retention_days":3660,"site_logs":true}`+"\n" {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, at.op, "PUT", "/api/v1/history/settings", map[string]int{"retention_days": 400}); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator put: %d", res.StatusCode)
	}
	for _, bad := range []any{map[string]int{"retention_days": 6}, map[string]int{"retention_days": 3661}, map[string]int{}} {
		if res, b := doAs(t, ts, admin, "PUT", "/api/v1/history/settings", bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, res.StatusCode, b)
		}
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	// A set time where history followed the video may delete it sooner.
	res, body = doAs(t, ts, admin, "PUT", "/api/v1/history/settings", map[string]int{"retention_days": 90})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
		t.Fatalf("set time without password: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, admin, "PUT", "/api/v1/history/settings", map[string]any{"retention_days": 90, "password": "admin password 1"})
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), `{"retention_days":90,"kept_days":90,`) {
		t.Fatalf("with password: %d %s", res.StatusCode, body)
	}
	if e := at.event(t, HistorySettingsChanged); e.Data["retention_days"] != float64(90) && e.Data["retention_days"] != 90 {
		t.Errorf("event: %+v", e)
	}
	// Longer needs nothing more.
	if res, body := doAs(t, ts, admin, "PUT", "/api/v1/history/settings", map[string]int{"retention_days": 400}); res.StatusCode != http.StatusOK {
		t.Fatalf("longer: %d %s", res.StatusCode, body)
	}
	if set, _ := at.api.Store.HistorySettings(context.Background()); set.RetentionDays != 400 {
		t.Errorf("saved: %+v", set)
	}
	log, _ := at.api.Store.AuditLog(context.Background(), 1)
	if len(log) != 1 || log[0].Action != "settings.history" || log[0].Target != "keep event history 400 days, was 90 days" {
		t.Errorf("audit: %+v", log)
	}
}
