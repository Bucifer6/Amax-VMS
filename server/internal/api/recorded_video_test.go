package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// AllowVideo checks recorded video as media-auth checked MediaMTX's
// playback requests: the same people, cameras and clip lengths.
func TestAllowVideo(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	hi := fmt.Sprintf("cam%d_hi", at.camA)
	ctx := context.Background()
	ip := net.ParseIP("10.0.0.9")
	ask := func(c recordings.Credentials, path, query string) error {
		return s.AllowVideo(ctx, recordings.AuthRequest{Action: "playback", Path: path, Query: query, IP: ip, Credentials: c})
	}
	clip := func(secs int) string {
		return fmt.Sprintf("duration=%d&format=fmp4&path=%s&start=2026-12-10T09%%3A00%%3A00Z", secs, hi)
	}
	cases := []struct {
		name  string
		creds recordings.Credentials
		path  string
		query string
		ok    bool
	}{
		{"viewer token as password", recordings.Credentials{User: "guard", Pass: at.guard}, hi, "path=" + hi, true},
		{"viewer name in another case", recordings.Credentials{User: "GUARD", Pass: at.guard}, hi, "path=" + hi, true},
		{"viewer token as bearer", recordings.Credentials{Token: at.guard}, hi, "path=" + hi, true},
		{"viewer plays a clip", recordings.Credentials{User: "guard", Pass: at.guard}, hi, clip(1800), true},
		{"viewer downloads two hours", recordings.Credentials{User: "guard", Pass: at.guard}, hi, clip(7200), false},
		{"viewer with a bad duration", recordings.Credentials{Token: at.guard}, hi, "duration=1h", false},
		{"operator downloads two hours", recordings.Credentials{User: "sam", Pass: at.op}, hi, clip(7200), true},
		{"viewer under another name", recordings.Credentials{User: "sam", Pass: at.guard}, hi, "path=" + hi, false},
		{"wrong token", recordings.Credentials{User: "guard", Pass: strings.Repeat("a", 64)}, hi, "", false},
		{"no credentials", recordings.Credentials{}, hi, "", false},
		{"a camera the user may not see", recordings.Credentials{User: "kim", Pass: at.limited}, hi, "", false},
		{"the camera the user may see", recordings.Credentials{User: "kim", Pass: at.limited}, fmt.Sprintf("cam%d_lo", at.camB), "", true},
		{"not a session", recordings.Credentials{Token: "not-a-session"}, hi, "", false},
	}
	for _, c := range cases {
		if err := ask(c.creds, c.path, c.query); (err == nil) != c.ok {
			t.Errorf("%s: %v, want allowed %v", c.name, err, c.ok)
		}
	}
	// It is only for recorded video: live video goes through media-auth,
	// with the viewer limits.
	if err := s.AllowVideo(ctx, recordings.AuthRequest{Action: "read", Path: hi, Credentials: recordings.Credentials{Token: at.guard}}); err == nil {
		t.Error("live video allowed through AllowVideo")
	}

	// Video allowed is audited, with the address; what was refused isn't.
	entries, _, err := s.Store.AuditEntries(ctx, store.AuditFilter{Action: "video."})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Action != VideoPlayback || e.IP != "10.0.0.9" {
			t.Errorf("audit: %+v", e)
		}
		seen[e.Actor] = true
	}
	if !seen["guard"] || !seen["sam"] || !seen["kim"] || len(seen) != 3 {
		t.Errorf("audited: %v", seen)
	}
}

// The server's own recorded-video service answers on the playback port
// as MediaMTX's did, for the app's player and for export, with the users'
// own sessions.
func TestRecordedVideoServer(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	ctx := context.Background()

	rec := filepath.Join(t.TempDir(), "video")
	mgr, err := media.NewManager(media.Settings{DataDir: t.TempDir(), RecordingsDir: rec}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Sync(cams); err != nil {
		t.Fatal(err)
	}
	folder := media.NewRecordingsFolder(rec, 1)
	folder.SetCameras(cams)
	hi := fmt.Sprintf("cam%d_hi", at.camA)
	segment, err := os.ReadFile(filepath.Join("..", "media", "testdata", "segment.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rec, hi), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec, hi, "2026-12-10_09-00-00-000000Z.mp4"), segment, 0o600); err != nil {
		t.Fatal(err)
	}

	rs, err := recordings.New(recordings.Config{
		Folders:   folder.Lookup,
		Authorize: s.AllowVideo,
		Log:       slog.New(slog.DiscardHandler),
		OnSkipped: mgr.NoteSkipped,
	})
	if err != nil {
		t.Fatal(err)
	}
	playback := httptest.NewUnstartedServer(rs.Handler())
	playback.EnableHTTP2 = true
	playback.StartTLS()
	t.Cleanup(playback.Close)

	get := func(user, pass, path string, q url.Values) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest("GET", playback.URL+path+"?"+q.Encode(), nil)
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		res, err := playback.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}

	// The app's player: list, then play.
	res, body := get("guard", at.guard, "/list", url.Values{"path": {hi}})
	var spans []struct {
		Start    time.Time `json:"start"`
		Duration float64   `json:"duration"`
		URL      string    `json:"url"`
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &spans) != nil || len(spans) != 1 ||
		!spans[0].Start.Equal(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)) || spans[0].Duration <= 0 {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}
	if res.Header.Get("Server") != "amaxvms" || res.ProtoMajor != 2 {
		t.Errorf("list answered by %q over HTTP/%d", res.Header.Get("Server"), res.ProtoMajor)
	}
	res, body = get("guard", at.guard, "/get", url.Values{"path": {hi}, "start": {"2026-12-10T09:00:00Z"}, "duration": {"60"}})
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "video/mp4" || len(body) < 1000 {
		t.Fatalf("get: %d %s, %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(body))
	}

	// Without credentials the player is asked for them at once.
	res, body = get("", "", "/list", url.Values{"path": {hi}})
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") != `Basic realm="mediamtx"` ||
		string(body) != `{"status":"error","error":"authentication error"}` {
		t.Errorf("no credentials: %d %q %s", res.StatusCode, res.Header.Get("WWW-Authenticate"), body)
	}
	// A path no camera has is not configured, as MediaMTX said; a camera
	// with nothing recorded has no segments.
	if res, body := get("sam", at.op, "/list", url.Values{"path": {"cam99_hi"}}); res.StatusCode != http.StatusBadRequest ||
		string(body) != `{"status":"error","error":"path 'cam99_hi' is not configured"}` {
		t.Errorf("unknown camera: %d %s", res.StatusCode, body)
	}
	if res, body := get("sam", at.op, "/list", url.Values{"path": {fmt.Sprintf("cam%d_lo", at.camB)}}); res.StatusCode != http.StatusNotFound ||
		string(body) != `{"status":"error","error":"no recording segments found"}` {
		t.Errorf("nothing recorded: %d %s", res.StatusCode, body)
	}

	// Export reads the same recordings through the service, in the server
	// itself (build step 3b), with its own role and camera checks.
	s.Recordings = rs
	res, body = doAs(t, at.ts, at.op, "GET", fmt.Sprintf("/api/v1/cameras/%d/export?start=2026-12-10T09:00:00Z&end=2026-12-10T09:00:30Z", at.camA), nil)
	sum := sha256.Sum256(body)
	if res.StatusCode != http.StatusOK || len(body) < 1000 || res.Trailer.Get(ExportSHA256Trailer) != hex.EncodeToString(sum[:]) ||
		res.Trailer.Get(ExportClipStartTrailer) != "2026-12-10T09:00:00Z" || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:02.9Z" {
		t.Fatalf("export: %d, %d bytes, trailers %v", res.StatusCode, len(body), res.Trailer)
	}
	res, body = doAs(t, at.ts, at.op, "GET", fmt.Sprintf("/api/v1/cameras/%d/export?start=2020-01-01T09:00:00Z&end=2020-01-01T09:00:30Z", at.camA), nil)
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("export of nothing recorded: %d %s", res.StatusCode, body)
	}

	// Who watched is audited; the export itself is audited as an export.
	entries, _, err := s.Store.AuditEntries(ctx, store.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	camA := fmt.Sprintf("camera %d ", at.camA)
	var watched, exported, exportWatched int
	for _, e := range entries {
		switch {
		case e.Actor == "guard" && e.Action == VideoPlayback && strings.HasPrefix(e.Target, camA):
			watched++
		case e.Actor == "sam" && e.Action == "export" && strings.HasPrefix(e.Target, camA):
			exported++
		case e.Actor == "sam" && e.Action == VideoPlayback && strings.HasPrefix(e.Target, camA):
			exportWatched++
		}
	}
	if watched != 1 || exported != 1 || exportWatched != 0 {
		t.Errorf("audit: guard watched %d, sam exported %d and watched %d: %+v", watched, exported, exportWatched, entries)
	}
}

// When the server can't listen on the playback port, recordings can't be
// played, though export works, and live video too where MediaMTX runs.
// Until build step 3a that stopped MediaMTX, and health said so; now
// System health says it of the server's own recorded-video service, for
// as long as it lasts.
func TestHealthWhenRecordedVideoCantListen(t *testing.T) {
	ht := newHealthTest(t)
	rs, err := recordings.New(recordings.Config{
		Folders:   recordings.FixedRoots(),
		Authorize: ht.api.AllowVideo,
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	ht.api.Recordings = rs
	problem := func() *HealthProblem {
		t.Helper()
		for _, p := range ht.overview(t, ht.op).Problems {
			if p.Key == "playback.down" {
				return &p
			}
		}
		return nil
	}
	// Not started yet: nothing is wrong.
	if p := problem(); p != nil {
		t.Errorf("before it listens: %+v", p)
	}

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, port, _ := net.SplitHostPort(busy.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- rs.ListenAndServe(ctx, busy.Addr().String(), nil) }()
	waitFor(t, "the port in use to be reported", func() bool { return rs.Listening().Err != nil })
	p := problem()
	if p == nil || p.Severity != SeverityCritical || p.Area != store.HealthServer || p.Title != "Recorded video can't be served on port "+port ||
		!strings.Contains(p.Detail, "Recordings can't be played, because") || !strings.HasSuffix(p.Detail, "Live video, recording and export carry on.") || !strings.Contains(p.Detail, "keeps trying") ||
		p.Since == nil || !p.Since.Equal(rs.Listening().Since) {
		t.Fatalf("while the port is in use: %+v", p)
	}
	// From build step 3c the service runs without MediaMTX too. There
	// live video and recording are off (media.missing says so), so only
	// export is said to work.
	mgr, mon := ht.api.Media, ht.api.Monitor
	ht.api.Media, ht.api.Monitor = nil, nil
	var missing bool
	p = nil
	for _, q := range ht.overview(t, ht.op).Problems {
		switch q.Key {
		case "media.missing":
			missing = true
		case "playback.down":
			p = &q
		}
	}
	if !missing || p == nil || !strings.Contains(p.Detail, "Recordings can't be played, because") ||
		!strings.HasSuffix(p.Detail, "keeps trying, and playback works again by itself once it can listen. Export still works.") ||
		strings.Contains(p.Detail, "Live video") || strings.Contains(p.Detail, "recording and") {
		t.Errorf("without MediaMTX (media.missing %v): %+v", missing, p)
	}
	ht.api.Media, ht.api.Monitor = mgr, mon
	// Viewers limited to some cameras see it too: it stops their playback.
	found := false
	for _, q := range ht.overview(t, ht.limited).Problems {
		found = found || q.Key == "playback.down"
	}
	if !found {
		t.Error("a limited user is not told")
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}

	// Once it listens, the problem is gone.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go func() { served <- rs.ListenAndServe(ctx, "127.0.0.1:0", nil) }()
	waitFor(t, "the server to listen", func() bool { return rs.Listening().Up })
	if p := problem(); p != nil {
		t.Errorf("while it listens: %+v", p)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	// Stopped with the server: nothing is wrong.
	if p := problem(); p != nil {
		t.Errorf("once stopped: %+v", p)
	}
}
