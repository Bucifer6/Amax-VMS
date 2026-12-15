package store

import (
	"context"
	"testing"
	"time"
)

// openV018 makes a database in dir that looks like v0.18.4's, with a
// signed-in session that started 2 days ago, two years of audit log and
// a fire alarm nobody acknowledged, an hour old. It returns the session
// token.
func openV018(t *testing.T, dir string) string {
	t.Helper()
	ctx := context.Background()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.AddUser(ctx, "sam", "correct horse battery", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	token, _, _, err := s.NewSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := s.db.Exec(`UPDATE sessions SET created_at = ?`, now.Add(-48*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM audit`); err != nil {
		t.Fatal(err)
	}
	// Entries sit half a day off each day's boundary, so a test that
	// reads the clock again later still finds the same ones a year old.
	for d := range 730 {
		at := now.AddDate(0, 0, -d).Add(-12 * time.Hour)
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action) VALUES (?, 'sam', 'user.login')`, at.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.StartAlarm(ctx, 1, "fire", "Zone 1", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// v0.18.4 had no last_seen, and none of this release's settings.
	if _, err := s.db.Exec(`ALTER TABLE sessions DROP COLUMN last_seen`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM settings`); err != nil {
		t.Fatal(err)
	}
	return token
}

// A site upgrading from v0.18.4 keeps its sessions, its whole audit log
// and a quiet alarm queue (review R3, F2 and F5).
func TestUpgradeFromV018KeepsWhatTheSiteHad(t *testing.T) {
	dir := t.TempDir()
	token := openV018(t, dir)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()

	// Sessions in use stay signed in: idle time starts at the upgrade.
	if n, err := s.PruneSessions(ctx); err != nil || n != 0 {
		t.Fatalf("pruned %d sessions: %v", n, err)
	}
	if _, ses, err := s.UserForSession(ctx, token); err != nil || now.Sub(ses.LastUsed) > time.Minute {
		t.Fatalf("session after the upgrade: %+v %v", ses, err)
	}

	// The audit log v0.18.4 kept for ever is still kept for ever.
	if set, err := s.AuditSettings(ctx); err != nil || set.RetentionDays != 0 {
		t.Fatalf("audit settings: %+v %v", set, err)
	}
	if n, err := s.PruneAudit(ctx, now); err != nil || n != 0 {
		t.Fatalf("pruned %d audit entries: %v", n, err)
	}
	var left int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit`).Scan(&left); err != nil || left != 730 {
		t.Fatalf("%d audit entries left: %v", left, err)
	}

	// The old alarm never escalates; one raised after the upgrade does.
	if got, err := s.EscalateAlarms(ctx, now.Add(time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("old alarms escalated: %+v %v", got, err)
	}
	fresh, _, err := s.StartAlarm(ctx, 2, "fire", "Zone 2", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.EscalateAlarms(ctx, now.Add(time.Hour))
	if err != nil || len(got) != 1 || got[0].ID != fresh.ID {
		t.Fatalf("new alarm: %+v %v", got, err)
	}

	// An admin's choice is kept; reopening doesn't upgrade again.
	if err := s.SetAuditSettings(ctx, AuditSettings{RetentionDays: 365}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The deferred Close above closes the first store; this one must be
	// closed too, or Windows can't remove the test's folder.
	defer s.Close()
	if set, _ := s.AuditSettings(ctx); set.RetentionDays != 365 {
		t.Fatalf("audit settings after reopening: %+v", set)
	}
	// Entries from 365 days and 12 hours ago onwards go: 365 of them.
	if n, err := s.PruneAudit(ctx, now); err != nil || n != 365 {
		t.Fatalf("pruned %d audit entries once an admin chose a year: %v", n, err)
	}
}

// A new server keeps its audit log for the default time, whatever it has
// recorded, and escalates every alarm.
func TestNewDatabaseKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	if err := s.Audit(ctx, "sam", "user.login", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartAlarm(ctx, 1, "fire", "Zone 1", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if set, _ := s.AuditSettings(ctx); set.RetentionDays != DefaultAuditRetentionDays {
		t.Fatalf("audit settings: %+v", set)
	}
	if got, err := s.EscalateAlarms(ctx, now); err != nil || len(got) != 1 {
		t.Fatalf("escalated: %+v %v", got, err)
	}
}
