package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// testServerID is the server's id in the disk tests' data folders.
const testServerID = "0123456789abcdef0123456789abcdef"

// diskSetup is a server's data folder for the disk tools' tests: its
// database lists the first disk, <data>/recordings, marked as the
// server's.
type diskSetup struct {
	data  string
	first store.RecordingDisk
	svc   *fakeService
	tool  diskTool
	// vols are the volumes folders are on, by the folder at their top;
	// a folder under none is a volume of its own.
	vols map[string]media.VolumeInfo
}

func newDiskSetup(t *testing.T) *diskSetup {
	t.Helper()
	ctx := context.Background()
	// The tests' folders are in the system's temporary folder, which the
	// tools would not give the server's account.
	oldSys, oldVol := systemDirs, media.VolumeOf
	systemDirs = []string{}
	ds := &diskSetup{data: t.TempDir(), vols: map[string]media.VolumeInfo{}}
	media.VolumeOf = func(dir string) (media.VolumeInfo, error) {
		top := ""
		for p := range ds.vols {
			if (dir == p || strings.HasPrefix(dir, p+string(filepath.Separator))) && len(p) > len(top) {
				top = p
			}
		}
		if top == "" {
			return media.VolumeInfo{IDs: []string{"vol:" + dir}, FSType: "ext4"}, nil
		}
		return ds.vols[top], nil
	}
	t.Cleanup(func() { systemDirs, media.VolumeOf = oldSys, oldVol })

	os.WriteFile(filepath.Join(ds.data, "install.id"), []byte(testServerID+"\n"), 0o600)
	s, err := store.Open(ds.data)
	if err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(ds.data, "recordings")
	first, _, err := s.EnsureFirstDisk(ctx, store.FirstDisk{Path: rec, Origin: store.DiskFirst})
	if err == nil {
		// First-run setup is done.
		store.SetBcryptCostForTests(4)
		_, err = s.AddUser(ctx, "admin", "a long password 1", store.RoleAdmin)
	}
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rec, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := media.WriteMarker(rec, media.Marker{Server: testServerID, Disk: first.UID}); err != nil {
		t.Fatal(err)
	}
	// The data folder and its recordings are one volume.
	ds.vols[ds.data] = media.VolumeInfo{IDs: []string{"vol:data"}, FSType: "ext4"}
	ds.first = first
	ds.svc = &fakeService{account: media.ServiceAccount{Name: "amaxvms"}}
	ds.tool = newDiskTool(ds.svc, serviceConfig{DataDir: ds.data})
	return ds
}

// db opens the data folder's database for a look.
func (ds *diskSetup) db(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(ds.data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// refusal is the code of a *media.FolderError, or "" for another error.
func refusal(err error) string {
	var fe *media.FolderError
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

func TestAddDisk(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	// A folder that is not there yet, on a disk of its own.
	disk2 := t.TempDir()
	dir := filepath.Join(disk2, "Amax VMS Recordings")
	got, err := ds.tool.add(ctx, toolAdd{Path: dir + string(filepath.Separator), Label: " Video 2 "})
	if err != nil {
		t.Fatal(err)
	}
	if got.Given || got.Adopted != "" || got.Disk.Label != "Video 2" || got.Disk.Path != dir {
		t.Errorf("added %+v", got)
	}
	s := ds.db(t)
	row, err := s.RecordingDisk(ctx, got.Disk.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Listed as added with a tool, waiting for access, and not taking
	// recordings until the server has checked its space.
	if row.Origin != store.DiskTool || !row.AwaitAccess || row.SpaceChecked != nil || row.AddedBy != toolActor || row.FSType != "ext4" {
		t.Errorf("row %+v", row)
	}
	m, err := media.ReadMarker(dir)
	if err != nil || m.Server != testServerID || m.Disk != row.UID {
		t.Errorf("marker %+v %v", m, err)
	}
	if !slices.Equal(ds.svc.given, []string{dir}) {
		t.Errorf("given %q", ds.svc.given)
	}
	for _, p := range []string{filepath.Join(dir, media.RecordingsMarker), filepath.Join(ds.data, "amaxvms.db")} {
		if !slices.Contains(ds.svc.owned, p) {
			t.Errorf("%s not given to the service's account: %q", p, ds.svc.owned)
		}
	}
	audit, _, err := s.AuditEntries(ctx, store.AuditFilter{Action: "recording_disk."})
	if err != nil || len(audit) != 1 || audit[0].Action != "recording_disk.add" || audit[0].Actor != toolActor || audit[0].IP != "local" {
		t.Errorf("audit %+v %v", audit, err)
	}

	// Run again (the grant advice's command for a disk still waiting for
	// access), it only gives the folder again.
	ds.svc.given = nil
	again, err := ds.tool.add(ctx, toolAdd{Path: dir})
	if err != nil || !again.Given || again.Disk.ID != row.ID || !slices.Equal(ds.svc.given, []string{dir}) {
		t.Errorf("again %+v %v given %q", again, err, ds.svc.given)
	}
	if rows, _ := s.RecordingDisks(ctx); len(rows) != 2 {
		t.Errorf("%d disks", len(rows))
	}

	// Another server's recordings are taken over only when asked.
	disk3 := t.TempDir()
	media.WriteMarker(disk3, media.Marker{Server: "otherserver0000000000000000000000"})
	os.WriteFile(filepath.Join(disk3, "seg.mp4"), []byte("x"), 0o600)
	if _, err := ds.tool.add(ctx, toolAdd{Path: disk3}); refusal(err) != media.FolderForeign {
		t.Errorf("foreign: %v", err)
	}
	got, err = ds.tool.add(ctx, toolAdd{Path: disk3, Adopt: true})
	if err != nil || got.Adopted != "otherserver0000000000000000000000" {
		t.Fatalf("adopt %+v %v", got, err)
	}
	if ad, _ := s.AdoptedServers(ctx); !slices.Equal(ad, []string{"otherserver0000000000000000000000"}) {
		t.Errorf("adopted %q", ad)
	}
	if m, _ := media.ReadMarker(disk3); m.Server != testServerID || m.Disk != got.Disk.UID {
		t.Errorf("adopted marker %+v", m)
	}
}

func TestAddDiskRefusals(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "photo.jpg"), []byte("x"), 0o600)
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, []byte("x"), 0o600)
	// A folder on the data folder's disk: one disk per space.
	same := filepath.Join(ds.data, "more")
	// The first disk's marker found at another folder: the disk has
	// moved, which the app sorts out.
	moved := t.TempDir()
	media.WriteMarker(moved, media.Marker{Server: testServerID, Disk: ds.first.UID})
	// A folder whose disk is not connected.
	gone := filepath.Join(t.TempDir(), "missing", "video")
	for _, c := range []struct {
		path, code string
	}{
		{"relative/video", media.FolderBadPath},
		{"/mnt/video\n2", media.FolderBadPath},
		{file, media.FolderBadPath},
		{full, media.FolderNotEmpty},
		{same, media.FolderSameDisk},
		{moved, media.FolderAlreadyAdded},
		{filepath.Join(ds.data, "recordings", "cam1"), media.FolderNested},
		{gone, media.FolderNotConnected},
	} {
		if _, err := ds.tool.add(ctx, toolAdd{Path: c.path}); refusal(err) != c.code {
			t.Errorf("%q: %v, want %s", c.path, err, c.code)
		}
	}
	if len(ds.svc.given) != 0 {
		t.Errorf("given %q", ds.svc.given)
	}
	if rows, _ := ds.db(t).RecordingDisks(ctx); len(rows) != 1 {
		t.Errorf("%d disks", len(rows))
	}
	// A listed disk's own folder is given to the server's account again
	// (one that is the account's already is left as it is).
	rec := filepath.Join(ds.data, "recordings")
	if got, err := ds.tool.add(ctx, toolAdd{Path: rec}); err != nil || !got.Given || got.Disk.ID != ds.first.ID || !slices.Equal(ds.svc.given, []string{rec}) {
		t.Errorf("listed disk: %+v %v given %q", got, err, ds.svc.given)
	}
	// A data folder the server has not started in.
	none := newDiskTool(ds.svc, serviceConfig{DataDir: t.TempDir()})
	if _, err := none.add(ctx, toolAdd{Path: t.TempDir()}); !errors.Is(err, errNoDatabase) {
		t.Errorf("no database: %v", err)
	}
}

// The tools can't give a folder on a network share or a disk with no
// owners of its own: they say what an administrator does instead
// (section 14.2), and change nothing.
func TestAddDiskGrantNeeded(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the advice is Linux's")
	}
	ctx := context.Background()
	ds := newDiskSetup(t)
	nas, usb := t.TempDir(), t.TempDir()
	ds.vols[nas] = media.VolumeInfo{IDs: []string{"vol:nas"}, FSType: "nfs4", Network: true, Source: "nas:/video", Mount: nas}
	ds.vols[usb] = media.VolumeInfo{IDs: []string{"vol:usb"}, FSType: "exfat", Source: "/dev/sdz1", Mount: usb}
	ds.svc.account = media.ServiceAccount{Name: "amaxvms", UID: "4242", GID: "4243"}
	for _, c := range []struct {
		dir, kind, text string
	}{
		{filepath.Join(nas, "amaxvms"), media.GrantShare, "let user id 4242 write to this folder"},
		{filepath.Join(usb, "amaxvms"), media.GrantMount, "has no owners"},
	} {
		_, err := ds.tool.add(ctx, toolAdd{Path: c.dir})
		var g *grantNeeded
		if !errors.As(err, &g) || g.Grant.Kind != c.kind || !strings.Contains(g.Grant.Text, c.text) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: %v", c.dir, err)
			continue
		}
		if c.kind == media.GrantMount && !strings.Contains(g.Grant.Command, "exfat uid=amaxvms,gid=amaxvms") {
			t.Errorf("mount line %q", g.Grant.Command)
		}
		if _, err := os.Stat(c.dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s made: %v", c.dir, err)
		}
	}
	if rows, _ := ds.db(t).RecordingDisks(ctx); len(rows) != 1 || len(ds.svc.given) != 0 {
		t.Errorf("%d disks, given %q", len(rows), ds.svc.given)
	}

	// Mounted with the server's account as owner already, it is added,
	// and left as it is.
	ds.svc.account.UID = strconv.Itoa(os.Getuid())
	got, err := ds.tool.add(ctx, toolAdd{Path: usb + string(filepath.Separator) + "amaxvms"})
	if err != nil || got.Disk.FSType != "exfat" || len(ds.svc.given) != 0 {
		t.Errorf("owned mount: %+v %v given %q", got, err, ds.svc.given)
	}
	// An NFS share keeps real owners: a folder there that is the
	// account's does not make what the tool makes in it the account's.
	_, err = ds.tool.add(ctx, toolAdd{Path: filepath.Join(nas, "amaxvms")})
	if g := (*grantNeeded)(nil); !errors.As(err, &g) || g.Grant.Kind != media.GrantShare {
		t.Errorf("owned NFS share: %v", err)
	}
	if _, err := os.Stat(filepath.Join(nas, "amaxvms")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made on the NFS share: %v", err)
	}
}

func TestListDisks(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	s := ds.db(t)
	add := func(dir string, await bool) store.RecordingDisk {
		t.Helper()
		d := store.RecordingDisk{Path: dir, Origin: store.DiskTool, AwaitAccess: await, FSType: "ext4"}
		if err := s.AddAppDisk(ctx, &d, "", toolActor, "local"); err != nil {
			t.Fatal(err)
		}
		return d
	}
	waiting := add(filepath.Join(t.TempDir(), "video"), true)
	gone := add(filepath.Join(t.TempDir(), "unplugged"), false)
	swapped := add(t.TempDir(), false)
	media.WriteMarker(swapped.Path, media.Marker{Server: testServerID, Disk: "fedcba9876543210"})
	unmarked := add(t.TempDir(), false)
	oldest := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	if err := s.SetDiskPaths(ctx, ds.first.ID, ds.first.Path, []store.DiskPath{
		{Path: "cam1", Files: 3, Bytes: 3e9, Oldest: oldest, Newest: newest.Add(-time.Hour)},
		{Path: "cam2", Files: 1, Bytes: 1e9, Oldest: oldest.Add(time.Hour), Newest: newest},
	}, newest); err != nil {
		t.Fatal(err)
	}

	list, err := ds.tool.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("%d disks", len(list))
	}
	want := map[int64]string{ds.first.ID: "ok", waiting.ID: "waiting", gone.ID: "not_connected", swapped.ID: "wrong_disk", unmarked.ID: "not_connected"}
	for _, d := range list {
		if d.State != want[d.ID] {
			t.Errorf("%s: %s (%s), want %s", d.Label, d.State, d.Detail, want[d.ID])
		}
	}
	first := list[0]
	if first.ID != ds.first.ID || !first.InUse || first.Fixed || !first.SpaceChecked || first.Total == 0 ||
		first.RecordingsBytes != 4e9 || !first.Oldest.Equal(oldest) || !first.Newest.Equal(newest) {
		t.Errorf("first %+v", first)
	}
	w := list[1]
	if w.Grant == nil || w.Grant.Kind != media.GrantCommand || !strings.Contains(w.Grant.Command, " add-disk ") || w.SpaceChecked || w.InUse {
		t.Errorf("waiting %+v %+v", w, w.Grant)
	}

	var out bytes.Buffer
	if err := printDisks(&out, list, false); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"connected, in use", "4.0 GB (2026-11-01 to 2026-12-15)", "waiting for access",
		"another disk is connected there", "not connected (its folder can't be found)", "add-disk " + shellWordForTest(waiting.Path)} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("list lacks %q:\n%s", s, out.String())
		}
	}
	out.Reset()
	if err := printDisks(&out, list, true); err != nil {
		t.Fatal(err)
	}
	var j struct{ Disks []toolDisk }
	if err := json.Unmarshal(out.Bytes(), &j); err != nil || len(j.Disks) != 5 {
		t.Errorf("json %v %s", err, out.String())
	}
	out.Reset()
	printDisks(&out, nil, false)
	if !strings.Contains(out.String(), "no recording disks yet") {
		t.Errorf("empty list: %s", out.String())
	}

	// -recordings names the folder in use: it is fixed.
	fixed := newDiskTool(ds.svc, serviceConfig{DataDir: ds.data, Exe: "/usr/bin/amaxvms",
		args: []string{"serve", "-data", ds.data, "-recordings", ds.first.Path}})
	if fixed.inUse != ds.first.Path || !fixed.fixed {
		t.Errorf("in use %q fixed %v", fixed.inUse, fixed.fixed)
	}
}

// shellWordForTest is a folder as the advice's command line quotes it.
func shellWordForTest(p string) string {
	if runtime.GOOS == "windows" {
		return `"` + p + `"`
	}
	if strings.ContainsAny(p, " '") {
		return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	return p
}

// The database, which the server's account can write, may name any
// folder: a listed disk's folder is given only after the rules on a
// folder's path (section 14.1), whatever its origin.
func TestAddDiskListedSystemFolder(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	sys := t.TempDir()
	systemDirs = []string{sys}
	path, await := sys, true
	if _, err := ds.db(t).UpdateRecordingDisk(ctx, ds.first.ID, store.DiskPatch{Path: &path, AwaitAccess: &await}); err != nil {
		t.Fatal(err)
	}
	var fe *media.FolderError
	if _, err := ds.tool.add(ctx, toolAdd{Path: sys}); !errors.As(err, &fe) || fe.Code != media.FolderBadPath || fe.Why != media.WhySystem {
		t.Errorf("listed system folder: %v", err)
	}
	// The Admin Tool's Give access, with the folder shown.
	svc := ds.svc
	svc.exe, svc.args = "/opt/amaxvms/amaxvms", []string{"serve", "-data", ds.data}
	call := adminClient(t, newAdminTool(svc, "127.0.0.1:5000"))
	w := call("POST", "/api/disks/"+strconv.FormatInt(ds.first.ID, 10)+"/grant", map[string]any{"path": sys})
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"why":"system"`) {
		t.Errorf("grant: %d %s", w.Code, w.Body)
	}
	if len(svc.given) != 0 {
		t.Errorf("given %q", svc.given)
	}
	if m, err := media.ReadMarker(sys); err == nil {
		t.Errorf("marked %+v", m)
	}
}

// A listed disk's folder where another disk is connected is not taken
// for it; another server's recordings there are taken over only when
// asked, and the audit log says so.
func TestAddDiskListedMarker(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	dir := filepath.Join(t.TempDir(), "video")
	got, err := ds.tool.add(ctx, toolAdd{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	ds.svc.given = nil
	other := media.Marker{Server: testServerID, Disk: "fedcba9876543210"}
	media.WriteMarker(dir, other)
	if _, err := ds.tool.add(ctx, toolAdd{Path: dir}); refusal(err) != folderWrongDisk {
		t.Errorf("another disk: %v", err)
	}
	if m, _ := media.ReadMarker(dir); m != other || len(ds.svc.given) != 0 {
		t.Errorf("marker %+v given %q", m, ds.svc.given)
	}

	const server = "otherserver0000000000000000000000"
	media.WriteMarker(dir, media.Marker{Server: server})
	if _, err := ds.tool.add(ctx, toolAdd{Path: dir}); refusal(err) != media.FolderForeign {
		t.Errorf("foreign: %v", err)
	}
	again, err := ds.tool.add(ctx, toolAdd{Path: dir, Adopt: true})
	if err != nil || !again.Given || again.Adopted != server || again.Disk.ID != got.Disk.ID {
		t.Fatalf("adopt %+v %v", again, err)
	}
	s := ds.db(t)
	audit, _, err := s.AuditEntries(ctx, store.AuditFilter{Action: "recording_disk.adopt"})
	if err != nil || len(audit) != 1 || audit[0].Actor != toolActor || audit[0].IP != "local" || !strings.Contains(audit[0].Target, server) {
		t.Errorf("audit %+v %v", audit, err)
	}
	if ad, _ := s.AdoptedServers(ctx); !slices.Equal(ad, []string{server}) {
		t.Errorf("adopted %q", ad)
	}
	if m, _ := media.ReadMarker(dir); m.Server != testServerID || m.Disk != got.Disk.UID {
		t.Errorf("marker %+v", m)
	}
}

// Until the server has listed the folder it records into, which it does
// at its first start after the upgrade only while it lists no disk, the
// tools add none; until first-run setup, which chooses that folder, they
// add no second one.
func TestAddDiskBeforeServer(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	data := t.TempDir()
	s, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tool := newDiskTool(ds.svc, serviceConfig{DataDir: data})
	dir := filepath.Join(t.TempDir(), "video")
	if _, err := tool.add(ctx, toolAdd{Path: dir}); !errors.Is(err, errNotStarted) {
		t.Errorf("no disks: %v", err)
	}
	rec := filepath.Join(data, "recordings")
	if _, _, err := s.EnsureFirstDisk(ctx, store.FirstDisk{Path: rec, Origin: store.DiskFirst}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.add(ctx, toolAdd{Path: dir}); !errors.Is(err, errNotSetUp) {
		t.Errorf("before setup: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made %v", err)
	}
	if rows, _ := s.RecordingDisks(ctx); len(rows) != 1 {
		t.Errorf("%d disks", len(rows))
	}
	// The first disk's own folder may be given.
	if got, err := tool.add(ctx, toolAdd{Path: rec}); err != nil || !got.Given {
		t.Errorf("first disk: %+v %v", got, err)
	}
	// The Admin Tool says why.
	svc := &fakeService{exe: "/opt/amaxvms/amaxvms", args: []string{"serve", "-data", data}}
	call := adminClient(t, newAdminTool(svc, "127.0.0.1:5000"))
	if w := call("POST", "/api/disks", map[string]any{"path": dir}); w.Code != 409 || !strings.Contains(w.Body.String(), "first-run setup") {
		t.Errorf("admin: %d %s", w.Code, w.Body)
	}
}

// A listed disk whose folder holds no marker was never checked by root:
// the app's server may not have been able to read it. So the tool and
// Give access check what it holds, as for a new folder, before they give
// it to the server's account.
func TestAddDiskListedUncheckedFolder(t *testing.T) {
	ctx := context.Background()
	ds := newDiskSetup(t)
	dir := filepath.Join(t.TempDir(), "video")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tax-2025.pdf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	row := store.RecordingDisk{UID: "00000000000000ab", Path: dir, Mode: store.DiskRecord, Origin: store.DiskApp, AwaitAccess: true}
	if err := ds.db(t).AddAppDisk(ctx, &row, "", "admin", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.tool.add(ctx, toolAdd{Path: dir}); refusal(err) != media.FolderNotEmpty {
		t.Errorf("tool: %v", err)
	}
	ds.svc.exe, ds.svc.args = "/opt/amaxvms/amaxvms", []string{"serve", "-data", ds.data}
	call := adminClient(t, newAdminTool(ds.svc, "127.0.0.1:5000"))
	if w := call("POST", "/api/disks/"+strconv.FormatInt(row.ID, 10)+"/grant", map[string]any{"path": dir}); w.Code != 409 || !strings.Contains(w.Body.String(), `"not_empty"`) {
		t.Errorf("grant: %d %s", w.Code, w.Body)
	}
	if len(ds.svc.given) != 0 {
		t.Errorf("given %q", ds.svc.given)
	}
	if _, err := media.ReadMarker(dir); err == nil {
		t.Error("marked")
	}
	// Once only what a file system leaves is there, it is given.
	os.Remove(filepath.Join(dir, "tax-2025.pdf"))
	if got, err := ds.tool.add(ctx, toolAdd{Path: dir}); err != nil || !got.Given || len(ds.svc.given) != 1 {
		t.Errorf("empty: %+v %v given %q", got, err, ds.svc.given)
	}
}

// A person's home is never given, even when it holds only dot files.
func TestAddDiskHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("homes are in /home on Linux")
	}
	ds := newDiskSetup(t)
	home := "/home/zz-amaxvms-test-home"
	var fe *media.FolderError
	if _, err := ds.tool.add(context.Background(), toolAdd{Path: home}); !errors.As(err, &fe) || fe.Code != media.FolderBadPath || fe.Why != media.WhyHome {
		t.Errorf("home: %v", err)
	}
	if len(ds.svc.given) != 0 {
		t.Errorf("given %q", ds.svc.given)
	}
	if _, err := os.Stat(home); err == nil {
		t.Errorf("%s was made", home)
	}
}
