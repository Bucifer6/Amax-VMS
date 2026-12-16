package media

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeMedia is the media manager as the planner sees it.
type fakeMedia struct {
	mu       sync.Mutex
	homes    []map[string]string
	restarts []string
}

func (m *fakeMedia) SetHomes(h map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.homes = append(m.homes, maps.Clone(h))
}

func (m *fakeMedia) RecordingUntil() map[int64]time.Time { return nil }

func (m *fakeMedia) Restart(reason string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.restarts = append(m.restarts, reason)
	return true
}

func (m *fakeMedia) last() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.homes) == 0 {
		return nil
	}
	return m.homes[len(m.homes)-1]
}

func (m *fakeMedia) restarted() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.restarts)
}

// planTest is the planner over recording disks on the fake file system,
// whose folders are real, with the cameras of cams() (cam1_hi, cam1_lo
// and cam2_hi) and a fake media manager.
type planTest struct {
	*diskTest
	disks []*store.RecordingDisk
	media *fakeMedia
	logs  *syncBuffer
	ready map[string]bool
	// clock guards the test's clock, which the disks' goroutines read.
	clock sync.Mutex
}

func (pt *planTest) now() time.Time {
	pt.clock.Lock()
	defer pt.clock.Unlock()
	return pt.at
}

// advance moves the clock on by after.
func (pt *planTest) advance(after time.Duration) {
	pt.clock.Lock()
	defer pt.clock.Unlock()
	pt.at = pt.at.Add(after)
}

// probe moves the clock on by after and runs a round of probes.
func (pt *planTest) probe(after time.Duration) {
	pt.advance(after)
	pt.d.probeRound(context.Background())
}

// newPlanTest lists the disks (the first is the folder in use), each
// with its folder made and its marker, and space free of total.
func newPlanTest(t *testing.T, disks ...*store.RecordingDisk) *planTest {
	t.Helper()
	root := t.TempDir()
	for i, d := range disks {
		d.Path = filepath.Join(root, string(rune('a'+i)))
		if err := os.MkdirAll(d.Path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pt := &planTest{diskTest: newDiskTest(t, disks...), disks: disks, media: &fakeMedia{}, logs: &syncBuffer{},
		ready: map[string]bool{"cam1_hi": true, "cam1_lo": true, "cam2_hi": true}}
	pt.inUseDir = disks[0].Path
	for _, d := range disks {
		pt.fs.add(d.Path, marker(d.UID))
		pt.space(d, 1<<40, 800<<30)
	}
	pt.start()
	pt.d.now = pt.now
	pt.d.log = slog.New(slog.NewTextHandler(pt.logs, nil))
	pt.d.plan.cameras = func(context.Context) ([]store.Camera, error) { return cams()[:2], nil }
	pt.d.plan.ctx = t.Context()
	pt.d.SetSourceReady(func() map[string]bool { return pt.ready })
	return pt
}

// space sets the disk's total and free space as its next probe sees it.
func (pt *planTest) space(d *store.RecordingDisk, total, free uint64) {
	pt.fs.set(d.Path, func(fd *fakeDisk) { fd.space = volumeSpace{Total: total, Free: free} })
}

// probes is how many write probes the disk has had.
func (pt *planTest) probes(d *store.RecordingDisk) int {
	fd, _ := pt.fs.disk(d.Path)
	pt.fs.mu.Lock()
	defer pt.fs.mu.Unlock()
	return fd.probes
}

// pass moves the clock on by after and runs a plan pass.
func (pt *planTest) pass(after time.Duration) {
	pt.advance(after)
	pt.d.planPass(context.Background())
}

// homes reads where each stream records, and its preferred disk, from
// the store.
func (pt *planTest) homes() map[string]store.StreamHome {
	pt.t.Helper()
	hs, err := pt.s.StreamHomes(context.Background())
	if err != nil {
		pt.t.Fatal(err)
	}
	out := map[string]store.StreamHome{}
	for _, h := range hs {
		out[h.Path] = h
	}
	return out
}

func (pt *planTest) homeIs(path string, disk, preferred int64, reason string) {
	pt.t.Helper()
	h := pt.homes()[path]
	if h.DiskID != disk || h.PreferredID != preferred || h.Reason != reason {
		pt.t.Fatalf("%s: on %d preferring %d (%s), want on %d preferring %d (%s)", path, h.DiskID, h.PreferredID, h.Reason, disk, preferred, reason)
	}
}

// The planner with two disks: new streams go to the disk with room; when
// it goes offline they move to the other, keeping their preference, and
// the configuration follows; when it is back for two minutes they move
// back, lo before hi (section 3).
func TestPlannerTwoDisks(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt := newPlanTest(t, a, b)
	// Disk 1 is full: 6 GiB free of 100, with a 5 GiB reserve and a 1 GiB
	// margin.
	pt.space(a, 100<<30, 6<<30)
	pt.probe(10 * time.Second)

	pt.d.UseMedia(context.Background(), pt.media)
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		pt.homeIs(p, b.ID, b.ID, MoveNew)
	}
	if got := pt.media.last(); len(got) != 3 || got["cam1_hi"] != b.Path || got["cam2_hi"] != b.Path {
		t.Fatalf("homes told = %v, want every stream on %s", got, b.Path)
	}
	st := pt.d.PlanStatus()
	if !st.Planning || len(st.NoHome) != 0 || st.PoolFull {
		t.Errorf("status %+v", st)
	}
	ds := pt.status(b.ID)
	if !ds.Takes || ds.Streams != 3 || ds.Cameras != 2 || ds.Load <= 0 {
		t.Errorf("Disk 2 status %+v", ds)
	}

	// Disk 2 goes offline: its streams record on Disk 1, which has room
	// again, for now.
	pt.space(a, 1<<40, 800<<30)
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.stateIs(b.ID, DiskOffline, ReasonMissingFolder)
	pt.pass(0)
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		pt.homeIs(p, a.ID, b.ID, MoveOffline)
	}
	if got := pt.media.last(); got["cam1_lo"] != a.Path {
		t.Fatalf("homes told = %v", got)
	}
	if pt.logs.count(`cam1_hi moves from \"Disk 2\" to \"Disk 1\": \"Disk 2\" is not connected`) != 1 {
		t.Errorf("log:\n%s", pt.logs.b.String())
	}
	if ds := pt.status(b.ID); ds.Away != 2 || ds.Stopped != 0 {
		t.Errorf("Disk 2 status %+v, want its 2 cameras away", ds)
	}

	// Back: three good probes, then two minutes.
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.missing = false })
	for range goodProbes {
		pt.probe(10 * time.Second)
	}
	pt.stateIs(b.ID, DiskOK, "")
	pt.pass(time.Minute)
	pt.homeIs("cam1_lo", a.ID, b.ID, MoveOffline)
	pt.pass(time.Minute)
	pt.homeIs("cam1_lo", b.ID, b.ID, MoveBack)
	pt.homeIs("cam2_hi", b.ID, b.ID, MoveBack)
	pt.homeIs("cam1_hi", a.ID, b.ID, MoveOffline) // the pair rule: lo first
	pt.pass(pairWait)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveBack)
	if got := pt.media.last(); got["cam1_hi"] != b.Path {
		t.Fatalf("homes told = %v", got)
	}

	// The same snapshot moves nothing.
	n := len(pt.media.homes)
	pt.pass(time.Minute)
	if len(pt.media.homes) != n+1 || !maps.Equal(pt.media.last(), pt.media.homes[n-1]) {
		t.Errorf("homes changed: %v", pt.media.last())
	}
}

// With only the first disk, every stream records there; when it goes
// offline nothing can take them, so the configuration records nothing,
// and they come back to it when it does.
func TestPlannerOneDisk(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.d.UseMedia(context.Background(), pt.media)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.pass(0)
	pt.homeIs("cam1_hi", 0, a.ID, MoveOffline)
	if got := pt.media.last(); len(got) != 0 || got == nil {
		t.Errorf("homes told = %v, want none (and not nil, which records as before disks)", got)
	}
	if st := pt.d.PlanStatus(); len(st.NoHome) != 3 {
		t.Errorf("status %+v", st)
	}
	if ds := pt.status(a.ID); ds.Stopped != 2 {
		t.Errorf("status %+v", ds)
	}
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.missing = false })
	for range goodProbes {
		pt.probe(10 * time.Second)
	}
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
	if got := pt.media.last(); got["cam1_hi"] != a.Path {
		t.Errorf("homes told = %v", got)
	}
}

// A disk that is slow to answer one probe (an fsync over 5 seconds on a
// busy disk or a NAS) is not answering, but while no other disk can take
// its streams they keep recording on it: MediaMTX may well be writing
// through it, and telling it not to would only lose video.
func TestPlannerKeepsStreamsOnASlowDisk(t *testing.T) {
	short := probeWait
	probeWait = 100 * time.Millisecond
	t.Cleanup(func() { probeWait = short })
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.d.UseMedia(context.Background(), pt.media)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)

	release := make(chan struct{})
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.hang = release })
	pt.probe(10 * time.Second)
	pt.stateIs(a.ID, DiskError, ReasonNotAnswering)
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.hang = nil })
	close(release)
	pt.pass(0)
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		pt.homeIs(p, a.ID, a.ID, MoveNew)
	}
	if got := pt.media.last(); len(got) != 3 || got["cam1_hi"] != a.Path {
		t.Errorf("homes told = %v, want every stream still on %s", got, a.Path)
	}
	if st := pt.d.PlanStatus(); len(st.NoHome) != 0 {
		t.Errorf("status %+v, want every stream homed", st)
	}
	if ds := pt.status(a.ID); ds.Streams != 3 || ds.Stopped != 0 {
		t.Errorf("status %+v", ds)
	}
}

// A folder in use that is no listed disk (disk 0) records every stream
// there, as before recording disks: the planner tells the manager nil.
func TestPlannerOffWithoutADiskInUse(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	other := t.TempDir()
	pt.inUseDir = other
	pt.fs.add(other, nil)
	pt.start()
	pt.d.now = pt.now
	pt.d.plan.cameras = func(context.Context) ([]store.Camera, error) { return cams()[:2], nil }
	pt.d.UseMedia(context.Background(), pt.media)
	if len(pt.media.homes) != 1 || pt.media.homes[0] != nil {
		t.Errorf("homes told = %v, want nil", pt.media.homes)
	}
	if st := pt.d.PlanStatus(); st.Planning {
		t.Errorf("status %+v", st)
	}
	if len(pt.homes()) != 0 {
		t.Errorf("homes saved: %v", pt.homes())
	}
}

// Recorder errors (section 4.3): three for a stream within a minute while
// its disk passes its probe move the stream, keeping its preference; two
// streams of one disk marked within five minutes bar the disk for an hour.
func TestPlannerRecorderErrors(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt := newPlanTest(t, a, b)
	pt.space(a, 1<<40, 200<<30)
	pt.probe(10 * time.Second)
	pt.d.UseMedia(context.Background(), pt.media)
	// By Score: the hi streams on Disk 2, which has more room, and cam1_lo
	// on Disk 1, which has more time left for it.
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	pt.homeIs("cam2_hi", b.ID, b.ID, MoveNew)
	pt.homeIs("cam1_lo", a.ID, a.ID, MoveNew)

	// Each error probes the disk at once.
	before := pt.probes(b)
	pt.advance(10 * time.Second)
	pt.d.RecorderError("cam1_hi", "open /x: permission denied")
	waitFor(t, func() bool { return pt.probes(b) > before })
	pt.advance(10 * time.Second)
	pt.d.RecorderError("cam1_hi", "open /x: permission denied")
	pt.pass(0)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	pt.advance(10 * time.Second)
	pt.d.RecorderError("cam1_hi", "open /x: permission denied")
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, b.ID, MoveWriteError)
	pt.homeIs("cam2_hi", b.ID, b.ID, MoveNew)
	if ds := pt.status(b.ID); ds.State != DiskOK {
		t.Errorf("one stream marked: Disk 2 %+v", ds)
	}

	// A second stream of the disk: it is barred.
	for range errCount {
		pt.advance(time.Second)
		pt.d.RecorderError("cam2_hi", "write /x/cam2_hi/2026-12-15_10-00-00-000000Z.mp4: input/output error")
	}
	ds := pt.status(b.ID)
	if ds.State != DiskError || ds.Reason != ReasonWriteErrors || !ds.BarredUntil.Equal(pt.at.Add(barFor)) || ds.Takes {
		t.Fatalf("Disk 2 %+v, want barred for an hour", ds)
	}
	pt.pass(0)
	pt.homeIs("cam2_hi", a.ID, b.ID, MoveWriteError)

	// An hour on, it takes recordings again and they go back.
	pt.advance(barFor)
	pt.probe(0)
	pt.pass(0)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveBack)
	pt.homeIs("cam2_hi", b.ID, b.ID, MoveBack)
}

// An install upgraded with every stream on Disk 1 (EnsureFirstDisk), whose
// -recordings folder then changed: the folder in use is Disk 2 (a flag
// disk), and Disk 1, the old folder, is retired. Every stream records into
// the folder in use, as it did before the planner, prefers it, and the
// guard no longer runs on the old folder, which holds no stream's home.
func TestPlannerRecordingsFolderChangedAfterTheUpgrade(t *testing.T) {
	old := &store.RecordingDisk{Origin: store.DiskFirst}
	inUse := &store.RecordingDisk{Origin: store.DiskFlag}
	pt := newPlanTest(t, old, inUse)
	pt.inUseDir = inUse.Path
	pt.start()
	pt.d.now = pt.now
	pt.d.log = slog.New(slog.NewTextHandler(pt.logs, nil))
	pt.d.plan.cameras = func(context.Context) ([]store.Camera, error) { return cams()[:2], nil }
	pt.d.plan.ctx = t.Context()
	var homes []store.StreamHome
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		homes = append(homes, store.StreamHome{Path: p, DiskID: old.ID, PreferredID: old.ID, Since: pt.now(), FirstHomed: pt.now(), Reason: MoveNew})
	}
	if err := pt.s.SetStreamHomes(context.Background(), homes); err != nil {
		t.Fatal(err)
	}

	pt.d.UseMedia(context.Background(), pt.media)
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		pt.homeIs(p, inUse.ID, inUse.ID, MoveRetired)
		if got := pt.media.last()[p]; got != inUse.Path {
			t.Errorf("%s records into %s, want the folder in use %s", p, got, inUse.Path)
		}
	}
	if pt.logs.count(`cam1_hi moves from \"Disk 1\" to \"Disk 2\": \"Disk 1\" is no longer the recordings folder`) != 1 {
		t.Errorf("log:\n%s", pt.logs.b.String())
	}
	pt.d.mu.Lock()
	roots := pt.d.guardRootsLocked()
	pt.d.mu.Unlock()
	if _, ok := roots[old.ID]; ok || len(roots[inUse.ID]) != 1 {
		t.Errorf("guard roots %v, want only the folder in use's", roots)
	}
	if ds := pt.status(old.ID); ds.Takes || ds.Streams != 0 {
		t.Errorf("old disk %+v", ds)
	}

	// The next pass moves nothing.
	n := len(pt.media.homes)
	pt.pass(time.Minute)
	pt.homeIs("cam1_hi", inUse.ID, inUse.ID, MoveRetired)
	if len(pt.media.homes) != n+1 || !maps.Equal(pt.media.last(), pt.media.homes[n-1]) {
		t.Errorf("homes changed: %v", pt.media.last())
	}

	// With the folder in use not connected, nothing goes back to the old
	// folder: the streams have no home.
	pt.fs.set(inUse.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.pass(0)
	pt.homeIs("cam1_hi", 0, inUse.ID, MoveOffline)
}

// With one disk, a stream MediaMTX keeps failing to write, and a disk
// barred for it, have nowhere else to go: the log says they stay rather
// than move.
func TestPlannerRecorderErrorsOnTheOnlyDisk(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.d.UseMedia(context.Background(), pt.media)
	for _, path := range []string{"cam1_hi", "cam2_hi"} {
		for range errCount {
			pt.advance(time.Second)
			pt.d.RecorderError(path, "open "+filepath.Join(a.Path, path, "x.mp4")+": operation not permitted")
		}
	}
	if ds := pt.status(a.ID); ds.Reason != ReasonWriteErrors {
		t.Fatalf("disk %+v, want it barred", ds)
	}
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
	pt.homeIs("cam2_hi", a.ID, a.ID, MoveNew)
	logs := pt.logs.b.String()
	if pt.logs.count("moves to another disk") != 0 || pt.logs.count("takes no new recordings") != 0 ||
		pt.logs.count("no other disk can take it, so it keeps recording there") != 2 ||
		pt.logs.count("no other disk can take its recordings, so they stay on it") != 1 {
		t.Errorf("log:\n%s", logs)
	}
}

// A write MediaMTX could not make for want of space or quota says the
// disk is full, not that it fails: the disk is full for a minute, as when
// the probe's write is refused, and neither the stream is marked nor the
// disk barred.
func TestPlannerRecorderErrorsForWantOfSpace(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.d.UseMedia(context.Background(), pt.media)
	for _, c := range []struct{ path, msg, reason string }{
		{"cam1_hi", "write " + filepath.Join(a.Path, "cam1_hi", "x.mp4") + ": no space left on device", ReasonNoSpace},
		{"cam2_hi", "write " + filepath.Join(a.Path, "cam2_hi", "x.mp4") + ": disk quota exceeded", ReasonQuota},
		{"cam1_lo", `open C:\video\cam1_lo\x.mp4: There is not enough space on the disk.`, ReasonNoSpace},
	} {
		for range 2 * errCount {
			pt.advance(time.Second)
			pt.d.RecorderError(c.path, c.msg)
		}
		if ds := pt.status(a.ID); ds.State != DiskFull || ds.Reason != c.reason || !ds.BarredUntil.IsZero() {
			t.Errorf("%s: disk %+v, want it full (%s) and not barred", c.msg, ds, c.reason)
		}
	}
	pt.d.mu.Lock()
	marked := len(pt.d.plan.writeErr) + len(pt.d.plan.marks[a.ID])
	pt.d.mu.Unlock()
	if marked != 0 {
		t.Errorf("%d marks for want of space", marked)
	}
	pt.advance(fullFor + time.Second)
	pt.probe(0)
	if ds := pt.status(a.ID); ds.State != DiskOK {
		t.Errorf("a minute on, with room: %+v", ds)
	}
}

// MediaMTX's recorder logs a camera's or codec's faults as errors too,
// and restarts every 2 seconds after each: they say nothing about the
// disk, so they neither mark the stream nor bar the disk, nor probe it.
func TestPlannerRecorderErrorsOfTheCamera(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.d.UseMedia(context.Background(), pt.media)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
	before := pt.probes(a)
	for range 3 * errCount {
		pt.advance(3 * time.Second)
		for _, path := range []string{"cam1_hi", "cam1_lo"} {
			pt.d.RecorderError(path, "unable to extract DTS: too many reordered frames")
			pt.d.RecorderError(path, "MPEG-4 Video streams with B-frames are not supported (yet)")
			pt.d.RecorderError(path, "reached maximum part size")
		}
	}
	pt.pass(0)
	if ds := pt.status(a.ID); ds.State != DiskOK || !ds.BarredUntil.IsZero() {
		t.Fatalf("disk %+v, want it ok and not barred", ds)
	}
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
	if n := pt.probes(a); n != before {
		t.Errorf("probed %d times for the camera's faults", n-before)
	}
	pt.d.mu.Lock()
	marked := len(pt.d.plan.writeErr) + len(pt.d.plan.errs)
	pt.d.mu.Unlock()
	if marked != 0 {
		t.Errorf("%d streams noted", marked)
	}
}

// A stream marked for write errors that no other disk can take stays,
// and once it writes again after the mark it is no longer marked.
func TestPlannerWriteErrorClearsWhenItWritesAgain(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.ready = map[string]bool{"cam1_hi": true}
	pt.d.UseMedia(context.Background(), pt.media)
	pt.fresh(0) // it should record from now
	for range errCount {
		pt.advance(time.Second)
		pt.d.RecorderError("cam1_hi", "open "+filepath.Join(a.Path, "cam1_hi", "x.mp4")+": permission denied")
	}
	marked := pt.now()
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew) // nowhere else to go
	pt.d.mu.Lock()
	_, ok := pt.d.plan.writeErr["cam1_hi"]
	pt.d.mu.Unlock()
	if !ok {
		t.Fatal("cam1_hi not marked")
	}
	// Its newest file changed within the minute, but before the mark:
	// still marked.
	pt.segment(a, "cam1_hi", marked.Add(-time.Minute), marked.Add(-time.Second))
	pt.fresh(freshLimit - 2*time.Second)
	if nr := pt.notRecording(); len(nr) != 0 {
		t.Fatalf("not recording: %v", nr)
	}
	pt.d.mu.Lock()
	_, ok = pt.d.plan.writeErr["cam1_hi"]
	pt.d.mu.Unlock()
	if !ok {
		t.Fatal("cam1_hi no longer marked, though it has not written since")
	}
	pt.segment(a, "cam1_hi", pt.now(), pt.now())
	pt.fresh(time.Second)
	pt.d.mu.Lock()
	_, ok = pt.d.plan.writeErr["cam1_hi"]
	pt.d.mu.Unlock()
	if ok {
		t.Fatal("cam1_hi still marked after it wrote again")
	}
}
