package api

import (
	"context"
	"errors"
	"image"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// startMotionPreview runs the camera's pixel motion with draft settings
// on its pictures for up to 2 minutes, in place of any preview already
// running on it, so an admin can see the level against the threshold
// before saving. The body is analytics settings, laid over the camera's
// saved ones as a camera change does; an empty body tries the saved
// ones.
func (s *Server) startMotionPreview(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.previewCamera(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	draft := &store.Analytics{}
	if cam.Analytics != nil {
		*draft = *cam.Analytics
	}
	if strings.TrimSpace(string(body)) != "" {
		if draft, err = store.PatchAnalytics(cam.Analytics, body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid analytics settings"})
			return
		}
	}
	if err := draft.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	st, err := s.previews.Start(analytics.PreviewRun{
		Camera:    cam,
		Analytics: *draft,
		Frames:    s.previewFrames(),
		Interval:  s.AnalyticsInterval,
	})
	if errors.Is(err, analytics.ErrTooManyPreviews) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many motion previews at once; try again in a minute"})
		return
	}
	if err != nil {
		s.internalError(w, "motion preview", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// motionPreview returns what the camera's motion preview saw in its
// latest picture.
func (s *Server) motionPreview(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.previewCamera(w, r)
	if !ok {
		return
	}
	st, ok := s.previews.Status(cam.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no motion preview on this camera"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// stopMotionPreview stops the camera's motion preview, when the app no
// longer shows it.
func (s *Server) stopMotionPreview(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.previewCamera(w, r)
	if !ok {
		return
	}
	s.previews.Stop(cam.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) previewCamera(w http.ResponseWriter, r *http.Request) (store.Camera, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera id"})
		return store.Camera{}, false
	}
	return s.cameraOr404(w, r, id)
}

// previewFrames takes a camera's pictures for a motion preview: with
// Snapshot when set, else as the analytics engine does.
func (s *Server) previewFrames() analytics.FrameSource {
	take := s.Snapshot
	if take == nil {
		return analytics.ONVIFFrames
	}
	return func(_ context.Context, cam store.Camera) (analytics.Grab, error) {
		return func(ctx context.Context) (image.Image, error) {
			b, err := take(ctx, cam)
			if err != nil {
				return nil, err
			}
			return analytics.Decode(b)
		}, nil
	}
}
