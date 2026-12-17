package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// e2eDisks is a server with recording disks built as main.go builds it:
// a real store, media manager (MediaMTX is not started: the test reads
// the configuration it writes), recording disks, recorded-video service
// and API, on folders of the test's own. The disks' clock, free space
// and write probes are the test's (media.DiskHooks), and their probes,
// plan passes and upkeep run when the test says, as each would on its
// own every 10 seconds or every minute.
type e2eDisks struct {
	t        *testing.T
	ctx      context.Context
	data     string
	install  string
	api      *Server
	ts       *httptest.Server
	playback *httptest.Server
	mgr      *media.Manager
	disks    *media.Disks
	events   <-chan events.Event
	log      *syncLog

	mu       sync.Mutex
	at       time.Time
	mono     time.Duration
	space    map[string][2]uint64 // folder: total, free
	readOnly map[string]bool
}

// syncLog is a log the disks' goroutines write to.
type syncLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (e *e2eDisks) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.at
}

// setSpace fakes the total and free space of the volume dir is on.
func (e *e2eDisks) setSpace(dir string, total, free uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.space[dir] = [2]uint64{total, free}
}

func (e *e2eDisks) setReadOnly(dir string, ro bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.readOnly[dir] = ro
}

func (e *e2eDisks) hooks() media.DiskHooks {
	return media.DiskHooks{
		Now: e.now,
		Space: func(dir string) (uint64, uint64, bool) {
			e.mu.Lock()
			defer e.mu.Unlock()
			s, ok := e.space[dir]
			return s[0], s[1], ok
		},
		WriteProbe: func(dir string) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.readOnly[dir] {
				return media.ReadOnlyErrorForTests()
			}
			return nil
		},
	}
}

// probe moves the clock on by after and runs a round of probes.
func (e *e2eDisks) probe(after time.Duration) {
	e.mu.Lock()
	e.at = e.at.Add(after)
	e.mono += after
	e.mu.Unlock()
	e.disks.ProbeForTests(e.ctx)
}

// pass runs a plan pass now.
func (e *e2eDisks) pass() { e.disks.PlanForTests(e.ctx) }

// upkeep runs a turn of every disk's upkeep now.
func (e *e2eDisks) upkeep() {
	e.mu.Lock()
	wall, mono := e.at, e.mono
	e.mu.Unlock()
	e.disks.UpkeepForTests(e.ctx, wall, mono)
}

// start builds the disks, the media manager and the recorded-video
// service, as main.go does at each start, and runs the first probe round
// and plan pass.
func (e *e2eDisks) start() {
	t := e.t
	t.Helper()
	inUse := media.ChosenRecordingsDir(e.data)
	cams, err := e.api.Store.Cameras(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(e.log, nil))
	in := media.RecordingsInUse{DataDir: e.data, Dir: inUse, ServerID: e.install}
	diskID, err := media.StartRecordingDisks(e.ctx, e.api.Store, in, cams, log)
	if err != nil {
		t.Fatal(err)
	}
	bus := e.api.Bus
	disks, err := media.NewDisks(e.ctx, media.DisksConfig{Store: e.api.Store, DataDir: e.data, InUse: inUse, ServerID: e.install, Log: log,
		Changed:   func(c media.DiskChange) { bus.Publish(events.New(StorageDisks, 0, DiskChangeData(c))) },
		Retention: func(context.Context) (media.Retention, error) { return media.Retention{DefaultDays: 1}, nil },
		Cameras:   e.api.Store.Cameras})
	if err != nil {
		t.Fatal(err)
	}
	disks.SetHooksForTests(e.ctx, e.hooks())
	disks.SetCameras(cams)
	disks.ProbeForTests(e.ctx)
	mgr, err := media.NewManager(media.Settings{DataDir: e.data, RecordingsDir: inUse, RetentionDays: 1}, log)
	if err != nil {
		t.Fatal(err)
	}
	mgr.OnRecorderError(disks.RecorderError)
	disks.UseMedia(e.ctx, mgr)
	disks.OnRecordingsDown(mgr.SetRecordingsDown)
	if err := mgr.Sync(cams); err != nil {
		t.Fatal(err)
	}
	rs, err := recordings.New(recordings.Config{Folders: disks.Lookup, Authorize: e.api.AllowVideo, Log: log, OnSkipped: disks.NoteSkipped})
	if err != nil {
		t.Fatal(err)
	}
	e.disks, e.mgr = disks, mgr
	e.api.Disks, e.api.Media, e.api.Recordings = disks, mgr, rs
	e.api.RecordingsDir, e.api.RecordingsDisk, e.api.CamerasChanged = inUse, diskID, disks.SetCameras
	if e.playback != nil {
		e.playback.Close()
	}
	e.playback = httptest.NewTLSServer(rs.Handler())
	t.Cleanup(e.playback.Close)
}

// homes is where each stream records now, and the disk it prefers.
func (e *e2eDisks) homes() map[string]store.StreamHome {
	e.t.Helper()
	hs, err := e.api.Store.StreamHomes(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]store.StreamHome{}
	for _, h := range hs {
		out[h.Path] = h
	}
	return out
}

func (e *e2eDisks) homeIs(path string, disk, preferred int64, reason string) {
	e.t.Helper()
	h := e.homes()[path]
	if h.DiskID != disk || h.PreferredID != preferred || h.Reason != reason {
		e.t.Fatalf("%s: on %d preferring %d (%s), want on %d preferring %d (%s)\nlog:\n%s", path, h.DiskID, h.PreferredID, h.Reason,
			disk, preferred, reason, e.log.String())
	}
}

// recordsInto is the folder MediaMTX's configuration records path into,
// "" when it does not record it.
func (e *e2eDisks) recordsInto(path string) string {
	e.t.Helper()
	b, err := os.ReadFile(e.mgr.ConfigPath())
	if err != nil {
		e.t.Fatal(err)
	}
	// The path's block, under "paths:": its record and recordPath lines.
	record, recordPath, in := false, "", false
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case line == "  "+path+":":
			in = true
		case in && !strings.HasPrefix(line, "    "):
			in = false
		case in:
			k, v, _ := strings.Cut(strings.TrimSpace(line), ":")
			v = strings.TrimSpace(v)
			switch k {
			case "record":
				record = v == "true"
			case "recordPath":
				if u, err := strconv.Unquote(v); err == nil {
					v = u
				}
				recordPath = v
			}
		}
	}
	if !record {
		return ""
	}
	p := struct{ RecordPath string }{recordPath}
	return filepath.FromSlash(strings.TrimSuffix(p.RecordPath, "/%path/%Y-%m-%d_%H-%M-%S-%f%z"))
}

// put copies the MediaMTX v1.22.1 fixture segment into dir as path's
// recording starting at at, with the time it was last written.
func (e *e2eDisks) put(dir, path string, at time.Time) {
	e.t.Helper()
	seg, err := os.ReadFile(filepath.Join("..", "media", "testdata", "segment.mp4"))
	if err != nil {
		e.t.Fatal(err)
	}
	folder := filepath.Join(dir, path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		e.t.Fatal(err)
	}
	name := filepath.Join(folder, at.UTC().Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	if err := os.WriteFile(name, seg, 0o600); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chtimes(name, at.Add(3*time.Second), at.Add(3*time.Second)); err != nil {
		e.t.Fatal(err)
	}
}

// list is /list of path on the recorded-video service, as the app asks
// for it with a viewer's session.
func (e *e2eDisks) list(tok, path string) (status int, starts []string, unavailable string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.playback.URL+"/list?"+url.Values{"path": {path}}.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := e.playback.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	var spans []struct {
		Start time.Time `json:"start"`
	}
	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &spans); err != nil {
			e.t.Fatalf("list: %v: %s", err, body)
		}
	}
	for _, s := range spans {
		starts = append(starts, s.Start.UTC().Format("15:04:05"))
	}
	return res.StatusCode, starts, res.Header.Get("Amax-Unavailable")
}

// get is /get of a minute of path from start.
func (e *e2eDisks) get(tok, path string, start time.Time) (int, string, int) {
	e.t.Helper()
	q := url.Values{"path": {path}, "start": {start.UTC().Format(time.RFC3339)}, "duration": {"60"}}
	req, _ := http.NewRequest("GET", e.playback.URL+"/get?"+q.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := e.playback.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Content-Type"), len(body)
}

// problems is System health's storage problems, by key.
func (e *e2eDisks) problems(tok string) map[string]HealthProblem {
	e.t.Helper()
	res, body := doAs(e.t, e.ts, tok, "GET", "/api/v1/health/overview", nil)
	var ov HealthOverview
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &ov) != nil {
		e.t.Fatalf("overview: %d %s", res.StatusCode, body)
	}
	out := map[string]HealthProblem{}
	for _, p := range ov.Problems {
		if strings.HasPrefix(p.Key, "storage.") {
			out[p.Key] = p
		}
	}
	return out
}

// diskEvents is the storage.disks events published since the last call,
// as "change disk_id".
func (e *e2eDisks) diskEvents() []string {
	var out []string
	for {
		select {
		case ev := <-e.events:
			if ev.Type == StorageDisks {
				out = append(out, fmt.Sprintf("%v %v", ev.Data["change"], ev.Data["disk_id"]))
			}
		default:
			return out
		}
	}
}

// withPassword is a request with the password asked for again
// (section 10.1: adding, removing a disk that holds recordings).
func withPassword(t *testing.T, ts *httptest.Server, tok, method, path, password string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, ts.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if password != "" {
		req.Header.Set("X-Confirm-Password", base64.URLEncoding.EncodeToString([]byte(password)))
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

// newE2EDisks is a server whose data folder's recordings-folder file
// names folder A, as a server before recording disks had it, with camera
// 1 (two streams), an admin and a viewer.
func newE2EDisks(t *testing.T) (e *e2eDisks, a, b, admin, viewer string) {
	t.Helper()
	// The test's folders are under the system's temporary folder, which a
	// new recording disk can't be in, and on one volume: here each of
	// a and b is a volume of its own.
	t.Cleanup(media.SetSystemFoldersForTests([]string{}))
	root := t.TempDir()
	a, b = filepath.Join(root, "a", "video"), filepath.Join(root, "b", "video")
	volumeOf := media.VolumeOf
	t.Cleanup(func() { media.VolumeOf = volumeOf })
	media.VolumeOf = func(dir string) (media.VolumeInfo, error) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || strings.HasPrefix(rel, "..") {
			return volumeOf(dir)
		}
		return media.VolumeInfo{FSType: "ext4", IDs: []string{"vol:" + strings.Split(filepath.ToSlash(rel), "/")[0]}}, nil
	}
	if err := os.MkdirAll(filepath.Dir(b), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := media.MarkRecordingsDir(a); err != nil { // the marker of v0.19: no ids
		t.Fatal(err)
	}

	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, media.RecordingsFolderFile), []byte(a+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	install, err := store.InstallID(data)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cam := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", Streams: []store.Stream{
		{ProfileToken: "p1", Name: "High", Width: 2048, Height: 1536, Encoding: "H264", RTSPURL: "rtsp://10.0.0.5/high"},
		{ProfileToken: "p2", Name: "Low", Width: 640, Height: 480, Encoding: "H264", RTSPURL: "rtsp://10.0.0.5/low"}}}
	if err := st.AddCamera(ctx, &cam); err != nil || cam.ID != 1 {
		t.Fatal(cam.ID, err)
	}
	s := &Server{testToken: token, Store: st, Log: slog.New(slog.DiscardHandler), Bus: &events.Bus{}, MinFree: 0}
	seen, stop := s.Bus.Subscribe(512)
	t.Cleanup(stop)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	for _, u := range [][2]string{{"ada", "admin"}, {"guard", "viewer"}} {
		if res, body := do(t, ts, "POST", "/api/v1/users", map[string]string{"username": u[0], "password": u[0] + " password 1", "role": u[1]}); res.StatusCode != http.StatusCreated {
			t.Fatalf("add %s: %d %s", u[0], res.StatusCode, body)
		}
	}
	e = &e2eDisks{t: t, ctx: ctx, data: data, install: install, api: s, ts: ts, events: seen, log: &syncLog{},
		at: time.Date(2026, 12, 10, 10, 1, 0, 0, time.UTC), space: map[string][2]uint64{}, readOnly: map[string]bool{}}
	e.setSpace(a, 1<<40, 800<<30)
	e.setSpace(b, 2<<40, 1600<<30)
	return e, a, b, loginAs(t, ts, "ada", "ada password 1"), loginAs(t, ts, "guard", "guard password 1")
}

// Two recording disks end to end (section 16.6 of
// docs/product/recording-disks-design.md): an upgraded server's folder
// becomes Disk 1; an admin adds Disk 2; the streams of the full Disk 1
// move to it, lo first; recorded video lists, plays and exports across
// both; Disk 2 becomes read-only, then is not connected, then comes back
// and its streams return; retention runs on both; a restart moves
// nothing; and Disk 1, drained and removed, keeps its files and is known
// again when added back.
//
// The MediaMTX v1.22.1 fixture segment is 3 seconds long, so the
// recordings here are seconds apart where the design's example has them
// 10 minutes apart.
func TestTwoRecordingDisks(t *testing.T) {
	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago: adding and removing ask for the password
	e, a, b, admin, viewer := newE2EDisks(t)
	const password = "ada password 1"
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

	// 1. The first start after the upgrade: the folder the
	// recordings-folder file names becomes Disk 1, its marker gains this
	// server's id and the disk's, and both streams record into it.
	e.start()
	m, err := media.ReadMarker(a)
	if err != nil || m.Server != e.install || m.Disk == "" {
		t.Fatalf("marker of Disk 1: %+v %v", m, err)
	}
	uidA := m.Disk
	if e.api.RecordingsDisk != 1 {
		t.Fatalf("disk in use %d", e.api.RecordingsDisk)
	}
	e.homeIs("cam1_hi", 1, 1, media.MoveNew)
	e.homeIs("cam1_lo", 1, 1, media.MoveNew)
	if got := e.recordsInto("cam1_hi"); got != a {
		t.Fatalf("cam1_hi records into %q, want %q", got, a)
	}

	// 2. Disk 1 holds two recordings.
	e.put(a, "cam1_hi", t0)
	e.put(a, "cam1_hi", t0.Add(5*time.Second))

	// 3. The admin adds Disk 2, giving the password again.
	res, body := withPassword(t, e.ts, admin, "POST", "/api/v1/recording-disks", "", map[string]any{"path": b, "label": "Disk 2"})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "password_required") {
		t.Fatalf("add without the password: %d %s", res.StatusCode, body)
	}
	res, body = withPassword(t, e.ts, admin, "POST", "/api/v1/recording-disks", password, map[string]any{"path": b, "label": "Disk 2"})
	var added DiskJSON
	if res.StatusCode != http.StatusCreated || json.Unmarshal(body, &added) != nil || added.ID != 2 || added.State != media.DiskOK || !added.TakesRecordings {
		t.Fatalf("add Disk 2: %d %s", res.StatusCode, body)
	}
	if got := e.diskEvents(); strings.Join(got, ",") != "added 2" {
		t.Errorf("events after the add: %v", got)
	}
	if m, err := media.ReadMarker(b); err != nil || m.Server != e.install || m.Disk == "" {
		t.Fatalf("marker of Disk 2: %+v %v", m, err)
	}
	// Disk 1 fills: 6 GiB free of 100, with its 5 GiB reserve and 1 GiB
	// margin. Its lo stream moves at the next pass, its hi stream at the
	// pass two minutes later, so one of them always records.
	e.setSpace(a, 100<<30, 6<<30)
	e.probe(10 * time.Second)
	e.pass()
	e.homeIs("cam1_lo", 2, 2, media.MoveFull)
	e.homeIs("cam1_hi", 1, 1, media.MoveNew)
	if e.recordsInto("cam1_lo") != b || e.recordsInto("cam1_hi") != a {
		t.Fatalf("configuration: lo into %q, hi into %q", e.recordsInto("cam1_lo"), e.recordsInto("cam1_hi"))
	}
	e.probe(time.Minute)
	e.pass()
	e.homeIs("cam1_hi", 1, 1, media.MoveNew) // not yet: two minutes after lo
	e.probe(time.Minute)
	e.pass()
	e.homeIs("cam1_hi", 2, 2, media.MoveFull)
	if e.recordsInto("cam1_hi") != b {
		t.Fatalf("cam1_hi records into %q", e.recordsInto("cam1_hi"))
	}
	if got := e.diskEvents(); strings.Join(got, ",") != "full 1,moved 0,moved 0" {
		t.Errorf("events of the moves: %v", got)
	}
	if !strings.Contains(e.log.String(), `cam1_lo moves from \"Disk 1\" to \"Disk 2\": \"Disk 1\" is full`) {
		t.Errorf("log:\n%s", e.log.String())
	}
	e.put(b, "cam1_hi", t0.Add(10*time.Second))
	e.put(b, "cam1_hi", t0.Add(15*time.Second))
	e.upkeep() // each disk's first scan

	// 4. A viewer lists Disk 1's recordings, then Disk 2's, and plays
	// each; an export of the whole time is one clip across both disks,
	// joining the breaks of under 10 seconds between them.
	want := "10:00:00,10:00:05,10:00:10,10:00:15"
	if status, starts, un := e.list(viewer, "cam1_hi"); status != http.StatusOK || strings.Join(starts, ",") != want || un != "" {
		t.Fatalf("list: %d %v %q", status, starts, un)
	}
	for _, at := range []time.Time{t0, t0.Add(15 * time.Second)} {
		if status, ct, n := e.get(viewer, "cam1_hi", at); status != http.StatusOK || ct != "video/mp4" || n < 1000 {
			t.Errorf("get at %v: %d %s, %d bytes", at, status, ct, n)
		}
	}
	res, body = doAs(t, e.ts, admin, "GET", exportPath(t0, t0.Add(20*time.Second), ""), nil)
	if res.StatusCode != http.StatusOK || len(body) < 4000 || res.Trailer.Get(ExportClipStartTrailer) != "2026-12-10T10:00:00Z" ||
		!strings.HasPrefix(res.Trailer.Get(ExportClipEndTrailer), "2026-12-10T10:00:17") ||
		strings.Count(res.Trailer.Get(ExportGapsTrailer), "/") != 3 {
		t.Fatalf("export across both disks: %d, %d bytes, %v", res.StatusCode, len(body), res.Trailer)
	}
	if ex := auditOf(t, e.api, "export"); ex == nil || !strings.Contains(ex.Target, "camera 1 2026-12-10T10:00:00Z to 2026-12-10T10:00:17") {
		t.Errorf("export audited as %+v", ex)
	}

	// 5. Disk 2 becomes read-only (and Disk 1 has been given room): its
	// streams record on Disk 1 again, keeping their preference, and its
	// recordings still play.
	e.setSpace(a, 1<<40, 800<<30)
	e.setReadOnly(b, true)
	e.probe(10 * time.Second)
	e.pass()
	e.homeIs("cam1_hi", 1, 2, media.MoveError)
	e.homeIs("cam1_lo", 1, 2, media.MoveError)
	if e.recordsInto("cam1_hi") != a || e.recordsInto("cam1_lo") != a {
		t.Fatal("the streams still record onto the read-only disk")
	}
	if p, ok := e.problems(admin)["storage.unreadable:2"]; !ok || p.Severity != SeverityCritical || p.Title != "“Disk 2” has become read-only" ||
		!strings.Contains(p.Detail, "Its camera now records on another disk.") {
		t.Errorf("read-only Disk 2: %+v (%v)", p, e.problems(admin))
	}
	if status, starts, _ := e.list(viewer, "cam1_hi"); status != http.StatusOK || strings.Join(starts, ",") != want {
		t.Errorf("list with Disk 2 read-only: %d %v", status, starts)
	}

	// 6. Disk 2 loses its marker: it is not connected. Its time is named
	// in Amax-Unavailable, from its oldest recording to when the streams
	// left it (its last scan was before that, so it may have recorded
	// until then); an export of it is refused, and with partial=1 the
	// rest is exported, the missing time among the gaps.
	if err := os.Remove(filepath.Join(b, media.RecordingsMarker)); err != nil {
		t.Fatal(err)
	}
	e.probe(10 * time.Second)
	probs := e.problems(admin)
	if p, ok := probs["storage.offline:2"]; !ok || p.Severity != SeverityWarning || !strings.Contains(p.Detail, "has lost its .amaxvms-recordings file") {
		t.Errorf("Disk 2 not connected: %+v (%v)", p, probs)
	}
	if _, ok := probs["storage.unreadable:2"]; ok {
		t.Error("storage.unreadable:2 still raised")
	}
	status, starts, un := e.list(viewer, "cam1_hi")
	if status != http.StatusOK || strings.Join(starts, ",") != "10:00:00,10:00:05" ||
		un != "2;from=2026-12-10T10:00:10Z;to=2026-12-10T10:03:20Z" {
		t.Errorf("list with Disk 2 not connected: %d %v %q", status, starts, un)
	}
	res, body = doAs(t, e.ts, admin, "GET", exportPath(t0, t0.Add(20*time.Second), ""), nil)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"disk_unavailable"`) ||
		!strings.Contains(string(body), "Part of this time is on “Disk 2”, which is not connected.") {
		t.Errorf("export with Disk 2 not connected: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, e.ts, admin, "GET", exportPath(t0, t0.Add(20*time.Second), "&partial=1"), nil)
	if res.StatusCode != http.StatusOK || len(body) < 1000 || res.Trailer.Get(ExportClipStartTrailer) != "2026-12-10T10:00:00Z" ||
		!strings.Contains(res.Trailer.Get(ExportGapsTrailer), "2026-12-10T10:00:10Z/2026-12-10T10:00:20Z") {
		t.Errorf("partial export: %d, %d bytes, %v", res.StatusCode, len(body), res.Trailer)
	}
	if ex := auditOf(t, e.api, "export"); ex == nil || !strings.Contains(ex.Target, "; left out: Disk 2 (not connected)") {
		t.Errorf("partial export audited as %+v", ex)
	}

	// 7. The marker is back and the disk works again: after three good
	// probes it is connected again, and two minutes later its streams
	// move back, lo first.
	rowB, err := e.api.Store.RecordingDisk(e.ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := media.WriteMarker(b, media.Marker{Server: e.install, Disk: rowB.UID}); err != nil {
		t.Fatal(err)
	}
	e.setReadOnly(b, false)
	e.probe(10 * time.Second)
	e.probe(10 * time.Second)
	if _, ok := e.problems(admin)["storage.offline:2"]; !ok {
		t.Error("Disk 2 counted as back after two good probes")
	}
	e.probe(10 * time.Second)
	if p := e.problems(admin); len(p) != 0 {
		t.Errorf("problems once Disk 2 is back: %v", p)
	}
	e.pass()
	e.homeIs("cam1_lo", 1, 2, media.MoveError) // not for two minutes
	e.probe(time.Minute)
	e.probe(time.Minute)
	e.pass()
	e.homeIs("cam1_lo", 2, 2, media.MoveBack)
	e.homeIs("cam1_hi", 1, 2, media.MoveError)
	e.probe(2 * time.Minute)
	e.pass()
	e.homeIs("cam1_hi", 2, 2, media.MoveBack)
	if e.recordsInto("cam1_hi") != b || e.recordsInto("cam1_lo") != b {
		t.Fatal("the configuration does not follow the moves back")
	}
	if status, starts, un := e.list(viewer, "cam1_hi"); status != http.StatusOK || strings.Join(starts, ",") != want || un != "" {
		t.Errorf("list once Disk 2 is back: %d %v %q", status, starts, un)
	}

	// 8. Two days on, retention (1 day) deletes the old recordings on
	// both disks.
	e.probe(48 * time.Hour)
	e.upkeep()
	for _, dir := range []string{a, b} {
		if left, _ := filepath.Glob(filepath.Join(dir, "cam1_hi", "*.mp4")); len(left) != 0 {
			t.Errorf("left after retention: %v", left)
		}
	}

	// 9. A restart, with a new media manager and disks on the same store,
	// moves nothing.
	before := e.homes()
	e.start()
	e.pass()
	if after := e.homes(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("homes after a restart:\n%v\nwant\n%v", after, before)
	}
	if e.recordsInto("cam1_hi") != b || e.recordsInto("cam1_lo") != b {
		t.Error("the configuration after a restart")
	}

	// 10. Disk 1 is drained and removed, with the password: its files
	// stay, and its recordings are no longer listed. Added again, it is
	// known by its marker, and its recordings play again.
	now := e.now().Truncate(time.Second)
	e.put(a, "cam1_hi", now.Add(-time.Hour))
	e.upkeep()
	if res, body := doAs(t, e.ts, admin, "PATCH", "/api/v1/recording-disks/1", map[string]any{"mode": "drain"}); res.StatusCode != http.StatusOK {
		t.Fatalf("drain Disk 1: %d %s", res.StatusCode, body)
	}
	if res, body := withPassword(t, e.ts, admin, "DELETE", "/api/v1/recording-disks/1", "", nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("remove Disk 1, which holds recordings, without the password: %d %s", res.StatusCode, body)
	}
	if res, body := withPassword(t, e.ts, admin, "DELETE", "/api/v1/recording-disks/1", password, nil); res.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), `"recordings_bytes":`) {
		t.Fatalf("remove Disk 1: %d %s", res.StatusCode, body)
	}
	if left, _ := filepath.Glob(filepath.Join(a, "cam1_hi", "*.mp4")); len(left) != 1 {
		t.Errorf("files left in Disk 1's folder: %v", left)
	}
	if got := media.ChosenRecordingsDir(e.data); got != b {
		t.Errorf("recordings-folder names %q after Disk 1 was removed, want %q", got, b)
	}
	if status, _, _ := e.list(viewer, "cam1_hi"); status != http.StatusNotFound {
		t.Errorf("list after Disk 1 was removed: %d", status)
	}
	res, body = withPassword(t, e.ts, admin, "POST", "/api/v1/recording-disks", password, map[string]any{"path": a})
	var again DiskJSON
	if res.StatusCode != http.StatusCreated || json.Unmarshal(body, &again) != nil || again.ID != 3 {
		t.Fatalf("add Disk 1's folder again: %d %s", res.StatusCode, body)
	}
	if m, err := media.ReadMarker(a); err != nil || m.Disk != uidA {
		t.Errorf("marker of the folder added again: %+v %v, want disk %s", m, err, uidA)
	}
	if rows, err := e.api.Store.RecordingDisks(e.ctx); err != nil || len(rows) != 2 || rows[1].UID != uidA {
		t.Errorf("disks %+v %v", rows, err)
	}
	if status, starts, _ := e.list(viewer, "cam1_hi"); status != http.StatusOK || len(starts) != 1 {
		t.Errorf("list once Disk 1's folder is added again: %d %v", status, starts)
	}
	actions := diskAuditActions(t, e.api.Store)
	for _, a := range []string{"recording_disk.add", "recording_disk.update", "recording_disk.remove"} {
		if !strings.Contains(actions, a) {
			t.Errorf("audit has no %s:\n%s", a, actions)
		}
	}
}

// A server reinstalled with a new data folder onto the same recordings
// folder (P1): the folder's disk comes up as its Disk 1 with the same
// id, the marker names the new server, the old server's id is taken over
// and audited, and the old recordings are listed.
func TestReinstallSameFolder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rec := filepath.Join(t.TempDir(), "video")
	quiet := slog.New(slog.DiscardHandler)
	cam := func() store.Camera {
		return store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", Streams: []store.Stream{
			{ProfileToken: "p1", Name: "High", Width: 2048, Height: 1536, Encoding: "H264", RTSPURL: "rtsp://10.0.0.5/high"}}}
	}
	server := func() (*store.Store, string) {
		data := t.TempDir()
		st, err := store.Open(data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		c := cam()
		if err := st.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		id, err := store.InstallID(data)
		if err != nil {
			t.Fatal(err)
		}
		cams, _ := st.Cameras(ctx)
		// Started with -recordings naming the folder, as the installer
		// does for a disk of its own.
		disk, err := media.StartRecordingDisks(ctx, st, media.RecordingsInUse{DataDir: data, Dir: rec, Fixed: true, ServerID: id}, cams, quiet)
		if err != nil || disk != 1 {
			t.Fatal(disk, err)
		}
		return st, id
	}

	// The first install makes and marks the folder (install
	// -recordings), and records into it.
	if err := media.MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	old, oldID := server()
	first, err := old.RecordingDisks(ctx)
	if err != nil || len(first) != 1 {
		t.Fatal(first, err)
	}
	e := &e2eDisks{t: t}
	e.put(rec, "cam1_hi", time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC))

	// The second install, with a data folder of its own.
	st, newID := server()
	if newID == oldID {
		t.Fatal("both installs have one id")
	}
	disks, err := st.RecordingDisks(ctx)
	if err != nil || len(disks) != 1 || disks[0].UID != first[0].UID || disks[0].Path != rec || disks[0].Origin != store.DiskFlag {
		t.Fatalf("Disk 1 of the new install: %+v %v, want uid %s", disks, err, first[0].UID)
	}
	if m, err := media.ReadMarker(rec); err != nil || m.Server != newID || m.Disk != first[0].UID {
		t.Errorf("marker %+v %v", m, err)
	}
	if adopted, err := st.AdoptedServers(ctx); err != nil || len(adopted) != 1 || adopted[0] != oldID {
		t.Errorf("adopted %v %v", adopted, err)
	}
	if actions := diskAuditActions(t, st); !strings.Contains(actions, "recording_disk.adopt") {
		t.Errorf("audit:\n%s", actions)
	}

	// Its disk comes up online, and the old recordings are listed.
	d, err := media.NewDisks(ctx, media.DisksConfig{Store: st, DataDir: t.TempDir(), InUse: rec, Fixed: true, ServerID: newID, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	cams, _ := st.Cameras(ctx)
	d.SetCameras(cams)
	d.Start(ctx)
	if ds := d.DiskStatuses(); len(ds) != 1 || ds[0].ID != 1 || ds[0].State != media.DiskOK {
		t.Fatalf("statuses %+v", ds)
	}
	rs, err := recordings.New(recordings.Config{Folders: d.Lookup, Authorize: func(context.Context, recordings.AuthRequest) error { return nil }, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	got, err := rs.List(ctx, "cam1_hi", &from, nil)
	if err != nil || len(got.Spans) != 1 || !got.Spans[0].Start.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) || len(got.Unavailable) != 0 {
		t.Errorf("list: %+v %v", got, err)
	}
}

// diskAuditActions is the audit log's recording_disk entries, as
// "action target" lines.
func diskAuditActions(t *testing.T, s *store.Store) string {
	t.Helper()
	entries, _, err := s.AuditEntries(context.Background(), store.AuditFilter{Action: "recording_disk."})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Action+" "+e.Target)
	}
	return strings.Join(out, "\n")
}
