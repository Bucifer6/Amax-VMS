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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
	// recordings in DataDir/recordings unless RecordingsDir is set.
	DataDir string
	// RecordingsDir puts recordings in a folder of their own, such as a
	// separate disk, so the system disk only holds settings. It must hold
	// the RecordingsMarker file, so that a disk that is not connected is
	// noticed rather than filling the folder it is mounted on.
	RecordingsDir string
	// CertFile and KeyFile are the server's TLS certificate, reused for every media listener.
	CertFile, KeyFile string
	// RetentionDays is how long recordings are kept.
	RetentionDays int
	// AuthURL is the server's internal endpoint that MediaMTX asks whether a
	// viewer may watch, for example http://127.0.0.1:7444/media-auth.
	AuthURL string
	// Ports; zero means the default.
	WebRTCPort, HLSPort, RTSPSPort, PlaybackPort, APIPort int
	// ICEServers are STUN servers, such as stun:relay.example.com:3478,
	// that let WebRTC video reach apps outside the site peer to peer.
	ICEServers []string
	// APIUser and APIPass are the credentials the server uses for
	// MediaMTX's local API, which lists camera addresses with their
	// passwords; the media-auth check refuses anyone else.
	APIUser, APIPass string
	// MaxReaders caps viewers of one stream path; 0 means no limit.
	MaxReaders int

	// noRecording renders every path with recording off, while the
	// recordings disk is not connected.
	noRecording bool
}

// WithDefaults is s with the defaults NewManager fills in: the
// recordings folder, the retention and the ports. The server needs them
// whether or not MediaMTX is installed, as it serves recorded video
// itself.
func (s Settings) WithDefaults() Settings {
	s.defaults()
	return s
}

func (s *Settings) defaults() {
	if s.RetentionDays <= 0 {
		s.RetentionDays = 30
	}
	if s.RecordingsDir == "" {
		s.RecordingsDir = filepath.Join(s.DataDir, "recordings")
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
	Role     string `json:"role"` // "hi" (best quality), "lo" (smallest) or "web" (best H.264 when hi is not)
	Path     string `json:"path"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Encoding string `json:"encoding"`
	// Recorded says whether the camera records this stream (by its
	// record_streams choice; its schedule is not taken into account).
	Recorded bool `json:"recorded"`
}

// PathName returns the media path name for a camera stream role.
func PathName(cameraID int64, role string) string {
	return fmt.Sprintf("cam%d_%s", cameraID, role)
}

// Roles are the stream roles a camera can have, in the order they are
// listed. "web" is pulled only while someone watches it, and not recorded.
var Roles = []string{"hi", "lo", "web"}

// IsH264 says whether a stream's encoding plays in every client's live view.
func IsH264(encoding string) bool {
	e := strings.ToUpper(strings.ReplaceAll(encoding, ".", ""))
	return e == "H264" || e == "AVC"
}

func isJPEG(encoding string) bool {
	return strings.Contains(strings.ToUpper(encoding), "JPEG")
}

// SelectStreams picks the streams to pull for a camera, for Adaptive
// Stream: the largest as "hi" and, when the camera has another, the
// smallest as "lo". Clients show "lo" in small tiles and "hi" when a tile
// is large enough to need it. Motion JPEG is skipped when the camera has
// anything else. When "hi" is not H.264 (say H.265, which live video can't
// play on every device) the best other H.264 stream becomes "web", for
// large live views; recordings keep "hi".
func SelectStreams(c store.Camera) map[string]store.Stream {
	if len(c.Streams) == 0 {
		return nil
	}
	var sorted []store.Stream
	for _, st := range c.Streams {
		if !isJPEG(st.Encoding) {
			sorted = append(sorted, st)
		}
	}
	if len(sorted) == 0 {
		sorted = append(sorted, c.Streams...)
	}
	area := func(st store.Stream) int { return st.Width * st.Height }
	sort.SliceStable(sorted, func(i, j int) bool { return area(sorted[i]) > area(sorted[j]) })
	out := map[string]store.Stream{"hi": sorted[0]}
	last := sorted[len(sorted)-1]
	hasLo := len(sorted) > 1 && area(last) < area(sorted[0])
	if hasLo {
		out["lo"] = last
	}
	if e := sorted[0].Encoding; e != "" && !IsH264(e) {
		for i, st := range sorted[1:] {
			if hasLo && i == len(sorted)-2 {
				break // that is "lo", which clients use anyway
			}
			if IsH264(st.Encoding) {
				out["web"] = st
				break
			}
		}
	}
	return out
}

// Recorded reports whether the camera records the stream with this role:
// the main stream always, the low stream unless record_streams is "hi".
// "web" is never recorded.
func Recorded(c store.Camera, role string) bool {
	switch role {
	case "hi":
		return true
	case "lo":
		return c.RecordStreams != "hi"
	}
	return false
}

// Paths lists every stream path the cameras produce, in a stable order.
func Paths(cams []store.Camera) []StreamPath {
	var out []StreamPath
	for _, c := range cams {
		sel := SelectStreams(c)
		for _, role := range Roles {
			st, ok := sel[role]
			if !ok {
				continue
			}
			out = append(out, StreamPath{CameraID: c.ID, Role: role, Path: PathName(c.ID, role), Width: st.Width, Height: st.Height, Encoding: st.Encoding, Recorded: Recorded(c, role)})
		}
	}
	return out
}

// CheckStreamURL says whether MediaMTX can pull a camera stream from
// this address: it must be an rtsp:// or rtsps:// URL with a host.
func CheckStreamURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("the stream address %q is not a URL", raw)
	}
	if u.Scheme != "rtsp" && u.Scheme != "rtsps" {
		return fmt.Errorf("the stream address starts %q, not rtsp:// or rtsps://", u.Scheme+"://")
	}
	if u.Host == "" {
		return fmt.Errorf("the stream address has no host")
	}
	return nil
}

// sourceURL adds the camera's credentials to its RTSP URL.
func sourceURL(c store.Camera, st store.Stream) (string, error) {
	if err := CheckStreamURL(st.RTSPURL); err != nil {
		return "", err
	}
	u, err := url.Parse(st.RTSPURL)
	if err != nil {
		return "", err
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
// Every viewer is checked by the server at set.AuthURL. A stream whose
// address MediaMTX can't pull is left out, rather than failing the whole
// file, so one bad camera doesn't stop every other camera's changes;
// skipped says why, by camera ID.
func RenderConfig(set Settings, cams []store.Camera) (cfg []byte, skipped map[int64]string) {
	set.defaults()
	rec := filepath.ToSlash(set.RecordingsDir) + "/%path/%Y-%m-%d_%H-%M-%S-%f%z"
	cert, key := filepath.ToSlash(set.CertFile), filepath.ToSlash(set.KeyFile)

	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("# Written by Amax VMS. Changes here are overwritten.")
	w("logLevel: info")
	w("logDestinations: [stdout]")
	w("")
	w("# Every request is checked by Amax VMS: users log in with their username")
	w("# and their session token as the password.")
	w("authMethod: http")
	w("authHTTPAddress: %s", q(set.AuthURL))
	w("")
	w("api: true")
	w("apiAddress: %s", q(fmt.Sprintf("127.0.0.1:%d", set.APIPort)))
	w("metrics: false")
	w("pprof: false")
	w("")
	w("# Amax VMS serves recorded video itself, from every recording disk.")
	w("playback: false")
	w("")
	w("rtsp: true")
	w("rtspTransports: [tcp]")
	w("rtspEncryption: \"strict\"")
	w("rtspsAddress: %s", q(fmt.Sprintf(":%d", set.RTSPSPort)))
	w("rtspServerKey: %s", q(key))
	w("rtspServerCert: %s", q(cert))
	w("rtmp: false")
	w("srt: false")
	w("moq: false")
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
	if len(set.ICEServers) > 0 {
		w("webrtcICEServers2:")
		for _, u := range set.ICEServers {
			w("  - url: %s", q(u))
		}
	}
	w("")
	w("pathDefaults:")
	w("  rtspTransport: tcp")
	w("  recordPath: %s", q(rec))
	w("  recordFormat: fmp4")
	w("  recordPartDuration: 1s")
	w("  recordSegmentDuration: 10m")
	w("  # Amax VMS deletes old recordings itself, applying each camera's")
	w("  # retention and keeping bookmarked recordings.")
	w("  recordDeleteAfter: 0s")
	if set.MaxReaders > 0 {
		w("  maxReaders: %d", set.MaxReaders)
	}
	w("")
	w("paths:")
	n := 0
	skipped = map[int64]string{}
	for _, c := range cams {
		sel := SelectStreams(c)
		for _, role := range Roles {
			st, ok := sel[role]
			if !ok {
				continue
			}
			src, err := sourceURL(c, st)
			if err != nil {
				if _, seen := skipped[c.ID]; !seen {
					skipped[c.ID] = err.Error()
				}
				continue
			}
			w("  %s:", PathName(c.ID, role))
			w("    source: %s", q(src))
			if st.TLSFingerprint != "" && strings.HasPrefix(src, "rtsps://") {
				// The camera's own certificate, pinned when it was added.
				w("    sourceFingerprint: %s", q(st.TLSFingerprint))
			}
			if role == "web" {
				w("    sourceOnDemand: true")
				w("    record: false")
			} else {
				w("    sourceOnDemand: false")
				w("    record: %t", !set.noRecording && Recorded(c, role) && c.RecordingAt(clock()))
				if c.OnEvents() {
					// Short segments, so that the video kept around events
					// is not much more than the events need.
					w("    recordSegmentDuration: %s", EventSegment)
				}
			}
			n++
		}
	}
	if n == 0 {
		w("  # no cameras yet")
	}
	return b.Bytes(), skipped
}

// EventSegment is the length of recording segments for cameras that
// record on motion: the sweep keeps or deletes whole segments.
const EventSegment = "1m"

// Manager owns the MediaMTX process and its configuration.
type Manager struct {
	set Settings
	log *slog.Logger

	mu      sync.Mutex
	written []byte
	// wroteAt is when the file was last replaced; again re-writes it once
	// MediaMTX will notice, after a change it would have ignored.
	wroteAt time.Time
	again   *time.Timer
	// writes counts file replacements, for tests.
	writes int
	// extra is when each camera made to record by a rule may stop; cams
	// is the last list Sync had, to apply such a change at once.
	extra map[int64]time.Time
	cams  []store.Camera
	// log keeps on-demand recordings; nil keeps them only in memory.
	recLog RecordLog
	// skipped holds the cameras the last Sync left out, with why.
	skipped map[int64]string
	// proc is what Run knows of the MediaMTX process.
	proc procState
	// ownDir is true when the recordings folder is one of its own, which
	// must hold RecordingsMarker; offlineSince is set while it doesn't.
	ownDir       bool
	offlineSince time.Time
	// clock watches the wall clock between retention sweeps.
	clock clockWatch
	// early is, by camera, the end of the newest recording the storage
	// guard deleted before its retention was up.
	early map[int64]time.Time
	// unreadableTo is how far the storage guard has checked recordings for
	// files MediaMTX cannot read (see removeUnreadable). Only the guard's
	// goroutine uses it.
	unreadableTo time.Time
	// unchecked are the recordings the storage guard could not read on its
	// last pass, by path (see removeUnreadable).
	unchecked map[string]unchecked
	// diskSpace reads free space; nil uses DiskSpace. Tests replace it.
	diskSpace func(dir string) (Disk, error)
}

// RecordLog keeps the stretches cameras record on demand (RecordFor), so
// that the sweep keeps that video on cameras that record on motion, and
// a restart carries an unfinished one on. *store.Store is one.
type RecordLog interface {
	AddRecordingWindow(ctx context.Context, cameraID int64, from, until time.Time) error
	EndRecordingWindows(ctx context.Context, cameraID int64, at time.Time) error
}

// SetRecordLog has RecordFor and StopRecordingFor keep their stretches in l.
func (m *Manager) SetRecordLog(l RecordLog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recLog = l
}

// Resume carries on recordings RecordFor started before a restart: each
// camera records until its time. Call it before the first Sync.
func (m *Manager) Resume(until map[int64]time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.extra == nil {
		m.extra = map[int64]time.Time{}
	}
	now := time.Now()
	for id, t := range until {
		if t.After(now) && t.After(m.extra[id]) {
			m.extra[id] = t
		}
	}
}

// logTimeout bounds writing an on-demand recording to the database.
const logTimeout = 5 * time.Second

type procState struct {
	running bool
	since   time.Time
	// exits are when it stopped, within RestartWindow; lastErr is why it
	// last stopped.
	exits   []time.Time
	lastErr string
}

// RestartWindow is how far back Process counts the times MediaMTX stopped.
const RestartWindow = 10 * time.Minute

// Process is how the MediaMTX process is doing.
type Process struct {
	// Running is true while the process runs.
	Running bool `json:"running"`
	// Since is when it last started; zero before it has.
	Since time.Time `json:"since,omitzero"`
	// Restarts is how many times it stopped in the last RestartWindow.
	Restarts int `json:"restarts"`
	// LastExit is when it last stopped, and LastError why.
	LastExit  time.Time `json:"last_exit,omitzero"`
	LastError string    `json:"last_error,omitempty"`
}

// Process says how the MediaMTX process is doing.
func (m *Manager) Process() Process {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := Process{Running: m.proc.running, Since: m.proc.since, LastError: m.proc.lastErr}
	cut := time.Now().Add(-RestartWindow)
	for _, t := range m.proc.exits {
		if t.After(cut) {
			p.Restarts++
		}
	}
	if n := len(m.proc.exits); n > 0 {
		p.LastExit = m.proc.exits[n-1]
	}
	return p
}

// started and exited keep Process up to date.
func (m *Manager) started(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proc.running, m.proc.since = true, now
}

func (m *Manager) exited(now time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proc.running = false
	if err != nil {
		m.proc.lastErr = err.Error()
	} else {
		m.proc.lastErr = "it stopped by itself"
	}
	cut := now.Add(-RestartWindow)
	kept := m.proc.exits[:0]
	for _, t := range m.proc.exits {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	m.proc.exits = append(kept, now)
}

// RecordFor makes a camera record for d from now, whatever its switch and
// schedule say; a later call can lengthen it. The recording stops at the
// next schedule check after that (every 20 seconds).
func (m *Manager) RecordFor(cameraID int64, d time.Duration) error {
	m.mu.Lock()
	if m.extra == nil {
		m.extra = map[int64]time.Time{}
	}
	now := time.Now()
	until := now.Add(d)
	if until.After(m.extra[cameraID]) {
		m.extra[cameraID] = until
	}
	cams, rl := m.cams, m.recLog
	m.mu.Unlock()
	if rl != nil {
		// The recording starts whether or not it can be noted; the
		// warning says the sweep may not keep it.
		ctx, cancel := context.WithTimeout(context.Background(), logTimeout)
		err := rl.AddRecordingWindow(ctx, cameraID, now, until)
		cancel()
		if err != nil {
			m.log.Warn("cannot note an on-demand recording; it may not be kept on a camera that records on motion", "camera", cameraID, "err", err)
		}
	}
	if cams == nil {
		return nil // the first schedule check will start it
	}
	return m.Sync(cams)
}

// StopRecordingFor ends recording started by RecordFor at once; the
// camera goes back to its own switch and schedule.
func (m *Manager) StopRecordingFor(cameraID int64) error {
	m.mu.Lock()
	_, had := m.extra[cameraID]
	delete(m.extra, cameraID)
	cams, rl := m.cams, m.recLog
	m.mu.Unlock()
	if had && rl != nil {
		ctx, cancel := context.WithTimeout(context.Background(), logTimeout)
		err := rl.EndRecordingWindows(ctx, cameraID, time.Now())
		cancel()
		if err != nil {
			m.log.Warn("cannot note the end of an on-demand recording", "camera", cameraID, "err", err)
		}
	}
	if !had || cams == nil {
		return nil
	}
	return m.Sync(cams)
}

// RecordingUntil lists the cameras recording because of RecordFor, with
// when each stops.
func (m *Manager) RecordingUntil() map[int64]time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := map[int64]time.Time{}
	for id, until := range m.extra {
		if now.Before(until) {
			out[id] = until
		}
	}
	return out
}

// withExtra returns cams with those a rule made record switched on.
// Call with m.mu held.
func (m *Manager) withExtra(cams []store.Camera) []store.Camera {
	if len(m.extra) == 0 {
		return cams
	}
	now := time.Now()
	out := slices.Clone(cams)
	for i, c := range out {
		until, ok := m.extra[c.ID]
		if !ok {
			continue
		}
		if !now.Before(until) {
			delete(m.extra, c.ID)
			continue
		}
		out[i] = c.AlwaysRecord()
	}
	return out
}

// reloadGap is how long MediaMTX ignores changes to its file after
// reloading it (one second in v1.22, plus a margin).
var reloadGap = 1500 * time.Millisecond

// NewManager prepares the media and recordings folders.
func NewManager(set Settings, log *slog.Logger) (*Manager, error) {
	own := set.RecordingsDir != ""
	set.defaults()
	if err := os.MkdirAll(filepath.Join(set.DataDir, "media"), 0o700); err != nil {
		return nil, err
	}
	if own {
		if err := PrepareRecordingsDir(set.RecordingsDir); err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(set.RecordingsDir, 0o700); err != nil {
		return nil, err
	}
	return &Manager{set: set, log: log, ownDir: own}, nil
}

// ConfigPath is where the MediaMTX configuration is written.
func (m *Manager) ConfigPath() string {
	return filepath.Join(m.set.DataDir, "media", "mediamtx.yml")
}

// Settings returns the effective settings, with defaults filled in.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// SetMaxReaders changes the viewers allowed per stream; call Sync after
// to apply it.
func (m *Manager) SetMaxReaders(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set.MaxReaders = n
}

// SetICEServers changes the STUN servers; call Sync after to apply it.
func (m *Manager) SetICEServers(urls []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set.ICEServers = urls
}

// Sync rewrites the configuration for the cameras when it has changed.
// The file is replaced atomically and MediaMTX reloads it.
func (m *Manager) Sync(cams []store.Camera) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.syncLocked(cams)
}

// syncLocked is Sync with m.mu held.
func (m *Manager) syncLocked(cams []store.Camera) error {
	m.cams = cams
	set := m.set
	set.noRecording = !m.offlineSince.IsZero()
	cfg, skipped := RenderConfig(set, m.withExtra(cams))
	for id, why := range skipped {
		if m.skipped[id] != why {
			m.log.Warn("camera left out of live video and recording: its stream address can't be used", "camera", id, "err", why)
		}
	}
	m.skipped = skipped
	if bytes.Equal(cfg, m.written) {
		return nil
	}
	if err := m.write(cfg); err != nil {
		return err
	}
	m.written = cfg
	m.makeRecordingFolders(cams)
	m.log.Info("media configuration updated", "streams", len(Paths(cams)))
	return nil
}

// Skipped lists the cameras left out of live video and recording because
// MediaMTX can't use their stream address, with why, by camera ID.
func (m *Manager) Skipped() map[int64]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]string, len(m.skipped))
	for id, why := range m.skipped {
		out[id] = why
	}
	return out
}

// CheckRecordingsDisk looks for RecordingsMarker in a recordings folder
// of its own. A disk that drops out (a USB, iSCSI or network disk that
// unmounts) leaves an empty folder where it was mounted; recording on
// into it would fill the system disk and hide the video under the disk
// once it is back. So while the marker is missing every camera's
// recording is switched off, and switched on again when it is back. It
// reports whether recordings can be written.
func (m *Manager) CheckRecordingsDisk() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ownDir {
		return true
	}
	_, err := os.Stat(filepath.Join(m.set.RecordingsDir, RecordingsMarker))
	online := err == nil
	if online == m.offlineSince.IsZero() {
		return online
	}
	if online {
		m.log.Info("the recordings disk is back; recording again", "dir", m.set.RecordingsDir)
		m.offlineSince = time.Time{}
	} else {
		m.log.Error("the recordings disk is not connected; recording stopped until it is back", "dir", m.set.RecordingsDir, "err", err)
		m.offlineSince = time.Now()
	}
	if m.cams != nil {
		if err := m.syncLocked(m.cams); err != nil {
			m.log.Error("cannot update the media configuration", "err", err)
		}
	}
	return online
}

// RecordingsOffline reports since when the recordings disk has not been
// connected; zero while it is (or the recordings are on the data disk).
func (m *Manager) RecordingsOffline() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.offlineSince
}

// replaceFile moves tmp over path. On Windows the rename is refused
// ("Access is denied") while MediaMTX has the file open to reload it, so
// it is tried again for up to two seconds.
func replaceFile(tmp, path string) error {
	var err error
	for range 20 {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// makeRecordingFolders creates each recorded stream's folder, so that the
// app's recording timeline gets an empty list for a camera that has not
// finished its first segment, rather than an error. Call with m.mu held.
func (m *Manager) makeRecordingFolders(cams []store.Camera) {
	set := m.set
	set.defaults()
	if _, err := os.Stat(set.RecordingsDir); err != nil || !m.offlineSince.IsZero() {
		return // a disk that is not connected: don't make folders where it mounts
	}
	for _, p := range Paths(cams) {
		if p.Role == "web" {
			continue
		}
		dir := filepath.Join(set.RecordingsDir, p.Path)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			m.log.Warn("cannot create recording folder", "dir", dir, "err", err)
		}
	}
}

// write replaces the file. MediaMTX ignores changes that come within a
// second of its last reload, so cameras added in quick succession would
// stay off until the next change; a change that soon is written again
// once the gap has passed. Call with m.mu held.
func (m *Manager) write(cfg []byte) error {
	tmp := m.ConfigPath() + ".tmp"
	if err := os.WriteFile(tmp, cfg, 0o600); err != nil {
		return err
	}
	if err := replaceFile(tmp, m.ConfigPath()); err != nil {
		return err
	}
	m.writes++
	now := time.Now()
	soon := !m.wroteAt.IsZero() && now.Sub(m.wroteAt) < reloadGap
	m.wroteAt = now
	if m.again != nil {
		m.again.Stop()
		m.again = nil
	}
	if soon {
		var t *time.Timer
		t = time.AfterFunc(reloadGap, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.again != t {
				return // a later write took over
			}
			m.again = nil
			if err := m.write(m.written); err != nil {
				m.log.Error("cannot rewrite media configuration", "err", err)
			}
		})
		m.again = t
	}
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
			m.mu.Lock()
			m.proc.running = false
			m.mu.Unlock()
			return nil
		}
		m.exited(time.Now(), err)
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
	m.started(time.Now())
	m.log.Info("media server started", "pid", cmd.Process.Pid)
	logLines(out, func(line string) { m.log.Info("mediamtx", "msg", redact(line)) }, m.log)
	return cmd.Wait()
}

// maxLogLine is the longest MediaMTX output line logged whole.
const maxLogLine = 1 << 20

// logLines passes each line of MediaMTX's output to line until it ends.
// It reads to the end whatever comes: if nobody read the pipe, MediaMTX
// would block once it filled, and live video and recording with it.
func logLines(out io.Reader, line func(string), log *slog.Logger) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), maxLogLine)
	for sc.Scan() {
		line(sc.Text())
	}
	if err := sc.Err(); err != nil {
		log.Warn("cannot read the media server's output; the rest is not logged", "err", err)
		_, _ = io.Copy(io.Discard, out)
	}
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
		// MediaMTX runs in the media folder, so a relative path would
		// point somewhere else there.
		return filepath.Abs(explicit)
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

// clock gives the time recording schedules are checked against; tests
// replace it.
var clock = time.Now

// RunSchedule keeps the configuration in step with cameras' recording
// schedules, checking every interval until ctx ends. Sync writes only when
// something changed, and MediaMTX starts or stops recording a path without
// dropping its live stream.
func (m *Manager) RunSchedule(ctx context.Context, every time.Duration, cameras func(context.Context) ([]store.Camera, error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cams, err := cameras(ctx)
			if err == nil {
				err = m.Sync(cams)
			}
			if err != nil {
				m.log.Warn("cannot apply recording schedules", "err", err)
			}
		}
	}
}
