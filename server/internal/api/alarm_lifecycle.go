package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Events sent as an alarm is handled. alarm.escalated comes from the
// escalation loop (alarms.Escalated).
const (
	AlarmResolved        = "alarm.resolved"
	AlarmSnoozed         = "alarm.snoozed"
	AlarmForwarded       = "alarm.forwarded"
	AlarmSettingsChanged = "alarm_settings.changed"
)

// MaxBulkAck is the most alarms acknowledged in one request.
const MaxBulkAck = 200

// alarmData is what every alarm event says about its alarm, with more.
func alarmData(a store.Alarm, more map[string]any) map[string]any {
	d := map[string]any{"alarm_id": a.ID, "kind": a.Kind, "priority": a.Priority}
	maps.Copy(d, more)
	return d
}

// alarmSettingsView is the alarm settings as the app reads them: with
// the built-in priorities, so it can show what an override changes.
type alarmSettingsView struct {
	store.AlarmSettings
	// DefaultPriorities are the built-in priorities of kinds that are not
	// normal; FallbackPriority is every other kind's.
	DefaultPriorities map[string]int `json:"default_priorities"`
	FallbackPriority  int            `json:"fallback_priority"`
}

func newAlarmSettingsView(set store.AlarmSettings) alarmSettingsView {
	return alarmSettingsView{AlarmSettings: set, DefaultPriorities: store.DefaultPriorities(), FallbackPriority: store.PriorityNormal}
}

// getAlarmSettings returns how alarms are handled. Everyone may read it:
// operators need the outcomes to resolve alarms.
func (s *Server) getAlarmSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.Store.AlarmSettings(r.Context())
	if err != nil {
		s.internalError(w, "read alarm settings", err)
		return
	}
	writeJSON(w, http.StatusOK, newAlarmSettingsView(set))
}

// putAlarmSettings replaces the alarm settings. Fields left out keep
// their defaults, and so does a priority's escalation time, except
// auto_acknowledge: apps from before it never send it, and saving from
// one must not quietly stop alarms being acknowledged automatically, so
// left out (or null) it stays as saved; [] empties it.
func (s *Server) putAlarmSettings(w http.ResponseWriter, r *http.Request) {
	req := struct {
		store.AlarmSettings
		AutoAcknowledge *[]string `json:"auto_acknowledge"`
	}{AlarmSettings: store.DefaultAlarmSettings()}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	set := req.AlarmSettings
	if req.AutoAcknowledge != nil {
		set.AutoAcknowledge = *req.AutoAcknowledge
	} else {
		was, err := s.Store.AlarmSettings(r.Context())
		if err != nil {
			s.internalError(w, "read alarm settings", err)
			return
		}
		set.AutoAcknowledge = was.AutoAcknowledge
	}
	set, err := s.Store.SetAlarmSettings(r.Context(), set)
	if errors.Is(err, store.ErrBadAlarmSettings) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimPrefix(err.Error(), store.ErrBadAlarmSettings.Error()+": ")})
		return
	}
	if err != nil {
		s.internalError(w, "save alarm settings", err)
		return
	}
	auto := "none"
	if len(set.AutoAcknowledge) > 0 {
		auto = strings.Join(set.AutoAcknowledge, " ")
	}
	s.audit(r, "", "settings.alarms", fmt.Sprintf("%d kind priorities, %d outcomes, outcome required %t, escalation minutes critical %d, high %d, normal %d, low %d, acknowledged automatically: %s",
		len(set.Priorities), len(set.Dispositions), set.RequireDisposition,
		set.EscalationMinutes(store.PriorityCritical), set.EscalationMinutes(store.PriorityHigh),
		set.EscalationMinutes(store.PriorityNormal), set.EscalationMinutes(store.PriorityLow), auto))
	s.publish(AlarmSettingsChanged, 0, nil)
	writeJSON(w, http.StatusOK, newAlarmSettingsView(set))
}

// decodeOptional reads an optional JSON body into v, writing the error
// and returning false when it is not JSON.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return false
	}
	return true
}

// alarmError answers for a store error from handling an alarm and
// reports whether there was one.
func (s *Server) alarmError(w http.ResponseWriter, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such alarm"})
	case errors.Is(err, store.ErrAlarmAcked), errors.Is(err, store.ErrAlarmResolved), errors.Is(err, store.ErrAlarmNotSnoozed):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrBadNote), errors.Is(err, store.ErrBadSnooze),
		errors.Is(err, store.ErrNeedDisposition), errors.Is(err, store.ErrBadDisposition):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		s.internalError(w, what, err)
	}
	return true
}

// acknowledged audits and announces an acknowledgement.
func (s *Server) acknowledged(r *http.Request, a store.Alarm, entry store.AlarmNote) {
	s.audit(r, entry.By, "alarm.acknowledge", strconv.FormatInt(a.ID, 10))
	if entry.Text != "" {
		s.publish(AlarmNoted, a.CameraID, alarmData(a, map[string]any{"note_id": entry.ID, "by": entry.By, "text": entry.Text}))
	}
	s.publish(AlarmAcked, a.CameraID, alarmData(a, map[string]any{"by": entry.By}))
}

// ackAlarms acknowledges up to MaxBulkAck alarms at once, with one
// optional note for all. Alarms the user can't see, missing ones and
// ones already acknowledged are skipped.
func (s *Server) ackAlarms(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs  []int64 `json:"ids"`
		Note string  `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > MaxBulkAck {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("choose 1 to %d alarms", MaxBulkAck)})
		return
	}
	if len([]rune(strings.TrimSpace(req.Note))) > store.MaxAlarmNote {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadNote.Error()})
		return
	}
	var ids []int64
	for _, id := range req.IDs {
		if id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alarm id"})
			return
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	ctx, p := r.Context(), who(r)
	allowed, err := s.alarmRestriction(ctx, p)
	if err != nil {
		s.internalError(w, "acknowledge alarms", err)
		return
	}
	done, skipped := []int64{}, []int64{}
	now := time.Now()
	for _, id := range ids {
		if allowed != nil {
			cam, err := s.Store.AlarmCamera(ctx, id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.internalError(w, "acknowledge alarms", err)
				return
			}
			if err != nil || !slices.Contains(allowed, cam) {
				skipped = append(skipped, id)
				continue
			}
		}
		a, entry, err := s.Store.AcknowledgeAlarm(ctx, id, p.Name, req.Note, now)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrAlarmAcked) {
			skipped = append(skipped, id)
			continue
		}
		if err != nil {
			s.internalError(w, "acknowledge alarms", err)
			return
		}
		s.acknowledged(r, a, entry)
		done = append(done, id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"acknowledged": done, "skipped": skipped})
}

// resolveAlarm closes the handling of an alarm with an outcome and an
// optional note, acknowledging it too if nobody had.
func (s *Server) resolveAlarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disposition string `json:"disposition"`
		Note        string `json:"note"`
	}
	if !decodeOptional(w, r, &req) {
		return
	}
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	user := who(r).Name
	a, acked, entry, err := s.Store.ResolveAlarm(r.Context(), a.ID, user, req.Disposition, req.Note, time.Now())
	if s.alarmError(w, "resolve alarm", err) {
		return
	}
	if acked {
		s.acknowledged(r, a, store.AlarmNote{By: user})
	}
	target := strconv.FormatInt(a.ID, 10)
	if a.Disposition != "" {
		target += ": " + a.Disposition
	}
	s.audit(r, user, "alarm.resolve", target)
	s.publish(AlarmResolved, a.CameraID, alarmData(a, map[string]any{"by": user, "disposition": a.Disposition, "note": entry.Text}))
	writeJSON(w, http.StatusOK, a)
}

// snoozeAlarm hides an alarm from the waiting queue for some minutes
// ("shelving"), or with {"minutes": 0} brings it back now.
func (s *Server) snoozeAlarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Minutes *int   `json:"minutes"`
		Note    string `json:"note"`
	}
	if !decodeOptional(w, r, &req) {
		return
	}
	if req.Minutes == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadSnooze.Error()})
		return
	}
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	user := who(r).Name
	a, entry, err := s.Store.SnoozeAlarm(r.Context(), a.ID, user, *req.Minutes, req.Note, time.Now())
	if s.alarmError(w, "snooze alarm", err) {
		return
	}
	data := map[string]any{"by": user, "minutes": *req.Minutes, "note": entry.Text}
	if *req.Minutes > 0 {
		data["until"] = a.SnoozedUntil
		s.audit(r, user, "alarm.snooze", fmt.Sprintf("%d: %d min", a.ID, *req.Minutes))
	} else {
		s.audit(r, user, "alarm.wake", strconv.FormatInt(a.ID, 10))
	}
	s.publish(AlarmSnoozed, a.CameraID, alarmData(a, data))
	writeJSON(w, http.StatusOK, a)
}

// forwardAlarm passes an alarm to another operator or admin who can see
// its camera; it is claimed for them.
func (s *Server) forwardAlarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To   string `json:"to"`
		Note string `json:"note"`
	}
	if !decodeOptional(w, r, &req) {
		return
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose who to forward the alarm to"})
		return
	}
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	ctx, user := r.Context(), who(r).Name
	if strings.EqualFold(to, user) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "you can't forward an alarm to yourself"})
		return
	}
	u, err := s.Store.UserByName(ctx, to)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("there is no user called %q", to)})
		return
	}
	if err != nil {
		s.internalError(w, "forward alarm", err)
		return
	}
	cam, err := s.alarmCamera(r, a)
	if err != nil {
		s.internalError(w, "forward alarm", err)
		return
	}
	if why := forwardRefusal(u, a, cam); why != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": why})
		return
	}
	a, entry, err := s.Store.ForwardAlarm(ctx, a.ID, user, u.Username, req.Note, time.Now())
	if s.alarmError(w, "forward alarm", err) {
		return
	}
	s.audit(r, user, "alarm.forward", fmt.Sprintf("%d: to %s", a.ID, u.Username))
	// Apps that only know claims still see who holds it now.
	s.publish(AlarmClaimed, a.CameraID, alarmData(a, map[string]any{"by": a.ClaimedBy}))
	s.publish(AlarmForwarded, a.CameraID, alarmData(a, map[string]any{"by": user, "to": u.Username, "note": entry.Text}))
	writeJSON(w, http.StatusOK, a)
}

// alarmCamera loads an alarm's camera, or a zero camera when it has none
// (or it was removed since).
func (s *Server) alarmCamera(r *http.Request, a store.Alarm) (store.Camera, error) {
	cam, err := s.Store.Camera(r.Context(), a.CameraID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Camera{}, nil
	}
	return cam, err
}

// forwardRefusal says why alarm a, on cam (empty when it has gone), can't
// go to u, or "" when it can: they must be enabled, handle alarms and see
// the camera. An alarm with no camera is for everyone who handles alarms,
// as it is in their queue.
func forwardRefusal(u store.User, a store.Alarm, cam store.Camera) string {
	switch {
	case u.Disabled:
		return u.Username + "'s account is disabled"
	case !u.Role.AtLeast(store.RoleOperator):
		return u.Username + " is a viewer and can't handle alarms"
	}
	if p := (principal{Name: u.Username, Role: u.Role, UserID: u.ID, Access: u.Access}); a.CameraID != 0 && !p.allowsAll() && (cam.ID == 0 || !p.mayUse(cam)) {
		return u.Username + " can't see this alarm's camera"
	}
	return ""
}

// forwardTargets lists who the alarm can be forwarded to: enabled
// operators and admins, other than the user, who can see its camera.
func (s *Server) forwardTargets(w http.ResponseWriter, r *http.Request) {
	a, ok := s.alarmFor(w, r)
	if !ok {
		return
	}
	cam, err := s.alarmCamera(r, a)
	if err != nil {
		s.internalError(w, "list forward targets", err)
		return
	}
	users, err := s.Store.Users(r.Context())
	if err != nil {
		s.internalError(w, "list forward targets", err)
		return
	}
	type target struct {
		Username string     `json:"username"`
		Role     store.Role `json:"role"`
	}
	out := []target{}
	for _, u := range users {
		if !strings.EqualFold(u.Username, who(r).Name) && forwardRefusal(u, a, cam) == "" {
			out = append(out, target{u.Username, u.Role})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}
