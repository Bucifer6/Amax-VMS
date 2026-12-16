package media

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestRecordingsDir(t *testing.T) {
	base := t.TempDir()

	// A folder that does not exist yet is made and marked.
	fresh := filepath.Join(base, "video")
	if err := PrepareRecordingsDir(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fresh, RecordingsMarker)); err != nil {
		t.Fatal("not marked:", err)
	}
	if err := PrepareRecordingsDir(fresh); err != nil {
		t.Fatal("marked folder refused:", err)
	}

	// An existing folder without the marker, like an empty mount point
	// whose disk is not connected, is refused.
	mount := filepath.Join(base, "mnt")
	os.Mkdir(mount, 0o700)
	if err := PrepareRecordingsDir(mount); err == nil || !strings.Contains(err.Error(), RecordingsMarker) {
		t.Fatalf("unmarked folder: %v", err)
	}
	// The installer marks an empty one.
	os.Mkdir(filepath.Join(mount, "lost+found"), 0o700)
	if err := MarkRecordingsDir(mount); err != nil {
		t.Fatal(err)
	}
	// but not one holding other files.
	busy := filepath.Join(base, "busy")
	os.Mkdir(busy, 0o700)
	os.WriteFile(filepath.Join(busy, "holiday.jpg"), []byte("x"), 0o600)
	if err := MarkRecordingsDir(busy); err == nil {
		t.Fatal("folder with other files marked")
	}

	// MediaMTX records into it and the server reads it from there.
	data := filepath.Join(base, "data")
	m, err := NewManager(Settings{DataDir: data, RecordingsDir: fresh}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if m.RecordingsDir() != fresh {
		t.Fatalf("RecordingsDir = %s", m.RecordingsDir())
	}
	if _, err := os.Stat(filepath.Join(data, "recordings")); err == nil {
		t.Fatal("made a recordings folder in the data directory too")
	}
	b, skipped := RenderConfig(Settings{DataDir: data, RecordingsDir: fresh}, []store.Camera{{ID: 1, Streams: []store.Stream{{Name: "Main", RTSPURL: "rtsp://10.0.0.1/a"}}}}, nil)
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	if !strings.Contains(string(b), filepath.ToSlash(fresh)+"/%path") {
		t.Fatal("recordPath does not use the recordings folder")
	}
	// The manager no longer fails, nor makes the folder, when the folder
	// is missing or unmarked (build step 4): it does not record there.
	missing := mount + "x"
	gone, err := NewManager(Settings{DataDir: data, RecordingsDir: missing}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); err == nil || gone.CheckRecordingsDisk() {
		t.Fatalf("a missing recordings folder was made, or recorded into: %v", err)
	}
	unmarked, err := NewManager(Settings{DataDir: data, RecordingsDir: busy}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if unmarked.CheckRecordingsDisk() {
		t.Fatal("server recorded into an unmarked folder")
	}
}
