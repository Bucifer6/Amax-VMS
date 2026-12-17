package media

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// upkeepTest is three recording disks on the fake file system, whose
// folders are real so that their upkeep has recordings to work on: A,
// the disk in use, B, another disk, and C, a disk that is not connected.
type upkeepTest struct {
	*diskTest
	a, b, c *store.RecordingDisk
	seg     []byte
	policy  Retention
	// pruned is what the guards told, from each disk's goroutine.
	prunedMu sync.Mutex
	pruned   []DiskPruned
	logs     *syncBuffer
}

// syncBuffer is a log the disks' goroutines may write to at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) count(text string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Count(s.b.String(), text)
}

func newUpkeepTest(t *testing.T) *upkeepTest {
	t.Helper()
	root := t.TempDir()
	// The added disks' space was checked when they were added. Unchecked,
	// the server would check it in the background while a test runs, and
	// group disks the test has made equally full as one space.
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ut := &upkeepTest{
		a:      &store.RecordingDisk{Path: filepath.Join(root, "a"), Origin: store.DiskFirst},
		b:      &store.RecordingDisk{Path: filepath.Join(root, "b"), Origin: store.DiskApp, SpaceChecked: &checked},
		c:      &store.RecordingDisk{Path: filepath.Join(root, "c"), Origin: store.DiskApp, SpaceChecked: &checked},
		seg:    fixture(t),
		policy: Retention{DefaultDays: 7},
		logs:   &syncBuffer{},
	}
	ut.diskTest = newDiskTest(t, ut.a, ut.b, ut.c)
	ut.inUseDir = ut.a.Path
	for _, d := range []*store.RecordingDisk{ut.a, ut.b, ut.c} {
		if err := os.MkdirAll(d.Path, 0o700); err != nil {
			t.Fatal(err)
		}
		ut.fs.add(d.Path, marker(d.UID))
	}
	ut.fs.set(ut.c.Path, func(d *fakeDisk) { d.missing = true })
	ut.start()
	ut.d.log = slog.New(slog.NewTextHandler(ut.logs, nil))
	ut.d.policy = func(context.Context) (Retention, error) { return ut.policy, nil }
	ut.d.pruned = func(p DiskPruned) {
		ut.prunedMu.Lock()
		defer ut.prunedMu.Unlock()
		ut.pruned = append(ut.pruned, p)
	}
	ut.stateIs(ut.c.ID, DiskOffline, ReasonMissingFolder)
	return ut
}

// write puts a playable segment of stream path on the disk at dir that
// started ago before the test's clock and ran ten minutes; data, if
// given, is what the file holds instead.
func (ut *upkeepTest) write(dir, path string, ago time.Duration, data ...[]byte) string {
	ut.t.Helper()
	start := ut.at.Add(-ago).UTC()
	p := filepath.Join(dir, path, start.Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	os.MkdirAll(filepath.Dir(p), 0o700)
	b := ut.seg
	if len(data) > 0 {
		b = data[0]
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		ut.t.Fatal(err)
	}
	end := start.Add(10 * time.Minute)
	os.Chtimes(p, end, end)
	return p
}

// turn runs a turn of every disk's upkeep at the test's clock, mono into
// the run, and waits for it.
func (ut *upkeepTest) turn(mono time.Duration) {
	ut.d.upkeepTurn(context.Background(), ut.at, mono).Wait()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

const day = 24 * time.Hour

// Retention runs on every disk that can be written to, and on none that
// is not connected; each disk is scanned, and what the scans found adds
// up to what the disks hold (section 3.7).
func TestDiskUpkeepRetentionAndScansOnEveryDisk(t *testing.T) {
	ut := newUpkeepTest(t)
	ctx := context.Background()
	oldA, newA := ut.write(ut.a.Path, "cam1_hi", 10*day), ut.write(ut.a.Path, "cam1_hi", time.Hour)
	oldB, newB := ut.write(ut.b.Path, "cam1_hi", 9*day), ut.write(ut.b.Path, "cam1_hi", 2*day)
	lo := ut.write(ut.b.Path, "cam2_lo", 3*day)
	oldC := ut.write(ut.c.Path, "cam1_hi", 10*day)
	ut.turn(0)
	for p, kept := range map[string]bool{oldA: false, newA: true, oldB: false, newB: true, lo: true, oldC: true} {
		if exists(p) != kept {
			t.Errorf("%s kept %t, want %t", p, exists(p), kept)
		}
	}
	n := int64(len(ut.seg))
	// A disk's first scan comes before retention (see
	// TestDiskUpkeepScansFirst), so it counted what retention then
	// deleted. The next, 5 minutes later, comes after retention.
	if a := ut.status(ut.a.ID); a.RecordingsBytes() != 2*n {
		t.Errorf("A's first scan: %+v", a.Paths)
	}
	ut.turn(retainEvery)
	a, b, c := ut.status(ut.a.ID), ut.status(ut.b.ID), ut.status(ut.c.ID)
	if !a.ScannedAt.Equal(ut.at) || len(a.Paths) != 1 || a.Paths[0].Path != "cam1_hi" || a.Paths[0].Files != 1 || a.RecordingsBytes() != n {
		t.Errorf("A: %v %+v", a.ScannedAt, a.Paths)
	}
	if len(b.Paths) != 2 || b.Paths[0].Path != "cam1_hi" || b.Paths[1].Path != "cam2_lo" || b.RecordingsBytes() != 2*n {
		t.Errorf("B: %+v", b.Paths)
	}
	if !c.ScannedAt.IsZero() || c.Paths != nil {
		t.Errorf("C, not connected, was scanned: %+v", c)
	}
	// The scan's figures: the oldest segment's start, the newest's end
	// (its last change, sooner than 10 minutes would be here), and what
	// started in the last day.
	start := ut.at.Add(-time.Hour).UTC()
	if p := a.Paths[0]; !p.Oldest.Equal(start) || !p.Newest.Equal(start.Add(10*time.Minute)) || p.DayBytes != n || p.ProtectedBytes != 0 {
		t.Errorf("A's figures: %+v", p)
	}
	if p := b.Paths[0]; p.DayBytes != 0 || !p.Oldest.Equal(ut.at.Add(-2*day).UTC()) {
		t.Errorf("B's figures: %+v", p)
	}
	// Saved with the disk, so they last a restart.
	rows, err := ut.s.DiskPaths(ctx)
	var saved []store.DiskPath
	for _, r := range rows {
		if r.DiskID == ut.b.ID {
			saved = append(saved, r)
		}
	}
	if err != nil || len(saved) != 2 || saved[1].Bytes != n || !saved[1].ScannedAt.Equal(ut.at) {
		t.Errorf("saved for B: %+v %v", saved, err)
	}

	// The next retention sweep and scan are due 5 minutes later, whatever
	// the wall clock says (in the first minutes the clock is being set).
	ut.at = ut.at.Add(5 * day)
	ut.turn(retainEvery + guardEvery)
	if !exists(lo) {
		t.Error("retention ran again a minute later")
	}
	ut.turn(2 * retainEvery)
	if !exists(newB) || exists(lo) {
		t.Errorf("five minutes later: B's 7-day-old segment kept %t, its 8-day-old one deleted %t", exists(newB), !exists(lo))
	}
	if b := ut.status(ut.b.ID); !b.ScannedAt.Equal(ut.at) || len(b.Paths) != 1 || b.RecordingsBytes() != n {
		t.Errorf("B rescanned: %+v", b)
	}
	ut.at = ut.at.Add(day)
	ut.turn(3 * retainEvery)
	if b := ut.status(ut.b.ID); exists(newB) || !b.ScannedAt.Equal(ut.at) || len(b.Paths) != 0 || b.RecordingsBytes() != 0 {
		t.Errorf("B emptied: %+v", b)
	}

	// An empty disk has no rows, but its scan time is kept across a
	// reload of the disk list.
	if err := ut.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	if b := ut.status(ut.b.ID); !b.ScannedAt.Equal(ut.at) {
		t.Errorf("an empty disk's scan was forgotten: %v", b.ScannedAt)
	}
}

// Only the disk the cameras record onto has its free space kept: no
// other disk takes recordings, and on one of those the guard would
// delete video for nothing.
func TestDiskUpkeepGuardOnlyOnTheDiskInUse(t *testing.T) {
	ut := newUpkeepTest(t)
	full := volumeSpace{Total: 1 << 30, Free: 1 << 20}
	ut.fs.set(ut.a.Path, func(d *fakeDisk) { d.space = full })
	ut.fs.set(ut.b.Path, func(d *fakeDisk) { d.space = full })
	ut.probe(10 * time.Second)
	a1, a2 := ut.write(ut.a.Path, "cam1_hi", 3*day), ut.write(ut.a.Path, "cam1_hi", 2*day)
	a3 := ut.write(ut.a.Path, "cam1_hi", day)
	b1, b2 := ut.write(ut.b.Path, "cam1_hi", 5*day), ut.write(ut.b.Path, "cam1_hi", 4*day)
	ut.turn(0)
	// The space never grows on the fake disk: everything the guard may
	// delete goes, but not the newest segment of each stream.
	if exists(a1) || exists(a2) || !exists(a3) || !exists(b1) || !exists(b2) {
		t.Errorf("A: %t %t %t, B: %t %t", exists(a1), exists(a2), exists(a3), exists(b1), exists(b2))
	}
	if len(ut.pruned) != 1 || ut.pruned[0].DiskID != ut.a.ID || ut.pruned[0].Label != ut.a.Label || ut.pruned[0].Files != 2 ||
		ut.pruned[0].Bytes != 2*int64(len(ut.seg)) || ut.pruned[0].Disk.Free != full.Free {
		t.Errorf("pruned %+v", ut.pruned)
	}
	if e := ut.d.DeletedEarly(); e[1].To.IsZero() || !e[1].From.Equal(ut.at.Add(-3*day).UTC()) {
		t.Errorf("deleted early: %+v", e)
	}
}

// A disk's unplayable recordings are deleted, or set aside in its own
// folder when a bookmark holds them, and a disk that is not connected is
// left alone (section 3.7).
func TestDiskUpkeepUnplayablePerDisk(t *testing.T) {
	ut := newUpkeepTest(t)
	cut := ut.seg[:400]
	badA := ut.write(ut.a.Path, "cam1_hi", time.Hour, cut)
	badB := ut.write(ut.b.Path, "cam2_hi", 2*time.Hour, cut)
	heldB := ut.write(ut.b.Path, "cam1_hi", 3*time.Hour, cut)
	badC := ut.write(ut.c.Path, "cam1_hi", time.Hour, cut)
	held := ut.at.Add(-3 * time.Hour).UTC()
	ut.policy.Protected = map[int64][][2]time.Time{1: {{held, held.Add(time.Minute)}}}
	ut.turn(0)
	if exists(badA) || exists(badB) || exists(heldB) || !exists(badC) {
		t.Errorf("A %t, B %t %t, C %t", exists(badA), exists(badB), exists(heldB), exists(badC))
	}
	if !exists(filepath.Join(ut.b.Path, UnplayableFolder, "cam1_hi", filepath.Base(heldB))) {
		t.Error("the held segment was not set aside on its own disk")
	}
	if a, b := ut.status(ut.a.ID), ut.status(ut.b.ID); a.SetAside != 0 || b.SetAside != 1 {
		t.Errorf("set aside: A %d, B %d", a.SetAside, b.SetAside)
	}
	// What is set aside is not counted with the recordings, from the
	// scan after the first: the first comes before the unreadable check.
	ut.turn(scanEvery)
	if b := ut.status(ut.b.ID); b.RecordingsBytes() != 0 {
		t.Errorf("B holds %+v", b.Paths)
	}
}

// A disk's first scan comes before its first unreadable check, which
// opens every segment and may take minutes after an upgrade: until the
// scan, System health can't count the recordings, and a storage.retention
// raised before the restart would be resolved and raised again. Later
// scans come after retention, so they count what it kept.
func TestDiskUpkeepScansFirst(t *testing.T) {
	ut := newUpkeepTest(t)
	release := make(chan struct{})
	ut.d.holdUnreadable = func(id int64) {
		if id == ut.a.ID {
			<-release
		}
	}
	old := ut.write(ut.a.Path, "cam1_hi", 10*day)
	ut.write(ut.a.Path, "cam1_hi", time.Hour)
	first := ut.d.upkeepTurn(context.Background(), ut.at, 0)
	waitFor(t, func() bool { return !ut.status(ut.a.ID).ScannedAt.IsZero() })
	if a := ut.status(ut.a.ID); len(a.Paths) != 1 || a.Paths[0].Files != 2 || !exists(old) {
		t.Errorf("first scan while the unreadable check runs: %+v, the old segment kept %t", a.Paths, exists(old))
	}
	close(release)
	first.Wait()
	if exists(old) {
		t.Error("retention did not run after the first scan")
	}
	// The next scan follows retention.
	old2 := ut.write(ut.a.Path, "cam2_hi", 10*day)
	ut.at = ut.at.Add(scanEvery)
	ut.turn(scanEvery)
	if a := ut.status(ut.a.ID); exists(old2) || len(a.Paths) != 1 || a.Paths[0].Path != "cam1_hi" || a.Paths[0].Files != 1 || !a.ScannedAt.Equal(ut.at) {
		t.Errorf("second scan: %+v, deleted %t", a.Paths, !exists(old2))
	}
}

// A scan whose disk left the folder it scanned while it ran (a swap or a
// move) found another disk's recordings: they are saved neither in the
// store nor in memory, even before the disk list is read again.
func TestDiskScanOfAFolderTheDiskLeft(t *testing.T) {
	ut := newUpkeepTest(t)
	ctx := context.Background()
	ut.write(ut.b.Path, "cam1_hi", time.Hour)
	ut.turn(0)
	before := ut.status(ut.b.ID)
	saved := func() []store.DiskPath {
		rows, err := ut.s.DiskPaths(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []store.DiskPath
		for _, r := range rows {
			if r.DiskID == ut.b.ID {
				out = append(out, r)
			}
		}
		return out
	}
	other := []store.DiskPath{{Path: "cam7_hi", Files: 9, Bytes: 9}}
	later := ut.at.Add(time.Minute)
	// Moved in the store, not yet in memory.
	moved := filepath.Join(t.TempDir(), "moved")
	if _, err := ut.s.RelocateRecordingDisk(ctx, ut.b.ID, moved, "test", ""); err != nil {
		t.Fatal(err)
	}
	ut.d.noteScan(ctx, ut.b.ID, ut.b.Path, other, later)
	if rows := saved(); len(rows) != 1 || rows[0].Path != "cam1_hi" || !rows[0].ScannedAt.Equal(ut.at) {
		t.Errorf("saved %+v", rows)
	}
	if b := ut.status(ut.b.ID); !b.ScannedAt.Equal(before.ScannedAt) || len(b.Paths) != 1 || b.Paths[0].Path != "cam1_hi" {
		t.Errorf("in memory %+v", b)
	}
	// Moved in memory too.
	if err := ut.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	ut.d.noteScan(ctx, ut.b.ID, ut.b.Path, other, later)
	if rows := saved(); len(rows) != 1 || rows[0].Path != "cam1_hi" {
		t.Errorf("saved %+v", rows)
	}
	if b := ut.status(ut.b.ID); b.ScannedAt.Equal(later) {
		t.Errorf("in memory %+v", b)
	}
}

// A recording the recorded-video server could not read is kept with
// those the unreadable checks could not read, if it is on a recording
// disk, and checked again by its disk's next turn.
func TestDisksNoteSkippedRecordings(t *testing.T) {
	ut := newUpkeepTest(t)
	seg := ut.write(ut.b.Path, "cam1_hi", time.Hour)
	ut.d.NoteSkipped(recordings.Skipped{File: seg, Reason: "open", Err: syscall.EACCES})
	ut.d.NoteSkipped(recordings.Skipped{File: filepath.Join(t.TempDir(), "cam1_hi", "x.mp4"), Reason: "open", Err: syscall.EACCES})
	ut.d.NoteSkipped(recordings.Skipped{File: seg, Reason: "gap"})
	if u := ut.d.UncheckedRecordings(); u.Count != 1 || u.First != seg || u.Since.IsZero() {
		t.Fatalf("unchecked %+v", u)
	}
	ut.turn(0)
	if u := ut.d.UncheckedRecordings(); u.Count != 0 || !exists(seg) {
		t.Errorf("readable once checked again: %+v, kept %t", u, exists(seg))
	}

	// A disk whose unreadable check does not run (not connected, or
	// read-only) keeps none: nothing would try it again.
	onC := ut.write(ut.c.Path, "cam1_hi", time.Hour)
	ut.d.NoteSkipped(recordings.Skipped{File: onC, Reason: "open", Err: syscall.EIO})
	ut.fs.set(ut.b.Path, func(d *fakeDisk) { d.space.ReadOnly = true })
	ut.probe(10 * time.Second)
	if s := ut.status(ut.b.ID); s.Writable() || !s.Readable() {
		t.Fatalf("B read-only: %+v", s)
	}
	ut.d.NoteSkipped(recordings.Skipped{File: seg, Reason: "open", Err: syscall.EACCES})
	if u := ut.d.UncheckedRecordings(); u.Count != 0 {
		t.Errorf("noted on disks whose check does not run: %+v", u)
	}

	// What was noted in a folder no disk is at any more is dropped once
	// the disk list says so.
	ut.fs.set(ut.b.Path, func(d *fakeDisk) { d.space.ReadOnly = false })
	for range goodProbes {
		ut.probe(10 * time.Second)
	}
	onA := ut.write(ut.a.Path, "cam1_hi", 2*time.Hour)
	ut.d.NoteSkipped(recordings.Skipped{File: seg, Reason: "open", Err: syscall.EACCES})
	ut.d.NoteSkipped(recordings.Skipped{File: onA, Reason: "open", Err: syscall.EACCES})
	if u := ut.d.UncheckedRecordings(); u.Count != 2 {
		t.Fatalf("noted %+v", u)
	}
	ctx := context.Background()
	if _, err := ut.s.RelocateRecordingDisk(ctx, ut.b.ID, filepath.Join(t.TempDir(), "moved"), "test", ""); err != nil {
		t.Fatal(err)
	}
	if err := ut.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	if u := ut.d.UncheckedRecordings(); u.Count != 1 || u.First != onA {
		t.Errorf("after B moved: %+v", u)
	}
}

// A disk whose upkeep hangs holds up only its own: its next turns are
// skipped, logged once, while the other disks carry on, and what the
// disks show is read from memory.
func TestDiskUpkeepOfADiskThatHangs(t *testing.T) {
	ut := newUpkeepTest(t)
	release := make(chan struct{})
	ut.d.hold = func(id int64) {
		if id == ut.b.ID {
			<-release
		}
	}
	ut.write(ut.a.Path, "cam1_hi", time.Hour)
	ut.write(ut.b.Path, "cam1_hi", time.Hour)
	first := ut.d.upkeepTurn(context.Background(), ut.at, 0)
	// A's first scan now runs before its unreadable check and retention,
	// so its scan time is set while its turn still runs: wait for the
	// whole turn, or the next one skips A as still busy (seen on slow
	// Windows runners).
	waitFor(t, func() bool {
		ut.d.mu.Lock()
		defer ut.d.mu.Unlock()
		wk := ut.d.work[ut.a.ID]
		return wk != nil && !wk.busy
	})
	if ut.status(ut.a.ID).ScannedAt.IsZero() {
		t.Fatal("A's first turn ended without a scan")
	}
	const skipped = "upkeep is still running from before"
	for i := range 3 {
		ut.at = ut.at.Add(scanEvery)
		ut.turn(time.Duration(i+1) * scanEvery)
		if a := ut.status(ut.a.ID); !a.ScannedAt.Equal(ut.at) {
			t.Errorf("turn %d: A was not scanned while B hangs", i)
		}
	}
	if n := ut.logs.count(skipped); n != 1 {
		t.Errorf("logged %d times that B's turn was skipped", n)
	}
	if b := ut.status(ut.b.ID); !b.ScannedAt.IsZero() {
		t.Error("B was scanned while it hangs")
	}
	close(release)
	first.Wait()
	ut.at = ut.at.Add(scanEvery)
	ut.turn(4 * scanEvery)
	if b := ut.status(ut.b.ID); !b.ScannedAt.Equal(ut.at) {
		t.Errorf("B once back: %v", b.ScannedAt)
	}
	if n := ut.logs.count(skipped); n != 1 {
		t.Errorf("logged %d times", n)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// A clock that jumps ahead pauses retention on every disk; scans go on.
// Once an admin says the new time is right, every disk deletes again.
func TestDiskUpkeepPausesRetentionWhileTheClockJumped(t *testing.T) {
	ut := newUpkeepTest(t)
	seg := []string{ut.write(ut.a.Path, "cam1_hi", day), ut.write(ut.b.Path, "cam1_hi", day)}
	mono := clockGrace
	ut.turn(mono)
	ut.at = ut.at.Add(30 * day)
	mono += retainEvery
	ut.turn(mono)
	if !ut.d.RetentionPaused().Paused || !exists(seg[0]) || !exists(seg[1]) {
		t.Fatalf("paused %+v, kept %t %t", ut.d.RetentionPaused(), exists(seg[0]), exists(seg[1]))
	}
	if b := ut.status(ut.b.ID); !b.ScannedAt.Equal(ut.at) || len(b.Paths) != 1 {
		t.Errorf("not scanned while paused: %+v", b)
	}
	if by, ok := ut.d.AcceptClock(); !ok || by < 29*day {
		t.Fatalf("accept: %v %t", by, ok)
	}
	ut.turn(mono + guardEvery)
	if exists(seg[0]) || exists(seg[1]) {
		t.Errorf("kept after the new time was accepted: %t %t", exists(seg[0]), exists(seg[1]))
	}
}

// The disk in use that can't be read is reported unavailable from the
// oldest recording its last scan found.
func TestDisksLookupDiskInUseGoneAfterAScan(t *testing.T) {
	ut := newUpkeepTest(t)
	ctx := context.Background()
	ut.d.SetCameras(twoCameras())
	ut.write(ut.a.Path, "cam1_hi", 2*day)
	from := ut.at.Add(-2 * day).UTC()
	ut.turn(0)
	ut.fs.set(ut.a.Path, func(d *fakeDisk) { d.missing = true })
	ut.probe(10 * time.Second)
	l, ok := ut.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{})
	if !ok || len(l.Roots) != 0 || len(l.Unavailable) != 1 || l.Unavailable[0].DiskID != ut.a.ID || !l.Unavailable[0].From.Equal(from) ||
		!l.Unavailable[0].To.IsZero() {
		t.Errorf("%+v %t", l, ok)
	}
	if l, _ := ut.d.Lookup(ctx, "cam1_hi", time.Time{}, from.Add(-time.Hour)); len(l.Unavailable) != 0 {
		t.Errorf("before its oldest recording: %+v", l)
	}

	// A stream its scan found none of (recording off, or a camera added
	// since) may have recorded onto it only since the scan: old
	// recordings on a disk that can be read are not held up by it.
	onB := ut.write(ut.b.Path, "cam2_hi", 2*day)
	ut.turn(scanEvery)
	if !exists(onB) {
		t.Fatal("B's segment went")
	}
	since := ut.status(ut.a.ID).ScannedAt.Add(-segmentSpan)
	if l, _ := ut.d.Lookup(ctx, "cam2_hi", from.Add(-time.Hour), from.Add(time.Hour)); len(l.Roots) != 1 || l.Roots[0].ID != ut.b.ID || len(l.Unavailable) != 0 {
		t.Errorf("old recordings on another disk: %+v", l)
	}
	if l, _ := ut.d.Lookup(ctx, "cam2_hi", time.Time{}, time.Time{}); len(l.Unavailable) != 1 ||
		l.Unavailable[0].DiskID != ut.a.ID || !l.Unavailable[0].From.Equal(since) || !l.Unavailable[0].To.IsZero() {
		t.Errorf("up to now: %#v", l)
	}

	// The folder in use that is no listed disk (disk 0) is reported the
	// same way, from its scan, which is kept in memory.
	dt := newDiskTest(t)
	dir := filepath.Join(t.TempDir(), "chosen")
	dt.inUseDir = dir
	dt.fs.add(dir, &Marker{})
	dt.start()
	dt.d.policy = func(context.Context) (Retention, error) { return Retention{DefaultDays: 7}, nil }
	dt.d.SetCameras(twoCameras())
	ut0 := &upkeepTest{diskTest: dt, seg: ut.seg}
	ut0.write(dir, "cam1_hi", 2*day)
	from0, scanned0 := dt.at.Add(-2*day).UTC(), dt.at
	ut0.turn(0)
	if s := dt.status(0); s.ScannedAt.IsZero() || len(s.Paths) != 1 {
		t.Fatalf("disk 0 not scanned: %+v", s)
	}
	dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
	dt.probe(10 * time.Second)
	if l, _ := dt.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{}); len(l.Roots) != 0 || len(l.Unavailable) != 1 ||
		l.Unavailable[0].DiskID != 0 || !l.Unavailable[0].From.Equal(from0) || !l.Unavailable[0].To.IsZero() {
		t.Errorf("disk 0 gone: %#v", l)
	}
	if l, _ := dt.d.Lookup(ctx, "cam1_hi", time.Time{}, from0.Add(-time.Hour)); len(l.Unavailable) != 0 {
		t.Errorf("disk 0, before its oldest recording: %+v", l)
	}
	if l, _ := dt.d.Lookup(ctx, "cam2_hi", time.Time{}, scanned0.Add(-time.Hour)); len(l.Unavailable) != 0 {
		t.Errorf("disk 0, a stream it held none of, before its scan: %+v", l)
	}
	if l, _ := dt.d.Lookup(ctx, "cam2_hi", time.Time{}, time.Time{}); len(l.Unavailable) != 1 ||
		l.Unavailable[0].DiskID != 0 || !l.Unavailable[0].From.Equal(scanned0.Add(-segmentSpan)) {
		t.Errorf("disk 0, a stream it held none of: %#v", l)
	}
}

// With the planner, the guard runs on each disk that takes recordings or
// holds a stream's home, and the newest segment of a stream is kept only
// on its home disk (section 3.7).
func TestDiskUpkeepGuardPerDiskWithHomes(t *testing.T) {
	ut := newUpkeepTest(t)
	ut.d.plan.cameras = func(context.Context) ([]store.Camera, error) { return cams()[:1], nil }
	ut.d.mu.Lock()
	ut.d.homes = map[string]store.StreamHome{
		"cam1_hi": {Path: "cam1_hi", DiskID: ut.b.ID},
		"cam1_lo": {Path: "cam1_lo", DiskID: ut.a.ID},
	}
	ut.d.mu.Unlock()
	full := volumeSpace{Total: 1 << 30, Free: 1 << 20}
	ut.fs.set(ut.a.Path, func(d *fakeDisk) { d.space = full })
	ut.fs.set(ut.b.Path, func(d *fakeDisk) { d.space = full })
	ut.probe(10 * time.Second)
	aHi1, aHi2 := ut.write(ut.a.Path, "cam1_hi", 3*day), ut.write(ut.a.Path, "cam1_hi", 2*day)
	aLo1, aLo2 := ut.write(ut.a.Path, "cam1_lo", 3*day), ut.write(ut.a.Path, "cam1_lo", 2*day)
	bHi1, bHi2 := ut.write(ut.b.Path, "cam1_hi", day), ut.write(ut.b.Path, "cam1_hi", time.Hour)
	ut.turn(0)
	// The fake disks never gain space: the guard deletes all it may.
	if exists(aHi1) || exists(aHi2) || exists(aLo1) || !exists(aLo2) {
		t.Errorf("Disk 1: cam1_hi %t %t (not its home: none kept), cam1_lo %t %t (newest kept)", exists(aHi1), exists(aHi2), exists(aLo1), exists(aLo2))
	}
	if exists(bHi1) || !exists(bHi2) {
		t.Errorf("Disk 2: cam1_hi %t %t (newest kept)", exists(bHi1), exists(bHi2))
	}
	if len(ut.pruned) != 2 {
		t.Errorf("pruned %+v", ut.pruned)
	}
}
