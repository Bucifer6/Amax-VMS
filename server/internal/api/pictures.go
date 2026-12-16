package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// VideoPicture is the audit action for a picture a user saved from a
// camera's live video in an app.
const VideoPicture = "video.picture"

// notePicture records in the audit log that the user saved a picture of
// a camera's live video, taken at the time the body gives as "at" (RFC
// 3339). The app makes the picture itself from the frame on screen, so
// nothing is sent back. Users who may not see the camera get 404.
func (s *Server) notePicture(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	var req struct {
		At string `json:"at"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	at, err := time.Parse(time.RFC3339Nano, req.At)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at must be an RFC 3339 time"})
		return
	}
	s.audit(r, "", VideoPicture, fmt.Sprintf("camera %d (%s), picture at %s", cam.ID, cam.Name, at.UTC().Format(time.RFC3339)))
	w.WriteHeader(http.StatusNoContent)
}
