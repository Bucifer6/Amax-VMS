package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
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

	// Removing a schedule in use needs to say where its cameras go.
	never := []map[string]any{{"name": "Never", "windows": []map[string]any{}}}
	res, body = do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": never})
	if res.StatusCode != 409 || !strings.Contains(string(body), `\"Office hours\" is used by Gate`) {
		t.Fatalf("removed in use: %d %s", res.StatusCode, body)
	}
	if c, _ = s.Store.Camera(context.Background(), cam.ID); c.RecordTemplate != "Office hours" {
		t.Fatalf("refused change moved the camera: %q", c.RecordTemplate)
	}
	// Told to, it puts the camera back on its own schedule (always).
	res, body = do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": never, "reassign": map[string]string{"office hours": ""}})
	if res.StatusCode != 200 || !strings.Contains(string(body), `"moved":[{"camera_id":`) {
		t.Fatalf("reassign: %d %s", res.StatusCode, body)
	}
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

// Renaming a schedule keeps its cameras on it, and moving cameras is
// announced and audited.
func TestRecordingTemplateRenameKeepsCameras(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	sub, unsub := s.Bus.Subscribe(64)
	defer unsub()
	put := func(body map[string]any) (int, []store.RecordingTemplate, []store.TemplateMove, string) {
		t.Helper()
		res, b := do(t, ts, "PUT", "/api/v1/recording-templates", body)
		var out struct {
			Templates []store.RecordingTemplate `json:"templates"`
			Moved     []store.TemplateMove      `json:"moved"`
		}
		json.Unmarshal(b, &out)
		return res.StatusCode, out.Templates, out.Moved, string(b)
	}
	week := []map[string]any{{"days": []int{1, 2, 3, 4, 5}, "from": "08:00", "to": "18:00"}}
	code, got, _, body := put(map[string]any{"templates": []map[string]any{{"name": "Office hours", "windows": week}, {"name": "Nights", "windows": week}}})
	if code != 200 || len(got) != 2 || got[0].ID == "" || got[0].ID == got[1].ID {
		t.Fatalf("put: %d %s", code, body)
	}
	nights, office := got[0], got[1]
	gate := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service"}
	yard := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.2/onvif/device_service"}
	for _, c := range []*store.Camera{&gate, &yard} {
		if err := s.Store.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateCamera(ctx, c.ID, store.CameraUpdate{RecordTemplate: &office.Name}); err != nil {
			t.Fatal(err)
		}
	}

	// The app renames by id; a name-only save of the same name keeps it.
	code, got, moved, body := put(map[string]any{"templates": []map[string]any{
		{"id": office.ID, "name": "Office", "windows": week}, {"name": "nights", "windows": week},
	}})
	if code != 200 || len(got) != 2 || got[0].ID != nights.ID || got[0].Name != "nights" || got[1].ID != office.ID || len(moved) != 2 {
		t.Fatalf("rename: %d %s", code, body)
	}
	for _, c := range []store.Camera{gate, yard} {
		if c, _ := s.Store.Camera(ctx, c.ID); c.RecordTemplate != "Office" {
			t.Fatalf("%s is on %q after the rename", c.Name, c.RecordTemplate)
		}
	}
	changed := map[int64]bool{}
	for len(changed) < 2 {
		select {
		case e := <-sub:
			if e.Type == events.CameraChanged && e.Data["record_template"] == "Office" {
				changed[e.CameraID] = true
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("camera.changed for %v only", changed)
		}
	}
	log, _ := s.Store.AuditLog(ctx, 1)
	if len(log) != 1 || !strings.Contains(log[0].Target, `camera 1 "Gate" moved from "Office hours" to "Office"`) {
		t.Fatalf("audit = %+v", log)
	}

	// Removing it can send its cameras to another schedule.
	code, _, moved, body = put(map[string]any{"templates": []map[string]any{{"id": nights.ID, "name": "Nights", "windows": week}}, "reassign": map[string]string{"Office": "NIGHTS"}})
	if code != 200 || len(moved) != 2 || moved[0].To != "Nights" {
		t.Fatalf("reassign: %d %s", code, body)
	}
	if c, _ := s.Store.Camera(ctx, yard.ID); c.RecordTemplate != "Nights" {
		t.Fatalf("yard is on %q", c.RecordTemplate)
	}
	if code, _, _, body := put(map[string]any{"templates": []map[string]any{}, "reassign": map[string]string{"Nights": "Weekends"}}); code != 400 || !strings.Contains(body, "no schedule called") {
		t.Fatalf("reassign to nothing: %d %s", code, body)
	}
}
