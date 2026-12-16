package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// healthTest is the alarm test's server (camera A in Site A, camera B in
// Site B, kim limited to Site B) with a media server whose fake API
// says camera A is online but not recording and camera B is offline.
type healthTest struct {
	*alarmTest
	// down makes the fake MediaMTX API fail; online puts camera B online.
	down, online *atomic.Bool
}

func newHealthTest(t *testing.T) *healthTest {
	t.Helper()
	at := newAlarmTest(t)
	ht := &healthTest{alarmTest: at, down: &atomic.Bool{}, online: &atomic.Bool{}}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ht.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/v3/paths/list" {
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		fmt.Fprintf(w, `{"items":[{"name":"cam%d_hi","available":true,"recording":false},{"name":"cam%d_hi","available":%t,"recording":%t}]}`,
			at.camA, at.camB, ht.online.Load(), ht.online.Load())
	}))
	t.Cleanup(fake.Close)
	mgr, err := media.NewManager(media.Settings{DataDir: t.TempDir(), RetentionDays: 30}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	at.api.Media = mgr
	at.api.MinFree = 1 // whatever the test machine's disk holds
	at.api.Monitor = &media.Monitor{APIURL: fake.URL}
	ht.poll(t)
	return ht
}

func (ht *healthTest) poll(t *testing.T) {
	t.Helper()
	ht.api.Monitor.Poll(context.Background())
}

func (ht *healthTest) overview(t *testing.T, tok string) HealthOverview {
	t.Helper()
	res, body := doAs(t, ht.ts, tok, "GET", "/api/v1/health/overview", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("overview: %d %s", res.StatusCode, body)
	}
	var ov HealthOverview
	if err := json.Unmarshal(body, &ov); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return ov
}

func keys(list []HealthProblem) string {
	var out []string
	for _, p := range list {
		out = append(out, p.Severity+" "+p.Key)
	}
	return strings.Join(out, ", ")
}

func TestHealthOverview(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	api, st := ht.api, ht.api.Store

	// Only operators and admins.
	if res, _ := doAs(t, ht.ts, ht.guard, "GET", "/api/v1/health/overview", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer: %d", res.StatusCode)
	}

	ov := ht.overview(t, ht.op)
	a, b := ht.camA, ht.camB
	want := fmt.Sprintf("critical camera.offline:%d, critical recording.stopped:%d, warning backup.none", b, a)
	if ov.Status != "critical" || keys(ov.Problems) != want {
		t.Fatalf("problems: %s %q, want %q", ov.Status, keys(ov.Problems), want)
	}
	if c := ov.Cameras; c != (HealthCameras{Total: 2, Online: 1, Offline: 1, NotRecording: 2}) {
		t.Errorf("cameras %+v", c)
	}
	if p := ov.Problems[0]; p.CameraID != b || p.Area != store.HealthCameras || p.Title != "cam Site B is offline" || p.Detail == "" {
		t.Errorf("offline problem %+v", p)
	}
	if !ov.MediaServer.Installed || !ov.MediaServer.Running || ov.MediaServer.CheckedAt == nil || !ov.Storage.Available ||
		ov.Storage.Total == 0 || ov.Storage.RetentionTargetDays != 30 || !ov.Storage.RetentionMet || ov.Storage.DaysHeldEstimate != nil ||
		ov.LastBackupAt != nil || ov.Certificate.ExpiresAt != nil || ov.Server.Version == "" || time.Since(ov.CheckedAt) > time.Minute {
		t.Errorf("overview %+v", ov)
	}
	if len(ov.Integrations) != 0 || len(ov.AccessSystems) != 0 {
		t.Errorf("empty lists: %+v %+v", ov.Integrations, ov.AccessSystems)
	}
	_, body := doAs(t, ht.ts, ht.op, "GET", "/api/v1/health/overview", nil)
	for _, field := range []string{`"integrations":[]`, `"access_systems":[]`, `"last_backup_at":null`, `"certificate":{"expires_at":null}`, `"days_held_estimate":null`} {
		if !strings.Contains(string(body), field) {
			t.Errorf("answer lacks %s: %s", field, body)
		}
	}

	// Everything else that can go wrong.
	api.Started = time.Now().Add(-time.Hour)
	api.CertExpires = time.Now().Add(10 * 24 * time.Hour)
	api.Clocks = &fakeClocks{st: st}
	if err := st.SaveCameraClock(ctx, store.CameraClock{CameraID: a, Sync: true, OffsetMs: ptr(int64(-90_000)), CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCameraClock(ctx, store.CameraClock{CameraID: b, Sync: true, OffsetMs: ptr(int64(1500)), CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	panel, err := st.AddIntegration(ctx, store.Integration{Type: store.IntegrationSerial, Name: "Fire panel", Enabled: true,
		Config: store.IntegrationConfig{Address: "10.0.0.40:4001", Kind: "smoke", Patterns: []store.LinePattern{{Match: "FIRE", Action: "active"}}}})
	if err != nil {
		t.Fatal(err)
	}
	plates, err := st.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "Plates", Enabled: true, Config: store.IntegrationConfig{SilentMinutes: 15}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddIntegration(ctx, store.Integration{Type: store.IntegrationMQTT, Name: "Lights", Enabled: false,
		Config: store.IntegrationConfig{Address: "10.0.0.41:1883", Topics: []string{"site/#"}}}); err != nil {
		t.Fatal(err)
	}
	// The plate reader's point watches camera B; the panel's none.
	if _, _, err := st.SetPointState(ctx, plates.ID, "lane1", "other", store.PointNormal, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	pts, _ := st.Points(ctx, plates.ID)
	if _, err := st.UpdatePoint(ctx, pts[0].ID, "Lane 1", "other", []int64{b}); err != nil {
		t.Fatal(err)
	}
	pw := "pw"
	gate, err := st.AddConnectedAccessSystem(ctx, "Gate 2N", store.AccessConnection{Kind: store.Access2N, Address: "10.0.0.50", Username: "vms", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	door, _ := st.EnsureDoor(ctx, gate.ID, "switch1", "Gate")
	if _, err := st.UpdateDoor(ctx, door.ID, store.DoorUpdate{SetCameras: true, Cameras: []int64{a}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddDoorEvent(ctx, &store.DoorEvent{DoorID: door.ID, Kind: store.DoorGranted, At: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAccessSystem(ctx, "Reception", 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLastBackup(ctx, time.Now().Add(-40*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	ov = ht.overview(t, ht.op)
	want = fmt.Sprintf("critical camera.offline:%d, critical recording.stopped:%d, warning integration.disconnected:%d, warning integration.silent:%d, "+
		"warning access.disconnected:%d, warning time.camera:%d, warning certificate.expiring, warning backup.old",
		b, a, panel.ID, plates.ID, gate.ID, a)
	if keys(ov.Problems) != want {
		t.Fatalf("problems:\n%q\nwant\n%q", keys(ov.Problems), want)
	}
	byKey := map[string]HealthProblem{}
	for _, p := range ov.Problems {
		byKey[p.Key] = p
	}
	if p := byKey[fmt.Sprintf("integration.silent:%d", plates.ID)]; p.IntegrationID != plates.ID || p.Title != "Plates has gone quiet" ||
		!strings.Contains(p.Detail, "for 60 minutes") || !strings.Contains(p.Detail, "every 15 minutes") || p.Since == nil || !p.Since.Equal(api.Started.UTC()) {
		t.Errorf("silent %+v", p)
	}
	if p := byKey[fmt.Sprintf("time.camera:%d", a)]; p.CameraID != a || !strings.Contains(p.Detail, "1 minute behind") || strings.Contains(p.Detail, "leave this clock alone") {
		t.Errorf("clock %+v", p)
	}
	// Measuring only, a wrong clock is still a problem, for someone to fix.
	set, _ := st.TimeSync(ctx)
	set.Mode = store.TimeSyncOff
	if _, err := st.SetTimeSync(ctx, set); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ht.overview(t, ht.op).Problems {
		if p.Key == fmt.Sprintf("time.camera:%d", a) {
			found = strings.Contains(p.Detail, "leave this clock alone")
		}
	}
	if !found {
		t.Error("measuring only, the wrong clock is not a problem")
	}
	if p := byKey["certificate.expiring"]; !strings.Contains(p.Detail, "in 9 days") && !strings.Contains(p.Detail, "in 10 days") {
		t.Errorf("certificate %+v", p)
	}
	if p := byKey["backup.old"]; p.Title != "No settings backup for 40 days" {
		t.Errorf("backup %+v", p)
	}
	states := map[string]string{}
	for _, in := range ov.Integrations {
		states[in.Name] = in.Kind + " " + in.State
	}
	for _, a := range ov.AccessSystems {
		states[a.Name] = a.Kind + " " + a.State
		if a.Name == "Gate 2N" && (a.LastEventAt == nil || a.LastContactAt != nil) {
			t.Errorf("gate times %+v", a)
		}
	}
	if fmt.Sprint(states) != "map[Fire panel:serial disconnected Gate 2N:2n disconnected Lights:mqtt off Plates:http silent Reception:push connected]" {
		t.Errorf("states %v", states)
	}

	// A call from the plate reader ends its silence, and a backup from
	// the Admin Tool counts.
	if err := st.TouchIntegration(ctx, plates.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	api.DataDir = t.TempDir()
	os.MkdirAll(filepath.Join(api.DataDir, "backups"), 0o700)
	if err := os.WriteFile(filepath.Join(api.DataDir, "backups", "amax-vms-settings.amaxbackup"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ov = ht.overview(t, ht.op)
	if strings.Contains(keys(ov.Problems), "silent") || strings.Contains(keys(ov.Problems), "backup") || ov.LastBackupAt == nil {
		t.Errorf("after a message and a backup: %q %v", keys(ov.Problems), ov.LastBackupAt)
	}

	// A server clock no time service keeps in step: every time drifts.
	api.ClockSynced = func() (bool, bool) { return false, true }
	if ov = ht.overview(t, ht.op); !strings.Contains(keys(ov.Problems), "warning time.server") {
		t.Errorf("unsynchronised clock: %q", keys(ov.Problems))
	}
	api.ClockSynced = func() (bool, bool) { return false, false } // can't tell
	if ov = ht.overview(t, ht.op); strings.Contains(keys(ov.Problems), "time.server") {
		t.Errorf("clock state unknown: %q", keys(ov.Problems))
	}
	api.ClockSynced = nil

	// A disk the storage guard can't keep free enough.
	api.MinFree = 1 << 62
	ov = ht.overview(t, ht.op)
	if !strings.Contains(keys(ov.Problems), "critical storage.full") || ov.Storage.MinFree != 1<<62 {
		t.Errorf("full disk: %q", keys(ov.Problems))
	}
	api.MinFree = 1

	// Kim sees only camera B: its problems and counts, the plate reader
	// linked to it, and the server's own problems; not camera A's, nor
	// the panel (no cameras) or the gate (camera A).
	ov = ht.overview(t, ht.limited)
	want = fmt.Sprintf("critical camera.offline:%d, warning certificate.expiring", b)
	if keys(ov.Problems) != want || ov.Status != "critical" {
		t.Errorf("limited problems %q, want %q", keys(ov.Problems), want)
	}
	if ov.Cameras != (HealthCameras{Total: 1, Offline: 1, NotRecording: 1}) {
		t.Errorf("limited cameras %+v", ov.Cameras)
	}
	if len(ov.Integrations) != 1 || ov.Integrations[0].Name != "Plates" || len(ov.AccessSystems) != 0 {
		t.Errorf("limited lists %+v %+v", ov.Integrations, ov.AccessSystems)
	}
}

// A system that sends its events can be expected to send something
// every so often; the health page says when it has gone quiet, and an
// event or a heartbeat with its token ends that.
func TestPushAccessSystemGoesQuiet(t *testing.T) {
	ht := newHealthTest(t)
	api := ht.api
	api.Started = time.Now().Add(-2 * time.Hour)
	for _, body := range []map[string]any{
		{"name": "Reception", "silent_minutes": store.MaxSilentMinutes + 1},
		{"name": "Reception", "silent_minutes": -1},
		{"name": "Gate", "kind": "2n", "address": "10.0.0.50", "username": "vms", "password": "pw", "silent_minutes": 5},
	} {
		if res, b := doAs(t, ht.ts, token, "POST", "/api/v1/access/systems", body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("add %v: %d %s", body, res.StatusCode, b)
		}
	}
	res, b := doAs(t, ht.ts, token, "POST", "/api/v1/access/systems", map[string]any{"name": "Reception", "silent_minutes": 30})
	var sys store.AccessSystem
	if res.StatusCode != http.StatusCreated || json.Unmarshal(b, &sys) != nil || sys.SilentMinutes != 30 || sys.Token == "" {
		t.Fatalf("add: %d %s", res.StatusCode, b)
	}
	quiet := fmt.Sprintf("access.silent:%d", sys.ID)
	find := func() (HealthProblem, HealthAccessSystem) {
		t.Helper()
		ov := ht.overview(t, ht.op)
		var p HealthProblem
		for _, q := range ov.Problems {
			if q.Key == quiet {
				p = q
			}
		}
		for _, a := range ov.AccessSystems {
			if a.ID == sys.ID {
				return p, a
			}
		}
		t.Fatalf("no system %d in %+v", sys.ID, ov.AccessSystems)
		return p, HealthAccessSystem{}
	}
	p, a := find()
	if p.Severity != SeverityWarning || p.Area != store.HealthAccess || p.AccessSystemID != sys.ID || p.Title != "Reception has gone quiet" ||
		!strings.Contains(p.Detail, "for 2 hours") || !strings.Contains(p.Detail, "every 30 minutes") || p.Since == nil || !p.Since.Equal(api.Started.UTC()) {
		t.Errorf("problem %+v", p)
	}
	if a.State != LinkSilent || a.SilentMinutes != 30 || a.LastContactAt != nil {
		t.Errorf("system %+v", a)
	}

	// A heartbeat says it is there, without an event.
	send := func(body any) (*http.Response, []byte) {
		return doAs(t, ht.ts, sys.Token, "POST", "/api/v1/access/events", body)
	}
	if res, b := send(map[string]any{"heartbeat": true}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("heartbeat: %d %s", res.StatusCode, b)
	}
	if p, a := find(); p.Key != "" || a.State != LinkConnected || a.LastContactAt == nil {
		t.Errorf("after a heartbeat: %+v %+v", p, a)
	}
	// A heartbeat with an event is the event.
	if res, b := send(map[string]any{"heartbeat": true, "door": "1", "event": "granted"}); res.StatusCode != http.StatusCreated {
		t.Errorf("event: %d %s", res.StatusCode, b)
	}
	if res, _ := doAs(t, ht.ts, "acs_wrong", "POST", "/api/v1/access/events", map[string]any{"heartbeat": true}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("heartbeat with a wrong token: %d", res.StatusCode)
	}

	// The admin changes or turns off the check.
	path := fmt.Sprintf("/api/v1/access/systems/%d", sys.ID)
	if res, b := doAs(t, ht.ts, token, "PATCH", path, map[string]any{"silent_minutes": store.MaxSilentMinutes + 1}); res.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(b), "expect a message every 1 to 10080 minutes") {
		t.Errorf("too long: %d %s", res.StatusCode, b)
	}
	if res, b := doAs(t, ht.ts, token, "PATCH", path, map[string]any{"silent_minutes": 0}); res.StatusCode != http.StatusOK || !strings.Contains(string(b), `"silent_minutes":0`) {
		t.Errorf("off: %d %s", res.StatusCode, b)
	}
	if _, a := find(); a.State != LinkConnected || a.SilentMinutes != 0 {
		t.Errorf("check off: %+v", a)
	}
}

func ptr[T any](v T) *T { return &v }

// While MediaMTX is down, that is one problem: cameras are counted
// offline but not each listed. The status answer says so too.
func TestHealthWhenMediaMTXIsDown(t *testing.T) {
	ht := newHealthTest(t)
	ht.online.Store(true)
	ht.poll(t)
	res, body := doAs(t, ht.ts, ht.guard, "GET", "/api/v1/status", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"running":true`) || !strings.Contains(string(body), `"checked_at"`) {
		t.Fatalf("status: %d %s", res.StatusCode, body)
	}

	ht.down.Store(true)
	for range media.DownAfter {
		ht.poll(t)
	}
	_, body = doAs(t, ht.ts, ht.guard, "GET", "/api/v1/status", nil)
	if !strings.Contains(string(body), `"running":false`) || strings.Contains(string(body), `"online":true`) {
		t.Fatalf("status while down: %s", body)
	}
	ov := ht.overview(t, ht.op)
	if keys(ov.Problems) != "critical media.down, warning backup.none" || ov.MediaServer.Running || ov.MediaServer.DownSince == nil ||
		ov.MediaServer.Error == "" || ov.Cameras != (HealthCameras{Total: 2, Offline: 2, NotRecording: 2}) {
		t.Fatalf("overview while down: %q %+v %+v", keys(ov.Problems), ov.MediaServer, ov.Cameras)
	}
	if p := ov.Problems[0]; p.Area != store.HealthServer || p.Since == nil || !p.Since.Equal(*ov.MediaServer.DownSince) {
		t.Errorf("media down %+v", p)
	}
	// A limited user sees it too: it stops their cameras as well.
	if ov := ht.overview(t, ht.limited); !strings.Contains(keys(ov.Problems), "media.down") {
		t.Errorf("limited: %q", keys(ov.Problems))
	}

	// Without a media server at all, cameras can't work.
	ht.api.Media, ht.api.Monitor = nil, nil
	ov = ht.overview(t, ht.op)
	if keys(ov.Problems) != "critical media.missing, warning backup.none" || ov.MediaServer.Installed || ov.Storage.Available {
		t.Errorf("no media server: %q %+v", keys(ov.Problems), ov)
	}
	// Recorded video is served without it (build step 3c).
	if len(ov.Problems) > 0 && !strings.HasSuffix(ov.Problems[0].Detail, "Recordings already made still play and export.") {
		t.Errorf("no media server: %q", ov.Problems[0].Detail)
	}
	if res, body := doAs(t, ht.ts, ht.guard, "GET", "/api/v1/status", nil); !strings.Contains(string(body), `"available":false,"running":false`) {
		t.Errorf("status without media: %d %s", res.StatusCode, body)
	}
}

// A camera whose stream the media server can't use, a recordings disk
// that dropped out, and cameras whose recordings the full disk took
// early are each a problem; before, none was noticed.
func TestHealthStorageAndStreamProblems(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	rec := filepath.Join(t.TempDir(), "video")
	if err := media.MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	mgr, err := media.NewManager(media.Settings{DataDir: t.TempDir(), RecordingsDir: rec, RetentionDays: 30}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ht.api.Media = mgr
	cams, _ := ht.api.Store.Cameras(ctx)
	for i := range cams {
		if cams[i].ID == ht.camB {
			cams[i].Streams = []store.Stream{{RTSPURL: "http://10.0.0.9/video"}}
		}
	}
	if err := mgr.Sync(cams); err != nil {
		t.Fatal(err)
	}
	// Camera A's recordings: one from 5 days ago and the newest.
	for _, age := range []time.Duration{5 * 24 * time.Hour, time.Minute} {
		start := time.Now().Add(-age)
		p := filepath.Join(rec, media.PathName(ht.camA, "hi"), start.Format("2006-01-02_15-04-05")+"-000000.mp4")
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte("video"), 0o600)
		os.Chtimes(p, start.Add(time.Minute), start.Add(time.Minute))
	}
	// One pass of the storage guard on a disk that can never be free
	// enough deletes the older one, 25 days early.
	once, cancel := context.WithCancel(ctx)
	cancel()
	mgr.RunStorageGuard(once, time.Hour, 1<<62, func(context.Context) (media.Retention, error) {
		return media.Retention{DefaultDays: 30}, nil
	}, nil)

	ov := ht.overview(t, ht.op)
	for _, want := range []string{fmt.Sprintf("critical camera.stream:%d", ht.camB), fmt.Sprintf("warning storage.short:%d", ht.camA)} {
		if !strings.Contains(keys(ov.Problems), want) {
			t.Errorf("problems %q lack %s", keys(ov.Problems), want)
		}
	}
	_, body := doAs(t, ht.ts, ht.guard, "GET", "/api/v1/status", nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"stream_errors":[{"camera_id":%d,"error":"the stream address starts \"http://\"`, ht.camB)) {
		t.Errorf("status: %s", body)
	}
	if strings.Contains(keys(ov.Problems), fmt.Sprintf("camera.offline:%d", ht.camB)) {
		t.Errorf("the unusable camera is listed as offline too: %q", keys(ov.Problems))
	}
	for _, p := range ov.Problems {
		if p.Key == fmt.Sprintf("storage.short:%d", ht.camA) && (p.CameraID != ht.camA || !strings.Contains(p.Title, "less than 30 days") || !strings.Contains(p.Detail, "about 5 days")) {
			t.Errorf("short retention %+v", p)
		}
	}

	// The disk drops out: recording stops and that is the problem.
	os.Remove(filepath.Join(rec, media.RecordingsMarker))
	mgr.CheckRecordingsDisk()
	ov = ht.overview(t, ht.op)
	if !strings.Contains(keys(ov.Problems), "critical storage.offline") || ov.Storage.OfflineSince == nil || ov.Storage.Available {
		t.Errorf("disk gone: %q %+v", keys(ov.Problems), ov.Storage)
	}
	if ov := ht.overview(t, ht.limited); !strings.Contains(keys(ov.Problems), "storage.offline") {
		t.Errorf("limited users see it too: %q", keys(ov.Problems))
	}
}

// Recordings the storage guard could not read, and unplayable ones a
// bookmark kept, are kept, and System health says so (QUAL-1, INPUT-5).
func TestHealthReportsKeptUnreadableRecordings(t *testing.T) {
	ht := newHealthTest(t)
	rec := ht.api.Media.RecordingsDir()
	if ov := ht.overview(t, ht.op); strings.Contains(keys(ov.Problems), "storage.unchecked") || strings.Contains(keys(ov.Problems), "storage.set_aside") {
		t.Fatalf("problems before: %q", keys(ov.Problems))
	}
	seg := filepath.Join(rec, "cam1_hi", "2026-12-15_11-00-00-000000Z.mp4")
	since := time.Now().Add(-time.Hour)
	ht.api.Media.NoteUncheckedForTests(seg, os.ErrPermission, since)
	aside := filepath.Join(rec, media.UnplayableFolder, "cam2_hi", "2026-12-15_11-00-00-000000Z.mp4")
	os.MkdirAll(filepath.Dir(aside), 0o700)
	os.WriteFile(aside, []byte("cut off"), 0o600)

	ov := ht.overview(t, ht.op)
	var unchecked, setAside *HealthProblem
	for i, p := range ov.Problems {
		switch p.Key {
		case "storage.unchecked":
			unchecked = &ov.Problems[i]
		case "storage.set_aside":
			setAside = &ov.Problems[i]
		}
	}
	if unchecked == nil || unchecked.Severity != SeverityWarning || !strings.Contains(unchecked.Detail, seg) || !strings.Contains(unchecked.Detail, "kept") ||
		unchecked.Since == nil || !unchecked.Since.Equal(since.Round(time.Second)) && unchecked.Since.Sub(since).Abs() > time.Second {
		t.Errorf("unchecked %+v", unchecked)
	}
	if setAside == nil || !strings.Contains(setAside.Detail, filepath.Join(rec, media.UnplayableFolder)) || !strings.Contains(setAside.Title, "moved aside") {
		t.Errorf("set aside %+v", setAside)
	}
}

// A problem is raised once it has lasted a minute, with a health.problem
// event, and resolved with health.resolved when it clears. From the
// first check on, the overview lists only raised problems.
func TestHealthMonitorRaisesAndResolves(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	t0 := time.Now()
	next := func(typ string) []events.Event {
		var got []events.Event
		for {
			select {
			case e := <-ht.seen:
				if e.Type == typ {
					got = append(got, e)
				}
			default:
				return got
			}
		}
	}

	ht.api.healthTick(ctx, t0)
	if got := next(HealthProblemRaised); len(got) != 0 {
		t.Fatalf("raised at once: %+v", got)
	}
	if ov := ht.overview(t, ht.op); len(ov.Problems) != 0 || ov.Status != "ok" {
		t.Fatalf("not yet raised, yet listed: %q", keys(ov.Problems))
	}
	ht.api.healthTick(ctx, t0.Add(30*time.Second))
	if got := next(HealthProblemRaised); len(got) != 0 {
		t.Fatalf("raised after 30 s: %+v", got)
	}
	// Camera B comes back before the minute is up: never raised.
	ht.online.Store(true)
	ht.poll(t)
	ht.api.healthTick(ctx, t0.Add(60*time.Second))
	got := next(HealthProblemRaised)
	var raised []string
	for _, e := range got {
		raised = append(raised, e.Data["key"].(string))
	}
	slices.Sort(raised)
	if strings.Join(raised, ",") != fmt.Sprintf("backup.none,recording.stopped:%d", ht.camA) {
		t.Fatalf("raised %v", raised)
	}
	for _, e := range got {
		if e.Data["key"] != fmt.Sprintf("recording.stopped:%d", ht.camA) {
			continue
		}
		since, _ := e.Data["since"].(time.Time)
		if e.CameraID != ht.camA || e.Data["area"] != store.HealthRecording || e.Data["severity"] != SeverityCritical ||
			e.Data["title"] != "cam Site A is not recording" || e.Data["detail"] == "" || !since.Equal(t0.UTC()) {
			t.Errorf("event %+v", e)
		}
	}
	ov := ht.overview(t, ht.op)
	if keys(ov.Problems) != fmt.Sprintf("critical recording.stopped:%d, warning backup.none", ht.camA) || ov.Problems[0].Since == nil || !ov.Problems[0].Since.Equal(t0.UTC()) {
		t.Fatalf("overview after raising: %q", keys(ov.Problems))
	}
	// Still there: not raised again.
	ht.api.healthTick(ctx, t0.Add(90*time.Second))
	if got := next(HealthProblemRaised); len(got) != 0 {
		t.Fatalf("raised twice: %+v", got)
	}

	// A backup clears one problem.
	ht.api.Store.SetLastBackup(ctx, time.Now())
	ht.api.healthTick(ctx, t0.Add(120*time.Second))
	res := next(HealthProblemResolved)
	if len(res) != 1 || res[0].Data["key"] != "backup.none" || res[0].Data["area"] != store.HealthBackup || res[0].Data["title"] == "" {
		t.Fatalf("resolved %+v", res)
	}
	if keys(ht.overview(t, ht.op).Problems) != fmt.Sprintf("critical recording.stopped:%d", ht.camA) {
		t.Fatal("still listed after it cleared")
	}
}

// Raised problems are kept across a restart: one still there is not
// raised again, with its messages, and keeps when it began; one that
// cleared while the server was off is resolved once the first minute's
// checks have had the chance to see it. A quiet integration stays quiet
// from when it went quiet, not from the new start.
func TestHealthMonitorRemembersRaisedProblemsAcrossARestart(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	st := ht.api.Store
	drain := func() map[string][]string {
		got := map[string][]string{}
		for {
			select {
			case e := <-ht.seen:
				if e.Type == HealthProblemRaised || e.Type == HealthProblemResolved {
					got[e.Type] = append(got[e.Type], e.Data["key"].(string))
				}
			default:
				return got
			}
		}
	}
	t0 := time.Now().Add(-time.Hour)
	ht.api.Started = t0.Add(-time.Hour)
	plates, err := st.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "Plates", Enabled: true, Config: store.IntegrationConfig{SilentMinutes: 15}})
	if err != nil {
		t.Fatal(err)
	}
	quiet := fmt.Sprintf("integration.silent:%d", plates.ID)
	stopped, offline := fmt.Sprintf("recording.stopped:%d", ht.camA), fmt.Sprintf("camera.offline:%d", ht.camB)
	ht.api.healthTick(ctx, t0)
	ht.api.healthTick(ctx, t0.Add(time.Minute))
	got := drain()[HealthProblemRaised]
	slices.Sort(got)
	if want := []string{"backup.none", offline, quiet, stopped}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	saved, err := st.RaisedHealthProblems(ctx)
	if err != nil || len(saved) != 4 {
		t.Fatalf("saved %+v %v", saved, err)
	}

	// Camera B comes back while the server is off. The server starts
	// again, with a media server that hasn't answered yet.
	ht.online.Store(true)
	ht.api.watch = healthMonitor{}
	ht.api.Monitor = &media.Monitor{APIURL: ht.api.Monitor.APIURL}
	t1 := t0.Add(30 * time.Minute)
	ht.api.Started = t1
	ht.api.healthTick(ctx, t1)
	if got := drain(); len(got) != 0 {
		t.Fatalf("events at the first check: %v", got)
	}
	ht.poll(t)
	ht.api.healthTick(ctx, t1.Add(30*time.Second))
	if got := drain(); len(got) != 0 {
		t.Fatalf("events at the second check: %v", got)
	}
	ov := ht.overview(t, ht.op)
	if want := fmt.Sprintf("critical %s, warning %s, warning backup.none", stopped, quiet); keys(ov.Problems) != want {
		t.Fatalf("after the restart %q, want %q", keys(ov.Problems), want)
	}
	for _, p := range ov.Problems {
		if p.Since == nil || p.Since.After(t0) {
			t.Errorf("%s began %v, want before the restart", p.Key, p.Since)
		}
	}
	// A minute after the start, what cleared is resolved, and nothing
	// still wrong is raised again.
	ht.api.healthTick(ctx, t1.Add(time.Minute))
	if got := drain(); len(got) != 1 || !slices.Equal(got[HealthProblemResolved], []string{offline}) {
		t.Fatalf("a minute after the start: %v", got)
	}
	// The plate reader sends something: no longer quiet.
	if err := st.TouchIntegration(ctx, plates.ID, t1.Add(70*time.Second)); err != nil {
		t.Fatal(err)
	}
	ht.api.healthTick(ctx, t1.Add(90*time.Second))
	if got := drain(); len(got) != 1 || !slices.Equal(got[HealthProblemResolved], []string{quiet}) {
		t.Fatalf("after a message: %v", got)
	}
	saved, err = st.RaisedHealthProblems(ctx)
	var left []string
	for _, p := range saved {
		left = append(left, p.Key)
	}
	if err != nil || !slices.Equal(left, []string{"backup.none", stopped}) {
		t.Fatalf("saved %v %v", left, err)
	}
}

// Health events go to operators and admins, not viewers; a user limited
// to some cameras gets those of their cameras, of integrations and
// access systems linked to them, and of the server as a whole. Everyone
// gets media.down.
func TestHealthEventsInTheStream(t *testing.T) {
	ht := newHealthTest(t)
	op, limited, guard := openStream(t, ht.ts, ht.op), openStream(t, ht.ts, ht.limited), openStream(t, ht.ts, ht.guard)
	pub := func(cam int64, data map[string]any) { ht.api.Bus.Publish(events.New(HealthProblemRaised, cam, data)) }
	pub(ht.camA, map[string]any{"key": "camera.offline:A", "area": store.HealthCameras})
	pub(0, map[string]any{"key": "integration.silent:1", "area": store.HealthIntegrations, "cameras": []int64{ht.camA}})
	pub(0, map[string]any{"key": "integration.silent:2", "area": store.HealthIntegrations, "cameras": []int64{}})
	ht.api.Bus.Publish(events.New(events.MediaDown, 0, nil))
	ht.api.Bus.Publish(events.New(HealthProblemResolved, ht.camB, map[string]any{"key": "camera.offline:B", "area": store.HealthCameras}))
	ht.api.Bus.Publish(events.New(events.CameraAdded, 0, nil)) // ends each read

	if got := strings.Join(readEvents(t, op, 6), ","); got != "health.problem,health.problem,health.problem,media.down,health.resolved,camera.added" {
		t.Errorf("operator: %s", got)
	}
	if got := strings.Join(readEvents(t, limited, 3), ","); got != "media.down,health.resolved,camera.added" {
		t.Errorf("limited: %s", got)
	}
	// Viewers get media.down, as their tiles change with it (APP-5).
	if got := strings.Join(readEvents(t, guard, 2), ","); got != "media.down,camera.added" {
		t.Errorf("viewer: %s", got)
	}
}

// streamEvent is one event read off an SSE stream.
type streamEvent struct {
	Type string
	Data map[string]any
}

// readStreamEvents returns the events on an SSE stream, with their data,
// until n are read or the stream times out.
func readStreamEvents(t *testing.T, res *http.Response, n int) []streamEvent {
	t.Helper()
	got := make(chan streamEvent)
	go func() {
		defer close(got)
		sc := bufio.NewScanner(res.Body)
		var e streamEvent
		for sc.Scan() {
			if typ, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				e.Type = typ
			} else if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var full struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal([]byte(data), &full); err != nil {
					t.Errorf("event %s: %v", e.Type, err)
				}
				e.Data = full.Data
				got <- e
				e = streamEvent{}
			}
		}
	}()
	var out []streamEvent
	timeout := time.After(5 * time.Second)
	for len(out) < n {
		select {
		case e, ok := <-got:
			if !ok {
				return out
			}
			out = append(out, e)
		case <-timeout:
			return out
		}
	}
	return out
}

// Viewers are told when the media server stops and starts again, as
// every camera is then offline and not recording without an event of its
// own (APP-5). They aren't told the error, which only helps someone
// putting it right and says where the media server listens.
func TestViewersAreToldTheMediaServerStopped(t *testing.T) {
	ht := newHealthTest(t)
	ht.api.Monitor.Bus = ht.api.Bus
	op, guard := openStream(t, ht.ts, ht.op), openStream(t, ht.ts, ht.guard)
	ht.down.Store(true)
	for range media.DownAfter {
		ht.poll(t)
	}
	ht.down.Store(false)
	ht.poll(t)
	ht.api.Bus.Publish(events.New(events.CameraAdded, 0, nil)) // ends each read

	types := func(es []streamEvent) string {
		var out []string
		for _, e := range es {
			out = append(out, e.Type)
		}
		return strings.Join(out, ",")
	}
	const want = "media.down,media.up,camera.added"
	ops := readStreamEvents(t, op, 3)
	if got := types(ops); got != want {
		t.Fatalf("operator: %s, want %s", got, want)
	}
	if ops[0].Data["since"] == nil || ops[0].Data["error"] == nil {
		t.Errorf("operator's media.down: %v", ops[0].Data)
	}
	guards := readStreamEvents(t, guard, 3)
	if got := types(guards); got != want {
		t.Fatalf("viewer: %s, want %s", got, want)
	}
	if guards[0].Data["since"] != ops[0].Data["since"] || guards[0].Data["error"] != nil {
		t.Errorf("viewer's media.down: %v", guards[0].Data)
	}
	if guards[1].Data["down_since"] == nil || guards[1].Data["down_since"] != ops[1].Data["down_since"] {
		t.Errorf("viewer's media.up: %v", guards[1].Data)
	}
}

func TestPlainWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second:         "1 second",
		45 * time.Second:    "45 seconds",
		90 * time.Second:    "1 minute",
		119 * time.Minute:   "119 minutes",
		3 * time.Hour:       "3 hours",
		47 * time.Hour:      "47 hours",
		50 * time.Hour:      "2 days",
		40 * 24 * time.Hour: "40 days",
	} {
		if got := plainDuration(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	if plainBytes(512<<20) != "512 MB" || plainBytes(3<<30) != "3.0 GB" {
		t.Errorf("bytes: %s %s", plainBytes(512<<20), plainBytes(3<<30))
	}
}
