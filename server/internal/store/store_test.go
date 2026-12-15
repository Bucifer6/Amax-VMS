package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCameraRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cam := &Camera{
		Name: "Front door", DeviceURL: "http://10.0.0.5/onvif/device_service",
		Username: "admin", Password: "s3cret!", Manufacturer: "Avigilon", Model: "3.0C-H3A-BO1-IR",
		Streams: []Stream{
			{ProfileToken: "p1", Name: "High", Encoding: "H264", Width: 2048, Height: 1536, FrameRate: 20, RTSPURL: "rtsp://10.0.0.5/defaultPrimary"},
			{ProfileToken: "p2", Name: "Low", Encoding: "H264", Width: 640, Height: 480, FrameRate: 10, RTSPURL: "rtsp://10.0.0.5/defaultSecondary"},
		},
	}
	if err := s.AddCamera(ctx, cam); err != nil {
		t.Fatal(err)
	}
	if cam.ID == 0 {
		t.Fatal("ID not set")
	}
	if err := s.AddCamera(ctx, &Camera{Name: "dup", DeviceURL: cam.DeviceURL}); err == nil {
		t.Error("expected duplicate device URL to fail")
	}
	s.Close()

	// The password must not be stored in clear text.
	db, _ := os.ReadFile(filepath.Join(dir, "amaxvms.db"))
	wal, _ := os.ReadFile(filepath.Join(dir, "amaxvms.db-wal"))
	if strings.Contains(string(db)+string(wal), "s3cret!") {
		t.Error("password found in clear text in the database")
	}

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Camera(ctx, cam.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Password != "s3cret!" || got.Model != "3.0C-H3A-BO1-IR" || len(got.Streams) != 2 || got.Streams[1].Name != "Low" {
		t.Errorf("got %+v", got)
	}
	all, err := s.Cameras(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("Cameras = %v, %v", all, err)
	}
	if err := s.DeleteCamera(ctx, cam.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Camera(ctx, cam.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
	if err := s.DeleteCamera(ctx, cam.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestCameraGroups(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := &Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := st.AddCamera(ctx, c); err != nil {
		t.Fatal(err)
	}
	g := "  Head office /  Car   park "
	got, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{Group: &g})
	if err != nil || got.Group != "Head office/Car park" || got.Name != "Gate" {
		t.Fatalf("update = %+v, %v", got, err)
	}
	n := " North gate "
	if got, _ = st.UpdateCamera(ctx, c.ID, CameraUpdate{Name: &n}); got.Name != "North gate" || got.Group != "Head office/Car park" {
		t.Fatalf("rename = %+v", got)
	}
	for _, bad := range []string{"a//b", "/a", strings.Repeat("x", 201)} {
		if _, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{Group: &bad}); !errors.Is(err, ErrBadGroup) {
			t.Errorf("group %q: err = %v", bad, err)
		}
	}
	empty := " "
	if _, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{Name: &empty}); !errors.Is(err, ErrBadName) {
		t.Errorf("empty name: %v", err)
	}
	if _, err := st.UpdateCamera(ctx, 99, CameraUpdate{Name: &n}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing camera: %v", err)
	}
	// Reopening keeps the column and the data (the upgrade is idempotent).
	st.Close()
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, _ := st.Camera(ctx, c.ID); got.Group != "Head office/Car park" {
		t.Errorf("after reopen: %+v", got)
	}
}

func TestUpgradeAddsGroupColumn(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Make the database look like v0.4: no grp column.
	if _, err := st.db.Exec(`ALTER TABLE cameras DROP COLUMN grp`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Cameras(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCameraRecordingSettings(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	c := &Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := st.AddCamera(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Camera(ctx, c.ID); got.RecordingOff || got.RetentionDays != 0 {
		t.Fatalf("new camera: %+v", got)
	}
	off, days := true, 7
	got, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{RecordingOff: &off, RetentionDays: &days})
	if err != nil || !got.RecordingOff || got.RetentionDays != 7 || got.Name != "Gate" {
		t.Fatalf("update = %+v, %v", got, err)
	}
	for _, bad := range []int{-1, MaxRetentionDays + 1} {
		if _, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{RetentionDays: &bad}); !errors.Is(err, ErrBadRetention) {
			t.Errorf("%d days: %v", bad, err)
		}
		if _, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{KeepAllDays: &bad}); !errors.Is(err, ErrBadRetention) {
			t.Errorf("keep all %d days: %v", bad, err)
		}
	}
	keep := 2
	if got, err := st.UpdateCamera(ctx, c.ID, CameraUpdate{KeepAllDays: &keep}); err != nil || got.KeepAllDays != 2 || got.RetentionDays != 7 {
		t.Fatalf("keep all = %+v, %v", got, err)
	}

	// The stretches alarms cover, padded; one still going runs to now.
	t0 := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	st.StartAlarm(ctx, c.ID, "person", "Gate", t0)
	st.EndAlarm(ctx, c.ID, "person", "Gate", t0.Add(time.Second))
	st.StartAlarm(ctx, c.ID, "motion", "", t0.Add(time.Minute))
	other := &Camera{Name: "Other", DeviceURL: "http://10.0.0.99/onvif/device_service"}
	if err := st.AddCamera(ctx, other); err != nil {
		t.Fatal(err)
	}
	st.StartAlarm(ctx, other.ID, "person", "", t0)
	ranges, err := st.AlarmRanges(ctx, []int64{c.ID}, time.Time{})
	if err != nil || len(ranges[c.ID]) != 2 || len(ranges) != 1 {
		t.Fatalf("ranges = %v, %v", ranges, err)
	}
	// Only alarms still going at or after since, less the padding.
	if r, _ := st.AlarmRanges(ctx, []int64{c.ID}, t0.Add(time.Second+EventPadding+time.Millisecond)); len(r[c.ID]) != 1 {
		t.Errorf("since after the first alarm: %v", r)
	}
	if r, _ := st.AlarmRanges(ctx, []int64{c.ID}, t0.Add(time.Second+EventPadding)); len(r[c.ID]) != 2 {
		t.Errorf("since at the first alarm's padded end: %v", r)
	}
	r0 := ranges[c.ID][0]
	if !r0[0].Equal(t0.Add(-EventPadding)) || !r0[1].Equal(t0.Add(time.Second+EventPadding)) {
		t.Errorf("ended alarm range %v", r0)
	}
	if r1 := ranges[c.ID][1]; time.Since(r1[1]) > 0 {
		t.Errorf("open alarm should run past now: %v", r1)
	}
}

func TestCameraSecurityAndLimits(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	cam := &Camera{Name: "Gate", DeviceURL: "http://10.0.0.8/onvif/device_service", Streams: []Stream{
		{ProfileToken: "p1", Name: "High", RTSPURL: "rtsp://10.0.0.8/high"},
		{ProfileToken: "p2", Name: "Low", RTSPURL: "rtsp://10.0.0.8/low"},
	}}
	if err := s.AddCamera(ctx, cam); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Camera(ctx, cam.ID)
	if got.Secure != (Encryption{Control: "http", Video: "rtsp"}) {
		t.Errorf("new plain camera: %+v", got.Secure)
	}
	if err := s.SetCameraSecurity(ctx, cam.ID, "https://10.0.0.8/onvif/device_service", "aa", false, []Stream{
		{ProfileToken: "p1", RTSPURL: "rtsps://10.0.0.8:322/high", TLSFingerprint: "bb"},
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Camera(ctx, cam.ID)
	if got.TLSFingerprint != "aa" || got.Streams[0].TLSFingerprint != "bb" || got.Streams[1].RTSPURL != "rtsp://10.0.0.8/low" {
		t.Errorf("after securing: %+v", got)
	}
	if got.Secure != (Encryption{Control: "https", Video: "mixed"}) {
		t.Errorf("secured camera: %+v", got.Secure)
	}

	l, err := s.StreamLimits(ctx)
	if err != nil || l != DefaultStreamLimits {
		t.Errorf("default limits: %+v %v", l, err)
	}
	if err := s.SetStreamLimits(ctx, StreamLimits{MaxOutboundMbps: -1}); err == nil {
		t.Error("negative limit saved")
	}
	want := StreamLimits{MaxOutboundMbps: 300, MaxStreamsPerUser: 16, MaxViewersPerStream: 10}
	if err := s.SetStreamLimits(ctx, want); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.StreamLimits(ctx); l != want {
		t.Errorf("limits %+v, want %+v", l, want)
	}
}

// A data folder copied without secret.key must not quietly get a new
// key: every camera would lose its password and stop recording. A new
// database gets one as before.
func TestOpenRefusesANewKeyBesideAUsedDatabase(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.AddCamera(ctx, &Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", Password: "s3cret!"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.Remove(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("open without the key: %v, want ErrKeyMissing", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a new key was made beside the database")
	}

	// A database with no cameras or users yet is fine.
	fresh := t.TempDir()
	s, err = Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	os.Remove(filepath.Join(fresh, "secret.key"))
	if s, err = Open(fresh); err != nil {
		t.Fatalf("open an unused database without its key: %v", err)
	}
	s.Close()
}

// A camera whose password can't be decrypted is listed and flagged, and
// the others still load: before, one bad row failed the whole list, so
// no camera recorded.
func TestUnreadablePasswordSparesOtherCameras(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	good := &Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", Password: "s3cret!",
		Streams: []Stream{{ProfileToken: "p1", Name: "Main", RTSPURL: "rtsp://10.0.0.5/main"}}}
	bad := &Camera{Name: "Yard", DeviceURL: "http://10.0.0.6/onvif/device_service", Password: "other",
		Streams: []Stream{{ProfileToken: "p1", Name: "Main", RTSPURL: "rtsp://10.0.0.6/main"}, {ProfileToken: "p2", Name: "Sub", RTSPURL: "rtsp://10.0.0.6/sub"}}}
	for _, c := range []*Camera{good, bad} {
		if err := s.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE cameras SET password_enc = 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA' WHERE id = ?`, bad.ID); err != nil {
		t.Fatal(err)
	}
	cams, err := s.Cameras(ctx)
	if err != nil {
		t.Fatalf("one unreadable password failed the list: %v", err)
	}
	if len(cams) != 2 {
		t.Fatalf("got %d cameras", len(cams))
	}
	if cams[0].Password != "s3cret!" || cams[0].PasswordUnreadable || len(cams[0].Streams) != 1 {
		t.Errorf("good camera: %+v", cams[0])
	}
	if cams[1].Password != "" || !cams[1].PasswordUnreadable || len(cams[1].Streams) != 2 || cams[1].Streams[1].Name != "Sub" {
		t.Errorf("unreadable camera: %+v", cams[1])
	}
	// One camera alone gets only its own streams.
	one, err := s.Camera(ctx, good.ID)
	if err != nil || len(one.Streams) != 1 || one.Streams[0].RTSPURL != "rtsp://10.0.0.5/main" {
		t.Errorf("Camera = %+v, %v", one, err)
	}
}

// Cameras load their streams in one query for the whole list rather than
// one per camera, which busy loops called often. Each camera must still
// get only its own streams, in their order, whether the whole list or one
// camera is read.
func TestCamerasLoadTheirOwnStreams(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	want := map[int64][]string{}
	for i := range 12 {
		c := &Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.1.%d/onvif/device_service", i+1)}
		// Every third camera has no streams; the others have one to four.
		for j := range i % 3 * (i%2 + 1) {
			c.Streams = append(c.Streams, Stream{ProfileToken: fmt.Sprintf("c%d-p%d", i, j), Name: fmt.Sprintf("s%d", j), RTSPURL: fmt.Sprintf("rtsp://10.0.1.%d/%d", i+1, j)})
		}
		if err := s.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
		for _, st := range c.Streams {
			want[c.ID] = append(want[c.ID], st.ProfileToken)
		}
	}
	tokens := func(c Camera) []string {
		var out []string
		for _, st := range c.Streams {
			out = append(out, st.ProfileToken)
		}
		return out
	}
	cams, err := s.Cameras(ctx)
	if err != nil || len(cams) != 12 {
		t.Fatalf("Cameras: %d, %v", len(cams), err)
	}
	for _, c := range cams {
		if got := tokens(c); !slices.Equal(got, want[c.ID]) {
			t.Errorf("camera %d in the list has streams %v, want %v", c.ID, got, want[c.ID])
		}
		one, err := s.Camera(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := tokens(one); !slices.Equal(got, want[c.ID]) {
			t.Errorf("camera %d on its own has streams %v, want %v", c.ID, got, want[c.ID])
		}
	}
}

// BenchmarkCameras reads a large site's camera list, as the recorder and
// status loops do.
func BenchmarkCameras(b *testing.B) {
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for i := range 200 {
		c := &Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.%d.%d/onvif/device_service", i/250, i%250+1),
			Streams: []Stream{{ProfileToken: "hi", RTSPURL: "rtsp://x/hi"}, {ProfileToken: "lo", RTSPURL: "rtsp://x/lo"}}}
		if err := s.AddCamera(ctx, c); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for range b.N {
		if _, err := s.Cameras(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
