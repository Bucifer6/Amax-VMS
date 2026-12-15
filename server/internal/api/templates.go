package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// listRecordingTemplates lists the saved recording schedules cameras can
// follow.
func (s *Server) listRecordingTemplates(w http.ResponseWriter, r *http.Request) {
	ts, err := s.Store.RecordingTemplates(r.Context())
	if err != nil {
		s.internalError(w, "read recording schedules", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": ts})
}

// putRecordingTemplates replaces every recording schedule at once and
// applies them to the cameras that use them. A schedule keeps its id when
// renamed and its cameras follow it. Cameras on a removed schedule move
// where "reassign" says; removing one in use without that is refused.
// When that makes a camera record at fewer times of the week, it asks
// for the admin's password again, unless they signed in moments ago
// (confirmIdentity).
func (s *Server) putRecordingTemplates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Templates []store.RecordingTemplate `json:"templates"`
		// Reassign maps a removed schedule's name to the schedule its
		// cameras move to, or "" for their own schedule.
		Reassign map[string]string `json:"reassign"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	// What would be refused anyway is, before the password is asked for.
	less, err := s.Store.RecordingTemplatesKeepLess(r.Context(), req.Templates, req.Reassign)
	if !s.templatesError(w, err) {
		return
	}
	if less && !s.confirmIdentity(w, r, "", "", "keep less video") {
		return
	}
	ts, moves, err := s.Store.SetRecordingTemplates(r.Context(), req.Templates, req.Reassign)
	if !s.templatesError(w, err) {
		return
	}
	s.syncMedia(r.Context())
	detail := fmt.Sprintf("%d schedule(s)", len(ts))
	for _, m := range moves {
		to := "its own schedule"
		if m.To != "" {
			to = fmt.Sprintf("%q", m.To)
		}
		detail += fmt.Sprintf("; camera %d %q moved from %q to %s", m.CameraID, m.Camera, m.From, to)
		s.publish(events.CameraChanged, m.CameraID, map[string]any{"name": m.Camera, "what": "record_template", "record_template": m.To})
	}
	s.audit(r, "", "recording_templates.update", detail)
	if moves == nil {
		moves = []store.TemplateMove{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": ts, "moved": moves})
}

// templatesError answers for an error from saving recording schedules
// and reports whether there was none.
func (s *Server) templatesError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrBadTemplate):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrTemplateInUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	default:
		s.internalError(w, "save recording schedules", err)
	}
	return false
}
