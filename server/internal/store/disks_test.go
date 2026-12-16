package store

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// diskDir is an absolute folder for a disk in a test; nothing is made.
func diskDir(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func TestRecordingDisks(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if disks, err := s.RecordingDisks(ctx); err != nil || len(disks) != 0 {
		t.Fatalf("a new database has disks: %+v %v", disks, err)
	}
	a := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp, AddedBy: "amy"}
	if err := s.AddRecordingDisk(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if a.ID != 1 || a.Label != "Disk 1" || !ValidDiskUID(a.UID) || a.Mode != DiskRecord || a.AddedAt.IsZero() {
		t.Fatalf("added %+v", a)
	}
	reserve := int64(5 << 30)
	b := RecordingDisk{Path: diskDir(t, "b"), Label: "  Big   disk ", Origin: DiskTool, Reserve: &reserve, FSType: "ext4"}
	if err := s.AddRecordingDisk(ctx, &b); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecordingDisk(ctx, b.ID)
	if err != nil || got.Label != "Big disk" || got.Reserve == nil || *got.Reserve != reserve || got.FSType != "ext4" || got.UID != b.UID || got.Origin != DiskTool {
		t.Fatalf("read back %+v %v", got, err)
	}

	// The same folder or uid can't be added twice; a folder must be a
	// clean full path, and the values ones a disk can have.
	for name, d := range map[string]RecordingDisk{
		"same folder": {Path: a.Path, Origin: DiskApp},
		"same uid":    {Path: diskDir(t, "c"), UID: a.UID, Origin: DiskApp},
	} {
		if err := s.AddRecordingDisk(ctx, &d); !errors.Is(err, ErrDiskTaken) {
			t.Errorf("%s: %v, want ErrDiskTaken", name, err)
		}
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if err := s.AddRecordingDisk(ctx, &RecordingDisk{Path: strings.ToUpper(a.Path), Origin: DiskApp}); !errors.Is(err, ErrDiskTaken) {
			t.Errorf("the same folder in capitals: %v", err)
		}
	}
	neg := int64(-1)
	for name, d := range map[string]RecordingDisk{
		"relative":   {Path: "video", Origin: DiskApp},
		"unclean":    {Path: a.Path + string(filepath.Separator) + ".." + string(filepath.Separator) + "x", Origin: DiskApp},
		"control":    {Path: diskDir(t, "x\ny"), Origin: DiskApp},
		"bad uid":    {Path: diskDir(t, "d"), UID: "ABC", Origin: DiskApp},
		"bad mode":   {Path: diskDir(t, "d"), Mode: "mirror", Origin: DiskApp},
		"bad origin": {Path: diskDir(t, "d"), Origin: "cloud"},
		"reserve":    {Path: diskDir(t, "d"), Origin: DiskApp, Reserve: &neg},
	} {
		if err := s.AddRecordingDisk(ctx, &d); !errors.Is(err, ErrBadDisk) {
			t.Errorf("%s: %v, want ErrBadDisk", name, err)
		}
	}

	// Changes.
	drain, label, moved := DiskDrain, "Video 2", diskDir(t, "b2")
	now := time.Now().UTC().Truncate(time.Millisecond)
	net := true
	got, err = s.UpdateRecordingDisk(ctx, b.ID, DiskPatch{Label: &label, Mode: &drain, SetReserve: true, Path: &moved, Network: &net, SpaceChecked: &now})
	if err != nil || got.Label != label || got.Mode != DiskDrain || got.Reserve != nil || got.Path != moved || !got.Network ||
		got.SpaceChecked == nil || !got.SpaceChecked.Equal(now) {
		t.Fatalf("updated %+v %v", got, err)
	}
	empty := ""
	if got, err = s.UpdateRecordingDisk(ctx, b.ID, DiskPatch{Label: &empty}); err != nil || got.Label != "Disk 2" {
		t.Errorf("default name back: %+v %v", got, err)
	}
	if _, err := s.UpdateRecordingDisk(ctx, b.ID, DiskPatch{Path: &a.Path}); !errors.Is(err, ErrDiskTaken) {
		t.Errorf("moved onto another disk's folder: %v", err)
	}
	bad := "mirror"
	if _, err := s.UpdateRecordingDisk(ctx, b.ID, DiskPatch{Mode: &bad}); !errors.Is(err, ErrBadDisk) {
		t.Errorf("bad mode: %v", err)
	}
	if _, err := s.UpdateRecordingDisk(ctx, 99, DiskPatch{Label: &label}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such disk: %v", err)
	}
	if err := s.SetDiskOffline(ctx, a.ID, &now); err != nil {
		t.Fatal(err)
	}
	group := a.ID
	if err := s.SetDiskSpaceGroup(ctx, b.ID, &group); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskOffline(ctx, 99, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("offline of no such disk: %v", err)
	}
	disks, err := s.RecordingDisks(ctx)
	if err != nil || len(disks) != 2 || disks[0].OfflineSince == nil || !disks[0].OfflineSince.Equal(now) || disks[1].SpaceGroup == nil || *disks[1].SpaceGroup != a.ID {
		t.Fatalf("disks %+v %v", disks, err)
	}
	if err := s.SetDiskOffline(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskSpaceGroup(ctx, b.ID, nil); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RecordingDisk(ctx, a.ID); d.OfflineSince != nil {
		t.Errorf("still offline: %+v", d)
	}
	if d, _ := s.RecordingDisk(ctx, b.ID); d.SpaceGroup != nil {
		t.Errorf("still grouped: %+v", d)
	}

	// Two disks that changed places swap folders.
	if err := s.SwapDiskPaths(ctx, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	da, _ := s.RecordingDisk(ctx, a.ID)
	db, _ := s.RecordingDisk(ctx, b.ID)
	if da.Path != moved || db.Path != a.Path || da.UID != a.UID {
		t.Errorf("after the swap: %+v %+v", da, db)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 1 || log[0].Actor != "server" || log[0].Action != "recording_disk.swap" ||
		log[0].Target != "Disk 1 and Disk 2 changed places: Disk 1 is now at "+moved+", and Disk 2 at "+a.Path {
		t.Errorf("audit %+v", log)
	}
}

// A disk connected at another folder moves there, and the audit log
// says so; a folder another disk has is refused.
func TestRelocateRecordingDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskFlag}
	b := RecordingDisk{Path: diskDir(t, "b"), Origin: DiskApp}
	for _, d := range []*RecordingDisk{&a, &b} {
		if err := s.AddRecordingDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	to := diskDir(t, "e")
	d, err := s.RelocateRecordingDisk(ctx, a.ID, to, "server", "")
	if err != nil || d.Path != to || d.UID != a.UID {
		t.Fatalf("relocated %+v %v", d, err)
	}
	if _, err := s.RelocateRecordingDisk(ctx, a.ID, b.Path, "server", ""); !errors.Is(err, ErrDiskTaken) {
		t.Errorf("onto another disk's folder: %v", err)
	}
	if _, err := s.RelocateRecordingDisk(ctx, 99, diskDir(t, "f"), "server", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such disk: %v", err)
	}
	if _, err := s.RelocateRecordingDisk(ctx, a.ID, "relative", "server", ""); !errors.Is(err, ErrBadDisk) {
		t.Errorf("relative folder: %v", err)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 1 || log[0].Actor != "server" || log[0].Action != "recording_disk.relocate" || log[0].Target != "Disk 1 moved from "+a.Path+" to "+to {
		t.Errorf("audit %+v", log)
	}
}

// Using a disk's folder as it is is audited by who chose it, and takes
// over the recordings of a server named in its marker.
func TestNoteUseFound(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	d := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp}
	if err := s.AddRecordingDisk(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteUseFound(ctx, d, "", "amy", "10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteUseFound(ctx, d, "0123456789abcdef", "amy", "10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteUseFound(ctx, d, "bad id", "amy", ""); !errors.Is(err, ErrBadDisk) {
		t.Errorf("bad server id: %v", err)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{"0123456789abcdef"}) {
		t.Errorf("adopted %v", l)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 2 || log[1].Actor != "amy" || log[1].Action != "recording_disk.use_found" || log[1].IP != "10.0.0.5" ||
		log[1].Target != "Disk 1 at "+d.Path+": the folder is used as it is" ||
		log[0].Target != "Disk 1 at "+d.Path+": the folder is used as it is, and its recordings from server 0123456789abcdef taken over" {
		t.Errorf("audit %+v", log)
	}
}

// Removing a disk leaves its streams without a home or preference for
// it and drops its scans; its id is never used again.
func TestRemoveRecordingDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp}
	b := RecordingDisk{Path: diskDir(t, "b"), Origin: DiskApp}
	for _, d := range []*RecordingDisk{&a, &b} {
		if err := s.AddRecordingDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	if err := s.SetStreamHomes(ctx, []StreamHome{
		{Path: "cam1_hi", DiskID: b.ID, PreferredID: b.ID, Since: t0, Reason: "new"},
		{Path: "cam1_lo", DiskID: a.ID, PreferredID: b.ID, Since: t0, Reason: "offline"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskPaths(ctx, b.ID, b.Path, []DiskPath{{Path: "cam1_hi", Files: 2, Bytes: 100}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRecordingDisk(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRecordingDisk(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed twice: %v", err)
	}
	homes, err := s.StreamHomes(ctx)
	if err != nil || len(homes) != 2 || homes[0].Path != "cam1_hi" || homes[0].DiskID != 0 || homes[0].PreferredID != 0 ||
		homes[1].DiskID != a.ID || homes[1].PreferredID != 0 {
		t.Fatalf("homes after the removal %+v %v", homes, err)
	}
	if paths, err := s.DiskPaths(ctx); err != nil || len(paths) != 0 {
		t.Fatalf("scans of a removed disk %+v %v", paths, err)
	}
	c := RecordingDisk{Path: diskDir(t, "c"), Origin: DiskApp}
	if err := s.AddRecordingDisk(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if c.ID != 3 || c.Label != "Disk 3" {
		t.Errorf("a new disk after removing disk 2 is %d %q", c.ID, c.Label)
	}
	// Even with every disk gone.
	for _, id := range []int64{a.ID, c.ID} {
		if err := s.RemoveRecordingDisk(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	d, made, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "d"), Origin: DiskFirst})
	if err != nil || !made || d.ID != 4 || d.Label != "Disk 4" {
		t.Errorf("first disk after removing all: %+v %v %v", d, made, err)
	}
}

func TestStreamHomesAndScans(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp}
	if err := s.AddRecordingDisk(ctx, &a); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Millisecond)
	t1 := t0.Add(24 * time.Hour)
	if err := s.SetStreamHomes(ctx, []StreamHome{{Path: "cam2_hi", DiskID: a.ID, PreferredID: a.ID, Since: t0, Reason: "new"}}); err != nil {
		t.Fatal(err)
	}
	// A move keeps when the stream first got a home.
	if err := s.SetStreamHomes(ctx, []StreamHome{{Path: "cam2_hi", Since: t1, FirstHomed: t1, Reason: "offline"}, {Path: "cam3_lo", DiskID: a.ID, Since: t1}}); err != nil {
		t.Fatal(err)
	}
	homes, err := s.StreamHomes(ctx)
	if err != nil || len(homes) != 2 {
		t.Fatalf("homes %+v %v", homes, err)
	}
	if h := homes[0]; h.Path != "cam2_hi" || h.DiskID != 0 || h.PreferredID != 0 || !h.Since.Equal(t1) || !h.FirstHomed.Equal(t0) || h.Reason != "offline" {
		t.Errorf("moved %+v", h)
	}
	if h := homes[1]; h.Path != "cam3_lo" || h.DiskID != a.ID || !h.FirstHomed.Equal(t1) {
		t.Errorf("new %+v", h)
	}
	for name, h := range map[string]StreamHome{
		"path":   {Path: "cam1_web", DiskID: a.ID},
		"reason": {Path: "cam1_hi", DiskID: a.ID, Reason: "whim"},
	} {
		if err := s.SetStreamHomes(ctx, []StreamHome{h}); !errors.Is(err, ErrBadDisk) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.SetStreamHomes(ctx, []StreamHome{{Path: "cam4_hi", DiskID: 1, Reason: "new"}, {Path: "cam5_hi", DiskID: 77}}); err == nil {
		t.Error("homed on a disk that isn't there")
	}
	if homes, _ := s.StreamHomes(ctx); len(homes) != 2 {
		t.Errorf("a refused save changed something: %+v", homes)
	}

	// A scan replaces the disk's rows.
	scanned := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SetDiskPaths(ctx, a.ID, a.Path, []DiskPath{
		{Path: "cam2_hi", Files: 3, Bytes: 3000, ProtectedBytes: 1000, Oldest: t0, Newest: t1, DayBytes: 1000},
		{Path: "cam3_lo", Files: 0},
	}, scanned); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskPaths(ctx, a.ID, a.Path, []DiskPath{{Path: "cam2_hi", Files: 4, Bytes: 4000, ProtectedBytes: 1000, Oldest: t0, Newest: t1, DayBytes: 2000}}, scanned); err != nil {
		t.Fatal(err)
	}
	paths, err := s.DiskPaths(ctx)
	if err != nil || len(paths) != 1 {
		t.Fatalf("scans %+v %v", paths, err)
	}
	if p := paths[0]; p.DiskID != a.ID || p.Files != 4 || p.Bytes != 4000 || p.ProtectedBytes != 1000 || !p.Oldest.Equal(t0) || !p.Newest.Equal(t1) ||
		p.DayBytes != 2000 || !p.ScannedAt.Equal(scanned) {
		t.Errorf("scan %+v", p)
	}
	if err := s.SetDiskPaths(ctx, a.ID, a.Path, []DiskPath{{Path: "cam9_lo"}}, scanned); err != nil {
		t.Fatal(err)
	}
	if paths, _ := s.DiskPaths(ctx); len(paths) != 1 || !paths[0].Oldest.IsZero() || !paths[0].Newest.IsZero() {
		t.Errorf("an empty folder's scan %+v", paths)
	}
	// A scan of a folder the disk has left (a swap or a move while it
	// ran) found another disk's recordings: nothing is saved.
	if err := s.SetDiskPaths(ctx, a.ID, diskDir(t, "elsewhere"), []DiskPath{{Path: "cam7_hi", Files: 9}}, scanned.Add(time.Minute)); !errors.Is(err, ErrDiskMoved) {
		t.Errorf("another folder's scan: %v", err)
	}
	if err := s.SetDiskPaths(ctx, 999, a.Path, nil, scanned); !errors.Is(err, ErrNotFound) {
		t.Errorf("a disk that isn't there: %v", err)
	}
	if paths, _ := s.DiskPaths(ctx); len(paths) != 1 || paths[0].Path != "cam9_lo" || !paths[0].ScannedAt.Equal(scanned) {
		t.Errorf("a refused scan changed something: %+v", paths)
	}
}

func TestAdoptedServersAndBalance(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if l, err := s.AdoptedServers(ctx); err != nil || len(l) != 0 {
		t.Fatalf("adopted %v %v", l, err)
	}
	for _, id := range []string{"3f9a1c0d5e7b2a41", "aa00aa00aa00aa00", "3f9a1c0d5e7b2a41"} {
		if err := s.AddAdoptedServer(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddAdoptedServer(ctx, "two words"); !errors.Is(err, ErrBadDisk) {
		t.Errorf("bad id: %v", err)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{"3f9a1c0d5e7b2a41", "aa00aa00aa00aa00"}) {
		t.Errorf("adopted %v", l)
	}
	if at, err := s.RecordingBalanceAt(ctx); err != nil || !at.IsZero() {
		t.Errorf("balance never ran: %v %v", at, err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SetRecordingBalanceAt(ctx, now); err != nil {
		t.Fatal(err)
	}
	if at, err := s.RecordingBalanceAt(ctx); err != nil || !at.Equal(now) {
		t.Errorf("balance at %v %v", at, err)
	}
}

// raise saves raised health problems as the health monitor does.
func raise(t *testing.T, s *Store, keys ...string) {
	t.Helper()
	var list []RaisedHealthProblem
	for i, k := range keys {
		list = append(list, RaisedHealthProblem{Key: k, Severity: "critical", Area: HealthStorage, Title: k,
			Since: time.Date(2026, 12, 1, 10, i, 0, 0, time.UTC)})
	}
	if err := s.SetRaisedHealthProblems(context.Background(), list); err != nil {
		t.Fatal(err)
	}
}

// The first start of this version makes the folder in use the first
// disk: it homes every recorded stream on it, takes over the disk id and
// recordings of another server named in its marker, and renames the
// problems raised about the recordings disk to the disk's, keeping when
// they began (P1, P14).
func TestEnsureFirstDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	raise(t, s, "storage.full", "camera.offline:3", "storage.unreadable", "storage.short:2", "storage.full.other")
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	dir := diskDir(t, "video")
	d, made, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: dir, UID: "6c1e0b9a2f4d8e73", Origin: DiskFlag, Adopted: "0123456789abcdef",
		Streams: []string{"cam1_hi", "cam1_lo", "cam3_hi"}, At: at})
	if err != nil || !made {
		t.Fatalf("first disk: %v %v", made, err)
	}
	if d.ID != 1 || d.UID != "6c1e0b9a2f4d8e73" || d.Path != dir || d.Origin != DiskFlag || d.Label != "Disk 1" || !d.AddedAt.Equal(at) {
		t.Errorf("disk %+v", d)
	}
	homes, err := s.StreamHomes(ctx)
	if err != nil || len(homes) != 3 {
		t.Fatalf("homes %+v %v", homes, err)
	}
	for _, h := range homes {
		if h.DiskID != 1 || h.PreferredID != 1 || !h.Since.Equal(at) || !h.FirstHomed.Equal(at) || h.Reason != "new" {
			t.Errorf("home %+v", h)
		}
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{"0123456789abcdef"}) {
		t.Errorf("adopted %v", l)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 1 || log[0].Actor != "server" || log[0].Action != "recording_disk.adopt" ||
		log[0].Target != "Disk 1 at "+dir+": recordings from server 0123456789abcdef taken over" {
		t.Errorf("audit %+v", log)
	}
	raised, err := s.RaisedHealthProblems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, p := range raised {
		keys = append(keys, p.Key)
		if p.Key == "storage.full:1" && (p.Title != "storage.full" || !p.Since.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) || p.Severity != "critical") {
			t.Errorf("renamed problem lost what it had: %+v", p)
		}
	}
	if want := []string{"storage.full:1", "camera.offline:3", "storage.unreadable:1", "storage.short:2", "storage.full.other"}; !slices.Equal(keys, want) {
		t.Errorf("raised %v, want %v", keys, want)
	}

	// Once there is a disk, nothing changes.
	again, made, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "other"), Origin: DiskFirst, Streams: []string{"cam9_hi"}})
	if err != nil || made || again.ID != 0 {
		t.Errorf("second first disk: %+v %v %v", again, made, err)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 1 {
		t.Errorf("disks %+v", disks)
	}
	if homes, _ := s.StreamHomes(ctx); len(homes) != 3 {
		t.Errorf("homes %+v", homes)
	}

	// Nothing to adopt or rename: a new server.
	n := openTest(t)
	d, made, err = n.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "recordings"), Origin: DiskFirst})
	if err != nil || !made || !ValidDiskUID(d.UID) || d.Origin != DiskFirst {
		t.Fatalf("new server's disk %+v %v %v", d, made, err)
	}
	if l, _ := n.AdoptedServers(ctx); len(l) != 0 {
		t.Errorf("adopted %v", l)
	}
	if log, _ := n.AuditLog(ctx, 10); len(log) != 0 {
		t.Errorf("audit %+v", log)
	}
	if _, _, err := openTest(t).EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "x"), Origin: DiskApp}); !errors.Is(err, ErrBadDisk) {
		t.Errorf("an app disk can't be the first: %v", err)
	}
}

// A problem already raised under the disk's key is not doubled.
func TestEnsureFirstDiskKeepsOneOfEachProblem(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	raise(t, s, "storage.full", "storage.full:1")
	if _, _, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "v"), Origin: DiskFirst}); err != nil {
		t.Fatal(err)
	}
	raised, _ := s.RaisedHealthProblems(ctx)
	if len(raised) != 1 || raised[0].Key != "storage.full:1" || raised[0].Title != "storage.full:1" {
		t.Errorf("raised %+v", raised)
	}
}

// The rename runs at every start, for a disk listed already: a downgrade
// raises the bare keys again, and the upgrade after it takes them up
// under the disk's key, keeping when they began (P14).
func TestRenameDiskProblems(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	d, _, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "v"), Origin: DiskFirst})
	if err != nil {
		t.Fatal(err)
	}
	raise(t, s, "storage.full", "camera.offline:3", "storage.offline")
	if err := s.RenameDiskProblems(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	raised, _ := s.RaisedHealthProblems(ctx)
	var got []string
	for _, p := range raised {
		got = append(got, p.Key)
		if p.Key == "storage.full:1" && (p.Title != "storage.full" || !p.Since.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))) {
			t.Errorf("renamed problem lost what it had: %+v", p)
		}
	}
	if want := []string{"storage.full:1", "camera.offline:3", "storage.offline:1"}; !slices.Equal(got, want) {
		t.Errorf("raised %v, want %v", got, want)
	}
	// Again: nothing changes.
	if err := s.RenameDiskProblems(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.RaisedHealthProblems(ctx); !slices.EqualFunc(again, raised, func(a, b RaisedHealthProblem) bool { return a.Key == b.Key && a.Since.Equal(b.Since) }) {
		t.Errorf("second rename changed %+v to %+v", raised, again)
	}
	// Raised under both keys (a short downgrade): the disk's stays, with
	// when it began.
	raise(t, s, "storage.full:1", "storage.full")
	if err := s.RenameDiskProblems(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if raised, _ := s.RaisedHealthProblems(ctx); len(raised) != 1 || raised[0].Key != "storage.full:1" || raised[0].Title != "storage.full:1" {
		t.Errorf("raised %+v", raised)
	}
	if err := s.RenameDiskProblems(ctx, 0); !errors.Is(err, ErrBadDisk) {
		t.Errorf("disk 0: %v", err)
	}
}

// A -recordings folder that is not listed is added with the server it
// came from, in one step: the disk is never saved without the adopted
// server and the audit entry.
func TestAddFlagDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, _, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "first"), Origin: DiskFirst}); err != nil {
		t.Fatal(err)
	}
	dir := diskDir(t, "flag")
	d := RecordingDisk{Path: dir, UID: "00000000000000aa", Origin: DiskFlag}
	if err := s.AddFlagDisk(ctx, &d, "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if d.ID != 2 || d.Label != "Disk 2" || d.UID != "00000000000000aa" {
		t.Errorf("disk %+v", d)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{"0123456789abcdef"}) {
		t.Errorf("adopted %v", l)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 1 || log[0].Actor != "server" || log[0].Action != "recording_disk.adopt" ||
		log[0].Target != "Disk 2 at "+dir+": recordings from server 0123456789abcdef taken over" {
		t.Errorf("audit %+v", log)
	}
	// Nothing to adopt: only the disk.
	plain := RecordingDisk{Path: diskDir(t, "plain"), Origin: DiskFlag}
	if err := s.AddFlagDisk(ctx, &plain, ""); err != nil || plain.ID != 3 {
		t.Fatalf("plain %+v %v", plain, err)
	}
	if log, _ := s.AuditLog(ctx, 10); len(log) != 1 {
		t.Errorf("audit %+v", log)
	}

	// The adopted server can't be saved: neither is the disk.
	if _, err := s.db.Exec(`UPDATE settings SET value = 'not a list' WHERE key = ?`, adoptedServersKey); err != nil {
		t.Fatal(err)
	}
	broken := RecordingDisk{Path: diskDir(t, "broken"), Origin: DiskFlag}
	if err := s.AddFlagDisk(ctx, &broken, "fedcba9876543210"); err == nil {
		t.Fatal("added without its server")
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 3 {
		t.Errorf("disks %+v", disks)
	}
	if log, _ := s.AuditLog(ctx, 10); len(log) != 1 {
		t.Errorf("audit %+v", log)
	}
	for _, bad := range []struct {
		d       RecordingDisk
		adopted string
	}{
		{RecordingDisk{Path: diskDir(t, "app"), Origin: DiskApp}, ""},
		{RecordingDisk{Path: diskDir(t, "id"), Origin: DiskFlag}, "a b"},
	} {
		if err := s.AddFlagDisk(ctx, &bad.d, bad.adopted); !errors.Is(err, ErrBadDisk) {
			t.Errorf("%+v %q: %v", bad.d, bad.adopted, err)
		}
	}
	if err := s.AddFlagDisk(ctx, &RecordingDisk{Path: dir, Origin: DiskFlag}, ""); !errors.Is(err, ErrDiskTaken) {
		t.Errorf("listed folder: %v", err)
	}
}

// First-run setup replaces the disk the server started with, which can
// hold no camera's recordings, while no one has signed in.
func TestSetFirstDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	first, _, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "recordings"), Origin: DiskFirst})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskPaths(ctx, first.ID, first.Path, []DiskPath{{Path: "cam1_hi", Files: 1}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskOffline(ctx, first.ID, ptrTime(time.Now())); err != nil {
		t.Fatal(err)
	}
	chosen := diskDir(t, "chosen")
	d, err := s.SetFirstDisk(ctx, FirstDisk{Path: chosen, UID: "00112233445566ff", Origin: DiskSetup, Adopted: "feedfacefeedface", Streams: []string{"cam1_hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != first.ID || d.Path != chosen || d.UID != "00112233445566ff" || d.Origin != DiskSetup || d.OfflineSince != nil || d.Label != "Disk 1" {
		t.Errorf("setup disk %+v", d)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 1 {
		t.Errorf("disks %+v", disks)
	}
	if paths, _ := s.DiskPaths(ctx); len(paths) != 0 {
		t.Errorf("the old folder's scans are kept: %+v", paths)
	}
	if homes, _ := s.StreamHomes(ctx); len(homes) != 1 || homes[0].DiskID != d.ID {
		t.Errorf("homes %+v", homes)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{"feedfacefeedface"}) {
		t.Errorf("adopted %v", l)
	}
	// Picking again before the first account exists.
	if d, err = s.SetFirstDisk(ctx, FirstDisk{Path: first.Path, Origin: DiskSetup}); err != nil || d.Path != first.Path || d.UID == "00112233445566ff" {
		t.Errorf("picked again: %+v %v", d, err)
	}
	if _, err := s.AddUser(ctx, "amy", "correct horse battery", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetFirstDisk(ctx, FirstDisk{Path: chosen, Origin: DiskSetup}); !errors.Is(err, ErrSetupDone) {
		t.Errorf("after setup: %v", err)
	}
	// A server set up from scratch with no disk yet gets one.
	n := openTest(t)
	if d, err := n.SetFirstDisk(ctx, FirstDisk{Path: chosen, Origin: DiskSetup}); err != nil || d.ID != 1 || d.Path != chosen {
		t.Errorf("setup on an empty list: %+v %v", d, err)
	}
	two := openTest(t)
	for _, name := range []string{"a", "b"} {
		if err := two.AddRecordingDisk(ctx, &RecordingDisk{Path: diskDir(t, name), Origin: DiskApp}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := two.SetFirstDisk(ctx, FirstDisk{Path: chosen, Origin: DiskSetup}); !errors.Is(err, ErrSetupDone) {
		t.Errorf("with two disks: %v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// diskState sets up a server's recording disk state: one disk, a home,
// a scan, and the disk settings.
func diskState(t *testing.T, s *Store, name string) RecordingDisk {
	t.Helper()
	ctx := context.Background()
	d, _, err := s.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, name), Origin: DiskFirst, Streams: []string{"cam1_hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDiskPaths(ctx, d.ID, d.Path, []DiskPath{{Path: "cam1_hi", Files: 1, Bytes: 10}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAdoptedServer(ctx, name+"0000"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecordingBalanceAt(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	return d
}

// diskRows is a server's recording disk state, for comparing.
func diskRows(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	disks, err := s.RecordingDisks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	homes, _ := s.StreamHomes(ctx)
	paths, _ := s.DiskPaths(ctx)
	adopted, _ := s.AdoptedServers(ctx)
	at, _ := s.RecordingBalanceAt(ctx)
	var out []string
	for _, d := range disks {
		out = append(out, d.UID+" "+d.Path+" "+d.Label)
	}
	for _, h := range homes {
		out = append(out, h.Path)
	}
	for _, p := range paths {
		out = append(out, p.Path)
	}
	return strings.Join(append(out, strings.Join(adopted, ","), at.String()), "|")
}

// Recording disks describe the server's own computer: a backup leaves
// them out, and a restore keeps the server's, on the same server or
// another, whatever the backup file holds (D3, section 5.4).
func TestBackupAndRestoreKeepTheServersRecordingDisks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	mine := diskState(t, s, "mine")
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	// The backup holds none of it.
	staged := t.TempDir()
	if _, err := StageRestore(ctx, staged, data, "correct horse", RestoredBy{Actor: "amy"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := ApplyRestore(staged); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	fresh, err := Open(staged)
	if err != nil {
		t.Fatal(err)
	}
	if got := diskRows(t, fresh); got != "|0001-01-01 00:00:00 +0000 UTC" {
		t.Errorf("a server restored on a new computer has the backup's disks: %s", got)
	}
	fresh.Close()

	// The disk moves and is joined by another after the backup: the
	// restore keeps what the server has now.
	other := RecordingDisk{Path: diskDir(t, "other"), Origin: DiskApp}
	if err := s.AddRecordingDisk(ctx, &other); err != nil {
		t.Fatal(err)
	}
	moved := diskDir(t, "moved")
	if _, err := s.UpdateRecordingDisk(ctx, mine.ID, DiskPatch{Path: &moved}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRecordingDisk(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	want := diskRows(t, s)
	r := restoreInto(t, s, dir, data)
	if got := diskRows(t, r); got != want {
		t.Errorf("after the restore:\n got %s\nwant %s", got, want)
	}
	// The removed disk's id is not used again.
	next := RecordingDisk{Path: diskDir(t, "next"), Origin: DiskApp}
	if err := r.AddRecordingDisk(ctx, &next); err != nil || next.ID != 3 {
		t.Errorf("next disk %+v %v", next, err)
	}
	noBrokenLinks(t, r)

	// A backup from another server: the server keeps its own.
	theirs := t.TempDir()
	o, err := Open(theirs)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	diskState(t, o, "theirs")
	data2, _, err := o.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	ts, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	diskState(t, ts, "target")
	want = diskRows(t, ts)
	r2 := restoreInto(t, ts, target, data2)
	if got := diskRows(t, r2); got != want {
		t.Errorf("restored onto another server:\n got %s\nwant %s", got, want)
	}
}

// A restore staged with disks in the backup's database (which a backup
// never has) still keeps only the server's.
func TestRestoreDropsDisksInTheBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	diskState(t, s, "server")
	want := diskRows(t, s)
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StageRestore(ctx, dir, data, "correct horse", RestoredBy{Actor: "amy"}); err != nil {
		t.Fatal(err)
	}
	// Put a foreign disk into the staged database, as a crafted file could.
	staged, err := Open(filepath.Join(dir, restoreDir))
	if err != nil {
		t.Fatal(err)
	}
	diskState(t, staged, "crafted")
	staged.Close()
	s.Close()
	if ok, err := ApplyRestore(dir); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := diskRows(t, r); got != want {
		t.Errorf("after the restore:\n got %s\nwant %s", got, want)
	}
}

// The Admin Tool backs up the folder of a server that may not have run
// this version yet, with no recording disk tables.
func TestBackupFolderBeforeRecordingDisks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range diskTables {
		if _, err := s.db.Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	data, _, err := BackupFolder(ctx, dir, "correct horse", "0.19.1")
	if err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, nil, t.TempDir(), data)
	if disks, err := r.RecordingDisks(ctx); err != nil || len(disks) != 0 {
		t.Errorf("disks %+v %v", disks, err)
	}
}

// A backup carries no disk ids either: a server restored from one
// numbers its disks after its own, and with none of its own makes Disk 1
// (D3, D7).
func TestRestoreKeepsTheServersDiskIDs(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"a", "b", "c"} {
		if err := s.AddRecordingDisk(ctx, &RecordingDisk{Path: diskDir(t, name), Origin: DiskApp}); err != nil {
			t.Fatal(err)
		}
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	seq := func(r *Store) int64 {
		return one(t, r, `SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'recording_disks'), 0)`)
	}

	// Into a data folder the server has not run in yet (an Admin Tool or
	// command-line restore), or with a restore staged by 0.19.x.
	r := restoreInto(t, nil, t.TempDir(), data)
	if n := seq(r); n != 0 {
		t.Errorf("the backup's disk ids came with it: sequence %d", n)
	}
	d, made, err := r.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "new"), Origin: DiskFirst})
	if err != nil || !made || d.ID != 1 || d.Label != "Disk 1" {
		t.Errorf("first disk of the restored server: %+v %v %v", d, made, err)
	}

	// Onto a server with Disk 1: its next disk is Disk 2.
	dir := t.TempDir()
	o, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "own"), Origin: DiskFirst}); err != nil {
		t.Fatal(err)
	}
	r = restoreInto(t, o, dir, data)
	next := RecordingDisk{Path: diskDir(t, "next"), Origin: DiskApp}
	if err := r.AddRecordingDisk(ctx, &next); err != nil || next.ID != 2 || next.Label != "Disk 2" {
		t.Errorf("next disk %+v %v", next, err)
	}

	// A staged database that has the ids anyway, as a file made by hand
	// could, with no server database and with one.
	for _, withServer := range []bool{false, true} {
		dir := t.TempDir()
		var srv *Store
		if withServer {
			if srv, err = Open(dir); err != nil {
				t.Fatal(err)
			}
			if _, _, err := srv.EnsureFirstDisk(ctx, FirstDisk{Path: diskDir(t, "own"), Origin: DiskFirst}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := StageRestore(ctx, dir, data, "correct horse", RestoredBy{Actor: "amy"}); err != nil {
			t.Fatal(err)
		}
		staged, err := Open(filepath.Join(dir, restoreDir))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"x", "y", "z", "w"} {
			if err := staged.AddRecordingDisk(ctx, &RecordingDisk{Path: diskDir(t, name), Origin: DiskApp}); err != nil {
				t.Fatal(err)
			}
		}
		staged.Close()
		if srv != nil {
			srv.Close()
		}
		if ok, err := ApplyRestore(dir); !ok || err != nil {
			t.Fatalf("apply %v %v", ok, err)
		}
		r, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := int64(1)
		if withServer {
			want = 2
		}
		d := RecordingDisk{Path: diskDir(t, "after"), Origin: DiskApp}
		if err := r.AddRecordingDisk(ctx, &d); err != nil || d.ID != want {
			t.Errorf("with a server database %v: next disk %+v %v, want id %d", withServer, d, err, want)
		}
		r.Close()
	}
}

// An older database gets the exports columns; its rows asked for what
// they cover and had no gaps.
func TestExportsColumnsAddedToAnOldDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddExport(ctx, &Export{CameraID: 1, CameraName: "Gate", Start: time.Now().Add(-time.Hour), End: time.Now(), Stream: "hi",
		SHA256: strings.Repeat("ab", 32), By: "amy", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"asked_start_ms", "asked_end_ms", "gaps"} {
		if _, err := s.db.Exec(`ALTER TABLE exports DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var nulls, empty int64
	if err := s.db.QueryRow(`SELECT count(*) FROM exports WHERE asked_start_ms IS NULL AND asked_end_ms IS NULL`).Scan(&nulls); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM exports WHERE gaps = ''`).Scan(&empty); err != nil {
		t.Fatal(err)
	}
	if nulls != 1 || empty != 1 {
		t.Errorf("old rows: %d without asked times, %d without gaps", nulls, empty)
	}
	if got, err := s.ExportsWithHash(ctx, strings.Repeat("ab", 32)); err != nil || len(got) != 1 {
		t.Errorf("exports %+v %v", got, err)
	}
}

// A disk's drop-outs and its being unstable are saved, and read back, so
// a restart keeps them; a v0.20.0 database gets the columns, with none.
func TestDiskDropOutsSaved(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := RecordingDisk{Path: filepath.Join(t.TempDir(), "video"), Origin: DiskFirst}
	if err := s.AddRecordingDisk(ctx, &d); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"drop_outs", "unstable_until"} {
		if _, err := s.db.Exec(`ALTER TABLE recording_disks DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.RecordingDisk(ctx, d.ID); err != nil || got.DropOuts != nil || got.UnstableUntil != nil {
		t.Fatalf("after the upgrade: %+v %v", got, err)
	}
	at := time.Date(2026, 12, 16, 13, 40, 45, 0, time.UTC)
	drops := []time.Time{at, at.Add(10 * time.Minute), at.Add(17 * time.Minute)}
	until := drops[2].Add(time.Hour)
	if err := s.SetDiskDropOuts(ctx, d.ID, drops, &until); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecordingDisk(ctx, d.ID)
	if err != nil || len(got.DropOuts) != 3 || !got.DropOuts[2].Equal(drops[2]) || got.UnstableUntil == nil || !got.UnstableUntil.Equal(until) {
		t.Fatalf("saved: %+v %v", got, err)
	}
	if err := s.SetDiskDropOuts(ctx, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RecordingDisk(ctx, d.ID); err != nil || got.DropOuts != nil || got.UnstableUntil != nil {
		t.Errorf("cleared: %+v %v", got, err)
	}
	if err := s.SetDiskDropOuts(ctx, d.ID+1, drops, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such disk: %v", err)
	}
}

// The planner saves its moves and drops the paths no camera records any
// more in one step; a refused save changes nothing.
func TestSaveStreamHomes(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp}
	b := RecordingDisk{Path: diskDir(t, "b"), Origin: DiskApp}
	for _, d := range []*RecordingDisk{&a, &b} {
		if err := s.AddRecordingDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	if err := s.SaveStreamHomes(ctx, []StreamHome{
		{Path: "cam1_hi", DiskID: a.ID, PreferredID: a.ID, Since: t0, Reason: "new"},
		{Path: "cam2_hi", DiskID: a.ID, PreferredID: a.ID, Since: t0, Reason: "new"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	t1 := t0.Add(time.Minute)
	if err := s.SaveStreamHomes(ctx, []StreamHome{{Path: "cam1_hi", DiskID: b.ID, PreferredID: a.ID, Since: t1, Reason: "offline"}}, []string{"cam2_hi", "cam9_lo"}); err != nil {
		t.Fatal(err)
	}
	homes, err := s.StreamHomes(ctx)
	if err != nil || len(homes) != 1 {
		t.Fatalf("homes %+v %v", homes, err)
	}
	if h := homes[0]; h.Path != "cam1_hi" || h.DiskID != b.ID || h.PreferredID != a.ID || !h.Since.Equal(t1) || !h.FirstHomed.Equal(t0) || h.Reason != "offline" {
		t.Errorf("moved %+v", h)
	}
	// A bad row: the paths are not dropped either.
	if err := s.SaveStreamHomes(ctx, []StreamHome{{Path: "cam1_hi", DiskID: a.ID, Reason: "whim"}}, []string{"cam1_hi"}); !errors.Is(err, ErrBadDisk) {
		t.Fatalf("bad reason: %v", err)
	}
	if homes, _ := s.StreamHomes(ctx); len(homes) != 1 || homes[0].DiskID != b.ID {
		t.Errorf("a refused save changed something: %+v", homes)
	}
}

// A disk added in the app is listed with its audit entry, and the server
// named in its folder's marker is taken over in the same step; one that
// waits for access says so until the server can write to it.
func TestAddAppDisk(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	d := RecordingDisk{Path: diskDir(t, "a"), Origin: DiskApp, FSType: "ext4", AwaitAccess: true}
	if err := s.AddAppDisk(ctx, &d, "9999888877776666", "sam", "10.0.0.9"); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecordingDisk(ctx, d.ID)
	if err != nil || !got.AwaitAccess || got.AddedBy != "sam" || got.FSType != "ext4" || got.Label != "Disk 1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if ids, _ := s.AdoptedServers(ctx); len(ids) != 1 || ids[0] != "9999888877776666" {
		t.Errorf("adopted %v", ids)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) != 2 || log[1].Action != "recording_disk.add" || log[1].Target != "Disk 1 at "+d.Path || log[0].Action != "recording_disk.adopt" || log[0].IP != "10.0.0.9" {
		t.Errorf("audit %+v", log)
	}
	no := false
	if got, err := s.UpdateRecordingDisk(ctx, d.ID, DiskPatch{AwaitAccess: &no}); err != nil || got.AwaitAccess {
		t.Errorf("no longer waiting: %+v, %v", got, err)
	}
	flag := RecordingDisk{Path: diskDir(t, "b"), Origin: DiskFlag}
	if err := s.AddAppDisk(ctx, &flag, "", "sam", ""); !errors.Is(err, ErrBadDisk) {
		t.Errorf("origin flag: %v", err)
	}
	again := RecordingDisk{Path: d.Path, Origin: DiskApp}
	if err := s.AddAppDisk(ctx, &again, "", "sam", ""); !errors.Is(err, ErrDiskTaken) {
		t.Errorf("the same folder: %v", err)
	}
	if log, _ := s.AuditLog(ctx, 10); len(log) != 2 {
		t.Errorf("a refused add is audited: %+v", log)
	}
}

// The incidents that keep video through bookmarks.
func TestIncidentsOfBookmarks(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	b1 := Bookmark{CameraID: 1, Start: at, Note: "gate"}
	b2 := Bookmark{CameraID: 2, Start: at, Note: "door"}
	for _, b := range []*Bookmark{&b1, &b2} {
		if err := s.AddBookmark(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	in := Incident{Title: "Break-in", Priority: 2, Owner: "sam", CreatedBy: "sam"}
	if _, err := s.CreateIncident(ctx, &in, []IncidentItem{{Type: IncidentBookmark, RefID: b1.ID, AddedBy: "sam"}}, at); err != nil {
		t.Fatal(err)
	}
	got, err := s.IncidentsOfBookmarks(ctx, []int64{b1.ID, b2.ID})
	if err != nil || len(got) != 1 || got[0].ID != in.ID || got[0].Title != "Break-in" || got[0].Status != IncidentOpen {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := s.IncidentsOfBookmarks(ctx, []int64{b2.ID}); err != nil || len(got) != 0 {
		t.Errorf("bookmark in none: %+v, %v", got, err)
	}
	if got, err := s.IncidentsOfBookmarks(ctx, nil); err != nil || got != nil {
		t.Errorf("none asked: %+v, %v", got, err)
	}
}
