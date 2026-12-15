package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAuditFilters(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, e := range []struct{ actor, action, target, ip string }{
		{"sam", "login", "", "10.0.0.5"},
		{"Sam", "user.add", "user jo (operator)", "10.0.0.5"},
		{"admin", "user.update", "user jo: role admin", "192.168.1.9"},
		{"jo", "alarm.acknowledge", "alarm 12 on camera 3 (Gate)", "10.0.0.7"},
		{"jo", "export", "camera 3 (Gate) from ...", "10.0.0.7"},
		{"samuel", "users.list", "", "10.0.0.8"},
		{"jo", "video.live", "camera 4 (Yard), stream hi", "10.0.0.7"},
	} {
		// One entry an hour, from 9:00.
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`,
			base.Add(time.Duration(i)*time.Hour).Unix(), e.actor, e.action, e.target, e.ip); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(entries []AuditEntry) string {
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(e.Action + " ")
		}
		return strings.TrimSpace(b.String())
	}
	for name, c := range map[string]struct {
		f    AuditFilter
		want string
		more bool
	}{
		"everything, newest first": {AuditFilter{}, "video.live users.list export alarm.acknowledge user.update user.add login", false},
		"a user in any case":       {AuditFilter{Actor: "SAM"}, "user.add login", false},
		"not part of a name":       {AuditFilter{Actor: "sa"}, "", false},
		"an action family":         {AuditFilter{Action: "user."}, "user.update user.add", false},
		"a whole action":           {AuditFilter{Action: "export"}, "export", false},
		"text in a target":         {AuditFilter{Query: "GATE"}, "export alarm.acknowledge", false},
		"text in an action":        {AuditFilter{Query: "acknowledge"}, "alarm.acknowledge", false},
		"an address":               {AuditFilter{Query: "192.168."}, "user.update", false},
		"from 11:00":               {AuditFilter{After: base.Add(2 * time.Hour)}, "video.live users.list export alarm.acknowledge user.update", false},
		"before 11:00":             {AuditFilter{Before: base.Add(2 * time.Hour)}, "user.add login", false},
		"before 11:00:00.5":        {AuditFilter{Before: base.Add(2*time.Hour + time.Second/2)}, "user.update user.add login", false},
		"an hour":                  {AuditFilter{After: base.Add(time.Hour), Before: base.Add(2 * time.Hour)}, "user.add", false},
		"a page":                   {AuditFilter{Limit: 2}, "video.live users.list", true},
		"the last page":            {AuditFilter{Limit: 2, BeforeID: 3}, "user.add login", false},
		"filters together":         {AuditFilter{Actor: "jo", Query: "gate", Limit: 1}, "export", true},
	} {
		got, more, err := s.AuditEntries(ctx, c.f)
		if err != nil || ids(got) != c.want || more != c.more {
			t.Errorf("%s: %q more %v %v, want %q more %v", name, ids(got), more, err, c.want, c.more)
		}
	}
	// Times come back to the second, in UTC.
	got, _, _ := s.AuditEntries(ctx, AuditFilter{Limit: 1})
	if len(got) != 1 || !got[0].At.Equal(base.Add(6*time.Hour)) || got[0].At.Location() != time.UTC || got[0].IP != "10.0.0.7" {
		t.Errorf("entry: %+v", got)
	}
}

func TestAuditLimits(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO audit (at, actor, action) SELECT i, 'sam', 'login' FROM n`, MaxAuditExport+1); err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]int{0: DefaultAuditPage, 5: 5, MaxAuditPage: MaxAuditPage, 5000: MaxAuditPage} {
		got, more, err := s.AuditEntries(ctx, AuditFilter{Limit: limit})
		if err != nil || len(got) != want || !more {
			t.Errorf("limit %d: %d entries, more %v %v; want %d", limit, len(got), more, err, want)
		}
	}
	// A large limit is the most there can be, not the default.
	if log, _ := s.AuditLog(ctx, 5000); len(log) != MaxAuditPage {
		t.Errorf("AuditLog(5000): %d", len(log))
	}
	n := 0
	if err := s.EachAudit(ctx, AuditFilter{}, func(AuditEntry) error { n++; return nil }); err != nil || n != MaxAuditExport {
		t.Errorf("each: %d %v", n, err)
	}
	for f, want := range map[*AuditFilter]bool{{}: true, {BeforeID: MaxAuditExport + 1}: false, {Action: "logout"}: false} {
		if got, err := s.AuditTruncated(ctx, *f); err != nil || got != want {
			t.Errorf("truncated %+v: %v %v, want %v", *f, got, err, want)
		}
	}
	stop := errors.New("stop here")
	if err := s.EachAudit(ctx, AuditFilter{}, func(AuditEntry) error { return stop }); err != stop {
		t.Errorf("each stops on an error: %v", err)
	}
}

func TestAuditRetention(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if set, err := s.AuditSettings(ctx); err != nil || set.RetentionDays != DefaultAuditRetentionDays {
		t.Fatalf("default: %+v %v", set, err)
	}
	for days, ok := range map[int]bool{0: true, 1: false, 29: false, 30: true, 365: true, MaxAuditRetentionDays: true, MaxAuditRetentionDays + 1: false, -1: false} {
		err := s.SetAuditSettings(ctx, AuditSettings{RetentionDays: days})
		if ok && err != nil || !ok && !errors.Is(err, ErrBadAuditRetention) {
			t.Errorf("%d days: %v", days, err)
		}
	}
	// Damaged settings keep the log for the default time.
	if _, err := s.db.Exec(`UPDATE settings SET value = '{"retention_days": 3}' WHERE key = ?`, auditSettingsKey); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.AuditSettings(ctx); set.RetentionDays != DefaultAuditRetentionDays {
		t.Errorf("damaged: %+v", set)
	}

	now := time.Now()
	for _, age := range []int{400, 366, 100, 0} {
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action, target) VALUES (?, 'sam', 'login', ?)`, now.AddDate(0, 0, -age).Unix(), age); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() string {
		log, _ := s.AuditLog(ctx, 100)
		var out []string
		for _, e := range log {
			out = append(out, e.Action+":"+e.Target)
		}
		return strings.Join(out, " ")
	}
	if n, err := s.PruneAudit(ctx, now); err != nil || n != 2 {
		t.Fatalf("prune a year: %d %v", n, err)
	}
	if got := kept(); !strings.HasPrefix(got, "audit.prune:2 entries from before ") || !strings.HasSuffix(got, "(kept 365 days) login:0 login:100") {
		t.Errorf("after a year's prune: %s", got)
	}
	// Nothing to delete: nothing recorded.
	if n, err := s.PruneAudit(ctx, now); err != nil || n != 0 {
		t.Errorf("again: %d %v", n, err)
	}
	if err := s.SetAuditSettings(ctx, AuditSettings{}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneAudit(ctx, now.AddDate(10, 0, 0)); err != nil || n != 0 {
		t.Errorf("kept forever: %d %v", n, err)
	}
	if err := s.SetAuditSettings(ctx, AuditSettings{RetentionDays: 30}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneAudit(ctx, now); err != nil || n != 1 || strings.Contains(kept(), "login:100") {
		t.Errorf("30 days: %d %v %s", n, err, kept())
	}
}

func TestAuditPruneGoesInBatches(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := time.Now().AddDate(-2, 0, 0).Unix()
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO audit (at, actor, action) SELECT ?, 'sam', 'login' FROM n`, 2*auditPruneBatch+7, old); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneAudit(ctx, time.Now()); err != nil || n != 2*auditPruneBatch+7 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if log, _ := s.AuditLog(ctx, 10); len(log) != 1 || log[0].Action != "audit.prune" || log[0].Actor != "server" {
		t.Errorf("left: %+v", log)
	}
}

// SignIns lists where each user signed in from since a time, and when
// they last did, from the audit log: not failed sign-ins or other
// actions.
func TestSignIns(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, e := range []struct {
		hours             int
		actor, action, ip string
	}{
		{0, "sam", "login", "10.0.0.5"},  // before since
		{24, "sam", "login", "10.0.0.5"}, // since
		{30, "sam", "login", "10.0.0.5"}, // the last from there
		{25, "sam", "login", "10.0.0.6"},
		{26, "jo", "login.failed", "10.0.0.7"},
		{27, "jo", "user.add", "10.0.0.8"},
	} {
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, ?, '', ?)`,
			base.Add(time.Duration(e.hours)*time.Hour).Unix(), e.actor, e.action, e.ip); err != nil {
			t.Fatal(err)
		}
	}
	ins, err := s.SignIns(t.Context(), base.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]time.Time{}
	for _, in := range ins {
		got[in.Username+" "+in.IP] = in.At
	}
	want := map[string]time.Time{
		"sam 10.0.0.5": base.Add(30 * time.Hour),
		"sam 10.0.0.6": base.Add(25 * time.Hour),
	}
	if len(got) != len(want) {
		t.Fatalf("sign-ins %v, want %v", got, want)
	}
	for k, at := range want {
		if !got[k].Equal(at) {
			t.Errorf("%s: %v, want %v", k, got[k], at)
		}
	}
}
