package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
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
	if !s.pictureAudits.allow(who(r).Name, time.Now()) {
		// Each picture needs the user to pick where to save it, so
		// this many is a script filling the audit log.
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many pictures noted at once; wait a minute"})
		return
	}
	s.audit(r, "", VideoPicture, fmt.Sprintf("camera %d (%s), picture at %s", cam.ID, cam.Name, at.UTC().Format(time.RFC3339)))
	w.WriteHeader(http.StatusNoContent)
}

// Each user may note at most maxPicturesPerMinute pictures a minute, so
// one account can't fill the audit log.
const (
	maxPicturesPerMinute = 20
	maxPictureUsers      = 10_000
)

// pictureLimit counts each user's noted pictures in the last minute.
type pictureLimit struct {
	mu     sync.Mutex
	recent map[string][]time.Time
}

func (l *pictureLimit) allow(user string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.recent == nil {
		l.recent = map[string][]time.Time{}
	}
	key := strings.ToLower(user)
	kept := l.recent[key][:0]
	for _, t := range l.recent[key] {
		if now.Sub(t) < time.Minute && !now.Before(t) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= maxPicturesPerMinute {
		l.recent[key] = kept
		return false
	}
	if _, ok := l.recent[key]; !ok && len(l.recent) >= maxPictureUsers {
		for k, ts := range l.recent {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= time.Minute {
				delete(l.recent, k)
			}
		}
	}
	l.recent[key] = append(kept, now)
	return true
}
