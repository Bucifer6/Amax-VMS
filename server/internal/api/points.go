package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/integrations"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// PointChanged is the event sent when a point's state changes.
const PointChanged = "point.changed"

// IntegrationRunner runs integrations; Reload is called after changes.
type IntegrationRunner interface {
	Reload()
	Status() map[int64]integrations.Status
}

type integrationView struct {
	store.Integration
	Status *integrations.Status `json:"status,omitempty"`
}

func (s *Server) reloadIntegrations() {
	if s.Integrations != nil {
		s.Integrations.Reload()
	}
}

// listIntegrations lists the integrations with other systems, and how each
// one's link is doing.
func (s *Server) listIntegrations(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Integrations(r.Context(), false)
	if err != nil {
		s.internalError(w, "list integrations", err)
		return
	}
	var status map[int64]integrations.Status
	if s.Integrations != nil {
		status = s.Integrations.Status()
	}
	out := make([]integrationView, len(list))
	for i, in := range list {
		out[i].Integration = in
		if st, ok := status[in.ID]; ok {
			out[i].Status = &st
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// integrationPresets offers starting settings, such as fire panel patterns.
func (s *Server) integrationPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"fire_panel_patterns": integrations.FirePanelPatterns,
		"kinds":               store.PointKinds,
	})
}

// testLine shows what patterns make of a panel line, so admins can tune
// them before saving.
func (s *Server) testLine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Patterns []store.LinePattern `json:"patterns"`
		Kind     string              `json:"kind"`
		Line     string              `json:"line"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	p, err := integrations.NewParser(req.Patterns, req.Kind)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	u, ok := p.Parse(integrations.CleanLine(req.Line))
	switch {
	case !ok:
		writeJSON(w, http.StatusOK, map[string]any{"matched": false})
	case u.Reset:
		writeJSON(w, http.StatusOK, map[string]any{"matched": true, "reset": true})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"matched": true, "point": u.Key, "state": u.State, "kind": u.Kind})
	}
}

// addIntegration adds an integration with another system; the running
// integrations are reloaded to take it up.
func (s *Server) addIntegration(w http.ResponseWriter, r *http.Request) {
	var in store.Integration
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	in.ID = 0
	in, err := s.Store.AddIntegration(r.Context(), in)
	if s.integrationError(w, "add integration", err) {
		return
	}
	s.audit(r, "", "integration.add", fmt.Sprintf("integration %d %s %q", in.ID, in.Type, in.Name))
	s.reloadIntegrations()
	in.Config.PasswordSet, in.Config.Password = in.Config.Password != "", ""
	writeJSON(w, http.StatusCreated, in)
}

// updateIntegration replaces an integration's name, settings and whether
// it is on, and reloads the running integrations. An empty password keeps
// the saved one unless clear_password is set; another address, or turning
// TLS off, needs it again.
func (s *Server) updateIntegration(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		store.Integration
		ClearPassword bool `json:"clear_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	req.ID = id
	in, err := s.Store.UpdateIntegration(r.Context(), req.Integration, req.ClearPassword)
	if errors.Is(err, store.ErrIntegrationPasswordAgain) {
		s.audit(r, "", "integration.update.refused", fmt.Sprintf("integration %d saved password not sent to %s (TLS %v)", id, req.Config.Address, req.Config.TLS))
	}
	if s.integrationError(w, "update integration", err) {
		return
	}
	s.audit(r, "", "integration.update", fmt.Sprintf("integration %d %q", in.ID, in.Name))
	s.reloadIntegrations()
	writeJSON(w, http.StatusOK, in)
}

// deleteIntegration removes an integration and its points.
func (s *Server) deleteIntegration(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.integrationError(w, "delete integration", s.Store.DeleteIntegration(r.Context(), id)) {
		return
	}
	s.audit(r, "", "integration.delete", fmt.Sprintf("integration %d", id))
	s.reloadIntegrations()
	w.WriteHeader(http.StatusNoContent)
}

// newIntegrationToken gives an HTTP integration a new token. The old one
// stops working at once.
func (s *Server) newIntegrationToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, err := s.Store.NewIntegrationToken(r.Context(), id)
	if s.integrationError(w, "integration token", err) {
		return
	}
	s.audit(r, "", "integration.token", fmt.Sprintf("integration %d %q", in.ID, in.Name))
	writeJSON(w, http.StatusOK, in)
}

// listPoints lists the points (inputs and states) integrations report. A
// user limited to some cameras sees the points linked to at least one of
// them.
func (s *Server) listPoints(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Points(r.Context(), 0)
	if err != nil {
		s.internalError(w, "list points", err)
		return
	}
	// Like doors, a user limited to some cameras sees the points linked
	// to at least one of them.
	visible, err := s.visibleSet(r.Context(), who(r))
	if err != nil {
		s.internalError(w, "list points", err)
		return
	}
	if visible != nil {
		list = slices.DeleteFunc(list, func(pt store.Point) bool {
			return !slices.ContainsFunc(pt.Cameras, func(id int64) bool { return visible[id] })
		})
	}
	writeJSON(w, http.StatusOK, list)
}

// updatePoint changes a point's name, kind or cameras. Its open alarms move
// with it.
func (s *Server) updatePoint(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name    string  `json:"name"`
		Kind    string  `json:"kind"`
		Cameras []int64 `json:"cameras"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	s.pointsMu.Lock()
	defer s.pointsMu.Unlock()
	old, err := s.Store.Point(r.Context(), id)
	if s.integrationError(w, "update point", err) {
		return
	}
	p, err := s.Store.UpdatePoint(r.Context(), id, req.Name, req.Kind, req.Cameras)
	if s.integrationError(w, "update point", err) {
		return
	}
	if err := s.movePointAlarms(r.Context(), old, p, time.Now().UTC()); err != nil {
		s.Log.Warn("integrations: cannot move a changed point's alarms", "point", id, "err", err)
	}
	s.audit(r, "", "point.update", fmt.Sprintf("point %d %q", p.ID, p.Name))
	writeJSON(w, http.StatusOK, p)
}

// deletePoint removes a point and ends its alarms.
func (s *Server) deletePoint(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.pointsMu.Lock()
	defer s.pointsMu.Unlock()
	old, err := s.Store.Point(r.Context(), id)
	if s.integrationError(w, "delete point", err) {
		return
	}
	if s.integrationError(w, "delete point", s.Store.DeletePoint(r.Context(), id)) {
		return
	}
	// A point that is gone can't return to normal, so its alarms end now.
	if err := s.movePointAlarms(r.Context(), old, store.Point{}, time.Now().UTC()); err != nil {
		s.Log.Warn("integrations: cannot end a deleted point's alarms", "point", id, "err", err)
	}
	s.audit(r, "", "point.delete", fmt.Sprintf("point %d", id))
	w.WriteHeader(http.StatusNoContent)
}

// inboundPoint takes a point change from another system, which signs in
// with its HTTP integration's token: "Authorization: Bearer int_...".
func (s *Server) inboundPoint(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	in, ok := s.integrationFromToken(w, r, "point event")
	if !ok {
		return
	}
	var req struct {
		Point string `json:"point"`
		State any    `json:"state"`
		Text  string `json:"text"`
		Kind  string `json:"kind"`
		Reset bool   `json:"reset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	u := integrations.Update{Key: req.Point, Text: req.Text, Kind: req.Kind, Reset: req.Reset, At: now.UTC()}
	if !req.Reset {
		if req.State == nil || strings.TrimSpace(req.Point) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"point": "...", "state": "active"} or {"reset": true}`})
			return
		}
		u.State = integrations.StateFromText(fmt.Sprint(req.State))
	}
	if u.Kind == "" {
		u.Kind = in.Config.Kind
	}
	if err := s.applyPoint(r.Context(), in.ID, u); err != nil {
		if s.integrationError(w, "point event", err) {
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// integrationFromToken finds the HTTP integration whose token the request
// carries ("Authorization: Bearer int_..."), or answers the request.
//
// The token is checked first: a valid one always gets through, whatever
// else came from the same address. Bad ones are limited on their own
// (see badIntakeToken).
func (s *Server) integrationFromToken(w http.ResponseWriter, r *http.Request, what string) (store.Integration, bool) {
	now := time.Now()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "int_") {
		s.badIntakeToken(w, r, "integration", "send the integration's token as Authorization: Bearer int_...")
		return store.Integration{}, false
	}
	in, err := s.Store.IntegrationForToken(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		s.badIntakeToken(w, r, "integration", "unknown token")
		return store.Integration{}, false
	}
	if err != nil {
		s.internalError(w, what, err)
		return store.Integration{}, false
	}
	// A call with the token shows the other system is alive, for the
	// integration's "expect a message" check.
	if err := s.Store.TouchIntegration(r.Context(), in.ID, now); err != nil {
		s.Log.Warn("integrations: cannot save when it last sent something", "integration", in.ID, "err", err)
	}
	return in, true
}

// SetVirtualPoint sets a point of an HTTP integration to active or
// normal, for the rules' set_point action.
func (s *Server) SetVirtualPoint(ctx context.Context, pointID int64, state string) error {
	p, err := s.Store.Point(ctx, pointID)
	if err != nil {
		return fmt.Errorf("point %d: %w", pointID, err)
	}
	in, err := s.Store.Integration(ctx, p.IntegrationID, false)
	if err != nil {
		return fmt.Errorf("point %d: %w", pointID, err)
	}
	if in.Type != store.IntegrationHTTP {
		return errors.New("only points of HTTP integrations can be set by rules; others follow their panel")
	}
	return s.applyPoint(ctx, in.ID, integrations.Update{Key: p.Key, Kind: p.Kind, State: state, Text: p.Text, At: time.Now().UTC()})
}

// PointSink is the integrations manager's sink.
func (s *Server) PointSink(ctx context.Context, integrationID int64, u integrations.Update) error {
	err := s.applyPoint(ctx, integrationID, u)
	if err != nil && ctx.Err() == nil {
		s.Log.Warn("integrations: cannot record point", "integration", integrationID, "point", u.Key, "err", err)
	}
	return err
}

// applyPoint saves a change, tells clients, and raises or ends the point's
// alarm on its cameras (or with no camera, when it has none).
func (s *Server) applyPoint(ctx context.Context, integrationID int64, u integrations.Update) error {
	s.pointsMu.Lock()
	defer s.pointsMu.Unlock()
	var changed []store.Point
	if u.Reset {
		list, err := s.Store.ResetPoints(ctx, integrationID, u.At)
		if err != nil {
			return err
		}
		changed = list
	} else {
		p, ok, err := s.Store.SetPointState(ctx, integrationID, u.Key, u.Kind, u.State, u.Text, u.At)
		if err != nil {
			return err
		}
		if ok {
			changed = []store.Point{p}
		} else if u.Again {
			// Sent again because it may not have been recorded in full:
			// the state was, so its alarms may not have been.
			return s.pointAlarms(ctx, p)
		}
	}
	for _, p := range changed {
		data := map[string]any{
			"point_id": p.ID, "integration_id": p.IntegrationID, "key": p.Key, "name": p.Name,
			"kind": p.Kind, "state": p.State, "text": p.Text, "cameras": p.Cameras,
		}
		// A point a rule set says how many rules led to it, so rules that
		// set each other's points stop before they can loop.
		if hops := rules.Hops(ctx); hops > 0 {
			data[rules.RuleHops] = hops
		}
		s.publishAt(PointChanged, 0, p.Changed, data)
		if err := s.pointAlarms(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// pointAlarms raises or ends a point's alarms, on its cameras, as its
// state says. An alarm already open isn't raised again.
func (s *Server) pointAlarms(ctx context.Context, p store.Point) error {
	for _, cam := range pointCameras(p) {
		for kind, on := range pointAlarmKinds(p) {
			if err := s.pointAlarm(ctx, cam, kind, p, on); err != nil {
				return err
			}
		}
	}
	return nil
}

// pointCameras are the cameras a point's alarms are on: its own, or none.
func pointCameras(p store.Point) []int64 {
	if len(p.Cameras) == 0 {
		return []int64{0}
	}
	return p.Cameras
}

// pointAlarmKinds says which alarms a point in its state has on. An
// active point raises an alarm of its kind; a fault raises a "fault"
// alarm. Each ends when the point leaves that state.
func pointAlarmKinds(p store.Point) map[string]bool {
	alarms := map[string]bool{p.Kind: p.State == store.PointActive}
	if p.Kind == "fault" {
		alarms[p.Kind] = p.State != store.PointNormal
	} else {
		alarms["fault"] = p.State == store.PointFault
	}
	return alarms
}

// movePointAlarms follows an admin's change to a point: its open alarms
// are found by camera, kind and the point's name, so a new name, kind or
// cameras ends those under the old ones and starts them under the new
// ones. Otherwise they would stay open once the point is back to normal.
// A zero p is a deleted point, whose alarms all end. Call with pointsMu.
func (s *Server) movePointAlarms(ctx context.Context, old, p store.Point, now time.Time) error {
	type key struct {
		cam  int64
		kind string
	}
	on := func(p store.Point) map[key]bool {
		out := map[key]bool{}
		if p.ID == 0 {
			return out
		}
		for _, cam := range pointCameras(p) {
			for kind, active := range pointAlarmKinds(p) {
				if active {
					out[key{cam, kind}] = true
				}
			}
		}
		return out
	}
	was, is := on(old), on(p)
	same := old.Name == p.Name
	old.Changed, p.Changed = now, now
	for k := range was {
		if !(same && is[k]) {
			if err := s.pointAlarm(ctx, k.cam, k.kind, old, false); err != nil {
				return err
			}
		}
	}
	for k := range is {
		if !(same && was[k]) {
			if err := s.pointAlarm(ctx, k.cam, k.kind, p, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) pointAlarm(ctx context.Context, cam int64, kind string, p store.Point, on bool) error {
	data := map[string]any{"kind": kind, "source": p.Name, "point_id": p.ID}
	if hops := rules.Hops(ctx); hops > 0 {
		data[rules.RuleHops] = hops
	}
	if on {
		a, isNew, err := s.Store.StartAlarm(ctx, cam, kind, p.Name, p.Changed)
		if err == nil && isNew {
			s.publishAt(alarmStarted, cam, p.Changed, alarmData(a, data))
		}
		return err
	}
	a, ended, err := s.Store.EndAlarm(ctx, cam, kind, p.Name, p.Changed)
	if err == nil && ended {
		data["started_at"] = a.Started
		s.publishAt(alarmEnded, cam, p.Changed, alarmData(a, data))
	}
	return err
}

// integrationError answers 400, 404 or 500 for err and reports true, or
// reports false when err is nil.
func (s *Server) integrationError(w http.ResponseWriter, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrBadIntegration):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimPrefix(err.Error(), store.ErrBadIntegration.Error()+": ")})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	default:
		s.internalError(w, what, err)
	}
	return true
}
