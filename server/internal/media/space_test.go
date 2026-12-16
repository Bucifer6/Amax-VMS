package media

import (
	"context"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestSpaceGroups(t *testing.T) {
	const gib = 1 << 30
	cases := []struct {
		name    string
		samples []map[int64]uint64
		want    map[int64]int64
	}{
		{"three matching scans while it moved", []map[int64]uint64{
			{1: 100 * gib, 2: 100*gib + 10<<20, 3: 50 * gib},
			{1: 99 * gib, 2: 99 * gib, 3: 50 * gib},
			{1: 98 * gib, 2: 98*gib - 20<<20, 3: 50 * gib},
		}, map[int64]int64{1: 1, 2: 1}},
		{"two scans are not enough", []map[int64]uint64{
			{1: 100 * gib, 2: 100 * gib},
			{1: 98 * gib, 2: 98 * gib},
		}, nil},
		{"idle disks with the same free space", []map[int64]uint64{
			{1: 100 * gib, 2: 100 * gib},
			{1: 100 * gib, 2: 100 * gib},
			{1: 100*gib - 512<<20, 2: 100*gib - 512<<20},
		}, map[int64]int64{}},
		{"apart by more than 64 MiB at one scan", []map[int64]uint64{
			{1: 100 * gib, 2: 100 * gib},
			{1: 99 * gib, 2: 99*gib + 100<<20},
			{1: 98 * gib, 2: 98 * gib},
		}, map[int64]int64{}},
		{"only the last three count", []map[int64]uint64{
			{1: 10 * gib, 2: 90 * gib},
			{2: 100 * gib, 3: 100 * gib},
			{2: 99 * gib, 3: 99 * gib},
			{2: 98 * gib, 3: 98 * gib},
		}, map[int64]int64{2: 2, 3: 2}},
		{"a disk missing from a scan", []map[int64]uint64{
			{1: 100 * gib, 2: 100 * gib},
			{1: 99 * gib},
			{1: 98 * gib, 2: 98 * gib},
		}, map[int64]int64{}},
	}
	for _, c := range cases {
		got := spaceGroups(c.samples)
		if len(got) != len(c.want) || !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Two disks whose free space matches at three scans in a row while it
// moves become a space group (section 4.5): the planner plans them as
// one, and new streams go to the lower one that takes recordings.
func TestSpaceGroupAtRunTime(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	c := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt := newPlanTest(t, a, b, c)
	pt.space(a, 1<<40, 300<<30)
	free := uint64(800 << 30)
	for i := range spaceScans {
		pt.space(b, 1<<40, free)
		pt.space(c, 1<<40, free+uint64(i)<<20)
		pt.probe(0)
		pt.pass(spaceEvery)
		if i < spaceScans-1 {
			if g := pt.status(c.ID).Group; g != 0 {
				t.Fatalf("grouped after %d scans", i+1)
			}
		}
		free -= 2 << 30
	}
	if pt.status(b.ID).Group != b.ID || pt.status(c.ID).Group != b.ID || pt.status(a.ID).Group != 0 {
		t.Fatalf("groups: %d %d %d", pt.status(a.ID).Group, pt.status(b.ID).Group, pt.status(c.ID).Group)
	}
	rows, err := pt.s.RecordingDisks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == c.ID && (r.SpaceGroup == nil || *r.SpaceGroup != b.ID) {
			t.Errorf("saved group of Disk 3: %v", r.SpaceGroup)
		}
	}
	// A new camera's stream goes to Disk 2, the lowest of the group,
	// which has more room than Disk 1.
	pt.d.plan.cameras = func(context.Context) ([]store.Camera, error) {
		cs := cams()[:2]
		four := cs[1]
		four.ID = 4
		return append(cs, four), nil
	}
	pt.pass(time.Minute)
	if h := pt.homes()["cam4_hi"]; h.DiskID != b.ID {
		t.Errorf("cam4_hi on %d, want Disk 2", h.DiskID)
	}
	if pt.logs.count("two recording disks share their free space") != 2 {
		t.Errorf("log:\n%s", pt.logs.b.String())
	}
}

// spaceTestSeams make the write-and-delete test write nothing: writing
// the file takes size from the free space of each folder in shared (the
// new folder's volume), and removing it gives it back. Each look at the
// space of a folder in busy first takes another 100 MiB, as recordings
// written meanwhile would.
func spaceTestSeams(t *testing.T, fsys *fakeDiskFS, shared []string, busy string) {
	t.Helper()
	oldW, oldR, oldWait, oldPoll := spaceTestWrite, spaceTestRemove, spaceTestWait, spaceTestPoll
	t.Cleanup(func() { spaceTestWrite, spaceTestRemove, spaceTestWait, spaceTestPoll = oldW, oldR, oldWait, oldPoll })
	spaceTestWait, spaceTestPoll = 200*time.Millisecond, time.Millisecond
	move := func(by int64) {
		for _, dir := range shared {
			fsys.set(dir, func(d *fakeDisk) { d.space.Free = uint64(int64(d.space.Free) + by) })
		}
	}
	spaceTestWrite = func(name string, size int64) error { move(-size); return nil }
	spaceTestRemove = func(string) error { move(spaceTestSize); return nil }
	if busy != "" {
		done := make(chan struct{})
		t.Cleanup(func() { <-done })
		go func() {
			defer close(done)
			for range 50 {
				fsys.set(busy, func(fd *fakeDisk) { fd.space.Free -= 10 << 20 })
				time.Sleep(time.Millisecond)
			}
		}()
	}
}

// The add-time test (section 4.5): a listed disk whose free space rises
// when the new folder's test file is deleted shares its space with it;
// one whose free space only falls (other writing) does not.
func TestSharesSpace(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst, Path: filepath.Join(t.TempDir(), "a")}
	dt := newDiskTest(t, a)
	dt.fs.add(a.Path, marker(a.UID)).space = volumeSpace{Total: 1 << 40, Free: 100 << 30}
	dt.start()
	ctx := context.Background()
	fresh := filepath.Join(dt.data, "fresh")
	dt.fs.add(fresh, nil).space = volumeSpace{Total: 1 << 40, Free: 100 << 30}

	// Separate volumes, while recordings fill the listed one.
	spaceTestSeams(t, dt.fs, []string{fresh}, a.Path)
	if shared, err := dt.d.sharesSpace(ctx, fresh, *a); err != nil || shared {
		t.Errorf("separate: %v, %v", shared, err)
	}
	// One volume: both folders' free space moves with the file.
	spaceTestSeams(t, dt.fs, []string{fresh, a.Path}, "")
	if shared, err := dt.d.sharesSpace(ctx, fresh, *a); err != nil || !shared {
		t.Errorf("shared: %v, %v", shared, err)
	}
	// Too little free space for the test: nothing is written.
	written := false
	spaceTestWrite = func(string, int64) error { written = true; return nil }
	dt.fs.set(fresh, func(d *fakeDisk) { d.space.Free = 1 << 30 })
	if shared, err := dt.d.sharesSpace(ctx, fresh, *a); err != nil || shared || written {
		t.Errorf("little room: %v, %v, written %v", shared, err, written)
	}
	if n := len(dt.d.paused); n != 0 {
		t.Errorf("upkeep still paused: %v", dt.d.paused)
	}
}
