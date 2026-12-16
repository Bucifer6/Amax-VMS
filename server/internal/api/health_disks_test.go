package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// An upgrade while the recordings disk is full: the problem raised
// before stays raised, under the first recording disk's key, keeping when
// it began. Neither health.resolved nor health.problem is published for
// it (P14).
func TestHealthUpgradeKeepsTheRecordingsDisksProblem(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	st := ht.api.Store
	ht.api.MinFree = 1 << 62 // the disk is full
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	// What the earlier version saved: the disk was full.
	if err := st.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.full", Severity: SeverityCritical,
		Area: store.HealthStorage, Title: "The recordings disk is full", Since: began}}); err != nil {
		t.Fatal(err)
	}
	// The new version starts: the folder in use becomes Disk 1 before the
	// health monitor takes up what was raised.
	d, made, err := st.EnsureFirstDisk(ctx, store.FirstDisk{Path: ht.api.Media.RecordingsDir(), Origin: store.DiskFirst})
	if err != nil || !made {
		t.Fatal(made, err)
	}
	ht.api.RecordingsDisk = d.ID
	drain := func() []string { return storageEvents(ht) }
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := drain(); len(got) != 0 {
			t.Fatalf("events %v at %v after the upgrade", got, at)
		}
	}
	ov := ht.overview(t, ht.op)
	var full *HealthProblem
	for i, p := range ov.Problems {
		if strings.HasPrefix(p.Key, "storage.full") {
			if full != nil {
				t.Fatalf("raised twice: %q", keys(ov.Problems))
			}
			full = &ov.Problems[i]
		}
	}
	if full == nil || full.Key != "storage.full:1" || full.Since == nil || !full.Since.Equal(began) || full.Severity != SeverityCritical {
		t.Fatalf("full disk after the upgrade %+v in %q", full, keys(ov.Problems))
	}
	saved, _ := st.RaisedHealthProblems(ctx)
	for _, p := range saved {
		if p.Key == "storage.full" {
			t.Errorf("the old key is still saved: %+v", saved)
		}
	}

	// It resolves under that key once the disk has room.
	ht.api.MinFree = 1
	ht.api.healthTick(ctx, t0.Add(2*time.Minute))
	if got := drain(); len(got) != 1 || got[0] != HealthProblemResolved+" storage.full:1" {
		t.Errorf("when the disk has room: %v", got)
	}
}

// storageEvents takes the storage health events published so far.
func storageEvents(ht *healthTest) []string {
	var got []string
	for {
		select {
		case e := <-ht.seen:
			if (e.Type == HealthProblemRaised || e.Type == HealthProblemResolved) && strings.HasPrefix(e.Data["key"].(string), "storage.") {
				got = append(got, e.Type+" "+e.Data["key"].(string))
			}
		default:
			return got
		}
	}
}

// A downgrade to 0.19.x long enough for it to raise the bare key again,
// then an upgrade again, while the disk is full: the start takes the
// problem up under the disk's key, so rules and webhooks hear of it
// neither as resolved nor as raised (P14).
func TestHealthDowngradeAndUpgradeKeepsTheRecordingsDisksProblem(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	st := ht.api.Store
	ht.api.MinFree = 1 << 62 // the disk is full
	in := media.RecordingsInUse{Dir: ht.api.Media.RecordingsDir(), ServerID: "1111222233334444"}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	// This version ran, and made the folder Disk 1.
	if id, err := media.StartRecordingDisks(ctx, st, in, nil, quiet); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	// 0.19.x ran long enough to resolve the disk's key and raise the bare one.
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	if err := st.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.full", Severity: SeverityCritical,
		Area: store.HealthStorage, Title: "The recordings disk is full", Since: began}}); err != nil {
		t.Fatal(err)
	}
	// This version starts again.
	id, err := media.StartRecordingDisks(ctx, st, in, nil, quiet)
	if err != nil || id != 1 {
		t.Fatal(id, err)
	}
	ht.api.RecordingsDisk = id
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second, 2 * time.Minute} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := storageEvents(ht); len(got) != 0 {
			t.Fatalf("events %v at %v after the upgrade", got, at)
		}
	}
	saved, _ := st.RaisedHealthProblems(ctx)
	var full []store.RaisedHealthProblem
	for _, p := range saved {
		if strings.HasPrefix(p.Key, "storage.full") {
			full = append(full, p)
		}
	}
	if len(full) != 1 || full[0].Key != "storage.full:1" || !full[0].Since.Equal(began) {
		t.Errorf("saved %+v", saved)
	}
}

// The recordings disk's problems carry its disk id; with no disk they
// keep the bare key they had before recording disks.
func TestHealthKeysTheRecordingsDisksProblemsByDisk(t *testing.T) {
	ht := newHealthTest(t)
	ht.api.MinFree = 1 << 62
	if ov := ht.overview(t, ht.op); !strings.Contains(keys(ov.Problems), "critical storage.full") || strings.Contains(keys(ov.Problems), "storage.full:") {
		t.Errorf("no disk: %q", keys(ov.Problems))
	}
	ht.api.RecordingsDisk = 3
	if ov := ht.overview(t, ht.op); !strings.Contains(keys(ov.Problems), "critical storage.full:3") {
		t.Errorf("disk 3: %q", keys(ov.Problems))
	}
}

// fakeDisks shows set disk states, and what the disks' workers found, to
// health and system information.
type fakeDisks struct {
	list      []media.DiskStatus
	paused    media.ClockJump
	accepted  bool
	early     map[int64]media.Early
	unchecked media.UncheckedRecordings
}

func (f *fakeDisks) DiskStatuses() []media.DiskStatus { return f.list }
func (f *fakeDisks) RetentionPaused() media.ClockJump { return f.paused }
func (f *fakeDisks) AcceptClock() (time.Duration, bool) {
	if !f.paused.Paused {
		return 0, false
	}
	j := f.paused.By
	f.paused, f.accepted = media.ClockJump{}, true
	return j, true
}
func (f *fakeDisks) DeletedEarly() map[int64]media.Early            { return f.early }
func (f *fakeDisks) UncheckedRecordings() media.UncheckedRecordings { return f.unchecked }

// Each recording disk raises its own problems, keyed by its id; the
// folder in use while it is no recording disk keeps the bare keys. A
// problem of the disk in use stops recording, so it is critical; one of
// another disk only stops its video playing.
func TestHealthProblemsPerDisk(t *testing.T) {
	ht := newHealthTest(t)
	dir := ht.api.Media.RecordingsDir()
	space := func(d media.DiskStatus) media.DiskStatus {
		d.SpaceKnown, d.Total, d.Free = true, 1<<40, 1<<39
		return d
	}
	gone := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	fd := &fakeDisks{}
	ht.api.Disks = fd
	find := func(ov HealthOverview, key string) *HealthProblem {
		for i, p := range ov.Problems {
			if p.Key == key {
				return &ov.Problems[i]
			}
		}
		return nil
	}

	// All well.
	fd.list = []media.DiskStatus{
		space(media.DiskStatus{ID: 1, Label: "Disk 1", Path: dir, State: media.DiskOK, InUse: true}),
		space(media.DiskStatus{ID: 2, Label: "Disk 2", Path: "/mnt/video2", State: media.DiskOK}),
	}
	ov := ht.overview(t, ht.op)
	if strings.Contains(keys(ov.Problems), "storage.") || !ov.Storage.Available || ov.Storage.Free != 1<<39 || ov.Storage.OfflineSince != nil {
		t.Fatalf("all well: %q %+v", keys(ov.Problems), ov.Storage)
	}

	// Disk 2 not connected, unstable; disk 1 full. Disk 2 is not in
	// use, but from build step 7 an admin can remove a disk that is gone
	// for good, so its not being connected is a warning that says so.
	fd.list[0].Free = 1 << 20
	fd.list[1].State, fd.list[1].Reason, fd.list[1].OfflineSince = media.DiskOffline, media.ReasonWrongDisk, gone
	fd.list[1].Unstable, fd.list[1].DropOuts = true, 3
	ht.api.MinFree = 1 << 30
	ov = ht.overview(t, ht.op)
	for _, want := range []string{"critical storage.full:1", "warning storage.unstable:2"} {
		if !strings.Contains(keys(ov.Problems), want) {
			t.Errorf("want %s in %q", want, keys(ov.Problems))
		}
	}
	if p := find(ov, "storage.offline:2"); p == nil || p.Severity != SeverityWarning || p.Title != "Recording disk “Disk 2” is not connected" ||
		!strings.Contains(p.Detail, "A different disk is connected at /mnt/video2.") ||
		!strings.Contains(p.Detail, "remove it in Server settings › Recording disks; its files are left as they are") {
		t.Errorf("another disk not connected: %+v", p)
	}
	if p := find(ov, "storage.unstable:2"); p == nil || p.Title != "“Disk 2” keeps dropping out" || !strings.Contains(p.Detail, "3 times") ||
		!strings.Contains(p.Detail, "an hour after the last time it dropped out") {
		t.Errorf("unstable: %+v", p)
	}
	if !ov.Storage.Available || ov.Storage.OfflineSince != nil {
		t.Errorf("storage %+v while the disk in use works", ov.Storage)
	}
	fd.list[1].DropOuts = 1
	if p := find(ht.overview(t, ht.op), "storage.unstable:2"); p == nil || !strings.Contains(p.Detail, "dropped out 1 time in") {
		t.Errorf("unstable after one drop-out in the last hour: %+v", p)
	}

	// Nothing records on a disk that is not in use, so it is never full:
	// the old recordings folder on the system disk, with 40 GiB free
	// while the server keeps 100 GiB free on the disk in use.
	fd.list[0].Total, fd.list[0].Free = 8<<40, 4<<40
	fd.list[1] = media.DiskStatus{ID: 2, Label: "Disk 2", Path: "/var/lib/amaxvms/recordings", State: media.DiskFull, Reason: media.ReasonFull,
		SpaceKnown: true, Total: 256 << 30, Free: 40 << 30}
	ht.api.MinFree = 100 << 30
	ov = ht.overview(t, ht.op)
	if strings.Contains(keys(ov.Problems), "storage.") {
		t.Errorf("a disk not in use, low on space: %q", keys(ov.Problems))
	}
	fd.list[1].Reason = media.ReasonNoSpace
	if ov := ht.overview(t, ht.op); strings.Contains(keys(ov.Problems), "storage.") {
		t.Errorf("a disk not in use that refused a write: %q", keys(ov.Problems))
	}

	// A disk not in use that is read-only still plays its video and no
	// camera records on it, so it raises nothing.
	fd.list[1] = media.DiskStatus{ID: 2, Label: "Disk 2", Path: "/var/lib/amaxvms/recordings", State: media.DiskError, Reason: media.ReasonReadOnly,
		Origin: store.DiskFlag, Mode: store.DiskRecord, SpaceKnown: true, Total: 256 << 30, Free: 40 << 30, OfflineSince: gone}
	if ov := ht.overview(t, ht.op); strings.Contains(keys(ov.Problems), "storage.") {
		t.Errorf("a read-only disk not in use: %q", keys(ov.Problems))
	}

	// The disk in use: read-only, then not answering, then not
	// connected, then no access.
	ht.api.MinFree = 1
	fd.list = fd.list[:1]
	fd.list[0].Free = 1 << 39
	for _, c := range []struct {
		state, reason, key, title string
		available                 bool
	}{
		{media.DiskError, media.ReasonReadOnly, "critical storage.unreadable:1", "“Disk 1” has become read-only", true},
		{media.DiskError, media.ReasonIOError, "critical storage.unreadable:1", "“Disk 1” has read or write errors", true},
		{media.DiskError, media.ReasonNotAnswering, "critical storage.unreadable:1", "“Disk 1” isn't answering", false},
		{media.DiskOffline, media.ReasonMissingMarker, "critical storage.offline:1", "Recording disk “Disk 1” is not connected", false},
		{media.DiskNoAccess, media.ReasonNoAccess, "critical storage.no_access:1", "The server can't write to “Disk 1”", true},
	} {
		fd.list[0].State, fd.list[0].Reason, fd.list[0].OfflineSince = c.state, c.reason, gone
		ov := ht.overview(t, ht.op)
		p := find(ov, strings.Fields(c.key)[1])
		if !strings.Contains(keys(ov.Problems), c.key) || p == nil || p.Title != c.title || !strings.HasPrefix(p.Detail, "No camera is recording.") {
			t.Errorf("%s/%s: %q %+v", c.state, c.reason, keys(ov.Problems), p)
		}
		if ov.Storage.OfflineSince == nil || !ov.Storage.OfflineSince.Equal(gone) || ov.Storage.Available != c.available {
			t.Errorf("%s/%s: storage %+v", c.state, c.reason, ov.Storage)
		}
	}

	// A folder in use that is no recording disk keeps the old keys and titles.
	fd.list = []media.DiskStatus{{ID: 0, Path: dir, State: media.DiskOffline, Reason: media.ReasonMissingMarker, OfflineSince: gone, InUse: true}}
	ov = ht.overview(t, ht.op)
	if p := find(ov, "storage.offline"); p == nil || p.Severity != SeverityCritical || p.Title != "The recordings disk is not connected" {
		t.Errorf("disk 0: %q %+v", keys(ov.Problems), p)
	}

	// Without MediaMTX nothing records, so the disks' problems are warnings.
	ht.api.Media = nil
	fd.list = []media.DiskStatus{{ID: 1, Label: "Disk 1", Path: dir, State: media.DiskOffline, Reason: media.ReasonMissingFolder, OfflineSince: gone, InUse: true}}
	ov = ht.overview(t, ht.op)
	if p := find(ov, "storage.offline:1"); p == nil || p.Severity != SeverityWarning || !strings.Contains(p.Detail, "can't be found") {
		t.Errorf("without MediaMTX: %q %+v", keys(ov.Problems), p)
	}
}

// An upgrade while the recordings disk is full, with the probes of
// media.Disks: the problem raised before stays raised as storage.full:1
// and nothing is published for it.
func TestHealthUpgradeWithDiskProbes(t *testing.T) {
	ht := newHealthTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := ht.api.Store
	ht.api.MinFree = 1 << 62 // the disk is full
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	if err := st.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.full", Severity: SeverityCritical,
		Area: store.HealthStorage, Title: "The recordings disk is full", Since: began}}); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := ht.api.Media.RecordingsDir() // <data>/recordings
	in := media.RecordingsInUse{DataDir: filepath.Dir(dir), ServerID: "1111222233334444"}
	if id, err := media.StartRecordingDisks(ctx, st, in, nil, quiet); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	disks, err := media.NewDisks(ctx, media.DisksConfig{Store: st, DataDir: in.DataDir, InUse: dir,
		ServerID: in.ServerID, MinFree: 1 << 62, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	disks.Start(ctx)
	ht.api.Disks = disks
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := storageEvents(ht); len(got) != 0 {
			t.Fatalf("events %v at %v after the upgrade", got, at)
		}
	}
	ov := ht.overview(t, ht.op)
	if !strings.Contains(keys(ov.Problems), "critical storage.full:1") || strings.Contains(keys(ov.Problems), "storage.full,") {
		t.Fatalf("after the upgrade: %q", keys(ov.Problems))
	}
	ht.api.MinFree = 1
	ht.api.healthTick(ctx, t0.Add(2*time.Minute))
	if got := storageEvents(ht); len(got) != 1 || got[0] != HealthProblemResolved+" storage.full:1" {
		t.Errorf("when the disk has room: %v", got)
	}
}

// System health's storage figures and problems come from what the disks'
// probes, scans and upkeep last found (build step 5): the disks' folders
// here don't exist, so nothing is read from them. A camera whose
// recordings the storage guard deleted early says how: those before a
// time, or a stretch between older ones kept elsewhere; and names a disk
// that holds some of them and is not connected.
func TestHealthStorageFromTheDisks(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	camA, err := ht.api.Store.Camera(ctx, ht.camA)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ago := func(days int) time.Time {
		return now.Add(-time.Duration(days) * 24 * time.Hour).UTC().Truncate(time.Second)
	}
	hi := media.PathName(ht.camA, "hi")
	scanned := now.Add(-time.Minute)
	reserve := int64(100 << 30)
	fd := &fakeDisks{list: []media.DiskStatus{
		{ID: 1, Label: "Disk 1", Path: "/nowhere/1", State: media.DiskOK, InUse: true, SpaceKnown: true, Total: 1 << 40, Free: 300 << 30, Reserve: &reserve,
			ScannedAt: scanned, Paths: []store.DiskPath{{Path: hi, Files: 100, Bytes: 10 << 30, Oldest: ago(10), Newest: now, ScannedAt: scanned}}},
		{ID: 2, Label: "Disk 2", Path: "/nowhere/2", State: media.DiskOK, SpaceKnown: true, Total: 1 << 40, Free: 1 << 39, ScannedAt: scanned},
	}}
	ht.api.Disks = fd
	find := func(ov HealthOverview, key string) *HealthProblem {
		for i, p := range ov.Problems {
			if p.Key == key {
				return &ov.Problems[i]
			}
		}
		return nil
	}
	short := fmt.Sprintf("storage.short:%d", ht.camA)

	ov := ht.overview(t, ht.op)
	if st := ov.Storage; !st.Available || st.Total != 1<<40 || st.Free != 300<<30 || st.MinFree != 100<<30 || st.RecordingsBytes != 10<<30 ||
		st.PerDay > 1<<30 || st.PerDay < 1<<30-1<<20 || st.DaysHeldEstimate == nil || *st.DaysHeldEstimate != 210 {
		t.Errorf("storage %+v", ov.Storage)
	}
	if find(ov, short) != nil {
		t.Errorf("short with nothing deleted early: %q", keys(ov.Problems))
	}

	// Deleted early: everything before ten days ago.
	fd.early = map[int64]media.Early{ht.camA: {From: ago(20), To: ago(10), At: now.Add(-time.Hour)}}
	p := find(ht.overview(t, ht.op), short)
	if p == nil || p.Title != camA.Name+" keeps less than 30 days" ||
		!strings.HasPrefix(p.Detail, "The disk filled up, so recordings of "+camA.Name+" from before ") ||
		!strings.Contains(p.Detail, "so it holds about 10 days of its 30. Add a disk or keep recordings for less time.") {
		t.Errorf("deleted before a time: %+v", p)
	}

	// A hole: older recordings are kept on another disk, now not
	// connected.
	fd.list[1].State, fd.list[1].Reason = media.DiskOffline, media.ReasonMissingFolder
	fd.list[1].Paths = []store.DiskPath{{Path: hi, Files: 10, Bytes: 1 << 30, Oldest: ago(25), Newest: ago(24), ScannedAt: scanned}}
	ov = ht.overview(t, ht.op)
	p = find(ov, short)
	if p == nil || !strings.HasPrefix(p.Detail, "The disk filled up, so "+camA.Name+"'s recordings from ") ||
		!strings.Contains(p.Detail, " were deleted early to make room. Some of its recordings are on “Disk 2”, which is not connected.") {
		t.Errorf("a hole: %+v", p)
	}
	if ov.Storage.RecordingsBytes != 10<<30 {
		t.Errorf("a disk that is not connected was counted: %d", ov.Storage.RecordingsBytes)
	}

	// A scan from before the guard deleted doesn't count.
	fd.early[ht.camA] = media.Early{From: ago(20), To: ago(10), At: now}
	if p := find(ht.overview(t, ht.op), short); p == nil || !strings.HasPrefix(p.Detail, "The disk filled up, so recordings of ") {
		t.Errorf("scanned before the guard deleted: %+v", p)
	}

	// The clock, recordings that can't be read and those set aside are
	// the disks' too, and raised without MediaMTX.
	ht.api.Media = nil
	fd.early = nil
	fd.paused = media.ClockJump{Paused: true, By: 48 * time.Hour, Since: now.Add(-time.Hour)}
	fd.unchecked = media.UncheckedRecordings{Count: 2, First: "/nowhere/1/" + hi + "/x.mp4", Err: errors.New("permission denied"), Since: now}
	fd.list[0].SetAside = 1
	fd.list[1].SetAside = 2
	ov = ht.overview(t, ht.op)
	for _, k := range []string{"critical storage.clock", "warning storage.unchecked", "warning storage.set_aside"} {
		if !strings.Contains(keys(ov.Problems), k) {
			t.Errorf("want %s in %q", k, keys(ov.Problems))
		}
	}
	if p := find(ov, "storage.set_aside"); p == nil || !strings.Contains(p.Detail, "3 recordings") ||
		!strings.Contains(p.Detail, filepath.Join("/nowhere/1", media.UnplayableFolder)+" and "+filepath.Join("/nowhere/2", media.UnplayableFolder)) {
		t.Errorf("set aside: %+v", p)
	}
}

// An upgrade while storage.retention is raised, with a first turn of the
// disk in use that is slow (its first scan has not ended, so nothing has
// counted its recordings): the problem stays raised, keeping when it
// began, and neither health.resolved nor health.problem is published for
// it. Once the disk is counted, it is decided as before.
func TestHealthUpgradeKeepsRetentionUntilTheDiskIsCounted(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	if err := ht.api.Store.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.retention", Severity: SeverityWarning,
		Area: store.HealthStorage, Title: "The disk can't keep 30 days of recordings", Since: began}}); err != nil {
		t.Fatal(err)
	}
	reserve := int64(45 << 30)
	fd := &fakeDisks{list: []media.DiskStatus{{ID: 1, Label: "Disk 1", Path: "/nowhere/1", State: media.DiskOK, InUse: true,
		SpaceKnown: true, Total: 1 << 40, Free: 50 << 30, Reserve: &reserve}}}
	ht.api.Disks = fd
	retention := func(ov HealthOverview) *HealthProblem {
		for i, p := range ov.Problems {
			if p.Key == "storage.retention" {
				return &ov.Problems[i]
			}
		}
		return nil
	}
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second, 5 * time.Minute} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := storageEvents(ht); len(got) != 0 {
			t.Fatalf("events %v at %v while the disk is not counted", got, at)
		}
	}
	ov := ht.overview(t, ht.op)
	if p := retention(ov); p == nil || p.Since == nil || !p.Since.Equal(began) || p.Detail == "" {
		t.Errorf("not counted yet: %+v in %q", p, keys(ov.Problems))
	}
	if ov.Storage.Error != "the recordings on the disk are not counted yet" || ov.Storage.DaysHeldEstimate != nil {
		t.Errorf("storage %+v", ov.Storage)
	}

	// The first scan ends: the disk still can't keep 30 days.
	now := time.Now()
	fd.list[0].ScannedAt = now
	fd.list[0].Paths = []store.DiskPath{{Path: media.PathName(ht.camA, "hi"), Files: 100, Bytes: 10 << 30,
		Oldest: now.Add(-10 * 24 * time.Hour), Newest: now, ScannedAt: now}}
	ht.api.healthTick(ctx, t0.Add(6*time.Minute))
	if got := storageEvents(ht); len(got) != 0 {
		t.Fatalf("events %v once counted", got)
	}
	ov = ht.overview(t, ht.op)
	if p := retention(ov); p == nil || !p.Since.Equal(began) || !strings.HasPrefix(p.Detail, "At today's rate it holds about ") {
		t.Errorf("counted: %+v", p)
	}
	// It resolves once the disk has room.
	fd.list[0].Free = 300 << 30
	ht.api.healthTick(ctx, t0.Add(7*time.Minute))
	if got := storageEvents(ht); len(got) != 1 || got[0] != HealthProblemResolved+" storage.retention" {
		t.Errorf("with room: %v", got)
	}
}

// A raised storage.retention stays as it was, keeping when it began,
// while the disk in use can't be counted for a moment: not connected for
// less than the minute before that is raised, not answering, or its space
// not known. Neither health.resolved nor health.problem is published.
func TestHealthRetentionStaysThroughADiskDropOut(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	reserve := int64(45 << 30)
	now := time.Now()
	fd := &fakeDisks{list: []media.DiskStatus{{ID: 1, Label: "Disk 1", Path: "/nowhere/1", State: media.DiskOK, InUse: true,
		SpaceKnown: true, Total: 1 << 40, Free: 50 << 30, Reserve: &reserve, ScannedAt: now,
		Paths: []store.DiskPath{{Path: media.PathName(ht.camA, "hi"), Files: 100, Bytes: 10 << 30,
			Oldest: now.Add(-10 * 24 * time.Hour), Newest: now, ScannedAt: now}}}}}
	ht.api.Disks = fd
	t0 := time.Now()
	ht.api.healthTick(ctx, t0)
	ht.api.healthTick(ctx, t0.Add(2*time.Minute))
	if got := storageEvents(ht); len(got) != 1 || got[0] != HealthProblemRaised+" storage.retention" {
		t.Fatalf("raised: %v", got)
	}
	since := func() *time.Time {
		for _, p := range ht.overview(t, ht.op).Problems {
			if p.Key == "storage.retention" {
				return p.Since
			}
		}
		return nil
	}
	began := since()
	if began == nil {
		t.Fatal("storage.retention not listed")
	}
	good := fd.list[0]
	at := 3 * time.Minute
	for _, c := range []struct {
		name   string
		change func(d *media.DiskStatus)
	}{
		{"not connected", func(d *media.DiskStatus) {
			d.State, d.Reason, d.OfflineSince = media.DiskOffline, media.ReasonMissingMarker, t0.Add(at)
		}},
		{"not answering", func(d *media.DiskStatus) {
			d.State, d.Reason, d.OfflineSince = media.DiskError, media.ReasonNotAnswering, t0.Add(at)
		}},
		{"space not known", func(d *media.DiskStatus) { d.SpaceKnown = false }},
	} {
		d := good
		c.change(&d)
		fd.list[0] = d
		ht.api.healthTick(ctx, t0.Add(at))
		at += 30 * time.Second
		fd.list[0] = good
		ht.api.healthTick(ctx, t0.Add(at))
		at += 30 * time.Second
		for _, e := range storageEvents(ht) {
			if strings.HasSuffix(e, " storage.retention") {
				t.Errorf("%s for a moment: %s", c.name, e)
			}
		}
		if s := since(); s == nil || !s.Equal(*began) {
			t.Errorf("%s for a moment: since %v, want %v", c.name, s, began)
		}
	}
}

// The admin's "The new time is right" goes to the disks, which watch the
// clock with or without MediaMTX.
func TestAcceptClockOnTheDisks(t *testing.T) {
	ht := newHealthTest(t)
	ht.api.Media = nil
	fd := &fakeDisks{}
	ht.api.Disks = fd
	doAs(t, ht.ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	admin := loginAs(t, ht.ts, "john", "admin password 1")
	const path = "/api/v1/system/clock/accept"
	if res, _ := doAs(t, ht.ts, admin, "POST", path, nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("not paused: %d", res.StatusCode)
	}
	fd.paused = media.ClockJump{Paused: true, By: 72 * time.Hour, Since: time.Now()}
	if res, body := doAs(t, ht.ts, admin, "POST", path, map[string]string{"password": "admin password 1"}); res.StatusCode != http.StatusNoContent || !fd.accepted {
		t.Fatalf("accept: %d %s", res.StatusCode, body)
	}
	if log, _ := ht.api.Store.AuditLog(context.Background(), 1); len(log) != 1 || !strings.Contains(log[0].Target, "3 days ahead") {
		t.Errorf("audit: %+v", log)
	}
}
