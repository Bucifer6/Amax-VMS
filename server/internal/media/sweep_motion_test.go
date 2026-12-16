package media

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestApplyRetentionOnMotion(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	write := func(cam string, start time.Time) string {
		p := filepath.Join(dir, cam, start.Format("2006-01-02_15-04-05")+"-000000.mp4")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		end := start.Add(time.Minute)
		if err := os.Chtimes(p, end, end); err != nil {
			t.Fatal(err)
		}
		return p
	}
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	// Camera 1 records on motion since 3 hours ago; motion 30 to 29
	// minutes ago; a person 20 minutes ago.
	files := map[string]bool{
		write("cam1_hi", at(-200)): true,  // before it recorded on motion
		write("cam1_hi", at(-40)):  false, // nothing
		write("cam1_hi", at(-31)):  true,  // the pre-event buffer reaches it
		write("cam1_hi", at(-30)):  true,  // motion
		write("cam1_hi", at(-29)):  true,  // post-event buffer
		write("cam1_lo", at(-25)):  false,
		write("cam1_lo", at(-21)):  true, // person
		write("cam1_hi", at(-2)):   true, // too recent to judge
		write("cam2_hi", at(-30)):  true, // camera 2 detections only: motion does not count
		write("cam2_hi", at(-21)):  true,
		write("cam2_hi", at(-40)):  false,
		write("cam3_hi", at(-40)):  true, // continuous
	}
	r := Retention{
		OnEvents: map[int64]EventKeep{
			1: {Pre: 10 * time.Second, Post: 30 * time.Second, Since: at(-180)},
			2: {Pre: 10 * time.Second, Post: 30 * time.Second, Since: at(-180), SkipMotion: true},
		},
		Spans: map[int64][]store.EventSpan{
			1: {{Kind: "motion", Start: at(-30).Add(5 * time.Second), End: at(-29).Add(15 * time.Second)}, {Kind: "person", Start: at(-20), End: at(-20)}},
			2: {{Kind: "motion", Start: at(-30).Add(5 * time.Second), End: at(-29).Add(15 * time.Second)}, {Kind: "person", Start: at(-20), End: at(-20)}},
		},
		SpansFrom: at(-360),
	}
	// Camera 2's segment 30 minutes ago holds only motion; it goes.
	for p := range files {
		if strings.Contains(p, "cam2_hi") && strings.Contains(p, at(-30).Format("15-04-05")) {
			files[p] = false
		}
	}
	if _, err := ApplyRetention(dir, r, now); err != nil {
		t.Fatal(err)
	}
	for p, want := range files {
		_, err := os.Stat(p)
		if (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", p, err == nil, want)
		}
	}
}

func TestRenderConfigShortSegmentsOnMotion(t *testing.T) {
	cams := []store.Camera{
		{ID: 1, RecordMode: store.RecordMotion, Streams: []store.Stream{{Width: 1920, Height: 1080, Encoding: "H264", RTSPURL: "rtsp://10.0.0.5/a"}}},
		{ID: 2, Streams: []store.Stream{{Width: 1920, Height: 1080, Encoding: "H264", RTSPURL: "rtsp://10.0.0.6/a"}}},
	}
	b, skipped := RenderConfig(Settings{DataDir: t.TempDir()}, cams, nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	s := string(b)
	one := s[strings.Index(s, "cam1_hi:"):strings.Index(s, "cam2_hi:")]
	if !strings.Contains(one, "recordSegmentDuration: 1m") {
		t.Errorf("camera 1 has no short segments:\n%s", one)
	}
	if strings.Count(s, "recordSegmentDuration: 1m") != 1 {
		t.Errorf("short segments on the continuous camera too:\n%s", s)
	}
}

// Recording an operator or a rule asked for (Record now, a rule's record
// action) only switched recording on, which a camera that records on
// motion already had, so the sweep deleted it when no alarm overlapped
// it. Now the stretches asked for are kept like events.
func TestApplyRetentionKeepsRecordingAskedFor(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	write := func(start time.Time) string {
		p := filepath.Join(dir, "cam1_hi", start.Format("2006-01-02_15-04-05")+"-000000.mp4")
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		end := start.Add(time.Minute)
		os.Chtimes(p, end, end)
		return p
	}
	files := map[string]bool{
		write(at(-40)): false, // before it was asked for
		write(at(-30)): true,  // Record now, 10 minutes
		write(at(-25)): true,
		write(at(-21)): true,
		write(at(-15)): false, // after
	}
	r := Retention{
		OnEvents:  map[int64]EventKeep{1: {Pre: 10 * time.Second, Post: 30 * time.Second, Since: at(-180)}},
		SpansFrom: at(-360),
		Forced:    map[int64][][2]time.Time{1: {{at(-30), at(-20)}}},
	}
	if _, err := ApplyRetention(dir, r, now); err != nil {
		t.Fatal(err)
	}
	for p, want := range files {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", filepath.Base(p), err == nil, want)
		}
	}

	// A camera that keeps only events after some days keeps it too.
	old := write(now.Add(-10 * 24 * time.Hour))
	r = Retention{KeepAllDays: map[int64]int{1: 7},
		Forced: map[int64][][2]time.Time{1: {{now.Add(-10 * 24 * time.Hour), now.Add(-10*24*time.Hour + 10*time.Minute)}}}}
	ApplyRetention(dir, r, now)
	if _, err := os.Stat(old); err != nil {
		t.Error("recording asked for was deleted after the keep-all days")
	}
}

// Retention goes by the wall clock, so a bad time server setting the
// date a year ahead made every recording look a year old and the next
// sweep deleted them all. Now a forward jump pauses deleting until the
// clock is set back or the server restarts.
func TestRetentionPausesWhenTheClockJumps(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordingsMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), RecordingsDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Round(0)
	start := now.Add(-5 * 24 * time.Hour)
	p := filepath.Join(dir, "cam1_hi", start.Format("2006-01-02_15-04-05")+"-000000.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("x"), 0o600)
	os.Chtimes(p, start.Add(time.Minute), start.Add(time.Minute))
	policy := func(context.Context) (Retention, error) { return Retention{DefaultDays: 30}, nil }
	kept := func() bool { _, err := os.Stat(p); return err == nil }

	// The server has been up past the first minutes, when a jump is the
	// clock being set.
	up := clockGrace
	m.sweep(context.Background(), policy, now, up)
	if !kept() || m.RetentionPaused().Paused {
		t.Fatal("deleted, or paused, with the clock right")
	}
	// Five minutes later the clock says a year on.
	m.sweep(context.Background(), policy, now.AddDate(1, 0, 0), up+5*time.Minute)
	jump := m.RetentionPaused()
	if !kept() || !jump.Paused || jump.By < 360*24*time.Hour || jump.Since.IsZero() {
		t.Fatalf("after the clock jumped: kept %v, %+v", kept(), jump)
	}
	m.sweep(context.Background(), policy, now.AddDate(1, 0, 0).Add(5*time.Minute), up+10*time.Minute)
	if !kept() || !m.RetentionPaused().Paused {
		t.Fatal("deleting resumed while the clock is still wrong")
	}
	// Set right again: deleting resumes.
	m.sweep(context.Background(), policy, now.Add(15*time.Minute), up+15*time.Minute)
	if m.RetentionPaused().Paused {
		t.Error("still paused once the clock is right")
	}
	// Small corrections are not jumps.
	var c clockWatch
	c.observe(now, up)
	if c.observe(now.Add(5*time.Minute+30*time.Second), up+5*time.Minute) {
		t.Error("a 30-second correction counted as a jump")
	}
}

// An admin who knows the new time is right says so: the jump is
// forgotten and the next sweep deletes old recordings again, without a
// restart. With nothing paused there is nothing to accept.
func TestAcceptClockResumesDeleting(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordingsMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), RecordingsDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if by, ok := m.AcceptClock(); ok || by != 0 {
		t.Fatalf("accepted %v with nothing paused", by)
	}
	now := time.Now().Round(0)
	// Five days old now, a year and five days old at the new time.
	start := now.Add(-5 * 24 * time.Hour)
	p := filepath.Join(dir, "cam1_hi", start.Format("2006-01-02_15-04-05")+"-000000.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("x"), 0o600)
	os.Chtimes(p, start.Add(time.Minute), start.Add(time.Minute))
	policy := func(context.Context) (Retention, error) { return Retention{DefaultDays: 30}, nil }
	kept := func() bool { _, err := os.Stat(p); return err == nil }

	up := clockGrace
	m.sweep(context.Background(), policy, now, up)
	m.sweep(context.Background(), policy, now.AddDate(1, 0, 0), up+5*time.Minute)
	if !kept() || !m.RetentionPaused().Paused {
		t.Fatal("not paused after the clock jumped a year")
	}
	by, ok := m.AcceptClock()
	if !ok || by < 360*24*time.Hour {
		t.Fatalf("accept: %v %v", by, ok)
	}
	if j := m.RetentionPaused(); j.Paused || !j.Since.IsZero() {
		t.Fatalf("still paused after accepting: %+v", j)
	}
	if _, ok := m.AcceptClock(); ok {
		t.Error("accepted twice")
	}
	m.sweep(context.Background(), policy, now.AddDate(1, 0, 0).Add(5*time.Minute), up+10*time.Minute)
	if kept() {
		t.Error("the recording past its retention at the new time was kept")
	}
	if m.RetentionPaused().Paused {
		t.Error("paused again by the jump already accepted")
	}
	// Another jump later on pauses deleting again.
	m.sweep(context.Background(), policy, now.AddDate(2, 0, 0), up+15*time.Minute)
	if !m.RetentionPaused().Paused {
		t.Error("a new jump after accepting didn't pause deleting")
	}
}

// The retention goroutine and the API read and change the clock watch at
// the same time; run with -race.
func TestAcceptClockWhileSweeping(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordingsMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), RecordingsDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	policy := func(context.Context) (Retention, error) { return Retention{DefaultDays: 30}, nil }
	now := time.Now().Round(0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 200 {
			m.sweep(context.Background(), policy, now.AddDate(i%2, 0, 0), clockGrace+time.Duration(i)*time.Minute)
		}
	}()
	for range 200 {
		m.AcceptClock()
	}
	<-done
	m.RetentionPaused()
}

// A computer without a clock battery starts at the time it was shut
// down, and a time server sets it right once the network is up, often
// after the server has started. That is not a jump that pauses deleting
// old recordings until a restart.
func TestRetentionTakesTheClockBeingSetAtStart(t *testing.T) {
	now := time.Now().Round(0)
	var c clockWatch
	c.observe(now.Add(-3*24*time.Hour), 0) // off for three days
	c.observe(now.Add(5*time.Minute), 5*time.Minute)
	if p, by := c.paused(); p {
		t.Fatalf("paused by %v for the clock being set at start", by)
	}
	// Later on, the same jump pauses deleting.
	c.observe(now.Add(clockGrace), clockGrace)
	c.observe(now.Add(3*24*time.Hour+clockGrace+5*time.Minute), clockGrace+5*time.Minute)
	if p, _ := c.paused(); !p {
		t.Error("a three-day jump later on didn't pause deleting")
	}
}

// The clock the jumps are measured against goes on while the computer
// sleeps, as the wall clock does, so waking up is not a jump.
func TestSinceStartCountsSleep(t *testing.T) {
	if _, ok := sinceBoot(); !ok && (runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows") {
		t.Fatal("no clock that goes on while the computer sleeps")
	}
	since := sinceStart()
	time.Sleep(20 * time.Millisecond)
	if d := since(); d < 20*time.Millisecond || d > 5*time.Second {
		t.Errorf("since start %v after 20ms", d)
	}
}
