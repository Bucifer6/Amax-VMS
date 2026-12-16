package media

import (
	"context"
	"maps"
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
