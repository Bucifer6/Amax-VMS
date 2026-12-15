package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A camera that records on motion keeps only the video around its
// events. A settings restore took the alarms raised since the backup
// away, so the next sweep deleted their video (REST-1). Now they stay,
// and so does the video.
func TestRestoreKeepsEventVideo(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := store.Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	if err := db.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	mode := store.RecordMotion
	if _, err := db.UpdateCamera(ctx, c.ID, store.CameraUpdate{RecordMode: &mode}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(time.Second).Truncate(time.Second)
	alarm := func(at time.Time) {
		if _, _, err := db.StartAlarm(ctx, c.ID, "motion", "", at); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.EndAlarm(ctx, c.ID, "motion", "", at.Add(10*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	alarm(t0.Add(60 * time.Second))
	data, _, err := db.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	alarm(t0.Add(300 * time.Second))
	segs := map[string][2]time.Time{
		"before the backup": {t0.Add(50 * time.Second), t0.Add(110 * time.Second)},
		"since the backup":  {t0.Add(290 * time.Second), t0.Add(350 * time.Second)},
		"no event":          {t0.Add(500 * time.Second), t0.Add(560 * time.Second)},
	}
	now := t0.Add(15 * time.Minute)
	sweep := func(db *store.Store) []string {
		t.Helper()
		rec := t.TempDir()
		camDir := filepath.Join(rec, "cam1_hi")
		if err := os.MkdirAll(camDir, 0o755); err != nil {
			t.Fatal(err)
		}
		names := map[string]string{}
		for k, s := range segs {
			n := s[0].UTC().Format("2006-01-02_15-04-05-000000") + "Z.mp4"
			names[n] = k
			p := filepath.Join(camDir, n)
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, s[1], s[1]); err != nil {
				t.Fatal(err)
			}
		}
		r, err := retentionPolicy(db, 0)(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := media.ApplyRetention(rec, r, now); err != nil {
			t.Fatal(err)
		}
		left, _ := os.ReadDir(camDir)
		var kept []string
		for _, f := range left {
			kept = append(kept, names[f.Name()])
		}
		slices.Sort(kept)
		return kept
	}
	want := []string{"before the backup", "since the backup"}
	if kept := sweep(db); !slices.Equal(kept, want) {
		t.Fatalf("without a restore, kept %v, want %v", kept, want)
	}
	if _, err := store.StageRestore(ctx, dir, data, "correct horse", store.RestoredBy{Actor: "admin", IP: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if ok, err := store.ApplyRestore(dir); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if kept := sweep(db); !slices.Equal(kept, want) {
		t.Errorf("after a restore, kept %v, want %v", kept, want)
	}
}
