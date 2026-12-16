package api

import (
	"net/http"
	"slices"
	"strconv"
)

// liveBoxes returns the outlines the server's analytics drew on each
// camera's latest picture (people, vehicles and what moved), for apps to
// draw over live video. Only cameras the user may see, and only the last
// few seconds. Each frame has the camera's motion level too; with
// motion=1, so do cameras with motion but nothing outlined, which are
// otherwise left out, as before.
func (s *Server) liveBoxes(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	motion := r.URL.Query().Get("motion") == "1"
	if s.Live != nil {
		ids, err := s.restriction(r.Context(), who(r))
		if err != nil {
			s.internalError(w, "live outlines", err)
			return
		}
		var allow func(int64) bool
		if ids != nil {
			allow = func(cam int64) bool { return slices.Contains(ids, cam) }
		}
		for cam, f := range s.Live.Frames(allow) {
			if len(f.Boxes) == 0 && !motion {
				continue
			}
			out[strconv.FormatInt(cam, 10)] = f
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": out})
}
