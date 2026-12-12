package media

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeSegments(t *testing.T, dir, path string, starts ...string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, path), 0o700)
	for _, s := range starts {
		if err := os.WriteFile(filepath.Join(dir, path, s+"-000000.mp4"), make([]byte, 100), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUsage(t *testing.T) {
	dir := t.TempDir()
	writeSegments(t, dir, "cam1_hi", "2026-12-09_10-00-00", "2026-12-10_09-50-00")
	writeSegments(t, dir, "cam2_lo", "2026-12-10_08-00-00")
	os.WriteFile(filepath.Join(dir, "cam1_hi", "notes.txt"), []byte("x"), 0o600)
	os.MkdirAll(filepath.Join(dir, "other"), 0o700)
	u, err := Usage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(u) != 2 || u["cam1_hi"].Bytes != 200 || u["cam1_hi"].Files != 2 || u["cam2_lo"].Files != 1 {
		t.Fatalf("usage: %+v", u)
	}
	want := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	if !u["cam1_hi"].Oldest.Equal(want) || u["cam1_hi"].Newest.Day() != 10 {
		t.Errorf("times: %+v", u["cam1_hi"])
	}
	if u, err := Usage(filepath.Join(dir, "missing")); err != nil || len(u) != 0 {
		t.Errorf("missing dir: %v %v", u, err)
	}
}

func TestFreeUpDeletesOldestFirstAndKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	writeSegments(t, dir, "cam1_hi", "2026-12-01_00-00-00", "2026-12-03_00-00-00", "2026-12-05_00-00-00")
	writeSegments(t, dir, "cam2_hi", "2026-12-02_00-00-00")
	// Each deleted file frees 100 bytes; ask for 250 free starting at 0.
	space := func() (Disk, error) {
		u, _ := Usage(dir)
		var used uint64
		for _, p := range u {
			used += uint64(p.Bytes)
		}
		return Disk{Total: 400, Free: 400 - used}, nil
	}
	files, bytes, err := FreeUp(dir, 250, space, Retention{})
	if err != nil {
		t.Fatal(err)
	}
	// Oldest first: cam1 12-01, then cam1 12-03 (cam2's only segment is its
	// newest, so it stays). That leaves 200 free, short of 250, but nothing
	// else may go.
	if files != 2 || bytes != 200 {
		t.Errorf("deleted %d files, %d bytes", files, bytes)
	}
	left, _ := Usage(dir)
	if left["cam1_hi"].Files != 1 || left["cam2_hi"].Files != 1 {
		t.Errorf("left: %+v", left)
	}

	// Enough space already: nothing is touched.
	if files, _, _ := FreeUp(dir, 100, space, Retention{}); files != 0 {
		t.Errorf("deleted %d with space to spare", files)
	}
}

func TestMinFree(t *testing.T) {
	for _, c := range []struct{ total, want uint64 }{
		{10 << 30, 1 << 30},    // 5% would be 0.5 GiB
		{1000 << 30, 50 << 30}, // 5% = 50 GiB
		{4000 << 30, 50 << 30}, // capped
		{100 << 30, 5 << 30},   // 5%
	} {
		if got := MinFree(Disk{Total: c.total}); got != c.want {
			t.Errorf("MinFree(%d) = %d, want %d", c.total, got, c.want)
		}
	}
}

func TestDiskSpace(t *testing.T) {
	d, err := DiskSpace(t.TempDir())
	if err != nil || d.Total == 0 || d.Free > d.Total {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestFreeUpKeepsBookmarkedRecordings(t *testing.T) {
	dir := t.TempDir()
	names := []string{"2026-12-01_00-00-00", "2026-12-03_00-00-00", "2026-12-05_00-00-00"}
	writeSegments(t, dir, "cam1_hi", names...)
	for _, n := range names {
		start, _ := time.ParseInLocation("2006-01-02_15-04-05", n, time.Local)
		end := start.Add(10 * time.Minute)
		os.Chtimes(filepath.Join(dir, "cam1_hi", n+"-000000.mp4"), end, end)
	}
	space := func() (Disk, error) {
		u, _ := Usage(dir)
		return Disk{Total: 300, Free: 300 - uint64(u["cam1_hi"].Bytes)}, nil
	}
	at := time.Date(2026, 12, 1, 0, 5, 0, 0, time.Local)
	keep := Retention{Protected: map[int64][][2]time.Time{1: {{at, at.Add(time.Minute)}}}}
	// Asking for all 300 bytes: only the unmarked middle segment can go.
	files, _, _ := FreeUp(dir, 300, space, keep)
	if files != 1 {
		t.Errorf("deleted %d files, want 1", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "cam1_hi", names[0]+"-000000.mp4")); err != nil {
		t.Error("bookmarked segment was deleted")
	}
}

func TestSegmentStartReadsTimeZone(t *testing.T) {
	got, ok := segmentStart("2026-03-29_01-30-00-000123+0100.mp4")
	if !ok || !got.Equal(time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("with zone: %v %v", got, ok)
	}
	got, ok = segmentStart("2026-03-29_01-30-00-000123.mp4")
	if !ok || !got.Equal(time.Date(2026, 3, 29, 1, 30, 0, 0, time.Local)) {
		t.Fatalf("old name: %v %v", got, ok)
	}
	if _, ok := segmentStart("2026-03-29_01-30-00.mp4"); ok {
		t.Fatal("name without micros accepted")
	}
}
