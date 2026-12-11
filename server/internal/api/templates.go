package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func (s *Server) listRecordingTemplates(w http.ResponseWriter, r *http.Request) {
	ts, err := s.Store.RecordingTemplates(r.Context())
	if err != nil {
		s.internalError(w, "read recording schedules", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": ts})
}

// putRecordingTemplates replaces every recording schedule at once and
// applies them to the cameras that use them.
func (s *Server) putRecordingTemplates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Templates []store.RecordingTemplate `json:"templates"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	ts, err := s.Store.SetRecordingTemplates(r.Context(), req.Templates)
	if errors.Is(err, store.ErrBadTemplate) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "save recording schedules", err)
		return
	}
	s.syncMedia(r.Context())
	s.audit(r, "", "recording_templates.update", fmt.Sprintf("%d schedule(s)", len(ts)))
	writeJSON(w, http.StatusOK, map[string]any{"templates": ts})
}
