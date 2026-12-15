package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ManualRecorder makes cameras record on demand, whatever their switch
// and schedule say. *media.Manager is one.
type ManualRecorder interface {
	RecordFor(cameraID int64, d time.Duration) error
	StopRecordingFor(cameraID int64) error
	RecordingUntil() map[int64]time.Time
}

// MaxManualMinutes is the longest an operator can start a camera
// recording for from a tile: 8 hours.
const MaxManualMinutes = 8 * 60

// ManualAlarmKind is the kind of an alarm an operator raised by hand.
const ManualAlarmKind = "manual"

// ManualRecording is the event sent when a camera starts or stops
// recording by hand, so every app watching the camera shows it.
const ManualRecording = "recording.manual"

func (s *Server) recorder() ManualRecorder {
	if s.Recorder != nil {
		return s.Recorder
	}
	if s.Media != nil {
		return s.Media
	}
	return nil
}

// manualRecordings lists the cameras recording on demand (by an operator
// or a rule) that the user may see, with when each stops.
func (s *Server) manualRecordings(w http.ResponseWriter, r *http.Request) {
	out := map[string]time.Time{}
	if rec := s.recorder(); rec != nil {
		for id, until := range rec.RecordingUntil() {
			if _, err := s.camera(r.Context(), who(r), id); err == nil {
				out[strconv.FormatInt(id, 10)] = until.UTC()
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": out})
}

// recordNow starts or stops recording a camera by hand. Body:
// {"minutes": 1..480} starts (or lengthens) it; {"stop": true} stops it.
func (s *Server) recordNow(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, ok := s.cameraOr404(w, r, id); !ok {
		return
	}
	var req struct {
		Minutes int  `json:"minutes"`
		Stop    bool `json:"stop"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if !req.Stop && (req.Minutes < 1 || req.Minutes > MaxManualMinutes) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("record for 1 to %d minutes", MaxManualMinutes)})
		return
	}
	rec := s.recorder()
	if rec == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "recording is not available on this server"})
		return
	}
	if req.Stop {
		if err := rec.StopRecordingFor(id); err != nil {
			s.internalError(w, "stop recording", err)
			return
		}
		s.audit(r, "", "recording.manual", fmt.Sprintf("camera %d stopped", id))
		s.publish(ManualRecording, id, map[string]any{"by": who(r).Name, "until": nil})
		writeJSON(w, http.StatusOK, map[string]any{"until": nil})
		return
	}
	if err := rec.RecordFor(id, time.Duration(req.Minutes)*time.Minute); err != nil {
		s.internalError(w, "start recording", err)
		return
	}
	until := rec.RecordingUntil()[id].UTC()
	s.audit(r, "", "recording.manual", fmt.Sprintf("camera %d for %d min", id, req.Minutes))
	s.publish(ManualRecording, id, map[string]any{"by": who(r).Name, "until": until})
	writeJSON(w, http.StatusOK, map[string]any{"until": until})
}

// raiseAlarm lets an operator raise an alarm on a camera by hand, such as
// from a live tile, with an optional note. Like a rule's alarm it is a
// moment: it starts and ends at once and waits to be acknowledged.
func (s *Server) raiseAlarm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, ok := s.cameraOr404(w, r, id); !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
	}
	by := who(r).Name
	note := strings.TrimSpace(req.Note)
	// The time keeps two raised in a row apart: an open alarm with the
	// same camera, kind and source would be reused.
	at := time.Now()
	source := "Raised by " + by
	if note != "" {
		source += ": " + note
	}
	if n := []rune(source); len(n) > 200 {
		source = string(n[:200])
	}
	al, _, err := s.Store.StartAlarm(r.Context(), id, ManualAlarmKind, source, at)
	if err != nil {
		s.internalError(w, "raise alarm", err)
		return
	}
	s.publish("alarm.started", id, alarmData(al, map[string]any{"source": source, "by": by}))
	ended, done, err := s.Store.EndAlarm(r.Context(), id, ManualAlarmKind, source, at)
	if err != nil {
		s.internalError(w, "raise alarm", err)
		return
	}
	if done {
		al = ended
		s.publish("alarm.ended", id, alarmData(al, map[string]any{"source": source, "started_at": al.Started}))
	}
	s.audit(r, "", "alarm.raise", fmt.Sprintf("camera %d: %s", id, source))
	writeJSON(w, http.StatusCreated, al)
}
