package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// The devices table reads every camera with what its checks read, in one
// query: cameras never checked are listed with nothing read; a failed
// check keeps what the last good one read; Replace forgets it.
func TestDeviceFacts(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	front := &Camera{Name: "Front door", Group: "Outside", DeviceURL: "https://10.0.0.5/onvif/device_service", Manufacturer: "Avigilon", Model: "H5A", Firmware: "4.12"}
	yard := &Camera{Name: "Yard", DeviceURL: "http://10.0.0.6:8080/onvif/device_service"}
	for _, c := range []*Camera{front, yard} {
		if err := s.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	devs, err := s.Devices(ctx)
	if err != nil || len(devs) != 2 {
		t.Fatalf("devices %+v %v", devs, err)
	}
	if d := devs[0]; d.CameraID != front.ID || d.Name != "Front door" || d.Group != "Outside" || d.Model != "H5A" || d.Firmware != "4.12" ||
		!d.Secure() || d.MAC != "" || !d.CheckedAt.IsZero() || !d.ReplacedAt.IsZero() {
		t.Fatalf("never checked: %+v", d)
	}
	if devs[1].Secure() {
		t.Fatal("an http camera counts as secure")
	}
	ids, _ := s.DevicesCheckedBefore(ctx, time.Now())
	if !slices.Equal(ids, []int64{front.ID, yard.ID}) {
		t.Fatalf("to check: %v", ids)
	}

	at := time.Now().Add(-time.Minute).Truncate(time.Second).UTC()
	if err := s.SaveDeviceCheck(ctx, front.ID, at, DeviceFacts{MAC: "00:18:85:00:00:01", HTTPPort: 80, HTTPSPort: 443, RTSPPort: 554}, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	later := at.Add(30 * time.Second)
	if err := s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{}, "the camera did not answer", time.Time{}); err != nil {
		t.Fatal(err)
	}
	devs, _ = s.Devices(ctx)
	if d := devs[0]; d.MAC != "00:18:85:00:00:01" || d.HTTPSPort != 443 || d.RTSPPort != 554 || !d.ReadAt.Equal(at) || !d.CheckedAt.Equal(later) ||
		d.Error != "the camera did not answer" {
		t.Fatalf("after a failed check: %+v", d)
	}
	ids, _ = s.DevicesCheckedBefore(ctx, at)
	if !slices.Equal(ids, []int64{yard.ID}) {
		t.Fatalf("to check after one was: %v", ids)
	}

	// A good check clears the error.
	s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{MAC: "00:18:85:00:00:01", HTTPPort: 80}, "", time.Time{})
	devs, _ = s.Devices(ctx)
	if d := devs[0]; d.Error != "" || d.HTTPSPort != 0 || !d.ReadAt.Equal(later) {
		t.Fatalf("after a good check: %+v", d)
	}

	// Replace forgets what was read from the old device.
	if err := s.NoteDeviceReplaced(ctx, front.ID, later); err != nil {
		t.Fatal(err)
	}
	devs, _ = s.Devices(ctx)
	if d := devs[0]; d.MAC != "" || !d.CheckedAt.IsZero() || !d.ReplacedAt.Equal(later) {
		t.Fatalf("after replace: %+v", d)
	}
	// A check that began before the replace read the old device: it is
	// not saved, whether it worked or not.
	if was, err := s.DeviceReplacedAt(ctx, yard.ID); err != nil || !was.IsZero() {
		t.Fatalf("never replaced: %v %v", was, err)
	}
	s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{MAC: "00:18:85:00:00:01"}, "", time.Time{})
	s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{}, "the camera did not answer", time.Time{})
	devs, _ = s.Devices(ctx)
	if d := devs[0]; d.MAC != "" || !d.CheckedAt.IsZero() || d.Error != "" {
		t.Fatalf("a check of the old device was saved: %+v", d)
	}
	// One begun after it is, and keeps the replaced date.
	was, err := s.DeviceReplacedAt(ctx, front.ID)
	if err != nil || !was.Equal(later) {
		t.Fatalf("replaced at %v %v", was, err)
	}
	s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{MAC: "00:18:85:00:00:02"}, "", was)
	devs, _ = s.Devices(ctx)
	if d := devs[0]; d.MAC != "00:18:85:00:00:02" || !d.ReplacedAt.Equal(later) {
		t.Fatalf("checked after replace: %+v", d)
	}

	hosts, err := s.CameraHosts(ctx)
	if err != nil || hosts["10.0.0.5"] != front.ID || hosts["10.0.0.6"] != yard.ID || len(hosts) != 2 {
		t.Fatalf("hosts %v %v", hosts, err)
	}

	// Removing a camera removes what was read; a check that ends after
	// is not saved.
	if err := s.DeleteCamera(ctx, front.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDeviceCheck(ctx, front.ID, later, DeviceFacts{MAC: "x"}, "", was); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteDeviceReplaced(ctx, front.ID, later); !errors.Is(err, ErrNotFound) {
		t.Fatalf("replace a removed camera: %v", err)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM camera_devices`).Scan(&n)
	if devs, _ = s.Devices(ctx); len(devs) != 1 || n != 0 {
		t.Fatalf("after remove: %+v, %d rows", devs, n)
	}
}
