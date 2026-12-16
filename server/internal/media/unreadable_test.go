package media

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
)

// testdata/segment.mp4 is a segment MediaMTX v1.22.1 recorded from a
// test pattern: ftyp (32 bytes), moov (713, with mvhd at 40), then one
// moof and mdat per second of video.
const (
	fixtureFtyp = 32
	fixtureInit = 32 + 713 // ftyp and moov
	fixtureMvhd = 40
)

// noPolicy keeps no recordings.
func noPolicy(context.Context) (Retention, error) { return Retention{}, nil }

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

	res, err := RemoveUnreadable(dir, UnreadableCheck{Idle: now.Add(-segmentIdle)})
	if err != nil {
		t.Fatal(err)
	}
	removed := res.Removed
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
	res, err = RemoveUnreadable(dir, UnreadableCheck{Since: since, Idle: now.Add(5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	removed = res.Removed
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

	m.removeUnreadable(context.Background(), now, noPolicy)
	if _, err := os.Stat(p); err == nil {
		t.Fatal("the empty segment was kept")
	}
	if want := now.Add(-segmentIdle); !m.unreadableTo.Equal(want) {
		t.Errorf("checked to %v, want %v", m.unreadableTo, want)
	}
}

// failingOpen makes openSegment fail for the paths in bad: with openErr
// on opening, or, for those in readErr, with that error once the first
// n bytes are read. Everything else opens as usual.
func failingOpen(t *testing.T, openErr map[string]error, readErr map[string]error, n int64) {
	t.Helper()
	old := openSegment
	openSegment = func(p string) (segmentReader, error) {
		if err := openErr[p]; err != nil {
			return nil, &os.PathError{Op: "open", Path: p, Err: err}
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		if err := readErr[p]; err != nil {
			return &brokenFile{File: f, left: n, err: err}, nil
		}
		return f, nil
	}
	t.Cleanup(func() { openSegment = old })
}

// brokenFile is a file whose reads fail with err after left bytes, as on
// a failing disk or a share that drops out.
type brokenFile struct {
	*os.File
	left int64
	err  error
}

func (b *brokenFile) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, &os.PathError{Op: "read", Path: b.Name(), Err: b.err}
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.File.Read(p)
	b.left -= int64(n)
	return n, err
}

// Only what proves the playback server can't read a segment counts: a
// file that can't be opened or read now says nothing about its video
// (QUAL-1, INPUT-5).
func TestCheckSegmentTellsFaultsFromReadErrors(t *testing.T) {
	b := fixture(t)
	dir := t.TempDir()
	good := filepath.Join(dir, "good.mp4")
	os.WriteFile(good, b, 0o600)
	denied := filepath.Join(dir, "denied.mp4")
	os.WriteFile(denied, b, 0o600)
	failing := filepath.Join(dir, "eio.mp4")
	os.WriteFile(failing, b, 0o600)
	cut := filepath.Join(dir, "cut.mp4")
	os.WriteFile(cut, b[:400], 0o600)
	failingOpen(t, map[string]error{denied: syscall.EACCES}, map[string]error{failing: syscall.EIO}, fixtureFtyp+8)

	if err := checkSegment(good); err != nil {
		t.Errorf("good: %v", err)
	}
	for _, p := range []string{denied, failing} {
		err := checkSegment(p)
		if err == nil || errors.Is(err, errUnplayable) {
			t.Errorf("%s: %v, want an error that is no fault of the file", filepath.Base(p), err)
		}
	}
	if err := checkSegment(cut); !errors.Is(err, errUnplayable) {
		t.Errorf("cut off: %v, want a fault", err)
	}
}

// A segment that can't be read is kept, and checked again on the next
// pass; one that is cut off is still deleted.
func TestRemoveUnreadableKeepsWhatItCannotRead(t *testing.T) {
	b := fixture(t)
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	old := now.Add(-50 * time.Minute)
	write := func(rel string, data []byte) string {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, data, 0o600)
		os.Chtimes(p, old, old)
		return p
	}
	denied := write("cam1_hi/2026-12-15_11-00-00-000000Z.mp4", b)
	failing := write("cam1_hi/2026-12-15_11-01-00-000000Z.mp4", b)
	empty := write("cam1_hi/2026-12-15_11-02-00-000000Z.mp4", nil)
	failingOpen(t, map[string]error{denied: syscall.EACCES}, map[string]error{failing: syscall.EIO}, 100)

	res, err := RemoveUnreadable(dir, UnreadableCheck{Idle: now.Add(-segmentIdle)})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Removed, []string{empty}) {
		t.Errorf("removed %v, want only the empty segment", res.Removed)
	}
	for _, p := range []string{denied, failing} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was deleted", filepath.Base(p))
		}
		if res.Unchecked[p] == nil {
			t.Errorf("%s is not reported as unchecked: %v", filepath.Base(p), res.Unchecked)
		}
	}

	// The next pass checks them again, though they haven't changed.
	failingOpen(t, map[string]error{denied: syscall.EACCES}, nil, 0)
	res, err = RemoveUnreadable(dir, UnreadableCheck{Since: now.Add(-segmentIdle), Idle: now, Retry: []string{denied, failing}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Unchecked) != 1 || res.Unchecked[denied] == nil {
		t.Errorf("second pass: removed %v, unchecked %v", res.Removed, res.Unchecked)
	}
}

// A segment a bookmark or an incident keeps is never deleted: when the
// playback server can't read it, it is moved where MediaMTX doesn't look,
// so the recordings around it can be listed again.
func TestRemoveUnreadableSetsAsideHeldSegments(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	old := now.Add(-50 * time.Minute)
	write := func(rel string) string {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte("cut off"), 0o600)
		os.Chtimes(p, old, old)
		return p
	}
	held := write("cam1_hi/2026-12-15_11-00-00-000000Z.mp4")
	free := write("cam2_hi/2026-12-15_11-00-00-000000Z.mp4")
	start := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	res, err := RemoveUnreadable(dir, UnreadableCheck{Idle: now.Add(-segmentIdle), Held: func(cam int64, from, to time.Time) bool {
		return cam == 1 && !from.After(start.Add(5*time.Minute)) && to.After(start)
	}})
	if err != nil {
		t.Fatal(err)
	}
	aside := filepath.Join(dir, UnplayableFolder, "cam1_hi", filepath.Base(held))
	if !slices.Equal(res.SetAside, []string{aside}) || !slices.Equal(res.Removed, []string{free}) {
		t.Errorf("set aside %v, removed %v", res.SetAside, res.Removed)
	}
	if _, err := os.Stat(held); err == nil {
		t.Error("the held segment is still where MediaMTX lists it")
	}
	if b, err := os.ReadFile(aside); err != nil || string(b) != "cut off" {
		t.Errorf("the held segment is not kept aside: %q %v", b, err)
	}
	if recordings.IsStreamPath(UnplayableFolder) {
		t.Error("the folder for unplayable recordings is named like a camera's")
	}
}

// The storage guard keeps what it can't read and what a bookmark holds,
// and says so, for System health.
func TestManagerReportsUncheckedAndSetAsideRecordings(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(Settings{DataDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rec := m.RecordingsDir()
	now := time.Now()
	start := now.Add(-time.Hour).UTC()
	seg := func(cam string) string {
		p := filepath.Join(rec, cam, start.Format("2006-01-02_15-04-05")+"-000000Z.mp4")
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, nil, 0o600)
		old := now.Add(-50 * time.Minute)
		os.Chtimes(p, old, old)
		return p
	}
	denied, held := seg("cam7_hi"), seg("cam8_hi")
	failingOpen(t, map[string]error{denied: syscall.EACCES}, nil, 0)
	policy := func(context.Context) (Retention, error) {
		return Retention{Protected: map[int64][][2]time.Time{8: {{start, start.Add(time.Minute)}}}}, nil
	}
	m.removeUnreadable(context.Background(), now, policy)
	if _, err := os.Stat(denied); err != nil {
		t.Error("a segment that could not be read was deleted")
	}
	if _, err := os.Stat(held); err == nil {
		t.Error("the held, unplayable segment was left where it hides the others")
	}
	if u := m.UncheckedRecordings(); u.Count != 1 || u.First != denied || u.Err == nil || u.Since.IsZero() {
		t.Errorf("unchecked %+v", u)
	}
	if n, aside := m.SetAsideRecordings(); n != 1 || aside != filepath.Join(rec, UnplayableFolder) {
		t.Errorf("set aside %d in %s", n, aside)
	}

	// Readable again: checked, kept, and no longer reported.
	failingOpen(t, nil, nil, 0)
	m.removeUnreadable(context.Background(), now.Add(time.Minute), policy)
	if u := m.UncheckedRecordings(); u.Count != 0 {
		t.Errorf("still unchecked %+v", u)
	}
	if _, err := os.Stat(denied); err == nil {
		t.Error("the empty segment was kept once it could be read")
	}
}
