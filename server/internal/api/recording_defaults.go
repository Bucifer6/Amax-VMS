package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// applyRecordingDefaults puts cameras on the recording defaults new
// cameras get: record on motion (with the server's own motion detection
// on, so it works whatever the camera sends, and looking for people and
// vehicles when the server can) and keep only the main stream. Cameras listed by id, or all of them when none are listed.
// Video already recorded is kept: only what is recorded from now on is
// kept around events. As that keeps less video from cameras that
// recorded all the time or both streams, it then asks for the admin's
// password again, unless they signed in moments ago (confirmIdentity).
func (s *Server) applyRecordingDefaults(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cameras []int64 `json:"cameras"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	var def store.Camera
	store.NewCameraDefaults(&def)
	type change struct {
		id int64
		up store.CameraUpdate
	}
	var todo []change
	less := false
	for _, c := range cams {
		if len(req.Cameras) > 0 && !slices.Contains(req.Cameras, c.ID) {
			continue
		}
		a := def.Analytics
		if c.Analytics != nil {
			cp := *c.Analytics
			cp.Motion = true
			// Recording on motion goes with looking for people and
			// vehicles, as on a new camera: without it the cameras
			// only outline motion.
			cp.Objects = cp.Objects || s.ObjectDetection
			a = &cp
		}
		mode, streams := def.RecordMode, def.RecordStreams
		if c.RecordMode == store.RecordDetections {
			mode = c.RecordMode // already on events, and narrower: keep it
		}
		after := c
		after.RecordMode, after.RecordStreams = mode, streams
		less = less || store.KeepsLessVideo(c, after, s.videoDays())
		todo = append(todo, change{c.ID, store.CameraUpdate{RecordMode: &mode, RecordStreams: &streams, SetAnalytics: true, Analytics: a}})
	}
	if less && !s.confirmIdentity(w, r, "", "", "keep less video") {
		return
	}
	changed := []int64{}
	for _, t := range todo {
		cam, err := s.Store.UpdateCamera(r.Context(), t.id, t.up)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			s.internalError(w, "update camera", err)
			return
		}
		changed = append(changed, cam.ID)
		s.publish(events.CameraChanged, cam.ID, map[string]any{
			"record_mode": cam.RecordMode, "record_streams": cam.RecordStreams, "analytics": cam.Analytics,
		})
	}
	if len(changed) > 0 {
		s.syncMedia(r.Context())
	}
	s.audit(r, "", "camera.recording_defaults", fmt.Sprintf("%d camera(s) now record on motion, main stream only: %v", len(changed), changed))
	writeJSON(w, http.StatusOK, map[string]any{"cameras": changed})
}
