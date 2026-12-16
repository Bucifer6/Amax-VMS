package media

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func cams() []store.Camera {
	return []store.Camera{
		{ID: 1, Username: "admin", Password: "p@ss:w/rd", Streams: []store.Stream{
			{Name: "Low", Width: 640, Height: 360, RTSPURL: "rtsp://10.0.0.5:554/low"},
			{Name: "High", Width: 3840, Height: 2160, RTSPURL: "rtsp://10.0.0.5:554/high"},
			{Name: "Mid", Width: 1280, Height: 720, RTSPURL: "rtsp://10.0.0.5:554/mid"},
		}},
		{ID: 2, Streams: []store.Stream{{Width: 2048, Height: 1536, RTSPURL: "rtsp://10.0.0.6/defaultPrimary"}}},
		{ID: 3}, // no streams: skipped
	}
}

func TestSelectStreams(t *testing.T) {
	sel := SelectStreams(cams()[0])
	if sel["hi"].Name != "High" || sel["lo"].Name != "Low" {
		t.Errorf("got hi=%q lo=%q", sel["hi"].Name, sel["lo"].Name)
	}
	if sel := SelectStreams(cams()[1]); len(sel) != 1 {
		t.Errorf("single-stream camera should only have hi, got %v", sel)
	}
	paths := Paths(cams())
	if len(paths) != 3 || paths[0].Path != "cam1_hi" || paths[1].Path != "cam1_lo" || paths[2].Path != "cam2_hi" {
		t.Errorf("paths = %+v", paths)
	}
}

func TestRenderConfig(t *testing.T) {
	cfg, skipped := RenderConfig(Settings{DataDir: "/var/amax", CertFile: "/var/amax/server.crt", KeyFile: "/var/amax/server.key", AuthURL: "http://127.0.0.1:7444/media-auth"}, cams(), nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	s := string(cfg)
	for _, want := range []string{
		`source: "rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/high"`, // credentials escaped
		`cam1_lo:`, `cam2_hi:`,
		`rtspEncryption: "strict"`, `webrtcEncryption: true`, `hlsEncryption: true`,
		"\nplayback: false\n", // the server serves recorded video itself (package recordings)
		`recordDeleteAfter: 0s`, `"/var/amax/recordings/%path/%Y-%m-%d_%H-%M-%S-%f%z"`,
		`apiAddress: "127.0.0.1:9997"`, `rtmp: false`, `srt: false`, `moq: false`,
		`authMethod: http`, `authHTTPAddress: "http://127.0.0.1:7444/media-auth"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("config is missing %s", want)
		}
	}
	if strings.Contains(s, "cam3") {
		t.Error("camera without streams should be skipped")
	}
	if strings.Contains(s, "authInternalUsers") {
		t.Error("internal users should not be configured")
	}
	// MediaMTX must not listen on the playback port, which is the server's.
	for _, gone := range []string{"playbackAddress", "playbackEncryption", "playbackServerKey", "playbackServerCert", "playback: true"} {
		if strings.Contains(s, gone) {
			t.Errorf("config still has %s", gone)
		}
	}
}

// One camera whose stream address MediaMTX can't use used to fail the
// whole file, so Sync wrote nothing: new cameras were never pulled,
// removed ones stayed, and schedules stopped working for every camera.
// Now that camera alone is left out, and said why.
func TestRenderConfigSkipsAnUnusableStream(t *testing.T) {
	c := append(cams(), store.Camera{ID: 9, Streams: []store.Stream{{RTSPURL: "http://10.0.0.9/stream"}}},
		store.Camera{ID: 10, Streams: []store.Stream{{RTSPURL: "rtsp://%zz"}}})
	cfg, skipped := RenderConfig(Settings{}, c, nil)
	if len(skipped) != 2 || !strings.Contains(skipped[9], "rtsp://") || skipped[10] == "" {
		t.Fatalf("skipped = %v", skipped)
	}
	for _, want := range []string{"cam1_hi:", "cam1_lo:", "cam2_hi:"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("%s missing:\n%s", want, cfg)
		}
	}
	if strings.Contains(string(cfg), "cam9_") || strings.Contains(string(cfg), "cam10_") {
		t.Errorf("unusable cameras written:\n%s", cfg)
	}

	m, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(c); err != nil {
		t.Fatalf("Sync failed for every camera: %v", err)
	}
	if got := m.Skipped(); len(got) != 2 || got[9] == "" {
		t.Errorf("Skipped = %v", got)
	}
	if err := CheckStreamURL("rtsps://10.0.0.1:322/a"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"http://10.0.0.1/a", "rtsp:///a", "", "rtsp://%zz"} {
		if CheckStreamURL(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A recordings disk of its own that drops out at runtime (a USB, iSCSI
// or network disk unmounting) was noticed only at start, so MediaMTX
// recorded on into the empty mount point and filled the system disk.
// Now the marker is checked, recording stops while it is missing and
// starts again when it is back.
func TestRecordingStopsWhileTheRecordingsDiskIsGone(t *testing.T) {
	data, rec := t.TempDir(), filepath.Join(t.TempDir(), "video")
	if err := MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: data, RecordingsDir: rec}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(cams()); err != nil {
		t.Fatal(err)
	}
	config := func() string {
		b, _ := os.ReadFile(m.ConfigPath())
		return string(b)
	}
	if !m.CheckRecordingsDisk() || !strings.Contains(config(), "record: true") || !m.RecordingsOffline().IsZero() {
		t.Fatal("not recording with the disk there")
	}
	if err := os.Remove(filepath.Join(rec, RecordingsMarker)); err != nil {
		t.Fatal(err)
	}
	if m.CheckRecordingsDisk() {
		t.Fatal("a disk without its marker counted as connected")
	}
	if strings.Contains(config(), "record: true") || m.RecordingsOffline().IsZero() {
		t.Fatalf("still recording with the disk gone:\n%s", config())
	}
	// Folders are not made where the disk mounts.
	os.RemoveAll(filepath.Join(rec, "cam1_hi"))
	m.Sync(append(cams(), store.Camera{ID: 5, Streams: []store.Stream{{RTSPURL: "rtsp://10.0.0.8/a"}}}))
	if _, err := os.Stat(filepath.Join(rec, "cam5_hi")); err == nil {
		t.Error("a recording folder was made on the missing disk")
	}
	// The storage guard leaves what is mounted there alone.
	m.guard(context.Background(), 1<<62, func(context.Context) (Retention, error) {
		t.Error("the storage guard ran with the disk gone")
		return Retention{}, nil
	}, nil)

	if err := os.WriteFile(filepath.Join(rec, RecordingsMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !m.CheckRecordingsDisk() || !strings.Contains(config(), "record: true") || !m.RecordingsOffline().IsZero() {
		t.Fatal("not recording again once the disk is back")
	}

	// Recordings on the data disk have no marker to miss.
	plain, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if !plain.CheckRecordingsDisk() {
		t.Error("recordings in the data folder counted as a missing disk")
	}
}

type fakeRecordLog struct {
	added [][3]any
	ended []int64
}

func (f *fakeRecordLog) AddRecordingWindow(_ context.Context, cam int64, from, until time.Time) error {
	f.added = append(f.added, [3]any{cam, from, until})
	return nil
}

func (f *fakeRecordLog) EndRecordingWindows(_ context.Context, cam int64, _ time.Time) error {
	f.ended = append(f.ended, cam)
	return nil
}

// Recording on demand is noted, so the sweep keeps it on cameras that
// record on motion and a restart carries it on.
func TestRecordForIsNotedAndResumed(t *testing.T) {
	m, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	log := &fakeRecordLog{}
	m.SetRecordLog(log)
	list := cams()
	for i := range list {
		list[i].RecordingOff = true
	}
	m.Sync(list)
	m.RecordFor(1, 10*time.Minute)
	m.StopRecordingFor(1)
	m.StopRecordingFor(2) // not recording: nothing to note
	if len(log.added) != 1 || log.added[0][0] != int64(1) || log.added[0][2].(time.Time).Sub(log.added[0][1].(time.Time)) != 10*time.Minute {
		t.Errorf("added = %v", log.added)
	}
	if len(log.ended) != 1 || log.ended[0] != 1 {
		t.Errorf("ended = %v", log.ended)
	}

	after, _ := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	after.Resume(map[int64]time.Time{1: time.Now().Add(time.Hour), 2: time.Now().Add(-time.Minute)})
	after.Sync(list)
	b, _ := os.ReadFile(after.ConfigPath())
	if got := after.RecordingUntil(); len(got) != 1 || strings.Count(string(b), "record: true") != 2 {
		t.Errorf("after a restart: %v\n%s", got, b)
	}
}

// A MediaMTX output line longer than the scanner's buffer stopped the
// reading, after which MediaMTX blocked on a full pipe and live video
// and recording stalled. Now every byte is read.
func TestLogLinesReadsPastALongLine(t *testing.T) {
	r, w := io.Pipe()
	done := make(chan []string)
	go func() {
		var lines []string
		logLines(r, func(l string) { lines = append(lines, l) }, slog.New(slog.DiscardHandler))
		done <- lines
	}()
	go func() {
		w.Write([]byte("first\n" + strings.Repeat("x", 2*maxLogLine) + "\n"))
		w.Write([]byte("after the long line\n"))
		w.Close()
	}()
	select {
	case lines := <-done:
		if len(lines) == 0 || lines[0] != "first" {
			t.Errorf("lines = %d", len(lines))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the output stopped being read after a long line")
	}
}

func TestManagerSyncWritesOnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(Settings{DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(cams()); err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(m.ConfigPath())
	if st1.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("config holds camera passwords but is readable by others: %v", st1.Mode())
	}
	if err := m.Sync(cams()); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(m.ConfigPath())
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("unchanged camera list rewrote the config")
	}
}

func TestRedact(t *testing.T) {
	in := `[path cam1_hi] [RTSP source] started; source=rtsp://admin:secret@10.0.0.5:554/high and rtsps://u:p@h/x`
	out := redact(in)
	if strings.Contains(out, "secret") || strings.Contains(out, "u:p@") {
		t.Errorf("credentials not redacted: %s", out)
	}
	if !strings.Contains(out, "rtsp://***@10.0.0.5:554/high") {
		t.Errorf("unexpected redaction: %s", out)
	}
}

func TestSelectStreamsForLiveVideo(t *testing.T) {
	axis := store.Camera{ID: 4, Streams: []store.Stream{
		{Name: "4K", Encoding: "H265", Width: 3840, Height: 2160, RTSPURL: "rtsp://a/1"},
		{Name: "1080", Encoding: "H264", Width: 1920, Height: 1080, RTSPURL: "rtsp://a/2"},
		{Name: "Small", Encoding: "H264", Width: 640, Height: 360, RTSPURL: "rtsp://a/3"},
	}}
	sel := SelectStreams(axis)
	if sel["hi"].Name != "4K" || sel["lo"].Name != "Small" || sel["web"].Name != "1080" {
		t.Errorf("axis: %+v", sel)
	}
	// Only the small stream is H.264: clients use lo, so no web path.
	two := store.Camera{ID: 5, Streams: []store.Stream{
		{Name: "4K", Encoding: "H265", Width: 3840, Height: 2160, RTSPURL: "rtsp://b/1"},
		{Name: "Small", Encoding: "H264", Width: 640, Height: 360, RTSPURL: "rtsp://b/2"},
	}}
	if _, ok := SelectStreams(two)["web"]; ok {
		t.Error("two-stream camera should have no web path")
	}
	// Motion JPEG is skipped while there is anything else.
	avigilon := store.Camera{ID: 6, Streams: []store.Stream{
		{Name: "MJPEG", Encoding: "JPEG", Width: 2048, Height: 1536, RTSPURL: "rtsp://c/1"},
		{Name: "Primary", Encoding: "H264", Width: 2048, Height: 1536, RTSPURL: "rtsp://c/2"},
		{Name: "Secondary", Encoding: "H264", Width: 512, Height: 384, RTSPURL: "rtsp://c/3"},
	}}
	sel = SelectStreams(avigilon)
	if sel["hi"].Name != "Primary" || sel["lo"].Name != "Secondary" || len(sel) != 2 {
		t.Errorf("avigilon: %+v", sel)
	}

	cfg, skipped := RenderConfig(Settings{DataDir: "/d", CertFile: "/c", KeyFile: "/k", AuthURL: "http://x"}, []store.Camera{axis}, nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	s := string(cfg)
	i := strings.Index(s, "cam4_web:")
	if i < 0 || !strings.Contains(s[i:], "sourceOnDemand: true\n    record: false") {
		t.Errorf("web path should be on demand and not recorded:\n%s", s)
	}
	paths := Paths([]store.Camera{axis})
	if len(paths) != 3 || paths[2].Role != "web" || paths[2].Encoding != "H264" {
		t.Errorf("paths = %+v", paths)
	}
}

func TestRenderConfigRecordSchedule(t *testing.T) {
	defer func(c func() time.Time) { clock = c }(clock)
	cam := []store.Camera{{ID: 4, Streams: []store.Stream{{Width: 1920, Height: 1080, RTSPURL: "rtsp://10.0.0.7/main"}},
		RecordSchedule: &store.RuleSchedule{From: "18:00", To: "06:00"}}}
	recording := func(at string) bool {
		clock = func() time.Time { tm, _ := time.Parse("15:04", at); return tm }
		cfg, skipped := RenderConfig(Settings{}, cam, nil)
		if len(skipped) > 0 {
			t.Fatal(skipped)
		}
		return strings.Contains(string(cfg), "cam4_hi:\n    source: \"rtsp://10.0.0.7/main\"\n    sourceOnDemand: false\n    record: true")
	}
	if !recording("23:00") || !recording("05:59") || recording("12:00") {
		t.Error("schedule not applied")
	}
	cam[0].RecordingOff = true
	if recording("23:00") {
		t.Error("recording off wins over the schedule")
	}
}

func TestRenderConfigICEServers(t *testing.T) {
	set := Settings{DataDir: "/data", AuthURL: "http://127.0.0.1:1/media-auth"}
	cfg, skipped := RenderConfig(set, nil, nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	if strings.Contains(string(cfg), "webrtcICEServers2") {
		t.Error("ICE servers without a relay")
	}
	set.ICEServers = []string{"stun:relay.example.com:3478"}
	cfg, _ = RenderConfig(set, nil, nil)
	if !strings.Contains(string(cfg), "webrtcICEServers2:\n  - url: \"stun:relay.example.com:3478\"\n") {
		t.Errorf("config:\n%s", cfg)
	}
}

func TestSyncRewritesChangesMediaMTXWouldMiss(t *testing.T) {
	old := reloadGap
	reloadGap = 100 * time.Millisecond
	t.Cleanup(func() { reloadGap = old })
	m, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	cam := func(id int64) store.Camera {
		return store.Camera{ID: id, Username: "u", Password: "p", Streams: []store.Stream{{Name: "Main", Width: 1920, Height: 1080, RTSPURL: "rtsp://10.0.0.1/a"}}}
	}
	if err := m.Sync([]store.Camera{cam(1)}); err != nil {
		t.Fatal(err)
	}
	// A second camera straight after: written now, and again after the
	// gap. Counted, not timed by file dates, which a slow machine blurs.
	if err := m.Sync([]store.Camera{cam(1), cam(2)}); err != nil {
		t.Fatal(err)
	}
	writes := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.writes
	}
	if n := writes(); n != 2 {
		t.Fatalf("%d writes after two changes, want 2", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for writes() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := writes(); n != 3 {
		t.Errorf("a change right after another was not written again after the reload gap (%d writes)", n)
	}
	b, _ := os.ReadFile(m.ConfigPath())
	if !strings.Contains(string(b), "cam2_") {
		t.Error("second camera missing")
	}
}

func TestRecordForSwitchesRecordingOn(t *testing.T) {
	m, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	list := cams()
	for i := range list {
		list[i].RecordingOff = true
	}
	if err := m.Sync(list); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.ConfigPath())
	if strings.Contains(string(b), "record: true") {
		t.Fatal("recording on although switched off")
	}
	if err := m.RecordFor(list[0].ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(m.ConfigPath())
	if !strings.Contains(string(b), "record: true") || !strings.Contains(string(b), "record: false") {
		t.Fatalf("want only the first camera recording:\n%s", b)
	}
	m.mu.Lock()
	m.extra[list[0].ID] = time.Now().Add(-time.Second)
	m.mu.Unlock()
	m.Sync(list)
	b, _ = os.ReadFile(m.ConfigPath())
	if strings.Contains(string(b), "record: true") {
		t.Fatal("recording still on after its time")
	}
}

func TestStopRecordingForEndsItAtOnce(t *testing.T) {
	m, err := NewManager(Settings{DataDir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	list := cams()
	for i := range list {
		list[i].RecordingOff = true
	}
	if err := m.Sync(list); err != nil {
		t.Fatal(err)
	}
	if err := m.RecordFor(list[0].ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := m.RecordingUntil(); len(got) != 1 || time.Until(got[list[0].ID]) < 59*time.Minute {
		t.Fatalf("RecordingUntil = %v", got)
	}
	if err := m.StopRecordingFor(list[0].ID); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.ConfigPath())
	if strings.Contains(string(b), "record: true") {
		t.Fatal("recording still on after stop")
	}
	if len(m.RecordingUntil()) != 0 {
		t.Fatal("still listed after stop")
	}
}

func TestRenderConfigPinsRTSPSAndCapsReaders(t *testing.T) {
	c := []store.Camera{{ID: 7, Username: "root", Password: "pw", Streams: []store.Stream{
		{Width: 3840, Height: 2160, RTSPURL: "rtsps://10.0.0.7:322/axis-media/media.amp", TLSFingerprint: "ab12"},
		{Width: 640, Height: 360, RTSPURL: "rtsp://10.0.0.7/low", TLSFingerprint: "ignored"},
	}}}
	cfg, skipped := RenderConfig(Settings{DataDir: "/d", MaxReaders: 25}, c, nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	s := string(cfg)
	if !strings.Contains(s, `source: "rtsps://root:pw@10.0.0.7:322/axis-media/media.amp"`+"\n"+`    sourceFingerprint: "ab12"`) {
		t.Errorf("rtsps source not pinned:\n%s", s)
	}
	if strings.Count(s, "sourceFingerprint") != 1 {
		t.Error("a plain rtsp source got a fingerprint")
	}
	if !strings.Contains(s, "  maxReaders: 25") {
		t.Error("maxReaders missing")
	}
	cfg, _ = RenderConfig(Settings{DataDir: "/d"}, c, nil)
	if strings.Contains(string(cfg), "maxReaders") {
		t.Error("maxReaders written without a limit")
	}
}

func TestRenderConfigRecordStreams(t *testing.T) {
	two := []store.Stream{
		{Width: 1920, Height: 1080, RTSPURL: "rtsp://10.0.0.7/main"},
		{Width: 640, Height: 360, RTSPURL: "rtsp://10.0.0.7/sub"},
	}
	for _, tc := range []struct {
		mode   string
		hi, lo bool
	}{{"", true, true}, {"hi", true, false}} {
		cfg, skipped := RenderConfig(Settings{}, []store.Camera{{ID: 4, Streams: two, RecordStreams: tc.mode}}, nil)
		if len(skipped) > 0 {
			t.Fatal(skipped)
		}
		s := string(cfg)
		hi := strings.Contains(s, "cam4_hi:\n    source: \"rtsp://10.0.0.7/main\"\n    sourceOnDemand: false\n    record: true")
		lo := strings.Contains(s, "cam4_lo:\n    source: \"rtsp://10.0.0.7/sub\"\n    sourceOnDemand: false\n    record: true")
		if hi != tc.hi || lo != tc.lo {
			t.Errorf("record_streams %q: hi %t lo %t, want %t %t", tc.mode, hi, lo, tc.hi, tc.lo)
		}
		if !strings.Contains(s, "cam4_lo:\n    source:") {
			t.Errorf("record_streams %q: low stream no longer pulled for live video", tc.mode)
		}
	}
	paths := Paths([]store.Camera{{ID: 4, Streams: two, RecordStreams: "hi"}})
	if len(paths) != 2 || !paths[0].Recorded || paths[1].Recorded {
		t.Errorf("paths %+v", paths)
	}
}

// The manager counts the times MediaMTX stopped, so the health page can
// tell a media server that keeps crashing from one that runs.
func TestManagerCountsMediaMTXStopping(t *testing.T) {
	bin, err := exec.LookPath("false")
	if err != nil {
		t.Skip("no false command here")
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), Binary: bin}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Process(); p.Running || p.Restarts != 0 || !p.Since.IsZero() {
		t.Fatalf("before Run: %+v", p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Millisecond)
	defer cancel()
	m.Run(ctx) // false stops at once; Run starts it again after a second
	p := m.Process()
	if p.Running || p.Restarts != 2 || p.Since.IsZero() || p.LastExit.IsZero() || !strings.Contains(p.LastError, "exit status 1") {
		t.Fatalf("after Run: %+v", p)
	}

	// Stops older than the window no longer count.
	m.exited(time.Now().Add(-RestartWindow-time.Minute), nil)
	m.exited(time.Now(), nil)
	if p := m.Process(); p.Restarts != 3 || p.LastError != "it stopped by itself" {
		t.Fatalf("window: %+v", p)
	}
}

// With recording disks, each recorded stream records into its disk's
// folder; one no disk can take records nowhere (section 7.1).
func TestRenderConfigHomes(t *testing.T) {
	video2, unc := "/mnt/video2", "/mnt/nas/video"
	wantUNC := "/mnt/nas/video"
	if runtime.GOOS == "windows" {
		video2, unc, wantUNC = `D:\video2`, `\\nas\video`, "//nas/video"
	}
	set := Settings{DataDir: "/var/amax", RecordingsDir: "/srv/old", AuthURL: "http://127.0.0.1:7444/media-auth"}
	cs := append(cams(), store.Camera{ID: 4, Streams: []store.Stream{{Width: 1920, Height: 1080, RTSPURL: "rtsp://10.0.0.7/main"}}})
	cfg, _ := RenderConfig(set, cs, map[string]string{"cam1_hi": video2, "cam2_hi": unc})
	s := string(cfg)
	want := func(block string) {
		t.Helper()
		if !strings.Contains(s, block) {
			t.Errorf("config is missing:\n%s\nconfig:\n%s", block, s)
		}
	}
	// The default is never used by a recorded stream; it is the data
	// folder's, not the old folder's.
	want(`  recordPath: "` + filepath.ToSlash(filepath.Join("/var/amax", "recordings")) + `/%path/%Y-%m-%d_%H-%M-%S-%f%z"`)
	if strings.Contains(s, "/srv/old") {
		t.Error("the old folder is still in the configuration")
	}
	want("  cam1_hi:\n    source: \"rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/high\"\n    sourceOnDemand: false\n    record: true\n    recordPath: \"" +
		filepath.ToSlash(video2) + "/%path/%Y-%m-%d_%H-%M-%S-%f%z\"\n")
	want("  cam1_lo:\n    source: \"rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/low\"\n    sourceOnDemand: false\n    # no recording disk can take this stream\n    record: false\n")
	want("  cam2_hi:\n    source: \"rtsp://10.0.0.6/defaultPrimary\"\n    sourceOnDemand: false\n    record: true\n    recordPath: \"" + wantUNC + "/%path/%Y-%m-%d_%H-%M-%S-%f%z\"\n")
	want("  cam4_hi:\n    source: \"rtsp://10.0.0.7/main\"\n    sourceOnDemand: false\n    # no recording disk can take this stream\n    record: false\n")

	// A camera switched to record only its main stream: its lo stream
	// still has a home until the planner's next pass, but records nothing.
	cs[0].RecordStreams = "hi"
	cfg, _ = RenderConfig(set, cs, map[string]string{"cam1_hi": video2, "cam1_lo": video2})
	s = string(cfg)
	want("  cam1_hi:\n    source: \"rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/high\"\n    sourceOnDemand: false\n    record: true\n")
	want("  cam1_lo:\n    source: \"rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/low\"\n    sourceOnDemand: false\n    record: false\n")
	cs[0].RecordStreams = ""

	// Nil: every stream into the folder in use, as before.
	cfg, _ = RenderConfig(set, cs, nil)
	s = string(cfg)
	want(`  recordPath: "/srv/old/%path/%Y-%m-%d_%H-%M-%S-%f%z"`)
	want("  cam1_lo:\n    source: \"rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/low\"\n    sourceOnDemand: false\n    record: true\n")
}
