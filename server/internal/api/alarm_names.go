package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// alarmNamesDays is how far back alarm names look when the request
// gives no start.
const alarmNamesDays = 30

// alarmNamesMaxDays is the longest time alarm names are counted over:
// longer would read and group a busy site's whole alarm history.
const alarmNamesMaxDays = 90

// Where alarms come from, as each alarm name's origin says.
const (
	// originCamera is what the camera itself detects and sends over
	// ONVIF: motion, tamper, inputs and its own analytics.
	originCamera = "camera"
	// originServer is the server's own motion, object detection and
	// enhanced analytics rules.
	originServer = "server"
	originRule   = "rule"
	originManual = "manual"
	originPoint  = "point"
	originDoor   = "door"
	originOther  = "other"
)

// cameraAlarmKinds are the kinds the ONVIF worker raises.
var cameraAlarmKinds = []string{onvif.AlarmMotion, onvif.AlarmTamper, onvif.AlarmInput, onvif.AlarmPerson, onvif.AlarmVehicle, onvif.AlarmObject}

// doorAlarmKinds are the kinds a door's events raise.
var doorAlarmKinds = []string{store.DoorAlarmKind(store.DoorDenied), store.DoorAlarmKind(store.DoorForced), store.DoorAlarmKind(store.DoorHeld)}

// alarmOrigin works out what raised an alarm from its kind, source and
// camera, as the server raises them: rules, operators, doors and the
// server's analytics each have their own kinds or source. A point's
// alarm has its kind (which can be one a camera sends too, such as
// tamper) and the point's name, on the point's cameras. An alarm from a
// point since renamed, moved or deleted, of a kind a camera sends,
// counts as the camera's.
func (s *Server) alarmOrigin(ctx context.Context) (func(kind, source string, camera int64) string, error) {
	points, err := s.Store.Points(ctx, 0)
	if err != nil {
		return nil, err
	}
	type at struct {
		kind, source string
		camera       int64
	}
	fromPoint := map[at]bool{}
	for _, p := range points {
		for _, cam := range pointCameras(p) {
			for kind := range pointAlarmKinds(p) {
				fromPoint[at{kind, p.Name, cam}] = true
			}
		}
	}
	return func(kind, source string, camera int64) string {
		switch {
		case kind == rules.AlarmKind:
			return originRule
		case kind == ManualAlarmKind:
			return originManual
		case slices.Contains(doorAlarmKinds, kind):
			return originDoor
		case source == analytics.Source || slices.Contains(store.RuleTypes, kind):
			return originServer
		case fromPoint[at{kind, source, camera}]:
			return originPoint
		case slices.Contains(cameraAlarmKinds, kind):
			return originCamera
		case slices.Contains(store.PointKinds, kind):
			return originPoint
		}
		return originOther
	}, nil
}

// listAlarmNames returns each kind and source of alarm on the cameras the
// user may see, with its cameras, count and origin, such as the rules a
// camera's own analytics raise ("Day activity"), for picking them in
// rules and search. camera keeps to one camera; after and before bound
// the start time, after being 30 days before before (or now) when not
// given, and at most 90 days apart.
func (s *Server) listAlarmNames(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	f := store.AlarmNameFilter{Before: time.Now().Add(time.Minute)}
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
	if q.Get("after") == "" {
		f.After = f.Before.AddDate(0, 0, -alarmNamesDays)
	}
	if !f.After.Before(f.Before) {
		bad("after must be before before")
		return
	}
	if f.Before.Sub(f.After) > alarmNamesMaxDays*24*time.Hour {
		bad("after and before must be at most 90 days apart")
		return
	}
	var err error
	if f.Only, err = s.alarmRestriction(r.Context(), who(r)); err != nil {
		s.internalError(w, "list alarm names", err)
		return
	}
	if f.Origin, err = s.alarmOrigin(r.Context()); err != nil {
		s.internalError(w, "list alarm names", err)
		return
	}
	names, err := s.Store.AlarmNames(r.Context(), f)
	if err != nil {
		s.internalError(w, "list alarm names", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"names": names})
}
