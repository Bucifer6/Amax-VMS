package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Events sent when someone claims an alarm or writes a note on one.
const (
	AlarmClaimed = "alarm.claimed"
	AlarmNoted   = "alarm.note"
)

// alarmFor reads the alarm in the path, checking the user may see its
// camera. It writes the error and returns false when not.
func (s *Server) alarmFor(w http.ResponseWriter, r *http.Request) (store.Alarm, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alarm id"})
		return store.Alarm{}, false
	}
	a, err := s.Store.Alarm(r.Context(), id)
	if err == nil {
		if p := who(r); !p.allowsAll() {
			_, err = s.camera(r.Context(), p, a.CameraID)
		}
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNoCamera) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such alarm"})
		return store.Alarm{}, false
	}
	if err != nil {
		s.internalError(w, "read alarm", err)
		return store.Alarm{}, false
	}
	return a, true
}

// getAlarm returns one alarm with its timeline, notes and response plan.
func (s *Server) getAlarm(w http.ResponseWriter, r *http.Request) {
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	var err error
	if a.History, err = s.Store.AlarmHistory(r.Context(), a.ID); err != nil {
		s.internalError(w, "read alarm history", err)
		return
	}
	// Notes are the entries with text, as apps before the timeline read.
	a.Notes = []store.AlarmNote{}
	for _, n := range a.History {
		if n.Text != "" {
			a.Notes = append(a.Notes, n)
		}
	}
	if a.RuleID != 0 {
		// A rule removed since keeps no plan.
		if rule, err := s.Store.Rule(r.Context(), a.RuleID); err == nil {
			a.Plan = rule.Plan
		}
	}
	writeJSON(w, http.StatusOK, a)
}

// claimAlarm marks the alarm as in hand by the user, or with
// {"release": true} lets it go.
func (s *Server) claimAlarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Release bool `json:"release"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	user := who(r).Name
	a, err := s.Store.ClaimAlarm(r.Context(), a.ID, user, req.Release, time.Now())
	if errors.Is(err, store.ErrAlarmAcked) || errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the alarm is already acknowledged"})
		return
	}
	if err != nil {
		s.internalError(w, "claim alarm", err)
		return
	}
	action := "alarm.claim"
	if req.Release {
		action = "alarm.release"
	}
	s.audit(r, user, action, strconv.FormatInt(a.ID, 10))
	s.publish(AlarmClaimed, a.CameraID, alarmData(a, map[string]any{"by": a.ClaimedBy}))
	writeJSON(w, http.StatusOK, a)
}

// addAlarmNote adds the user's note to the alarm.
func (s *Server) addAlarmNote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	user := who(r).Name
	n, err := s.Store.AddAlarmNote(r.Context(), a.ID, user, req.Text, time.Now())
	if errors.Is(err, store.ErrBadNote) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "add alarm note", err)
		return
	}
	s.audit(r, user, "alarm.note", strconv.FormatInt(a.ID, 10))
	s.publish(AlarmNoted, a.CameraID, alarmData(a, map[string]any{"note_id": n.ID, "by": n.By, "text": n.Text}))
	writeJSON(w, http.StatusOK, n)
}
