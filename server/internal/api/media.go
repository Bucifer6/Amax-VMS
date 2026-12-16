package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/relay"
	"github.com/Bucifer6/amax-vms/server/internal/timesync"
)

// syncMedia rewrites the media configuration after the camera list
// changes, and tells recorded video (CamerasChanged), which is served
// with or without MediaMTX. A failure is logged, not returned: the camera
// change itself succeeded.
func (s *Server) syncMedia(ctx context.Context) {
	if s.Media == nil && s.CamerasChanged == nil {
		return
	}
	cams, err := s.Store.Cameras(ctx)
	if err == nil && s.CamerasChanged != nil {
		s.CamerasChanged(cams)
	}
	if err == nil && s.Media != nil {
		err = s.Media.Sync(cams)
	}
	if err != nil {
		s.Log.Error("cannot update media configuration", "err", err)
	}
}

// mediaInfo tells clients where and how to watch: ports and one path per
// camera stream ("hi" and, where the camera has one, "lo"). Clients log in to
// the media server with their username and their session token as password.
//
// WebRTC:   https://<server>:<webrtc_port>/<path>/whep
// HLS:      https://<server>:<hls_port>/<path>/index.m3u8
// RTSPS:    rtsps://<server>:<rtsps_port>/<path>
// Playback: https://<server>:<playback_port>/list?path=<path>
//
// The server serves recorded video itself, so the streams, the playback
// port and recordings_available are there whether or not MediaMTX is
// installed (build step 3c of docs/product/recording-disks-design.md).
// live_available says whether MediaMTX runs; available keeps meaning
// that MediaMTX is installed, as older apps read it, and the live ports
// are given only then. retention_days, the server's -retention-days, is
// given either way, as the disks delete by age with or without MediaMTX
// (build step 5).
func (s *Server) mediaInfo(w http.ResponseWriter, r *http.Request) {
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	paths := media.Paths(visibleCameras(who(r), cams))
	if paths == nil {
		paths = []media.StreamPath{}
	}
	zone, posix := s.serverZone()
	info := map[string]any{
		"available":            s.Media != nil,
		"live_available":       s.liveRunning(),
		"recordings_available": s.Recordings != nil && s.Recordings.Listening().Up,
		"login":                "username, with your session token as the password (or Authorization: Bearer <token>)",
		"playback_port":        s.playbackPort(),
		"streams":              paths,
		// Whether cameras can look for people and vehicles on the server.
		"object_detection": s.ObjectDetection,
		// The time between the pictures the analytics look at, which a
		// camera's motion_seconds is counted in. Servers up to 0.20.0
		// leave it out, and don't know motion_seconds or
		// detect_sensitivity either.
		"analytics_interval_ms": s.analyticsInterval().Milliseconds(),
		// The server's time zone, by name and as a POSIX TZ string, so
		// apps read recorded times on the server's clock.
		"time_zone": zone,
		"posix_tz":  posix,
	}
	if s.Media == nil {
		if s.RetentionDays > 0 {
			info["retention_days"] = s.RetentionDays
		}
		info["reason"] = "mediamtx is not installed beside the server"
		writeJSON(w, http.StatusOK, info)
		return
	}
	set := s.Media.Settings()
	info["webrtc_port"] = set.WebRTCPort
	info["hls_port"] = set.HLSPort
	info["rtsps_port"] = set.RTSPSPort
	info["retention_days"] = set.RetentionDays
	// STUN servers for WebRTC, so video can go peer to peer to apps
	// outside the site.
	info["ice_servers"] = s.iceServers(r.Context())
	writeJSON(w, http.StatusOK, info)
}

// playbackPort is the port recorded video is served on.
func (s *Server) playbackPort() int {
	if s.Media != nil {
		return s.Media.Settings().PlaybackPort
	}
	if s.PlaybackPort > 0 {
		return s.PlaybackPort
	}
	return media.Settings{}.WithDefaults().PlaybackPort
}

// liveRunning says whether MediaMTX runs, so live video can be watched:
// as the monitor last found it, else as the process is known to run.
func (s *Server) liveRunning() bool {
	switch {
	case s.Media == nil:
		return false
	case s.Monitor != nil:
		return s.Monitor.State().Running
	default:
		return s.Media.Process().Running
	}
}

// serverZone is the server's time zone: the one cameras are given when
// clock sync runs, else this computer's.
func (s *Server) serverZone() (name, posix string) {
	if s.Clocks != nil {
		return s.Clocks.ServerZone()
	}
	posix, _ = timesync.PosixTZ(time.Local, time.Now())
	return timesync.ZoneName(time.Local), posix
}

func (s *Server) iceServers(ctx context.Context) []string {
	set, err := s.Store.Relay(ctx)
	if err != nil {
		return []string{}
	}
	if u := relay.ICEServers(set.Address); u != nil {
		return u
	}
	return []string{}
}

// analyticsInterval is the time between the pictures the server's
// analytics look at.
func (s *Server) analyticsInterval() time.Duration {
	if s.AnalyticsInterval > 0 {
		return s.AnalyticsInterval
	}
	return time.Second
}
