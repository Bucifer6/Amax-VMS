package media

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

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
	cfg, err := RenderConfig(Settings{DataDir: "/var/amax", CertFile: "/var/amax/server.crt", KeyFile: "/var/amax/server.key"}, "viewer", "vpass", cams())
	if err != nil {
		t.Fatal(err)
	}
	s := string(cfg)
	for _, want := range []string{
		`source: "rtsp://admin:p%40ss%3Aw%2Frd@10.0.0.5:554/high"`, // credentials escaped
		`cam1_lo:`, `cam2_hi:`,
		`rtspEncryption: "strict"`, `webrtcEncryption: true`, `hlsEncryption: true`, `playbackEncryption: true`,
		`recordDeleteAfter: 720h`, `"/var/amax/recordings/%path/%Y-%m-%d_%H-%M-%S-%f"`,
		`apiAddress: "127.0.0.1:9997"`, `rtmp: false`, `srt: false`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("config is missing %s", want)
		}
	}
	if strings.Contains(s, "cam3") {
		t.Error("camera without streams should be skipped")
	}
	if strings.Contains(s, "action: publish") {
		t.Error("nobody should be allowed to publish")
	}
}

func TestRenderConfigRejectsOddScheme(t *testing.T) {
	c := []store.Camera{{ID: 9, Streams: []store.Stream{{RTSPURL: "http://10.0.0.9/stream"}}}}
	if _, err := RenderConfig(Settings{}, "v", "p", c); err == nil {
		t.Error("expected error for non-RTSP stream URL")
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
	user, pass := m.Viewer()
	m2, _ := NewManager(Settings{DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if u2, p2 := m2.Viewer(); u2 != user || p2 != pass || len(pass) < 32 {
		t.Error("viewer credentials should persist across restarts")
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
