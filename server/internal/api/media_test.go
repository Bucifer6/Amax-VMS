package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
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
		Available  bool               `json:"available"`
		ViewerPass string             `json:"viewer_pass"`
		Streams    []media.StreamPath `json:"streams"`
	}
	json.Unmarshal(body, &info)
	if res.StatusCode != http.StatusOK || !info.Available || info.ViewerPass == "" || len(info.Streams) != 1 || info.Streams[0].Path != "cam1_hi" {
		t.Errorf("media info: %d %s", res.StatusCode, body)
	}

	do(t, ts, "DELETE", "/api/v1/cameras/1", nil)
	cfg, _ = os.ReadFile(mgr.ConfigPath())
	if strings.Contains(string(cfg), "cam1_hi") {
		t.Error("deleted camera still in media config")
	}
}

func TestMediaUnavailable(t *testing.T) {
	ts := newCameraServer(t)
	res, body := do(t, ts, "GET", "/api/v1/media", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"available":false`) {
		t.Errorf("got %d %s", res.StatusCode, body)
	}
}
