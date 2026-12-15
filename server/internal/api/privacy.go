package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// putPrivacy sets a camera's privacy zones. The camera is asked to hide
// them itself; when it can't, they are saved anyway and the app covers
// them, and the answer says why.
func (s *Server) putPrivacy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Zones []store.Zone `json:"zones"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	p := &store.Privacy{Zones: req.Zones}
	if err := p.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cam, err := s.Store.Camera(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	if err != nil {
		s.internalError(w, "read camera", err)
		return
	}
	var old []string
	if cam.Privacy != nil {
		old = cam.Privacy.Tokens
	}
	if len(p.Zones) > 0 || len(old) > 0 {
		tokens, err := s.devices().SetPrivacyMasks(r.Context(), cam, old, p.Zones)
		if err != nil {
			// The camera still hides what it hid before (or nothing,
			// if those masks could not be made again); the app covers
			// the new zones.
			p.Error = err.Error()
			p.Tokens = tokens
		} else {
			p.Tokens, p.OnCamera = tokens, len(p.Zones) > 0
		}
	}
	cam, err = s.Store.SetPrivacy(r.Context(), id, p)
	if err != nil {
		s.internalError(w, "save privacy zones", err)
		return
	}
	where := "in the app only"
	if p.OnCamera {
		where = "on the camera"
	}
	s.audit(r, "", "camera.privacy", fmt.Sprintf("camera %d: %d privacy zone(s), %s", id, len(p.Zones), where))
	s.publish(events.CameraChanged, id, map[string]any{"name": cam.Name, "what": "privacy", "privacy": cam.Privacy})
	writeJSON(w, http.StatusOK, cam)
}
