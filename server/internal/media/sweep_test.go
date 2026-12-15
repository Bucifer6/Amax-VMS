package media

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestApplyRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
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
	seg := func(at time.Time) string { return at.Format("2006-01-02_15-04-05") + "-000000.mp4" }
	day := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

	// Camera 1 keeps the default 30 days; camera 2 keeps 7; camera 3 was
	// removed (default too); a bookmark protects 40 days ago on camera 1.
	old1 := write("cam1_hi/"+seg(day(41)), day(41).Add(10*time.Minute))
	marked := write("cam1_hi/"+seg(day(40)), day(40).Add(10*time.Minute))
	keep1 := write("cam1_hi/"+seg(day(2)), day(2).Add(10*time.Minute))
	old2 := write("cam2_lo/"+seg(day(10)), day(10).Add(10*time.Minute))
	recent2 := write("cam2_lo/"+seg(day(5)), day(5).Add(10*time.Minute))
	old3 := write("cam3_hi/"+seg(day(35)), day(35))
	notes := write("cam3_hi/notes.txt", day(90))       // not a segment
	other := write("backup/"+seg(day(90)), day(90))    // not a camera folder
	allOld := write("cam4_lo/"+seg(day(50)), day(50))  // newest of its folder, so it stays
	allOld2 := write("cam4_lo/"+seg(day(60)), day(60)) // goes

	r := Retention{
		DefaultDays: 30,
		CameraDays:  map[int64]int{2: 7},
		Protected:   map[int64][][2]time.Time{1: {{day(40).Add(5 * time.Minute), day(40).Add(6 * time.Minute)}}},
	}
	n, err := ApplyRetention(dir, r, now)
	if err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	for p, want := range map[string]bool{
		old1: false, marked: true, keep1: true, old2: false, recent2: true,
		old3: false, notes: true, other: true, allOld: false, allOld2: false,
	} {
		if exists(p) != want {
			t.Errorf("%s exists = %v, want %v", p, !want, want)
		}
	}
	if n != 5 {
		t.Errorf("deleted %d files, want 5", n)
	}
	if exists(filepath.Join(dir, "cam4_lo")) {
		t.Error("empty folder was kept")
	}
	if !exists(filepath.Join(dir, "cam3_hi")) {
		t.Error("folder with a non-segment file was removed")
	}

	// With no default, only cameras with their own retention lose anything.
	if n, _ := ApplyRetention(dir, Retention{}, now.Add(1000*24*time.Hour)); n != 0 {
		t.Errorf("unlimited retention deleted %d", n)
	}
	// A missing recordings folder is not an error.
	if n, err := ApplyRetention(filepath.Join(dir, "none"), r, now); n != 0 || err != nil {
		t.Fatalf("missing dir: %d, %v", n, err)
	}
}

// On a server whose time is UTC, MediaMTX names segments ...-000000Z.mp4.
// Retention skipped those, so recordings were never deleted and filled
// the disk.
func TestApplyRetentionReadsUTCNames(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	var paths []string
	for _, days := range []int{40, 35, 1} {
		start := now.Add(-time.Duration(days) * 24 * time.Hour)
		p := filepath.Join(dir, "cam1_hi", start.Format("2006-01-02_15-04-05")+"-000000Z.mp4")
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		end := start.Add(10 * time.Minute)
		os.Chtimes(p, end, end)
		paths = append(paths, p)
	}
	n, err := ApplyRetention(dir, Retention{DefaultDays: 30}, now)
	if err != nil || n != 2 {
		t.Fatalf("deleted %d (%v), want the 2 segments past 30 days", n, err)
	}
	if _, err := os.Stat(paths[2]); err != nil {
		t.Error("yesterday's segment was deleted")
	}
	if u, _ := Usage(dir); u["cam1_hi"].Files != 1 {
		t.Errorf("usage counts %d files, want 1", u["cam1_hi"].Files)
	}
}

func TestPathCamera(t *testing.T) {
	if pathCamera("cam12_hi") != 12 || pathCamera("cam3_lo") != 3 || pathCamera("x") != 0 {
		t.Error("pathCamera")
	}
}

func TestApplyRetentionEventsOnly(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	write := func(at time.Time) string {
		p := filepath.Join(dir, "cam5_hi", at.Format("2006-01-02_15-04-05")+"-000000.mp4")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		end := at.Add(10 * time.Minute)
		if err := os.Chtimes(p, end, end); err != nil {
			t.Fatal(err)
		}
		return p
	}
	day := func(n float64) time.Time { return now.Add(-time.Duration(n * 24 * float64(time.Hour))) }

	// Camera 5 keeps everything for 2 days, then only its events, for 30.
	recentQuiet := write(day(1))
	oldQuiet := write(day(3))
	oldEvent := write(day(4))
	oldMarked := write(day(5))
	tooOld := write(day(40)) // an event, but past retention
	r := Retention{
		DefaultDays: 30,
		KeepAllDays: map[int64]int{5: 2},
		Events: map[int64][][2]time.Time{5: {
			{day(4).Add(3 * time.Minute), day(4).Add(4 * time.Minute)},
			{day(40).Add(time.Minute), day(40).Add(2 * time.Minute)},
		}},
		Protected: map[int64][][2]time.Time{5: {{day(5).Add(time.Minute), day(5).Add(time.Minute)}}},
	}
	if _, err := ApplyRetention(dir, r, now); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{recentQuiet: true, oldQuiet: false, oldEvent: true, oldMarked: true, tooOld: false} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", filepath.Base(p), err == nil, want)
		}
	}

	// Keeping events only works with unlimited retention too.
	quiet := write(day(10))
	if _, err := ApplyRetention(dir, Retention{KeepAllDays: map[int64]int{5: 2}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(quiet); err == nil {
		t.Error("quiet segment kept with no retention limit")
	}
}
