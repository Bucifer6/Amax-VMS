package api

import (
	"context"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/relay"
)

// syncMedia rewrites the media configuration after the camera list changes.
// A failure is logged, not returned: the camera change itself succeeded.
func (s *Server) syncMedia(ctx context.Context) {
	if s.Media == nil {
		return
	}
	cams, err := s.Store.Cameras(ctx)
	if err == nil {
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
func (s *Server) mediaInfo(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": "mediamtx is not installed beside the server", "object_detection": s.ObjectDetection})
		return
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	set := s.Media.Settings()
	paths := media.Paths(visibleCameras(who(r), cams))
	if paths == nil {
		paths = []media.StreamPath{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":      true,
		"login":          "username, with your session token as the password (or Authorization: Bearer <token>)",
		"webrtc_port":    set.WebRTCPort,
		"hls_port":       set.HLSPort,
		"rtsps_port":     set.RTSPSPort,
		"playback_port":  set.PlaybackPort,
		"retention_days": set.RetentionDays,
		"streams":        paths,
		// STUN servers for WebRTC, so video can go peer to peer to apps
		// outside the site.
		"ice_servers": s.iceServers(r.Context()),
		// Whether cameras can look for people and vehicles on the server.
		"object_detection": s.ObjectDetection,
	})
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
