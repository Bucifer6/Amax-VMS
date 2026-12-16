package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestSystemInfo(t *testing.T) {
	dir := t.TempDir()
	mgr, err := media.NewManager(media.Settings{DataDir: dir, RetentionDays: 30}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)

	// Without MediaMTX it still answers.
	res, body := do(t, ts, "GET", "/api/v1/system", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("no media: %d %s", res.StatusCode, body)
	}

	s.Media = mgr
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	// Camera 1 kept one day; camera 7 was removed.
	day := time.Now().Add(-24 * time.Hour).Format("2006-01-02_15-04-05")
	recent := time.Now().Add(-10 * time.Minute).Format("2006-01-02_15-04-05")
	for path, files := range map[string][]string{"cam1_hi": {day, recent}, "cam1_lo": {day}, "cam7_hi": {day}} {
		os.MkdirAll(filepath.Join(mgr.RecordingsDir(), path), 0o700)
		for _, f := range files {
			os.WriteFile(filepath.Join(mgr.RecordingsDir(), path, f+"-000000.mp4"), make([]byte, 1000), 0o600)
		}
	}

	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	if res, _ := doAs(t, ts, loginAs(t, ts, "op", "operator password 1"), "GET", "/api/v1/system", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator: %d", res.StatusCode)
	}
	res, body = do(t, ts, "GET", "/api/v1/system", nil)
	var info struct {
		Disk            media.Disk      `json:"disk"`
		MinFree         uint64          `json:"min_free"`
		RecordingsBytes int64           `json:"recordings_bytes"`
		Removed         int64           `json:"removed_cameras_bytes"`
		Retention       int             `json:"retention_days"`
		Cameras         []CameraStorage `json:"cameras"`
	}
	if err := json.Unmarshal(body, &info); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if info.Disk.Total == 0 || info.MinFree == 0 || info.Retention != 30 {
		t.Errorf("disk: %s", body)
	}
	if info.RecordingsBytes != 4000 || info.Removed != 1000 || len(info.Cameras) != 1 || info.Cameras[0].Bytes != 3000 {
		t.Fatalf("usage: %s", body)
	}
	// 3000 bytes over a day and 10 minutes: a little under 3000 a day.
	if c := info.Cameras[0]; c.PerDay < 2900 || c.PerDay > 3000 || c.Oldest.IsZero() {
		t.Errorf("per day: %+v", c)
	}
}

// With the recording disks (build step 5), the system page's figures
// come from what the disks' probes and scans last found, with or without
// MediaMTX: the disk the cameras record onto, and the recordings on every
// disk that can be read. The disks' folders don't exist, so nothing is
// read from them, and a disk that hangs can't hold the page up.
func TestSystemInfoFromTheDisks(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	now := time.Now()
	dayAgo := now.Add(-24 * time.Hour)
	reserve := int64(9 << 30)
	s.Disks = &fakeDisks{list: []media.DiskStatus{
		{ID: 1, Path: "/nowhere/1", State: media.DiskOK, InUse: true, SpaceKnown: true, Total: 1 << 40, Free: 400 << 30, Reserve: &reserve,
			Paths: []store.DiskPath{{Path: "cam1_hi", Files: 2, Bytes: 2000, Oldest: dayAgo, Newest: now}, {Path: "cam7_hi", Files: 1, Bytes: 1000, Oldest: dayAgo, Newest: dayAgo.Add(10 * time.Minute)}}},
		{ID: 2, Path: "/nowhere/2", State: media.DiskOK, SpaceKnown: true, Total: 1 << 41, Free: 1 << 40,
			Paths: []store.DiskPath{{Path: "cam1_lo", Files: 1, Bytes: 1000, Oldest: dayAgo, Newest: dayAgo.Add(10 * time.Minute)}}},
		{ID: 3, Path: "/nowhere/3", State: media.DiskOffline, Reason: media.ReasonMissingFolder,
			Paths: []store.DiskPath{{Path: "cam1_hi", Files: 5, Bytes: 5000, Oldest: dayAgo.Add(-time.Hour), Newest: dayAgo}}},
	}}
	s.RetentionDays = 14
	res, body := do(t, ts, "GET", "/api/v1/system", nil)
	var info struct {
		Media           bool            `json:"media_available"`
		Disk            media.Disk      `json:"disk"`
		MinFree         uint64          `json:"min_free"`
		RecordingsBytes int64           `json:"recordings_bytes"`
		Removed         int64           `json:"removed_cameras_bytes"`
		Retention       int             `json:"retention_days"`
		Cameras         []CameraStorage `json:"cameras"`
	}
	if err := json.Unmarshal(body, &info); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if info.Media || info.Disk != (media.Disk{Total: 1 << 40, Free: 400 << 30}) || info.MinFree != 9<<30 || info.Retention != 14 {
		t.Errorf("disk: %s", body)
	}
	if info.RecordingsBytes != 4000 || info.Removed != 1000 || len(info.Cameras) != 1 || info.Cameras[0].Bytes != 3000 || !info.Cameras[0].Oldest.Equal(dayAgo) {
		t.Fatalf("usage: %s", body)
	}
	if c := info.Cameras[0]; c.PerDay < 2900 || c.PerDay > 3000 {
		t.Errorf("per day: %+v", c)
	}
	// The page for live video gives the retention without MediaMTX too.
	if _, body := do(t, ts, "GET", "/api/v1/media", nil); !strings.Contains(string(body), `"retention_days":14`) {
		t.Errorf("media: %s", body)
	}
}

func TestCameraStorageWithoutRecordings(t *testing.T) {
	out, removed := cameraStorage([]store.Camera{{ID: 1, Name: "Gate"}}, nil)
	if len(out) != 1 || out[0].Bytes != 0 || out[0].PerDay != 0 || removed != 0 {
		t.Errorf("%+v %d", out, removed)
	}
}

func TestServerLog(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)

	res, body := do(t, ts, "GET", "/api/v1/system/log", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"kept":false`) {
		t.Fatalf("no log: %d %s", res.StatusCode, body)
	}
	s.RecentLog = func(n int) []string {
		all := []string{"a WebRTC one", "b camera", "c webrtc two"}
		if n > 0 && n < len(all) {
			return all[len(all)-n:]
		}
		return all
	}
	_, body = do(t, ts, "GET", "/api/v1/system/log?lines=2", nil)
	if !strings.Contains(string(body), `["b camera","c webrtc two"]`) {
		t.Fatalf("lines=2: %s", body)
	}
	_, body = do(t, ts, "GET", "/api/v1/system/log?filter=WEBRTC", nil)
	if !strings.Contains(string(body), `["a WebRTC one","c webrtc two"]`) {
		t.Fatalf("filter: %s", body)
	}
}
