package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A database from before cameras could be turned in the app opens, its
// cameras turned 0°; a turn is checked, saved, and kept in a backup.
func TestCameraTurn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	if err := s.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE cameras DROP COLUMN turn`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Camera(ctx, c.ID)
	if err != nil || got.Turn != 0 {
		t.Fatalf("old camera: turn %d, %v", got.Turn, err)
	}
	if b, _ := json.Marshal(got); !strings.Contains(string(b), `"turn":0`) {
		t.Errorf("JSON leaves turn out: %s", b)
	}
	for _, bad := range []int{45, 360, -90, 1, 540} {
		if _, err := s.SetCameraTurn(ctx, c.ID, bad); !errors.Is(err, ErrBadTurn) {
			t.Errorf("turn %d: %v", bad, err)
		}
	}
	if _, err := s.SetCameraTurn(ctx, c.ID+1, 90); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown camera: %v", err)
	}
	for _, turn := range []int{90, 180, 270, 0, 270} {
		got, err := s.SetCameraTurn(ctx, c.ID, turn)
		if err != nil || got.Turn != turn {
			t.Fatalf("turn %d: got %d, %v", turn, got.Turn, err)
		}
	}
	if cams, err := s.Cameras(ctx); err != nil || cams[0].Turn != 270 {
		t.Errorf("listed: %+v %v", cams, err)
	}

	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, nil, t.TempDir(), data)
	if got, err := r.Camera(ctx, c.ID); err != nil || got.Turn != 270 {
		t.Errorf("restored: turn %d, %v", got.Turn, err)
	}
}
