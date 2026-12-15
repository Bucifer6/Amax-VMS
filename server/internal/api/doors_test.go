package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestDoors(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()

	var cams []int64
	for i, g := range []string{"Site A", "Site B"} {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i+1), Group: g}
		if err := s.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		cams = append(cams, c.ID)
	}

	// An admin adds a system and gets its token once.
	res, body := doAs(t, ts, token, "POST", "/api/v1/access/systems", map[string]string{"name": " Main  ACS "})
	var sys store.AccessSystem
	json.Unmarshal(body, &sys)
	if res.StatusCode != http.StatusCreated || sys.Name != "Main ACS" || !strings.HasPrefix(sys.Token, "acs_") {
		t.Fatalf("add system: %d %s", res.StatusCode, body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/access/systems", nil); strings.Contains(string(body), "acs_") {
		t.Errorf("list shows the token: %s", body)
	}

	// The system sends events with its token; a new door appears.
	send := func(tok string, ev map[string]any) (*http.Response, []byte) {
		return doAs(t, ts, tok, "POST", "/api/v1/access/events", ev)
	}
	if res, _ := send("acs_wrong", map[string]any{"door": "1", "event": "granted"}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", res.StatusCode)
	}
	if res, _ := send(token, map[string]any{"door": "1", "event": "granted"}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("admin token at the door endpoint: %d", res.StatusCode)
	}
	// Each wrong token is announced like a failed sign-in.
	for range 2 {
		if e := nextEvent(t, sub); e.Type != events.LoginFailed || e.Data["token"] != "access system" {
			t.Errorf("wrong token event: %+v", e)
		}
	}
	if res, body := send(sys.Token, map[string]any{"door": "1", "event": "exploded"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad kind: %d %s", res.StatusCode, body)
	}
	if res, _ := send(sys.Token, map[string]any{"door": "1", "event": "unlocked"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("systems can't send unlocked: %d", res.StatusCode)
	}
	if res, _ := send(sys.Token, map[string]any{"door": "1", "event": "granted", "at": time.Now().Add(time.Hour)}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("future time: %d", res.StatusCode)
	}
	if res, body := send(sys.Token, map[string]any{"door": "1", "door_name": "Front door", "event": "granted", "person": "Jane Smith", "credential": "4411"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("granted: %d %s", res.StatusCode, body)
	}
	if e := nextEvent(t, sub); e.Type != DoorEventType || e.Data["person"] != "Jane Smith" {
		t.Errorf("live event: %+v", e)
	}
	var doors struct{ Doors []store.Door }
	_, body = doAs(t, ts, token, "GET", "/api/v1/doors", nil)
	json.Unmarshal(body, &doors)
	if len(doors.Doors) != 1 || doors.Doors[0].Name != "Front door" || doors.Doors[0].Last == nil || doors.Doors[0].Last.Kind != "granted" {
		t.Fatalf("doors: %s", body)
	}
	door := doors.Doors[0].ID

	// Link it to camera A, then a forced door is an alarm on that camera.
	if res, body := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/doors/%d", door), map[string]any{"cameras": []int64{999}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown camera: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/doors/%d", door), map[string]any{"cameras": []int64{cams[0]}, "unlock_url": "ftp://x"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad unlock: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/doors/%d", door), map[string]any{"cameras": []int64{cams[0]}}); res.StatusCode != http.StatusOK {
		t.Fatalf("link: %d %s", res.StatusCode, body)
	}
	if res, body := send(sys.Token, map[string]any{"door": "1", "event": "forced"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("forced: %d %s", res.StatusCode, body)
	}
	got := map[string]bool{}
	for range 3 {
		got[nextEvent(t, sub).Type] = true
	}
	if !got[DoorEventType] || !got[alarmStarted] || !got[alarmEnded] {
		t.Errorf("events for forced door: %v", got)
	}
	alarms, _ := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
	if len(alarms) != 1 || alarms[0].Kind != "door_forced" || alarms[0].CameraID != cams[0] || alarms[0].Source != "Front door" || alarms[0].Ended == nil {
		t.Errorf("alarms: %+v", alarms)
	}

	// A viewer limited to Site B doesn't see the door or its events.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "operator",
		"camera_access": map[string]any{"groups": []string{"Site B"}}}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	if _, body := doAs(t, ts, guard, "GET", "/api/v1/doors", nil); !strings.Contains(string(body), `"doors":[]`) {
		t.Errorf("guard sees doors: %s", body)
	}
	if _, body := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/doors/events?door=%d", door), nil); !strings.Contains(string(body), `"events":[]`) {
		t.Errorf("guard sees events: %s", body)
	}
	if res, _ := doAs(t, ts, guard, "POST", fmt.Sprintf("/api/v1/doors/%d/unlock", door), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("guard unlocks a hidden door: %d", res.StatusCode)
	}

	// Event search by kind and person.
	_, body = doAs(t, ts, token, "GET", "/api/v1/doors/events?person=jane", nil)
	var evs struct{ Events []store.DoorEvent }
	json.Unmarshal(body, &evs)
	if len(evs.Events) != 1 || evs.Events[0].Credential != "4411" {
		t.Errorf("person search: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/doors/events?kind=forced&kind=held", nil)
	json.Unmarshal(body, &evs)
	if len(evs.Events) != 1 || evs.Events[0].Kind != "forced" {
		t.Errorf("kind search: %s", body)
	}
	if res, _ := doAs(t, ts, token, "GET", "/api/v1/doors/events?kind=bad", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad kind filter: %d", res.StatusCode)
	}

	// Unlock: none set, then a working address, then a failing one.
	if res, _ := doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/doors/%d/unlock", door), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("unlock with no address: %d", res.StatusCode)
	}
	var calls atomic.Int32
	var fail, prg atomic.Bool
	acs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if prg.Load() {
			// A relay web page that answers the POST with its result page.
			if r.URL.Path == "/open" {
				http.Redirect(w, r, "/status", http.StatusSeeOther)
			}
			return
		}
		if r.Method != http.MethodPost || r.URL.Query().Get("key") != "s3cret" {
			w.WriteHeader(http.StatusBadRequest)
		}
		if fail.Load() {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer acs.Close()
	_, body = doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/doors/%d", door), map[string]any{"unlock_url": acs.URL + "/open?key=s3cret"})
	if strings.Contains(string(body), "s3cret") || !strings.Contains(string(body), `"unlock_set":true`) {
		t.Errorf("unlock address shown or not set: %s", body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/doors", nil); strings.Contains(string(body), "s3cret") {
		t.Errorf("list shows the unlock address: %s", body)
	}
	if res, body := doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/doors/%d/unlock", door), nil); res.StatusCode != http.StatusOK || calls.Load() != 1 {
		t.Errorf("unlock: %d %s (calls %d)", res.StatusCode, body, calls.Load())
	}
	fail.Store(true)
	if res, body := doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/doors/%d/unlock", door), nil); res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "403") {
		t.Errorf("failed unlock: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/doors/events?door=%d&kind=unlocked", door), nil)
	json.Unmarshal(body, &evs)
	if len(evs.Events) != 1 || evs.Events[0].Person != "system" {
		t.Errorf("unlock events: %s", body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/audit", nil); !strings.Contains(string(body), "door.unlock") || !strings.Contains(string(body), "door.unlock.failed") {
		t.Errorf("audit: %s", body)
	}
	// The door opened, so a redirect to a result page on the same device
	// is not a failure.
	prg.Store(true)
	if res, body := doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/doors/%d/unlock", door), nil); res.StatusCode != http.StatusOK {
		t.Errorf("unlock answered with a redirect: %d %s", res.StatusCode, body)
	}

	// A viewer can't unlock; a new token stops the old one.
	if res, _ := doAs(t, ts, guard, "PATCH", fmt.Sprintf("/api/v1/doors/%d", door), map[string]any{"name": "x"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator edits door: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/access/systems/%d/token", sys.ID), nil)
	var renewed store.AccessSystem
	json.Unmarshal(body, &renewed)
	if res, _ := send(sys.Token, map[string]any{"door": "1", "event": "granted"}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("old token still works: %d", res.StatusCode)
	}
	if res, _ := send(renewed.Token, map[string]any{"door": "1", "event": "granted"}); res.StatusCode != http.StatusCreated {
		t.Errorf("new token: %d", res.StatusCode)
	}

	// Deleting the system removes its doors.
	if res, _ := doAs(t, ts, token, "DELETE", fmt.Sprintf("/api/v1/access/systems/%d", sys.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete system: %d", res.StatusCode)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/doors", nil); !strings.Contains(string(body), `"doors":[]`) {
		t.Errorf("doors left: %s", body)
	}
}

func nextEvent(t *testing.T, ch <-chan events.Event) events.Event {
	t.Helper()
	for {
		select {
		case e := <-ch:
			if e.Type == store.RuleUserAction {
				continue // the audit log's feed for rules
			}
			return e
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
		return events.Event{}
	}
}

// TestDoorWithoutCameraRaisesAlarm checks that a door with no linked
// camera, such as a fire exit a connector has just added, still raises an
// alarm operators can acknowledge.
func TestDoorWithoutCameraRaisesAlarm(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()

	_, body := doAs(t, ts, token, "POST", "/api/v1/access/systems", map[string]string{"name": "Main ACS"})
	var sys store.AccessSystem
	json.Unmarshal(body, &sys)
	if res, body := doAs(t, ts, sys.Token, "POST", "/api/v1/access/events", map[string]any{"door": "9", "door_name": "Fire exit", "event": "forced"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("forced: %d %s", res.StatusCode, body)
	}
	var started events.Event
	for range 3 {
		if e := nextEvent(t, sub); e.Type == alarmStarted {
			started = e
		}
	}
	if started.Type != alarmStarted || started.CameraID != 0 || started.Data["source"] != "Fire exit" || started.Data["door_id"] == nil {
		t.Errorf("alarm event: %+v", started)
	}
	alarms, _ := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
	if len(alarms) != 1 || alarms[0].Kind != "door_forced" || alarms[0].CameraID != 0 || alarms[0].Source != "Fire exit" || alarms[0].Ended == nil {
		t.Fatalf("alarms: %+v", alarms)
	}
	if res, body := doAs(t, ts, token, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", alarms[0].ID), nil); res.StatusCode != http.StatusOK {
		t.Errorf("ack: %d %s", res.StatusCode, body)
	}
}

// TestRestrictedUserHandlesAlarmsWithNoCamera checks that an alarm with no
// camera, which a user limited to some cameras is sent live, is also in
// their history and can be opened and acknowledged, while another
// camera's alarm stays hidden.
func TestRestrictedUserHandlesAlarmsWithNoCamera(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	gate := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A"}
	yard := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site B"}
	s.Store.AddCamera(ctx, &gate)
	s.Store.AddCamera(ctx, &yard)
	now := time.Now()
	fire, _, _ := s.Store.StartAlarm(ctx, 0, "door_forced", "Fire exit", now.Add(-3*time.Second))
	other, _, _ := s.Store.StartAlarm(ctx, yard.ID, "motion", "", now.Add(-2*time.Second))
	mine, _, _ := s.Store.StartAlarm(ctx, gate.ID, "motion", "", now.Add(-time.Second))
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "operator password 1", "role": "operator",
		"camera_access": map[string]any{"groups": []string{"Site A"}}})
	guard := loginAs(t, ts, "guard", "operator password 1")

	_, body := doAs(t, ts, guard, "GET", "/api/v1/alarms", nil)
	var list struct{ Alarms []store.Alarm }
	json.Unmarshal(body, &list)
	var ids []int64
	for _, a := range list.Alarms {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []int64{mine.ID, fire.ID}) {
		t.Fatalf("guard's history has %v, want %v", ids, []int64{mine.ID, fire.ID})
	}
	if res, body := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", fire.ID), nil); res.StatusCode != http.StatusOK {
		t.Errorf("open: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, guard, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", fire.ID), nil); res.StatusCode != http.StatusOK {
		t.Errorf("ack: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", other.ID), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("another camera's alarm: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", other.ID), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("ack of another camera's alarm: %d", res.StatusCode)
	}
}
