package media

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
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
	freed, err := FreeUp(oneFolder(dir), 250, space, Retention{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	files, bytes := freed.Files, freed.Bytes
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
	if freed, _ := FreeUp(oneFolder(dir), 100, space, Retention{}, time.Now()); freed.Files != 0 {
		t.Errorf("deleted %d with space to spare", freed.Files)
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
	freed, _ := FreeUp(oneFolder(dir), 300, space, keep, time.Now())
	if freed.Files != 1 {
		t.Errorf("deleted %d files, want 1", freed.Files)
	}
	if _, err := os.Stat(filepath.Join(dir, "cam1_hi", names[0]+"-000000.mp4")); err != nil {
		t.Error("bookmarked segment was deleted")
	}
}

// oneFolder is the roots of FreeUp for one folder every stream records
// into, as before recording disks.
func oneFolder(dir string) []FreeRoot { return []FreeRoot{{Dir: dir, Home: EveryStream}} }

// FreeUp over several folders deletes in one order across them, oldest
// first (section 3.7). The newest segment of a stream is kept only in
// the folder it records into, its home: elsewhere it may go, unless it
// changed in the last minutes, as one being moved there would.
func TestFreeUpOverTwoFolders(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	a5, a3, a1 := writeAged(t, home, "cam1_hi", now, 5), writeAged(t, home, "cam1_hi", now, 3), writeAged(t, home, "cam1_hi", now, 1)
	b4, b2 := writeAged(t, other, "cam1_hi", now, 4), writeAged(t, other, "cam1_hi", now, 2)
	b6 := writeAged(t, other, "cam2_hi", now, 6)
	fresh := writeAged(t, other, "cam3_hi", now, 0)
	os.Chtimes(fresh, now.Add(-time.Minute), now.Add(-time.Minute))
	space := func() (Disk, error) {
		var used uint64
		for _, dir := range []string{home, other} {
			u, _ := Usage(dir)
			for _, p := range u {
				used += uint64(p.Bytes)
			}
		}
		return Disk{Total: 1000, Free: 1000 - used}, nil
	}
	roots := []FreeRoot{{Dir: home, Home: EveryStream}, {Dir: other, Home: func(string) bool { return false }}}
	// 300 free of 1000; asking for 600 deletes three, the oldest of both.
	freed, err := FreeUp(roots, 600, space, Retention{}, now)
	if err != nil || freed.Files != 3 {
		t.Fatalf("freed %+v, %v", freed, err)
	}
	for p, kept := range map[string]bool{b6: false, a5: false, b4: false, a3: true, b2: true, a1: true, fresh: true} {
		if _, err := os.Stat(p); (err == nil) != kept {
			t.Errorf("%s kept %t, want %t", p, err == nil, kept)
		}
	}
	// Asking for all of it: cam1_hi's newest in the other folder goes,
	// its newest at home and the segment just changed are kept.
	freed, err = FreeUp(roots, 1000, space, Retention{}, now)
	if err != nil || freed.Files != 2 {
		t.Fatalf("freed %+v, %v", freed, err)
	}
	for p, kept := range map[string]bool{a3: false, b2: false, a1: true, fresh: true} {
		if _, err := os.Stat(p); (err == nil) != kept {
			t.Errorf("%s kept %t, want %t", p, err == nil, kept)
		}
	}
}

// The storage guard and retention read segment names as the recorded-video
// server does (recordings.SegmentStart), to the microsecond.
func TestSegmentStartReadsTimeZone(t *testing.T) {
	segmentStart := recordings.SegmentStart
	got, ok := segmentStart("2026-03-29_01-30-00-000123+0100.mp4")
	if !ok || !got.Equal(time.Date(2026, 3, 29, 0, 30, 0, 123000, time.UTC)) {
		t.Fatalf("with zone: %v %v", got, ok)
	}
	// MediaMTX writes Z, not +0000, when the server's time is UTC, as it
	// is in the UK in winter: those names were not read, so retention and
	// the storage guard left the recordings to fill the disk.
	got, ok = segmentStart("2026-12-15_07-20-56-410508Z.mp4")
	if !ok || !got.Equal(time.Date(2026, 12, 15, 7, 20, 56, 410508000, time.UTC)) {
		t.Fatalf("UTC: %v %v", got, ok)
	}
	got, ok = segmentStart("2026-03-29_01-30-00-000123.mp4")
	if !ok || !got.Equal(time.Date(2026, 3, 29, 1, 30, 0, 123000, time.Local)) {
		t.Fatalf("old name: %v %v", got, ok)
	}
	if _, ok := segmentStart("2026-03-29_01-30-00.mp4"); ok {
		t.Fatal("name without micros accepted")
	}
}

// writeAged writes a 100-byte segment that started days ago and ran ten
// minutes.
func writeAged(t *testing.T, dir, path string, now time.Time, days int) string {
	t.Helper()
	start := now.Add(-time.Duration(days) * 24 * time.Hour)
	p := filepath.Join(dir, path, start.Format("2006-01-02_15-04-05")+"-000000.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	end := start.Add(10 * time.Minute)
	os.Chtimes(p, end, end)
	return p
}

// With the disk full, the oldest recordings went first. Retention had
// already trimmed short-retention cameras, so that always took the
// longest-kept cameras' video: a 90-day camera fell to a fraction of
// its time while 14-day cameras kept everything. Now what goes first is
// what is furthest through its own retention, and the cameras that lost
// recording early are known.
func TestFreeUpSharesTheShortfallByRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	long30 := writeAged(t, dir, "cam1_hi", now, 30)
	long20 := writeAged(t, dir, "cam1_hi", now, 20)
	writeAged(t, dir, "cam1_hi", now, 1)
	short13 := writeAged(t, dir, "cam2_hi", now, 13)
	short10 := writeAged(t, dir, "cam2_hi", now, 10)
	writeAged(t, dir, "cam2_hi", now, 1)
	space := func() (Disk, error) {
		u, _ := Usage(dir)
		var used uint64
		for _, p := range u {
			used += uint64(p.Bytes)
		}
		return Disk{Total: 600, Free: 600 - used}, nil
	}
	keep := Retention{DefaultDays: 30, CameraDays: map[int64]int{1: 90, 2: 14}}
	freed, err := FreeUp(oneFolder(dir), 200, space, keep, now)
	if err != nil || freed.Files != 2 {
		t.Fatalf("freed %+v, %v", freed, err)
	}
	for _, p := range []string{short13, short10} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s kept: the 14-day camera is furthest through its retention", filepath.Base(p))
		}
	}
	for _, p := range []string{long30, long20} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s deleted: the 90-day camera has kept only a third of its time", filepath.Base(p))
		}
	}
	want := now.Add(-10*24*time.Hour + 10*time.Minute)
	if len(freed.Early) != 1 || !freed.Early[2].Equal(want) {
		t.Errorf("early = %v, want camera 2 at %v", freed.Early, want)
	}
}

// Once full, the guard stopped exactly at the minimum free space, so a
// minute later it listed every recording again to delete one more
// minute. Now it frees a margin beyond the minimum.
func TestStorageGuardFreesAMargin(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for d := 10; d >= 1; d-- {
		writeAged(t, dir, "cam1_hi", now, d)
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), RecordingsDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if m.CheckRecordingsDisk() {
		t.Fatal("a recordings folder of its own without a marker was taken")
	}
	os.WriteFile(filepath.Join(dir, RecordingsMarker), nil, 0o600)
	// 10 segments of 100 bytes on a disk of 20,000: 1% is 200 bytes.
	m.diskSpace = func(string) (Disk, error) {
		u, _ := Usage(dir)
		return Disk{Total: 20000, Free: 1200 - uint64(u["cam1_hi"].Bytes)}, nil
	}
	var reported int
	m.guard(context.Background(), 300, func(context.Context) (Retention, error) { return Retention{}, nil }, func(files int, _ int64, _ Disk) { reported = files })
	// Free starts at 200, short of 300: the guard frees to 300 + 200.
	if reported != 3 {
		t.Errorf("deleted %d segments, want 3 (to the minimum plus the margin)", reported)
	}
	if FreeMargin(Disk{Total: 4 << 40}) != 10<<30 || FreeMargin(Disk{Total: 100 << 30}) != 1<<30 {
		t.Error("FreeMargin")
	}
}
