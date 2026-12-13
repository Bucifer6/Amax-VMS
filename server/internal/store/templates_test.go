package store

import (
	"context"
	"testing"
)

// Templates saved before they had ids get one that holds until saved, so
// an app can rename them by it.
func TestRecordingTemplatesWithoutIDs(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, templatesKey, `[{"name":"Office hours","windows":[]}]`); err != nil {
		t.Fatal(err)
	}
	cam := Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service"}
	if err := s.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	name := "Office hours"
	if _, err := s.UpdateCamera(ctx, cam.ID, CameraUpdate{RecordTemplate: &name}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.RecordingTemplates(ctx)
	b, _ := s.RecordingTemplates(ctx)
	if len(a) != 1 || a[0].ID == "" || a[0].ID != b[0].ID {
		t.Fatalf("ids %v %v", a, b)
	}
	ts, moved, err := s.SetRecordingTemplates(ctx, []RecordingTemplate{{ID: a[0].ID, Name: "Office"}}, nil)
	if err != nil || ts[0].ID != a[0].ID || len(moved) != 1 || moved[0].To != "Office" {
		t.Fatalf("rename: %v %v %v", ts, moved, err)
	}
	if c, _ := s.Camera(ctx, cam.ID); c.RecordTemplate != "Office" {
		t.Fatalf("camera on %q", c.RecordTemplate)
	}
	if c, _ := s.RecordingTemplates(ctx); c[0].ID != a[0].ID {
		t.Fatalf("id not kept: %v", c)
	}
}
