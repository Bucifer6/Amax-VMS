package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Every camera that keeps all its video only some days has its events'
// video kept, even when another such camera keeps video until the disk
// is full (review R1).
func TestRetentionPolicyKeepsEveryCamerasEvents(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := time.Now().AddDate(0, 0, -20)
	var ids []int64
	for i, days := range []int{0, 90, 60, 45} {
		c := store.Camera{Name: fmt.Sprintf("Camera %d", i+1), DeviceURL: fmt.Sprintf("http://192.0.2.%d/onvif/device_service", i+1)}
		if err := db.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		keep := 7
		if _, err := db.UpdateCamera(ctx, c.ID, store.CameraUpdate{RetentionDays: &days, KeepAllDays: &keep}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.StartAlarm(ctx, c.ID, "intruder", "", old); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.EndAlarm(ctx, c.ID, "intruder", "", old.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	policy := retentionPolicy(db, 0) // the server keeps video until the disk is full
	// Cameras come in any order; try enough times to meet them all.
	for range 50 {
		r, err := policy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if len(r.Events[id]) != 1 {
				t.Fatalf("camera %d: events %v", id, r.Events[id])
			}
		}
	}
	// With a set retention, only events that recent count.
	cams, days := eventCameras(mustPolicy(t, retentionPolicy(db, 30)), 30)
	if len(cams) != 4 || days != 90 {
		t.Fatalf("cameras %v, %d days", cams, days)
	}
}

func mustPolicy(t *testing.T, policy func(context.Context) (media.Retention, error)) media.Retention {
	t.Helper()
	r, err := policy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}
