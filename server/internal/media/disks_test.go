package media

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeDisk is one folder as fakeDiskFS shows it.
type fakeDisk struct {
	missing   bool
	link      bool
	marker    *Marker // nil: no marker file
	markerErr error
	space     volumeSpace
	spaceErr  error
	probeErr  error
	// hang makes every call wait until it is closed.
	hang    chan struct{}
	writes  int
	made    bool
	probes  int
	entered chan struct{}
}

// fakeDiskFS is the disk probes' file system in tests.
type fakeDiskFS struct {
	mu    sync.Mutex
	disks map[string]*fakeDisk
}

func newFakeDiskFS() *fakeDiskFS { return &fakeDiskFS{disks: map[string]*fakeDisk{}} }

// add shows a working folder at dir, with marker m (nil for none), on a
// roomy disk.
func (f *fakeDiskFS) add(dir string, m *Marker) *fakeDisk {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := &fakeDisk{marker: m, space: volumeSpace{Total: 1 << 40, Free: 1 << 39}}
	f.disks[dir] = d
	return d
}

// disk is the folder at name, or the folder name's file is in.
func (f *fakeDiskFS) disk(name string) (*fakeDisk, bool) {
	f.mu.Lock()
	d, ok := f.disks[name]
	if !ok {
		d, ok = f.disks[filepath.Dir(name)]
	}
	var hang, entered chan struct{}
	if ok {
		hang, entered = d.hang, d.entered
	}
	f.mu.Unlock()
	if hang != nil {
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		<-hang
	}
	return d, ok
}

// set changes a folder while no probe reads it.
func (f *fakeDiskFS) set(dir string, change func(d *fakeDisk)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.disks[dir])
}

type fakeInfo struct {
	name string
	mode fs.FileMode
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return 0 }
func (i fakeInfo) Mode() fs.FileMode  { return i.mode }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.mode.IsDir() }
func (i fakeInfo) Sys() any           { return nil }

func notExist(name string) error { return &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist} }

func (f *fakeDiskFS) Lstat(name string) (fs.FileInfo, error) {
	d, ok := f.disk(name)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !ok || d.missing:
		return nil, notExist(name)
	case d.link:
		return fakeInfo{name, fs.ModeSymlink}, nil
	}
	return fakeInfo{name, fs.ModeDir}, nil
}

func (f *fakeDiskFS) Stat(name string) (fs.FileInfo, error) {
	d, ok := f.disk(name)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !ok || d.missing:
		return nil, notExist(name)
	case filepath.Base(name) == RecordingsMarker:
		if d.marker == nil {
			return nil, notExist(name)
		}
		return fakeInfo{name, 0}, nil
	}
	return fakeInfo{name, fs.ModeDir}, nil
}

func (f *fakeDiskFS) MkdirAll(dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.disks[dir]
	if !ok {
		d = &fakeDisk{space: volumeSpace{Total: 1 << 40, Free: 1 << 39}}
		f.disks[dir] = d
	}
	d.missing, d.made = false, true
	return nil
}

func (f *fakeDiskFS) ReadMarker(dir string) (Marker, error) {
	d, ok := f.disk(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !ok || d.missing:
		return Marker{}, notExist(dir)
	case d.markerErr != nil && errors.Is(d.markerErr, ErrBadMarker) && d.marker != nil:
		// The good lines of a marker with one the server did not write.
		return *d.marker, d.markerErr
	case d.markerErr != nil:
		return Marker{}, d.markerErr
	case d.marker == nil:
		return Marker{}, notExist(filepath.Join(dir, RecordingsMarker))
	}
	return *d.marker, nil
}

func (f *fakeDiskFS) WriteMarker(dir string, m Marker) error {
	d, ok := f.disk(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !ok || d.missing {
		return notExist(dir)
	}
	d.marker = &m
	d.writes++
	return nil
}

func (f *fakeDiskFS) Space(dir string) (volumeSpace, error) {
	d, ok := f.disk(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !ok || d.missing {
		return volumeSpace{}, notExist(dir)
	}
	return d.space, d.spaceErr
}

func (f *fakeDiskFS) WriteProbe(dir string) error {
	d, ok := f.disk(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !ok || d.missing {
		return notExist(dir)
	}
	d.probes++
	return d.probeErr
}

// diskTest is a disk list on a fake file system, with a clock the test
// moves.
type diskTest struct {
	t    *testing.T
	s    *store.Store
	fs   *fakeDiskFS
	d    *Disks
	data string
	// inUseDir is the folder the server records into.
	inUseDir string
	at       time.Time
	// down is what the media manager was last told.
	down []time.Time
}

func newDiskTest(t *testing.T, disks ...*store.RecordingDisk) *diskTest {
	t.Helper()
	dt := &diskTest{t: t, s: openStore(t), fs: newFakeDiskFS(), data: t.TempDir(), at: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	for _, d := range disks {
		if err := dt.s.AddRecordingDisk(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	return dt
}

// start builds the disk list on the fake file system and probes it once.
func (dt *diskTest) start() {
	dt.t.Helper()
	d, err := NewDisks(context.Background(), DisksConfig{Store: dt.s, DataDir: dt.data, InUse: dt.inUseDir, ServerID: thisServer, Log: quiet()})
	if err != nil {
		dt.t.Fatal(err)
	}
	d.fs, d.now = dt.fs, func() time.Time { return dt.at }
	dt.d = d
	d.OnRecordingsDown(func(since time.Time) { dt.down = append(dt.down, since) })
	dt.probe(0)
}

// probe moves the clock on by after and runs a round of probes.
func (dt *diskTest) probe(after time.Duration) {
	dt.at = dt.at.Add(after)
	dt.d.probeRound(context.Background())
}

func (dt *diskTest) status(id int64) DiskStatus {
	dt.t.Helper()
	for _, s := range dt.d.DiskStatuses() {
		if s.ID == id {
			return s
		}
	}
	dt.t.Fatalf("no disk %d in %+v", id, dt.d.DiskStatuses())
	return DiskStatus{}
}

func (dt *diskTest) stateIs(id int64, state, reason string) {
	dt.t.Helper()
	if s := dt.status(id); s.State != state || s.Reason != reason {
		dt.t.Fatalf("disk %d is %s/%s (%s), want %s/%s", id, s.State, s.Reason, s.Detail, state, reason)
	}
}

func marker(disk string) *Marker { return &Marker{Server: thisServer, Disk: disk} }

// Each failure a probe can meet gives the state and reason section 4.1
// of the design names, from the first failing probe.
func TestDiskProbeStates(t *testing.T) {
	short := probeWait
	probeWait = 200 * time.Millisecond
	t.Cleanup(func() { probeWait = short })
	cases := []struct {
		name          string
		origin        string
		change        func(d *fakeDisk)
		state, reason string
	}{
		{"works", store.DiskApp, func(d *fakeDisk) {}, DiskOK, ""},
		{"folder gone", store.DiskApp, func(d *fakeDisk) { d.missing = true }, DiskOffline, ReasonMissingFolder},
		{"marker gone", store.DiskApp, func(d *fakeDisk) { d.marker = nil }, DiskOffline, ReasonMissingMarker},
		{"another disk", store.DiskApp, func(d *fakeDisk) { d.marker = marker("00000000000000ff") }, DiskOffline, ReasonWrongDisk},
		// Markers with a line the server did not write: their good lines
		// still count.
		{"marker not ours", store.DiskApp, func(d *fakeDisk) { d.marker, d.markerErr = &Marker{}, ErrBadMarker }, DiskOffline, ReasonWrongDisk},
		{"own marker with a server line not ours", store.DiskApp, func(d *fakeDisk) { d.markerErr = ErrBadMarker }, DiskOK, ""},
		{"another disk's marker with a server line not ours", store.DiskFirst, func(d *fakeDisk) {
			d.marker, d.markerErr = &Marker{Disk: "00000000000000ff"}, ErrBadMarker
		}, DiskOffline, ReasonWrongDisk},
		// Before recording disks, any marker would do for the folder an
		// earlier version recorded into.
		{"first disk's marker with lines not ours", store.DiskFirst, func(d *fakeDisk) { d.marker, d.markerErr = &Marker{}, ErrBadMarker }, DiskOK, ""},
		{"-recordings disk's marker with lines not ours", store.DiskFlag, func(d *fakeDisk) {
			d.marker, d.markerErr = &Marker{Server: otherServer}, ErrBadMarker
		}, DiskOK, ""},
		{"marker unreadable", store.DiskApp, func(d *fakeDisk) {
			d.markerErr = &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}
		}, DiskNoAccess, ReasonNoAccess},
		{"mounted read-only", store.DiskApp, func(d *fakeDisk) { d.space.ReadOnly = true }, DiskError, ReasonReadOnly},
		{"no write access", store.DiskApp, func(d *fakeDisk) {
			d.probeErr = &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}
		}, DiskNoAccess, ReasonNoAccess},
		{"other write error", store.DiskApp, func(d *fakeDisk) { d.probeErr = errors.New("weird") }, DiskError, ReasonIOError},
		{"space unreadable", store.DiskApp, func(d *fakeDisk) { d.spaceErr = errors.New("weird") }, DiskError, ReasonIOError},
		{"hangs", store.DiskApp, func(d *fakeDisk) { d.hang = make(chan struct{}) }, DiskError, ReasonNotAnswering},
		{"a link", store.DiskApp, func(d *fakeDisk) { d.link = true }, DiskError, ReasonLink},
		// The folder an earlier version recorded into may be a link.
		{"a link to the first disk", store.DiskFirst, func(d *fakeDisk) { d.link = true }, DiskOK, ""},
		// A marker an administrator wrote, which the server can't read,
		// did for the folder an earlier version recorded into.
		{"first disk's marker unreadable", store.DiskFirst, func(d *fakeDisk) {
			d.markerErr = &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}
		}, DiskOK, ""},
		{"nearly full", store.DiskApp, func(d *fakeDisk) { d.space = volumeSpace{Total: 1 << 40, Free: 10 << 30} }, DiskFull, ReasonFull},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "video")
			disk := &store.RecordingDisk{Path: dir, Origin: c.origin}
			dt := newDiskTest(t, disk)
			fd := dt.fs.add(dir, marker(disk.UID))
			c.change(fd)
			dt.start()
			if fd.hang != nil {
				close(fd.hang)
			}
			dt.stateIs(disk.ID, c.state, c.reason)
			if errors.Is(fd.markerErr, ErrBadMarker) && fd.writes != 0 {
				t.Error("a marker with lines the server did not write was rewritten")
			}
			s := dt.status(disk.ID)
			if s.Writable() != !bad(c.state) || s.Readable() != (c.state != DiskOffline && c.reason != ReasonNotAnswering) {
				t.Errorf("writable %t, readable %t", s.Writable(), s.Readable())
			}
		})
	}
}

// A disk that fails is bad at once, and good again only after three
// probes in a row pass; since when it was bad is saved, and the media
// manager is told. Three drop-outs within an hour make it unstable.
func TestDiskRecoversAfterThreeGoodProbes(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "video")
	disk := &store.RecordingDisk{Path: dir, Origin: store.DiskFlag}
	dt := newDiskTest(t, disk)
	dt.inUseDir = dir
	fd := dt.fs.add(dir, marker(disk.UID))
	dt.start()
	dt.stateIs(disk.ID, DiskOK, "")
	if s := dt.status(disk.ID); !s.InUse || !s.SpaceKnown || s.Total != 1<<40 || len(dt.down) != 1 || !dt.down[0].IsZero() {
		t.Fatalf("status %+v, told %v", s, dt.down)
	}

	dropOut := func() time.Time {
		t.Helper()
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
		dt.probe(10 * time.Second)
		dt.stateIs(disk.ID, DiskOffline, ReasonMissingFolder)
		return dt.at
	}
	comeBack := func() {
		t.Helper()
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = false })
		for range 2 {
			dt.probe(10 * time.Second)
			dt.stateIs(disk.ID, DiskOffline, ReasonMissingFolder)
		}
		dt.probe(10 * time.Second)
		dt.stateIs(disk.ID, DiskOK, "")
	}

	lost := dropOut()
	s := dt.status(disk.ID)
	if !s.OfflineSince.Equal(lost) || !s.Since.Equal(lost) || s.SpaceKnown || s.Unstable || s.DropOuts != 1 {
		t.Fatalf("offline %+v", s)
	}
	if len(dt.down) != 2 || !dt.down[1].Equal(lost) {
		t.Errorf("the media manager was told %v", dt.down)
	}
	if row, _ := dt.s.RecordingDisk(ctx, disk.ID); row.OfflineSince == nil || !row.OfflineSince.Equal(lost) {
		t.Errorf("saved %+v", row.OfflineSince)
	}
	// Still bad while it fails, with the same since.
	dt.probe(10 * time.Second)
	if s := dt.status(disk.ID); !s.OfflineSince.Equal(lost) || len(dt.down) != 2 {
		t.Errorf("failing on %+v, told %v", s, dt.down)
	}
	comeBack()
	if s := dt.status(disk.ID); !s.OfflineSince.IsZero() || len(dt.down) != 3 || !dt.down[2].IsZero() {
		t.Errorf("back %+v, told %v", s, dt.down)
	}
	if row, _ := dt.s.RecordingDisk(ctx, disk.ID); row.OfflineSince != nil {
		t.Errorf("still saved offline: %+v", row.OfflineSince)
	}
	if fd.made {
		t.Error("the missing folder was made")
	}

	dropOut()
	comeBack()
	if dt.status(disk.ID).Unstable {
		t.Fatal("unstable after two drop-outs")
	}
	last := dropOut()
	if s := dt.status(disk.ID); !s.Unstable || s.DropOuts != 3 || !s.UnstableUntil.Equal(last.Add(time.Hour)) {
		t.Fatalf("after three drop-outs %+v", s)
	}
	comeBack()
	if !dt.status(disk.ID).Unstable {
		t.Error("stable again at once")
	}
	dt.probe(time.Hour)
	if s := dt.status(disk.ID); s.Unstable || s.DropOuts != 0 {
		t.Errorf("an hour after the last drop-out %+v", s)
	}

	// A restart while it is not connected keeps since when.
	dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
	dt.probe(10 * time.Second)
	gone := dt.at
	dt.start()
	if s := dt.status(disk.ID); s.State != DiskOffline || !s.OfflineSince.Equal(gone) || !s.Since.Equal(gone) {
		t.Errorf("after a restart %+v, gone at %v", s, gone)
	}
	// Once back, the first probe after a restart decides at once.
	dt.fs.set(dir, func(d *fakeDisk) { d.missing = false })
	dt.start()
	dt.stateIs(disk.ID, DiskOK, "")
}

// A disk is unstable from its third drop-out within an hour until an
// hour after its last one, even when the first of the three is more than
// an hour old by then; one more drop-out while it is unstable keeps it so
// for an hour after that one (section 4.1).
func TestDiskUnstableUntilAnHourAfterTheLastDropOut(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "video")
	disk := &store.RecordingDisk{Path: dir, Origin: store.DiskFlag}
	dt := newDiskTest(t, disk)
	dt.inUseDir = dir
	dt.fs.add(dir, marker(disk.UID))
	dt.start()
	start := dt.at
	// dropOutAt drops the disk out at start+at and brings it back.
	dropOutAt := func(at time.Duration) time.Time {
		t.Helper()
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
		dt.probe(start.Add(at).Sub(dt.at))
		dt.stateIs(disk.ID, DiskOffline, ReasonMissingFolder)
		lost := dt.at
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = false })
		for range goodProbes {
			dt.probe(10 * time.Second)
		}
		dt.stateIs(disk.ID, DiskOK, "")
		return lost
	}
	at := func(after time.Duration) DiskStatus {
		t.Helper()
		dt.probe(start.Add(after).Sub(dt.at))
		return dt.status(disk.ID)
	}
	dropOutAt(0)
	dropOutAt(50 * time.Minute)
	if s := at(54 * time.Minute); s.Unstable || s.DropOuts != 2 {
		t.Fatalf("after two drop-outs %+v", s)
	}
	last := dropOutAt(55 * time.Minute)
	if s := at(56 * time.Minute); !s.Unstable || s.DropOuts != 3 || !s.UnstableUntil.Equal(last.Add(time.Hour)) {
		t.Fatalf("after three drop-outs %+v", s)
	}
	// The first drop-out is more than an hour old, the last 7 minutes.
	if s := at(62 * time.Minute); !s.Unstable || s.DropOuts != 2 || !s.UnstableUntil.Equal(last.Add(time.Hour)) {
		t.Errorf("an hour after the first drop-out %+v", s)
	}
	if s := at(116 * time.Minute); s.Unstable || s.DropOuts != 0 {
		t.Errorf("an hour after the last drop-out %+v", s)
	}

	// Unstable again, then one more drop-out, the only one in its hour
	// a little later: an hour after that one.
	dropOutAt(120 * time.Minute)
	dropOutAt(125 * time.Minute)
	dropOutAt(130 * time.Minute)
	if s := at(131 * time.Minute); !s.Unstable {
		t.Fatalf("after three more drop-outs %+v", s)
	}
	again := dropOutAt(185 * time.Minute)
	if s := at(195 * time.Minute); !s.Unstable || s.DropOuts != 1 || !s.UnstableUntil.Equal(again.Add(time.Hour)) {
		t.Errorf("a drop-out while unstable %+v", s)
	}
	if s := at(246 * time.Minute); s.Unstable {
		t.Errorf("an hour after it %+v", s)
	}
}

// A disk's drop-outs, and its being unstable, are kept across a restart
// (of the server, or a crash the flaky disk caused): drop-outs before and
// after one count together, and an unstable disk stays unstable, even
// while it is still not connected at the start.
func TestDiskDropOutsKeptAcrossARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "video")
	disk := &store.RecordingDisk{Path: dir, Origin: store.DiskFlag}
	dt := newDiskTest(t, disk)
	dt.inUseDir = dir
	dt.fs.add(dir, marker(disk.UID))
	dt.start()
	dropOut := func() time.Time {
		t.Helper()
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
		dt.probe(time.Minute)
		lost := dt.at
		dt.fs.set(dir, func(d *fakeDisk) { d.missing = false })
		for range goodProbes {
			dt.probe(10 * time.Second)
		}
		return lost
	}
	restart := func() {
		t.Helper()
		at := dt.at
		dt.start()
		dt.at = at
	}
	dropOut()
	restart()
	dropOut()
	restart()
	last := dropOut()
	if s := dt.status(disk.ID); !s.Unstable || s.DropOuts != 3 || !s.UnstableUntil.Equal(last.Add(dropWindow)) {
		t.Fatalf("three drop-outs with two restarts between: %+v", s)
	}
	// Stopped, the disk gone meanwhile, started again: still unstable.
	dt.fs.set(dir, func(d *fakeDisk) { d.missing = true })
	dt.at = dt.at.Add(5 * time.Minute)
	restart()
	dt.stateIs(disk.ID, DiskOffline, ReasonMissingFolder)
	if s := dt.status(disk.ID); !s.Unstable || s.DropOuts != 3 || !s.UnstableUntil.Equal(last.Add(dropWindow)) {
		t.Errorf("after a restart while not connected: %+v", s)
	}
	// An hour after the last drop-out, it is not.
	dt.fs.set(dir, func(d *fakeDisk) { d.missing = false })
	restart()
	dt.at = last.Add(dropWindow + time.Second)
	if s := dt.status(disk.ID); s.Unstable || s.DropOuts != 0 {
		t.Errorf("an hour on: %+v", s)
	}
}

// A disk that stops answering is not answering after probeWait; no other
// probe of it starts until the stuck one returns, so at most one
// goroutine is left on it.
func TestDiskNotAnswering(t *testing.T) {
	short := probeWait
	probeWait = 100 * time.Millisecond
	t.Cleanup(func() { probeWait = short })
	dir := filepath.Join(t.TempDir(), "video")
	disk := &store.RecordingDisk{Path: dir, Origin: store.DiskApp}
	dt := newDiskTest(t, disk)
	dt.fs.add(dir, marker(disk.UID))
	dt.start()
	release, entered := make(chan struct{}), make(chan struct{}, 10)
	dt.fs.set(dir, func(d *fakeDisk) { d.hang, d.entered = release, entered })
	dt.probe(10 * time.Second)
	dt.stateIs(disk.ID, DiskError, ReasonNotAnswering)
	for range 3 {
		dt.probe(10 * time.Second)
	}
	if n := len(entered); n != 1 {
		t.Errorf("%d probes waited on the hung disk, want 1", n)
	}
	dt.stateIs(disk.ID, DiskError, ReasonNotAnswering)
	if dt.status(disk.ID).Readable() {
		t.Error("a disk that does not answer counts as readable")
	}
	dt.fs.set(dir, func(d *fakeDisk) { d.hang = nil })
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		dt.d.mu.Lock()
		busy := dt.d.watch[disk.ID].inFlight
		dt.d.mu.Unlock()
		if !busy || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for range 3 {
		dt.probe(10 * time.Second)
	}
	dt.stateIs(disk.ID, DiskOK, "")
}

// The marker of the first disk, or of a -recordings or setup disk,
// written before recording disks is taken and filled in; one with the
// disk's id from another server is taken over, and that server's id is
// kept first (section 6.1).
func TestDiskFillsAndAdoptsMarkers(t *testing.T) {
	ctx := context.Background()
	legacy := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "a"), Origin: store.DiskFirst}
	other := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "b"), Origin: store.DiskApp}
	app := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "c"), Origin: store.DiskApp}
	dt := newDiskTest(t, legacy, other, app)
	fa := dt.fs.add(legacy.Path, &Marker{})
	fb := dt.fs.add(other.Path, &Marker{Server: otherServer, Disk: other.UID})
	fc := dt.fs.add(app.Path, &Marker{}) // an app disk's marker always had ids
	dt.start()
	dt.stateIs(legacy.ID, DiskOK, "")
	dt.stateIs(other.ID, DiskOK, "")
	dt.stateIs(app.ID, DiskOffline, ReasonWrongDisk)
	if *fa.marker != (Marker{Server: thisServer, Disk: legacy.UID}) || *fb.marker != (Marker{Server: thisServer, Disk: other.UID}) || fc.writes != 0 {
		t.Errorf("markers %+v %+v %+v", fa.marker, fb.marker, fc.marker)
	}
	if l, _ := dt.s.AdoptedServers(ctx); len(l) != 1 || l[0] != otherServer {
		t.Errorf("adopted %v", l)
	}
	// Written once, not at every probe.
	dt.probe(10 * time.Second)
	if fa.writes != 1 || fb.writes != 1 {
		t.Errorf("written %d and %d times", fa.writes, fb.writes)
	}
	// Not before the disk takes writes.
	ro := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "d"), Origin: store.DiskFlag}
	dt2 := newDiskTest(t, ro)
	fd := dt2.fs.add(ro.Path, &Marker{})
	fd.space.ReadOnly = true
	dt2.start()
	dt2.stateIs(ro.ID, DiskError, ReasonReadOnly)
	if fd.writes != 0 {
		t.Error("a read-only disk's marker was written")
	}
}

// Two disks connected at each other's folder (two USB disks, or drive
// letters that changed places) swap folders in the disk list, which the
// audit log records, and both work at once. A folder with an unknown
// disk's marker is the wrong disk.
func TestDiskSwap(t *testing.T) {
	ctx := context.Background()
	a := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "a"), Origin: store.DiskApp}
	b := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "b"), Origin: store.DiskApp}
	dt := newDiskTest(t, a, b)
	dt.inUseDir = a.Path
	dt.fs.add(a.Path, marker(b.UID))
	dt.fs.add(b.Path, marker(a.UID))
	dt.start()
	dt.stateIs(a.ID, DiskOK, "")
	dt.stateIs(b.ID, DiskOK, "")
	ra, _ := dt.s.RecordingDisk(ctx, a.ID)
	rb, _ := dt.s.RecordingDisk(ctx, b.ID)
	if ra.Path != b.Path || rb.Path != a.Path {
		t.Fatalf("after the swap: %s %s", ra.Path, rb.Path)
	}
	if log, _ := dt.s.AuditLog(ctx, 5); len(log) != 1 || log[0].Action != "recording_disk.swap" {
		t.Errorf("audit %+v", log)
	}
	// The folder in use is now Disk 2, and it records there.
	if dt.d.InUse() != b.ID || !dt.status(b.ID).InUse || len(dt.down) == 0 || !dt.down[len(dt.down)-1].IsZero() {
		t.Errorf("in use %d, told %v", dt.d.InUse(), dt.down)
	}

	// One that holds a disk's marker that is not this one's other half
	// stays the wrong disk.
	c := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "c"), Origin: store.DiskApp}
	dt2 := newDiskTest(t, c)
	dt2.fs.add(c.Path, marker("00000000000000ff"))
	dt2.start()
	dt2.stateIs(c.ID, DiskOffline, ReasonWrongDisk)
	if s := dt2.status(c.ID); !strings.Contains(s.Detail, "different disk") {
		t.Errorf("detail %q", s.Detail)
	}
}

// "Use this folder as it is" gives a disk whose marker is missing or
// another's the folder as it is, and audits it; a folder that holds
// another listed disk's marker, or can't be found, is refused.
func TestDiskUseFound(t *testing.T) {
	ctx := context.Background()
	a := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "a"), Origin: store.DiskApp}
	b := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "b"), Origin: store.DiskApp}
	dt := newDiskTest(t, a, b)
	fa := dt.fs.add(a.Path, nil)
	fb := dt.fs.add(b.Path, marker(b.UID))
	dt.start()
	dt.stateIs(a.ID, DiskOffline, ReasonMissingMarker)
	if err := dt.d.UseFound(ctx, a.ID, "amy", "10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	dt.stateIs(a.ID, DiskOK, "")
	if *fa.marker != *marker(a.UID) {
		t.Errorf("marker %+v", fa.marker)
	}
	log, _ := dt.s.AuditLog(ctx, 5)
	if len(log) != 1 || log[0].Action != "recording_disk.use_found" || log[0].Actor != "amy" || log[0].IP != "10.0.0.5" {
		t.Errorf("audit %+v", log)
	}

	// Another server's marker: taken over.
	dt.fs.set(a.Path, func(d *fakeDisk) { d.marker = &Marker{Server: otherServer, Disk: "00000000000000ee"} })
	dt.probe(10 * time.Second)
	dt.stateIs(a.ID, DiskOffline, ReasonWrongDisk)
	if err := dt.d.UseFound(ctx, a.ID, "amy", ""); err != nil {
		t.Fatal(err)
	}
	dt.stateIs(a.ID, DiskOK, "")
	if l, _ := dt.s.AdoptedServers(ctx); len(l) != 1 || l[0] != otherServer {
		t.Errorf("adopted %v", l)
	}

	// Disk 2's own folder is not Disk 1's to take.
	dt.fs.set(a.Path, func(d *fakeDisk) { d.marker = marker(b.UID) })
	var belongs BelongsToError
	if err := dt.d.UseFound(ctx, a.ID, "amy", ""); !errors.As(err, &belongs) || belongs.DiskID != b.ID {
		t.Errorf("another disk's folder: %v", err)
	}
	dt.fs.set(a.Path, func(d *fakeDisk) { d.missing = true })
	if err := dt.d.UseFound(ctx, a.ID, "amy", ""); !errors.Is(err, ErrNotConnected) {
		t.Errorf("missing folder: %v", err)
	}
	if err := dt.d.UseFound(ctx, 99, "amy", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such disk: %v", err)
	}
	if fb.writes != 0 {
		t.Error("the other disk's marker was written")
	}
}

// On the real file system: the folder in use comes up as a working disk
// whether it became the first disk from the -recordings argument, the
// recordings-folder file or the data folder, with its marker filled in.
// The server never makes a folder of its own that is missing, only
// recordings in the data folder.
func TestDisksFromTheFirstDisk(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		fixed bool
		own   bool
	}{{"flag", true, true}, {"file", false, true}, {"data folder", false, false}} {
		t.Run(c.name, func(t *testing.T) {
			s := openStore(t)
			data := t.TempDir()
			in := RecordingsInUse{DataDir: data, Fixed: c.fixed, ServerID: thisServer}
			if c.own {
				in.Dir = filepath.Join(t.TempDir(), "video")
				if err := MarkRecordingsDir(in.Dir); err != nil {
					t.Fatal(err)
				}
			}
			id, err := StartRecordingDisks(ctx, s, in, twoCameras(), quiet())
			if err != nil || id != 1 {
				t.Fatal(id, err)
			}
			dir, _ := in.Folder()
			d, err := NewDisks(ctx, DisksConfig{Store: s, DataDir: data, InUse: dir, ServerID: thisServer, Log: quiet()})
			if err != nil {
				t.Fatal(err)
			}
			run, stop := context.WithCancel(ctx)
			t.Cleanup(stop)
			d.Start(run)
			st := d.DiskStatuses()
			if len(st) != 1 || st[0].ID != 1 || !st[0].InUse || !st[0].Writable() || !st[0].SpaceKnown || st[0].State == "" {
				t.Fatalf("statuses %+v", st)
			}
			row, _ := s.RecordingDisk(ctx, 1)
			if m, err := ReadMarker(dir); err != nil || m != (Marker{Server: thisServer, Disk: row.UID}) {
				t.Errorf("marker %+v %v", m, err)
			}
			if _, err := os.Stat(filepath.Join(dir, probeFile)); err == nil {
				t.Error("the probe's file was left behind")
			}
		})
	}

	// A -recordings folder that is missing is not made: the disk is not
	// connected.
	s := openStore(t)
	data, missing := t.TempDir(), filepath.Join(t.TempDir(), "video")
	in := RecordingsInUse{DataDir: data, Dir: missing, Fixed: true, ServerID: thisServer}
	if _, err := StartRecordingDisks(ctx, s, in, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	d, err := NewDisks(ctx, DisksConfig{Store: s, DataDir: data, InUse: missing, ServerID: thisServer, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	var told []time.Time
	d.OnRecordingsDown(func(since time.Time) { told = append(told, since) })
	d.probeRound(ctx)
	if st := d.DiskStatuses(); len(st) != 1 || st[0].State != DiskOffline || st[0].Reason != ReasonMissingFolder {
		t.Fatalf("statuses %+v", st)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the missing folder was made")
	}
	if len(told) != 2 || !told[0].IsZero() || told[1].IsZero() {
		t.Errorf("told %v", told)
	}
	// Recordings in the data folder are made again when they are gone.
	s2 := openStore(t)
	data2 := t.TempDir()
	if _, err := StartRecordingDisks(ctx, s2, RecordingsInUse{DataDir: data2, ServerID: thisServer}, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(data2, "recordings")
	if err := os.RemoveAll(rec); err != nil {
		t.Fatal(err)
	}
	d2, err := NewDisks(ctx, DisksConfig{Store: s2, DataDir: data2, InUse: rec, ServerID: thisServer, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	d2.Start(run)
	if st := d2.DiskStatuses(); len(st) != 1 || !st[0].Writable() {
		t.Errorf("statuses %+v", st)
	}
	row, _ := s2.RecordingDisk(ctx, 1)
	if m, err := ReadMarker(rec); err != nil || m != (Marker{Server: thisServer, Disk: row.UID}) {
		t.Errorf("marker %+v %v", m, err)
	}
}

// A folder in use that is not a recording disk is checked as before
// recording disks: its marker file is all it needs, and its problems
// carry no disk number.
func TestDisksFolderInUseThatIsNoDisk(t *testing.T) {
	other := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "a"), Origin: store.DiskFirst}
	dt := newDiskTest(t, other)
	dir := filepath.Join(t.TempDir(), "chosen")
	dt.inUseDir = dir
	dt.fs.add(other.Path, marker(other.UID))
	fd := dt.fs.add(dir, &Marker{Server: otherServer, Disk: "00000000000000ee"})
	dt.start()
	if dt.d.InUse() != 0 {
		t.Fatalf("in use %d", dt.d.InUse())
	}
	dt.stateIs(0, DiskOK, "")
	if s := dt.status(0); !s.InUse || s.Path != dir || fd.writes != 0 {
		t.Errorf("status %+v, marker written %d times", s, fd.writes)
	}
	if s := dt.status(other.ID); s.InUse {
		t.Error("the other disk is in use")
	}
	// A marker with lines the server did not write (a hand-written
	// "server: nas 1", a short disk id) is still a marker, left as it is.
	for _, m := range []Marker{{}, {Disk: "00000000000000ee"}} {
		dt.fs.set(dir, func(d *fakeDisk) { d.marker, d.markerErr = &m, ErrBadMarker })
		dt.probe(10 * time.Second)
		dt.stateIs(0, DiskOK, "")
		if fd.writes != 0 || len(dt.down) != 1 {
			t.Errorf("marker %+v: written %d times, told %v", m, fd.writes, dt.down)
		}
	}
	dt.fs.set(dir, func(d *fakeDisk) { d.marker, d.markerErr = nil, nil })
	dt.probe(10 * time.Second)
	dt.stateIs(0, DiskOffline, ReasonMissingMarker)
	if len(dt.down) != 2 || dt.down[1].IsZero() {
		t.Errorf("told %v", dt.down)
	}
}

// The recorded-video server finds a stream's recordings on every disk
// that may hold them, and is told which disks that may hold some can't
// be read now (section 10.7).
func TestDisksLookup(t *testing.T) {
	ctx := context.Background()
	a := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "a"), Origin: store.DiskFirst}
	b := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "b"), Origin: store.DiskApp}
	c := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "c"), Origin: store.DiskApp}
	dt := newDiskTest(t, a, b, c)
	dt.inUseDir = a.Path
	dt.fs.add(a.Path, marker(a.UID))
	dt.fs.add(b.Path, marker(b.UID))
	dt.fs.add(c.Path, marker(c.UID))
	dt.start()
	dt.d.SetCameras(twoCameras())
	look := func(path string, from, to time.Time) (recordings.Lookup, bool) {
		return dt.d.Lookup(ctx, path, from, to)
	}
	if _, ok := look("cam9_hi", time.Time{}, time.Time{}); ok {
		t.Error("a camera the server does not have")
	}
	if _, ok := look("cam01_hi", time.Time{}, time.Time{}); ok {
		t.Error("a name MediaMTX does not record under")
	}
	if _, ok := look("cam1_web", time.Time{}, time.Time{}); ok {
		t.Error("a stream that is not recorded")
	}
	// No scan yet: every readable disk may hold anything.
	l, ok := look("cam2_lo", time.Time{}, time.Time{})
	if !ok || len(l.Roots) != 3 || l.Roots[0] != (recordings.Root{ID: a.ID, Dir: a.Path}) || l.Roots[2].ID != c.ID || len(l.Unavailable) != 0 {
		t.Fatalf("no scans: %+v %t", l, ok)
	}

	// Scanned: A holds cam1_hi's recordings of the first day, B none,
	// and C those of the second. cam1_hi records on A.
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	scanned := day.Add(72 * time.Hour)
	if err := dt.s.SetStreamHomes(ctx, []store.StreamHome{{Path: "cam1_hi", DiskID: a.ID, PreferredID: a.ID, Since: day.Add(-time.Hour), Reason: "new"}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		id    int64
		dir   string
		paths []store.DiskPath
	}{
		{a.ID, a.Path, []store.DiskPath{{Path: "cam1_hi", Files: 144, Bytes: 1 << 30, Oldest: day, Newest: day.Add(24 * time.Hour)}}},
		{b.ID, b.Path, []store.DiskPath{{Path: "cam2_hi", Files: 1, Bytes: 1 << 20, Oldest: day, Newest: day.Add(10 * time.Minute)}}},
		{c.ID, c.Path, []store.DiskPath{{Path: "cam1_hi", Files: 144, Bytes: 1 << 30, Oldest: day.Add(24 * time.Hour), Newest: day.Add(48 * time.Hour)}}},
	} {
		if err := dt.s.SetDiskPaths(ctx, s.id, s.dir, s.paths, scanned); err != nil {
			t.Fatal(err)
		}
	}
	if err := dt.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	roots := func(l recordings.Lookup) []int64 {
		var out []int64
		for _, r := range l.Roots {
			out = append(out, r.ID)
		}
		return out
	}
	// The second day: C, and A, the home.
	if l, _ := look("cam1_hi", day.Add(30*time.Hour), day.Add(31*time.Hour)); len(l.Roots) != 2 || roots(l)[0] != a.ID || roots(l)[1] != c.ID {
		t.Errorf("second day: %v", roots(l))
	}
	// C's last segment began at the end of the second day: up to 15
	// minutes after it, C is searched still.
	if l, _ := look("cam1_hi", day.Add(48*time.Hour+10*time.Minute), day.Add(49*time.Hour)); len(roots(l)) != 2 || roots(l)[1] != c.ID {
		t.Errorf("10 minutes after C's last segment began: %v", roots(l))
	}
	if l, _ := look("cam1_hi", day.Add(48*time.Hour+20*time.Minute), day.Add(49*time.Hour)); len(roots(l)) != 1 || roots(l)[0] != a.ID {
		t.Errorf("20 minutes after C's last segment began: %v", roots(l))
	}
	// A stream no scan found is looked for only on the disk in use, which
	// every stream records onto until the planner (build step 6): a
	// camera added since the last scan is found there at once.
	if l, _ := look("cam1_lo", day.Add(24*time.Hour), day.Add(25*time.Hour)); len(l.Roots) != 1 || l.Roots[0].ID != a.ID || len(l.Unavailable) != 0 {
		t.Errorf("a stream no scan found: %+v", l)
	}
	// Open ends: wherever it is.
	if l, _ := look("cam1_hi", time.Time{}, time.Time{}); len(l.Roots) != 2 {
		t.Errorf("open: %v", roots(l))
	}

	// C drops out: what it holds of the time asked is unavailable, with
	// the time its scan found.
	dt.fs.set(c.Path, func(d *fakeDisk) { d.missing = true })
	dt.probe(10 * time.Second)
	l, _ = look("cam1_hi", day.Add(30*time.Hour), day.Add(31*time.Hour))
	if len(l.Roots) != 1 || l.Roots[0].ID != a.ID || len(l.Unavailable) != 1 ||
		l.Unavailable[0] != (recordings.Unavailable{DiskID: c.ID, From: day.Add(24 * time.Hour), To: day.Add(48 * time.Hour)}) {
		t.Errorf("C gone: %+v", l)
	}
	if l, _ := look("cam1_hi", day.Add(1*time.Hour), day.Add(2*time.Hour)); len(l.Unavailable) != 0 {
		t.Errorf("C holds nothing of the first day: %+v", l)
	}
	// A path that moved after C's scan may be on C too.
	if err := dt.s.SetStreamHomes(ctx, []store.StreamHome{{Path: "cam2_hi", DiskID: c.ID, PreferredID: c.ID, Since: scanned.Add(time.Hour), Reason: "new"}}); err != nil {
		t.Fatal(err)
	}
	dt.d.reload(ctx)
	if l, _ := look("cam2_hi", day, day.Add(time.Hour)); len(l.Unavailable) != 1 || l.Unavailable[0] != (recordings.Unavailable{DiskID: c.ID}) {
		t.Errorf("moved after the scan: %+v", l)
	}
	// Read-only is readable.
	dt.fs.set(c.Path, func(d *fakeDisk) { d.missing, d.space.ReadOnly = false, true })
	dt.probe(10 * time.Second)
	if l, _ := look("cam1_hi", day.Add(30*time.Hour), day.Add(31*time.Hour)); len(l.Roots) != 2 || len(l.Unavailable) != 0 {
		t.Errorf("read-only C: %+v", l)
	}
}

// Before the disks are scanned (build step 5), a disk that is not in use
// and can't be read is not known to hold anything, so it is not reported
// unavailable: an old -recordings folder, unplugged or wiped, must not
// make every export refused. The disk in use is reported as before.
func TestDisksLookupLeavesOutAnOldDiskThatIsGone(t *testing.T) {
	ctx := context.Background()
	old := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "old"), Origin: store.DiskFlag}
	now := &store.RecordingDisk{Path: filepath.Join(t.TempDir(), "new"), Origin: store.DiskFlag}
	dt := newDiskTest(t, old, now)
	dt.inUseDir = now.Path
	dt.fs.add(old.Path, marker(old.UID)).missing = true
	dt.fs.add(now.Path, marker(now.UID))
	dt.start()
	dt.d.SetCameras(twoCameras())
	dt.stateIs(old.ID, DiskOffline, ReasonMissingFolder)
	// Every stream is still homed on the old disk, as at the upgrade.
	if err := dt.s.SetStreamHomes(ctx, []store.StreamHome{{Path: "cam1_hi", DiskID: old.ID, PreferredID: old.ID, Since: dt.at.Add(-24 * time.Hour), Reason: "new"}}); err != nil {
		t.Fatal(err)
	}
	if err := dt.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	for _, from := range []time.Time{{}, dt.at.Add(-time.Hour)} {
		l, ok := dt.d.Lookup(ctx, "cam1_hi", from, dt.at)
		if !ok || len(l.Roots) != 1 || l.Roots[0] != (recordings.Root{ID: now.ID, Dir: now.Path}) || len(l.Unavailable) != 0 {
			t.Errorf("from %v: %+v", from, l)
		}
	}
	// Once the old disk is back, its recordings are found again.
	dt.fs.set(old.Path, func(d *fakeDisk) { d.missing = false })
	for range goodProbes {
		dt.probe(10 * time.Second)
	}
	if l, _ := dt.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{}); len(l.Roots) != 2 {
		t.Errorf("old disk back: %+v", l)
	}
	// The disk in use that drops out is reported.
	dt.fs.set(now.Path, func(d *fakeDisk) { d.missing = true })
	dt.probe(10 * time.Second)
	if l, _ := dt.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{}); len(l.Roots) != 1 || l.Roots[0].ID != old.ID ||
		len(l.Unavailable) != 1 || l.Unavailable[0] != (recordings.Unavailable{DiskID: now.ID}) {
		t.Errorf("disk in use gone: %+v", l)
	}
}

// The media manager records while the folder in use takes recordings,
// and stops while it doesn't, as the recording disks tell it.
func TestDisksTellTheManagerToStopRecording(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "video")
	disk := &store.RecordingDisk{Path: dir, Origin: store.DiskFlag}
	dt := newDiskTest(t, disk)
	dt.inUseDir = dir
	dt.fs.add(dir, marker(disk.UID))
	dt.start()
	m, err := NewManager(Settings{DataDir: t.TempDir(), RecordingsDir: dir}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	dt.d.OnRecordingsDown(m.SetRecordingsDown)
	if err := m.Sync(cams()); err != nil {
		t.Fatal(err)
	}
	config := func() string {
		b, _ := os.ReadFile(m.ConfigPath())
		return string(b)
	}
	// The folder has no real marker: the disks' word counts, not the
	// manager's own look.
	if !m.CheckRecordingsDisk() || !strings.Contains(config(), "record: true") {
		t.Fatalf("not recording on a working disk:\n%s", config())
	}
	dt.fs.set(dir, func(d *fakeDisk) { d.probeErr = &fs.PathError{Op: "open", Path: dir, Err: fs.ErrPermission} })
	dt.probe(10 * time.Second)
	if m.CheckRecordingsDisk() || strings.Contains(config(), "record: true") || m.RecordingsOffline().IsZero() {
		t.Fatalf("recording on a disk it can't write to:\n%s", config())
	}
	m.guard(ctx, 1<<62, func(context.Context) (Retention, error) {
		t.Error("the storage guard ran on a disk it can't write to")
		return Retention{}, nil
	}, nil)
	dt.fs.set(dir, func(d *fakeDisk) { d.probeErr = nil })
	for range goodProbes {
		dt.probe(10 * time.Second)
	}
	if !m.CheckRecordingsDisk() || !strings.Contains(config(), "record: true") {
		t.Fatalf("not recording once the disk works again:\n%s", config())
	}
}
