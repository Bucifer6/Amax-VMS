package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// plannedDisks are fake disks with the planner of build step 6.
type plannedDisks struct {
	*fakeDisks
	plan media.PlanStatus
}

func (p *plannedDisks) PlanStatus() media.PlanStatus { return p.plan }

// With the planner, a disk's problem moves its cameras to other disks or,
// when none can take them, stops them; the planner's own problems are
// raised too (section 11.1).
func TestHealthProblemsWithThePlanner(t *testing.T) {
	ht := newHealthTest(t)
	dir := ht.api.Media.RecordingsDir()
	gone := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	disk := func(id int64, path string) media.DiskStatus {
		return media.DiskStatus{ID: id, Label: fmt.Sprintf("Disk %d", id), Path: path, State: media.DiskOK, SpaceKnown: true, Total: 1 << 40, Free: 1 << 39}
	}
	pd := &plannedDisks{fakeDisks: &fakeDisks{}, plan: media.PlanStatus{Planning: true}}
	ht.api.Disks = pd
	find := func(ov HealthOverview, key string) *HealthProblem {
		for i, p := range ov.Problems {
			if p.Key == key {
				return &ov.Problems[i]
			}
		}
		return nil
	}
	in := disk(1, dir)
	in.InUse = true
	two := disk(2, "/mnt/video2")
	two.Paths = nil

	// Disk 2 is not connected; its 2 cameras record on Disk 1 now.
	two.State, two.Reason, two.OfflineSince, two.Away = media.DiskOffline, media.ReasonMissingFolder, gone, 2
	pd.list = []media.DiskStatus{in, two}
	ov := ht.overview(t, ht.op)
	p := find(ov, "storage.offline:2")
	if p == nil || p.Severity != SeverityWarning || !strings.HasPrefix(p.Detail, "Its 2 cameras now record on other disks.") ||
		!strings.Contains(p.Detail, "its cameras move back") {
		t.Fatalf("moved: %q %+v", keys(ov.Problems), p)
	}
	if find(ov, "storage.no_disk") != nil {
		t.Errorf("no_disk while another disk takes them: %q", keys(ov.Problems))
	}

	// No other disk can take them: they stop.
	two.Away, two.Stopped = 0, 2
	pd.list = []media.DiskStatus{in, two}
	pd.plan.NoHome = []string{"cam5_hi", "cam5_lo", "cam6_hi"}
	ov = ht.overview(t, ht.op)
	p = find(ov, "storage.offline:2")
	if p == nil || p.Severity != SeverityCritical || !strings.HasPrefix(p.Detail, "No other disk can take its cameras, so 2 cameras are not recording.") {
		t.Fatalf("stopped: %q %+v", keys(ov.Problems), p)
	}
	p = find(ov, "storage.no_disk")
	if p == nil || p.Severity != SeverityCritical || p.Title != "No disk can take recordings" || !strings.Contains(p.Detail, "so 2 cameras are not recording") ||
		!strings.HasSuffix(p.Detail, "Connect the disk again, add a disk, or let a stopped disk take recordings again: recording starts again by itself.") {
		t.Fatalf("no disk: %+v", p)
	}
	pd.plan.NoHome = nil

	// MediaMTX can't write to Disk 2, though it passes the probe: barred.
	until := time.Date(2026, 12, 16, 15, 10, 0, 0, time.Local)
	two = disk(2, "/mnt/video2")
	two.State, two.Reason, two.BarredUntil, two.Away = media.DiskError, media.ReasonWriteErrors, until, 2
	pd.list = []media.DiskStatus{in, two}
	ov = ht.overview(t, ht.op)
	p = find(ov, "storage.write_errors:2")
	if p == nil || p.Severity != SeverityWarning || p.Title != "Recording onto “Disk 2” keeps failing" ||
		p.Detail != "MediaMTX could not write recordings to it, though the server's own test passes. Its cameras moved to other disks. It takes new recordings again at 15:10." {
		t.Fatalf("write errors: %q %+v", keys(ov.Problems), p)
	}
	if find(ov, "storage.unreadable:2") != nil {
		t.Errorf("barred disk also unreadable: %q", keys(ov.Problems))
	}

	// A disk the cameras record onto can fill up, in use or not; the disk
	// in use with no camera on it can't.
	ht.api.MinFree = 1 << 30
	in.Free, in.Streams = 1<<20, 0
	two = disk(2, "/mnt/video2")
	two.Free, two.Streams = 1<<20, 3
	pd.list = []media.DiskStatus{in, two}
	ov = ht.overview(t, ht.op)
	if find(ov, "storage.full:2") == nil || find(ov, "storage.full:1") != nil {
		t.Errorf("full: %q", keys(ov.Problems))
	}
	ht.api.MinFree = 1
	in.Free = 1 << 39

	// Two disks share their space; a draining disk can't stop.
	one, three := in, disk(3, "/mnt/video3")
	one.Group, three.Group = 1, 1
	pd.list = []media.DiskStatus{one, disk(2, "/mnt/video2"), three}
	pd.plan.DrainStuck = []int64{2}
	ov = ht.overview(t, ht.op)
	if p := find(ov, "storage.shared_space:1"); p == nil || p.Title != "“Disk 1” and “Disk 3” share their space" {
		t.Errorf("shared space: %q %+v", keys(ov.Problems), p)
	}
	if p := find(ov, "storage.drain_stuck:2"); p == nil || p.Title != "“Disk 2” can't stop taking recordings" ||
		p.Detail != "No other disk has room for its cameras, so they keep recording on it. Add a disk, or free space on another." {
		t.Errorf("drain stuck: %q %+v", keys(ov.Problems), p)
	}
	pd.plan.DrainStuck = nil

	// The freshness check found a camera writing nothing.
	ht.online.Store(true)
	ht.poll(t)
	pd.list = []media.DiskStatus{in}
	pd.plan.NotRecording = map[string]media.NotRecording{
		fmt.Sprintf("cam%d_lo", ht.camB): {DiskID: 1, Disk: "Disk 1", Since: time.Now().Add(-2 * time.Minute)},
	}
	ov = ht.overview(t, ht.op)
	key := fmt.Sprintf("recording.stopped:%d", ht.camB)
	if p := find(ov, key); p == nil || !strings.HasPrefix(p.Detail, "MediaMTX says it records, but no new video has reached “Disk 1” for 2 minutes.") {
		t.Fatalf("not recording: %q %+v", keys(ov.Problems), p)
	}
	pd.plan.NotRecording = nil
	if ov := ht.overview(t, ht.op); find(ov, key) != nil {
		t.Errorf("recording again: %q", keys(ov.Problems))
	}
}

// With one disk, nothing can take the cameras of a disk barred for write
// errors or slow to answer, so they keep recording on it; health says so
// and does not claim they moved. A disk that can't be written to, with no
// other, stops them: the advice fits its problem.
func TestHealthWithThePlannerOnOneDisk(t *testing.T) {
	ht := newHealthTest(t)
	dir := ht.api.Media.RecordingsDir()
	gone := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	pd := &plannedDisks{fakeDisks: &fakeDisks{}, plan: media.PlanStatus{Planning: true}}
	ht.api.Disks = pd
	find := func(ov HealthOverview, key string) *HealthProblem {
		for i, p := range ov.Problems {
			if p.Key == key {
				return &ov.Problems[i]
			}
		}
		return nil
	}
	one := media.DiskStatus{ID: 1, Label: "Disk 1", Path: dir, State: media.DiskError, Reason: media.ReasonWriteErrors, InUse: true,
		SpaceKnown: true, Total: 1 << 40, Free: 1 << 39, BarredUntil: time.Now().Add(time.Hour), Streams: 3, Cameras: 2}
	pd.list = []media.DiskStatus{one}
	ov := ht.overview(t, ht.op)
	p := find(ov, "storage.write_errors:1")
	want := "MediaMTX could not write recordings to it, though the server's own test passes. No other disk can take its cameras, so they keep recording on it."
	if p == nil || p.Detail != want {
		t.Fatalf("write errors on the only disk: %q %+v", keys(ov.Problems), p)
	}

	one.State, one.Reason, one.BarredUntil, one.OfflineSince = media.DiskError, media.ReasonNotAnswering, time.Time{}, gone
	pd.list = []media.DiskStatus{one}
	ov = ht.overview(t, ht.op)
	p = find(ov, "storage.unreadable:1")
	if p == nil || !strings.HasPrefix(p.Detail, "No other disk can take its cameras, so they keep recording on it.") {
		t.Fatalf("slow disk: %q %+v", keys(ov.Problems), p)
	}

	for _, c := range []struct {
		state, reason, key string
	}{
		{media.DiskError, media.ReasonReadOnly, "storage.unreadable:1"},
		{media.DiskNoAccess, media.ReasonNoAccess, "storage.no_access:1"},
	} {
		one.State, one.Reason, one.Streams, one.Cameras, one.Stopped = c.state, c.reason, 0, 0, 2
		pd.list = []media.DiskStatus{one}
		pd.plan.NoHome = []string{"cam5_hi", "cam5_lo", "cam6_hi"}
		ov = ht.overview(t, ht.op)
		p = find(ov, "storage.no_disk")
		if find(ov, c.key) == nil || p == nil || !strings.Contains(p.Detail, "so 2 cameras are not recording") ||
			strings.Contains(p.Detail, "Connect the disk again") || strings.Contains(p.Detail, "free space") ||
			!strings.Contains(p.Detail, "Fix the disk problem shown with this one, or add a disk") {
			t.Errorf("%s: %q %+v", c.reason, keys(ov.Problems), p)
		}
	}
}
