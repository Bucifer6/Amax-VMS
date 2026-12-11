package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ButtonPressed is the event an action button sends; the rules engine
// runs the button's rule alone.
const ButtonPressed = store.RuleButton

// Button is an action button: an enabled rule started by a button press.
// Cameras are the tiles that show it; empty means a site-wide button.
type Button struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Cameras []int64 `json:"cameras"`
}

// buttonCameras returns the cameras a button rule is for that p may see,
// and whether the rule is limited to cameras at all.
func buttonCameras(r store.Rule, cams []store.Camera, p principal) ([]int64, bool) {
	limited := len(r.When.Cameras)+len(r.When.Groups) > 0
	acc := store.CameraAccess{Cameras: r.When.Cameras, Groups: r.When.Groups}
	out := []int64{}
	for _, c := range cams {
		if (!limited || acc.Allows(c)) && p.mayUse(c) {
			if limited {
				out = append(out, c.ID)
			}
		}
	}
	return out, limited
}

// listButtons lists the action buttons the user may press.
func (s *Server) listButtons(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Rules(r.Context())
	if err != nil {
		s.internalError(w, "list buttons", err)
		return
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list buttons", err)
		return
	}
	p := who(r)
	out := []Button{}
	for _, rule := range list {
		if !rule.Enabled || rule.When.Event != store.RuleButton {
			continue
		}
		ids, limited := buttonCameras(rule, cams, p)
		if limited && len(ids) == 0 {
			continue
		}
		out = append(out, Button{ID: rule.ID, Name: rule.Name, Cameras: ids})
	}
	writeJSON(w, http.StatusOK, map[string]any{"buttons": out})
}

// pressButton runs a button's rule. Body (optional): {"camera_id": id},
// the tile it was pressed on; it must be one of the button's cameras.
func (s *Server) pressButton(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		CameraID int64 `json:"camera_id"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
	}
	rule, err := s.Store.Rule(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!rule.Enabled || rule.When.Event != store.RuleButton)) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such button"})
		return
	}
	if err != nil {
		s.internalError(w, "press button", err)
		return
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "press button", err)
		return
	}
	p := who(r)
	ids, limited := buttonCameras(rule, cams, p)
	if limited && len(ids) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such button"})
		return
	}
	cam := req.CameraID
	switch {
	case cam != 0 && limited && !slices.Contains(ids, cam):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this button is not for that camera"})
		return
	case cam != 0 && !limited:
		// A site-wide button pressed on a tile acts on that camera, if
		// the user may see it.
		i := slices.IndexFunc(cams, func(c store.Camera) bool { return c.ID == cam })
		if i < 0 || !p.mayUse(cams[i]) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "there is no such camera"})
			return
		}
	case cam == 0 && limited:
		cam = ids[0]
	}
	s.publish(ButtonPressed, cam, map[string]any{rules.OnlyRule: rule.ID, "name": rule.Name, "user": p.Name})
	s.audit(r, "", "button.press", fmt.Sprintf("button %d %q camera %d", rule.ID, rule.Name, cam))
	w.WriteHeader(http.StatusAccepted)
}
