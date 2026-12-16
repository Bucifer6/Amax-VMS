package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// alarmTest is a server with two cameras in different groups and some
// users to handle alarms with.
type alarmTest struct {
	api      *Server
	ts       *httptest.Server
	seen     <-chan events.Event
	camA     int64
	camB     int64
	op, op2  string // operators who see every camera
	limited  string // an operator who sees only camera B
	guard    string // a viewer
	alarmIDs map[string]int64
}

func newAlarmTest(t *testing.T) *alarmTest {
	t.Helper()
	api := newCameraAPI(t)
	api.Bus = &events.Bus{}
	seen, stop := api.Bus.Subscribe(512)
	t.Cleanup(stop)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	at := &alarmTest{api: api, ts: ts, seen: seen, alarmIDs: map[string]int64{}}
	for i, g := range []string{"Site A", "Site B"} {
		c := store.Camera{Name: "cam " + g, DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i+1), Group: g}
		if err := api.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			at.camA = c.ID
		} else {
			at.camB = c.ID
		}
	}
	add := func(name, role string, access any) string {
		t.Helper()
		body := map[string]any{"username": name, "password": name + " password 1", "role": role}
		if access != nil {
			body["camera_access"] = access
		}
		if res, b := doAs(t, ts, token, "POST", "/api/v1/users", body); res.StatusCode != http.StatusCreated {
			t.Fatalf("add %s: %d %s", name, res.StatusCode, b)
		}
		return loginAs(t, ts, name, name+" password 1")
	}
	at.op = add("sam", "operator", nil)
	at.op2 = add("alex", "operator", nil)
	at.limited = add("kim", "operator", map[string]any{"groups": []string{"Site B"}})
	at.guard = add("guard", "viewer", nil)
	add("vic", "viewer", nil)
	add("old", "operator", nil)
	var users struct{ Users []store.User }
	_, b := doAs(t, ts, token, "GET", "/api/v1/users", nil)
	json.Unmarshal(b, &users)
	for _, u := range users.Users {
		if u.Username == "old" {
			doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/users/%d", u.ID), map[string]any{"disabled": true})
		}
	}
	return at
}

// start raises an alarm of a kind on a camera, a minute ago.
func (at *alarmTest) start(t *testing.T, name string, cam int64, kind string) int64 {
	t.Helper()
	a, _, err := at.api.Store.StartAlarm(context.Background(), cam, kind, name, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	at.alarmIDs[name] = a.ID
	return a.ID
}

// event waits for the next event of a type.
func (at *alarmTest) event(t *testing.T, typ string) events.Event {
	t.Helper()
	timeout := time.After(time.Second)
	for {
		select {
		case e := <-at.seen:
			if e.Type == typ {
				return e
			}
		case <-timeout:
			t.Fatalf("no %s event", typ)
		}
	}
}

func decodeAlarm(t *testing.T, body []byte) store.Alarm {
	t.Helper()
	var a store.Alarm
	if err := json.Unmarshal(body, &a); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return a
}

func TestAlarmSettingsAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts

	// Everyone can read the settings, with the built-in priorities.
	res, body := doAs(t, ts, at.guard, "GET", "/api/v1/alarm-settings", nil)
	var got alarmSettingsView
	json.Unmarshal(body, &got)
	if res.StatusCode != http.StatusOK || len(got.Dispositions) != 6 || got.Dispositions[1].Code != "false_environment" ||
		got.Escalation["4"] != 2 || got.DefaultPriorities["fire"] != 4 || got.DefaultPriorities["motion"] != 1 || got.FallbackPriority != 2 ||
		got.Priorities == nil || got.RequireDisposition {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}
	for _, tok := range []string{at.guard, at.op} {
		if res, _ := doAs(t, ts, tok, "PUT", "/api/v1/alarm-settings", map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin put: %d", res.StatusCode)
		}
	}
	for name, c := range map[string]struct {
		body any
		want string
	}{
		"priority 5":     {map[string]any{"priorities": map[string]int{"motion": 5}}, "1 (low) to 4"},
		"bad code":       {map[string]any{"dispositions": []map[string]string{{"code": "No way", "label": "x"}}}, "lower-case"},
		"no label":       {map[string]any{"dispositions": []map[string]string{{"code": "x", "label": ""}}}, "needs a label"},
		"escalation":     {map[string]any{"escalation": map[string]int{"4": 2000}}, "1440"},
		"required, none": {map[string]any{"dispositions": []any{}, "require_disposition": true}, "at least one"},
		"not JSON":       {"x", "invalid JSON"},
	} {
		res, body := doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", c.body)
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) || strings.Contains(string(body), "invalid alarm settings") {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}

	// Fields left out keep their defaults; the answer is what was saved.
	res, body = doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", map[string]any{
		"priorities": map[string]int{"Person": 3}, "require_disposition": true, "escalation": map[string]int{"3": 1},
		"default_priorities": map[string]int{"fire": 1}})
	json.Unmarshal(body, &got)
	if res.StatusCode != http.StatusOK || got.Priorities["person"] != 3 || len(got.Dispositions) != 6 || !got.RequireDisposition ||
		got.Escalation["3"] != 1 || got.Escalation["4"] != 2 || got.DefaultPriorities["fire"] != 4 {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	at.event(t, AlarmSettingsChanged)
	_, body = doAs(t, ts, at.op, "GET", "/api/v1/alarm-settings", nil)
	if !strings.Contains(string(body), `"person":3`) || !strings.Contains(string(body), `"require_disposition":true`) {
		t.Fatalf("read back: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), `"action":"settings.alarms"`) || !strings.Contains(string(body), "outcome required true") {
		t.Fatalf("audit: %s", body)
	}
	// New alarms take the new priority.
	id := at.start(t, "Gate", at.camA, "person")
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", id), nil)
	if a := decodeAlarm(t, body); a.Priority != 3 || a.State != store.AlarmWaiting || a.Escalations != 0 {
		t.Fatalf("new alarm: %s", body)
	}
	// A single alarm always has its lists, even empty.
	if !strings.Contains(string(body), `"notes":[]`) || !strings.Contains(string(body), `"history":[]`) || !strings.Contains(string(body), `"escalations":0`) {
		t.Fatalf("empty lists: %s", body)
	}
}

func TestResolveAlarmAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	id := at.start(t, "Fence", at.camA, "intruder")
	path := fmt.Sprintf("/api/v1/alarms/%d/resolve", id)

	if res, _ := doAs(t, ts, at.guard, "POST", path, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer resolve: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, at.op, "POST", "/api/v1/alarms/999/resolve", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("missing alarm: %d", res.StatusCode)
	}
	// An operator who can't see the camera gets the same as for none.
	if res, _ := doAs(t, ts, at.limited, "POST", path, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("hidden alarm: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, at.op, "POST", path, map[string]string{"disposition": "made_up"}); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "not in the list") {
		t.Fatalf("unknown outcome: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, at.op, "POST", path, map[string]string{"note": strings.Repeat("x", store.MaxAlarmNote+1)}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("long note: %d", res.StatusCode)
	}

	res, body := doAs(t, ts, at.op, "POST", path, map[string]string{"disposition": "false_environment", "note": "Fox on the fence"})
	a := decodeAlarm(t, body)
	if res.StatusCode != http.StatusOK || a.State != store.AlarmResolved || a.ResolvedBy != "sam" || a.AckedBy != "sam" ||
		a.Disposition != "false_environment" || a.Priority != store.PriorityHigh {
		t.Fatalf("resolve: %d %s", res.StatusCode, body)
	}
	// Resolving a waiting alarm acknowledges it too, and says so.
	if e := at.event(t, AlarmAcked); e.Data["alarm_id"] != id || e.Data["priority"] != store.PriorityHigh || e.Data["by"] != "sam" {
		t.Fatalf("ack event: %+v", e)
	}
	if e := at.event(t, AlarmResolved); e.Data["disposition"] != "false_environment" || e.Data["note"] != "Fox on the fence" ||
		e.Data["priority"] != store.PriorityHigh || e.Data["kind"] != "intruder" || e.CameraID != at.camA {
		t.Fatalf("resolve event: %+v", e)
	}
	if res, _ := doAs(t, ts, at.op2, "POST", path, nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("resolve twice: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", id), nil)
	a = decodeAlarm(t, body)
	if len(a.History) != 2 || a.History[0].Action != store.AlarmActionAcknowledged || a.History[1].Action != store.AlarmActionResolved ||
		a.History[1].Detail != "false_environment" || a.History[1].By != "sam" || len(a.Notes) != 1 || a.Notes[0].Text != "Fox on the fence" {
		t.Fatalf("history: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"action":"alarm.resolve","target":"%d: false_environment"`, id)) ||
		!strings.Contains(string(body), `"action":"alarm.acknowledge"`) {
		t.Fatalf("audit: %s", body)
	}

	// With an outcome required, resolving needs one; without, a bare
	// request resolves.
	other := at.start(t, "Yard", at.camB, "smoke")
	if res, body := doAs(t, ts, at.limited, "POST", fmt.Sprintf("/api/v1/alarms/%d/resolve", other), nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"state":"resolved"`) {
		t.Fatalf("bare resolve: %d %s", res.StatusCode, body)
	}
	set := store.DefaultAlarmSettings()
	set.RequireDisposition = true
	at.api.Store.SetAlarmSettings(context.Background(), set)
	third := at.start(t, "Hall", at.camB, "panic")
	if res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/resolve", third), map[string]string{"note": "x"}); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "choose an outcome") {
		t.Fatalf("outcome required: %d %s", res.StatusCode, body)
	}
}

func TestSnoozeAlarmAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	id := at.start(t, "Door", at.camA, "tamper")
	path := fmt.Sprintf("/api/v1/alarms/%d/snooze", id)
	for _, body := range []any{nil, map[string]any{}, map[string]int{"minutes": 481}, map[string]int{"minutes": -5}} {
		if res, b := doAs(t, ts, at.op, "POST", path, body); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "1 to 480 minutes") {
			t.Fatalf("snooze %v: %d %s", body, res.StatusCode, b)
		}
	}
	if res, _ := doAs(t, ts, at.guard, "POST", path, map[string]int{"minutes": 5}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer snooze: %d", res.StatusCode)
	}
	if res, b := doAs(t, ts, at.op, "POST", path, map[string]int{"minutes": 0}); res.StatusCode != http.StatusConflict || !strings.Contains(string(b), "not snoozed") {
		t.Fatalf("wake an awake alarm: %d %s", res.StatusCode, b)
	}

	res, body := doAs(t, ts, at.op, "POST", path, map[string]any{"minutes": 15, "note": "Engineer on site"})
	a := decodeAlarm(t, body)
	if res.StatusCode != http.StatusOK || a.State != store.AlarmSnoozed || a.SnoozedBy != "sam" || a.SnoozedUntil == nil ||
		time.Until(*a.SnoozedUntil) < 14*time.Minute {
		t.Fatalf("snooze: %d %s", res.StatusCode, body)
	}
	if e := at.event(t, AlarmSnoozed); e.Data["minutes"] != 15 || e.Data["until"] == nil || e.Data["priority"] != store.PriorityHigh || e.Data["by"] != "sam" {
		t.Fatalf("snooze event: %+v", e)
	}
	// It leaves the waiting queue for the snoozed list.
	_, body = doAs(t, ts, at.guard, "GET", "/api/v1/alarms?state=waiting", nil)
	if strings.Contains(string(body), `"source":"Door"`) {
		t.Fatalf("waiting: %s", body)
	}
	_, body = doAs(t, ts, at.guard, "GET", "/api/v1/alarms?state=snoozed", nil)
	if !strings.Contains(string(body), `"source":"Door"`) {
		t.Fatalf("snoozed: %s", body)
	}

	res, body = doAs(t, ts, at.op2, "POST", path, map[string]int{"minutes": 0})
	if a := decodeAlarm(t, body); res.StatusCode != http.StatusOK || a.State != store.AlarmWaiting || a.SnoozedUntil != nil {
		t.Fatalf("wake: %d %s", res.StatusCode, body)
	}
	if e := at.event(t, AlarmSnoozed); e.Data["minutes"] != 0 || e.Data["until"] != nil {
		t.Fatalf("wake event: %+v", e)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"action":"alarm.snooze","target":"%d: 15 min"`, id)) || !strings.Contains(string(body), `"action":"alarm.wake"`) {
		t.Fatalf("audit: %s", body)
	}
	doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", id), nil)
	if res, _ := doAs(t, ts, at.op, "POST", path, map[string]int{"minutes": 5}); res.StatusCode != http.StatusConflict {
		t.Fatalf("snooze acknowledged: %d", res.StatusCode)
	}
}

func TestForwardAlarmAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	id := at.start(t, "Gate", at.camA, "door_forced")
	path := fmt.Sprintf("/api/v1/alarms/%d/forward", id)
	for to, want := range map[string]string{
		"":       "choose who",
		"SAM":    "to yourself",
		"nobody": `no user called \"nobody\"`,
		"vic":    "vic is a viewer",
		"old":    "old's account is disabled",
		"kim":    "kim can't see this alarm's camera",
	} {
		if res, body := doAs(t, ts, at.op, "POST", path, map[string]string{"to": to}); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), want) {
			t.Errorf("to %q: %d %s", to, res.StatusCode, body)
		}
	}
	if res, _ := doAs(t, ts, at.guard, "POST", path, map[string]string{"to": "alex"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer forward: %d", res.StatusCode)
	}

	// The picker lists only who can take it: not yourself, viewers, the
	// disabled, or those who can't see the camera.
	targets := func(tok string, id int64) string {
		t.Helper()
		res, body := doAs(t, ts, tok, "GET", fmt.Sprintf("/api/v1/alarms/%d/forward", id), nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("targets: %d %s", res.StatusCode, body)
		}
		return string(body)
	}
	if got := targets(at.op, id); !strings.Contains(got, `{"users":[{"username":"alex","role":"operator"}]}`) {
		t.Fatalf("targets for camera A: %s", got)
	}
	if res, _ := doAs(t, ts, at.guard, "GET", path, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer targets: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, at.limited, "GET", path, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("targets of a hidden alarm: %d", res.StatusCode)
	}

	res, body := doAs(t, ts, at.op, "POST", path, map[string]string{"to": " Alex ", "note": "Please check the gate"})
	a := decodeAlarm(t, body)
	if res.StatusCode != http.StatusOK || a.ClaimedBy != "alex" || a.ForwardedTo != "alex" || a.State != store.AlarmInHand {
		t.Fatalf("forward: %d %s", res.StatusCode, body)
	}
	if e := at.event(t, AlarmClaimed); e.Data["by"] != "alex" || e.Data["priority"] != store.PriorityHigh {
		t.Fatalf("claim event: %+v", e)
	}
	if e := at.event(t, AlarmForwarded); e.Data["to"] != "alex" || e.Data["by"] != "sam" || e.Data["note"] != "Please check the gate" || e.Data["alarm_id"] != id {
		t.Fatalf("forward event: %+v", e)
	}
	_, body = doAs(t, ts, at.op2, "GET", fmt.Sprintf("/api/v1/alarms/%d", id), nil)
	if a := decodeAlarm(t, body); len(a.History) != 1 || a.History[0].Action != store.AlarmActionForwarded || a.History[0].Detail != "alex" {
		t.Fatalf("history: %s", body)
	}

	// Kim sees camera B, so an alarm there can go to her.
	b := at.start(t, "Yard", at.camB, "intruder")
	if got := targets(at.op, b); !strings.Contains(got, `[{"username":"alex","role":"operator"},{"username":"kim","role":"operator"}]`) {
		t.Fatalf("targets for camera B: %s", got)
	}
	if res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/forward", b), map[string]string{"to": "kim"}); res.StatusCode != http.StatusOK {
		t.Fatalf("forward to kim: %d %s", res.StatusCode, body)
	}
	// An alarm with no camera is in her queue, so it can go to her too,
	// and she can put it in an incident (review F6).
	z := at.start(t, "Panel", 0, "panic")
	if got := targets(at.op, z); !strings.Contains(got, `{"username":"kim","role":"operator"}`) {
		t.Fatalf("targets for an alarm with no camera: %s", got)
	}
	if res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/forward", z), map[string]string{"to": "kim"}); res.StatusCode != http.StatusOK {
		t.Fatalf("forward an alarm with no camera to kim: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, at.limited, "POST", "/api/v1/incidents", map[string]any{"title": "Panic at the panel", "alarm_ids": []int64{z}})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), fmt.Sprintf(`"ref_id":%d`, z)) {
		t.Fatalf("kim's incident: %d %s", res.StatusCode, body)
	}
	doAs(t, ts, at.op2, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", id), nil)
	if res, _ := doAs(t, ts, at.op, "POST", path, map[string]string{"to": "alex"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("forward acknowledged: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"action":"alarm.forward","target":"%d: to alex"`, id)) {
		t.Fatalf("audit: %s", body)
	}
}

func TestBulkAckAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	a1 := at.start(t, "B1", at.camB, "intruder")
	a2 := at.start(t, "B2", at.camB, "tamper")
	hidden := at.start(t, "A1", at.camA, "fire")
	done := at.start(t, "B3", at.camB, "smoke")
	at.api.Store.AckAlarm(context.Background(), done, "sam", time.Now())

	for name, body := range map[string]any{
		"no ids":   map[string]any{"ids": []int64{}},
		"too many": map[string]any{"ids": make([]int64, MaxBulkAck+1)},
		"bad id":   map[string]any{"ids": []int64{a1, 0}},
		"long":     map[string]any{"ids": []int64{a1}, "note": strings.Repeat("x", store.MaxAlarmNote+1)},
		"not JSON": "x",
	} {
		if res, b := doAs(t, ts, at.op, "POST", "/api/v1/alarms/ack", body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.StatusCode, b)
		}
	}
	if res, _ := doAs(t, ts, at.guard, "POST", "/api/v1/alarms/ack", map[string]any{"ids": []int64{a1}}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer: %d", res.StatusCode)
	}

	// Kim sees only camera B: the alarm on A, a missing one and one
	// already acknowledged are skipped; a repeated id counts once.
	res, body := doAs(t, ts, at.limited, "POST", "/api/v1/alarms/ack", map[string]any{"ids": []int64{a1, hidden, 999, done, a2, a1}, "note": "Patrol sent"})
	var got struct{ Acknowledged, Skipped []int64 }
	json.Unmarshal(body, &got)
	if res.StatusCode != http.StatusOK || !slices.Equal(got.Acknowledged, []int64{a1, a2}) || !slices.Equal(got.Skipped, []int64{hidden, 999, done}) {
		t.Fatalf("bulk: %d %s", res.StatusCode, body)
	}
	for _, id := range []int64{a1, a2} {
		e := at.event(t, AlarmAcked)
		if e.Data["alarm_id"] != id || e.Data["by"] != "kim" || e.Data["priority"] != store.PriorityHigh {
			t.Fatalf("event for %d: %+v", id, e)
		}
		_, body = doAs(t, ts, at.op, "GET", fmt.Sprintf("/api/v1/alarms/%d", id), nil)
		if a := decodeAlarm(t, body); a.AckedBy != "kim" || len(a.History) != 1 || a.History[0].Text != "Patrol sent" {
			t.Fatalf("alarm %d: %s", id, body)
		}
	}
	if a, _ := at.api.Store.Alarm(context.Background(), hidden); a.Acked != nil {
		t.Fatal("acknowledged an alarm the user can't see")
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if strings.Count(string(body), `"action":"alarm.acknowledge"`) != 2 {
		t.Fatalf("audit: %s", body)
	}
	// Someone who sees every camera can acknowledge the rest.
	res, body = doAs(t, ts, at.op, "POST", "/api/v1/alarms/ack", map[string]any{"ids": []int64{hidden}})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"acknowledged":[%d],"skipped":[]`, hidden)) {
		t.Fatalf("all cameras: %d %s", res.StatusCode, body)
	}
}

func TestAlarmQueueFilters(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	for _, c := range []struct {
		name string
		cam  int64
		kind string
	}{{"m", at.camA, "motion"}, {"f", at.camA, "fire"}, {"p", at.camB, "person"}, {"t", at.camB, "tamper"}, {"s", at.camA, "smoke"}} {
		at.start(t, c.name, c.cam, c.kind)
		time.Sleep(2 * time.Millisecond) // distinct start times
	}
	at.api.Store.ClaimAlarm(ctx, at.alarmIDs["p"], "sam", false, time.Now())
	at.api.Store.SnoozeAlarm(ctx, at.alarmIDs["t"], "sam", 30, "", time.Now())
	at.api.Store.ResolveAlarm(ctx, at.alarmIDs["s"], "sam", "test", "", time.Now())

	list := func(tok, query string) string {
		t.Helper()
		res, body := doAs(t, ts, tok, "GET", "/api/v1/alarms"+query, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", query, res.StatusCode, body)
		}
		var got struct{ Alarms []store.Alarm }
		json.Unmarshal(body, &got)
		var out []string
		for _, a := range got.Alarms {
			out = append(out, fmt.Sprintf("%s%d:%s", a.Source, a.Priority, a.State))
		}
		return strings.Join(out, " ")
	}
	for query, want := range map[string]string{
		"":                               "s4:resolved t3:snoozed p2:in_hand f4:waiting m1:waiting",
		"?sort=priority":                 "s4:resolved f4:waiting t3:snoozed p2:in_hand m1:waiting",
		"?sort=newest&priority_min=3":    "s4:resolved t3:snoozed f4:waiting",
		"?state=waiting&sort=priority":   "f4:waiting p2:in_hand m1:waiting",
		"?state=in_hand":                 "p2:in_hand",
		"?state=snoozed":                 "t3:snoozed",
		"?state=acknowledged":            "",
		"?state=resolved":                "s4:resolved",
		"?kind=fire,%20Motion,fire":      "f4:waiting m1:waiting",
		"?unacked=true&priority_min=2":   "t3:snoozed p2:in_hand f4:waiting",
		"?state=waiting&camera=1":        "f4:waiting m1:waiting",
		"?priority_min=4&state=resolved": "s4:resolved",
	} {
		if got := list(at.guard, query); got != want {
			t.Errorf("%q:\n got %s\nwant %s", query, got, want)
		}
	}
	// A user limited to some cameras sees only their alarms.
	if got := list(at.limited, "?state=waiting"); got != "p2:in_hand" {
		t.Errorf("limited: %s", got)
	}
	for _, bad := range []string{"?priority_min=0", "?priority_min=5", "?priority_min=high", "?state=lost", "?sort=oldest", "?kind=" + strings.Repeat("x", 65)} {
		if res, _ := doAs(t, ts, at.guard, "GET", "/api/v1/alarms"+bad, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}
}

// claimed=me, others or none lists alarms by who has them, each user's
// own way round, and a limited user still sees only their cameras.
func TestAlarmsClaimedFilter(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	for _, c := range []struct {
		name string
		cam  int64
		by   string
	}{{"b1", at.camB, "kim"}, {"b2", at.camB, "sam"}, {"b3", at.camB, ""}, {"a4", at.camA, "Kim"}, {"a5", at.camA, ""}} {
		id := at.start(t, c.name, c.cam, "tamper")
		if c.by != "" {
			at.api.Store.ClaimAlarm(ctx, id, c.by, false, time.Now())
		}
		time.Sleep(2 * time.Millisecond) // distinct start times
	}
	list := func(tok, query string) string {
		t.Helper()
		res, body := doAs(t, ts, tok, "GET", "/api/v1/alarms"+query, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", query, res.StatusCode, body)
		}
		var got struct{ Alarms []store.Alarm }
		json.Unmarshal(body, &got)
		var out []string
		for _, a := range got.Alarms {
			out = append(out, a.Source)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct{ tok, query, want string }{
		{at.limited, "?claimed=me", "b1"},
		{at.limited, "?claimed=others", "b2"},
		{at.limited, "?claimed=none", "b3"},
		{at.limited, "", "b3 b2 b1"},
		{at.op, "?claimed=me", "b2"},
		{at.op, "?claimed=others", "a4 b1"},
		{at.op, "?claimed=none&state=waiting", "a5 b3"},
		{at.guard, "?claimed=me", ""},
	} {
		if got := list(c.tok, c.query); got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.query, got, c.want)
		}
	}
	for _, bad := range []string{"?claimed=mine", "?claimed=ME", "?claimed=all"} {
		if res, _ := doAs(t, ts, at.op, "GET", "/api/v1/alarms"+bad, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}
}

// Every alarm event says the alarm's priority, and the new ones reach
// viewers' live events.
func TestAlarmEventsCarryPriority(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/cameras/%d/alarm", at.camA), map[string]string{"note": "Help"})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"priority":4`) {
		t.Fatalf("raise: %d %s", res.StatusCode, body)
	}
	id := decodeAlarm(t, body).ID
	for _, typ := range []string{"alarm.started", "alarm.ended"} {
		if e := at.event(t, typ); e.Data["priority"] != store.PriorityCritical || e.Data["alarm_id"] != id {
			t.Fatalf("%s: %+v", typ, e)
		}
	}
	doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/claim", id), nil)
	if e := at.event(t, AlarmClaimed); e.Data["priority"] != store.PriorityCritical {
		t.Fatalf("claim: %+v", e)
	}
	doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/notes", id), map[string]string{"text": "On my way"})
	if e := at.event(t, AlarmNoted); e.Data["priority"] != store.PriorityCritical {
		t.Fatalf("note: %+v", e)
	}
	doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", id), map[string]string{"note": "Done"})
	if e := at.event(t, AlarmNoted); e.Data["text"] != "Done" || e.Data["priority"] != store.PriorityCritical {
		t.Fatalf("ack note: %+v", e)
	}
	if e := at.event(t, AlarmAcked); e.Data["priority"] != store.PriorityCritical || e.Data["by"] != "sam" {
		t.Fatalf("ack: %+v", e)
	}
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", id), nil)
	a := decodeAlarm(t, body)
	var actions []string
	for _, h := range a.History {
		actions = append(actions, h.Action)
	}
	if strings.Join(actions, ",") != "claimed,note,acknowledged" || len(a.Notes) != 2 {
		t.Fatalf("history: %s", body)
	}
	for _, typ := range []string{AlarmResolved, AlarmSnoozed, AlarmForwarded, store.RuleAlarmEscalated, AlarmSettingsChanged, events.Resync} {
		if !forViewers(typ) {
			t.Errorf("%s is not sent to viewers", typ)
		}
	}
}
