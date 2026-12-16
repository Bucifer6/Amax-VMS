package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/alarms"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// publish sends an event to live clients and webhooks, if events are wired up.
func (s *Server) publish(typ string, cameraID int64, data map[string]any) {
	if s.Bus != nil {
		s.Bus.Publish(events.New(typ, cameraID, data))
	}
}

// publishAt sends an event that happened at a given time.
func (s *Server) publishAt(typ string, cameraID int64, at time.Time, data map[string]any) {
	if s.Bus != nil {
		e := events.New(typ, cameraID, data)
		e.At = at.UTC()
		s.Bus.Publish(e)
	}
}

// announceStart announces that an alarm started, at at, with data, and
// that the server acknowledged it too when it did as it started
// (events.Bus.PublishAlarmStarted).
func (s *Server) announceStart(a store.Alarm, at time.Time, data map[string]any) {
	s.Bus.PublishAlarmStarted(a, at, data)
}

func newEvent(typ string, cameraID int64, data map[string]any) events.Event {
	return events.New(typ, cameraID, data)
}

// eventStream sends events to the client as Server-Sent Events until it disconnects.
// A comment line is sent every 25 seconds so proxies keep the connection open.
func (s *Server) eventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok || s.Bus == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "events are not available"})
		return
	}
	// Only events for everyone go to viewers; security events are for admins.
	p := who(r)
	admin := p.Role.AtLeast(store.RoleAdmin)
	ch, stop := s.Bus.Subscribe(64)
	defer stop()
	// A user limited to some cameras gets only their events. The list is
	// read again when cameras are added, changed or removed, since a
	// camera moved into a group can change who sees it.
	allowed, err := s.restriction(r.Context(), p)
	if err != nil {
		s.internalError(w, "event stream", err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	// The session is checked again now and then, so a user who signs out,
	// is disabled or deleted, or changes password stops getting events,
	// and a change to their role or cameras takes effect.
	recheck := time.NewTicker(streamRecheck)
	defer recheck.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-recheck.C:
			if p.Token == "" {
				continue // the admin token does not expire
			}
			np, ok := s.authenticate(r.Context(), p.Token)
			if !ok {
				return
			}
			p, admin = np, np.Role.AtLeast(store.RoleAdmin)
			if ids, err := s.restriction(r.Context(), p); err == nil {
				allowed = ids
			}
			continue
		case e, ok := <-ch:
			if !ok {
				return
			}
			if (!admin && !forViewers(e.Type) && !(p.Role.AtLeast(store.RoleOperator) && forOperators(e.Type))) || e.Type == store.RuleUserAction {
				// What users do is in the audit log; apps don't need it live.
				continue
			}
			if e.Type == events.MediaDown && !p.Role.AtLeast(store.RoleOperator) {
				// Viewers learn that the cameras stopped, not why.
				e.Data = keepKeys(e.Data, "since")
			}
			if allowed != nil {
				// A camera leaving the user's list is told as removed.
				was := slices.Contains(allowed, e.CameraID)
				switch e.Type {
				case events.CameraAdded, events.CameraChanged, events.CameraRemoved:
					if ids, err := s.restriction(r.Context(), p); err == nil {
						allowed = ids
					}
				}
				now := slices.Contains(allowed, e.CameraID)
				if e.Type == events.CameraChanged && was && !now {
					e = events.New(events.CameraRemoved, e.CameraID, nil)
				}
				if e.CameraID != 0 && !now && !(was && e.Type == events.CameraRemoved) {
					continue
				}
				if (e.Type == DoorEventType || e.Type == PointChanged || e.Type == DataReceived) && !anyAllowed(allowed, e.Data["cameras"]) {
					continue
				}
				if e.Type == IncidentCreated || e.Type == IncidentChanged || e.Type == IncidentClosed {
					if !incidentAllowed(allowed, e.Data["cameras"]) {
						continue
					}
					e = incidentEventFor(allowed, e)
				}
				// An integration's or access system's health goes to users
				// who see one of the cameras linked to it.
				if (e.Type == HealthProblemRaised || e.Type == HealthProblemResolved) && e.Data["cameras"] != nil && !anyAllowed(allowed, e.Data["cameras"]) {
					continue
				}
			}
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", e.ID, e.Type, b)
		}
		flusher.Flush()
	}
}

// streamRecheck is how often an event stream checks its session again.
var streamRecheck = 10 * time.Second

// RulePopup is a rule asking open apps to show a camera (rules.Popup).
const RulePopup = "rule.popup"

// RuleSound and RuleView ask open apps to play an alert sound and to open
// a saved view (rules.Sound and rules.View).
const (
	RuleSound = "rule.sound"
	RuleView  = "rule.view"
)

func forViewers(typ string) bool {
	switch typ {
	case events.CameraAdded, events.CameraRemoved, events.CameraChanged, events.CameraOnline, events.CameraOffline,
		events.RecordingStart, events.RecordingStop, ManualRecording, "alarm.started", "alarm.ended", alarms.Picture, AlarmAcked, AlarmClaimed, AlarmNoted, MapChanged,
		AlarmResolved, AlarmSnoozed, AlarmForwarded, store.RuleAlarmEscalated, AlarmSettingsChanged,
		BookmarkAdded, BookmarkRemoved, DoorEventType, PointChanged, RulePopup, RuleSound, RuleView, store.RuleObjectClass,
		IncidentCreated, IncidentChanged, IncidentClosed, events.Resync,
		// Every camera stops with the media server, without an event of
		// its own, so viewers' tiles need these too.
		events.MediaDown, events.MediaUp:
		return true
	}
	return false
}

// keepKeys returns a copy of data with only the given keys, for an event
// whose data is shared by every stream.
func keepKeys(data map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	return out
}

// streamError is a camera the media server leaves out because it can't
// use its stream address.
type streamError struct {
	CameraID int64  `json:"camera_id"`
	Error    string `json:"error"`
}

// status returns each stream's live state, as last seen in MediaMTX.
// running says whether MediaMTX answers (while it doesn't, every stream
// is offline and not recording), and checked_at when it last did.
// stream_errors lists cameras with no live video or recording because
// their stream address can't be used.
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	if s.Monitor == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "running": false, "streams": []any{}, "stream_errors": []any{}})
		return
	}
	state := s.Monitor.State()
	streams := s.Monitor.Status()
	bad := []streamError{}
	if s.Media != nil {
		for id, why := range s.Media.Skipped() {
			bad = append(bad, streamError{CameraID: id, Error: why})
		}
		slices.SortFunc(bad, func(a, b streamError) int { return int(a.CameraID - b.CameraID) })
	}
	if p := who(r); !p.allowsAll() {
		ids, err := s.restriction(r.Context(), p)
		if err != nil {
			s.internalError(w, "stream status", err)
			return
		}
		kept := streams[:0]
		for _, st := range streams {
			if slices.Contains(ids, st.CameraID) {
				kept = append(kept, st)
			}
		}
		streams = kept
		bad = slices.DeleteFunc(bad, func(e streamError) bool { return !slices.Contains(ids, e.CameraID) })
	}
	out := map[string]any{"available": true, "running": state.Running, "streams": streams, "stream_errors": bad}
	if !state.CheckedAt.IsZero() {
		out["checked_at"] = state.CheckedAt.UTC()
	}
	writeJSON(w, http.StatusOK, out)
}

// listWebhooks lists the webhooks and how their deliveries are going,
// without their secrets.
func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	hooks, err := s.Store.Webhooks(r.Context(), false)
	if err != nil {
		s.internalError(w, "list webhooks", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": hooks})
}

// addWebhook adds a webhook for some events. Its signing secret is in this
// answer only.
func (s *Server) addWebhook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	hook, err := s.Store.AddWebhook(r.Context(), req.URL, req.Events)
	if errors.Is(err, store.ErrBadWebhook) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "add webhook", err)
		return
	}
	s.audit(r, "", "webhook.add", "webhook "+strconv.FormatInt(hook.ID, 10)+" "+hook.URL)
	s.webhooksChanged()
	// The secret is in this response only; it is never shown again.
	writeJSON(w, http.StatusCreated, hook)
}

// updateWebhook turns a webhook on or off.
func (s *Server) updateWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"enabled": true} or {"enabled": false}`})
		return
	}
	if !s.webhookResult(w, "update webhook", s.Store.SetWebhookEnabled(r.Context(), id, *req.Enabled)) {
		return
	}
	s.audit(r, "", "webhook.update", fmt.Sprintf("webhook %d enabled=%t", id, *req.Enabled))
	s.webhooksChanged()
	hook, err := s.Store.Webhook(r.Context(), id, false)
	if !s.webhookResult(w, "get webhook", err) {
		return
	}
	writeJSON(w, http.StatusOK, hook)
}

// deleteWebhook removes a webhook and the deliveries still waiting for it.
func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !s.webhookResult(w, "delete webhook", s.Store.DeleteWebhook(r.Context(), id)) {
		return
	}
	s.audit(r, "", "webhook.delete", "webhook "+strconv.FormatInt(id, 10))
	s.webhooksChanged()
	w.WriteHeader(http.StatusNoContent)
}

// testWebhook sends a webhook.test event to one webhook now and reports what happened.
func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	hook, err := s.Store.Webhook(r.Context(), id, true)
	if !s.webhookResult(w, "get webhook", err) {
		return
	}
	d := s.Webhooks
	if d == nil {
		d = &events.Dispatcher{Log: s.Log}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := d.DeliverNow(ctx, hook, events.New(events.WebhookTest, 0, map[string]any{"message": "test delivery from Amax VMS"})); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"delivered": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"delivered": true})
}

// webhooksChanged tells the dispatcher to read the webhooks again.
func (s *Server) webhooksChanged() {
	if s.Webhooks != nil {
		s.Webhooks.Changed()
	}
}

// webhookResult answers 404 for a missing webhook or 500 for another
// error, and reports whether err was nil.
func (s *Server) webhookResult(w http.ResponseWriter, what string, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "webhook not found"})
		return false
	}
	if err != nil {
		s.internalError(w, what, err)
		return false
	}
	return true
}

// listAlarms returns alarm history, newest first. Query: camera (id),
// after and before (RFC 3339, for paging), before_id (with before, the
// id of the oldest alarm already listed, so the next page holds the
// alarms that start in the same millisecond with lower ids too),
// unacked=true, priority_min
// (1 to 4), state (store.AlarmStates), kind (a comma list), claimed
// (me: the user took it or had it forwarded to them; others: someone
// else has it; none: nobody has), sort=priority (most urgent first) and
// limit (up to 1000, default 200).
func (s *Server) listAlarms(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	f := store.AlarmFilter{Before: time.Now().Add(time.Minute), Unacked: q.Get("unacked") == "true"}
	if v := q.Get("camera"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			bad("invalid camera")
			return
		}
		f.CameraID = n
	}
	for name, dst := range map[string]*time.Time{"before": &f.Before, "after": &f.After} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				bad(name + " must be an RFC 3339 time")
				return
			}
			*dst = t
		}
	}
	if v := q.Get("before_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			bad("before_id must be a positive whole number")
			return
		}
		if q.Get("before") != "" {
			f.BeforeID = n
		}
	}
	if v := q.Get("priority_min"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < store.PriorityLow || n > store.PriorityCritical {
			bad("priority_min must be 1 (low) to 4 (critical)")
			return
		}
		f.PriorityMin = n
	}
	if v := q.Get("state"); v != "" {
		if !slices.Contains(store.AlarmStates, v) {
			bad(store.ErrBadAlarmState.Error())
			return
		}
		f.State = v
	}
	switch v := q.Get("claimed"); v {
	case "":
	case store.ClaimedMine, store.ClaimedOthers, store.ClaimedNobody:
		f.Claimed, f.User = v, who(r).Name
	default:
		bad(store.ErrBadClaimed.Error())
		return
	}
	switch q.Get("sort") {
	case "", "newest":
	case "priority":
		f.ByPriority = true
	default:
		bad("sort must be newest or priority")
		return
	}
	if v := q.Get("kind"); v != "" {
		for _, k := range strings.Split(v, ",") {
			k = strings.ToLower(strings.TrimSpace(k))
			if k == "" || slices.Contains(f.Kinds, k) {
				continue
			}
			if len(k) > 64 || len(f.Kinds) == 50 {
				bad("kind is up to 50 alarm kinds, separated by commas")
				return
			}
			f.Kinds = append(f.Kinds, k)
		}
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	var err error
	if f.Only, err = s.alarmRestriction(r.Context(), who(r)); err != nil {
		s.internalError(w, "list alarms", err)
		return
	}
	list, err := s.Store.Alarms(r.Context(), f)
	if err != nil {
		s.internalError(w, "list alarms", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alarms": list})
}

// ackAlarm records that the user has seen an alarm and is dealing with
// it, with an optional note.
func (s *Server) ackAlarm(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alarm id"})
		return
	}
	const gone = "no such alarm, or it is already acknowledged"
	user := who(r).Name
	if p := who(r); !p.allowsAll() {
		camID, err := s.Store.AlarmCamera(r.Context(), id)
		if err == nil {
			err = s.mayHandleAlarm(r.Context(), p, camID)
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNoCamera) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": gone})
			return
		}
		if err != nil {
			s.internalError(w, "acknowledge alarm", err)
			return
		}
	}
	// An optional note says what was done, kept with the alarm.
	var req struct {
		Note string `json:"note"`
	}
	if !decodeOptional(w, r, &req) {
		return
	}
	a, entry, err := s.Store.AcknowledgeAlarm(r.Context(), id, user, req.Note, time.Now())
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrAlarmAcked) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": gone})
		return
	}
	if s.alarmError(w, "acknowledge alarm", err) {
		return
	}
	s.acknowledged(r, a, entry)
	writeJSON(w, http.StatusOK, a)
}

// AlarmAcked is the event sent when someone acknowledges an alarm.
const AlarmAcked = "alarm.acknowledged"

// incidentEventFor is an incident event as a user limited to allowed
// cameras, who may hear of the incident, gets it: data.cameras lists
// only theirs (and 0, for alarms with no camera), and an item added or
// removed on another camera is told only as a change to the incident, so
// they learn nothing of cameras they can't see.
func incidentEventFor(allowed []int64, e events.Event) events.Event {
	data := maps.Clone(e.Data)
	cams, _ := data["cameras"].([]int64)
	data["cameras"] = slices.DeleteFunc(slices.Clone(cams), func(c int64) bool { return c != 0 && !slices.Contains(allowed, c) })
	if cam, _ := data["item_camera_id"].(int64); cam != 0 && !slices.Contains(allowed, cam) {
		data["change"] = changeEdited
		delete(data, "item_id")
		delete(data, "item_type")
		delete(data, "item_camera_id")
	}
	e.Data = data
	return e
}

// anyAllowed reports whether any of a door event's cameras is allowed.
func anyAllowed(allowed []int64, cams any) bool {
	ids, _ := cams.([]int64)
	for _, id := range ids {
		if slices.Contains(allowed, id) {
			return true
		}
	}
	return false
}
