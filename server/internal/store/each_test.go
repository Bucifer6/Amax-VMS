package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// checkpointsFully writes to the database and reports whether the
// write-ahead log can then be checkpointed in full, which it can't while
// a read is held open.
func checkpointsFully(t *testing.T, s *Store) bool {
	t.Helper()
	ctx := context.Background()
	if err := s.Audit(ctx, "jo", "user.login", "", ""); err != nil {
		t.Fatal(err)
	}
	var busy, log, done int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &log, &done); err != nil {
		t.Fatal(err)
	}
	return busy == 0 && done == log
}

// A download whose client stops reading holds no read open, so the
// database's log can still be checkpointed while it waits (review F4).
func TestDownloadsHoldNoReadWhileSending(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 3 {
		if err := s.Audit(ctx, "sam", "user.login", "", ""); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.StartAlarm(ctx, 1, "fire", strconv.Itoa(i), now.Add(-time.Duration(i+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	if err := s.EachAudit(ctx, AuditFilter{}, func(AuditEntry) error {
		if calls++; calls == 1 && !checkpointsFully(t, s) {
			t.Error("the audit download holds a read open")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	calls = 0
	f := ReportFilter{After: now.Add(-time.Hour), Before: now, Zone: time.UTC, Now: now}
	if _, err := s.EachReportAlarm(ctx, f, func(ReportAlarm) error {
		if calls++; calls == 1 && !checkpointsFully(t, s) {
			t.Error("the alarm download holds a read open")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Read a page at a time, every alarm comes once, newest first, even when
// many started at the same moment across pages, and the limit holds.
func TestEachReportAlarmPages(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	total := 2*eachPage + 7
	for i := range total {
		// Ten alarms each second, so pages end within a second.
		if _, _, err := s.StartAlarm(ctx, int64(i%10+1), "fire", strconv.Itoa(i), now.Add(-time.Duration(i/10+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	f := ReportFilter{After: now.Add(-time.Hour), Before: now, Zone: time.UTC, Now: now}
	for _, c := range []struct {
		limit, want int
		truncated   bool
	}{{0, total, false}, {total, total, false}, {total - 1, total - 1, true}, {eachPage, eachPage, true}, {eachPage + 1, eachPage + 1, true}} {
		f.Limit = c.limit
		seen := map[int64]bool{}
		var last *ReportAlarm
		truncated, err := s.EachReportAlarm(ctx, f, func(a ReportAlarm) error {
			if seen[a.ID] {
				t.Fatalf("limit %d: alarm %d twice", c.limit, a.ID)
			}
			seen[a.ID] = true
			if last != nil && (a.Started.After(last.Started) || a.Started.Equal(last.Started) && a.ID > last.ID) {
				t.Fatalf("limit %d: alarm %d after %d", c.limit, a.ID, last.ID)
			}
			last = &a
			return nil
		})
		if err != nil || len(seen) != c.want || truncated != c.truncated {
			t.Errorf("limit %d: %d alarms, truncated %v, %v; want %d, %v", c.limit, len(seen), truncated, err, c.want, c.truncated)
		}
	}
}
