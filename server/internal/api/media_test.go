package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
)

func TestMediaFollowsCameras(t *testing.T) {
	dir := t.TempDir()
	mgr, err := media.NewManager(media.Settings{DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := newCameraAPI(t)
	s.Media = mgr
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	cfg, err := os.ReadFile(mgr.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "cam1_hi:") || !strings.Contains(string(cfg), "admin:right@10.0.0.5") {
		t.Errorf("media config not updated:\n%s", cfg)
	}

	res, body = do(t, ts, "GET", "/api/v1/media", nil)
	var info struct {
		Available           bool               `json:"available"`
		LiveAvailable       *bool              `json:"live_available"`
		RecordingsAvailable *bool              `json:"recordings_available"`
		PlaybackPort        int                `json:"playback_port"`
		WebRTCPort          int                `json:"webrtc_port"`
		RetentionDays       int                `json:"retention_days"`
		Streams             []media.StreamPath `json:"streams"`
		TimeZone            string             `json:"time_zone"`
		PosixTZ             string             `json:"posix_tz"`
	}
	json.Unmarshal(body, &info)
	if res.StatusCode != http.StatusOK || !info.Available || len(info.Streams) != 1 || info.Streams[0].Path != "cam1_hi" {
		t.Errorf("media info: %d %s", res.StatusCode, body)
	}
	// MediaMTX is installed but not started here, and no recorded-video
	// service was built.
	if info.LiveAvailable == nil || *info.LiveAvailable || info.RecordingsAvailable == nil || *info.RecordingsAvailable ||
		info.PlaybackPort != 9996 || info.WebRTCPort != 8889 || info.RetentionDays != 30 {
		t.Errorf("media info: %s", body)
	}
	// The app reads recorded times on the server's clock.
	if info.TimeZone == "" || info.PosixTZ == "" {
		t.Errorf("media info has no time zone: %s", body)
	}

	do(t, ts, "DELETE", "/api/v1/cameras/1", nil)
	cfg, _ = os.ReadFile(mgr.ConfigPath())
	if strings.Contains(string(cfg), "cam1_hi") {
		t.Error("deleted camera still in media config")
	}
}

func TestMediaGivesTheClocksZone(t *testing.T) {
	dir := t.TempDir()
	mgr, err := media.NewManager(media.Settings{DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := newCameraAPI(t)
	s.Media = mgr
	s.Clocks = &fakeClocks{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	res, body := do(t, ts, "GET", "/api/v1/media", nil)
	var info struct {
		TimeZone string `json:"time_zone"`
		PosixTZ  string `json:"posix_tz"`
	}
	json.Unmarshal(body, &info)
	name, posix := (&fakeClocks{}).ServerZone()
	if res.StatusCode != http.StatusOK || info.TimeZone != name || info.PosixTZ != posix {
		t.Errorf("got %d %s, want %s %s", res.StatusCode, body, name, posix)
	}
}

func TestMediaUnavailable(t *testing.T) {
	ts := newCameraServer(t)
	res, body := do(t, ts, "GET", "/api/v1/media", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"available":false`) ||
		!strings.Contains(string(body), `"live_available":false`) || !strings.Contains(string(body), `"recordings_available":false`) ||
		!strings.Contains(string(body), `"playback_port":9996`) || !strings.Contains(string(body), `"streams":[]`) {
		t.Errorf("got %d %s", res.StatusCode, body)
	}
}

// Without MediaMTX the server still serves recorded video itself (build
// step 3c of docs/product/recording-disks-design.md): GET /api/v1/media
// gives the streams, the playback port and whether recordings can be
// played, live video is off, and recorded video learns of new cameras.
func TestMediaWithoutMediaMTX(t *testing.T) {
	s := newCameraAPI(t)
	folder := media.NewRecordingsFolder(t.TempDir(), 1)
	s.CamerasChanged = folder.SetCameras
	s.PlaybackPort = 19996
	rs, err := recordings.New(recordings.Config{Folders: folder.Lookup, Authorize: s.AllowVideo, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	s.Recordings = rs
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	type mediaInfo struct {
		Available           bool               `json:"available"`
		LiveAvailable       *bool              `json:"live_available"`
		RecordingsAvailable *bool              `json:"recordings_available"`
		Reason              string             `json:"reason"`
		PlaybackPort        int                `json:"playback_port"`
		WebRTCPort          *int               `json:"webrtc_port"`
		Streams             []media.StreamPath `json:"streams"`
		TimeZone            string             `json:"time_zone"`
	}
	get := func() (mediaInfo, []byte) {
		t.Helper()
		res, body := do(t, ts, "GET", "/api/v1/media", nil)
		var info mediaInfo
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &info) != nil {
			t.Fatalf("media info: %d %s", res.StatusCode, body)
		}
		return info, body
	}

	// The service is built but not listening yet.
	info, body := get()
	if info.Available || info.LiveAvailable == nil || *info.LiveAvailable || info.RecordingsAvailable == nil || *info.RecordingsAvailable ||
		info.Reason == "" || info.PlaybackPort != 19996 || info.WebRTCPort != nil || info.Streams == nil || len(info.Streams) != 0 || info.TimeZone == "" {
		t.Errorf("before listening: %s", body)
	}

	// A camera added through the API is known to recorded video at once.
	if _, ok := folder.Lookup(context.Background(), "cam1_hi", time.Time{}, time.Time{}); ok {
		t.Fatal("cam1_hi known before it was added")
	}
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	if _, ok := folder.Lookup(context.Background(), "cam1_hi", time.Time{}, time.Time{}); !ok {
		t.Error("recorded video did not learn of the camera added")
	}

	// Once it listens, recordings can be played.
	ctx, stop := context.WithCancel(context.Background())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- rs.Serve(ctx, ln, nil) }()
	defer func() { stop(); <-served }()
	for deadline := time.Now().Add(5 * time.Second); !rs.Listening().Up; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the recorded-video service did not come up")
		}
	}
	info, body = get()
	if info.Available || *info.LiveAvailable || !*info.RecordingsAvailable || len(info.Streams) != 1 || info.Streams[0].Path != "cam1_hi" {
		t.Errorf("listening: %s", body)
	}
}
