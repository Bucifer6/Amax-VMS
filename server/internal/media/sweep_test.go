package media

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepOrphans(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	recent := now.Add(-2 * 24 * time.Hour)
	write := func(rel string, mod time.Time) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const seg = "2026-10-01_09-00-00-000000.mp4"
	activeOld := write("cam1_hi/"+seg, old)      // camera still configured: MediaMTX's job
	goneOld := write("cam2_hi/"+seg, old)        // removed camera, past retention
	goneRecent := write("cam3_hi/"+seg, recent)  // removed camera, still within retention
	otherFile := write("cam2_hi/notes.txt", old) // not a segment: never touched
	otherDir := write("backup/"+seg, old)        // not a camera folder: never touched
	allGoneOld := write("cam4_lo/"+seg, old)     // whole folder can go

	n, err := SweepOrphans(dir, map[string]bool{"cam1_hi": true}, 30*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("deleted %d files, want 2", n)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	for p, want := range map[string]bool{
		activeOld: true, goneOld: false, goneRecent: true, otherFile: true, otherDir: true, allGoneOld: false,
	} {
		if exists(p) != want {
			t.Errorf("%s exists = %v, want %v", p, !want, want)
		}
	}
	if exists(filepath.Join(dir, "cam4_lo")) {
		t.Error("empty folder of a removed camera was kept")
	}
	if !exists(filepath.Join(dir, "cam2_hi")) {
		t.Error("folder with a non-segment file was removed")
	}

	// A missing recordings folder is not an error.
	if n, err := SweepOrphans(filepath.Join(dir, "none"), nil, time.Hour, now); n != 0 || err != nil {
		t.Fatalf("missing dir: %d, %v", n, err)
	}
}
