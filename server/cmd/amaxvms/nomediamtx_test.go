package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/api"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// freePort is a TCP port on 127.0.0.1 nothing listens on now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// The server serves and exports recorded video whether or not MediaMTX
// is installed (build step 3c of docs/product/recording-disks-design.md):
// with no MediaMTX binary, a recording already made lists, plays and
// exports, and GET /api/v1/media says recordings can be played but live
// video can't.
func TestServeWithoutMediaMTX(t *testing.T) {
	data := t.TempDir()
	ctx := context.Background()

	// A server set up before: an admin with a session, a camera, and a
	// recording of it in the recordings folder.
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := db.AddUser(ctx, "admin", "a long enough password", store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	token, _, _, err := db.NewSession(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	cam := store.Camera{Name: "Gate", DeviceURL: "http://127.0.0.1:1/onvif/device_service",
		Streams: []store.Stream{{ProfileToken: "main", Encoding: "H264", Width: 1920, Height: 1080, RTSPURL: "rtsp://127.0.0.1:1/main"}}}
	if err := db.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	db.Close()
	hi := media.PathName(cam.ID, "hi")
	segment, err := os.ReadFile(filepath.Join("..", "..", "internal", "media", "testdata", "segment.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(data, "recordings", hi)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "2026-12-10_09-00-00-000000Z.mp4"), segment, 0o600); err != nil {
		t.Fatal(err)
	}

	apiPort, videoPort := freePort(t), freePort(t)
	playbackPort = videoPort
	t.Cleanup(func() { playbackPort = 0 })
	sctx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- serve(sctx, []string{
			"-data", data,
			"-listen", fmt.Sprintf("127.0.0.1:%d", apiPort),
			"-mediamtx", filepath.Join(data, "no-mediamtx-here"),
			"-onnxruntime", filepath.Join(data, "no-onnxruntime-here"),
			"-detect-objects=false",
			"-ntp-listen", "",
			"-log", filepath.Join(data, "server.log"),
		})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the server did not stop")
		}
		if t.Failed() {
			if b, err := os.ReadFile(filepath.Join(data, "server.log")); err == nil {
				t.Logf("server log:\n%s", b)
			}
		}
	})

	// The test trusts the server's own certificate, as the app pins it.
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		ForceAttemptHTTP2: true,
	}}
	apiURL := fmt.Sprintf("https://127.0.0.1:%d", apiPort)
	videoURL := fmt.Sprintf("https://127.0.0.1:%d", videoPort)
	get := func(base, path string, auth func(*http.Request)) (*http.Response, []byte, error) {
		req, err := http.NewRequest("GET", base+path, nil)
		if err != nil {
			return nil, nil, err
		}
		auth(req)
		res, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return res, b, err
	}
	bearer := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
	player := func(r *http.Request) { r.SetBasicAuth("admin", token) }

	// Wait for the API and the recorded-video service.
	var info struct {
		Available           bool               `json:"available"`
		LiveAvailable       bool               `json:"live_available"`
		RecordingsAvailable bool               `json:"recordings_available"`
		PlaybackPort        int                `json:"playback_port"`
		Streams             []media.StreamPath `json:"streams"`
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		res, body, err := get(apiURL, "/api/v1/media", bearer)
		if err == nil && res.StatusCode == http.StatusOK && json.Unmarshal(body, &info) == nil && info.RecordingsAvailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not come up with recorded video: %v %v %s", res, err, body)
		}
	}
	if info.Available || info.LiveAvailable || info.PlaybackPort != videoPort || len(info.Streams) != 1 || info.Streams[0].Path != hi {
		t.Errorf("media info: %+v", info)
	}

	// The app's player: list, then play.
	res, body, err := get(videoURL, "/list?"+url.Values{"path": {hi}}.Encode(), player)
	if err != nil {
		t.Fatal(err)
	}
	var spans []struct {
		Start    time.Time `json:"start"`
		Duration float64   `json:"duration"`
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &spans) != nil || len(spans) != 1 ||
		!spans[0].Start.Equal(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)) || spans[0].Duration <= 0 {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}
	if res.Header.Get("Server") != "amaxvms" || res.ProtoMajor != 2 {
		t.Errorf("list answered by %q over HTTP/%d", res.Header.Get("Server"), res.ProtoMajor)
	}
	res, body, err = get(videoURL, "/get?"+url.Values{"path": {hi}, "start": {"2026-12-10T09:00:00Z"}, "duration": {"60"}}.Encode(), player)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "video/mp4" || len(body) < 1000 {
		t.Fatalf("get: %d %s, %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(body))
	}
	// Without credentials the player is asked for them.
	if res, _, err := get(videoURL, "/list?"+url.Values{"path": {hi}}.Encode(), func(*http.Request) {}); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no credentials: %v %v", res, err)
	}

	// Export.
	res, body, err = get(apiURL, "/api/v1/cameras/"+strconv.FormatInt(cam.ID, 10)+"/export?start=2026-12-10T09:00:00Z&end=2026-12-10T09:00:30Z", bearer)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if res.StatusCode != http.StatusOK || len(body) < 1000 || res.Trailer.Get(api.ExportSHA256Trailer) != hex.EncodeToString(sum[:]) ||
		res.Trailer.Get(api.ExportClipStartTrailer) != "2026-12-10T09:00:00Z" {
		t.Fatalf("export: %d, %d bytes, trailers %v: %s", res.StatusCode, len(body), res.Trailer, body[:min(len(body), 200)])
	}

}

// Remote access reaches recorded video through the relay whether or not
// MediaMTX is installed, and live video only with it.
func TestRelayPorts(t *testing.T) {
	set := media.Settings{PlaybackPort: 19996}.WithDefaults()
	if got := relayPorts(set, false); len(got) != 1 || got["playback"] != "127.0.0.1:19996" {
		t.Errorf("without MediaMTX: %v", got)
	}
	got := relayPorts(set, true)
	if len(got) != 3 || got["playback"] != "127.0.0.1:19996" || got["webrtc"] != "127.0.0.1:8889" || got["hls"] != "127.0.0.1:8888" {
		t.Errorf("with MediaMTX: %v", got)
	}
}
