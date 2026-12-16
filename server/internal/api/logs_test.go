package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type logsPage struct {
	Entries      []store.LogEntry `json:"entries"`
	NextBeforeID *string          `json:"next_before_id"`
}

func getLogs(t *testing.T, ts *httptest.Server, tok string, q url.Values) (int, logsPage, []byte) {
	t.Helper()
	res, body := doAs(t, ts, tok, "GET", "/api/v1/logs?"+q.Encode(), nil)
	var page logsPage
	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
	}
	return res.StatusCode, page, body
}

func logCodes(entries []store.LogEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Code)
	}
	return strings.Join(out, " ")
}

// newLogsTest is an alarm test whose site logs are written: the events
// published, then the log stopped, so all of them are in.
func newLogsTest(t *testing.T) (*alarmTest, int64) {
	t.Helper()
	at := newAlarmTest(t)
	ctx := context.Background()
	s := at.api
	sys, err := s.Store.AddAccessSystem(ctx, "Main ACM", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Cameras keep video for a set time, so recordings deleted when the
	// disk is full go early: a warning.
	s.RetentionDays = 30
	log := s.StartSystemLog()
	pub := func(typ string, cam int64, data map[string]any) {
		s.Bus.Publish(events.New(typ, cam, data))
	}
	pub(store.RuleServerStarted, 0, map[string]any{"version": "0.22.0"})
	pub(events.CameraOffline, at.camA, map[string]any{"path": "cam1_hi", "role": "hi"})
	pub(events.CameraOffline, at.camA, map[string]any{"path": "cam1_lo", "role": "lo"}) // the second stream: left out
	pub(events.RecordingStop, at.camB, map[string]any{"path": "cam2_hi", "role": "hi"})
	pub(events.CameraOnline, at.camA, map[string]any{"path": "cam1_hi", "role": "hi"})
	pub(StoragePruned, 0, map[string]any{"files": 12, "bytes": uint64(3 << 30), "disk_id": int64(1), "disk": "Disk D"})
	pub(HealthProblemRaised, at.camB, map[string]any{"key": "camera.offline:2", "area": store.HealthCameras, "severity": SeverityCritical,
		"title": "Camera offline", "detail": "It has not answered for 5 minutes."})
	pub(HealthProblemResolved, 0, map[string]any{"key": "backup.old", "area": store.HealthBackup, "severity": SeverityWarning, "title": "No recent backup"})
	pub(store.RuleMailFailed, 0, map[string]any{"rule": "Night alarm", "error": "connection refused"})
	pub("alarm.started", at.camA, map[string]any{"alarm_id": 1}) // not for the logs
	s.AccessSink().Connected(sys, "ACM 6.0")
	s.AccessSink().Disconnected(sys, errors.New("timeout"))
	pub(store.RuleServerStopping, 0, nil)
	log.Stop(5 * time.Second)
	if err := s.Store.Audit(ctx, "sam", "camera.update", "camera 1 (cam Site A)", "10.0.0.7"); err != nil {
		t.Fatal(err)
	}
	return at, sys.ID
}

func TestSiteLogsAreWritten(t *testing.T) {
	at, sysID := newLogsTest(t)
	code, page, body := getLogs(t, at.ts, token, url.Values{"types": {"server,device,access"}})
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	want := "server.stopping access_system.disconnected access_system.connected mail.failed health.resolved health.problem " +
		"storage.pruned camera.online recording.stopped camera.offline server.started"
	if got := logCodes(page.Entries); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// What users did is there too, from the audit log.
	_, users, _ := getLogs(t, at.ts, token, url.Values{"types": {"user"}, "q": {"cam site a"}})
	byCode := map[string]store.LogEntry{}
	for _, e := range append(page.Entries, users.Entries...) {
		byCode[e.Code] = e
	}
	for c, w := range map[string]store.LogEntry{
		"camera.offline":             {Type: store.LogDevice, Severity: store.LogError, SourceKind: store.SourceCamera, SourceID: at.camA, SourceName: "cam Site A", Message: "Camera offline."},
		"camera.online":              {Type: store.LogDevice, Severity: store.LogInfo, SourceKind: store.SourceCamera, SourceID: at.camA, SourceName: "cam Site A", Message: "Camera online."},
		"recording.stopped":          {Type: store.LogDevice, Severity: store.LogWarning, SourceKind: store.SourceCamera, SourceID: at.camB, SourceName: "cam Site B", Message: "Recording stopped while it should be recording."},
		"storage.pruned":             {Type: store.LogServer, Severity: store.LogWarning, SourceKind: store.SourceDisk, SourceID: 1, SourceName: "Disk D", Message: "The disk was full. 12 old recordings deleted early (3.0 GB)."},
		"health.problem":             {Type: store.LogDevice, Severity: store.LogError, SourceKind: store.SourceCamera, SourceID: at.camB, SourceName: "cam Site B", Message: "Camera offline. It has not answered for 5 minutes."},
		"health.resolved":            {Type: store.LogServer, Severity: store.LogInfo, SourceKind: store.SourceServer, Message: "Resolved: No recent backup"},
		"mail.failed":                {Type: store.LogServer, Severity: store.LogError, SourceKind: store.SourceServer, Message: `The email from rule "Night alarm" could not be sent. connection refused`},
		"access_system.connected":    {Type: store.LogAccess, Severity: store.LogInfo, SourceKind: store.SourceAccessSystem, SourceID: sysID, SourceName: "Main ACM", Message: "Connected to ACM 6.0."},
		"access_system.disconnected": {Type: store.LogAccess, Severity: store.LogWarning, SourceKind: store.SourceAccessSystem, SourceID: sysID, SourceName: "Main ACM", Message: "Disconnected: timeout"},
		"server.started":             {Type: store.LogServer, Severity: store.LogInfo, SourceKind: store.SourceServer, Message: "Server started, version 0.22.0."},
		"server.stopping":            {Type: store.LogServer, Severity: store.LogInfo, SourceKind: store.SourceServer, Message: "Server stopping."},
		"camera.update":              {Type: store.LogUser, Severity: store.LogInfo, SourceKind: store.SourceUser, SourceName: "sam", Message: "camera 1 (cam Site A)"},
	} {
		g := byCode[c]
		if g.Type != w.Type || g.Severity != w.Severity || g.SourceKind != w.SourceKind || g.SourceID != w.SourceID || g.Message != w.Message ||
			(w.SourceName != "" && g.SourceName != w.SourceName) {
			t.Errorf("%s: got %+v, want %+v", c, g, w)
		}
	}
	if byCode["server.started"].SourceName == "" {
		t.Error("the server has no name")
	}
}

func TestSiteLogFiltersAndLimits(t *testing.T) {
	at, sysID := newLogsTest(t)
	ts := at.ts

	for name, c := range map[string]struct {
		q    url.Values
		want string
	}{
		"devices":        {url.Values{"types": {"device"}}, "health.problem camera.online recording.stopped camera.offline"},
		"users":          {url.Values{"types": {"user"}, "q": {"camera 1"}}, "camera.update"},
		"access":         {url.Values{"types": {"ACCESS"}}, "access_system.disconnected access_system.connected"},
		"errors":         {url.Values{"severities": {"error"}}, "mail.failed health.problem camera.offline"},
		"warn, err":      {url.Values{"severities": {"warning,error"}, "types": {"device"}}, "health.problem recording.stopped camera.offline"},
		"a camera":       {url.Values{"sources": {"camera:" + itoa(at.camA)}}, "camera.online camera.offline"},
		"system, user":   {url.Values{"sources": {"access_system:" + itoa(sysID) + ",user:SAM"}}, "access_system.connected access_system.disconnected camera.update login"},
		"disks":          {url.Values{"sources": {"disk"}}, "storage.pruned"},
		"text":           {url.Values{"q": {"night"}}, "mail.failed"},
		"from the hour":  {url.Values{"from": {time.Now().Add(time.Hour).Format(time.RFC3339)}}, ""},
		"to an hour ago": {url.Values{"to": {time.Now().Add(-time.Hour).Format(time.RFC3339)}}, ""},
	} {
		code, page, body := getLogs(t, ts, token, c.q)
		got := logCodes(page.Entries)
		if name == "system, user" {
			// Entries from both tables: their order turns on whether
			// the audit entry fell in the same second.
			codes := strings.Fields(got)
			slices.Sort(codes)
			got = strings.Join(codes, " ")
		}
		if code != http.StatusOK || got != c.want {
			t.Errorf("%s: %d %q, want %q (%s)", name, code, got, c.want, body)
		}
	}

	for _, q := range []url.Values{
		{"types": {"camera"}}, {"severities": {"critical"}}, {"sources": {"camera:x"}}, {"sources": {"room:1"}}, {"sources": {"user:"}},
		{"from": {"yesterday"}}, {"from": {"2026-12-02T00:00:00Z"}, "to": {"2026-12-01T00:00:00Z"}}, {"before_id": {"42"}},
		{"limit": {"0"}}, {"q": {strings.Repeat("x", 201)}},
	} {
		if code, _, body := getLogs(t, ts, token, q); code != http.StatusBadRequest {
			t.Errorf("%v: %d %s", q, code, body)
		}
	}

	// Pages.
	_, all, _ := getLogs(t, ts, token, url.Values{"limit": {"1000"}})
	var seen []string
	q := url.Values{"limit": {"5"}}
	for range 10 {
		code, page, body := getLogs(t, ts, token, q)
		if code != http.StatusOK {
			t.Fatalf("%d %s", code, body)
		}
		for _, e := range page.Entries {
			seen = append(seen, e.ID)
		}
		if page.NextBeforeID == nil {
			break
		}
		q.Set("before_id", *page.NextBeforeID)
	}
	if len(seen) != len(all.Entries) || len(seen) < 20 {
		t.Errorf("paged through %d entries: %v", len(seen), seen)
	}

	// Viewers can't read the logs; operators see only device events of
	// the cameras they may see, and never what users did.
	for _, path := range []string{"/api/v1/logs", "/api/v1/logs.csv"} {
		if res, _ := doAs(t, ts, at.guard, "GET", path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s as a viewer: %d", path, res.StatusCode)
		}
	}
	for name, c := range map[string]struct {
		tok  string
		q    url.Values
		want string
	}{
		"operator":            {at.op, nil, "health.problem camera.online recording.stopped camera.offline"},
		"operator, users":     {at.op, url.Values{"types": {"user,server"}}, ""},
		"operator, a user":    {at.op, url.Values{"sources": {"user:sam"}}, ""},
		"limited operator":    {at.limited, nil, "health.problem recording.stopped"},
		"limited, a camera":   {at.limited, url.Values{"sources": {"camera:" + itoa(at.camA)}}, ""},
		"limited, by its own": {at.limited, url.Values{"sources": {"camera:" + itoa(at.camB)}, "severities": {"error"}}, "health.problem"},
	} {
		code, page, body := getLogs(t, ts, c.tok, c.q)
		if code != http.StatusOK || logCodes(page.Entries) != c.want {
			t.Errorf("%s: %d %q, want %q (%s)", name, code, logCodes(page.Entries), c.want, body)
		}
	}

	// The download has the same entries, as text a spreadsheet won't run,
	// and is audited.
	res, body := doAs(t, ts, token, "GET", "/api/v1/logs.csv?types=device,server&severities=error", nil)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "logs-") || res.Header.Get("X-Truncated") != "" {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || strings.Join(rows[0], ",") != "id,at,type,severity,source_kind,source_id,source_name,code,message" ||
		rows[1][7] != "mail.failed" || rows[2][7] != "health.problem" || rows[2][5] != itoa(at.camB) || rows[3][7] != "camera.offline" {
		t.Errorf("%q", rows)
	}
	entries, _, err := at.api.Store.AuditEntries(context.Background(), store.AuditFilter{Action: "logs.export"})
	if err != nil || len(entries) != 1 || entries[0].Target != "3 entries: types device,server, severities error" {
		t.Errorf("audit: %v %+v", err, entries)
	}
	res, body = doAs(t, ts, at.limited, "GET", "/api/v1/logs.csv", nil)
	if rows, _ := csv.NewReader(bytes.NewReader(body)).ReadAll(); res.StatusCode != http.StatusOK || len(rows) != 3 {
		t.Errorf("limited operator's download: %d %q", res.StatusCode, rows)
	}
}

// sysLog reads the site logs' system events straight from the store.
func sysLog(t *testing.T, s *Server, f store.LogFilter) []store.LogEntry {
	t.Helper()
	f.Types, f.Limit = []string{store.LogServer, store.LogDevice, store.LogAccess}, store.MaxLogPage
	entries, _, err := s.Store.Logs(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// A camera that keeps dropping, or a disk that is always full, writes a
// bounded number of entries: repeats are merged.
func TestSiteLogMergesRepeats(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	s.RetentionDays = 30
	log := s.StartSystemLog()
	cam := at.camA
	const cycles = 200
	for range cycles {
		for _, typ := range []string{events.CameraOffline, events.RecordingStop, events.CameraOnline, events.RecordingStart} {
			s.Bus.Publish(events.New(typ, cam, map[string]any{"path": "cam1_hi", "role": "hi"}))
		}
	}
	for range 30 {
		s.Bus.Publish(events.New(StoragePruned, 0, map[string]any{"files": 2, "bytes": int64(1 << 30), "disk_id": int64(1), "disk": "Disk D"}))
	}
	log.Stop(10 * time.Second)

	// Each of the four events: the first five, and one for the rest.
	entries := sysLog(t, s, store.LogFilter{Sources: []store.LogSource{{Kind: store.SourceCamera, ID: cam}}})
	if len(entries) != 4*(logRepeatRows+1) {
		t.Fatalf("%d entries for %d drops: %s", len(entries), cycles, logCodes(entries))
	}
	// The newest is the camera coming back to recording: the last entry
	// still says how the camera is now.
	last := entries[0]
	var data map[string]any
	if err := json.Unmarshal(last.Data, &data); err != nil {
		t.Fatal(err)
	}
	if last.Code != events.RecordingStart || data["repeated"] != float64(cycles-logRepeatRows) || data["first_at"] == nil ||
		last.Message != fmt.Sprintf("Recording started. This happened %d more times within an hour; this is the last.", cycles-logRepeatRows) {
		t.Errorf("%+v %v", last, data)
	}

	// The disk: when it starts deleting, then once with the rest added up.
	disk := sysLog(t, s, store.LogFilter{Sources: []store.LogSource{{Kind: store.SourceDisk}}})
	if len(disk) != 2 || disk[1].Message != "The disk was full. 2 old recordings deleted early (1.0 GB)." ||
		disk[0].Message != "The disk was full 29 more times within an hour. 58 old recordings deleted early (29.0 GB)." {
		t.Errorf("%+v", disk)
	}
}

// Events the clock gives the same time (it is coarse on Windows) still
// end their held repeats in the order they came.
func TestSiteLogMergesRepeatsAtTheSameTime(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	s.RetentionDays = 30
	log := s.StartSystemLog()
	cam := at.camA
	same := time.Now().Truncate(time.Second)
	const cycles = 50
	for range cycles {
		for _, typ := range []string{events.CameraOffline, events.RecordingStop, events.CameraOnline, events.RecordingStart} {
			ev := events.New(typ, cam, map[string]any{"path": "cam1_hi", "role": "hi"})
			ev.At = same
			s.Bus.Publish(ev)
		}
	}
	log.Stop(10 * time.Second)
	entries := sysLog(t, s, store.LogFilter{Sources: []store.LogSource{{Kind: store.SourceCamera, ID: cam}}})
	if len(entries) != 4*(logRepeatRows+1) {
		t.Fatalf("%d entries: %s", len(entries), logCodes(entries))
	}
	want := []string{events.RecordingStart, events.CameraOnline, events.RecordingStop, events.CameraOffline}
	for i, code := range want {
		if entries[i].Code != code {
			t.Fatalf("entry %d is %s, want %s: %s", i, entries[i].Code, code, logCodes(entries))
		}
	}
}

// When a window ends, what it held is written without waiting for the
// next event, and the source logs afresh.
func TestSiteLogRepeatWindowEnds(t *testing.T) {
	window, check := logRepeatWindow, logRepeatCheck
	logRepeatWindow, logRepeatCheck = 300*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { logRepeatWindow, logRepeatCheck = window, check })
	at := newAlarmTest(t)
	s := at.api
	log := s.StartSystemLog()
	defer log.Stop(5 * time.Second)
	offline := func() {
		s.Bus.Publish(events.New(events.CameraOffline, at.camA, map[string]any{"role": "hi"}))
	}
	for range logRepeatRows + 3 {
		offline()
	}
	f := store.LogFilter{Sources: []store.LogSource{{Kind: store.SourceCamera, ID: at.camA}}}
	deadline := time.Now().Add(5 * time.Second)
	for len(sysLog(t, s, f)) < logRepeatRows+1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	entries := sysLog(t, s, f)
	if len(entries) != logRepeatRows+1 || !strings.Contains(entries[0].Message, "3 more times") {
		t.Fatalf("%d %+v", len(entries), entries)
	}
	offline()
	for len(sysLog(t, s, f)) < logRepeatRows+2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if entries := sysLog(t, s, f); len(entries) != logRepeatRows+2 || entries[0].Message != "Camera offline." {
		t.Errorf("after the window: %d %+v", len(entries), entries)
	}
}

// When every camera keeps video until the disk is full, the oldest going
// is how it works: information, not a warning.
func TestSiteLogPrunedUntilFull(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	s.RetentionDays = 0
	log := s.StartSystemLog()
	s.Bus.Publish(events.New(StoragePruned, 0, map[string]any{"files": 3, "bytes": int64(2 << 30)}))
	log.Stop(5 * time.Second)
	entries := sysLog(t, s, store.LogFilter{})
	if len(entries) != 1 || entries[0].Severity != store.LogInfo || entries[0].Message != "The disk was full. 3 old recordings deleted to make space (2.0 GB)." {
		t.Errorf("%+v", entries)
	}
}

// A camera lost after a network change is a warning of the camera, seen
// by operators, not a user's action.
func TestSiteLogCameraLostAfterNetworkChange(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	ctx := context.Background()
	log := s.StartSystemLog()
	s.Bus.Publish(events.New(events.CameraChanged, at.camB, map[string]any{"what": "network_lost", "message": "The camera did not answer at 10.0.0.9."}))
	s.Bus.Publish(events.New(events.CameraChanged, at.camB, map[string]any{"what": "network_unconfirmed"}))
	s.Bus.Publish(events.New(events.CameraChanged, at.camB, map[string]any{"what": "name"})) // not for the logs
	log.Stop(5 * time.Second)
	// The server's audit entry for it is in the audit log, not listed
	// twice in the site logs.
	if err := s.Store.Audit(ctx, store.ServerActor, "camera.network_lost", "camera 2 (cam Site B) did not answer at 10.0.0.9", ""); err != nil {
		t.Fatal(err)
	}
	code, page, body := getLogs(t, at.ts, at.limited, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if got := logCodes(page.Entries); got != "camera.network_unconfirmed camera.network_lost" {
		t.Fatalf("operator sees %q", got)
	}
	lost := page.Entries[1]
	if lost.Type != store.LogDevice || lost.Severity != store.LogWarning || lost.SourceKind != store.SourceCamera || lost.SourceID != at.camB ||
		lost.Message != "The camera did not answer at 10.0.0.9." || page.Entries[0].Message == "" {
		t.Errorf("%+v", page.Entries)
	}
	if _, page, _ = getLogs(t, at.ts, token, url.Values{"q": {"network_lost"}}); logCodes(page.Entries) != "camera.network_lost" {
		t.Errorf("admin: %q", logCodes(page.Entries))
	}
	if entries, _, err := s.Store.AuditEntries(ctx, store.AuditFilter{Action: "camera.network_lost"}); err != nil || len(entries) != 1 {
		t.Errorf("audit log: %v %+v", err, entries)
	}
}
