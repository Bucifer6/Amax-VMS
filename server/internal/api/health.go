package api

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The health check looks at every part the system needs (cameras,
// recording, the recordings disk, the media server, integrations, access
// systems, camera clocks, the certificate and backups) and lists what is
// wrong, so operators see every failing part in one place. The health
// monitor runs it every healthInterval and publishes HealthProblemRaised
// when a problem has lasted healthDebounce, and HealthProblemResolved
// when one it raised clears.

// Health events. Operators and admins get them live; rules can start on
// either (store.RuleHealthProblem, store.RuleHealthResolved).
const (
	HealthProblemRaised   = store.RuleHealthProblem  // "health.problem"
	HealthProblemResolved = store.RuleHealthResolved // "health.resolved"
)

// Problem severities: critical when video or evidence is being lost now,
// warning when something is at risk or degraded.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
)

// Integration and access system states on the health page.
const (
	LinkConnected    = "connected"
	LinkDisconnected = "disconnected"
	LinkSilent       = "silent"
	LinkOff          = "off"
)

var (
	// healthInterval is how often the monitor checks.
	healthInterval = 30 * time.Second
	// healthDebounce is how long a problem must last before it is raised,
	// so a camera rebooting or the media server restarting doesn't.
	healthDebounce = 60 * time.Second
	// healthUsageAge is how old the count of recordings on disk may be;
	// counting walks every recording file.
	healthUsageAge = 5 * time.Minute
)

// Thresholds for the checks.
const (
	// mediaRestartsProblem stops of the media server within
	// media.RestartWindow mean it keeps crashing.
	mediaRestartsProblem = 3
	// certificateWarning is how long before the certificate expires the
	// health page warns.
	certificateWarning = 30 * 24 * time.Hour
	// backupWarning is how old the last settings backup may be.
	backupWarning = 30 * 24 * time.Hour
)

// HealthProblem is one thing wrong.
type HealthProblem struct {
	// Key names the problem and stays the same while it lasts, such as
	// "camera.offline:3"; health events carry it.
	Key      string `json:"key"`
	Severity string `json:"severity"`
	Area     string `json:"area"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	// CameraID, IntegrationID and AccessSystemID say what it is about,
	// for the app to open; 0 (left out) for none.
	CameraID       int64 `json:"camera_id,omitempty"`
	IntegrationID  int64 `json:"integration_id,omitempty"`
	AccessSystemID int64 `json:"access_system_id,omitempty"`
	// Since is when it began: for a quiet integration its last message,
	// for a stopped media server when it stopped answering, otherwise
	// when the monitor first saw it.
	Since *time.Time `json:"since,omitempty"`
	// Actions are what the signed-in user can do about it from System
	// health (ActionAcceptClock); left out when nothing.
	Actions []string `json:"actions,omitempty"`

	// began is when the check knows the problem began; zero when only the
	// monitor can tell.
	began time.Time
	// restored marks a problem raised before the server restarted and not
	// seen since.
	restored bool
	// cameras are the cameras linked to an integration's points or an
	// access system's doors: a user limited to some cameras sees the
	// problem when one of them is theirs.
	cameras []int64
}

// ActionAcceptClock is the action on the storage.clock problem: an admin
// says the server's new time is right (POST /api/v1/system/clock/accept).
const ActionAcceptClock = "accept_clock"

// HealthCameras counts cameras by state.
type HealthCameras struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
	// Recording counts the cameras whose main stream is being recorded;
	// NotRecording those that should be recording now but aren't (an
	// offline camera that should record is counted); RecordingOff those
	// not meant to record now (switched off, or outside their schedule).
	Recording    int `json:"recording"`
	NotRecording int `json:"not_recording"`
	RecordingOff int `json:"recording_off"`
}

// HealthStorage is the recording disks: as one pool, and each disk.
type HealthStorage struct {
	// Available is false when the server has no media server, so records
	// nothing, or the disk can't be read (Error says why).
	Available bool   `json:"available"`
	Total     uint64 `json:"total"`
	Free      uint64 `json:"free"`
	// MinFree is the free space the storage guard keeps by deleting the
	// oldest recordings early.
	MinFree         uint64 `json:"min_free"`
	RecordingsBytes int64  `json:"recordings_bytes"`
	// PerDay estimates what the cameras record in a day, from what is
	// kept.
	PerDay int64 `json:"per_day"`
	// DaysHeldEstimate is how many days of recordings the disk holds at
	// that rate; null when nothing has been recorded yet.
	DaysHeldEstimate *int `json:"days_held_estimate"`
	// RetentionTargetDays is the longest any camera is set to keep its
	// recordings.
	RetentionTargetDays int `json:"retention_target_days"`
	// RetentionMet says the disk can hold every camera's retention at
	// today's rate; true when there is no rate yet.
	RetentionMet bool `json:"retention_met"`
	// OfflineSince is when the recordings disk of its own was found not
	// connected, while it isn't; recording is off until it is back.
	OfflineSince *time.Time `json:"offline_since,omitempty"`
	// DeletingPausedSince is when deleting recordings past their
	// retention was paused because the server's clock jumped forward.
	DeletingPausedSince *time.Time `json:"deleting_paused_since,omitempty"`
	Error               string     `json:"error,omitempty"`
	// Disks are the recording disks (build step 7); the figures above
	// add up those that take recordings. NotRecording counts the cameras
	// with a recorded stream that no disk can take or that writes nothing.
	Disks        []HealthDisk `json:"disks"`
	NotRecording int          `json:"not_recording"`
}

// HealthDisk is one recording disk in the health overview. Path is given
// to admins only.
type HealthDisk struct {
	ID              int64      `json:"id"`
	Label           string     `json:"label"`
	Path            string     `json:"path,omitempty"`
	State           string     `json:"state"`
	Reason          string     `json:"reason"`
	StateSince      *time.Time `json:"state_since"`
	Total           *uint64    `json:"total"`
	Free            *uint64    `json:"free"`
	Reserve         uint64     `json:"reserve"`
	RecordingsBytes int64      `json:"recordings_bytes"`
}

// HealthIntegration is one integration's link.
type HealthIntegration struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind is the integration's type: serial, mqtt or http.
	Kind string `json:"kind"`
	// PointKind is what its points are by default, such as smoke.
	PointKind string `json:"point_kind"`
	// State is connected, disconnected, silent (nothing received within
	// SilentMinutes) or off (turned off). An HTTP integration has no link
	// of its own, so it is connected while it is on.
	State         string     `json:"state"`
	LastMessageAt *time.Time `json:"last_message_at"`
	SilentMinutes int        `json:"silent_minutes"`
	Error         string     `json:"error,omitempty"`

	cameras []int64
}

// HealthAccessSystem is one access control system's link.
type HealthAccessSystem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind is push (it sends events with its token) or the kind of
	// system the server connects to (2n, net2, acm).
	Kind string `json:"kind"`
	// State is connected, disconnected, silent or off (turned off). A
	// system that sends events has no link the server can see, so it is
	// connected while it is on, unless it has sent nothing within
	// SilentMinutes.
	State string `json:"state"`
	// LastEventAt is its last door event; LastContactAt the last time it
	// sent anything or answered the server.
	LastEventAt   *time.Time `json:"last_event_at"`
	LastContactAt *time.Time `json:"last_contact_at"`
	SilentMinutes int        `json:"silent_minutes"`
	Error         string     `json:"error,omitempty"`

	cameras []int64
}

// HealthMediaServer is the media server (MediaMTX), which carries all
// live video and recording.
type HealthMediaServer struct {
	// Installed is false when MediaMTX is not beside the server.
	Installed bool `json:"installed"`
	// Running is true while it answers.
	Running bool `json:"running"`
	// CheckedAt is when it last answered; DownSince when it stopped.
	CheckedAt *time.Time `json:"checked_at"`
	DownSince *time.Time `json:"down_since"`
	// Restarts is how many times it stopped in the last 10 minutes.
	Restarts int    `json:"restarts"`
	Error    string `json:"error,omitempty"`
}

// HealthCertificate is the server's TLS certificate.
type HealthCertificate struct {
	ExpiresAt *time.Time `json:"expires_at"`
}

// HealthServer is the server itself.
type HealthServer struct {
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
}

// HealthOverview is GET /api/v1/health/overview.
type HealthOverview struct {
	// Status is ok, warning (only warnings) or critical (any critical
	// problem).
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	// Problems, the most severe first.
	Problems      []HealthProblem      `json:"problems"`
	Cameras       HealthCameras        `json:"cameras"`
	Storage       HealthStorage        `json:"storage"`
	Integrations  []HealthIntegration  `json:"integrations"`
	AccessSystems []HealthAccessSystem `json:"access_systems"`
	MediaServer   HealthMediaServer    `json:"media_server"`
	Certificate   HealthCertificate    `json:"certificate"`
	// LastBackupAt is the last settings backup, from the app or the
	// Admin Tool; null for none.
	LastBackupAt *time.Time   `json:"last_backup_at"`
	AI           AIStatus     `json:"ai"`
	Server       HealthServer `json:"server"`

	// cams is each camera's state, to count a limited user's cameras.
	cams []cameraHealth
	// undecided are the keys of problems this check could not decide,
	// such as storage.retention before the disk in use is first scanned:
	// one raised stays raised, and one pending stays pending.
	undecided []string
}

type cameraHealth struct {
	id                           int64
	online, recording, mayRecord bool
}

// healthMonitor is what the monitor knows between checks.
type healthMonitor struct {
	mu sync.Mutex
	// ran is true once it has checked: from then on the overview lists
	// only the problems it raised.
	ran bool
	// pending is when each problem not yet raised was first seen.
	pending map[string]time.Time
	// raised are the problems raised, with when they began. They are
	// saved, so a restart doesn't raise again what is still wrong.
	raised map[string]HealthProblem
	// settled is when a problem raised before the server restarted, and
	// not seen since, is taken to have cleared. The first checks after a
	// start can miss what is still wrong, such as a camera that isn't
	// recording while it is still connecting.
	settled time.Time
}

// healthOverview answers GET /api/v1/health/overview: the system's
// health, with what a user limited to some cameras may see of it.
func (s *Server) healthOverview(w http.ResponseWriter, r *http.Request) {
	ov, err := s.checkHealth(r.Context(), time.Now())
	if err != nil {
		s.internalError(w, "health check", err)
		return
	}
	s.watch.mu.Lock()
	if s.watch.ran {
		// Only what has lasted, as the events say.
		kept := ov.Problems[:0]
		for _, p := range ov.Problems {
			if raised, ok := s.watch.raised[p.Key]; ok {
				p.Since = raised.Since
				kept = append(kept, p)
			}
		}
		ov.Problems = kept
		// One raised that this check could not decide is still raised.
		for _, key := range ov.undecided {
			raised, ok := s.watch.raised[key]
			if !ok || slices.ContainsFunc(ov.Problems, func(p HealthProblem) bool { return p.Key == key }) {
				continue
			}
			if raised.Detail == "" {
				// Taken up from before a restart, which keeps no detail.
				raised.Detail = "The server is counting the recordings again after a restart, so this is checked again in a few minutes."
			}
			ov.Problems = append(ov.Problems, raised)
		}
		sortProblems(ov.Problems)
	} else {
		// No monitor (yet): everything seen now.
		for i := range ov.Problems {
			ov.Problems[i].Since = timePtr(ov.Problems[i].began)
		}
	}
	s.watch.mu.Unlock()
	visible, err := s.visibleSet(r.Context(), who(r))
	if err != nil {
		s.internalError(w, "health check", err)
		return
	}
	if visible != nil {
		ov.scope(visible)
	}
	if !who(r).Role.AtLeast(store.RoleAdmin) {
		// Each action so far is an admin's.
		for i := range ov.Problems {
			ov.Problems[i].Actions = nil
		}
		// Where each disk is, only admins see.
		for i := range ov.Storage.Disks {
			ov.Storage.Disks[i].Path = ""
		}
	}
	ov.Status = healthStatus(ov.Problems)
	writeJSON(w, http.StatusOK, ov)
}

// healthStatus sums problems up: critical, warning or ok.
func healthStatus(problems []HealthProblem) string {
	status := "ok"
	for _, p := range problems {
		if p.Severity == SeverityCritical {
			return SeverityCritical
		}
		status = SeverityWarning
	}
	return status
}

// scope keeps what a user who sees only the visible cameras may see:
// their cameras' problems and counts, the integrations and access
// systems linked to their cameras, and the problems of the server as a
// whole.
func (ov *HealthOverview) scope(visible map[int64]bool) {
	anyVisible := func(ids []int64) bool { return slices.ContainsFunc(ids, func(id int64) bool { return visible[id] }) }
	ov.Problems = slices.DeleteFunc(ov.Problems, func(p HealthProblem) bool {
		switch {
		case p.CameraID != 0:
			return !visible[p.CameraID]
		case p.Area == store.HealthIntegrations || p.Area == store.HealthAccess:
			return !anyVisible(p.cameras)
		}
		return false
	})
	ov.Integrations = slices.DeleteFunc(ov.Integrations, func(in HealthIntegration) bool { return !anyVisible(in.cameras) })
	ov.AccessSystems = slices.DeleteFunc(ov.AccessSystems, func(a HealthAccessSystem) bool { return !anyVisible(a.cameras) })
	ov.cams = slices.DeleteFunc(ov.cams, func(c cameraHealth) bool { return !visible[c.id] })
	ov.Cameras = countCameras(ov.cams)
}

func countCameras(cams []cameraHealth) HealthCameras {
	n := HealthCameras{Total: len(cams)}
	for _, c := range cams {
		if c.online {
			n.Online++
		} else {
			n.Offline++
		}
		switch {
		case c.recording:
			n.Recording++
		case c.mayRecord:
			n.NotRecording++
		default:
			n.RecordingOff++
		}
	}
	return n
}

// RunHealth checks the system's health every 30 seconds until ctx ends,
// raising and resolving problems.
func (s *Server) RunHealth(ctx context.Context) {
	t := time.NewTicker(healthInterval)
	defer t.Stop()
	for {
		s.healthTick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// healthTick checks once. A problem seen for healthDebounce is raised
// with a HealthProblemRaised event; a raised problem no longer seen is
// resolved with a HealthProblemResolved event.
func (s *Server) healthTick(ctx context.Context, now time.Time) {
	s.restoreRaised(ctx, now)
	ov, err := s.checkHealth(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Warn("health check failed", "err", err)
		}
		return
	}
	h := &s.watch
	h.mu.Lock()
	h.ran = true
	var raise, resolve []HealthProblem
	seen := map[string]bool{}
	for _, p := range ov.Problems {
		seen[p.Key] = true
		if was, ok := h.raised[p.Key]; ok {
			p.Since = was.Since
			h.raised[p.Key] = p
			continue
		}
		first, ok := h.pending[p.Key]
		if !ok {
			h.pending[p.Key] = now
			first = now
		}
		if now.Sub(first) < healthDebounce {
			continue
		}
		delete(h.pending, p.Key)
		since := p.began
		if since.IsZero() || since.After(first) {
			since = first
		}
		since = since.UTC()
		p.Since = &since
		h.raised[p.Key] = p
		raise = append(raise, p)
	}
	for _, key := range ov.undecided {
		seen[key] = true
	}
	for key := range h.pending {
		if !seen[key] {
			delete(h.pending, key)
		}
	}
	for key, p := range h.raised {
		if !seen[key] && (!p.restored || !now.Before(h.settled)) {
			delete(h.raised, key)
			resolve = append(resolve, p)
		}
	}
	var keep []store.RaisedHealthProblem
	changed := len(raise) > 0 || len(resolve) > 0
	if changed {
		keep = h.saved()
	}
	h.mu.Unlock()
	sortProblems(resolve)
	for _, p := range raise {
		data := p.eventData()
		data["detail"] = p.Detail
		s.publish(HealthProblemRaised, p.CameraID, data)
	}
	for _, p := range resolve {
		s.publish(HealthProblemResolved, p.CameraID, p.eventData())
	}
	// Saved after the events: a crash in between sends them again, which
	// is better than never.
	if changed {
		if err := s.Store.SetRaisedHealthProblems(ctx, keep); err != nil && ctx.Err() == nil {
			s.Log.Warn("cannot save the raised health problems", "err", err)
		}
	}
}

// restoreRaised takes up, before the monitor's first check, the problems
// it had raised before the server restarted. One still there stays raised
// without a new event; one that has cleared is resolved, once the first
// minute's checks have had the chance to see it.
func (s *Server) restoreRaised(ctx context.Context, now time.Time) {
	h := &s.watch
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending != nil {
		return
	}
	h.pending, h.raised = map[string]time.Time{}, map[string]HealthProblem{}
	h.settled = now.Add(healthDebounce)
	list, err := s.Store.RaisedHealthProblems(ctx)
	if err != nil {
		s.Log.Warn("cannot read the health problems raised before the restart", "err", err)
		return
	}
	for _, r := range list {
		since := r.Since.UTC()
		h.raised[r.Key] = HealthProblem{Key: r.Key, Severity: r.Severity, Area: r.Area, Title: r.Title,
			CameraID: r.CameraID, IntegrationID: r.IntegrationID, AccessSystemID: r.AccessSystemID,
			Since: &since, cameras: r.Cameras, restored: true}
	}
}

// saved is what is kept of the raised problems, by key. h.mu is held.
func (h *healthMonitor) saved() []store.RaisedHealthProblem {
	out := make([]store.RaisedHealthProblem, 0, len(h.raised))
	for _, p := range h.raised {
		r := store.RaisedHealthProblem{Key: p.Key, Severity: p.Severity, Area: p.Area, Title: p.Title,
			CameraID: p.CameraID, IntegrationID: p.IntegrationID, AccessSystemID: p.AccessSystemID, Cameras: p.cameras}
		if p.Since != nil {
			r.Since = *p.Since
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b store.RaisedHealthProblem) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// quietFrom is when a link that should send something every so often is
// quiet from: its last message, or the server's start when that is later,
// as the server heard nothing before it started. One raised as quiet,
// before a restart too, stays quiet from when it went quiet, so the
// restart neither clears it nor raises it again later.
func (s *Server) quietFrom(key string, last time.Time) time.Time {
	s.watch.mu.Lock()
	p, raised := s.watch.raised[key]
	s.watch.mu.Unlock()
	from := s.Started
	if raised && p.Since != nil {
		from = *p.Since
	}
	if last.After(from) {
		return last
	}
	return from
}

// eventData is what health events say about a problem. Problems of
// integrations and access systems carry the cameras linked to them, so
// users limited to some cameras get only theirs.
func (p HealthProblem) eventData() map[string]any {
	data := map[string]any{"key": p.Key, "area": p.Area, "severity": p.Severity, "title": p.Title}
	if p.Since != nil {
		data["since"] = *p.Since
	}
	if p.IntegrationID != 0 {
		data["integration_id"] = p.IntegrationID
	}
	if p.AccessSystemID != 0 {
		data["access_system_id"] = p.AccessSystemID
	}
	if p.Area == store.HealthIntegrations || p.Area == store.HealthAccess {
		data["cameras"] = append([]int64{}, p.cameras...)
	}
	return data
}

// diskProblemKey keys a problem of the recordings disk by the recording
// disk it is, as "storage.full:1": the key store.EnsureFirstDisk renames
// such a problem to at an upgrade, so it stays raised. Without a disk
// the key is the bare one, as before recording disks.
func (s *Server) diskProblemKey(key string) string {
	if s.RecordingsDisk > 0 {
		return store.DiskProblemKey(key, s.RecordingsDisk)
	}
	return key
}

// sortProblems puts the most severe first, then by area and title.
func sortProblems(list []HealthProblem) {
	rank := func(sev string) int {
		if sev == SeverityCritical {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(list, func(a, b HealthProblem) int {
		return cmp.Or(
			cmp.Compare(rank(a.Severity), rank(b.Severity)),
			cmp.Compare(slices.Index(store.HealthAreas, a.Area), slices.Index(store.HealthAreas, b.Area)),
			strings.Compare(a.Title, b.Title),
			strings.Compare(a.Key, b.Key),
		)
	})
}

// checkHealth looks at every part of the system now. It lists every
// problem it finds, whether or not it has lasted.
func (s *Server) checkHealth(ctx context.Context, now time.Time) (*HealthOverview, error) {
	ov := &HealthOverview{
		CheckedAt:     now.UTC(),
		Problems:      []HealthProblem{},
		Integrations:  []HealthIntegration{},
		AccessSystems: []HealthAccessSystem{},
		AI:            s.AI,
		Server:        HealthServer{Version: Version, StartedAt: s.Started},
	}
	add := func(p HealthProblem) { ov.Problems = append(ov.Problems, p) }
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return nil, err
	}
	running := s.checkMedia(ov, len(cams) > 0, add)
	s.checkRecordedVideo(add)
	s.checkCameras(ov, cams, running, now, add)
	s.checkMoves(cams, add)
	s.checkRelays(add)
	if err := s.checkStorage(ov, cams, add); err != nil {
		return nil, err
	}
	if err := s.checkIntegrations(ctx, ov, now, add); err != nil {
		return nil, err
	}
	if err := s.checkAccess(ctx, ov, now, add); err != nil {
		return nil, err
	}
	if err := s.checkClocks(ctx, cams, add); err != nil {
		return nil, err
	}
	s.checkCertificate(ov, now, add)
	if err := s.checkBackup(ctx, ov, len(cams) > 0, now, add); err != nil {
		return nil, err
	}
	sortProblems(ov.Problems)
	ov.Status = healthStatus(ov.Problems)
	return ov, nil
}

// checkMedia looks at the media server and reports whether it runs.
func (s *Server) checkMedia(ov *HealthOverview, haveCameras bool, add func(HealthProblem)) bool {
	if s.Media == nil {
		if haveCameras {
			add(HealthProblem{Key: "media.missing", Severity: SeverityCritical, Area: store.HealthServer,
				Title:  "Live video and recording are off",
				Detail: "The media server (MediaMTX) is not installed beside the server, so no camera can show live video or record. Recordings already made still play and export."})
		}
		return false
	}
	ms := &ov.MediaServer
	ms.Installed = true
	proc := s.Media.Process()
	ms.Restarts = proc.Restarts
	ms.Running = proc.Running
	var downSince time.Time
	if s.Monitor != nil {
		st := s.Monitor.State()
		ms.Running, ms.Error = st.Running, st.Error
		ms.CheckedAt, ms.DownSince = timePtr(st.CheckedAt), timePtr(st.DownSince)
		downSince = st.DownSince
	}
	if ms.Error == "" && !ms.Running {
		ms.Error = proc.LastError
	}
	switch {
	case !ms.Running:
		add(HealthProblem{Key: "media.down", Severity: SeverityCritical, Area: store.HealthServer, began: downSince,
			Title:  "The media server has stopped",
			Detail: "No camera can show live video or record. The server keeps trying to start it again; its log says why it stopped."})
	case proc.Restarts >= mediaRestartsProblem:
		add(HealthProblem{Key: "media.restarting", Severity: SeverityCritical, Area: store.HealthServer,
			Title:  "The media server keeps stopping",
			Detail: fmt.Sprintf("It stopped %d times in the last 10 minutes, so recordings have gaps. The server's log says why.", proc.Restarts)})
	}
	return ms.Running
}

// checkRecordedVideo reports when the server can't serve recorded video
// on the playback port, so recordings can't be played though export
// works (export reads them in the server itself, from build step 3b),
// and so do live video and recording when MediaMTX is installed (from
// build step 3c the service runs without it too). Until build step 3a
// MediaMTX served it, so such a failure stopped MediaMTX and raised
// media.down; the server's own recorded-video service keeps trying
// instead (serveRecordedVideo in cmd/amaxvms), and this says so while
// it can't.
func (s *Server) checkRecordedVideo(add func(HealthProblem)) {
	if s.Recordings == nil {
		return
	}
	l := s.Recordings.Listening()
	if l.Up || l.Err == nil {
		return
	}
	port := l.Addr
	if _, p, err := net.SplitHostPort(l.Addr); err == nil {
		port = p
	}
	// Without MediaMTX there is no live video or recording to carry on
	// (media.missing says so), so only export is mentioned.
	carryOn := "Live video, recording and export carry on."
	if s.Media == nil {
		carryOn = "Export still works."
	}
	add(HealthProblem{Key: "playback.down", Severity: SeverityCritical, Area: store.HealthServer, began: l.Since,
		Title: "Recorded video can't be served on port " + port,
		Detail: fmt.Sprintf("Recordings can't be played, because the server can't listen on port %s (%v). "+
			"Another program may be using the port, or the system may keep it for itself. "+
			"The server keeps trying, and playback works again by itself once it can listen. %s", port, l.Err, carryOn)})
}

// checkCameras finds cameras offline, and cameras that should be
// recording but aren't. While the media server is down, every camera is
// offline, but that is one problem, not one per camera.
func (s *Server) checkCameras(ov *HealthOverview, cams []store.Camera, running bool, now time.Time, add func(HealthProblem)) {
	paths := map[string]media.PathStatus{}
	var manual map[int64]time.Time
	if running {
		if s.Monitor != nil {
			for _, st := range s.Monitor.Status() {
				paths[st.Path] = st
			}
		}
		if rec := s.recorder(); rec != nil {
			manual = rec.RecordingUntil()
		}
	}
	var skipped map[int64]string
	if s.Media != nil {
		skipped = s.Media.Skipped()
	}
	// The streams the recording disks' freshness check and watchdog found
	// writing nothing, though MediaMTX says they record (build step 6).
	var notRec map[string]media.NotRecording
	if running {
		notRec = s.planStatus().NotRecording
	}
	for _, c := range cams {
		st := paths[media.PathName(c.ID, "hi")]
		_, extra := manual[c.ID]
		ch := cameraHealth{id: c.ID, online: st.Online, recording: st.Recording, mayRecord: extra || c.RecordingAt(now)}
		nr, stale := notRec[media.PathName(c.ID, "hi")]
		if !stale {
			nr, stale = notRec[media.PathName(c.ID, "lo")]
		}
		if stale {
			ch.recording = false
		}
		ov.cams = append(ov.cams, ch)
		if !running {
			continue
		}
		switch why, bad := skipped[c.ID]; {
		case bad:
			add(HealthProblem{Key: fmt.Sprintf("camera.stream:%d", c.ID), Severity: SeverityCritical, Area: store.HealthCameras, CameraID: c.ID,
				Title:  c.Name + " has a stream the server can't use",
				Detail: "The media server can't pull its video (" + why + "), so that video is not shown live or recorded. Replace the camera to read its streams again."})
		case !ch.online:
			add(HealthProblem{Key: fmt.Sprintf("camera.offline:%d", c.ID), Severity: SeverityCritical, Area: store.HealthCameras, CameraID: c.ID,
				Title:  c.Name + " is offline",
				Detail: "The server gets no video from this camera. Check its power and network cable."})
		case ch.mayRecord && stale:
			detail := fmt.Sprintf("MediaMTX says it records, but no new video has reached “%s” for %s. Check the disk and the server's log.",
				nr.Disk, plainDuration(now.Sub(nr.Since)))
			if nr.Stuck {
				detail = fmt.Sprintf("It did not start recording on “%s” after moving there from a disk that failed, and the media server was restarted "+
					"for another camera not long before. Check the disk and the server's log.", nr.Disk)
			}
			add(HealthProblem{Key: fmt.Sprintf("recording.stopped:%d", c.ID), Severity: SeverityCritical, Area: store.HealthRecording, CameraID: c.ID,
				began: nr.Since, Title: c.Name + " is not recording", Detail: detail})
		case ch.mayRecord && !ch.recording:
			add(HealthProblem{Key: fmt.Sprintf("recording.stopped:%d", c.ID), Severity: SeverityCritical, Area: store.HealthRecording, CameraID: c.ID,
				Title:  c.Name + " is not recording",
				Detail: "It should be recording now, but its video is not being saved. Check the recordings disk and the server's log."})
		}
	}
	ov.Cameras = countCameras(ov.cams)
}

// checkMoves lists the cameras the server did not move to a new address
// after a network change, because the device that took the camera's
// login there did not show it is the same camera. An admin confirms with
// Replace.
func (s *Server) checkMoves(cams []store.Camera, add func(HealthProblem)) {
	for _, c := range cams {
		m := s.moveOf(c.ID)
		if m == nil || m.State != "unconfirmed" {
			continue
		}
		add(HealthProblem{Key: fmt.Sprintf("camera.unconfirmed:%d", c.ID), Severity: SeverityWarning, Area: store.HealthCameras, CameraID: c.ID,
			began:  m.Since,
			Title:  c.Name + " needs its new address confirmed",
			Detail: unconfirmedMessage(m.Address)})
	}
}

// checkRelays lists the camera outputs a pulse could not switch off.
// They may hold a gate or door open, so each is critical until it is off.
func (s *Server) checkRelays(add func(HealthProblem)) {
	w, ok := s.Relays.(relayWatcher)
	if !ok {
		return
	}
	for _, r := range w.StuckRelays() {
		add(HealthProblem{Key: fmt.Sprintf("relay.stuck:%d:%s", r.Camera.ID, r.Token), Severity: SeverityCritical, Area: store.HealthCameras,
			CameraID: r.Camera.ID, began: r.Since,
			Title: fmt.Sprintf("%s's output %s may still be on", r.Camera.Name, r.Token),
			Detail: fmt.Sprintf("A timed switch-on ended, but the camera did not switch the output off (%v), so a gate, door or light on it may still be on. "+
				"The server keeps trying. Check the camera, and switch the output off by hand if you can.", r.Err)})
	}
}

// checkStorage looks at the recording disks: whether they can be read
// and written, whether they are full, and whether the disk in use can
// hold every camera's retention. With the recording disks (Disks) it reads
// only what their probes and scans last found (checkDiskStorage); without
// them, in tests, it reads the one recordings folder of the media manager,
// as before recording disks.
func (s *Server) checkStorage(ov *HealthOverview, cams []store.Camera, add func(HealthProblem)) error {
	if s.Disks != nil {
		s.checkDiskStorage(ov, cams, add)
		return nil
	}
	if s.Media == nil {
		return nil
	}
	st := &ov.Storage
	st.RetentionMet = true
	defaultDays := s.Media.Settings().RetentionDays
	retention := func(c store.Camera) int {
		if c.RetentionDays > 0 {
			return c.RetentionDays
		}
		return defaultDays
	}
	st.RetentionTargetDays = defaultDays
	if len(cams) > 0 {
		st.RetentionTargetDays = 0
		for _, c := range cams {
			st.RetentionTargetDays = max(st.RetentionTargetDays, retention(c))
		}
	}
	if since := s.Media.RecordingsOffline(); !since.IsZero() {
		// What is there now is the folder the disk mounts on, on another
		// disk: its space says nothing about the recordings disk.
		st.OfflineSince = timePtr(since)
		st.Error = "the recordings disk is not connected"
		add(HealthProblem{Key: s.diskProblemKey("storage.offline"), Severity: SeverityCritical, Area: store.HealthStorage, began: since,
			Title: "The recordings disk is not connected",
			Detail: fmt.Sprintf("No camera is recording. The folder %s has lost its %s file, so its disk has dropped out. "+
				"Connect the disk again and recording starts by itself.", s.Media.RecordingsDir(), media.RecordingsMarker)})
		return nil
	}
	if jump := s.Media.RetentionPaused(); jump.Paused {
		st.DeletingPausedSince = timePtr(jump.Since)
		add(clockProblem(jump))
	}
	if u := s.Media.UncheckedRecordings(); u.Count > 0 {
		add(uncheckedProblem(u))
	}
	if n, aside := s.Media.SetAsideRecordings(); n > 0 {
		add(setAsideProblem(n, aside))
	}
	dir := s.Media.RecordingsDir()
	d, err := media.DiskSpace(dir)
	if err != nil {
		st.Error = err.Error()
		add(HealthProblem{Key: s.diskProblemKey("storage.unreadable"), Severity: SeverityCritical, Area: store.HealthStorage,
			Title:  "The recordings disk can't be read",
			Detail: "The server can't read the disk recordings go on, so cameras may not be recording. Check the disk is connected and working."})
		return nil
	}
	st.Available = true
	st.Total, st.Free = d.Total, d.Free
	st.MinFree = s.MinFree
	if st.MinFree == 0 {
		st.MinFree = media.MinFree(d)
	}
	// The storage guard deletes the oldest recordings once a minute to
	// keep MinFree, so a disk that is always full hovers around it; that
	// is the retention warning below. Under half of it, the guard can't
	// keep up (bookmarked recordings or other files fill the disk) and
	// recording is about to stop.
	early := s.Media.DeletedEarly()
	for _, c := range cams {
		days := retention(c)
		e, ok := early[c.ID]
		if !ok || days <= 0 || time.Since(e.To) >= time.Duration(days)*24*time.Hour {
			continue
		}
		kept := int(time.Since(e.To).Hours()/24 + 0.5)
		add(HealthProblem{Key: fmt.Sprintf("storage.short:%d", c.ID), Severity: SeverityWarning, Area: store.HealthStorage, CameraID: c.ID,
			Title: fmt.Sprintf("%s keeps less than %s", c.Name, plainDays(days)),
			Detail: fmt.Sprintf("The disk filled up, so its recordings from before %s were deleted early: it holds about %s. "+
				"Add disk space or keep recordings for less time.", e.To.Local().Format("2 Jan 2006 15:04"), plainDays(kept))})
	}
	if d.Free < st.MinFree/2 {
		add(HealthProblem{Key: s.diskProblemKey("storage.full"), Severity: SeverityCritical, Area: store.HealthStorage,
			Title: "The recordings disk is full",
			Detail: fmt.Sprintf("Only %s is free, and deleting the oldest recordings can't free more, so recording may stop. "+
				"Bookmarked recordings or other files may fill the disk: free some space or add more.", plainBytes(d.Free))})
	}
	usage, err := s.usage.get(dir, healthUsageAge)
	if err != nil {
		s.Log.Warn("health check: cannot count recordings", "err", err)
		st.Error = "the recordings could not be counted: " + err.Error()
		return nil
	}
	perCam, _ := cameraStorage(cams, usage)
	for _, u := range usage {
		st.RecordingsBytes += u.Bytes
	}
	byID := map[int64]store.Camera{}
	for _, c := range cams {
		byID[c.ID] = c
	}
	var needed int64
	for _, pc := range perCam {
		st.PerDay += pc.PerDay
		needed += pc.PerDay * int64(retention(byID[pc.CameraID]))
	}
	if st.PerDay <= 0 {
		return nil
	}
	// What the disk can hold: what is recorded now, plus the free space
	// above what the guard keeps.
	capacity := st.RecordingsBytes + int64(d.Free) - int64(st.MinFree)
	days := int(max(capacity, 0) / st.PerDay)
	st.DaysHeldEstimate = &days
	st.RetentionMet = needed <= capacity
	if !st.RetentionMet {
		add(HealthProblem{Key: "storage.retention", Severity: SeverityWarning, Area: store.HealthStorage,
			Title: fmt.Sprintf("The disk can't keep %s of recordings", plainDays(st.RetentionTargetDays)),
			Detail: fmt.Sprintf("At today's rate it holds about %s, so the oldest recordings will go before their time. Add disk space or keep recordings for less time.",
				plainDays(days))})
	}
	return nil
}

// checkIntegrations finds integrations whose link is down, and those
// that have gone quiet for longer than their admin expects.
func (s *Server) checkIntegrations(ctx context.Context, ov *HealthOverview, now time.Time, add func(HealthProblem)) error {
	list, err := s.Store.Integrations(ctx, false)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	points, err := s.Store.Points(ctx, 0)
	if err != nil {
		return err
	}
	linked := map[int64][]int64{}
	for _, p := range points {
		linked[p.IntegrationID] = append(linked[p.IntegrationID], p.Cameras...)
	}
	var status map[int64]integrationsStatus
	if s.Integrations != nil {
		status = map[int64]integrationsStatus{}
		for id, st := range s.Integrations.Status() {
			status[id] = integrationsStatus{connected: st.Connected, err: st.Error, last: st.LastMessage, saveErr: st.SaveError, saveSince: st.SaveFailingSince}
		}
	}
	for _, in := range list {
		cams := compactIDs(linked[in.ID])
		h := HealthIntegration{ID: in.ID, Name: in.Name, Kind: in.Type, PointKind: in.Config.Kind, State: LinkConnected,
			SilentMinutes: in.Config.SilentMinutes, cameras: cams}
		var last time.Time
		if in.LastMessage != nil {
			last = *in.LastMessage
		}
		st, running := status[in.ID]
		if st.last.After(last) {
			last = st.last
		}
		h.LastMessageAt = timePtr(last)
		switch {
		case !in.Enabled:
			h.State = LinkOff
		case in.Type != store.IntegrationHTTP && (!running || !st.connected):
			h.State, h.Error = LinkDisconnected, st.err
			detail := "Its points can't change and its alarms won't come in. The server keeps trying to reconnect."
			if st.err != "" {
				detail += " Last error: " + st.err + "."
			}
			add(HealthProblem{Key: fmt.Sprintf("integration.disconnected:%d", in.ID), Severity: SeverityWarning, Area: store.HealthIntegrations,
				IntegrationID: in.ID, cameras: cams, Title: in.Name + " is not connected", Detail: detail})
		case in.Config.SilentMinutes > 0:
			key := fmt.Sprintf("integration.silent:%d", in.ID)
			from := s.quietFrom(key, last)
			window := time.Duration(in.Config.SilentMinutes) * time.Minute
			if !from.IsZero() && now.Sub(from) > window {
				h.State = LinkSilent
				add(HealthProblem{Key: key, Severity: SeverityWarning, Area: store.HealthIntegrations,
					IntegrationID: in.ID, cameras: cams, began: from,
					Title: in.Name + " has gone quiet",
					Detail: fmt.Sprintf("Nothing has come from it for %s, and it should send something at least every %s. Check the panel or system and its link.",
						plainDuration(now.Sub(from)), plainDuration(window))})
			}
		}
		if in.Enabled && st.saveErr != "" {
			add(cannotSave(in, st, cams))
		}
		ov.Integrations = append(ov.Integrations, h)
	}
	return nil
}

type integrationsStatus struct {
	connected bool
	err       string
	last      time.Time
	// saveErr is why the last point or alarm it sent couldn't be saved,
	// since saveSince; "" when the last save worked.
	saveErr   string
	saveSince time.Time
}

// cannotSave is the problem of an integration whose points or alarms the
// server couldn't save, such as when the database refuses them. Its
// alarms may not have come in, so it is critical. It clears when a save
// works again.
func cannotSave(in store.Integration, st integrationsStatus, cams []int64) HealthProblem {
	again := "A panel can't send a line again, so once saving works, check its points at the panel."
	if in.Type == store.IntegrationMQTT {
		// Only a QoS 1 message waits for its acknowledgement; one sent
		// with QoS 0 comes once.
		again = "The broker sends QoS 1 messages again until they are saved. QoS 0 messages are lost, so once saving works, check its points."
	}
	return HealthProblem{Key: fmt.Sprintf("integration.cannot_save:%d", in.ID), Severity: SeverityCritical, Area: store.HealthIntegrations,
		IntegrationID: in.ID, cameras: cams, began: st.saveSince,
		Title: in.Name + "'s points can't be saved",
		Detail: "The server couldn't save the last change it sent (" + st.saveErr + "), so its points may be out of date and its alarms may not have come in. " +
			again + " Check the server's disk and log. This clears once a save works."}
}

// checkAccess finds access systems the server connects to that it can't
// reach, and systems that send their events that have gone quiet for
// longer than their admin expects.
func (s *Server) checkAccess(ctx context.Context, ov *HealthOverview, now time.Time, add func(HealthProblem)) error {
	list, err := s.Store.AccessSystems(ctx)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	doors, err := s.Store.Doors(ctx)
	if err != nil {
		return err
	}
	lastEvents, err := s.Store.LastDoorEvents(ctx)
	if err != nil {
		return err
	}
	linked := map[int64][]int64{}
	for _, d := range doors {
		linked[d.SystemID] = append(linked[d.SystemID], d.Cameras...)
	}
	var status map[int64]accessStatus
	if s.Access != nil {
		status = map[int64]accessStatus{}
		for id, st := range s.Access.Status() {
			status[id] = accessStatus{connected: st.Connected, err: st.Error, lastEvent: st.LastEvent}
		}
	}
	for _, a := range list {
		cams := compactIDs(linked[a.ID])
		kind := a.Kind
		if kind == "" {
			kind = store.AccessPush
		}
		h := HealthAccessSystem{ID: a.ID, Name: a.Name, Kind: kind, State: LinkConnected, LastContactAt: a.LastSeen,
			SilentMinutes: a.SilentMinutes, cameras: cams}
		last := lastEvents[a.ID]
		st := status[a.ID]
		if st.lastEvent.After(last) {
			last = st.lastEvent
		}
		h.LastEventAt = timePtr(last)
		switch {
		case a.Disabled:
			h.State = LinkOff
		case !a.Connected():
			// It sends events with its token: no link to watch, but it
			// can be expected to send something every so often.
			if a.SilentMinutes <= 0 {
				break
			}
			var contact time.Time
			if a.LastSeen != nil {
				contact = *a.LastSeen
			}
			key := fmt.Sprintf("access.silent:%d", a.ID)
			from := s.quietFrom(key, contact)
			window := time.Duration(a.SilentMinutes) * time.Minute
			if !from.IsZero() && now.Sub(from) > window {
				h.State = LinkSilent
				add(HealthProblem{Key: key, Severity: SeverityWarning, Area: store.HealthAccess,
					AccessSystemID: a.ID, cameras: cams, began: from,
					Title: a.Name + " has gone quiet",
					Detail: fmt.Sprintf("Nothing has come from it for %s, and it should send something at least every %s, so door events may be missed. "+
						"Check the system, or the script that sends its events, and its link to the server.",
						plainDuration(now.Sub(from)), plainDuration(window))})
			}
		case !st.connected:
			h.State, h.Error = LinkDisconnected, st.err
			detail := "Door events from it aren't coming in, and its doors can't be opened from here. The server keeps trying to reconnect."
			if st.err != "" {
				detail += " Last error: " + st.err + "."
			}
			add(HealthProblem{Key: fmt.Sprintf("access.disconnected:%d", a.ID), Severity: SeverityWarning, Area: store.HealthAccess,
				AccessSystemID: a.ID, cameras: cams, Title: a.Name + " is not connected", Detail: detail})
		}
		ov.AccessSystems = append(ov.AccessSystems, h)
	}
	return nil
}

type accessStatus struct {
	connected bool
	err       string
	lastEvent time.Time
}

// checkClocks finds cameras whose clocks were last measured further from
// the server's than the camera clock settings allow, whether the server
// keeps them right or only measures them: their recordings carry the
// wrong time.
func (s *Server) checkClocks(ctx context.Context, cams []store.Camera, add func(HealthProblem)) error {
	if s.ClockSynced != nil {
		// Recordings are named by the server's clock and the cameras are
		// kept on it, so a clock that drifts puts every time out together.
		if synced, known := s.ClockSynced(); known && !synced {
			add(HealthProblem{Key: "time.server", Severity: SeverityWarning, Area: store.HealthTime,
				Title: "The server's clock is not kept right",
				Detail: "No time service keeps this computer's clock in step, so it drifts, and the cameras kept on it drift with it. " +
					"Recordings and events then carry the wrong time. Turn on the computer's time service and give it a time server it can reach."})
		}
	}
	if s.Clocks == nil {
		return nil
	}
	set, err := s.Store.TimeSync(ctx)
	if err != nil {
		return err
	}
	clocks, err := s.Store.CameraClocks(ctx)
	if err != nil {
		return err
	}
	names := map[int64]string{}
	for _, c := range cams {
		names[c.ID] = c.Name
	}
	allowed := int64(set.MaxDriftSeconds) * 1000
	for _, k := range clocks {
		name, ok := names[k.CameraID]
		if !ok || k.OffsetMs == nil || (*k.OffsetMs <= allowed && *k.OffsetMs >= -allowed) {
			continue
		}
		off := time.Duration(*k.OffsetMs) * time.Millisecond
		way := "ahead of"
		if off < 0 {
			off, way = -off, "behind"
		}
		detail := fmt.Sprintf("It is %s %s the server's clock, so its recordings and events carry the wrong time.", plainDuration(off), way)
		if set.Mode == store.TimeSyncOff || !k.Sync {
			// Measured but left alone: someone has to act.
			detail += " The server is set to leave this clock alone: set it on the camera, or let the server keep it right under Camera clocks."
		}
		add(HealthProblem{Key: fmt.Sprintf("time.camera:%d", k.CameraID), Severity: SeverityWarning, Area: store.HealthTime, CameraID: k.CameraID,
			Title: name + "'s clock is wrong", Detail: detail})
	}
	return nil
}

// checkCertificate warns before the server's certificate expires.
func (s *Server) checkCertificate(ov *HealthOverview, now time.Time, add func(HealthProblem)) {
	if s.CertExpires.IsZero() {
		return
	}
	ov.Certificate.ExpiresAt = timePtr(s.CertExpires)
	left := s.CertExpires.Sub(now)
	switch {
	case left <= 0:
		add(HealthProblem{Key: "certificate.expired", Severity: SeverityCritical, Area: store.HealthCertificate, began: s.CertExpires,
			Title:  "The server's certificate has expired",
			Detail: "Apps warn that the connection may not be safe, and other systems may refuse to connect. Put a new certificate on the server."})
	case left < certificateWarning:
		add(HealthProblem{Key: "certificate.expiring", Severity: SeverityWarning, Area: store.HealthCertificate,
			Title:  "The server's certificate expires soon",
			Detail: fmt.Sprintf("It expires in %s. Put a new certificate on the server before then.", plainDuration(left))})
	}
}

// checkBackup warns when the settings were never backed up, or not for
// a month, once there is something to back up.
func (s *Server) checkBackup(ctx context.Context, ov *HealthOverview, haveCameras bool, now time.Time, add func(HealthProblem)) error {
	last, err := s.Store.LastBackup(ctx)
	if err != nil {
		return err
	}
	if s.DataDir != "" {
		if t := newestBackupFile(filepath.Join(s.DataDir, "backups")); t.After(last) {
			last = t
		}
	}
	ov.LastBackupAt = timePtr(last)
	if !haveCameras {
		return nil
	}
	const detail = "Make one in Settings, Backup, and keep it off the server, so the server can be set up again quickly if its disk fails."
	switch {
	case last.IsZero():
		add(HealthProblem{Key: "backup.none", Severity: SeverityWarning, Area: store.HealthBackup,
			Title: "The settings have never been backed up", Detail: detail})
	case now.Sub(last) > backupWarning:
		add(HealthProblem{Key: "backup.old", Severity: SeverityWarning, Area: store.HealthBackup, began: last.Add(backupWarning),
			Title: fmt.Sprintf("No settings backup for %s", plainDuration(now.Sub(last))), Detail: detail})
	}
	return nil
}

// newestBackupFile is when the newest backup the Admin Tool saved was
// made; zero for none.
func newestBackupFile(dir string) time.Time {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}
	}
	var newest time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".amaxbackup") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest.UTC()
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func compactIDs(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []int64{}
	}
	return out
}

// plainDuration says how long in words: minutes up to two hours, hours
// up to two days, then days.
func plainDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return plural(int(d/time.Second), "second")
	case d < 2*time.Hour:
		return plural(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour")
	}
	return plainDays(int(d / (24 * time.Hour)))
}

func plainDays(n int) string { return plural(n, "day") }

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// plainBytes says a size in GB, or MB below a gigabyte.
func plainBytes(n uint64) string {
	if n < 1<<30 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

// forOperators reports whether operators (and admins) get an event that
// viewers don't: the system's health. Viewers get media.down and media.up
// (forViewers), as their tiles change with them.
func forOperators(typ string) bool {
	switch typ {
	case HealthProblemRaised, HealthProblemResolved:
		return true
	}
	return false
}
