package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/accessctl"
	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// DoorEventType is the live event sent for each door event.
const DoorEventType = "door.event"

// Alarm event types, as the alarms package names them.
const (
	alarmStarted = "alarm.started"
	alarmEnded   = "alarm.ended"
)

// mayUseDoor reports whether p may see a door: p sees every camera, or
// at least one of the door's cameras.
func mayUseDoor(p principal, d store.Door, visible map[int64]bool) bool {
	if p.allowsAll() {
		return true
	}
	for _, id := range d.Cameras {
		if visible[id] {
			return true
		}
	}
	return false
}

// visibleSet returns the ids of the cameras p may see, or nil for all.
func (s *Server) visibleSet(ctx context.Context, p principal) (map[int64]bool, error) {
	ids, err := s.restriction(ctx, p)
	if err != nil || ids == nil {
		return nil, err
	}
	m := make(map[int64]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m, nil
}

// listAccessSystems lists the access control systems, with how each is
// doing.
func (s *Server) listAccessSystems(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.AccessSystems(r.Context())
	if err != nil {
		s.internalError(w, "list access systems", err)
		return
	}
	out := make([]accessSystemView, 0, len(list))
	for _, a := range list {
		out = append(out, s.accessView(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"systems": out})
}

// addAccessSystem adds an access control system. Without a kind it is one
// that sends its events with a token; with one, the server connects to it
// (addConnectedSystem).
func (s *Server) addAccessSystem(w http.ResponseWriter, r *http.Request) {
	var req accessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Kind != "" && req.Kind != store.AccessPush {
		s.addConnectedSystem(w, r, req)
		return
	}
	silent := 0
	if req.SilentMinutes != nil {
		silent = *req.SilentMinutes
	}
	sys, err := s.Store.AddAccessSystem(r.Context(), deref(req.Name), silent)
	if s.doorError(w, "add access system", err) {
		return
	}
	s.audit(r, "", "access.system.add", fmt.Sprintf("system %d %q silent_minutes=%d", sys.ID, sys.Name, sys.SilentMinutes))
	writeJSON(w, http.StatusCreated, sys)
}

// newAccessSystemToken gives a system that sends its events a new token. The
// old one stops working at once.
func (s *Server) newAccessSystemToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if cur, err := s.Store.AccessSystem(r.Context(), id); err == nil && cur.Connected() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the server connects to this system itself; it has no token"})
		return
	}
	sys, err := s.Store.NewAccessSystemToken(r.Context(), id)
	if s.doorError(w, "replace access token", err) {
		return
	}
	s.audit(r, "", "access.system.token", fmt.Sprintf("system %d %q", sys.ID, sys.Name))
	writeJSON(w, http.StatusOK, sys)
}

// deleteAccessSystem removes an access control system and its doors.
func (s *Server) deleteAccessSystem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sys, err := s.Store.AccessSystem(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteAccessSystem(r.Context(), id)
	}
	if s.doorError(w, "delete access system", err) {
		return
	}
	s.audit(r, "", "access.system.delete", fmt.Sprintf("system %d %q", id, sys.Name))
	s.reloadAccess()
	w.WriteHeader(http.StatusNoContent)
}

// listDoors lists the doors the user may see, with each one's last event.
func (s *Server) listDoors(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	visible, err := s.visibleSet(r.Context(), p)
	if err == nil {
		var list []store.Door
		if list, err = s.Store.Doors(r.Context()); err == nil {
			out := make([]store.Door, 0, len(list))
			for _, d := range list {
				if mayUseDoor(p, d, visible) {
					out = append(out, d)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"doors": out})
			return
		}
	}
	s.internalError(w, "list doors", err)
}

// door loads a door the user may see, or answers 404.
func (s *Server) door(w http.ResponseWriter, r *http.Request) (store.Door, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Door{}, false
	}
	d, err := s.Store.Door(r.Context(), id)
	if err == nil {
		var visible map[int64]bool
		if visible, err = s.visibleSet(r.Context(), who(r)); err == nil && !mayUseDoor(who(r), d, visible) {
			err = store.ErrNotFound
		}
	}
	if s.doorError(w, "read door", err) {
		return store.Door{}, false
	}
	return d, true
}

// updateDoor changes a door's name, the cameras that show it or the address
// that unlocks it. Fields left out are kept.
func (s *Server) updateDoor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name    *string  `json:"name"`
		Cameras *[]int64 `json:"cameras"`
		Unlock  *string  `json:"unlock_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	u := store.DoorUpdate{Name: req.Name, Unlock: req.Unlock}
	if req.Cameras != nil {
		u.SetCameras, u.Cameras = true, *req.Cameras
		for _, c := range u.Cameras {
			if _, err := s.Store.Camera(r.Context(), c); errors.Is(err, store.ErrNotFound) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("camera %d does not exist", c)})
				return
			} else if err != nil {
				s.internalError(w, "update door", err)
				return
			}
		}
	}
	d, err := s.Store.UpdateDoor(r.Context(), id, u)
	if s.doorError(w, "update door", err) {
		return
	}
	note := fmt.Sprintf("door %d %q cameras=%v", d.ID, d.Name, d.Cameras)
	if req.Unlock != nil {
		note += fmt.Sprintf(" unlock=%v", d.UnlockSet)
	}
	s.audit(r, "", "door.update", note)
	writeJSON(w, http.StatusOK, d)
}

// deleteDoor removes a door. It comes back if its system sends an event for
// it again.
func (s *Server) deleteDoor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.Store.Door(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteDoor(r.Context(), id)
	}
	if s.doorError(w, "delete door", err) {
		return
	}
	s.audit(r, "", "door.delete", fmt.Sprintf("door %d %q", id, d.Name))
	w.WriteHeader(http.StatusNoContent)
}

// unlockDoor asks the access control system to open a door, through the
// door's unlock address, and records who did it.
func (s *Server) unlockDoor(w http.ResponseWriter, r *http.Request) {
	d, ok := s.door(w, r)
	if !ok {
		return
	}
	if !d.UnlockSet && d.Controlled {
		s.openConnectedDoor(w, r, d)
		return
	}
	if !d.UnlockSet {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this door has no unlock address; an admin can add one"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Unlock, nil)
	if err != nil {
		s.internalError(w, "unlock door", err)
		return
	}
	req.Header.Set("User-Agent", "amaxvms/"+Version)
	client := s.DoorClient
	if client == nil {
		client = outbound.DeviceClient(10 * time.Second)
	}
	user := who(r).Name
	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			err = fmt.Errorf("the access control system answered %s", outbound.Status(resp))
		}
	}
	if err != nil {
		s.Log.Warn("door unlock failed", "door", d.ID, "err", err)
		s.audit(r, user, "door.unlock.failed", fmt.Sprintf("door %d %q", d.ID, d.Name))
		msg := "the access control system did not answer"
		if resp != nil {
			msg = err.Error()
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	s.audit(r, user, "door.unlock", fmt.Sprintf("door %d %q", d.ID, d.Name))
	e := store.DoorEvent{DoorID: d.ID, Kind: store.DoorUnlocked, Person: user, At: time.Now()}
	if err := s.recordDoorEvent(r.Context(), d, &e); err != nil {
		s.internalError(w, "unlock door", err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// openConnectedDoor asks the door's connected system to open it.
func (s *Server) openConnectedDoor(w http.ResponseWriter, r *http.Request, d store.Door) {
	user := who(r).Name
	err := accessctl.ErrNotConnected
	if s.Access != nil {
		err = s.Access.Open(r.Context(), d.SystemID, d.ExternalID)
	}
	if err != nil {
		s.Log.Warn("door unlock failed", "door", d.ID, "err", err)
		s.audit(r, user, "door.unlock.failed", fmt.Sprintf("door %d %q", d.ID, d.Name))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	s.audit(r, user, "door.unlock", fmt.Sprintf("door %d %q", d.ID, d.Name))
	e := store.DoorEvent{DoorID: d.ID, Kind: store.DoorUnlocked, Person: user, At: time.Now()}
	if err := s.recordDoorEvent(r.Context(), d, &e); err != nil {
		s.internalError(w, "unlock door", err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// listDoorEvents lists door events, newest first. Query: door (id), kind
// (repeatable), person, after and before (RFC 3339), limit.
func (s *Server) listDoorEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.DoorEventFilter{Before: time.Now().Add(time.Minute), Person: strings.TrimSpace(q.Get("person"))}
	for name, dst := range map[string]*time.Time{"before": &f.Before, "after": &f.After} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be an RFC 3339 time"})
				return
			}
			*dst = t
		}
	}
	for _, k := range q["kind"] {
		if !slices.Contains(store.DoorKinds, k) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "kind must be one of " + strings.Join(store.DoorKinds, ", ")})
			return
		}
		f.Kinds = append(f.Kinds, k)
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	p := who(r)
	visible, err := s.visibleSet(r.Context(), p)
	if err != nil {
		s.internalError(w, "list door events", err)
		return
	}
	doors, err := s.Store.Doors(r.Context())
	if err != nil {
		s.internalError(w, "list door events", err)
		return
	}
	var allowed store.Restriction
	if !p.allowsAll() {
		allowed = store.Restriction{}
		for _, d := range doors {
			if mayUseDoor(p, d, visible) {
				allowed = append(allowed, d.ID)
			}
		}
	}
	if v := q.Get("door"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid door"})
			return
		}
		if allowed != nil && !slices.Contains(allowed, id) {
			id = -1 // matches nothing, as for a door that doesn't exist
		}
		allowed = store.Restriction{id}
	}
	f.Doors = allowed
	list, err := s.Store.DoorEvents(r.Context(), f)
	if err != nil {
		s.internalError(w, "list door events", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": list})
}

// inboundDoorEvent takes an event from an access control system, which
// signs in with its token: "Authorization: Bearer acs_...".
func (s *Server) inboundDoorEvent(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	now := time.Now()
	if s.limiter.blocked(ip, now) {
		s.tooManyAttempts(w, ip, "too many failed attempts; try again later")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "acs_") {
		s.limiter.failed(ip, now)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "send the access system's token as Authorization: Bearer acs_..."})
		return
	}
	sys, err := s.Store.AccessSystemForToken(r.Context(), token, now)
	if errors.Is(err, store.ErrNotFound) {
		s.limiter.failed(ip, now)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unknown token"})
		return
	}
	if err != nil {
		s.internalError(w, "door event", err)
		return
	}
	var req struct {
		Door       string     `json:"door"`
		DoorName   string     `json:"door_name"`
		Event      string     `json:"event"`
		Person     string     `json:"person"`
		Credential string     `json:"credential"`
		At         *time.Time `json:"at"`
		// Heartbeat says the system is there, with no event: one with
		// silent minutes sends it when it has had nothing else to send.
		Heartbeat bool `json:"heartbeat"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Heartbeat && req.Event == "" && req.Door == "" {
		// Its token was checked, which noted the contact.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	at := now
	if req.At != nil {
		// A time from the future is the system's clock being wrong.
		if req.At.After(now.Add(5 * time.Minute)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at is in the future; check the access system's clock"})
			return
		}
		at = *req.At
	}
	if req.Event == store.DoorUnlocked || !slices.Contains(store.DoorKinds, req.Event) {
		kinds := slices.DeleteFunc(slices.Clone(store.DoorKinds), func(k string) bool { return k == store.DoorUnlocked })
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "event must be one of " + strings.Join(kinds, ", ")})
		return
	}
	d, err := s.Store.EnsureDoor(r.Context(), sys.ID, req.Door, req.DoorName)
	if s.doorError(w, "door event", err) {
		return
	}
	e := store.DoorEvent{DoorID: d.ID, Kind: req.Event, Person: req.Person, Credential: req.Credential, At: at}
	if s.doorError(w, "door event", s.recordDoorEvent(r.Context(), d, &e)) {
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

// recordDoorEvent saves an event, tells live clients, and raises an alarm
// on the door's cameras when the event is one.
func (s *Server) recordDoorEvent(ctx context.Context, d store.Door, e *store.DoorEvent) error {
	if err := s.Store.AddDoorEvent(ctx, e); err != nil {
		return err
	}
	data := map[string]any{"event_id": e.ID, "door_id": d.ID, "door": d.Name, "kind": e.Kind, "cameras": d.Cameras}
	if e.Person != "" {
		data["person"] = e.Person
	}
	if s.Bus != nil {
		ev := newEvent(DoorEventType, 0, data)
		ev.At = e.At
		s.Bus.Publish(ev)
	}
	kind := store.DoorAlarmKind(e.Kind)
	if kind == "" {
		return nil
	}
	// A door event is a moment, so its alarm starts and ends at once. A
	// door with no camera still raises its alarm, with no camera, as a
	// point does: a forced fire exit must reach the operators.
	cams := d.Cameras
	if len(cams) == 0 {
		cams = []int64{0}
	}
	for _, cam := range cams {
		a, isNew, err := s.Store.StartAlarm(ctx, cam, kind, d.Name, e.At)
		if err != nil {
			return err
		}
		if isNew {
			s.publishAt(alarmStarted, cam, e.At, alarmData(a, map[string]any{"source": d.Name, "door_id": d.ID}))
		}
		a, ended, err := s.Store.EndAlarm(ctx, cam, kind, d.Name, e.At)
		if err != nil {
			return err
		}
		if ended {
			s.publishAt(alarmEnded, cam, e.At, alarmData(a, map[string]any{"source": d.Name, "door_id": d.ID, "started_at": a.Started}))
		}
	}
	return nil
}

// doorError answers for a store error and reports whether there was one.
func (s *Server) doorError(w http.ResponseWriter, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrBadDoor):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimPrefix(err.Error(), store.ErrBadDoor.Error()+": ")})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	default:
		s.internalError(w, what, err)
	}
	return true
}
