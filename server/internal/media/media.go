// Package media runs MediaMTX beside the server to pull camera streams once,
// record them and serve them to clients over WebRTC, HLS and RTSPS.
//
// The server writes MediaMTX's configuration from the camera list; MediaMTX
// reloads it automatically whenever the file changes.
package media

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Settings configures the media server.
type Settings struct {
	// Binary is the path to the mediamtx executable.
	Binary string
	// DataDir is the server data folder; config goes in DataDir/media and
	// recordings in DataDir/recordings.
	DataDir string
	// CertFile and KeyFile are the server's TLS certificate, reused for every media listener.
	CertFile, KeyFile string
	// RetentionDays is how long recordings are kept.
	RetentionDays int
	// Ports; zero means the default.
	WebRTCPort, HLSPort, RTSPSPort, PlaybackPort, APIPort int
}

func (s *Settings) defaults() {
	if s.RetentionDays <= 0 {
		s.RetentionDays = 30
	}
	def := func(p *int, v int) {
		if *p == 0 {
			*p = v
		}
	}
	def(&s.WebRTCPort, 8889)
	def(&s.HLSPort, 8888)
	def(&s.RTSPSPort, 8322)
	def(&s.PlaybackPort, 9996)
	def(&s.APIPort, 9997)
}

// StreamPath is a camera stream as clients see it.
type StreamPath struct {
	CameraID int64  `json:"camera_id"`
	Role     string `json:"role"` // "hi" (best quality) or "lo" (smallest)
	Path     string `json:"path"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Encoding string `json:"encoding"`
}

// PathName returns the media path name for a camera stream role.
func PathName(cameraID int64, role string) string {
	return fmt.Sprintf("cam%d_%s", cameraID, role)
}

// SelectStreams picks the streams to pull for a camera: the largest as "hi"
// and, when the camera has another, the smallest as "lo". Adaptive Stream
// serves "lo" to small tiles and "hi" when a tile is enlarged.
func SelectStreams(c store.Camera) map[string]store.Stream {
	if len(c.Streams) == 0 {
		return nil
	}
	sorted := append([]store.Stream(nil), c.Streams...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Width*sorted[i].Height > sorted[j].Width*sorted[j].Height
	})
	out := map[string]store.Stream{"hi": sorted[0]}
	if last := sorted[len(sorted)-1]; len(sorted) > 1 && last.Width*last.Height < sorted[0].Width*sorted[0].Height {
		out["lo"] = last
	}
	return out
}

// Paths lists every stream path the cameras produce, in a stable order.
func Paths(cams []store.Camera) []StreamPath {
	var out []StreamPath
	for _, c := range cams {
		sel := SelectStreams(c)
		for _, role := range []string{"hi", "lo"} {
			st, ok := sel[role]
			if !ok {
				continue
			}
			out = append(out, StreamPath{CameraID: c.ID, Role: role, Path: PathName(c.ID, role), Width: st.Width, Height: st.Height, Encoding: st.Encoding})
		}
	}
	return out
}

// sourceURL adds the camera's credentials to its RTSP URL.
func sourceURL(c store.Camera, st store.Stream) (string, error) {
	u, err := url.Parse(st.RTSPURL)
	if err != nil {
		return "", err
	}
	if u.Scheme != "rtsp" && u.Scheme != "rtsps" {
		return "", fmt.Errorf("unsupported stream URL scheme %q", u.Scheme)
	}
	if c.Username != "" {
		u.User = url.UserPassword(c.Username, c.Password)
	}
	return u.String(), nil
}

// q quotes a string for YAML. JSON strings are valid YAML scalars.
func q(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// RenderConfig returns the MediaMTX configuration for the cameras.
// viewerUser and viewerPass are the credentials clients use to watch.
func RenderConfig(set Settings, viewerUser, viewerPass string, cams []store.Camera) ([]byte, error) {
	set.defaults()
	rec := filepath.ToSlash(filepath.Join(set.DataDir, "recordings")) + "/%path/%Y-%m-%d_%H-%M-%S-%f"
	cert, key := filepath.ToSlash(set.CertFile), filepath.ToSlash(set.KeyFile)

	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("# Written by Amax VMS. Changes here are overwritten.")
	w("logLevel: info")
	w("logDestinations: [stdout]")
	w("")
	w("authMethod: internal")
	w("authInternalUsers:")
	w("  - user: %s", q(viewerUser))
	w("    pass: %s", q(viewerPass))
	w("    ips: []")
	w("    permissions:")
	w("      - action: read")
	w("      - action: playback")
	w("  - user: any")
	w("    pass:")
	w("    ips: [\"127.0.0.1\", \"::1\"]")
	w("    permissions:")
	w("      - action: api")
	w("")
	w("api: true")
	w("apiAddress: %s", q(fmt.Sprintf("127.0.0.1:%d", set.APIPort)))
	w("metrics: false")
	w("pprof: false")
	w("")
	w("playback: true")
	w("playbackAddress: %s", q(fmt.Sprintf(":%d", set.PlaybackPort)))
	w("playbackEncryption: true")
	w("playbackServerKey: %s", q(key))
	w("playbackServerCert: %s", q(cert))
	w("")
	w("rtsp: true")
	w("rtspTransports: [tcp]")
	w("rtspEncryption: \"strict\"")
	w("rtspsAddress: %s", q(fmt.Sprintf(":%d", set.RTSPSPort)))
	w("rtspServerKey: %s", q(key))
	w("rtspServerCert: %s", q(cert))
	w("rtmp: false")
	w("srt: false")
	w("")
	w("hls: true")
	w("hlsAddress: %s", q(fmt.Sprintf(":%d", set.HLSPort)))
	w("hlsEncryption: true")
	w("hlsServerKey: %s", q(key))
	w("hlsServerCert: %s", q(cert))
	w("")
	w("webrtc: true")
	w("webrtcAddress: %s", q(fmt.Sprintf(":%d", set.WebRTCPort)))
	w("webrtcEncryption: true")
	w("webrtcServerKey: %s", q(key))
	w("webrtcServerCert: %s", q(cert))
	w("")
	w("pathDefaults:")
	w("  rtspTransport: tcp")
	w("  recordPath: %s", q(rec))
	w("  recordFormat: fmp4")
	w("  recordPartDuration: 1s")
	w("  recordSegmentDuration: 10m")
	w("  recordDeleteAfter: %dh", set.RetentionDays*24)
	w("")
	w("paths:")
	n := 0
	for _, c := range cams {
		sel := SelectStreams(c)
		for _, role := range []string{"hi", "lo"} {
			st, ok := sel[role]
			if !ok {
				continue
			}
			src, err := sourceURL(c, st)
			if err != nil {
				return nil, fmt.Errorf("camera %d: %w", c.ID, err)
			}
			w("  %s:", PathName(c.ID, role))
			w("    source: %s", q(src))
			w("    sourceOnDemand: false")
			w("    record: true")
			n++
		}
	}
	if n == 0 {
		w("  # no cameras yet")
	}
	return b.Bytes(), nil
}

// Manager owns the MediaMTX process and its configuration.
type Manager struct {
	set        Settings
	log        *slog.Logger
	viewerUser string
	viewerPass string

	mu      sync.Mutex
	written []byte
}

// NewManager prepares the media folder and viewer credentials.
func NewManager(set Settings, log *slog.Logger) (*Manager, error) {
	set.defaults()
	if err := os.MkdirAll(filepath.Join(set.DataDir, "media"), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(set.DataDir, "recordings"), 0o700); err != nil {
		return nil, err
	}
	pass, err := loadOrCreateSecret(filepath.Join(set.DataDir, "media", "viewer.secret"))
	if err != nil {
		return nil, err
	}
	return &Manager{set: set, log: log, viewerUser: "viewer", viewerPass: pass}, nil
}

// ConfigPath is where the MediaMTX configuration is written.
func (m *Manager) ConfigPath() string {
	return filepath.Join(m.set.DataDir, "media", "mediamtx.yml")
}

// Viewer returns the credentials clients use for WebRTC, HLS, RTSPS and playback.
func (m *Manager) Viewer() (user, pass string) { return m.viewerUser, m.viewerPass }

// Settings returns the effective settings, with defaults filled in.
func (m *Manager) Settings() Settings { return m.set }

// Sync rewrites the configuration for the cameras when it has changed.
// The file is replaced atomically and MediaMTX reloads it.
func (m *Manager) Sync(cams []store.Camera) error {
	cfg, err := RenderConfig(m.set, m.viewerUser, m.viewerPass, cams)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if bytes.Equal(cfg, m.written) {
		return nil
	}
	tmp := m.ConfigPath() + ".tmp"
	if err := os.WriteFile(tmp, cfg, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.ConfigPath()); err != nil {
		return err
	}
	m.written = cfg
	m.log.Info("media configuration updated", "streams", len(Paths(cams)))
	return nil
}

// Run starts MediaMTX and restarts it if it stops, until ctx ends.
// Call Sync once before Run so the configuration exists.
func (m *Manager) Run(ctx context.Context) error {
	backoff := time.Second
	for {
		start := time.Now()
		err := m.runOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		m.log.Error("media server stopped; restarting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (m *Manager) runOnce(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, m.set.Binary, m.ConfigPath())
	cmd.Dir = filepath.Join(m.set.DataDir, "media")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	m.log.Info("media server started", "pid", cmd.Process.Pid)
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		m.log.Info("mediamtx", "msg", redact(sc.Text()))
	}
	return cmd.Wait()
}

// credsInURL matches the user:password@ part of an RTSP URL.
var credsInURL = regexp.MustCompile(`(rtsps?://)[^@\s/"]*@`)

// redact hides credentials in URLs that MediaMTX may log.
func redact(line string) string {
	return credsInURL.ReplaceAllString(line, "${1}***@")
}

// FindBinary looks for mediamtx next to the running executable, then on PATH.
func FindBinary(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", err
		}
		return explicit, nil
	}
	name := "mediamtx"
	if exe, err := os.Executable(); err == nil {
		for _, n := range []string{name, name + ".exe"} {
			p := filepath.Join(filepath.Dir(exe), n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", errors.New("mediamtx not found next to amaxvms or on PATH")
}

func loadOrCreateSecret(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 32 {
			return s, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	s := hex.EncodeToString(raw[:])
	return s, os.WriteFile(path, []byte(s+"\n"), 0o600)
}
