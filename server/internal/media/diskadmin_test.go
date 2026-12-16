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

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// adminSeams makes the folder rules and the volumes see the test's fake
// file system: no system folders or mount points (the test's folders are
// under /tmp), markers read from fsys, and each folder on the volume
// vols gives the longest prefix of (none: a volume of its own).
func adminSeams(t *testing.T, fsys *fakeDiskFS, vols map[string]string) {
	t.Helper()
	oldSys, oldRoot, oldMarker, oldVol, oldProg := systemFolders, folderMountRoot, folderReadMarker, VolumeOf, programPath
	t.Cleanup(func() {
		systemFolders, folderMountRoot, folderReadMarker, VolumeOf, programPath = oldSys, oldRoot, oldMarker, oldVol, oldProg
	})
	systemFolders = func() []string { return nil }
	folderMountRoot = func(string) bool { return false }
	folderReadMarker = fsys.ReadMarker
	programPath = func() (string, error) { return "/usr/bin/amaxvms", nil }
	VolumeOf = func(dir string) (VolumeInfo, error) {
		best := ""
		for p := range vols {
			if inside(dir, p) && len(p) > len(best) {
				best = p
			}
		}
		if best == "" {
			return VolumeInfo{FSType: "ext4", IDs: []string{"dev:" + dir}}, nil
		}
		return VolumeInfo{FSType: "ext4", IDs: []string{vols[best]}}, nil
	}
}

// changes collects what the disks tell of their changes.
type changes struct {
	mu   sync.Mutex
	list []DiskChange
}

func (c *changes) add(d DiskChange) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, d)
}

func (c *changes) of(change string) []DiskChange {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []DiskChange
	for _, d := range c.list {
		if d.Change == change {
			out = append(out, d)
		}
	}
	return out
}

// newAdminTest is a planner test whose disks tell their changes.
func newAdminTest(t *testing.T, disks ...*store.RecordingDisk) (*planTest, *changes, string) {
	t.Helper()
	pt := newPlanTest(t, disks...)
	root := filepath.Dir(disks[0].Path)
	pt.fs.add(root, nil)
	c := &changes{}
	pt.d.changed = c.add
	adminSeams(t, pt.fs, map[string]string{disks[0].Path: "vol:a"})
	return pt, c, root
}

func auditActions(t *testing.T, s *store.Store) string {
	t.Helper()
	entries, _, err := s.AuditEntries(context.Background(), store.AuditFilter{Action: "recording_disk."})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Action+" "+e.Target)
	}
	return strings.Join(out, "\n")
}

func folderCode(err error) string {
	var fe *FolderError
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

func TestStateChange(t *testing.T) {
	for _, c := range []struct {
		was, now   string
		wasU, nowU bool
		want       string
	}{
		{"", DiskOK, false, false, ""},
		{"", DiskOffline, false, false, ""},
		{DiskOK, DiskOK, false, false, ""},
		{DiskOK, DiskOffline, false, false, ChangeOffline},
		{DiskOK, DiskError, false, false, ChangeOffline},
		{DiskOK, DiskNoAccess, false, false, ChangeAccess},
		{DiskOK, DiskFull, false, false, ChangeFull},
		{DiskFull, DiskOK, false, false, ChangeOnline},
		{DiskOffline, DiskOK, false, false, ChangeOnline},
		{DiskNoAccess, DiskDraining, false, false, ChangeOnline},
		{DiskOK, DiskDraining, false, false, ""},
		{DiskOK, DiskOK, false, true, ChangeUnstable},
		{DiskOK, DiskOK, true, true, ""},
	} {
		if got := stateChange(c.was, c.now, c.wasU, c.nowU); got != c.want {
			t.Errorf("%s -> %s (unstable %v -> %v) = %q, want %q", c.was, c.now, c.wasU, c.nowU, got, c.want)
		}
	}
}

// One change a disk every 10 seconds: a later one waits, and takes the
// place of one waiting; a plan pass's moves are told at once.
func TestDiskChangesTold(t *testing.T) {
	dt := newDiskTest(t)
	dt.start()
	c := &changes{}
	dt.d.changed = c.add
	dt.d.tell(DiskChange{DiskID: 2, Change: ChangeOffline})
	dt.d.tell(DiskChange{DiskID: 2, Change: ChangeOnline})
	dt.d.tell(DiskChange{DiskID: 2, Change: ChangeFull})
	dt.d.tell(DiskChange{DiskID: 3, Change: ChangeAdded})
	dt.d.tell(DiskChange{Change: ChangeMoved, Moves: 4})
	dt.d.tell(DiskChange{Change: ChangeMoved, Moves: 1})
	if len(c.list) != 4 || c.list[0].Change != ChangeOffline || len(c.of(ChangeMoved)) != 2 {
		t.Fatalf("told %+v", c.list)
	}
	dt.at = dt.at.Add(5 * time.Second)
	dt.d.flushTold()
	if len(c.list) != 4 {
		t.Fatalf("told before 10 seconds: %+v", c.list)
	}
	dt.at = dt.at.Add(5 * time.Second)
	dt.d.flushTold()
	if len(c.list) != 5 || c.list[4].Change != ChangeFull || c.list[4].DiskID != 2 {
		t.Fatalf("told %+v, want the full change of disk 2 last", c.list)
	}
}

// Adding a folder (section 10.1): checked, listed with its audit entry,
// marked, probed and told; the same folder again, one inside it, one on
// the same volume as a disk, another server's (and with adopt), one that
// holds files, one whose disk is not connected.
func TestAddDisk(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, c, root := newAdminTest(t, a, b)
	ctx := context.Background()

	dir := filepath.Join(root, "c")
	pt.fs.add(dir, nil)
	reserve := int64(20 << 30)
	got, err := pt.d.AddDisk(ctx, DiskAdd{Path: dir + string(filepath.Separator), Label: " Video 3 ", Reserve: &reserve, Actor: "sam", IP: "10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Waiting || got.Relocated || got.Grant != nil || got.Disk.Path != dir || got.Disk.Label != "Video 3" || got.Disk.State != DiskOK ||
		got.Disk.Origin != store.DiskApp || got.Disk.AddedBy != "sam" || got.Disk.FSType != "ext4" || got.Disk.Reserve == nil || *got.Disk.Reserve != reserve {
		t.Fatalf("added %+v", got)
	}
	row, err := pt.s.RecordingDisk(ctx, got.Disk.ID)
	if err != nil || row.SpaceChecked == nil || row.AwaitAccess {
		t.Fatalf("row %+v, %v", row, err)
	}
	fd, _ := pt.fs.disk(dir)
	if fd.marker == nil || fd.marker.Server != thisServer || fd.marker.Disk != row.UID {
		t.Fatalf("marker %+v, want this server's and %s", fd.marker, row.UID)
	}
	if a := auditActions(t, pt.s); !strings.Contains(a, "recording_disk.add Video 3 at "+dir) {
		t.Errorf("audit:\n%s", a)
	}
	if got := c.of(ChangeAdded); len(got) != 1 || got[0].DiskID != row.ID || got[0].Label != "Video 3" || got[0].State != DiskOK {
		t.Errorf("told %+v", c.list)
	}

	for _, tc := range []struct {
		name, path string
		add        DiskAdd
		code       string
		disk       int64
	}{
		{"again", dir, DiskAdd{}, FolderAlreadyAdded, row.ID},
		{"inside", filepath.Join(dir, "sub"), DiskAdd{}, FolderNested, row.ID},
		{"same volume", filepath.Join(a.Path, "..", "a-twin"), DiskAdd{}, FolderSameDisk, a.ID},
		{"relative", "video", DiskAdd{}, FolderBadPath, 0},
		{"hidden", filepath.Join(root, ".video"), DiskAdd{}, FolderBadPath, 0},
		{"data folder", pt.data, DiskAdd{}, FolderBadPath, 0},
		{"not connected", filepath.Join(root, "gone", "usb", "video"), DiskAdd{}, FolderNotConnected, 0},
	} {
		if tc.name == "inside" {
			// A folder that is not there yet, in the disk's folder.
			pt.fs.add(tc.path, nil).missing = true
		}
		if tc.name == "same volume" {
			adminSeams(t, pt.fs, map[string]string{a.Path: "vol:a", filepath.Join(root, "a-twin"): "vol:a"})
			pt.fs.add(filepath.Join(root, "a-twin"), nil)
		}
		tc.add.Path = tc.path
		_, err := pt.d.AddDisk(ctx, tc.add)
		var fe *FolderError
		if !errors.As(err, &fe) || fe.Code != tc.code || fe.DiskID != tc.disk {
			t.Errorf("%s: %v (%+v), want %s with disk %d", tc.name, err, fe, tc.code, tc.disk)
		}
	}

	// Another server's folder: refused, then taken over.
	other := filepath.Join(root, "other")
	pt.fs.add(other, &Marker{Server: "9999888877776666", Disk: "00000000000000ff"})
	_, err = pt.d.AddDisk(ctx, DiskAdd{Path: other, Actor: "sam"})
	var fe *FolderError
	if !errors.As(err, &fe) || fe.Code != FolderForeign || fe.Server != "9999888877776666" {
		t.Fatalf("foreign: %v", err)
	}
	got, err = pt.d.AddDisk(ctx, DiskAdd{Path: other, Adopt: true, Actor: "sam"})
	if err != nil || got.Disk.UID != "00000000000000ff" {
		t.Fatalf("adopt: %+v, %v", got, err)
	}
	if ids, _ := pt.s.AdoptedServers(ctx); len(ids) != 1 || ids[0] != "9999888877776666" {
		t.Errorf("adopted %v", ids)
	}
	if a := auditActions(t, pt.s); !strings.Contains(a, "recording_disk.adopt") {
		t.Errorf("audit:\n%s", a)
	}

	// A folder that holds other files.
	full := filepath.Join(root, "full")
	if err := os.MkdirAll(full, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, "holiday.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	pt.fs.add(full, nil)
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: full}); folderCode(err) != FolderNotEmpty {
		t.Errorf("not empty: %v", err)
	}
}

// A folder that holds the marker of a listed disk that is not connected
// moves that disk there (a drive letter that changed); one that is
// connected is refused, and so is the -recordings disk.
func TestAddDiskRelocates(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, c, root := newAdminTest(t, a, b)
	ctx := context.Background()

	moved := filepath.Join(root, "f")
	pt.fs.add(moved, marker(b.UID))
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: moved}); folderCode(err) != FolderAlreadyAdded {
		t.Fatalf("while it is connected: %v", err)
	}
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.stateIs(b.ID, DiskOffline, ReasonMissingFolder)
	pt.advance(10 * time.Second) // one change a disk every 10 seconds
	got, err := pt.d.AddDisk(ctx, DiskAdd{Path: moved, Actor: "sam"})
	if err != nil || !got.Relocated || got.Disk.ID != b.ID || got.Disk.Path != moved {
		t.Fatalf("relocate: %+v, %v", got, err)
	}
	if got := c.of(ChangeRelocated); len(got) != 1 || got[0].DiskID != b.ID {
		t.Errorf("told %+v", c.list)
	}
	if a := auditActions(t, pt.s); !strings.Contains(a, "recording_disk.relocate Disk 2 moved from "+b.Path+" to "+moved) {
		t.Errorf("audit:\n%s", a)
	}

	// The disk in use, named by -recordings, stays where the argument says.
	pt.d.fixed = true
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	there := filepath.Join(root, "g")
	pt.fs.add(there, marker(a.UID))
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: there}); folderCode(err) != FolderFixed {
		t.Errorf("fixed: %v", err)
	}
}

// A folder whose disk stops answering while it is added (a NAS whose
// attributes were cached for the first look) is not_connected within the
// time limits, and lets go of the admin lock; one that hangs in the
// shared-space test also lets the listed disk's upkeep run again.
func TestAddDiskThatHangs(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt, _, root := newAdminTest(t, a)
	ctx := context.Background()
	oldWait, oldBudget, oldWrite, oldRemove := probeWait, spaceTestBudget, spaceTestWrite, spaceTestRemove
	t.Cleanup(func() {
		probeWait, spaceTestBudget, spaceTestWrite, spaceTestRemove = oldWait, oldBudget, oldWrite, oldRemove
	})
	probeWait, spaceTestBudget = 100*time.Millisecond, 300*time.Millisecond
	stuck, entered, removed := make(chan struct{}), make(chan struct{}, 2), make(chan struct{})
	// Each look that hangs goes on, and ends, before the seams go back.
	t.Cleanup(func() {
		close(stuck)
		// A test that failed before the shared-space test never closes
		// removed: don't wait for it for ever.
		select {
		case <-removed:
		case <-time.After(5 * time.Second):
		}
	})

	// The folder rules hang.
	hang := filepath.Join(root, "hang")
	pt.fs.add(hang, nil)
	readMarker := folderReadMarker
	folderReadMarker = func(dir string) (Marker, error) {
		if dir == hang {
			entered <- struct{}{}
			<-stuck
		}
		return readMarker(dir)
	}
	start := time.Now()
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: hang}); folderCode(err) != FolderNotConnected {
		t.Fatalf("folder rules hang: %v", err)
	}
	<-entered
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("answered after %s", d)
	}
	// The admin lock is free: another folder is added.
	ok := filepath.Join(root, "ok")
	pt.fs.add(ok, nil)
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: ok}); err != nil {
		t.Fatalf("add after a hang: %v", err)
	}

	// The shared-space test hangs in the write: Disk 1's guard and
	// retention run again when the test gives up.
	near := filepath.Join(root, "near")
	pt.fs.add(near, nil)
	pt.space(a, 1<<40, 800<<30)
	pt.probe(10 * time.Second)
	pt.fs.set(near, func(fd *fakeDisk) { fd.space = volumeSpace{Total: 1 << 40, Free: 800 << 30} })
	spaceTestWrite = func(string, int64) error {
		entered <- struct{}{}
		<-stuck
		return nil
	}
	spaceTestRemove = func(string) error { close(removed); return nil }
	start = time.Now()
	if _, err := pt.d.AddDisk(ctx, DiskAdd{Path: near}); folderCode(err) != FolderNotConnected {
		t.Fatalf("space test hangs: %v", err)
	}
	<-entered
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("answered after %s", d)
	}
	pt.d.mu.Lock()
	paused := len(pt.d.paused)
	pt.d.mu.Unlock()
	if paused != 0 {
		t.Errorf("upkeep still paused: %v", pt.d.paused)
	}
	rows, err := pt.s.RecordingDisks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Path == near || r.Path == hang {
			t.Errorf("a folder that did not answer is listed: %+v", r)
		}
	}
}

// noAccessFS is the fake file system where the server may not make or
// mark a folder.
type noAccessFS struct{ *fakeDiskFS }

func (noAccessFS) MkdirAll(dir string) error {
	return &fs.PathError{Op: "mkdir", Path: dir, Err: fs.ErrPermission}
}

// A folder the server may not make is listed, waiting for access, with
// the advice; once an administrator makes it, the server marks it itself
// and it no longer waits.
func TestAddDiskWaitsForAccess(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, c, root := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.d.fs = noAccessFS{pt.fs}

	dir := filepath.Join(root, "locked")
	pt.fs.add(dir, nil).missing = true
	got, err := pt.d.AddDisk(ctx, DiskAdd{Path: dir, Actor: "sam"})
	if err != nil || !got.Waiting || got.Grant == nil || got.Disk.State != DiskNoAccess || !got.Disk.AwaitAccess {
		t.Fatalf("added %+v, %v", got, err)
	}
	if got.Grant.Kind != GrantCommand || !strings.Contains(got.Grant.Command, " add-disk ") {
		t.Errorf("grant %+v", got.Grant)
	}
	if g := GrantForDisk(got.Disk); g == nil {
		t.Errorf("no grant for a disk waiting for access")
	}

	// An administrator makes the folder (the grant's command): the server
	// marks it.
	pt.fs.set(dir, func(fd *fakeDisk) { fd.missing = false })
	for range goodProbes {
		pt.probe(10 * time.Second)
	}
	pt.stateIs(got.Disk.ID, DiskOK, "")
	row, _ := pt.s.RecordingDisk(ctx, got.Disk.ID)
	fd, _ := pt.fs.disk(dir)
	if row.AwaitAccess || fd.marker == nil || fd.marker.Disk != row.UID {
		t.Errorf("row %+v, marker %+v", row, fd.marker)
	}
	if got := c.of(ChangeOnline); len(got) == 0 {
		t.Errorf("told %+v", c.list)
	}

	// Access given to the parent folder: the server makes the folder
	// itself at the next probe round, with nobody making it by hand.
	dir2 := filepath.Join(root, "locked2")
	pt.fs.add(dir2, nil).missing = true
	got2, err := pt.d.AddDisk(ctx, DiskAdd{Path: dir2, Actor: "sam"})
	if err != nil || !got2.Waiting || got2.Disk.State != DiskNoAccess {
		t.Fatalf("added %+v, %v", got2, err)
	}
	pt.probe(10 * time.Second)
	pt.stateIs(got2.Disk.ID, DiskNoAccess, ReasonNoAccess)
	pt.d.fs = pt.fs // access given
	for range goodProbes {
		pt.probe(10 * time.Second)
	}
	pt.stateIs(got2.Disk.ID, DiskOK, "")
	row2, _ := pt.s.RecordingDisk(ctx, got2.Disk.ID)
	fd2, _ := pt.fs.disk(dir2)
	if row2.AwaitAccess || !fd2.made || fd2.marker == nil || fd2.marker.Disk != row2.UID {
		t.Errorf("row %+v, folder %+v", row2, fd2)
	}
}

// A change that waits tellEvery keeps its kind when an "updated" of the
// same disk comes after it: a waiting disk that comes online has its
// space checked straight away, and the app must still hear "online".
func TestTellKeepsHeldStateChange(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt, c, _ := newAdminTest(t, a)
	pt.d.tell(DiskChange{DiskID: 9, Change: ChangeAdded, State: DiskNoAccess, Reason: ReasonNoAccess})
	pt.advance(time.Second)
	pt.d.tell(DiskChange{DiskID: 9, Change: ChangeOnline, State: DiskOK})
	pt.d.tell(DiskChange{DiskID: 9, Change: ChangeUpdated, State: DiskOK, Label: "Disk 9"})
	pt.advance(tellEvery)
	pt.d.flushTold()
	got := c.of(ChangeOnline)
	if len(got) != 1 || got[0].Label != "Disk 9" || len(c.of(ChangeUpdated)) != 0 {
		t.Errorf("told %+v", c.list)
	}

	// An "updated" alone still waits, and is told as it is.
	pt.d.tell(DiskChange{DiskID: 9, Change: ChangeUpdated, State: DiskOK})
	pt.advance(tellEvery)
	pt.d.flushTold()
	if got := c.of(ChangeUpdated); len(got) != 1 {
		t.Errorf("told %+v", c.list)
	}
}

// A disk added in the app while the server can't write there has not had
// its shared-space test: it takes no recordings until the server has
// run it, once it may write there, as for a disk added with a tool.
func TestAddDiskWaitingChecksSpaceLater(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, root := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.d.UseMedia(ctx, pt.media)
	pt.d.fs = noAccessFS{pt.fs}

	// A second mount of Disk 1's space (a NAS share, say): another
	// volume id, the same free space.
	dir := filepath.Join(root, "nas")
	pt.fs.add(dir, nil).missing = true
	pt.fs.set(dir, func(fd *fakeDisk) { fd.space = volumeSpace{Total: 1 << 40, Free: 800 << 30} })
	writes := 0
	spaceTestSeams(t, pt.fs, []string{dir, a.Path}, "")
	write := spaceTestWrite
	spaceTestWrite = func(name string, size int64) error { writes++; return write(name, size) }
	got, err := pt.d.AddDisk(ctx, DiskAdd{Path: dir, Actor: "sam"})
	if err != nil || !got.Waiting {
		t.Fatalf("added %+v, %v", got, err)
	}
	if r, _ := pt.s.RecordingDisk(ctx, got.Disk.ID); r.SpaceChecked != nil {
		t.Fatalf("space checked with no test: %+v", r)
	}
	// Access given: the server marks it, then tests its space, finds it
	// shares Disk 1's, and plans the two as one.
	pt.d.fs = pt.fs
	pt.fs.set(dir, func(fd *fakeDisk) { fd.missing = false })
	for range goodProbes {
		pt.probe(10 * time.Second)
	}
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		r, _ := pt.s.RecordingDisk(ctx, got.Disk.ID)
		if r.SpaceChecked != nil {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("not checked: %+v", r)
		}
	}
	r, _ := pt.s.RecordingDisk(ctx, got.Disk.ID)
	if writes == 0 || r.SpaceGroup == nil || *r.SpaceGroup != a.ID {
		t.Errorf("tested %d times, row %+v", writes, r)
	}
}

// Stopping new recordings on the only disk that takes them, while cameras
// record, is refused; a retired folder takes recordings again once an
// admin lets it, after a check of its volume.
func TestUpdateDisk(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	b := &store.RecordingDisk{Origin: store.DiskFirst} // retired: not in use
	pt, c, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.d.UseMedia(ctx, pt.media)
	if s := pt.status(b.ID); !s.Retired || s.Takes {
		t.Fatalf("Disk 2 %+v, want retired", s)
	}

	drain := store.DiskDrain
	if _, _, err := pt.d.UpdateDisk(ctx, a.ID, DiskUpdate{Mode: &drain}); folderCode(err) != FolderLastDisk {
		t.Fatalf("drain the only disk: %v", err)
	}
	label := "Old folder"
	record := store.DiskRecord

	// Its folder can't be read: it can't be checked, so it stays retired.
	volumeOf := VolumeOf
	VolumeOf = func(dir string) (VolumeInfo, error) {
		if dir == b.Path {
			return VolumeInfo{}, notExist(dir)
		}
		return volumeOf(dir)
	}
	if _, _, err := pt.d.UpdateDisk(ctx, b.ID, DiskUpdate{Mode: &record}); folderCode(err) != FolderNotConnected {
		t.Fatalf("unreadable: %v", err)
	}
	VolumeOf = volumeOf
	// No volume id ties it to Disk 1, but the write-and-delete test
	// finds that the two share their space.
	spaceTestSeams(t, pt.fs, []string{b.Path, a.Path}, "")
	if _, _, err := pt.d.UpdateDisk(ctx, b.ID, DiskUpdate{Mode: &record}); folderCode(err) != FolderSameDisk {
		t.Fatalf("shared space: %v", err)
	}
	if row, _ := pt.s.RecordingDisk(ctx, b.ID); row.SpaceChecked != nil || !pt.status(b.ID).Retired {
		t.Fatalf("Disk 2 %+v after a refusal", row)
	}
	spaceTestSeams(t, pt.fs, []string{b.Path}, "")
	before, after, err := pt.d.UpdateDisk(ctx, b.ID, DiskUpdate{Label: &label, Mode: &record})
	if err != nil || before.Label != "Disk 2" || after.Label != label || after.Retired {
		t.Fatalf("let it record: %+v %+v %v", before, after, err)
	}
	pt.pass(0)
	if s := pt.status(b.ID); !s.Takes {
		t.Errorf("Disk 2 %+v, want it to take recordings", s)
	}
	if _, _, err := pt.d.UpdateDisk(ctx, a.ID, DiskUpdate{Mode: &drain}); err != nil {
		t.Fatalf("drain with another disk: %v", err)
	}
	if s := pt.status(a.ID); s.State != DiskDraining {
		t.Errorf("Disk 1 %+v", s)
	}
	if got := c.of(ChangeUpdated); len(got) < 1 {
		t.Errorf("told %+v", c.list)
	}
	if _, _, err := pt.d.UpdateDisk(ctx, 99, DiskUpdate{Label: &label}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown disk: %v", err)
	}
}

// Removing a disk moves its streams first (reason removed), then takes it
// off the list; its files stay. The -recordings disk and the only disk
// that takes recordings are refused; the folder in use passes to another
// disk, which the recordings-folder file then names.
func TestRemoveDisk(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, c, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.space(a, 100<<30, 6<<30) // full: the streams go to Disk 2
	pt.probe(10 * time.Second)
	pt.d.UseMedia(ctx, pt.media)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	pt.space(a, 1<<40, 800<<30)
	pt.probe(10 * time.Second)

	pt.d.fixed = true
	if _, err := pt.d.RemoveDisk(ctx, a.ID); folderCode(err) != FolderFixed {
		t.Fatalf("the -recordings disk: %v", err)
	}
	pt.d.fixed = false
	if err := os.WriteFile(filepath.Join(b.Path, "keep.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone, err := pt.d.RemoveDisk(ctx, b.ID)
	if err != nil || gone.Disk.ID != b.ID {
		t.Fatalf("remove: %+v, %v", gone, err)
	}
	pt.homeIs("cam1_hi", a.ID, a.ID, MoveRemoved)
	if _, err := os.Stat(filepath.Join(b.Path, "keep.mp4")); err != nil {
		t.Errorf("its files: %v", err)
	}
	if _, err := pt.s.RecordingDisk(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("still listed: %v", err)
	}
	if got := c.of(ChangeRemoved); len(got) != 1 || got[0].DiskID != b.ID {
		t.Errorf("told %+v", c.list)
	}
	if got := c.of(ChangeMoved); len(got) == 0 || got[0].Moves == 0 {
		t.Errorf("moves told %+v", c.list)
	}
	if _, err := pt.d.RemoveDisk(ctx, a.ID); folderCode(err) != FolderLastDisk {
		t.Errorf("the last disk: %v", err)
	}
	if _, err := pt.d.RemoveDisk(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("again: %v", err)
	}
}

// Removing a disk counts it again first: video recorded since its last
// count (up to 5 minutes old) is what the answer and the audit log say
// is left, and CountDisk lets the API ask for the password for it.
func TestRemoveDiskCountsAgain(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.d.UseMedia(ctx, pt.media)
	// Its last count found nothing; then a camera recorded there.
	pt.d.noteScan(ctx, b.ID, b.Path, nil, pt.now())
	writeSegments(t, b.Path, "cam1_hi", "2026-12-16_10-00-00", "2026-12-16_10-01-00")
	if st := diskStatus(t, pt, b.ID); st.RecordingsBytes() != 0 {
		t.Fatalf("before the count: %d bytes", st.RecordingsBytes())
	}
	if err := pt.d.CountDisk(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if st := diskStatus(t, pt, b.ID); st.RecordingsBytes() != 200 {
		t.Fatalf("after the count: %d bytes", st.RecordingsBytes())
	}
	writeSegments(t, b.Path, "cam1_hi", "2026-12-16_10-02-00")
	gone, err := pt.d.RemoveDisk(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gone.Bytes != 300 || gone.Files != 3 || gone.Newest.IsZero() {
		t.Errorf("removed %+v", gone)
	}
	if err := pt.d.CountDisk(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("count a removed disk: %v", err)
	}
}

func diskStatus(t *testing.T, pt *planTest, id int64) DiskStatus {
	t.Helper()
	for _, d := range pt.d.DiskStatuses() {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no disk %d", id)
	return DiskStatus{}
}

// A draining disk that still holds the cameras, because no other disk
// can take them, is not removed: it would leave no camera recording.
func TestRemoveDiskDrainStuck(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.space(a, 100<<30, 6<<30) // full: the streams go to Disk 2
	pt.probe(10 * time.Second)
	pt.d.UseMedia(ctx, pt.media)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	pt.space(a, 1<<40, 800<<30)
	pt.probe(10 * time.Second)
	drain := store.DiskDrain
	if _, _, err := pt.d.UpdateDisk(ctx, b.ID, DiskUpdate{Mode: &drain}); err != nil {
		t.Fatal(err)
	}
	// Disk 1 goes missing before the streams have moved.
	pt.fs.set(a.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.pass(0)
	if st := pt.d.PlanStatus(); len(st.DrainStuck) != 1 || st.DrainStuck[0] != b.ID {
		t.Fatalf("plan %+v", st)
	}
	if _, err := pt.d.RemoveDisk(ctx, b.ID); folderCode(err) != FolderLastDisk {
		t.Fatalf("removed a draining disk the cameras still record onto: %v", err)
	}
	if _, err := pt.s.RecordingDisk(ctx, b.ID); err != nil {
		t.Errorf("no longer listed: %v", err)
	}
	pt.pass(10 * time.Second)
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		if h := pt.homes()[p]; h.DiskID != b.ID {
			t.Errorf("%s on %d", p, h.DiskID)
		}
	}
	if st := pt.d.PlanStatus(); len(st.NoHome) != 0 {
		t.Errorf("no home: %v", st.NoHome)
	}
}

// The folder in use passes to another disk when it is removed, and the
// recordings-folder file names that disk before the row goes.
func TestRemoveDiskInUse(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.d.UseMedia(ctx, pt.media)

	// The recordings-folder file can't be written: the disk stays listed,
	// and still in use, so a restart finds what the list says.
	blocker := filepath.Join(pt.data, RecordingsFolderFile+".new")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := pt.d.RemoveDisk(ctx, a.ID); err == nil {
		t.Fatal("removed while the recordings-folder file can't be written")
	}
	if _, err := pt.s.RecordingDisk(ctx, a.ID); err != nil {
		t.Errorf("Disk 1 is no longer listed: %v", err)
	}
	if got := pt.d.InUse(); got != a.ID {
		t.Errorf("in use: %d, want %d", got, a.ID)
	}
	if !pt.d.PlanStatus().Planning {
		t.Errorf("the planner stopped")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}

	if _, err := pt.d.RemoveDisk(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := pt.d.InUse(); got != b.ID {
		t.Errorf("in use: %d, want %d", got, b.ID)
	}
	if got := ChosenRecordingsDir(pt.data); got != b.Path {
		t.Errorf("recordings-folder names %q, want %q", got, b.Path)
	}
	for _, p := range []string{"cam1_hi", "cam1_lo", "cam2_hi"} {
		if h := pt.homes()[p]; h.DiskID != b.ID {
			t.Errorf("%s on %d", p, h.DiskID)
		}
	}
	if !pt.d.PlanStatus().Planning {
		t.Errorf("the planner stopped")
	}
}

// A disk that was never scanned and can't be read is reported for a
// stream only when the stream left it, its preferred disk, and only up to
// that move.
func TestLookupNeverScannedPreferredDisk(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.space(a, 100<<30, 6<<30)
	pt.probe(10 * time.Second)
	pt.d.UseMedia(ctx, pt.media)
	pt.d.SetCameras(cams())
	pt.space(a, 1<<40, 800<<30)
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, b.ID, MoveOffline)
	movedAt := pt.homes()["cam1_hi"].Since

	l, ok := pt.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{})
	if !ok || len(l.Unavailable) != 1 || l.Unavailable[0].DiskID != b.ID || !l.Unavailable[0].To.Equal(movedAt) {
		t.Fatalf("lookup %+v", l)
	}
	// Asked only for time after the move: Disk 2 can't hold it.
	if l, _ := pt.d.Lookup(ctx, "cam1_hi", movedAt.Add(time.Minute), time.Time{}); len(l.Unavailable) != 0 {
		t.Errorf("after the move: %+v", l)
	}
}

// A disk that drops out holds what the stream recorded there after its
// last scan, up to the move: that is reported too, not only what the
// scan saw, so playback shades it and an export skips it.
func TestLookupScannedBeforeTheMove(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	pt.space(a, 100<<30, 6<<30) // full: the streams go to Disk 2
	pt.probe(10 * time.Second)
	pt.d.UseMedia(ctx, pt.media)
	pt.d.SetCameras(cams())
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	// Disk 2's last scan saw 30 minutes of video; the camera then went
	// on recording there for 20 minutes before the disk dropped out.
	seen := pt.now()
	pt.d.noteScan(ctx, b.ID, b.Path, []store.DiskPath{{Path: "cam1_hi", Files: 30, Bytes: 30 << 20,
		Oldest: seen.Add(-30 * time.Minute), Newest: seen}}, seen)
	pt.advance(20 * time.Minute)
	pt.space(a, 1<<40, 800<<30)
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.missing = true })
	pt.probe(10 * time.Second)
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, b.ID, MoveOffline)
	movedAt := pt.homes()["cam1_hi"].Since

	l, ok := pt.d.Lookup(ctx, "cam1_hi", time.Time{}, time.Time{})
	if !ok || len(l.Unavailable) != 1 {
		t.Fatalf("lookup %+v", l)
	}
	if u := l.Unavailable[0]; u.DiskID != b.ID || !u.From.Equal(seen.Add(-30*time.Minute)) || !u.To.Equal(movedAt) {
		t.Errorf("unavailable %+v, want from %s to %s", u, seen.Add(-30*time.Minute), movedAt)
	}
	// Asked only for the time after the scan, before the move.
	if l, _ := pt.d.Lookup(ctx, "cam1_hi", seen.Add(5*time.Minute), movedAt.Add(-time.Minute)); len(l.Unavailable) != 1 {
		t.Errorf("after the scan: %+v", l)
	}
}

// The volumes for the Add disk dialog: the disk on each, and a warning
// for a disk that may be missing when the server starts.
func TestDiskVolumes(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt, _, root := newAdminTest(t, a, b)
	adminSeams(t, pt.fs, map[string]string{root: "vol:root", b.Path: "vol:b"})
	old := listVolumes
	t.Cleanup(func() { listVolumes = old })
	listVolumes = func() []Volume {
		return []Volume{{Path: "/", Total: 1 << 40}, {Path: root, Total: 1 << 41}, {Path: b.Path, Total: 1 << 42}}
	}
	vols, err := pt.d.DiskVolumes(context.Background())
	if err != nil || len(vols) != 3 {
		t.Fatalf("%+v, %v", vols, err)
	}
	if vols[0].DiskID != 0 || vols[1].DiskID != a.ID || vols[2].DiskID != b.ID || vols[1].FSType != "ext4" {
		t.Errorf("volumes %+v", vols)
	}
	// Disks 1 and 2 are on volumes that are not listed (a separate
	// /home partition, say): they are on none of those listed, not on
	// the one whose path holds their folders.
	listVolumes = func() []Volume { return []Volume{{Path: root, Total: 1 << 41, System: true}} }
	oldVol := VolumeOf
	t.Cleanup(func() { VolumeOf = oldVol })
	VolumeOf = func(dir string) (VolumeInfo, error) {
		if inside(dir, a.Path) || inside(dir, b.Path) {
			return VolumeInfo{FSType: "ext4", IDs: []string{"dev:" + dir}}, nil
		}
		return VolumeInfo{FSType: "ext4", IDs: []string{"dev:root"}}, nil
	}
	if vols, err := pt.d.DiskVolumes(context.Background()); err != nil || len(vols) != 1 || vols[0].DiskID != 0 {
		t.Errorf("unlisted volume: %+v, %v", vols, err)
	}
	// /run/mount/utab, where libmount notes the mounts udisks2 made.
	utab := filepath.Join(t.TempDir(), "utab")
	if err := os.WriteFile(utab, []byte("SRC=/dev/sdb1 TARGET=/mnt/usb\\040disk ROOT=/ OPTS=uhelper=udisks2\n"+
		"SRC=/dev/sdc1 TARGET=/mnt/video ROOT=/ OPTS=x-gvfs-hide\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	udisks := udisksMounts(utab)
	if !udisks["/mnt/usb disk"] || udisks["/mnt/video"] || len(udisks) != 1 {
		t.Errorf("udisks2 mounts %v", udisks)
	}
	if got := udisksMounts(filepath.Join(t.TempDir(), "none")); got != nil {
		t.Errorf("no utab: %v", got)
	}
	linux := mountHints{udisks: udisks}
	for _, c := range []struct {
		goos, path string
		network    bool
		hints      mountHints
		want       string
	}{
		{"linux", "/mnt/video", false, linux, ""},
		{"linux", "/media/sam/USB", false, linux, MountDesktop},
		{"linux", "/run/media/sam/USB", false, linux, MountDesktop},
		{"linux", "/mnt/usb disk", false, linux, MountDesktop},
		{"linux", "/mnt/usb disk", false, mountHints{}, ""},
		{"linux", "/mnt/nas", true, linux, MountNetwork},
		{"darwin", "/Volumes/Video", false, mountHints{}, MountMacOSLogin},
		{"darwin", "/Volumes/Video", false, mountHints{macAutomount: true}, ""},
		{"darwin", "/Volumes/NAS", true, mountHints{macAutomount: true}, MountNetwork},
		{"windows", `E:\`, false, mountHints{}, ""},
	} {
		if got := mountWarning(c.goos, c.path, c.network, c.hints); got != c.want {
			t.Errorf("%s %s %+v: %q, want %q", c.goos, c.path, c.hints, got, c.want)
		}
	}
}

// A disk added with "amaxvms add-disk" or the Admin Tool has its space
// checked by the server (space_checked is null until then), which can
// hold the other disks' upkeep while the write-and-delete test runs: it
// takes no recordings until the check passes. One that shares its space
// with a listed disk is grouped with it; one that can't be checked now is
// checked again later.
func TestToolDiskSpaceChecked(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	b := &store.RecordingDisk{Origin: store.DiskTool}
	pt, c, _ := newAdminTest(t, a, b)
	ctx := context.Background()
	row := func(id int64) store.RecordingDisk {
		t.Helper()
		r, err := pt.s.RecordingDisk(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for start := time.Now(); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Since(start) > 5*time.Second {
				t.Fatalf("%s: not within 5 s", what)
			}
		}
		// The check lets go of the disk once it has saved what it found.
		for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
			pt.d.mu.Lock()
			busy := pt.d.spaceChecking[b.ID]
			pt.d.mu.Unlock()
			if !busy || time.Since(start) > 5*time.Second {
				return
			}
		}
	}

	// Disk 2 can't be read yet: it can't be checked, takes nothing, and
	// is tried again only after toolSpaceAgain.
	volumeOf := VolumeOf
	VolumeOf = func(dir string) (VolumeInfo, error) {
		if dir == b.Path {
			return VolumeInfo{}, notExist(dir)
		}
		return volumeOf(dir)
	}
	pt.probe(10 * time.Second)
	waitFor("the first try", func() bool {
		pt.d.mu.Lock()
		defer pt.d.mu.Unlock()
		_, tried := pt.d.spaceTried[b.ID]
		return tried
	})
	pt.pass(0)
	if r := row(b.ID); r.SpaceChecked != nil || pt.status(b.ID).Takes {
		t.Fatalf("Disk 2 %+v takes %v before its check", r, pt.status(b.ID).Takes)
	}
	VolumeOf = volumeOf
	pt.probe(time.Minute)
	pt.d.mu.Lock()
	again := pt.d.spaceChecking[b.ID]
	pt.d.mu.Unlock()
	if again || row(b.ID).SpaceChecked != nil {
		t.Fatalf("Disk 2 checked again within %s", toolSpaceAgain)
	}

	// Ten minutes on, it is on a disk of its own: it takes recordings.
	spaceTestSeams(t, pt.fs, []string{b.Path}, "")
	pt.probe(toolSpaceAgain)
	waitFor("the check", func() bool { return row(b.ID).SpaceChecked != nil })
	if r := row(b.ID); r.SpaceGroup != nil || row(a.ID).SpaceGroup != nil {
		t.Errorf("grouped: %+v", r)
	}
	pt.pass(0)
	if s := pt.status(b.ID); !s.Takes {
		t.Errorf("Disk 2 %+v, want it to take recordings", s)
	}
	if got := c.of(ChangeUpdated); len(got) != 1 || got[0].DiskID != b.ID {
		t.Errorf("told %+v", c.list)
	}

	// Disk 3, added with a tool too, shares its space with Disk 1: the
	// two are grouped.
	d3 := &store.RecordingDisk{Origin: store.DiskTool, Path: filepath.Join(filepath.Dir(a.Path), "c")}
	if err := pt.s.AddRecordingDisk(ctx, d3); err != nil {
		t.Fatal(err)
	}
	pt.fs.add(d3.Path, marker(d3.UID))
	pt.space(d3, 1<<40, 800<<30)
	spaceTestSeams(t, pt.fs, []string{d3.Path, a.Path}, "")
	if err := pt.d.reload(ctx); err != nil {
		t.Fatal(err)
	}
	b = d3 // waitFor waits for this disk's check
	pt.probe(10 * time.Second)
	waitFor("the shared check", func() bool { return row(d3.ID).SpaceChecked != nil })
	if r, r1 := row(d3.ID), row(a.ID); r.SpaceGroup == nil || *r.SpaceGroup != a.ID || r1.SpaceGroup == nil || *r1.SpaceGroup != a.ID {
		t.Errorf("Disk 3 %+v, Disk 1 %+v: want both in Disk 1's group", r, r1)
	}
	if s := pt.status(d3.ID); s.Group != a.ID {
		t.Errorf("Disk 3 %+v", s)
	}
	if pt.logs.count("is on the same disk as another") != 1 {
		t.Errorf("log %s", pt.logs.b.String())
	}
}
