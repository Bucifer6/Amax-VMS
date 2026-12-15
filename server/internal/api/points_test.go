package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/integrations"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestHTTPIntegrationPoints(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()
	cam := store.Camera{Name: "Kitchen", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}

	res, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "http", "name": "BMS", "enabled": true, "config": map[string]any{"kind": "smoke", "silent_minutes": 60}})
	var in store.Integration
	json.Unmarshal(body, &in)
	if res.StatusCode != http.StatusCreated || !strings.HasPrefix(in.Token, "int_") || in.Config.SilentMinutes != 60 || in.LastMessage != nil {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "http", "name": "Bad", "config": map[string]any{"silent_minutes": -5}}); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "expect a message every 1 to 10080 minutes") {
		t.Errorf("bad silent_minutes: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "serial", "name": "Panel", "config": map[string]any{"address": "10.0.0.5:4001", "patterns": []map[string]string{{"match": "(", "action": "active"}}}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad pattern: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, token, "POST", "/api/v1/integrations/test-line", map[string]any{"patterns": []map[string]string{{"match": `(?i)fire.*?zone (?P<zone>\d+)`, "action": "active"}}, "kind": "heat", "line": "\x1b@FIRE Zone 07"})
	if string(body) != `{"kind":"heat","matched":true,"point":"Z7","state":"active"}`+"\n" {
		t.Errorf("test line: %s", body)
	}
	if _, body := doAs(t, ts, token, "GET", "/api/v1/integrations", nil); strings.Contains(string(body), "int_") {
		t.Errorf("list shows the token: %s", body)
	}

	send := func(tok string, b map[string]any) int {
		res, _ := doAs(t, ts, tok, "POST", "/api/v1/points/events", b)
		return res.StatusCode
	}
	if c := send("int_nope", map[string]any{"point": "s1", "state": "on"}); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", c)
	}
	if got, _ := s.Store.Integration(ctx, in.ID, false); got.LastMessage != nil {
		t.Errorf("a wrong token counted as a message: %v", got.LastMessage)
	}
	if c := send(in.Token, map[string]any{"point": "s1", "state": "on", "text": "Smoke in kitchen"}); c != http.StatusNoContent {
		t.Fatalf("event: %d", c)
	}
	// The call is the other system's sign of life.
	if _, body := doAs(t, ts, token, "GET", "/api/v1/integrations", nil); !strings.Contains(string(body), `"last_message_at"`) {
		t.Errorf("no last message after a call: %s", body)
	}
	// Unlinked, the alarm has no camera.
	e := pointEvent(t, sub, PointChanged)
	if e.Data["state"] != store.PointActive || e.Data["kind"] != "smoke" {
		t.Errorf("event %+v", e)
	}
	if a := pointEvent(t, sub, alarmStarted); a.CameraID != 0 || a.Data["source"] != "s1" {
		t.Errorf("alarm %+v", a)
	}

	// Name it and link the camera; the next alarm is on the camera.
	_, body = doAs(t, ts, token, "GET", "/api/v1/points", nil)
	var pts []store.Point
	json.Unmarshal(body, &pts)
	if len(pts) != 1 {
		t.Fatalf("points %s", body)
	}
	res, body = doAs(t, ts, token, "PUT", "/api/v1/points/"+itoa(pts[0].ID), map[string]any{"name": "Kitchen smoke", "kind": "smoke", "cameras": []int64{cam.ID}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update point: %d %s", res.StatusCode, body)
	}
	send(in.Token, map[string]any{"reset": true})
	if e := pointEvent(t, sub, PointChanged); e.Data["state"] != store.PointNormal {
		t.Errorf("reset %+v", e)
	}
	send(in.Token, map[string]any{"point": "s1", "state": "fault"})
	if a := pointEvent(t, sub, alarmStarted); a.CameraID != cam.ID || a.Data["kind"] != "fault" || a.Data["source"] != "Kitchen smoke" {
		t.Errorf("fault alarm %+v", a)
	}
	// Disabled, its token stops working.
	in.Enabled = false
	if res, body := doAs(t, ts, token, "PUT", "/api/v1/integrations/"+itoa(in.ID), in); res.StatusCode != http.StatusOK {
		t.Fatalf("disable: %d %s", res.StatusCode, body)
	}
	if c := send(in.Token, map[string]any{"point": "s1", "state": "on"}); c != http.StatusUnauthorized {
		t.Errorf("disabled: %d", c)
	}
}

func pointEvent(t *testing.T, sub <-chan events.Event, typ string) events.Event {
	t.Helper()
	for {
		select {
		case e := <-sub:
			if e.Type == typ {
				return e
			}
		default:
			t.Fatalf("no %s event", typ)
		}
	}
}

func TestPointsFollowCameraAccess(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	a := store.Camera{Name: "a", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A"}
	b := store.Camera{Name: "b", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site B"}
	s.Store.AddCamera(ctx, &a)
	s.Store.AddCamera(ctx, &b)
	_, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "http", "name": "BMS", "enabled": true, "config": map[string]any{"kind": "smoke"}})
	var in store.Integration
	json.Unmarshal(body, &in)
	for _, p := range []string{"pa", "pb", "none"} {
		doAs(t, ts, in.Token, "POST", "/api/v1/points/events", map[string]any{"point": p, "state": "on"})
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/points", nil)
	var pts []store.Point
	json.Unmarshal(body, &pts)
	for _, p := range pts {
		var cams []int64
		switch p.Key {
		case "pa":
			cams = []int64{a.ID}
		case "pb":
			cams = []int64{b.ID}
		}
		doAs(t, ts, token, "PUT", "/api/v1/points/"+itoa(p.ID), map[string]any{"name": p.Key, "kind": "smoke", "cameras": cams})
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}})
	_, body = doAs(t, ts, loginAs(t, ts, "guard", "viewer password 1"), "GET", "/api/v1/points", nil)
	pts = nil
	json.Unmarshal(body, &pts)
	if len(pts) != 1 || pts[0].Key != "pa" {
		t.Errorf("guard sees points %s, want only pa", body)
	}
}

// TestRulesSettingPointsCannotLoop runs the real rules engine on two rules
// that set a point back and forth, with no cooldown, and checks that they
// stop: the README says rules cannot loop.
func TestRulesSettingPointsCannotLoop(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "Flags", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "flag", Kind: "input", State: store.PointNormal, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	pts, _ := s.Store.Points(ctx, in.ID)
	if len(pts) != 1 {
		t.Fatalf("points %+v", pts)
	}
	p := pts[0]
	for _, r := range []store.Rule{
		{Name: "Active: set normal", Enabled: true, When: store.RuleTrigger{Event: store.RulePointActive, Points: []int64{p.ID}},
			Actions: []store.RuleAction{{Type: store.ActionSetPoint, PointID: p.ID, State: store.PointNormal}}},
		{Name: "Normal: set active", Enabled: true, When: store.RuleTrigger{Event: store.RulePointNormal, Points: []int64{p.ID}},
			Actions: []store.RuleAction{{Type: store.ActionSetPoint, PointID: p.ID, State: store.PointActive}}},
	} {
		if err := s.Store.SaveRule(ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	changes, unsub := s.Bus.SubscribeQueue("test", 1000)
	defer unsub()
	engine := &rules.Engine{Store: s.Store, Bus: s.Bus, SetPoint: s.SetVirtualPoint, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	go engine.Run(ctx)
	time.Sleep(50 * time.Millisecond) // let the engine subscribe
	if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "flag", Kind: "input", State: store.PointActive, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for quiet := false; !quiet; {
		select {
		case e := <-changes:
			if e.Type == PointChanged {
				n++
			}
		case <-time.After(500 * time.Millisecond):
			quiet = true
		}
	}
	engine.Wait()
	// The change by hand, then one by each rule in the chain.
	if n != 1+rules.MaxRuleHops {
		t.Errorf("%d point changes, want %d", n, 1+rules.MaxRuleHops)
	}
}

// TestChangedPointEndsItsAlarms checks that renaming, relinking or
// deleting an active point leaves no alarm open once the point is back to
// normal or gone.
func TestChangedPointEndsItsAlarms(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	cam := store.Camera{Name: "Kitchen", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "BMS", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	set := func(state string) {
		t.Helper()
		if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "z1", Kind: "smoke", State: state, At: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	open := func() []string {
		t.Helper()
		list, err := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range list {
			if a.Ended == nil {
				out = append(out, fmt.Sprintf("%d %s %s", a.CameraID, a.Kind, a.Source))
			}
		}
		slices.Sort(out)
		return out
	}
	set(store.PointActive)
	pts, _ := s.Store.Points(ctx, in.ID)
	p := pts[0]
	if got := open(); fmt.Sprint(got) != fmt.Sprintf("[0 smoke %s]", p.Name) {
		t.Fatalf("open %v", got)
	}
	// Renamed and linked to the camera while active: the alarm follows.
	res, body := doAs(t, ts, token, "PUT", "/api/v1/points/"+itoa(p.ID), map[string]any{"name": "Kitchen smoke", "kind": "smoke", "cameras": []int64{cam.ID}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update: %d %s", res.StatusCode, body)
	}
	if got := open(); fmt.Sprint(got) != fmt.Sprintf("[%d smoke Kitchen smoke]", cam.ID) {
		t.Fatalf("after the change, open %v", got)
	}
	// Changing nothing about its alarms keeps the same one.
	before, _ := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
	doAs(t, ts, token, "PUT", "/api/v1/points/"+itoa(p.ID), map[string]any{"name": "Kitchen smoke", "kind": "smoke", "cameras": []int64{cam.ID}})
	if after, _ := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)}); len(after) != len(before) {
		t.Errorf("%d alarms after saving the same, want %d", len(after), len(before))
	}
	set(store.PointNormal)
	if got := open(); len(got) != 0 {
		t.Errorf("open after normal: %v", got)
	}
	// A point deleted while active ends its alarm.
	set(store.PointActive)
	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/points/"+itoa(p.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if got := open(); len(got) != 0 {
		t.Errorf("open after delete: %v", got)
	}
}

// TestPointChangesAtOnceAgree checks that changes to one point arriving
// at once leave its alarms matching its final state.
func TestPointChangesAtOnceAgree(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "Panel", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for round := range 5 {
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				state := store.PointActive
				if i%2 == 1 {
					state = store.PointNormal
				}
				if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "z1", Kind: "intruder", State: state, At: time.Now().UTC()}); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		pts, _ := s.Store.Points(ctx, in.ID)
		list, _ := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
		open := 0
		for _, a := range list {
			if a.Ended == nil {
				open++
			}
		}
		if want := map[bool]int{true: 1, false: 0}[pts[0].State == store.PointActive]; open != want {
			t.Fatalf("round %d: point %s with %d open alarms", round, pts[0].State, open)
		}
	}
}

// TestPointSentAgainRaisesItsAlarm checks that an update sent again (an
// MQTT message the broker sends again, as the server didn't acknowledge
// it) raises the point's alarm if the state was saved last time but the
// alarm wasn't (finding QUAL-5). A device repeating its state, not sent
// again, still changes nothing.
func TestPointSentAgainRaisesItsAlarm(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "BMS", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	open := func() int {
		t.Helper()
		list, err := s.Store.Alarms(ctx, store.AlarmFilter{Before: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range list {
			if a.Ended == nil && a.Kind == "smoke" {
				n++
			}
		}
		return n
	}
	// Saved as active, but the server stopped before raising its alarm.
	if _, _, err := s.Store.SetPointState(ctx, in.ID, "z1", "smoke", store.PointActive, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	u := integrations.Update{Key: "z1", Kind: "smoke", State: store.PointActive, At: time.Now().UTC()}
	if err := s.applyPoint(ctx, in.ID, u); err != nil || open() != 0 {
		t.Fatalf("repeated: %v, %d open", err, open())
	}
	u.Again = true
	for range 2 {
		if err := s.applyPoint(ctx, in.ID, u); err != nil || open() != 1 {
			t.Fatalf("sent again: %v, %d open", err, open())
		}
	}
}
