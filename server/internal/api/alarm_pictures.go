package api

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// alarmPicture sends the picture of the camera's view kept as an alarm
// started (alarms.Pictures), to whoever may see the alarm: a 320-pixel
// JPEG with the camera's privacy zones covered. 404 when it has none.
func (s *Server) alarmPicture(w http.ResponseWriter, r *http.Request) {
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	pic, taken, err := s.Store.AlarmPicture(r.Context(), a.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this alarm has no picture"})
		return
	}
	if err != nil {
		s.internalError(w, "read alarm picture", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	// A picture never changes once kept.
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Taken-At", taken.UTC().Format("2006-01-02T15:04:05.000Z07:00"))
	http.ServeContent(w, r, "", taken, bytes.NewReader(pic))
}
