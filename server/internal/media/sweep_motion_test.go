package media

import (
	"os"
	"path/filepath"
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
	b, err := RenderConfig(Settings{DataDir: t.TempDir()}, cams)
	if err != nil {
		t.Fatal(err)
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
