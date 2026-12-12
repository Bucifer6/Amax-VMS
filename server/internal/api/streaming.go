package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Live video load control. MediaMTX pulls each camera stream once and
// copies it to every viewer, so cameras and the site network see one
// stream per camera however many watch. What grows with viewers is the
// video the server sends out. Before MediaMTX opens a new live stream it
// asks the server (media-auth), which checks the limits here against the
// traffic the Monitor measured:
//
//   - a user may watch at most MaxStreamsPerUser streams at once;
//   - near MaxOutboundMbps new full-quality ("hi"/"web") streams are
//     refused, and apps fall back to the camera's small stream;
//   - a fifth over it, new streams of any kind are refused.
//
// Streams already playing are never cut off.

// reservation is a stream just let in, counted until the Monitor's next
// polls see its traffic.
type reservation struct {
	user  string
	mbps  float64
	seq   uint64 // the poll it was let in after
	until time.Time
}

type admission struct {
	mu       sync.Mutex
	reserved []reservation

	limits   store.StreamLimits
	limitsAt time.Time
}

// reservationTime is how long a new stream is counted by estimate.
const reservationTime = 8 * time.Second

func (a *admission) prune(now time.Time) {
	kept := a.reserved[:0]
	for _, r := range a.reserved {
		if now.Before(r.until) {
			kept = append(kept, r)
		}
	}
	a.reserved = kept
}

// streamLimits reads the limits, at most every few seconds.
func (s *Server) streamLimits(ctx context.Context) store.StreamLimits {
	s.admit.mu.Lock()
	defer s.admit.mu.Unlock()
	if time.Since(s.admit.limitsAt) < 5*time.Second {
		return s.admit.limits
	}
	l, err := s.Store.StreamLimits(ctx)
	if err != nil {
		l = store.DefaultStreamLimits
	}
	s.admit.limits, s.admit.limitsAt = l, time.Now()
	return l
}

// pathCost estimates the Mbps one more viewer of a path adds: what the
// camera sends on it (video is copied, not re-encoded), plus about 5% for
// WebRTC's packet overhead, measured in load tests.
func pathCost(load media.Load, path string) float64 {
	const overhead = 1.05
	if pl, ok := load.Paths[path]; ok && pl.InMbps > 0 {
		return pl.InMbps * overhead
	}
	// "web" is pulled only while watched: estimate from "hi".
	if base, ok := strings.CutSuffix(path, "_web"); ok {
		if pl, ok := load.Paths[base+"_hi"]; ok && pl.InMbps > 0 {
			return pl.InMbps * overhead
		}
	}
	if strings.HasSuffix(path, "_lo") {
		return 1
	}
	return 4
}

// admitLive decides whether a new live stream may start, and reserves
// its share when it may. The reason is logged when it may not.
func (s *Server) admitLive(ctx context.Context, user, path string) (bool, string) {
	if s.Monitor == nil {
		return true, ""
	}
	lim := s.streamLimits(ctx)
	if lim.MaxOutboundMbps <= 0 && lim.MaxStreamsPerUser <= 0 {
		return true, ""
	}
	load := s.Monitor.Load()
	cost := pathCost(load, path)
	now := time.Now()

	s.admit.mu.Lock()
	defer s.admit.mu.Unlock()
	s.admit.prune(now)
	mine, out := 0, load.OutboundMbps
	for name, n := range load.PerUser {
		if strings.EqualFold(name, user) {
			mine += n
		}
	}
	for _, r := range s.admit.reserved {
		// Its traffic shows in the measured rate only a poll or two
		// later; the session itself is listed from the next poll.
		out += r.mbps
		if strings.EqualFold(r.user, user) && r.seq == load.Seq {
			mine++
		}
	}
	if lim.MaxStreamsPerUser > 0 && mine >= lim.MaxStreamsPerUser {
		return false, fmt.Sprintf("user already watches %d streams (limit %d)", mine, lim.MaxStreamsPerUser)
	}
	if c := lim.MaxOutboundMbps; c > 0 {
		small := strings.HasSuffix(path, "_lo")
		switch {
		case out+cost > c*1.2:
			return false, fmt.Sprintf("live video out is %.0f Mbps, over the %.0f Mbps limit", out, c)
		case !small && out+cost > c:
			return false, fmt.Sprintf("live video out is %.0f Mbps, near the %.0f Mbps limit: small streams only", out, c)
		}
	}
	s.admit.reserved = append(s.admit.reserved, reservation{user: user, mbps: cost, seq: load.Seq, until: now.Add(reservationTime)})
	return true, ""
}

// streaming answers GET /api/v1/streaming: the limits, how busy live
// video is now, and how cameras are reached.
func (s *Server) streaming(w http.ResponseWriter, r *http.Request) {
	lim, err := s.Store.StreamLimits(r.Context())
	if err != nil {
		s.internalError(w, "read stream limits", err)
		return
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	enc := map[string]int{"cameras": len(cams)}
	for _, c := range cams {
		e := c.Encryption()
		if e.Control == "https" {
			enc["control_encrypted"]++
		}
		if e.Video == "rtsps" {
			enc["video_encrypted"]++
		}
	}
	out := map[string]any{"limits": lim, "encryption": enc, "available": s.Monitor != nil}
	if s.Monitor != nil {
		load := s.Monitor.Load()
		var pulls uint64
		for name, p := range load.Paths {
			if p.InMbps > 0 || !strings.HasSuffix(name, "_web") {
				pulls++
			}
		}
		out["load"] = map[string]any{
			"at":            load.At,
			"inbound_mbps":  load.InboundMbps,
			"outbound_mbps": load.OutboundMbps,
			"viewers":       load.Viewers,
			"camera_pulls":  pulls,
			"per_user":      load.PerUser,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// setStreaming answers PUT /api/v1/streaming with new limits.
func (s *Server) setStreaming(w http.ResponseWriter, r *http.Request) {
	var lim store.StreamLimits
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&lim); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if err := lim.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SetStreamLimits(r.Context(), lim); err != nil {
		s.internalError(w, "save stream limits", err)
		return
	}
	s.admit.mu.Lock()
	s.admit.limitsAt = time.Time{}
	s.admit.mu.Unlock()
	if s.Media != nil {
		s.Media.SetMaxReaders(lim.MaxViewersPerStream)
		s.syncMedia(r.Context())
	}
	s.audit(r, "", "settings.streaming", fmt.Sprintf("out %.0f Mbps, %d per user, %d per stream", lim.MaxOutboundMbps, lim.MaxStreamsPerUser, lim.MaxViewersPerStream))
	writeJSON(w, http.StatusOK, lim)
}
