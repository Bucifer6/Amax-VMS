package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCameraRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cam := &Camera{
		Name: "Front door", DeviceURL: "http://10.0.0.5/onvif/device_service",
		Username: "admin", Password: "s3cret!", Manufacturer: "Avigilon", Model: "3.0C-H3A-BO1-IR",
		Streams: []Stream{
			{ProfileToken: "p1", Name: "High", Encoding: "H264", Width: 2048, Height: 1536, FrameRate: 20, RTSPURL: "rtsp://10.0.0.5/defaultPrimary"},
			{ProfileToken: "p2", Name: "Low", Encoding: "H264", Width: 640, Height: 480, FrameRate: 10, RTSPURL: "rtsp://10.0.0.5/defaultSecondary"},
		},
	}
	if err := s.AddCamera(ctx, cam); err != nil {
		t.Fatal(err)
	}
	if cam.ID == 0 {
		t.Fatal("ID not set")
	}
	if err := s.AddCamera(ctx, &Camera{Name: "dup", DeviceURL: cam.DeviceURL}); err == nil {
		t.Error("expected duplicate device URL to fail")
	}
	s.Close()

	// The password must not be stored in clear text.
	db, _ := os.ReadFile(filepath.Join(dir, "amaxvms.db"))
	wal, _ := os.ReadFile(filepath.Join(dir, "amaxvms.db-wal"))
	if strings.Contains(string(db)+string(wal), "s3cret!") {
		t.Error("password found in clear text in the database")
	}

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Camera(ctx, cam.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Password != "s3cret!" || got.Model != "3.0C-H3A-BO1-IR" || len(got.Streams) != 2 || got.Streams[1].Name != "Low" {
		t.Errorf("got %+v", got)
	}
	all, err := s.Cameras(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("Cameras = %v, %v", all, err)
	}
	if err := s.DeleteCamera(ctx, cam.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Camera(ctx, cam.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
	if err := s.DeleteCamera(ctx, cam.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}
