package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRecordingTemplates(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	res, body := do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": []map[string]any{
		{"name": " Office  hours ", "windows": []map[string]any{
			{"days": []int{1, 2, 3, 4, 5}, "from": "08:00", "to": "18:00"},
			{"days": []int{6}, "from": "09:00", "to": "12:00"},
		}},
		{"name": "Never", "windows": []map[string]any{}},
	}})
	if res.StatusCode != 200 {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})
	if res.StatusCode != 201 {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}
	var cam struct {
		ID             int64  `json:"id"`
		RecordTemplate string `json:"record_template"`
	}
	json.Unmarshal(body, &cam)
	res, body = do(t, ts, "PATCH", "/api/v1/cameras/"+itoa(cam.ID), map[string]any{"record_template": "office hours"})
	if res.StatusCode != 200 {
		t.Fatalf("patch: %d %s", res.StatusCode, body)
	}
	json.Unmarshal(body, &cam)
	if cam.RecordTemplate != "Office hours" {
		t.Fatalf("record_template = %q", cam.RecordTemplate)
	}
	c, err := s.Store.Camera(context.Background(), cam.ID)
	if err != nil {
		t.Fatal(err)
	}
	monday10 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	sunday10 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	saturday11 := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	if !c.RecordingAt(monday10) || !c.RecordingAt(saturday11) || c.RecordingAt(sunday10) {
		t.Fatal("template windows not followed")
	}
	if !c.AlwaysRecord().RecordingAt(sunday10) {
		t.Fatal("a rule could not make it record")
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/"+itoa(cam.ID), map[string]any{"record_template": "Weekends"}); res.StatusCode != 400 {
		t.Fatalf("unknown schedule: %d", res.StatusCode)
	}

	// Removing the schedule puts the camera back on its own (always).
	do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": []map[string]any{{"name": "Never", "windows": []map[string]any{}}}})
	c, _ = s.Store.Camera(context.Background(), cam.ID)
	if c.RecordTemplate != "" || !c.RecordingAt(sunday10) {
		t.Fatalf("camera still on a removed schedule: %q", c.RecordTemplate)
	}
	_, body = do(t, ts, "GET", "/api/v1/recording-templates", nil)
	if !strings.Contains(string(body), `"name":"Never"`) {
		t.Fatalf("list = %s", body)
	}
	for _, bad := range []any{
		[]map[string]any{{"name": "", "windows": []any{}}},
		[]map[string]any{{"name": "A", "windows": []map[string]any{{"from": "25:00", "to": "01:00"}}}},
		[]map[string]any{{"name": "A"}, {"name": "a"}},
	} {
		if res, _ := do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": bad}); res.StatusCode != 400 {
			t.Errorf("%v: status %d", bad, res.StatusCode)
		}
	}
}
