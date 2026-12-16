package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// putCameraTurn sets how far apps turn a camera's picture, clockwise:
// {"turn": 0, 90, 180 or 270}, for a camera that can't turn it itself
// (see setCameraOrientation for one that can). Only how apps show the
// video changes: recording and streams carry on untouched and no video is
// lost, so it asks for no password. Open apps hear of it as any other
// camera change.
func (s *Server) putCameraTurn(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	var body struct {
		Turn *int `json:"turn"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.Turn == nil || !store.ValidTurn(*body.Turn) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadTurn.Error()})
		return
	}
	from := cam.Turn
	cam, err := s.Store.SetCameraTurn(r.Context(), id, *body.Turn)
	if !s.cameraUpdateError(w, err) {
		return
	}
	s.audit(r, "", "camera.turn", fmt.Sprintf("camera %d %d° to %d°", id, from, cam.Turn))
	s.publish(events.CameraChanged, id, map[string]any{"name": cam.Name, "what": "turn", "turn": cam.Turn})
	writeJSON(w, http.StatusOK, cam)
}
