package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeAdmin is recording disks that can be changed: it answers each
// change with what the test sets, and keeps what it was asked.
type fakeAdmin struct {
	*fakeDisks
	mu   sync.Mutex
	plan media.PlanStatus
	on   map[int64]map[string]int64
	// err refuses every change.
	err     error
	added   media.DiskAdded
	adds    []media.DiskAdd
	updates []media.DiskUpdate
	removed []int64
	found   []int64
	vols    []media.DiskVolume
	// fresh is what counting a disk again finds on it.
	fresh map[int64][]store.DiskPath
}

func (f *fakeAdmin) CountDisk(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, d := range f.list {
		if d.ID == id {
			if p, ok := f.fresh[id]; ok {
				f.list[i].Paths = p
			}
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeAdmin) PlanStatus() media.PlanStatus                        { return f.plan }
func (f *fakeAdmin) RecordsOn([]store.Camera) map[int64]map[string]int64 { return f.on }

func (f *fakeAdmin) AddDisk(_ context.Context, a media.DiskAdd) (media.DiskAdded, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds = append(f.adds, a)
	if f.err != nil {
		return media.DiskAdded{}, f.err
	}
	if !slices.ContainsFunc(f.list, func(d media.DiskStatus) bool { return d.ID == f.added.Disk.ID }) {
		f.list = append(f.list, f.added.Disk)
	}
	return f.added, nil
}

func (f *fakeAdmin) UpdateDisk(_ context.Context, id int64, u media.DiskUpdate) (store.RecordingDisk, media.DiskStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, u)
	if f.err != nil {
		return store.RecordingDisk{}, media.DiskStatus{}, f.err
	}
	for i, d := range f.list {
		if d.ID != id {
			continue
		}
		before := store.RecordingDisk{ID: d.ID, Label: d.Label, Path: d.Path, Mode: d.Mode, Reserve: d.Reserve}
		if u.Label != nil {
			d.Label = *u.Label
		}
		if u.Mode != nil {
			d.Mode = *u.Mode
		}
		if u.SetReserve {
			d.Reserve = u.Reserve
		}
		f.list[i] = d
		return before, d, nil
	}
	return store.RecordingDisk{}, media.DiskStatus{}, store.ErrNotFound
}

func (f *fakeAdmin) RemoveDisk(_ context.Context, id int64) (media.DiskRemoved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	if f.err != nil {
		return media.DiskRemoved{}, f.err
	}
	for i, d := range f.list {
		if d.ID == id {
			f.list = slices.Delete(f.list, i, i+1)
			gone := media.DiskRemoved{Disk: store.RecordingDisk{ID: d.ID, Label: d.Label, Path: d.Path}}
			for _, p := range d.Paths {
				gone.Bytes += p.Bytes
				gone.Files += p.Files
				if gone.Oldest.IsZero() || p.Oldest.Before(gone.Oldest) {
					gone.Oldest = p.Oldest
				}
				if p.Newest.After(gone.Newest) {
					gone.Newest = p.Newest
				}
			}
			return gone, nil
		}
	}
	return media.DiskRemoved{}, store.ErrNotFound
}

func (f *fakeAdmin) UseFound(_ context.Context, id int64, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.found = append(f.found, id)
	return f.err
}

func (f *fakeAdmin) DiskVolumes(context.Context) ([]media.DiskVolume, error) { return f.vols, f.err }

// diskAPITest is the API with fake recording disks, an admin who signed
// in long ago (so changes that need the password again ask for it) and an
// operator.
type diskAPITest struct {
	*alarmTest
	fd    *fakeAdmin
	admin string
}

const diskAdminPassword = "ada password 1"

func newDiskAPITest(t *testing.T) *diskAPITest {
	t.Helper()
	at := newAlarmTest(t)
	if res, b := doAs(t, at.ts, token, "POST", "/api/v1/users", map[string]any{"username": "ada", "password": diskAdminPassword, "role": "admin"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add admin: %d %s", res.StatusCode, b)
	}
	dt := &diskAPITest{alarmTest: at, fd: &fakeAdmin{fakeDisks: &fakeDisks{}}, admin: loginAs(t, at.ts, "ada", diskAdminPassword)}
	at.api.Disks = dt.fd
	at.api.MinFree = 10 << 30
	at.api.RetentionDays = 30
	old := stepUpWindow
	stepUpWindow = 0 // as if signed in long ago
	t.Cleanup(func() { stepUpWindow = old })
	return dt
}

const gib = 1 << 30

var diskT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// recorded is a disk's scan with n GiB of camera cam's main stream.
func recorded(id, cam int64, n int64) []store.DiskPath {
	return []store.DiskPath{{DiskID: id, Path: fmt.Sprintf("cam%d_hi", cam), Files: 10, Bytes: n * gib, Oldest: diskT0, Newest: diskT0.Add(48 * time.Hour)}}
}

// fourDisks: Disk 1 (in use) and Disk 2 share one volume; Disk 3 takes no
// new recordings; Disk 4 is not connected.
func (dt *diskAPITest) fourDisks() {
	dt.fd.plan = media.PlanStatus{Planning: true, NoHome: []string{fmt.Sprintf("cam%d_lo", dt.camB)}}
	dt.fd.on = map[int64]map[string]int64{dt.camA: {"hi": 1}}
	scanned := diskT0.Add(49 * time.Hour)
	dt.fd.list = []media.DiskStatus{
		{ID: 1, Label: "Disk 1", Path: "/srv/video", Mode: store.DiskRecord, Origin: store.DiskFirst, State: media.DiskOK, InUse: true, Takes: true,
			SpaceKnown: true, Total: 1000 * gib, Free: 400 * gib, Group: 1, Paths: recorded(1, dt.camA, 100), ScannedAt: scanned, Streams: 1, Cameras: 1},
		{ID: 2, Label: "Disk 2", Path: "/srv/video2", Mode: store.DiskRecord, Origin: store.DiskApp, State: media.DiskOK, Takes: true,
			SpaceKnown: true, Total: 1000 * gib, Free: 400 * gib, Group: 1, Paths: recorded(2, dt.camB, 50), ScannedAt: scanned},
		{ID: 3, Label: "Old disk", Path: "/mnt/old", Mode: store.DiskDrain, Origin: store.DiskApp, State: media.DiskDraining,
			SpaceKnown: true, Total: 2000 * gib, Free: 1000 * gib, Paths: recorded(3, dt.camA, 30), ScannedAt: scanned},
		{ID: 4, Label: "Garage NAS", Path: "/mnt/nas", Mode: store.DiskRecord, Origin: store.DiskApp, State: media.DiskOffline, Reason: media.ReasonMissingFolder,
			Takes: true, Network: true, OfflineSince: diskT0},
	}
}

type diskListJSON struct {
	Disks []struct {
		DiskJSON
		Grant *media.Grant `json:"grant"`
	} `json:"disks"`
	Pool PoolJSON `json:"pool"`
}

// The list gives every disk, and the pool adds up only the disks that
// take recordings, counting a volume they share once.
func TestRecordingDisksList(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	for _, tok := range []string{dt.op, dt.guard} {
		if res, _ := doAs(t, dt.ts, tok, "GET", "/api/v1/recording-disks", nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("not an admin: %d", res.StatusCode)
		}
	}
	res, body := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks", nil)
	var got diskListJSON
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || len(got.Disks) != 4 {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}
	p := got.Pool
	if p.Total != 1000*gib || p.Free != 400*gib || p.Reserve != 10*gib || p.Taking != 3 || p.RecordingsBytes != 180*gib ||
		p.NotRecording != 1 || p.Full || p.PerDay == 0 || p.DaysHeldEstimate == nil {
		t.Errorf("pool %+v", p)
	}
	d1, d3, d4 := got.Disks[0], got.Disks[2], got.Disks[3]
	if !d1.TakesRecordings || !d1.First || !d1.InUse || d1.Total == nil || *d1.Free != 400*gib || !slices.Equal(d1.SharesSpaceWith, []int64{2}) ||
		d1.RecordingsBytes != 100*gib || d1.Oldest == nil || !d1.Oldest.Equal(diskT0) || d1.EmptyBy != nil || d1.Grant != nil {
		t.Errorf("disk 1 %+v", d1)
	}
	// The old disk is empty once its newest recording is past the
	// cameras' 30 days.
	if d3.TakesRecordings || d3.Mode != store.DiskDrain || d3.EmptyBy == nil ||
		!d3.EmptyBy.Equal(diskT0.Add(48*time.Hour+10*time.Minute+30*24*time.Hour)) {
		t.Errorf("disk 3 %+v", d3)
	}
	if d4.Total != nil || d4.Free != nil || d4.State != media.DiskOffline || d4.OfflineSince == nil || !d4.Network {
		t.Errorf("disk 4 %+v", d4)
	}

	// Cameras that keep their video until the disk needs the space leave
	// the old disk's emptying open.
	dt.api.RetentionDays = 0
	_, body = doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/3", nil)
	if !strings.Contains(string(body), `"empty_by":null`) {
		t.Errorf("kept until needed: %s", body)
	}
	dt.api.RetentionDays = 30
	// One disk not taking: the pool is the other's.
	dt.fd.list[1].Takes, dt.fd.list[1].Group, dt.fd.list[0].Group = false, 0, 0
	dt.fd.list[0].Free = 300 * gib
	_, body = doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks", nil)
	got = diskListJSON{}
	json.Unmarshal(body, &got)
	if got.Pool.Total != 1000*gib || got.Pool.Free != 300*gib || got.Pool.Taking != 2 {
		t.Errorf("one disk taking: %+v", got.Pool)
	}

	// A disk the server can't write to says how to let it.
	dt.fd.list[1].State, dt.fd.list[1].Reason = media.DiskNoAccess, media.ReasonNoAccess
	_, body = doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/2", nil)
	var one struct {
		DiskJSON
		Grant     *media.Grant     `json:"grant"`
		Bookmarks []store.Bookmark `json:"bookmarks"`
		Incidents []any            `json:"incidents"`
	}
	if err := json.Unmarshal(body, &one); err != nil || one.ID != 2 || one.Grant == nil || one.Grant.Text == "" || one.Bookmarks == nil || one.Incidents == nil {
		t.Errorf("disk 2: %v %s", err, body)
	}
	if res, _ := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/9", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("no such disk: %d", res.StatusCode)
	}
}

// A disk's page lists the bookmarks whose video is on it, and the
// incidents those bookmarks are in.
func TestRecordingDiskBookmarks(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	ctx := context.Background()
	st := dt.api.Store
	on := store.Bookmark{CameraID: dt.camA, Start: diskT0.Add(time.Hour), Note: "on disk 1"}
	off := store.Bookmark{CameraID: dt.camB, Start: diskT0.Add(time.Hour), Note: "on disk 2"}
	for _, b := range []*store.Bookmark{&on, &off} {
		if err := st.AddBookmark(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	in := store.Incident{Title: "Break-in", Priority: 2, Owner: "ada", CreatedBy: "ada"}
	if _, err := st.CreateIncident(ctx, &in, []store.IncidentItem{{Type: store.IncidentBookmark, RefID: on.ID, AddedBy: "ada"}}, diskT0); err != nil {
		t.Fatal(err)
	}
	_, body := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/1", nil)
	var one struct {
		Bookmarks []store.Bookmark     `json:"bookmarks"`
		Incidents []store.DiskIncident `json:"incidents"`
	}
	if json.Unmarshal(body, &one) != nil || len(one.Bookmarks) != 1 || one.Bookmarks[0].ID != on.ID ||
		len(one.Incidents) != 1 || one.Incidents[0].Title != "Break-in" {
		t.Errorf("disk 1: %s", body)
	}

	// More than a page of newer bookmarks, after the disk's video, and
	// more than a page of its own: every one of its own is listed.
	for i := range 1001 {
		for _, b := range []store.Bookmark{
			{CameraID: dt.camA, Start: diskT0.Add(72*time.Hour + time.Duration(i)*time.Second), Note: "newer"},
			{CameraID: dt.camA, Start: diskT0.Add(2*time.Hour + time.Duration(i)*time.Second), Note: "on disk 1 too"},
		} {
			if err := st.AddBookmark(ctx, &b); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, body = doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/1", nil)
	one.Bookmarks = nil
	if err := json.Unmarshal(body, &one); err != nil {
		t.Fatal(err)
	}
	if len(one.Bookmarks) != 1002 || one.Bookmarks[1001].ID != on.ID {
		t.Errorf("disk 1 lists %d bookmarks, want 1002 ending with %d", len(one.Bookmarks), on.ID)
	}
	for i, b := range one.Bookmarks {
		if b.Note == "newer" || i > 0 && b.Start.After(one.Bookmarks[i-1].Start) {
			t.Fatalf("bookmark %d: %+v", i, b)
		}
	}
}

func TestRecordingDiskVolumes(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fd.vols = []media.DiskVolume{{Volume: media.Volume{Path: "/media/usb"}, FSType: "exfat", MountWarning: media.MountDesktop}}
	res, body := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/volumes", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"mount_warning":"desktop"`) || !strings.HasPrefix(string(body), `{"volumes":[`) {
		t.Errorf("volumes: %d %s", res.StatusCode, body)
	}
	dt.fd.vols = nil
	if _, body := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/volumes", nil); string(body) != "{\"volumes\":[]}\n" {
		t.Errorf("no volumes: %s", body)
	}
	dt.fd.err = media.ErrNoAnswer
	if res, _ := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks/volumes", nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("no answer: %d", res.StatusCode)
	}
	if res, _ := doAs(t, dt.ts, dt.op, "GET", "/api/v1/recording-disks/volumes", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator: %d", res.StatusCode)
	}
}

// Adding a disk always needs the admin's password again; the answer says
// whether the disk was added (201), waits for access (202) or was a
// listed disk found at another folder (200).
func TestAddRecordingDisk(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	add := map[string]any{"path": "/mnt/usb/video", "label": "USB", "reserve_gb": 20}
	if res, body := doAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", add); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
		t.Fatalf("without the password: %d %s", res.StatusCode, body)
	}
	if len(dt.fd.adds) != 0 {
		t.Fatalf("added without the password: %+v", dt.fd.adds)
	}
	if res, _ := doAs(t, dt.ts, dt.op, "POST", "/api/v1/recording-disks", add); res.StatusCode != http.StatusForbidden || len(dt.fd.adds) != 0 {
		t.Fatalf("operator: %d", res.StatusCode)
	}
	dt.fd.added = media.DiskAdded{Disk: media.DiskStatus{ID: 5, Label: "USB", Path: "/mnt/usb/video", Mode: store.DiskRecord, Origin: store.DiskApp, State: media.DiskOK, Takes: true}}
	res, body := confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", add, diskAdminPassword, "")
	var j DiskJSON
	if res.StatusCode != http.StatusCreated || json.Unmarshal(body, &j) != nil || j.ID != 5 || j.Label != "USB" {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	if a := dt.fd.adds[0]; a.Path != "/mnt/usb/video" || a.Label != "USB" || a.Reserve == nil || *a.Reserve != 20*gib || a.Actor != "ada" || a.Adopt {
		t.Errorf("asked %+v", a)
	}

	// Waiting for access: 202 with how to let it.
	dt.fd.added = media.DiskAdded{Disk: media.DiskStatus{ID: 6, Label: "NAS", Path: "/mnt/nas2", State: media.DiskNoAccess, Reason: media.ReasonNoAccess},
		Waiting: true, Grant: &media.Grant{Kind: media.GrantCommand, Text: "Let the server write there.", Command: "sudo chown amaxvms /mnt/nas2"}}
	res, body = confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", map[string]any{"path": "/mnt/nas2"}, diskAdminPassword, "")
	if res.StatusCode != http.StatusAccepted || !strings.Contains(string(body), `"command":"sudo chown amaxvms /mnt/nas2"`) {
		t.Errorf("waiting: %d %s", res.StatusCode, body)
	}
	// A listed disk found at another folder: 200.
	dt.fd.added = media.DiskAdded{Disk: dt.fd.list[3], Relocated: true}
	dt.fd.added.Disk.Path, dt.fd.added.Disk.State, dt.fd.added.Disk.Reason = "/mnt/nas-new", media.DiskOK, ""
	dt.fd.list[3] = dt.fd.added.Disk
	res, body = confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", map[string]any{"path": "/mnt/nas-new", "adopt": true}, diskAdminPassword, "")
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"id":4,`) || !dt.fd.adds[len(dt.fd.adds)-1].Adopt {
		t.Errorf("relocated: %d %s", res.StatusCode, body)
	}

	// Refusals.
	for _, c := range []struct {
		err    error
		status int
		want   string
	}{
		{&media.FolderError{Code: media.FolderBadPath, Why: media.WhySystem, Msg: "that is a system folder"}, http.StatusBadRequest, `"code":"bad_path","error":"That is a system folder.","why":"system"`},
		{&media.FolderError{Code: media.FolderNotConnected, Why: media.WhyMappedDrive, Msg: "a mapped drive"}, http.StatusUnprocessableEntity, `"code":"not_connected"`},
		{&media.FolderError{Code: media.FolderNested, DiskID: 1, Msg: "inside Disk 1"}, http.StatusConflict, `"code":"nested","disk_id":1`},
		{&media.FolderError{Code: media.FolderSameDisk, DiskID: 2, Msg: "on Disk 2's disk"}, http.StatusConflict, `"code":"same_disk","disk_id":2`},
		{&media.FolderError{Code: media.FolderNotEmpty, Msg: "not empty"}, http.StatusConflict, `"code":"not_empty"`},
		{&media.FolderError{Code: media.FolderForeign, Server: "aaaabbbbccccdddd", Msg: "another server's"}, http.StatusConflict, `"code":"foreign","error":"Another server's.","server":"aaaabbbbccccdddd"`},
		{&media.FolderError{Code: media.FolderAlreadyAdded, DiskID: 3, Msg: "listed"}, http.StatusConflict, `"code":"already_added","disk_id":3`},
		{&media.FolderError{Code: media.FolderFixed, DiskID: 1, Msg: "fixed"}, http.StatusConflict, `"code":"fixed"`},
		{media.BelongsToError{DiskID: 2}, http.StatusConflict, `"code":"belongs_to","disk_id":2`},
		{media.ErrNotConnected, http.StatusUnprocessableEntity, `"code":"not_connected"`},
		{media.ErrNoAnswer, http.StatusUnprocessableEntity, `"code":"not_connected"`},
		{store.ErrDiskTaken, http.StatusConflict, `"code":"already_added"`},
	} {
		dt.fd.err = c.err
		res, body := confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", map[string]any{"path": "/x"}, diskAdminPassword, "")
		if res.StatusCode != c.status || !strings.Contains(string(body), c.want) {
			t.Errorf("%v: %d %s", c.err, res.StatusCode, body)
		}
	}
	for name, b := range map[string]any{
		"no path":      map[string]any{"label": "x"},
		"bad reserve":  map[string]any{"path": "/x", "reserve_gb": -1},
		"invalid JSON": "{",
	} {
		if res, body := confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", b, diskAdminPassword, ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
}

// Renaming a disk, stopping or resuming its new recordings and keeping
// less free space need nothing more; keeping more free space (which
// deletes recordings sooner) and use_found need the password again.
func TestPatchRecordingDisk(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	patch := func(body any, password string) (*http.Response, []byte) {
		return confirmAs(t, dt.ts, dt.admin, "PATCH", "/api/v1/recording-disks/2", body, password, "")
	}
	res, body := patch(map[string]any{"label": "Shelf", "mode": "drain"}, "")
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"label":"Shelf"`) || !strings.Contains(string(body), `"mode":"drain"`) {
		t.Fatalf("drain: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, dt.api, "recording_disk.update"); e == nil || e.Actor != "ada" || e.Target != "Shelf at /srv/video2: renamed from Disk 2, takes no new recordings" {
		t.Errorf("audit %+v", e)
	}
	if res, body := patch(map[string]any{"mode": "record"}, ""); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"mode":"record"`) {
		t.Errorf("record: %d %s", res.StatusCode, body)
	}
	if res, body := patch(map[string]any{"mode": "off"}, ""); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad mode: %d %s", res.StatusCode, body)
	}

	// The server keeps 10 GiB: 5 GiB keeps less, 50 GiB more.
	if res, body := patch(map[string]any{"reserve_gb": 5}, ""); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"reserve_set":true`) {
		t.Errorf("less free: %d %s", res.StatusCode, body)
	}
	n := len(dt.fd.updates)
	if res, body := patch(map[string]any{"reserve_gb": 50}, ""); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "password_required") || len(dt.fd.updates) != n {
		t.Errorf("more free without the password: %d %s", res.StatusCode, body)
	}
	if res, body := patch(map[string]any{"reserve_gb": 50}, diskAdminPassword); res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"reserve":%d,`, 50*gib)) {
		t.Errorf("more free: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, dt.api, "recording_disk.update"); e == nil || !strings.HasSuffix(e.Target, "keeps 50.0 GB free") {
		t.Errorf("audit %+v", e)
	}
	// Back to the server's 10 GiB keeps less.
	if res, body := patch(map[string]any{"reserve_gb": nil}, ""); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"reserve_set":false`) {
		t.Errorf("server's: %d %s", res.StatusCode, body)
	}

	if res, _ := patch(map[string]any{"use_found": true}, ""); res.StatusCode != http.StatusForbidden || len(dt.fd.found) != 0 {
		t.Errorf("use_found without the password: %d", res.StatusCode)
	}
	if res, body := patch(map[string]any{"use_found": true}, diskAdminPassword); res.StatusCode != http.StatusOK || !slices.Equal(dt.fd.found, []int64{2}) {
		t.Errorf("use_found: %d %s", res.StatusCode, body)
	}

	dt.fd.err = &media.FolderError{Code: media.FolderLastDisk, Msg: "it is the only disk that takes recordings"}
	if res, body := patch(map[string]any{"mode": "drain"}, ""); res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"last_disk"`) {
		t.Errorf("last disk: %d %s", res.StatusCode, body)
	}
	dt.fd.err = nil
	if res, _ := confirmAs(t, dt.ts, dt.admin, "PATCH", "/api/v1/recording-disks/9", map[string]any{"label": "x"}, "", ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("no such disk: %d", res.StatusCode)
	}
	if res, _ := doAs(t, dt.ts, dt.op, "PATCH", "/api/v1/recording-disks/2", map[string]any{"label": "x"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator: %d", res.StatusCode)
	}
}

// Removing a disk that holds recordings needs the password again; one
// that holds none doesn't. The files stay; the audit log says what was
// left where.
func TestDeleteRecordingDisk(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	dt.fd.list = append(dt.fd.list, media.DiskStatus{ID: 5, Label: "Empty", Path: "/mnt/empty", Mode: store.DiskRecord, State: media.DiskOK, ScannedAt: diskT0})
	if res, body := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/5", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"recordings_bytes":0`) {
		t.Errorf("empty: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, dt.api, "recording_disk.remove"); e == nil || e.Target != "Empty at /mnt/empty: no recordings left in its folder" {
		t.Errorf("audit %+v", e)
	}
	if res, body := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/3", nil); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "password_required") ||
		slices.Contains(dt.fd.removed, 3) {
		t.Errorf("with video, no password: %d %s", res.StatusCode, body)
	}
	res, body := confirmAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/3", nil, diskAdminPassword, "")
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"recordings_bytes":%d`, 30*gib)) {
		t.Errorf("with video: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, dt.api, "recording_disk.remove"); e == nil || e.Target != "Old disk at /mnt/old: 30.0 GB of recordings from 1 Dec 2026 to 3 Dec 2026 left in its folder" {
		t.Errorf("audit %+v", e)
	}
	// A disk not counted yet may hold recordings.
	if res, _ := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/4", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("not counted: %d", res.StatusCode)
	}
	dt.fd.err = &media.FolderError{Code: media.FolderFixed, Msg: "the service's -recordings argument names it"}
	if res, body := confirmAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/1", nil, diskAdminPassword, ""); res.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"fixed"`) {
		t.Errorf("fixed: %d %s", res.StatusCode, body)
	}
	dt.fd.err = nil
	if res, _ := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/9", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("no such disk: %d", res.StatusCode)
	}

	// Its last count found nothing, but a camera recorded there since:
	// it is counted again before the password is skipped.
	dt.fd.list = append(dt.fd.list, media.DiskStatus{ID: 6, Label: "Disk C", Path: "/mnt/c", Mode: store.DiskDrain, State: media.DiskDraining, ScannedAt: diskT0})
	dt.fd.fresh = map[int64][]store.DiskPath{6: recorded(6, dt.camA, 2)}
	if res, body := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/6", nil); res.StatusCode != http.StatusForbidden || slices.Contains(dt.fd.removed, 6) {
		t.Errorf("recorded since its last count, no password: %d %s", res.StatusCode, body)
	}
	// One day's video is "from 1 Dec 2026", not "from 1 Dec 2026 to 1
	// Dec 2026".
	dt.fd.list = append(dt.fd.list, media.DiskStatus{ID: 8, Label: "Disk E", Path: "/mnt/e", Mode: store.DiskDrain, State: media.DiskDraining, ScannedAt: diskT0,
		Paths: []store.DiskPath{{DiskID: 8, Path: fmt.Sprintf("cam%d_hi", dt.camA), Files: 2, Bytes: 2 << 20, Oldest: diskT0, Newest: diskT0.Add(time.Hour)}}})
	if res, body := confirmAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/8", nil, diskAdminPassword, ""); res.StatusCode != http.StatusOK {
		t.Errorf("one day's video: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, dt.api, "recording_disk.remove"); e == nil || e.Target != "Disk E at /mnt/e: 2 MB of recordings from 1 Dec 2026 left in its folder" {
		t.Errorf("audit %+v", e)
	}
	// A camera records onto it now: it will hold video by the time its
	// streams have moved.
	dt.fd.list = append(dt.fd.list, media.DiskStatus{ID: 7, Label: "Disk D", Path: "/mnt/d", Mode: store.DiskRecord, State: media.DiskOK, Takes: true, ScannedAt: diskT0, Streams: 1, Cameras: 1})
	if res, body := doAs(t, dt.ts, dt.admin, "DELETE", "/api/v1/recording-disks/7", nil); res.StatusCode != http.StatusForbidden || slices.Contains(dt.fd.removed, 7) {
		t.Errorf("recording onto it now, no password: %d %s", res.StatusCode, body)
	}
}

// Disks that can only be looked at answer 503 to changes; with no disks
// at all, every endpoint does.
func TestRecordingDisksNotChangeable(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.api.Disks = dt.fd.fakeDisks
	if res, _ := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks", nil); res.StatusCode != http.StatusOK {
		t.Errorf("list: %d", res.StatusCode)
	}
	if res, _ := confirmAs(t, dt.ts, dt.admin, "POST", "/api/v1/recording-disks", map[string]any{"path": "/x"}, diskAdminPassword, ""); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("add: %d", res.StatusCode)
	}
	dt.api.Disks = nil
	if res, _ := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/recording-disks", nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("list with no disks: %d", res.StatusCode)
	}
}

// The storage.disks event carries the disk and what changed; moved also
// says how many streams moved.
func TestDiskChangeData(t *testing.T) {
	d := DiskChangeData(media.DiskChange{DiskID: 2, Label: "NAS", State: media.DiskOffline, Reason: media.ReasonMissingFolder, Mode: store.DiskRecord, Change: media.ChangeOffline})
	if d["disk_id"] != int64(2) || d["change"] != "offline" || d["state"] != "offline" || d["label"] != "NAS" {
		t.Errorf("offline %v", d)
	}
	if _, ok := d["moves"]; ok {
		t.Errorf("moves in %v", d)
	}
	if d := DiskChangeData(media.DiskChange{Change: media.ChangeMoved, Moves: 3}); d["moves"] != 3 {
		t.Errorf("moved %v", d)
	}
}

// /system gives the pool as the recordings disk, every disk, and the disk
// each camera's streams record onto, from memory only.
func TestSystemWithRecordingDisks(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	res, body := doAs(t, dt.ts, dt.admin, "GET", "/api/v1/system", nil)
	var sys struct {
		Disk            media.Disk `json:"disk"`
		MinFree         uint64     `json:"min_free"`
		RecordingsBytes int64      `json:"recordings_bytes"`
		Disks           []DiskJSON `json:"disks"`
		Cameras         []struct {
			CameraID  int64            `json:"camera_id"`
			RecordsOn map[string]int64 `json:"records_on"`
		} `json:"cameras"`
		RecordingsAvailable *bool `json:"recordings_available"`
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &sys) != nil {
		t.Fatalf("system: %d %s", res.StatusCode, body)
	}
	if sys.Disk.Total != 1000*gib || sys.Disk.Free != 400*gib || sys.MinFree != 10*gib || sys.RecordingsBytes != 180*gib || len(sys.Disks) != 4 ||
		sys.RecordingsAvailable == nil || *sys.RecordingsAvailable {
		t.Errorf("system %s", body)
	}
	for _, c := range sys.Cameras {
		want := map[string]int64{}
		if c.CameraID == dt.camA {
			want = map[string]int64{"hi": 1}
		}
		if fmt.Sprint(c.RecordsOn) != fmt.Sprint(want) {
			t.Errorf("camera %d records on %v", c.CameraID, c.RecordsOn)
		}
	}
	// No disk can be read: no disk figures, as before.
	for i := range dt.fd.list {
		dt.fd.list[i].State = media.DiskOffline
	}
	_, body = doAs(t, dt.ts, dt.admin, "GET", "/api/v1/system", nil)
	if strings.Contains(string(body), `"disk":`) || strings.Contains(string(body), `"min_free"`) {
		t.Errorf("no disk readable: %s", body)
	}
}

// /health gives each disk, with where it is only for admins, and counts
// the cameras that record nowhere.
func TestHealthStorageDisks(t *testing.T) {
	ht := newHealthTest(t)
	fd := &fakeAdmin{fakeDisks: &fakeDisks{}}
	ht.api.Disks = fd
	ht.api.MinFree = 10 << 30
	dir := ht.api.Media.RecordingsDir()
	fd.plan = media.PlanStatus{Planning: true, NoHome: []string{fmt.Sprintf("cam%d_hi", ht.camB)}}
	fd.list = []media.DiskStatus{
		{ID: 1, Label: "Disk 1", Path: dir, Mode: store.DiskRecord, State: media.DiskOK, InUse: true, Takes: true, SpaceKnown: true, Total: 1000 * gib, Free: 400 * gib,
			Paths: recorded(1, ht.camA, 100), ScannedAt: diskT0},
		{ID: 2, Label: "Disk 2", Path: "/srv/video2", Mode: store.DiskRecord, State: media.DiskOK, Takes: true, SpaceKnown: true, Total: 500 * gib, Free: 100 * gib, ScannedAt: diskT0},
		{ID: 3, Label: "Garage NAS", Path: "/mnt/nas", Mode: store.DiskRecord, State: media.DiskOffline, Reason: media.ReasonMissingFolder, OfflineSince: diskT0},
	}
	ov := ht.overview(t, token)
	s := ov.Storage
	if len(s.Disks) != 3 || s.Disks[0].Path != dir || s.Disks[2].Free != nil || s.Disks[1].Free == nil || *s.Disks[1].Free != 100*gib ||
		s.Total != 1500*gib || s.Free != 500*gib || s.MinFree != 20*gib || s.NotRecording != 1 {
		t.Errorf("admin: %+v", s)
	}
	for _, d := range ht.overview(t, ht.op).Storage.Disks {
		if d.Path != "" {
			t.Errorf("operator sees %s", d.Path)
		}
	}
	if !strings.Contains(keys(ov.Problems), "storage.offline:3") {
		t.Errorf("problems %q", keys(ov.Problems))
	}
}

// A disk that does not answer can't hold up the endpoints: they read only
// what the disks' last probes found.
func TestRecordingDisksDoNotWaitForDisks(t *testing.T) {
	dt := newDiskAPITest(t)
	dt.fourDisks()
	dt.fd.list[3].State, dt.fd.list[3].Reason = media.DiskError, media.ReasonNotAnswering
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, path := range []string{"/api/v1/recording-disks", "/api/v1/recording-disks/4", "/api/v1/system"} {
			if res, body := doAs(t, dt.ts, dt.admin, "GET", path, nil); res.StatusCode != http.StatusOK {
				t.Errorf("%s: %d %s", path, res.StatusCode, body)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the endpoints waited")
	}
}

// With partial=1, a clip joins its recordings across the time a disk that
// can't be read may hold (section 10.8): the camera recorded onto that
// disk meanwhile, so the time between is not a break in the recording.
func TestExportJoinsAcrossUnavailableDisks(t *testing.T) {
	et := newExportTest(t)
	t0 := exportT0
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(40*time.Second), et.segment)
	onDisk2 := func(from, to time.Time) {
		et.use(func(context.Context, string, time.Time, time.Time) (recordings.Lookup, bool) {
			return recordings.Lookup{Roots: []recordings.Root{{ID: 1, Dir: et.diskA}}, Unavailable: []recordings.Unavailable{{DiskID: 2, From: from, To: to}}}, true
		})
	}
	asked := exportPath(t0, t0.Add(time.Minute), "&partial=1")
	// Garage NAS holds the camera's video from 09:00:05 to 09:00:35: the
	// clip runs on to the second recording.
	onDisk2(t0.Add(5*time.Second), t0.Add(35*time.Second))
	res, _ := doAs(t, et.ts, et.op, "GET", asked, nil)
	if res.StatusCode != http.StatusOK || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:42.9Z" {
		t.Errorf("joined: %d, trailers %v", res.StatusCode, res.Trailer)
	}
	// Where its video is isn't known: it may hold any of the time.
	onDisk2(time.Time{}, time.Time{})
	if res, _ := doAs(t, et.ts, et.op, "GET", asked, nil); res.StatusCode != http.StatusOK || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:42.9Z" {
		t.Errorf("unknown span: %d, trailers %v", res.StatusCode, res.Trailer)
	}
	// It holds only later video: the break between the recordings is
	// real, and the clip ends at the first.
	onDisk2(t0.Add(50*time.Second), t0.Add(55*time.Second).Add(-10*time.Minute))
	if res, _ := doAs(t, et.ts, et.op, "GET", asked, nil); res.StatusCode != http.StatusOK || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:02.9Z" {
		t.Errorf("not across: %d, trailers %v", res.StatusCode, res.Trailer)
	}
}

// The health problem of a disk that is away says which days' video it
// holds: one day reads "from 16 Dec", not "from 16 Dec to 16 Dec".
func TestRecordedSpan(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.Local) }
	span := func(from, to time.Time) media.DiskStatus {
		return media.DiskStatus{Paths: []store.DiskPath{{Path: "cam1_hi", Files: 1, Oldest: from, Newest: to}}}
	}
	for _, c := range []struct {
		d    media.DiskStatus
		want string
	}{
		{media.DiskStatus{}, "Their video on it can't be played until it is back."},
		{span(at(16, 9), at(16, 19)), "Their video on it, from 16 Dec, can't be played until it is back."},
		{span(at(15, 9), at(16, 19)), "Their video on it, from 15 Dec to 16 Dec, can't be played until it is back."},
	} {
		if got := recordedSpan(c.d); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
