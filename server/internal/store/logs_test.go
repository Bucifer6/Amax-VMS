package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSiteLogs(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, e := range []SystemEvent{
		{Type: LogServer, Severity: LogInfo, SourceKind: SourceServer, SourceName: "Server", Code: "server.started", Message: "Server started."},
		{Type: LogDevice, Severity: LogError, SourceKind: SourceCamera, SourceID: 3, SourceName: "Gate", Code: "camera.offline", Message: "Camera offline."},
		{Type: LogDevice, Severity: LogInfo, SourceKind: SourceCamera, SourceID: 4, SourceName: "Yard", Code: "camera.online", Message: "Camera online."},
		{Type: LogAccess, Severity: LogWarning, SourceKind: SourceAccessSystem, SourceID: 2, SourceName: "ACM", Code: "access_system.disconnected", Message: "Disconnected: timeout."},
		{Type: LogServer, Severity: LogWarning, SourceKind: SourceDisk, SourceID: 1, SourceName: "Disk D", Code: "storage.pruned", Message: "Disk full."},
	} {
		// One an hour from 9:00, the audit entries on the half hour.
		e.At = base.Add(time.Duration(i) * time.Hour)
		e.Data = map[string]any{"n": i}
		if _, err := s.AddSystemEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range [][3]string{
		{"sam", "camera.update", "camera 3 (Gate)"},
		{"jo", "password.change_failed", ""},
	} {
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`,
			base.Add(time.Duration(i)*time.Hour+30*time.Minute).Unix(), e[0], e[1], e[2], "10.0.0.5"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddSystemEvent(ctx, SystemEvent{Type: "nonsense", Severity: LogInfo, Code: "x"}); !errors.Is(err, ErrBadSystemEvent) {
		t.Errorf("an unknown type: %v", err)
	}

	codes := func(f LogFilter) string {
		t.Helper()
		entries, more, err := s.Logs(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		if more {
			t.Errorf("%+v: more", f)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Code)
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct {
		f    LogFilter
		want string
	}{
		"everything":     {LogFilter{}, "storage.pruned access_system.disconnected camera.online password.change_failed camera.offline camera.update server.started"},
		"devices":        {LogFilter{Types: []string{LogDevice}}, "camera.online camera.offline"},
		"users":          {LogFilter{Types: []string{LogUser}}, "password.change_failed camera.update"},
		"server, access": {LogFilter{Types: []string{LogServer, LogAccess}}, "storage.pruned access_system.disconnected server.started"},
		"errors":         {LogFilter{Severities: []string{LogError}}, "camera.offline"},
		"warnings":       {LogFilter{Severities: []string{LogWarning}}, "storage.pruned access_system.disconnected password.change_failed"},
		"information":    {LogFilter{Severities: []string{LogInfo}}, "camera.online camera.update server.started"},
		"a camera":       {LogFilter{Sources: []LogSource{{Kind: SourceCamera, ID: 3}}}, "camera.offline"},
		"every camera":   {LogFilter{Sources: []LogSource{{Kind: SourceCamera}}}, "camera.online camera.offline"},
		"a user":         {LogFilter{Sources: []LogSource{{Kind: SourceUser, Name: "SAM"}}}, "camera.update"},
		"camera or disk": {LogFilter{Sources: []LogSource{{Kind: SourceCamera, ID: 4}, {Kind: SourceDisk}}}, "storage.pruned camera.online"},
		"text":           {LogFilter{Query: "GATE"}, "camera.offline camera.update"},
		"an address":     {LogFilter{Query: "10.0.0.5"}, "password.change_failed camera.update"},
		"from, to":       {LogFilter{From: base.Add(time.Hour), To: base.Add(3 * time.Hour)}, "camera.online password.change_failed camera.offline"},
		"to mid-second":  {LogFilter{To: base.Add(time.Hour + time.Millisecond)}, "camera.offline camera.update server.started"},
		"operator":       {LogFilter{CamerasOnly: true}, "camera.online camera.offline"},
		"operator, one":  {LogFilter{CamerasOnly: true, Only: Restriction{4}}, "camera.online"},
		"operator, none": {LogFilter{CamerasOnly: true, Only: Restriction{}}, ""},
		"operator, user": {LogFilter{CamerasOnly: true, Types: []string{LogUser}}, ""},
	} {
		if got := codes(c.f); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}

	// An entry says where it came from, with its data.
	entries, _, err := s.Logs(ctx, LogFilter{Sources: []LogSource{{Kind: SourceCamera, ID: 3}, {Kind: SourceUser, Name: "jo"}}})
	if err != nil || len(entries) != 2 {
		t.Fatalf("%v %+v", err, entries)
	}
	if e := entries[1]; e.ID[0] != 's' || e.Type != LogDevice || e.Severity != LogError || e.SourceID != 3 || e.SourceName != "Gate" ||
		!e.At.Equal(base.Add(time.Hour)) || string(e.Data) != `{"n":1}` {
		t.Errorf("camera entry: %+v", e)
	}
	if e := entries[0]; e.ID[0] != 'a' || e.Type != LogUser || e.Severity != LogWarning || e.SourceKind != SourceUser || e.SourceName != "jo" ||
		string(e.Data) != `{"ip":"10.0.0.5"}` {
		t.Errorf("user entry: %+v", e)
	}
}

// Pages follow one another without repeats or gaps, also among entries
// of both tables in the same second.
func TestSiteLogPages(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	want := 0
	for i := range 7 {
		when := at.Add(time.Duration(i/3) * time.Second)
		if _, err := s.AddSystemEvent(ctx, SystemEvent{At: when, Type: LogServer, Severity: LogInfo, Code: "server.started"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action) VALUES (?, 'sam', 'login')`, when.Unix()); err != nil {
			t.Fatal(err)
		}
		want += 2
	}
	seen := map[string]bool{}
	var f LogFilter
	f.Limit = 3
	var last time.Time
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("too many pages")
		}
		entries, more, err := s.Logs(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if seen[e.ID] {
				t.Fatalf("%s twice", e.ID)
			}
			if !last.IsZero() && e.At.After(last) {
				t.Fatalf("%s is out of order", e.ID)
			}
			seen[e.ID], last = true, e.At
		}
		if !more {
			break
		}
		c := entries[len(entries)-1].Cursor()
		back, err := ParseLogCursor(c.String())
		if err != nil || back != c {
			t.Fatalf("cursor %q: %+v %v", c.String(), back, err)
		}
		f.Before = back
	}
	if len(seen) != want {
		t.Errorf("paged through %d of %d", len(seen), want)
	}

	// The download has them all, and stops at its limit.
	n := 0
	err = s.EachLog(ctx, LogFilter{}, func(LogEntry) error { n++; return nil })
	truncated, terr := s.LogsTruncated(ctx, LogFilter{})
	if err != nil || terr != nil || truncated || n != want {
		t.Errorf("each: %d %v %v", n, truncated, err)
	}

	for _, bad := range []string{"", "12", "12-x3", "12-s", "-s1", "12-s0", "x-s1"} {
		if _, err := ParseLogCursor(bad); !errors.Is(err, ErrBadLogCursor) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// System events go with the event history; the audit log keeps its own
// time.
func TestPruneSystemEvents(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, age := range []time.Duration{40 * 24 * time.Hour, 20 * 24 * time.Hour, time.Hour} {
		if _, err := s.AddSystemEvent(ctx, SystemEvent{At: now.Add(-age), Type: LogDevice, Severity: LogInfo, SourceKind: SourceCamera, SourceID: 1, Code: "camera.online"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action) VALUES (?, 'sam', 'login')`, now.Add(-40*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	n, err := s.PruneSystemEvents(ctx, now.AddDate(0, 0, -30))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	entries, _, err := s.Logs(ctx, LogFilter{})
	if err != nil || len(entries) != 3 || entries[2].Code != "login" {
		t.Errorf("%v %+v", err, entries)
	}

	// A database from before the site logs gets the table.
	if _, err := s.db.Exec(`DROP TABLE system_events`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.AddSystemEvent(ctx, SystemEvent{Type: LogServer, Severity: LogInfo, Code: "server.started"}); err != nil {
		t.Errorf("after an upgrade: %v", err)
	}
}

// A search finds names with capital letters past ASCII in any case, as
// camera names are free text.
func TestSiteLogSearchNonASCII(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.AddSystemEvent(ctx, SystemEvent{Type: LogDevice, Severity: LogError, SourceKind: SourceCamera, SourceID: 1,
		SourceName: "Östra port", Code: "camera.offline", Message: "Camera offline."}); err != nil {
		t.Fatal(err)
	}
	if err := s.Audit(ctx, "sam", "camera.update", "camera 1 (ÅNGBÅT)", ""); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{"Östra": 1, "östra": 1, "ÖSTRA PORT": 1, "ångbåt": 1, "Ångbåt": 1, "port": 1, "Väst": 0} {
		entries, _, err := s.Logs(ctx, LogFilter{Query: q})
		if err != nil || len(entries) != want {
			t.Errorf("%q: %v %d entries, want %d", q, err, len(entries), want)
		}
	}
}

// Picking users reads the audit log on its actor index, not all of it.
func TestSiteLogUsersUseIndex(t *testing.T) {
	s := openTest(t)
	f := LogFilter{Types: []string{LogUser}, Sources: []LogSource{{Kind: SourceUser, Name: "Rare"}}}
	where, args, ok := f.auditWhere()
	if !ok {
		t.Fatal("no audit part")
	}
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT id FROM audit WHERE `+where+` ORDER BY at DESC, id DESC LIMIT 200`, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if got := strings.Join(plan, "; "); !strings.Contains(got, "audit_actor") {
		t.Errorf("plan: %s", got)
	}
	// And it still matches in any case.
	ctx := context.Background()
	for _, who := range []string{"rare", "other"} {
		if err := s.Audit(ctx, who, "camera.update", "camera 1", ""); err != nil {
			t.Fatal(err)
		}
	}
	entries, _, err := s.Logs(ctx, f)
	if err != nil || len(entries) != 1 || entries[0].SourceName != "rare" {
		t.Errorf("%v %+v", err, entries)
	}
}

// The site logs keep at most a set number of system events, oldest
// going first.
func TestTrimSystemEvents(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if n, err := s.TrimSystemEvents(ctx, 3); err != nil || n != 0 {
		t.Fatalf("empty: %d %v", n, err)
	}
	base := time.Now()
	for i := range 10 {
		if _, err := s.AddSystemEvent(ctx, SystemEvent{At: base.Add(time.Duration(i) * time.Second), Type: LogServer, Severity: LogInfo,
			SourceKind: SourceServer, Code: "server.started", Message: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.TrimSystemEvents(ctx, 3); err != nil || n != 7 {
		t.Fatalf("%d %v", n, err)
	}
	entries, _, err := s.Logs(ctx, LogFilter{Types: []string{LogServer}})
	if err != nil || len(entries) != 3 || entries[0].Message != "9" || entries[2].Message != "7" {
		t.Errorf("%v %+v", err, entries)
	}
	if n, err := s.TrimSystemEvents(ctx, 3); err != nil || n != 0 {
		t.Errorf("again: %d %v", n, err)
	}
}
