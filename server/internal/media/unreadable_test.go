package media

import (
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// testdata/segment.mp4 is a segment MediaMTX v1.22.1 recorded from a
// test pattern: ftyp (32 bytes), moov (713, with mvhd at 40), then one
// moof and mdat per second of video.
const (
	fixtureFtyp = 32
	fixtureInit = 32 + 713 // ftyp and moov
	fixtureMvhd = 40
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/segment.mp4")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// noDuration is b with the duration in its header set to zero, as in a
// segment MediaMTX never closed: the playback server then reads the
// duration from the fragments.
func noDuration(b []byte) []byte {
	out := slices.Clone(b)
	binary.BigEndian.PutUint32(out[fixtureMvhd+24:], 0)
	return out
}

// What MediaMTX's playback server made of each of these, checked against
// a real v1.22.1: the unreadable ones made /list answer 500 for every
// range that included them, hiding all the other recordings.
func TestCheckSegmentMatchesThePlaybackServer(t *testing.T) {
	b := fixture(t)
	cases := []struct {
		name     string
		data     []byte
		readable bool
	}{
		{"whole segment", b, true},
		{"never closed, with video", noDuration(b), true},
		{"header with a duration only", b[:fixtureInit], true},
		{"empty", nil, false},                                              // EOF
		{"ftyp only", b[:fixtureFtyp], false},                              // EOF
		{"moov cut off", b[:400], false},                                   // unexpected EOF
		{"never closed, no video", noDuration(b)[:fixtureInit], false},     // no moof boxes found
		{"first fragment cut off", noDuration(b)[:fixtureInit+100], false}, // no moof boxes found
		{"not a recording", make([]byte, 100), false},
	}
	dir := t.TempDir()
	for _, c := range cases {
		p := filepath.Join(dir, "seg.mp4")
		if err := os.WriteFile(p, c.data, 0o600); err != nil {
			t.Fatal(err)
		}
		err := checkSegment(p)
		if (err == nil) != c.readable {
			t.Errorf("%s: checkSegment = %v, want readable %v", c.name, err, c.readable)
		}
	}
}

func TestRemoveUnreadable(t *testing.T) {
	b := fixture(t)
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	write := func(rel string, data []byte, mod time.Time) string {
		t.Helper()
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, mod, mod)
		return p
	}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }

	good := write("cam1_hi/2026-12-15_11-00-00-000000Z.mp4", b, ago(50*time.Minute))
	empty := write("cam1_hi/2026-12-15_11-10-00-000000Z.mp4", nil, ago(50*time.Minute))
	cut := write("cam1_hi/2026-12-15_11-10-02-000000+0000.mp4", b[:400], ago(50*time.Minute))
	noVideo := write("cam2_lo/2026-12-15_11-10-04-000000-0500.mp4", noDuration(b)[:fixtureInit], ago(40*time.Minute))
	// MediaMTX may still be writing what changed in the last minutes.
	fresh := write("cam1_hi/2026-12-15_11-59-30-000000Z.mp4", nil, ago(30*time.Second))
	// Only folders and files named the way the server names them.
	notes := write("cam1_hi/notes.txt", nil, ago(time.Hour))
	other := write("backup/2026-12-15_11-10-00-000000Z.mp4", nil, ago(time.Hour))

	removed, err := RemoveUnreadable(dir, time.Time{}, now.Add(-segmentIdle))
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 3 {
		t.Errorf("removed %v, want the empty, cut off and empty-of-video segments", removed)
	}
	for _, p := range []string{empty, cut, noVideo} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was kept", p)
		}
	}
	for _, p := range []string{good, fresh, notes, other} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed", p)
		}
	}

	// A later pass checks only what changed since the last: an
	// unreadable segment that was there before is the last pass's.
	late := write("cam1_hi/2026-12-15_12-00-00-000000Z.mp4", nil, now.Add(time.Minute))
	stale := write("cam1_hi/2026-12-15_08-00-00-000000Z.mp4", nil, ago(4*time.Hour))
	since := now.Add(-segmentIdle)
	removed, err = RemoveUnreadable(dir, since, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// The segment that was being written is checked once idle.
	if !slices.Equal(removed, []string{fresh, late}) {
		t.Errorf("second pass removed %v, want %s and %s", removed, fresh, late)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Error("a later pass checked a segment from before the last")
	}
}

// The storage guard's loop removes unreadable segments once per pass,
// picking up where the last pass stopped.
func TestManagerRemovesUnreadableSegments(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(Settings{DataDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rec := m.RecordingsDir()
	now := time.Now()
	p := filepath.Join(rec, "cam7_hi", now.Add(-time.Hour).UTC().Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, nil, 0o600)
	old := now.Add(-50 * time.Minute)
	os.Chtimes(p, old, old)

	m.removeUnreadable(now)
	if _, err := os.Stat(p); err == nil {
		t.Fatal("the empty segment was kept")
	}
	if want := now.Add(-segmentIdle); !m.unreadableTo.Equal(want) {
		t.Errorf("checked to %v, want %v", m.unreadableTo, want)
	}
}
