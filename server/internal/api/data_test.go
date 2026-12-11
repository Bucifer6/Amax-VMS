package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestExternalDataAndButtons(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()
	a := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A"}
	b := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site B"}
	s.Store.AddCamera(ctx, &a)
	s.Store.AddCamera(ctx, &b)
	_, body := doAs(t, ts, token, "POST", "/api/v1/integrations", map[string]any{"type": "http", "name": "LPR", "enabled": true})
	var in store.Integration
	json.Unmarshal(body, &in)

	send := func(tok string, b map[string]any) (int, string) {
		res, body := doAs(t, ts, tok, "POST", "/api/v1/data", b)
		return res.StatusCode, string(body)
	}
	if c, _ := send("int_nope", map[string]any{"text": "x"}); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", c)
	}
	if c, body := send(in.Token, map[string]any{"text": "AB12 CDE in", "camera": "gate", "fields": map[string]any{"plate": "AB12CDE", "lane": 2}}); c != http.StatusCreated {
		t.Fatalf("send: %d %s", c, body)
	}
	if c, _ := send(in.Token, map[string]any{"fields": map[string]any{"plate": "XY99ZZZ"}, "cameras": []int64{b.ID}}); c != http.StatusCreated {
		t.Fatalf("send 2: %d", c)
	}
	if c, _ := send(in.Token, map[string]any{"text": "x", "camera": "nowhere"}); c != http.StatusBadRequest {
		t.Errorf("unknown camera: %d", c)
	}
	if c, _ := send(in.Token, map[string]any{}); c != http.StatusBadRequest {
		t.Errorf("empty record: %d", c)
	}
	e := pointEvent(t, sub, DataReceived)
	if e.Data["text"] != "AB12 CDE in" || e.Data["source"] != "LPR" {
		t.Errorf("event %+v", e.Data)
	}

	list := func(tok, query string) []store.DataRecord {
		_, body := doAs(t, ts, tok, "GET", "/api/v1/data"+query, nil)
		var out struct{ Records []store.DataRecord }
		json.Unmarshal(body, &out)
		return out.Records
	}
	if r := list(token, ""); len(r) != 2 || r[0].Text != "plate: XY99ZZZ" || r[1].Fields["lane"] != "2" || r[1].Source != "LPR" {
		t.Errorf("all: %+v", r)
	}
	if r := list(token, "?q=ab12cde"); len(r) != 1 || r[0].Cameras[0] != a.ID {
		t.Errorf("search: %+v", r)
	}
	if r := list(token, "?camera="+itoa(b.ID)); len(r) != 1 {
		t.Errorf("by camera: %+v", r)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "operator password 1", "role": "operator",
		"camera_access": map[string]any{"groups": []string{"Site A"}}})
	guard := loginAs(t, ts, "guard", "operator password 1")
	if r := list(guard, ""); len(r) != 1 || r[0].Text != "AB12 CDE in" {
		t.Errorf("guard sees %+v", r)
	}

	// Buttons: a rule started by a button, shown on its cameras' tiles.
	for _, rule := range []map[string]any{
		{"name": "Open barrier", "enabled": true, "when": map[string]any{"event": "button.pressed", "cameras": []int64{a.ID}},
			"actions": []map[string]any{{"type": "http", "method": "PUT", "url": "https://barrier.example/open?c={camera_id}", "body": `{"x": "{camera}"}`}}},
		{"name": "Yard lights", "enabled": true, "when": map[string]any{"event": "button.pressed", "cameras": []int64{b.ID}},
			"actions": []map[string]any{{"type": "record", "seconds": 60}}},
		{"name": "Lockdown", "enabled": true, "when": map[string]any{"event": "button.pressed"},
			"actions": []map[string]any{{"type": "alarm"}}},
	} {
		if res, body := doAs(t, ts, token, "POST", "/api/v1/rules", rule); res.StatusCode != http.StatusCreated {
			t.Fatalf("rule: %d %s", res.StatusCode, body)
		}
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/rules", map[string]any{"name": "Bad", "enabled": true, "when": map[string]any{"event": "button.pressed"},
		"actions": []map[string]any{{"type": "mqtt", "integration_id": in.ID, "topic": "x"}}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("mqtt to an HTTP integration: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, guard, "GET", "/api/v1/buttons", nil)
	var bl struct{ Buttons []Button }
	json.Unmarshal(body, &bl)
	if len(bl.Buttons) != 2 || bl.Buttons[0].Name != "Lockdown" || bl.Buttons[1].Name != "Open barrier" || bl.Buttons[1].Cameras[0] != a.ID {
		t.Fatalf("guard buttons %s", body)
	}
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/buttons/"+itoa(bl.Buttons[1].ID)+"/press", map[string]any{"camera_id": b.ID}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("pressed on another camera: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, guard, "POST", "/api/v1/buttons/"+itoa(bl.Buttons[1].ID)+"/press", nil); res.StatusCode != http.StatusAccepted {
		t.Fatalf("press: %d %s", res.StatusCode, body)
	}
	p := pointEvent(t, sub, ButtonPressed)
	if p.CameraID != a.ID || p.Data[rules.OnlyRule] != bl.Buttons[1].ID || p.Data["user"] != "guard" {
		t.Errorf("press event %+v", p)
	}
}
