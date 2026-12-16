package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// motionLookBack is how far back the server looks for motion a camera
// sent itself, to say whether it reports motion at all.
const motionLookBack = 30 * 24 * time.Hour

// activityView is what GET /api/v1/cameras/{id}/activity answers.
type activityView struct {
	Activity         []store.ActivitySpan  `json:"activity"`
	Alarms           []store.ActivityAlarm `json:"alarms"`
	RecordMode       string                `json:"record_mode"`
	PreEventSeconds  int                   `json:"pre_event_seconds"`
	PostEventSeconds int                   `json:"post_event_seconds"`
	// MotionSource is "server" when the server's own motion detection
	// runs, "camera" when the camera sends motion itself, else "none".
	MotionSource string `json:"motion_source"`
	// HistoryFrom is how far back activity is kept (see event history);
	// null when none is deleted. HistoryDays is the same in days, 0 then.
	HistoryFrom *time.Time `json:"history_from"`
	HistoryDays int        `json:"history_days"`
	Truncated   bool       `json:"truncated"`
}

// cameraActivity answers GET /api/v1/cameras/{id}/activity?from=&to=:
// what a camera's timeline shows between two RFC 3339 times (the last 24
// hours when left out; at most 7 days). Motion and detections come as
// periods per kind, joined where less than 2 seconds apart and clipped to
// the window; the alarms that need acknowledging come apart, newest
// first. Users limited to some cameras see only theirs, as with
// GET /api/v1/cameras/{id}.
func (s *Server) cameraActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	now := time.Now()
	var from, to time.Time
	for name, dst := range map[string]*time.Time{"from": &from, "to": &to} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be an RFC 3339 time"})
				return
			}
			*dst = t
		}
	}
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	}
	if !from.Before(to) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from must be before to"})
		return
	}
	if to.Sub(from) > store.MaxActivityWindow {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("a window covers at most %d days", int(store.MaxActivityWindow/(24*time.Hour)))})
		return
	}
	act, err := s.Store.ActivitySpans(r.Context(), cam, from, to, now)
	if err != nil {
		s.internalError(w, "read camera activity", err)
		return
	}
	out := activityView{
		Activity:         act.Spans,
		Alarms:           act.Alarms,
		RecordMode:       cam.RecordMode,
		PreEventSeconds:  int(cam.PreEvent() / time.Second),
		PostEventSeconds: int(cam.PostEvent() / time.Second),
		MotionSource:     "none",
		Truncated:        act.Truncated,
	}
	switch {
	case cam.Analytics != nil && cam.Analytics.Motion:
		out.MotionSource = "server"
	case act.CameraMotion:
		out.MotionSource = "camera"
	default:
		yes, err := s.Store.ReportsMotion(r.Context(), cam.ID, now.Add(-motionLookBack))
		if err != nil {
			s.internalError(w, "read camera activity", err)
			return
		}
		if yes {
			out.MotionSource = "camera"
		}
	}
	set, err := s.Store.HistorySettings(r.Context())
	var cams []store.Camera
	if err == nil {
		cams, err = s.Store.Cameras(r.Context())
	}
	if err != nil {
		s.internalError(w, "read camera activity", err)
		return
	}
	video := 0
	if s.Media != nil {
		video = s.Media.Settings().RetentionDays
	}
	if days := set.Days(video, cams); days > 0 {
		since := now.AddDate(0, 0, -days).UTC()
		out.HistoryFrom, out.HistoryDays = &since, days
	}
	writeJSON(w, http.StatusOK, out)
}
