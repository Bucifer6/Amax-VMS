package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// errVideoRefused wraps every reason allowVideo refuses video for.
var errVideoRefused = errors.New("video refused")

// AllowVideo says whether a request for recorded video on the playback
// port may go ahead: nil allows it. It is the Authorizer of the server's
// recorded-video service (package recordings), which answers 401 to any
// error, as MediaMTX's playback server did.
//
// The rules are the ones MediaMTX's checks of live video go through (see
// MediaAuthHandler): a session token as the password, with the user's own
// name or none, or as a Bearer token; the Viewer role or better; a camera
// the user may see; and for a viewer, who may not export, at most
// MaxViewerClip of recording in one request. What it allows is audited as
// video.playback.
func (s *Server) AllowVideo(ctx context.Context, req recordings.AuthRequest) error {
	if req.Action != "playback" {
		return fmt.Errorf("%w: %q is not a request for recorded video", errVideoRefused, req.Action)
	}
	_, err := s.allowVideo(ctx, videoRequest{
		Action: req.Action, Path: req.Path, Query: req.Query, IP: ipString(req.IP),
		User: req.Credentials.User, Password: req.Credentials.Pass, Token: req.Credentials.Token,
	})
	return err
}

// videoRequest is a request for live video (action "read", from MediaMTX)
// or recorded video ("playback").
type videoRequest struct {
	Action, Path, Query, IP string
	// User and Password, or Token, are the viewer's credentials.
	User, Password, Token string
	// ID is MediaMTX's id for a live session, to close it if the
	// viewer's access ends; Protocol is how live video is sent (webrtc,
	// rtsp, hls).
	ID, Protocol string
}

// allowVideo decides a request for live or recorded video. It returns
// when the viewer's session would end by itself, for MediaMTX to close
// live video then, or nil when the session has no end (the admin token)
// or can't be read.
func (s *Server) allowVideo(ctx context.Context, req videoRequest) (*time.Time, error) {
	if req.Action != "read" && req.Action != "playback" {
		return nil, fmt.Errorf("%w: action %q", errVideoRefused, req.Action)
	}
	token := req.Token
	if token == "" {
		token = req.Password
	}
	p, ok := s.authenticate(ctx, token)
	if !ok {
		return nil, fmt.Errorf("%w: no valid session", errVideoRefused)
	}
	// The name given must be the token's, so per-user limits count the
	// right person.
	if req.Token == "" && req.User != "" && !strings.EqualFold(req.User, p.Name) && p.UserID != 0 {
		return nil, fmt.Errorf("%w: the session is not %q's", errVideoRefused, req.User)
	}
	if !p.Role.AtLeast(store.RoleViewer) || !s.mayWatchPath(ctx, p, req.Path) {
		return nil, fmt.Errorf("%w: %s may not watch %s", errVideoRefused, p.Name, req.Path)
	}
	if req.Action == "playback" && !p.Role.AtLeast(store.RoleOperator) && !viewerClip(req.Query) {
		// Only those who may export take recordings away: a longer clip
		// from the playback port would be an export without its record
		// or SHA-256.
		s.Log.Info("recording download refused", "user", p.Name, "path", req.Path, "query", req.Query)
		return nil, fmt.Errorf("%w: %s may fetch at most %s of recording at once", errVideoRefused, p.Name, MaxViewerClip)
	}
	// HLS asks again for every segment, so only stream openings (WebRTC,
	// RTSPS) are counted against limits.
	if req.Action == "read" && (req.Protocol == "webrtc" || req.Protocol == "rtsp") {
		if admitted, why := s.admitLive(ctx, p.Name, req.Path); !admitted {
			s.Log.Info("live stream refused", "user", p.Name, "path", req.Path, "reason", why)
			return nil, fmt.Errorf("%w: %s", errVideoRefused, why)
		}
	}
	// Who watched what is in the audit log.
	s.auditVideo(ctx, p, req.Action, req.Path, req.Query, req.IP)
	// MediaMTX closes live video when the session would end by itself;
	// the server closes it sooner if the viewer's access ends
	// (video_revoke.go).
	var exp *time.Time
	if p.Token != "" {
		exp = s.mediaExpiry(ctx, p.Token)
		if req.Action == "read" {
			s.noteVideo(req.ID, p.Token, req.Path)
		}
	}
	return exp, nil
}

// ipString is how MediaMTX gives a viewer's address: the IP alone.
func ipString(addr net.IP) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}
