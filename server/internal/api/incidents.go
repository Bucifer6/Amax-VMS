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

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Events sent as incidents change. Each has data.incident_id.
const (
	IncidentCreated = "incident.created"
	IncidentChanged = "incident.changed"
	IncidentClosed  = "incident.closed"
)

// What an incident.changed event's data.change says happened.
const (
	changeEdited      = "edited"
	changeReopened    = "reopened"
	changeItemAdded   = "item_added"
	changeItemRemoved = "item_removed"
	changeDeleted     = "deleted"
)

// MaxIncidentAlarms is the most alarms an incident can be opened with.
const MaxIncidentAlarms = 200

// incidentView is one incident as the API answers: with the items the
// user may see, always a list.
type incidentView struct {
	store.Incident
	Items []store.IncidentItem `json:"items"`
}

// pathNumber reads the id named name from the path, writing the error
// when it isn't one: "invalid <what> id".
func pathNumber(w http.ResponseWriter, r *http.Request, name, what string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid " + what + " id"})
		return 0, false
	}
	return id, true
}

// incidentFor reads the incident in the path with the items the user may
// see, and the cameras they may see (nil for all). It writes the error
// and returns false when there is no such incident or they may not see it.
func (s *Server) incidentFor(w http.ResponseWriter, r *http.Request) (incidentView, store.Restriction, bool) {
	id, ok := pathNumber(w, r, "id", "incident")
	if !ok {
		return incidentView{}, nil, false
	}
	allowed, err := s.restriction(r.Context(), who(r))
	if err != nil {
		s.internalError(w, "read incident", err)
		return incidentView{}, nil, false
	}
	in, items, err := s.Store.Incident(r.Context(), id, allowed)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such incident"})
		return incidentView{}, nil, false
	}
	if err != nil {
		s.internalError(w, "read incident", err)
		return incidentView{}, nil, false
	}
	return incidentView{Incident: in, Items: items}, allowed, true
}

// incidentError answers for a store error from changing an incident and
// reports whether there was one.
func (s *Server) incidentError(w http.ResponseWriter, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such incident"})
	case errors.Is(err, store.ErrIncidentClosed), errors.Is(err, store.ErrIncidentFull), errors.Is(err, store.ErrIncidentItemExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrBadIncidentTitle), errors.Is(err, store.ErrBadIncidentPriority), errors.Is(err, store.ErrBadIncidentSummary),
		errors.Is(err, store.ErrBadIncidentOutcome), errors.Is(err, store.ErrNeedIncidentOutcome), errors.Is(err, store.ErrBadIncidentStatus),
		errors.Is(err, store.ErrBadIncidentText), errors.Is(err, store.ErrNothingToChange):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		s.internalError(w, what, err)
	}
	return true
}

// publishIncident announces a change to an incident; more adds to the
// data.
func (s *Server) publishIncident(ctx context.Context, typ string, in store.Incident, by string, more map[string]any) {
	if s.Bus == nil {
		return
	}
	cams, err := s.Store.IncidentCameras(ctx, in.ID)
	if err != nil {
		s.Log.Error("read incident cameras", "err", err)
		cams = []int64{-1} // a camera nobody has: only users who see every camera hear of it
	}
	s.publishIncidentWith(typ, in, by, cams, more)
}

// publishIncidentChange announces a change to what an incident holds,
// to everyone who could see it before (its items were on camsBefore) or
// can see it now.
func (s *Server) publishIncidentChange(ctx context.Context, in store.Incident, by string, camsBefore []int64, more map[string]any) {
	if s.Bus == nil {
		return
	}
	after, err := s.Store.IncidentCameras(ctx, in.ID)
	if err != nil {
		s.Log.Error("read incident cameras", "err", err)
		after = []int64{-1}
	}
	s.publishIncidentWith(IncidentChanged, in, by, eitherCameras(camsBefore, after), more)
}

// publishIncidentWith announces a change to an incident whose items are
// on cams. data.cameras lists them, so the event goes only to users who
// may see the incident.
func (s *Server) publishIncidentWith(typ string, in store.Incident, by string, cams []int64, more map[string]any) {
	data := map[string]any{"incident_id": in.ID, "title": in.Title, "status": in.Status, "priority": in.Priority, "owner": in.Owner, "by": by, "cameras": cams}
	maps.Copy(data, more)
	s.publish(typ, 0, data)
}

// eitherCameras is who should hear of a change to an incident whose
// items were on before and are on after: anyone who could see it before
// or can now. Empty means everyone.
func eitherCameras(before, after []int64) []int64 {
	if !aboutCameras(before) || !aboutCameras(after) {
		return []int64{}
	}
	out := slices.Clone(before)
	for _, c := range after {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}

// incidentAllowed reports whether a user limited to allowed cameras may
// hear of an incident whose items are on cams: one of them is theirs, or
// it holds nothing about a camera.
func incidentAllowed(allowed []int64, cams any) bool {
	ids, _ := cams.([]int64)
	return !aboutCameras(ids) || anyAllowed(allowed, ids)
}

// aboutCameras reports whether an incident whose items are on cams holds
// anything about a camera: 0, an alarm with no camera, is for everyone.
func aboutCameras(cams []int64) bool {
	return slices.ContainsFunc(cams, func(c int64) bool { return c != 0 })
}

// listIncidents answers GET /api/v1/incidents?status=open&q=&limit=:
// the most recently changed first.
func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.IncidentFilter{Status: q.Get("status"), Text: q.Get("q")}
	if f.Status != "" && f.Status != store.IncidentOpen && f.Status != store.IncidentClosed {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadIncidentStatus.Error()})
		return
	}
	if len([]rune(f.Text)) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "search for at most 200 characters"})
		return
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	var err error
	if f.Only, err = s.restriction(r.Context(), who(r)); err != nil {
		s.internalError(w, "list incidents", err)
		return
	}
	list, err := s.Store.Incidents(r.Context(), f)
	if err != nil {
		s.internalError(w, "list incidents", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": list})
}

// getIncident returns an incident with the items the user may see.
func (s *Server) getIncident(w http.ResponseWriter, r *http.Request) {
	v, _, ok := s.incidentFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// visibleAlarm reads an alarm the user limited to allowed may see: one on
// their cameras, or with no camera, as in their alarm queue.
func (s *Server) visibleAlarm(ctx context.Context, allowed store.Restriction, id int64) (store.Alarm, error) {
	a, err := s.Store.Alarm(ctx, id)
	if err == nil && allowed != nil && a.CameraID != 0 && !slices.Contains(allowed, a.CameraID) {
		return store.Alarm{}, store.ErrNotFound
	}
	return a, err
}

// cameraName is a camera's name, or "" when it has gone.
func (s *Server) cameraName(ctx context.Context, id int64) (string, error) {
	if id == 0 {
		return "", nil
	}
	cam, err := s.Store.Camera(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return cam.Name, err
}

// alarmIncidentItem is the item for an alarm.
func (s *Server) alarmIncidentItem(ctx context.Context, a store.Alarm) (store.IncidentItem, error) {
	name, err := s.cameraName(ctx, a.CameraID)
	return store.IncidentItem{Type: store.IncidentAlarm, RefID: a.ID, CameraID: a.CameraID, CameraName: name, At: a.Started, EndAt: a.Ended}, err
}

// createIncident opens an incident, owned by the user, with any alarms
// they name in it.
func (s *Server) createIncident(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title    string  `json:"title"`
		Priority int     `json:"priority"`
		Summary  string  `json:"summary"`
		AlarmIDs []int64 `json:"alarm_ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.AlarmIDs) > MaxIncidentAlarms {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("choose up to %d alarms", MaxIncidentAlarms)})
		return
	}
	ctx, p := r.Context(), who(r)
	allowed, err := s.restriction(ctx, p)
	if err != nil {
		s.internalError(w, "create incident", err)
		return
	}
	var items []store.IncidentItem
	var seen []int64
	top := 0
	for _, id := range req.AlarmIDs {
		if id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alarm id"})
			return
		}
		if slices.Contains(seen, id) {
			continue
		}
		seen = append(seen, id)
		a, err := s.visibleAlarm(ctx, allowed, id)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("no such alarm: %d", id)})
			return
		}
		if err != nil {
			s.internalError(w, "create incident", err)
			return
		}
		it, err := s.alarmIncidentItem(ctx, a)
		if err != nil {
			s.internalError(w, "create incident", err)
			return
		}
		items = append(items, it)
		top = max(top, a.Priority)
	}
	// Left out, the priority is the most urgent alarm's, or normal.
	if req.Priority == 0 {
		req.Priority = store.PriorityNormal
		if top != 0 {
			req.Priority = top
		}
	}
	in := store.Incident{Title: req.Title, Priority: req.Priority, Summary: req.Summary, CreatedBy: p.Name}
	saved, err := s.Store.CreateIncident(ctx, &in, items, time.Now())
	if s.incidentError(w, "create incident", err) {
		return
	}
	s.audit(r, "", "incident.create", fmt.Sprintf("%d: %s (%d alarms)", in.ID, in.Title, len(saved)))
	s.publishMadeBookmarks(ctx, saved)
	s.publishIncident(ctx, IncidentCreated, in, p.Name, nil)
	got, items, err := s.Store.Incident(ctx, in.ID, allowed)
	if err != nil {
		s.internalError(w, "create incident", err)
		return
	}
	writeJSON(w, http.StatusCreated, incidentView{Incident: got, Items: items})
}

// publishMadeBookmarks tells apps of the bookmarks items made to keep
// their video, so recording timelines show them.
func (s *Server) publishMadeBookmarks(ctx context.Context, items []store.IncidentItem) {
	for _, it := range items {
		if it.BookmarkID == 0 {
			continue
		}
		if b, err := s.Store.Bookmark(ctx, it.BookmarkID); err == nil {
			s.publish(BookmarkAdded, b.CameraID, map[string]any{"id": b.ID, "start": b.Start, "note": b.Note, "by": b.By})
		}
	}
}

// ownerRefusal says why u can't own the incident, or "" when they can:
// they must be enabled, handle incidents and be able to see it.
func (s *Server) ownerRefusal(ctx context.Context, u store.User, id int64) (string, error) {
	switch {
	case u.Disabled:
		return u.Username + "'s account is disabled", nil
	case !u.Role.AtLeast(store.RoleOperator):
		return u.Username + " is a viewer and can't handle incidents", nil
	}
	allowed, err := s.restriction(ctx, principal{Name: u.Username, Role: u.Role, UserID: u.ID, Access: u.Access})
	if err != nil {
		return "", err
	}
	if _, _, err := s.Store.Incident(ctx, id, allowed); errors.Is(err, store.ErrNotFound) {
		return u.Username + " can't see this incident", nil
	} else if err != nil {
		return "", err
	}
	return "", nil
}

// updateIncident changes an incident's title, priority, summary, owner,
// status or outcome. Closing needs an outcome; a closed incident must be
// opened again to change, by its owner or an admin, so nobody else can
// open it to take out what others put in it.
func (s *Server) updateIncident(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title    *string `json:"title"`
		Priority *int    `json:"priority"`
		Summary  *string `json:"summary"`
		Owner    *string `json:"owner"`
		Status   *string `json:"status"`
		Outcome  *string `json:"outcome"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	v, allowed, ok := s.incidentFor(w, r)
	if !ok {
		return
	}
	ctx, user := r.Context(), who(r).Name
	if req.Status != nil && *req.Status == store.IncidentOpen && v.Status == store.IncidentClosed &&
		!who(r).Role.AtLeast(store.RoleAdmin) && !strings.EqualFold(user, v.Owner) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": fmt.Sprintf("only %s or an admin can open this incident again", v.Owner)})
		return
	}
	if req.Owner != nil {
		name := strings.TrimSpace(*req.Owner)
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose who owns the incident"})
			return
		}
		u, err := s.Store.UserByName(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("there is no user called %q", name)})
			return
		}
		if err != nil {
			s.internalError(w, "change incident", err)
			return
		}
		if u.Username != v.Owner {
			why, err := s.ownerRefusal(ctx, u, v.ID)
			if err != nil {
				s.internalError(w, "change incident", err)
				return
			}
			if why != "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": why})
				return
			}
		}
		req.Owner = &u.Username
	}
	change := store.IncidentChange{Title: req.Title, Priority: req.Priority, Summary: req.Summary, Owner: req.Owner, Status: req.Status, Outcome: req.Outcome}
	before, after, err := s.Store.UpdateIncident(ctx, v.ID, change, user, time.Now())
	if s.incidentError(w, "change incident", err) {
		return
	}
	var changed []string
	for _, f := range []struct {
		name string
		diff bool
	}{
		{"title", after.Title != before.Title}, {"priority", after.Priority != before.Priority}, {"summary", after.Summary != before.Summary},
		{"owner " + after.Owner, after.Owner != before.Owner}, {"outcome", after.Outcome != before.Outcome},
	} {
		if f.diff {
			changed = append(changed, f.name)
		}
	}
	target := strconv.FormatInt(after.ID, 10)
	if len(changed) > 0 {
		s.audit(r, user, "incident.update", target+": "+strings.Join(changed, ", "))
	}
	more := map[string]any{}
	if after.Owner != before.Owner {
		more["previous_owner"] = before.Owner
	}
	switch {
	case after.Status != before.Status && after.Status == store.IncidentClosed:
		s.audit(r, user, "incident.close", target)
		s.publishIncident(ctx, IncidentClosed, after, user, more)
	case after.Status != before.Status:
		s.audit(r, user, "incident.reopen", target)
		more["change"] = changeReopened
		s.publishIncident(ctx, IncidentChanged, after, user, more)
	default:
		more["change"] = changeEdited
		s.publishIncident(ctx, IncidentChanged, after, user, more)
	}
	got, items, err := s.Store.Incident(ctx, after.ID, allowed)
	if err != nil {
		s.internalError(w, "change incident", err)
		return
	}
	writeJSON(w, http.StatusOK, incidentView{Incident: got, Items: items})
}

// addIncidentItem adds an alarm, bookmark, export, clip or note to an
// open incident. The user must be able to see what it is about.
func (s *Server) addIncidentItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type     string     `json:"type"`
		RefID    int64      `json:"ref_id"`
		CameraID int64      `json:"camera_id"`
		At       *time.Time `json:"at"`
		EndAt    *time.Time `json:"end_at"`
		SHA256   string     `json:"sha256"`
		Text     string     `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	v, allowed, ok := s.incidentFor(w, r)
	if !ok {
		return
	}
	ctx, p := r.Context(), who(r)
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	it := store.IncidentItem{Type: req.Type, Text: req.Text, AddedBy: p.Name}
	var what string
	switch req.Type {
	case store.IncidentAlarm:
		if req.RefID <= 0 {
			bad("choose an alarm")
			return
		}
		a, err := s.visibleAlarm(ctx, allowed, req.RefID)
		if errors.Is(err, store.ErrNotFound) {
			bad("no such alarm")
			return
		}
		var ai store.IncidentItem
		if err == nil {
			ai, err = s.alarmIncidentItem(ctx, a)
		}
		if err != nil {
			s.internalError(w, "add to incident", err)
			return
		}
		it.RefID, it.CameraID, it.CameraName, it.At, it.EndAt = ai.RefID, ai.CameraID, ai.CameraName, ai.At, ai.EndAt
		what = fmt.Sprintf("alarm %d", a.ID)
	case store.IncidentBookmark:
		if req.RefID <= 0 {
			bad("choose a bookmark")
			return
		}
		b, err := s.Store.Bookmark(ctx, req.RefID)
		if err == nil && allowed != nil && !slices.Contains(allowed, b.CameraID) {
			err = store.ErrNotFound
		}
		if errors.Is(err, store.ErrNotFound) {
			bad("no such bookmark")
			return
		}
		if err == nil {
			it.CameraName, err = s.cameraName(ctx, b.CameraID)
		}
		if err != nil {
			s.internalError(w, "add to incident", err)
			return
		}
		it.RefID, it.CameraID, it.At, it.EndAt = b.ID, b.CameraID, b.Start, b.End
		what = fmt.Sprintf("bookmark %d", b.ID)
	case store.IncidentExport:
		sha := strings.ToLower(strings.TrimSpace(req.SHA256))
		if !store.ValidSHA256(sha) {
			bad("sha256 must be 64 hexadecimal characters")
			return
		}
		list, err := s.Store.ExportsWithHash(ctx, sha)
		if err != nil {
			s.internalError(w, "add to incident", err)
			return
		}
		i := slices.IndexFunc(list, func(e store.Export) bool { return allowed == nil || slices.Contains(allowed, e.CameraID) })
		if i < 0 {
			bad("this server has no export with that SHA-256")
			return
		}
		e := list[i]
		it.RefID, it.CameraID, it.CameraName, it.At, it.EndAt = e.ID, e.CameraID, e.CameraName, e.Start, &e.End
		what = fmt.Sprintf("export %d (sha256 %s)", e.ID, sha)
	case store.IncidentClip:
		if req.CameraID <= 0 || req.At == nil || req.EndAt == nil {
			bad("a clip needs a camera_id, a start (at) and an end (end_at)")
			return
		}
		cam, err := s.camera(ctx, p, req.CameraID)
		if errors.Is(err, errNoCamera) {
			bad("camera not found")
			return
		}
		if err != nil {
			s.internalError(w, "add to incident", err)
			return
		}
		length := req.EndAt.Sub(*req.At)
		if length < time.Second || length > store.MaxIncidentClip {
			bad("a clip must be 1 second to 24 hours long")
			return
		}
		if req.EndAt.After(time.Now().Add(time.Minute)) {
			bad("a clip can't end in the future")
			return
		}
		it.CameraID, it.CameraName, it.At, it.EndAt = cam.ID, cam.Name, *req.At, req.EndAt
		what = fmt.Sprintf("clip on camera %d (%s) from %s to %s", cam.ID, cam.Name, req.At.UTC().Format(time.RFC3339), req.EndAt.UTC().Format(time.RFC3339))
	case store.IncidentNote:
		what = "note"
	default:
		bad("type must be alarm, bookmark, export, clip or note")
		return
	}
	camsBefore, err := s.Store.IncidentCameras(ctx, v.ID)
	if err != nil {
		s.internalError(w, "add to incident", err)
		return
	}
	saved, err := s.Store.AddIncidentItem(ctx, v.ID, it, time.Now())
	if errors.Is(err, store.ErrIncidentItemExists) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "that " + req.Type + " is already in the incident"})
		return
	}
	if s.incidentError(w, "add to incident", err) {
		return
	}
	if req.Type == store.IncidentNote {
		what = fmt.Sprintf("note %d", saved.ID)
	}
	if saved.BookmarkID != 0 {
		what += fmt.Sprintf(", kept by bookmark %d", saved.BookmarkID)
	}
	s.audit(r, p.Name, "incident.item.add", fmt.Sprintf("%d: %s", v.ID, what))
	s.publishMadeBookmarks(ctx, []store.IncidentItem{saved})
	in, items, err := s.Store.Incident(ctx, v.ID, allowed)
	if err != nil {
		s.internalError(w, "add to incident", err)
		return
	}
	s.publishIncidentChange(ctx, in, p.Name, camsBefore, map[string]any{"change": changeItemAdded, "item_id": saved.ID, "item_type": saved.Type, "item_camera_id": saved.CameraID})
	for _, x := range items {
		if x.ID == saved.ID {
			saved = x
		}
	}
	writeJSON(w, http.StatusCreated, saved)
}

// deleteIncidentItem takes an item out of an open incident. Only whoever
// added it, or an admin, may: taking out a clip or an alarm can delete
// the bookmark that keeps its video, and operators can't delete each
// other's bookmarks.
func (s *Server) deleteIncidentItem(w http.ResponseWriter, r *http.Request) {
	itemID, ok := pathNumber(w, r, "item", "item")
	if !ok {
		return
	}
	v, allowed, ok := s.incidentFor(w, r)
	if !ok {
		return
	}
	ctx, p := r.Context(), who(r)
	it, err := s.Store.IncidentItem(ctx, v.ID, itemID)
	if err == nil && allowed != nil && it.Type != store.IncidentNote && !slices.Contains(allowed, it.CameraID) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such item"})
		return
	}
	if err != nil {
		s.internalError(w, "remove from incident", err)
		return
	}
	if !strings.EqualFold(it.AddedBy, p.Name) && !p.Role.AtLeast(store.RoleAdmin) {
		msg := fmt.Sprintf("only %s or an admin can remove this %s", it.AddedBy, it.Type)
		if it.Type == store.IncidentNote {
			msg = "only an admin can remove someone else's note"
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": msg})
		return
	}
	// An alarm or clip keeps its video for the incident. An admin taking
	// out one someone else added is asked for their password again, unless
	// they signed in moments ago, so a stolen session can't let that video
	// go.
	if it.BookmarkID != 0 && v.Status != store.IncidentClosed && !strings.EqualFold(it.AddedBy, p.Name) &&
		!s.confirmIdentity(w, r, "", "", "remove video someone else added to an incident") {
		return
	}
	camsBefore, err := s.Store.IncidentCameras(ctx, v.ID)
	if err != nil {
		s.internalError(w, "remove from incident", err)
		return
	}
	removed, err := s.Store.DeleteIncidentItem(ctx, v.ID, itemID, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such item"})
		return
	}
	if s.incidentError(w, "remove from incident", err) {
		return
	}
	what := fmt.Sprintf("%s %d", it.Type, it.RefID)
	if it.RefID == 0 {
		what = fmt.Sprintf("%s %d", it.Type, it.ID)
	}
	s.audit(r, p.Name, "incident.item.remove", fmt.Sprintf("%d: %s", v.ID, what))
	for _, b := range removed {
		s.publish(BookmarkRemoved, b.CameraID, map[string]any{"id": b.ID})
	}
	s.publishIncidentChange(ctx, v.Incident, p.Name, camsBefore, map[string]any{"change": changeItemRemoved, "item_id": it.ID, "item_type": it.Type, "item_camera_id": it.CameraID})
	w.WriteHeader(http.StatusNoContent)
}

// deleteIncident deletes an incident and what it holds, with the
// bookmarks it made; its recordings then age out as usual.
func (s *Server) deleteIncident(w http.ResponseWriter, r *http.Request) {
	v, _, ok := s.incidentFor(w, r)
	if !ok {
		return
	}
	// The alarms and clips in it keep their video for it. Deleting one
	// that does asks for the admin's password again, unless they signed
	// in moments ago, so a stolen session can't let that video go.
	if slices.ContainsFunc(v.Items, func(it store.IncidentItem) bool { return it.BookmarkID != 0 }) &&
		!s.confirmIdentity(w, r, "", "", "delete an incident that keeps video") {
		return
	}
	ctx := r.Context()
	// Who may hear of it is decided before it goes.
	cams, err := s.Store.IncidentCameras(ctx, v.ID)
	if err != nil {
		s.internalError(w, "delete incident", err)
		return
	}
	removed, err := s.Store.DeleteIncident(ctx, v.ID)
	if s.incidentError(w, "delete incident", err) {
		return
	}
	s.audit(r, "", "incident.delete", fmt.Sprintf("%d: %s", v.ID, v.Title))
	for _, b := range removed {
		s.publish(BookmarkRemoved, b.CameraID, map[string]any{"id": b.ID})
	}
	s.publishIncidentWith(IncidentChanged, v.Incident, who(r).Name, cams, map[string]any{"change": changeDeleted})
	w.WriteHeader(http.StatusNoContent)
}
