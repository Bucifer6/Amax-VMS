package api

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// When the server's clock jumped ahead and the new time is right, an
// admin says so in System health instead of restarting the server:
// deleting old recordings resumes at the next sweep. It needs the
// admin's password again, as keeping recordings for less time does.
func TestAcceptClock(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	ts := ht.ts
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	admin := loginAs(t, ts, "john", "admin password 1")
	rec := filepath.Join(t.TempDir(), "video")
	if err := media.MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	mgr, err := media.NewManager(media.Settings{DataDir: t.TempDir(), RecordingsDir: rec, RetentionDays: 30}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ht.api.Media = mgr
	const path = "/api/v1/system/clock/accept"

	// Nothing to accept.
	res, body := doAs(t, ts, admin, "POST", path, nil)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"error":"Deleting is not paused for the clock."`) {
		t.Fatalf("not paused: %d %s", res.StatusCode, body)
	}

	// A recording 5 days old, and the clock jumps a year ahead.
	now := time.Now().Round(0)
	start := now.Add(-5 * 24 * time.Hour)
	p := filepath.Join(rec, media.PathName(ht.camA, "hi"), start.Format("2006-01-02_15-04-05")+"-000000.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("video"), 0o600)
	os.Chtimes(p, start.Add(time.Minute), start.Add(time.Minute))
	policy := func(context.Context) (media.Retention, error) { return media.Retention{DefaultDays: 30}, nil }
	kept := func() bool { _, err := os.Stat(p); return err == nil }
	mgr.SweepForTests(ctx, policy, now, time.Hour)
	mgr.SweepForTests(ctx, policy, now.AddDate(1, 0, 0), time.Hour+5*time.Minute)
	if !kept() || !mgr.RetentionPaused().Paused {
		t.Fatal("deleting is not paused after the clock jumped")
	}

	// The problem offers the button to admins only.
	clockProblem := func(tok string) *HealthProblem {
		for _, p := range ht.overview(t, tok).Problems {
			if p.Key == "storage.clock" {
				return &p
			}
		}
		return nil
	}
	pr := clockProblem(admin)
	if pr == nil || !slices.Equal(pr.Actions, []string{"accept_clock"}) ||
		!strings.Contains(pr.Detail, `an admin can choose "The new time is right" in System health, or restart the server`) {
		t.Fatalf("admin's problem: %+v", pr)
	}
	if pr := clockProblem(ht.op); pr == nil || pr.Actions != nil {
		t.Errorf("operator's problem: %+v", pr)
	}
	_, body = doAs(t, ts, ht.op, "GET", "/api/v1/health/overview", nil)
	if strings.Count(string(body), `"actions"`) != 0 {
		t.Errorf("operator's overview has actions: %s", body)
	}
	_, body = doAs(t, ts, admin, "GET", "/api/v1/health/overview", nil)
	if strings.Count(string(body), `"actions"`) != 1 {
		t.Errorf("admin's overview: actions on other problems too: %s", body)
	}

	// Viewers and operators can't.
	for _, tok := range []string{ht.guard, ht.op} {
		if res, _ := doAs(t, ts, tok, "POST", path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("not admin: %d", res.StatusCode)
		}
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	res, body = doAs(t, ts, admin, "POST", path, nil)
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) || !strings.Contains(string(body), `"two_factor_required":false`) {
		t.Fatalf("without password: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, admin, "POST", path, map[string]string{"password": "wrong password 1"})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
		t.Fatalf("wrong password: %d %s", res.StatusCode, body)
	}
	if !mgr.RetentionPaused().Paused {
		t.Fatal("accepted without the password")
	}
	res, body = doAs(t, ts, admin, "POST", path, map[string]string{"password": "admin password 1"})
	if res.StatusCode != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("accept: %d %s", res.StatusCode, body)
	}
	if mgr.RetentionPaused().Paused || clockProblem(admin) != nil {
		t.Fatal("still paused after accepting")
	}
	log, _ := ht.api.Store.AuditLog(ctx, 1)
	if len(log) != 1 || log[0].Action != "settings.clock_accept" || log[0].Actor != "john" || !strings.Contains(log[0].Target, " days ahead") {
		t.Errorf("audit: %+v", log)
	}
	// Retention deletes again at the next sweep.
	mgr.SweepForTests(ctx, policy, now.AddDate(1, 0, 0).Add(5*time.Minute), time.Hour+10*time.Minute)
	if kept() {
		t.Error("the recording past its retention at the new time was kept")
	}
	if res, _ := doAs(t, ts, admin, "POST", path, map[string]string{"password": "admin password 1"}); res.StatusCode != http.StatusConflict {
		t.Errorf("second accept: %d", res.StatusCode)
	}
}
