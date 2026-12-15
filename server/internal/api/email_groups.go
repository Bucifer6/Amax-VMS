package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// listEmailGroups lists the email groups rules and alarms can send to.
func (s *Server) listEmailGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.Store.EmailGroups(r.Context())
	if err != nil {
		s.internalError(w, "read email groups", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

// putEmailGroups replaces every email group at once.
func (s *Server) putEmailGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Groups []store.EmailGroup `json:"groups"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	groups, err := s.Store.SetEmailGroups(r.Context(), req.Groups)
	if errors.Is(err, store.ErrBadEmailGroup) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "save email groups", err)
		return
	}
	s.audit(r, "", "email_groups.update", fmt.Sprintf("%d group(s)", len(groups)))
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}
