package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// First-run setup saves the folder it picks and makes it the first
// recording disk. If the disk can't be saved, the choice made before is
// put back, so the folder in use and the first disk stay the same.
func TestChooseFirstDisk(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	in := media.RecordingsInUse{DataDir: data, ServerID: "1111222233334444"}
	if id := startRecordingDisks(ctx, db, in, log); id != 1 {
		t.Fatalf("first start: disk %d", id)
	}
	chosen := filepath.Join(t.TempDir(), "video")
	if err := chooseFirstDisk(ctx, db, in, chosen, log); err != nil {
		t.Fatal(err)
	}
	if got := media.ChosenRecordingsDir(data); got != chosen {
		t.Errorf("saved %q", got)
	}
	if d, err := db.RecordingDisk(ctx, 1); err != nil || d.Path != chosen || d.Origin != store.DiskSetup {
		t.Errorf("disk %+v %v", d, err)
	}
	if m, err := media.ReadMarker(chosen); err != nil || m.Server != "1111222233334444" || m.Disk == "" {
		t.Errorf("marker %+v %v", m, err)
	}

	// Once an account exists, setup can't change the first disk: the
	// folder chosen before stays.
	if _, err := db.AddUser(ctx, "amy", "correct horse battery", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := chooseFirstDisk(ctx, db, in, filepath.Join(t.TempDir(), "other"), log); err == nil {
		t.Fatal("a folder was chosen after setup")
	}
	if got := media.ChosenRecordingsDir(data); got != chosen {
		t.Errorf("the choice before was not put back: %q", got)
	}
	if d, _ := db.RecordingDisk(ctx, 1); d.Path != chosen {
		t.Errorf("disk %+v", d)
	}
}
