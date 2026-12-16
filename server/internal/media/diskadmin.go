package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Changes of a recording disk (DiskChange.Change), as the storage.disks
// event gives them (section 10.9 of docs/product/recording-disks-design.md).
const (
	ChangeAdded     = "added"
	ChangeRemoved   = "removed"
	ChangeUpdated   = "updated"
	ChangeOffline   = "offline"
	ChangeOnline    = "online"
	ChangeAccess    = "access"
	ChangeFull      = "full"
	ChangeMoved     = "moved"
	ChangeSwapped   = "swapped"
	ChangeAdopted   = "adopted"
	ChangeRelocated = "relocated"
	ChangeUnstable  = "unstable"
)

// tellEvery is how often one disk's changes are told at most.
var tellEvery = 10 * time.Second

// DiskChange is one change of a recording disk, for the storage.disks
// event. For ChangeMoved, DiskID is 0 and Moves counts the streams a
// plan pass moved.
type DiskChange struct {
	DiskID        int64
	Label         string
	State, Reason string
	Mode          string
	Change        string
	Moves         int
}

// stateChange is the change a probe made of a disk's state, or "" for
// none worth telling. The first probe of a disk tells nothing: it says
// what the disk was already.
func stateChange(was, state string, wasUnstable, unstable bool) string {
	switch {
	case was == "" || was == state:
	case state == DiskOffline || state == DiskError:
		return ChangeOffline
	case state == DiskNoAccess:
		return ChangeAccess
	case state == DiskFull:
		return ChangeFull
	case bad(was) || was == DiskFull:
		return ChangeOnline
	}
	if unstable && !wasUnstable {
		return ChangeUnstable
	}
	return ""
}

// changeLocked is change of disk row, with its state now. Call with d.mu
// held.
func (d *Disks) changeLocked(row store.RecordingDisk, change string, now time.Time) DiskChange {
	c := DiskChange{DiskID: row.ID, Label: row.Label, Mode: row.Mode, Change: change}
	if w := d.watch[row.ID]; w != nil {
		c.State, c.Reason = w.state, w.reason
		if w.state != "" && !bad(w.state) {
			c.State, c.Reason = d.goodStateLocked(row, w, now)
		}
	}
	return c
}

// tell tells DisksConfig.Changed of c: at once, unless the disk's last
// change was told less than tellEvery ago; then it waits for flushTold,
// and a later change of the disk takes its place, keeping the waiting
// change's kind when the later one is only ChangeUpdated. ChangeMoved is
// told at once.
func (d *Disks) tell(c DiskChange) {
	if d.changed == nil {
		return
	}
	d.mu.Lock()
	now := d.now()
	if c.Change != ChangeMoved {
		if at, ok := d.toldAt[c.DiskID]; ok && now.Sub(at) < tellEvery && !now.Before(at) {
			if was, ok := d.held[c.DiskID]; ok && c.Change == ChangeUpdated {
				// An "updated" (a new label, mode or space check) does
				// not hide a change of state that waits: tell that
				// change, with the disk as it is now.
				c.Change = was.Change
			}
			d.held[c.DiskID] = c
			d.mu.Unlock()
			return
		}
		d.toldAt[c.DiskID] = now
		delete(d.held, c.DiskID)
	}
	d.mu.Unlock()
	d.changed(c)
}

// flushTold tells the changes that waited tellEvery.
func (d *Disks) flushTold() {
	if d.changed == nil {
		return
	}
	d.mu.Lock()
	now := d.now()
	var out []DiskChange
	for id, c := range d.held {
		if at := d.toldAt[id]; now.Sub(at) >= tellEvery || now.Before(at) {
			out = append(out, c)
			d.toldAt[id] = now
			delete(d.held, id)
		}
	}
	d.mu.Unlock()
	slices.SortFunc(out, func(a, b DiskChange) int { return int(a.DiskID - b.DiskID) })
	for _, c := range out {
		d.changed(c)
	}
}

// DiskAdd is a folder an admin adds as a recording disk (POST
// /api/v1/recording-disks).
type DiskAdd struct {
	Path  string
	Label string
	// Reserve is the free space to keep on it, in bytes; nil uses the
	// server's.
	Reserve *int64
	// Adopt: take over another server's recordings in the folder.
	Adopt bool
	// Actor and IP are who adds it, for the audit log.
	Actor, IP string
}

// DiskAdded is what AddDisk did.
type DiskAdded struct {
	Disk DiskStatus
	// Relocated: the folder holds a listed disk that was not connected
	// at its own folder, which moved there (a drive letter or mount point
	// that changed).
	Relocated bool
	// Waiting: the disk is listed, but the server can't make or mark its
	// folder yet; Grant says how to let it.
	Waiting bool
	Grant   *Grant
}

// admin operations wait for a folder at most this long, like a probe.
func adminWait[T any](ctx context.Context, f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	t := time.NewTimer(probeWait)
	defer t.Stop()
	var zero T
	select {
	case r := <-done:
		return r.v, r.err
	case <-t.C:
		return zero, fmt.Errorf("%w within %s", errNoAnswer, probeWait)
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// checkFolder is CheckRecordingFolder, which looks at the folder (its
// links, whether it is a mount point, its marker and what it holds),
// waiting at most probeWait: a folder that does not answer is
// not_connected.
func checkFolder(ctx context.Context, dir string, env FolderEnv, mode CheckMode) error {
	_, err := adminWait(ctx, func() (struct{}, error) { return struct{}{}, CheckRecordingFolder(dir, env, mode) })
	if errors.Is(err, errNoAnswer) {
		return folderErr(FolderNotConnected, "", 0, "the folder %s did not answer; check that its disk is connected", dir)
	}
	return err
}

// folderEnv is what CheckRecordingFolder compares a folder with: the
// listed disks, but for skip (a disk that moves).
func (d *Disks) folderEnv(ctx context.Context, rows []store.RecordingDisk, adopt bool, skip int64) (FolderEnv, error) {
	adopted, err := d.db.AdoptedServers(ctx)
	if err != nil {
		return FolderEnv{}, err
	}
	env := FolderEnv{ServerID: d.serverID, Adopted: adopted, Adopt: adopt}
	if d.dataRec != "" {
		env.DataDir = filepath.Dir(d.dataRec)
	}
	if exe, err := programPath(); err == nil && exe != "" {
		env.ProgramDir = filepath.Dir(exe)
	}
	for _, r := range rows {
		if r.ID != skip {
			env.Disks = append(env.Disks, r)
		}
	}
	return env, nil
}

// folderLook is what AddDisk finds at a folder.
type folderLook struct {
	exists, isDir, parent bool
	marker                Marker
	markerErr             error
}

// AddDisk adds the folder a.Path as a recording disk (section 10.1): it
// checks it (CheckRecordingFolder, then that it shares its space with no
// listed disk: volume ids, else the write-and-delete test), makes it,
// lists it with the audit entries, marks it and probes it. A folder that
// holds the marker of a listed disk that is not connected moves that
// disk there instead (Relocated). A folder the server may not make or
// mark is listed all the same, waiting for access (Waiting, with the
// advice in Grant): the server marks it itself once it may write there.
//
// It refuses with a *FolderError: bad_path, nested, same_disk,
// not_empty, foreign, already_added, not_connected or fixed. Every look
// at a folder waits at most probeWait, and the shared-space test
// spaceTestBudget; a folder that does not answer is not_connected.
func (d *Disks) AddDisk(ctx context.Context, a DiskAdd) (DiskAdded, error) {
	if err := checkPathText(a.Path); err != nil {
		return DiskAdded{}, err
	}
	dir := filepath.Clean(a.Path)
	if runtime.GOOS == "windows" && MappedDrive(dir) {
		return DiskAdded{}, folderErr(FolderNotConnected, WhyMappedDrive, 0,
			"the server can't use the drive letter %s, which is a network drive or can't be seen by the service; give the folder's full network path (\\\\server\\share\\folder) instead", filepath.VolumeName(dir))
	}
	d.admin.Lock()
	defer d.admin.Unlock()
	d.mu.Lock()
	rows := slices.Clone(d.rows)
	d.mu.Unlock()

	look, err := adminWait(ctx, func() (folderLook, error) {
		var l folderLook
		fi, err := d.fs.Stat(dir)
		switch {
		case err == nil:
			l.exists, l.isDir, l.parent = true, fi.IsDir(), true
		case errors.Is(err, fs.ErrNotExist):
			_, perr := d.fs.Stat(filepath.Dir(dir))
			l.parent = perr == nil
			return l, nil
		default:
			return l, err
		}
		if l.isDir {
			l.marker, l.markerErr = d.fs.ReadMarker(dir)
		}
		return l, nil
	})
	switch {
	case errors.Is(err, errNoAnswer):
		return DiskAdded{}, folderErr(FolderNotConnected, "", 0, "the folder %s did not answer; check that its disk is connected", dir)
	case errors.Is(err, fs.ErrPermission):
		// The server may not even look: it waits for access, as below.
		look = folderLook{exists: true, isDir: true, parent: true, markerErr: err}
	case err != nil:
		return DiskAdded{}, err
	}
	if look.exists && !look.isDir {
		return DiskAdded{}, folderErr(FolderBadPath, WhySystem, 0, "%s is a file, not a folder", dir)
	}

	// A listed disk that is not connected, found at another folder.
	if look.marker.Disk != "" {
		for _, r := range rows {
			if r.UID != look.marker.Disk || store.SameDiskPath(r.Path, dir) {
				continue
			}
			return d.relocate(ctx, r, rows, dir, a)
		}
	}

	env, err := d.folderEnv(ctx, rows, a.Adopt, 0)
	if err != nil {
		return DiskAdded{}, err
	}
	mode := env.ModeFor(dir, look.marker)
	if err := checkFolder(ctx, dir, env, mode); err != nil {
		return DiskAdded{}, err
	}
	if !look.exists && !look.parent {
		return DiskAdded{}, folderErr(FolderNotConnected, "", 0, "the folder above %s can't be found; check that its disk is connected", dir)
	}

	vol, verr := adminWait(ctx, func() (VolumeInfo, error) { return VolumeOf(dir) })
	if verr != nil {
		d.log.Info("cannot tell the volume of a new recording disk's folder", "dir", dir, "err", verr)
	}
	if id := d.sameVolume(ctx, vol, rows, 0); id != 0 {
		return DiskAdded{}, sameDiskErr(id, rows)
	}

	waiting := false
	if !look.exists {
		_, err := adminWait(ctx, func() (struct{}, error) { return struct{}{}, d.fs.MkdirAll(dir) })
		switch {
		case errors.Is(err, fs.ErrPermission):
			waiting = true
		case err != nil:
			return DiskAdded{}, folderErr(FolderNotConnected, "", 0, "the folder %s can't be made: %v", dir, err)
		}
	} else if errors.Is(look.markerErr, fs.ErrPermission) {
		waiting = true
	}

	if !waiting {
		// No volume id ties it to a listed disk; one whose free space is
		// close to its own may still be the same space (a NAS share, a
		// bind mount).
		id, err := d.sharedSpace(ctx, dir, rows)
		switch {
		case errors.Is(err, fs.ErrPermission):
			waiting = true
		case errors.Is(err, errNoAnswer):
			return DiskAdded{}, folderErr(FolderNotConnected, "", 0, "the folder %s did not answer while its space was tested; check that its disk is connected", dir)
		case err != nil:
			d.log.Warn("the shared-space test of a new recording disk failed; the server checks it while it records", "dir", dir, "err", err)
		case id != 0:
			return DiskAdded{}, sameDiskErr(id, rows)
		}
	}

	// The disk's id: a disk removed before and added again keeps its own,
	// so its recordings are known as its again.
	uid := ""
	if look.marker.Disk != "" && store.ValidDiskUID(look.marker.Disk) {
		uid = look.marker.Disk
	}
	adopted := ""
	if look.marker.Server != "" && !env.knownServer(look.marker.Server) && a.Adopt {
		adopted = look.marker.Server
	}
	if look.marker.Server != "" && !env.knownServer(look.marker.Server) && !a.Adopt {
		// <data>/recordings is checked in Known mode, which does not look
		// at whose its marker is.
		return DiskAdded{}, &FolderError{Code: FolderForeign, Server: look.marker.Server,
			Msg: fmt.Sprintf("that folder holds recordings from another Amax VMS server (%s)", look.marker.Server)}
	}
	// A folder the server can't write to yet has had no shared-space
	// test: the server runs it once it may write there (checkToolSpace),
	// and the disk takes no recordings until then.
	var checked *time.Time
	if !waiting {
		now := d.now()
		checked = &now
	}
	row := store.RecordingDisk{UID: uid, Path: dir, Label: strings.TrimSpace(a.Label), Mode: store.DiskRecord, Reserve: a.Reserve,
		Origin: store.DiskApp, FSType: vol.FSType, Network: vol.Network, SpaceChecked: checked, AwaitAccess: waiting}
	if err := d.db.AddAppDisk(ctx, &row, adopted, a.Actor, a.IP); err != nil {
		return DiskAdded{}, err
	}
	if !waiting {
		want := Marker{Server: d.serverID, Disk: row.UID}
		if want.Server == "" {
			want.Server = look.marker.Server
		}
		if _, err := adminWait(ctx, func() (struct{}, error) { return struct{}{}, d.fs.WriteMarker(dir, want) }); err != nil {
			d.log.Warn("cannot mark a new recording disk's folder; it waits for access", "dir", dir, "err", err)
			yes := true
			if _, uerr := d.db.UpdateRecordingDisk(ctx, row.ID, store.DiskPatch{AwaitAccess: &yes}); uerr != nil {
				d.log.Warn("cannot note that a recording disk waits for access", "disk", row.ID, "err", uerr)
			}
			waiting = true
		}
	}
	d.log.Info("a recording disk is added", "disk", row.Label, "dir", dir, "by", a.Actor, "waits_for_access", waiting, "taken_over_from", adopted)
	if err := d.reload(ctx); err != nil {
		return DiskAdded{}, err
	}
	d.probeDisks(ctx, row.ID)
	d.replan(0)
	// Told after its first probe, which tells nothing (stateChange), so
	// the event has its state.
	d.mu.Lock()
	c := d.changeLocked(row, ChangeAdded, d.now())
	d.mu.Unlock()
	d.tell(c)
	out := DiskAdded{Waiting: waiting}
	out.Disk, _ = d.DiskStatus(row.ID)
	if waiting || out.Disk.State == DiskNoAccess {
		out.Waiting = true
		g := GrantFor(dir, vol, CurrentAccount())
		out.Grant = &g
	}
	return out, nil
}

// sameDiskErr is the refusal of a folder that shares its space with
// disk id.
func sameDiskErr(id int64, rows []store.RecordingDisk) error {
	label := fmt.Sprintf("Disk %d", id)
	for _, r := range rows {
		if r.ID == id {
			label = r.Label
		}
	}
	return folderErr(FolderSameDisk, "", id, "that folder is on the same disk as %s; pick a folder on another disk", label)
}

// sameVolume is the listed disk (other than skip) whose volume has an id
// in common with v; 0 for none. Each disk's volume is read at once, and
// waited for at most probeWait.
func (d *Disks) sameVolume(ctx context.Context, v VolumeInfo, rows []store.RecordingDisk, skip int64) int64 {
	if len(v.IDs) == 0 {
		return 0
	}
	ids := make([]int64, len(rows))
	var wg sync.WaitGroup
	for i, r := range rows {
		if r.ID == skip {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, err := adminWait(ctx, func() (VolumeInfo, error) { return VolumeOf(r.Path) })
			if err == nil && v.SharesWith(o) {
				ids[i] = r.ID
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id != 0 {
			return id
		}
	}
	return 0
}

// sharedSpace runs the write-and-delete test of dir against each listed
// disk whose free space is within spaceTestNear of dir's, and returns
// the first that shares its space with dir; 0 for none. A disk that does
// not answer in time gives errNoAnswer.
func (d *Disks) sharedSpace(ctx context.Context, dir string, rows []store.RecordingDisk) (int64, error) {
	mine, err := adminWait(ctx, func() (volumeSpace, error) { return d.fs.Space(dir) })
	if err != nil {
		return 0, err
	}
	d.mu.Lock()
	var near []store.RecordingDisk
	for _, r := range rows {
		w := d.watch[r.ID]
		if w == nil || !w.spaceKnown || bad(w.state) {
			continue
		}
		diff := int64(w.space.Free) - int64(mine.Free)
		if diff < 0 {
			diff = -diff
		}
		if uint64(diff) <= spaceTestNear {
			near = append(near, r)
		}
	}
	d.mu.Unlock()
	for _, r := range near {
		shares, err := d.sharesSpace(ctx, dir, r)
		if err != nil {
			return 0, err
		}
		if shares {
			return r.ID, nil
		}
	}
	return 0, nil
}

// relocate moves the listed disk r, found at dir, there: its folder is
// not where it was (a drive letter or mount point that changed). It
// refuses a disk that is connected at its own folder (already_added) and
// the -recordings disk (fixed).
func (d *Disks) relocate(ctx context.Context, r store.RecordingDisk, rows []store.RecordingDisk, dir string, a DiskAdd) (DiskAdded, error) {
	d.mu.Lock()
	w := d.watch[r.ID]
	// A disk that is not connected, or not probed yet, may have moved.
	connected := w != nil && w.state != "" && w.state != DiskOffline
	in := d.inUseRowLocked()
	inUse := in != nil && in.ID == r.ID
	d.mu.Unlock()
	if connected {
		return DiskAdded{}, folderErr(FolderAlreadyAdded, "", r.ID, "that folder holds %s, which is connected at %s", r.Label, r.Path)
	}
	if inUse && d.fixed {
		return DiskAdded{}, folderErr(FolderFixed, "", r.ID, "%s is the folder the service's -recordings argument names; change that argument instead", r.Label)
	}
	env, err := d.folderEnv(ctx, rows, a.Adopt, r.ID)
	if err != nil {
		return DiskAdded{}, err
	}
	if err := checkFolder(ctx, dir, env, CheckKnown); err != nil {
		return DiskAdded{}, err
	}
	moved, err := d.db.RelocateRecordingDisk(ctx, r.ID, dir, a.Actor, a.IP)
	if err != nil {
		return DiskAdded{}, err
	}
	d.log.Warn("a recording disk is found at another folder, and moves there", "disk", r.Label, "from", r.Path, "to", dir, "by", a.Actor)
	if inUse {
		if err := d.setInUse(dir); err != nil {
			// The disk is at dir now, whatever the file says.
			d.log.Warn("cannot name the recordings folder in use in the data folder; a restart records into the one named before", "dir", dir, "err", err)
			d.mu.Lock()
			d.inUse = dir
			d.mu.Unlock()
		}
	}
	if err := d.reload(ctx); err != nil {
		return DiskAdded{}, err
	}
	// Told before its probe, whose change (back online) follows within
	// tellEvery.
	d.mu.Lock()
	c := d.changeLocked(moved, ChangeRelocated, d.now())
	d.mu.Unlock()
	d.tell(c)
	d.probeDisks(ctx, r.ID)
	d.replan(0)
	out := DiskAdded{Relocated: true}
	out.Disk, _ = d.DiskStatus(r.ID)
	return out, nil
}

// setInUse names dir in the recordings-folder file, so that a restart,
// or a downgrade, records there too, and then makes it the folder in
// use. When the file can't be written it changes nothing and says why.
// The -recordings folder is never changed.
func (d *Disks) setInUse(dir string) error {
	d.mu.Lock()
	data := d.dataRec
	d.mu.Unlock()
	if data != "" {
		file := filepath.Join(filepath.Dir(data), RecordingsFolderFile)
		var err error
		if store.SameDiskPath(dir, data) {
			err = os.Remove(file)
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		} else {
			err = writeFileAtomic(file, []byte(dir+"\n"))
		}
		if err != nil {
			return fmt.Errorf("cannot write %s: %w", file, err)
		}
	}
	d.mu.Lock()
	d.inUse = dir
	d.mu.Unlock()
	return nil
}

// writeFileAtomic writes b to name through a file beside it.
func writeFileAtomic(name string, b []byte) error {
	tmp := name + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// DiskStatus is disk id's status; false when it is not listed.
func (d *Disks) DiskStatus(id int64) (DiskStatus, bool) {
	for _, s := range d.DiskStatuses() {
		if s.ID == id {
			return s, true
		}
	}
	return DiskStatus{}, false
}

// DiskUpdate changes a recording disk (PATCH /api/v1/recording-disks/{id}).
type DiskUpdate struct {
	Label *string
	// Mode is store.DiskRecord (take new recordings) or store.DiskDrain
	// (stop taking them).
	Mode *string
	// SetReserve changes the free space to keep to Reserve (nil: the
	// server's).
	SetReserve bool
	Reserve    *int64
}

// UpdateDisk renames a disk, stops or resumes its new recordings, or sets
// the free space to keep on it, and returns it as it is now with the row
// before. Draining the only disk that takes recordings while cameras
// record is refused (last_disk). A disk retired when -recordings changed
// is checked not to share its space with another disk before it takes
// recordings again, as a disk added is (same_disk; not_connected when it
// can't be read or does not answer).
func (d *Disks) UpdateDisk(ctx context.Context, id int64, u DiskUpdate) (before store.RecordingDisk, after DiskStatus, err error) {
	d.admin.Lock()
	defer d.admin.Unlock()
	d.mu.Lock()
	row, ok := d.rowLocked(id)
	rows := slices.Clone(d.rows)
	now := d.now()
	in := d.inUseRowLocked()
	inUse := in != nil && in.ID == id
	var takes, others bool
	if w := d.watch[id]; w != nil && ok && id != 0 {
		takes = d.planDiskLocked(row, w, inUse, now).takes()
		others = d.otherTakesLocked(id, now)
	}
	records := d.recordsLocked()
	d.mu.Unlock()
	if !ok || id == 0 {
		return store.RecordingDisk{}, DiskStatus{}, store.ErrNotFound
	}
	p := store.DiskPatch{Label: u.Label, Mode: u.Mode, SetReserve: u.SetReserve, Reserve: u.Reserve}
	if u.Mode != nil && *u.Mode == store.DiskDrain && row.Mode != store.DiskDrain && takes && !others && records {
		return row, DiskStatus{}, folderErr(FolderLastDisk, "", id, "%s is the only disk that can take recordings; add another disk first", row.Label)
	}
	if u.Mode != nil && *u.Mode == store.DiskRecord && row.SpaceChecked == nil && !inUse {
		// A folder recorded into before -recordings changed: it shares
		// its space with no other disk before it takes recordings.
		if other, err := d.spaceAlone(ctx, row, rows); err != nil {
			return row, DiskStatus{}, err
		} else if other != 0 {
			return row, DiskStatus{}, sameDiskErr(other, rows)
		}
		p.SpaceChecked = &now
	}
	saved, err := d.db.UpdateRecordingDisk(ctx, id, p)
	if err != nil {
		return row, DiskStatus{}, err
	}
	if err := d.reload(ctx); err != nil {
		return row, DiskStatus{}, err
	}
	if u.Mode != nil || u.SetReserve {
		d.replan(0)
	}
	d.mu.Lock()
	c := d.changeLocked(saved, ChangeUpdated, d.now())
	d.mu.Unlock()
	d.tell(c)
	after, _ = d.DiskStatus(id)
	return row, after, nil
}

// spaceAlone checks that the listed disk row shares its space with no
// other listed disk, as a disk added now is checked: its volume id, then
// the write-and-delete test against the disks whose free space is close
// to its own. It returns the disk it shares its space with (0 for none).
// A disk that can't be read, or written to, or that does not answer, is
// a *FolderError not_connected: it can't be checked.
func (d *Disks) spaceAlone(ctx context.Context, row store.RecordingDisk, rows []store.RecordingDisk) (int64, error) {
	id := row.ID
	vol, err := adminWait(ctx, func() (VolumeInfo, error) { return VolumeOf(row.Path) })
	if err != nil {
		return 0, folderErr(FolderNotConnected, "", id, "the folder %s can't be read, so the server can't check that it is on a disk of its own; check that its disk is connected", row.Path)
	}
	if other := d.sameVolume(ctx, vol, rows, id); other != 0 {
		return other, nil
	}
	others := slices.DeleteFunc(slices.Clone(rows), func(r store.RecordingDisk) bool { return r.ID == id })
	other, err := d.sharedSpace(ctx, row.Path, others)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return 0, folderErr(FolderNotConnected, "", id, "the server can't write to the folder %s, so it can't check that it is on a disk of its own; let it write there first", row.Path)
	case errors.Is(err, errNoAnswer), errors.Is(err, fs.ErrNotExist):
		return 0, folderErr(FolderNotConnected, "", id, "the folder %s did not answer while its space was tested; check that its disk is connected", row.Path)
	case err != nil:
		d.log.Warn("the shared-space test of a recording disk failed; the server checks it while it records", "dir", row.Path, "err", err)
		return 0, nil
	}
	return other, nil
}

// addedByAdmin reports whether an admin added the disk, in the app or
// with a tool: one whose space is checked before it takes recordings.
func addedByAdmin(r store.RecordingDisk) bool {
	return r.Origin == store.DiskTool || r.Origin == store.DiskApp
}

// toolSpaceAgain is how long the server waits before it checks again the
// space of a disk added with a tool, after a check that could not run.
var toolSpaceAgain = 10 * time.Minute

// checkToolSpace checks the space of disk id, which "amaxvms add-disk" or
// the Admin Tool added: those tools run in a process of their own, which
// can't hold the other disks' storage guard and retention while the
// write-and-delete test runs, so they leave the test to the server
// (space_checked is null until then). So does the app's Add for a folder
// the server could not write to yet (pre-release review). The disk takes no recordings
// until it passes. One that shares its space with a listed disk is
// grouped with it (section 4.5): the two are planned and cleaned as one
// space, and System health says so. A disk that can't be checked now
// (not connected, or the server can't write there) is checked again
// after toolSpaceAgain.
func (d *Disks) checkToolSpace(ctx context.Context, id int64) {
	defer func() {
		d.mu.Lock()
		d.spaceChecking[id] = false
		d.mu.Unlock()
	}()
	d.admin.Lock()
	defer d.admin.Unlock()
	d.mu.Lock()
	row, ok := d.rowLocked(id)
	rows := slices.Clone(d.rows)
	in := d.inUseRowLocked()
	inUse := in != nil && in.ID == id
	d.mu.Unlock()
	if !ok || row.SpaceChecked != nil || !addedByAdmin(row) || inUse || ctx.Err() != nil {
		return
	}
	other, err := d.spaceAlone(ctx, row, rows)
	if err != nil {
		d.log.Info("the server can't check yet that a recording disk is on a disk of its own; it tries again later", "disk", row.Label, "dir", row.Path, "err", err)
		d.mu.Lock()
		d.spaceTried[id] = d.now()
		d.mu.Unlock()
		return
	}
	if other != 0 {
		g := min(id, other)
		for _, r := range rows {
			if r.ID == other && r.SpaceGroup != nil {
				g = min(g, *r.SpaceGroup)
			}
		}
		d.log.Warn("a recording disk is on the same disk as another: the server treats the two as one", "disk", row.Label, "dir", row.Path, "other", other)
		for _, m := range []int64{id, other} {
			if err := d.db.SetDiskSpaceGroup(ctx, m, &g); err != nil {
				d.log.Warn("cannot note that recording disks share their space", "disk", m, "err", err)
				return
			}
		}
	}
	now := d.now()
	saved, err := d.db.UpdateRecordingDisk(ctx, id, store.DiskPatch{SpaceChecked: &now})
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			d.log.Warn("cannot note that a recording disk's space was checked", "disk", id, "err", err)
		}
		return
	}
	if other == 0 {
		d.log.Info("a recording disk is on a disk of its own and takes recordings now", "disk", row.Label, "dir", row.Path)
	}
	if err := d.reload(ctx); err != nil {
		d.log.Warn("cannot read the recording disks", "err", err)
	}
	d.replan(0)
	d.mu.Lock()
	c := d.changeLocked(saved, ChangeUpdated, d.now())
	d.mu.Unlock()
	d.tell(c)
}

// toolSpaceDueLocked lists the disks added with a tool, or in the app
// while the server could not write there, whose space the server checks
// now: connected and writable, not checked yet, not the
// folder in use, and not tried in the last toolSpaceAgain. It marks them
// as being checked. Only the planner gives a disk recordings, so there is
// nothing to check without it. Call with d.mu held.
func (d *Disks) toolSpaceDueLocked(now time.Time) []int64 {
	if !d.planningLocked() {
		return nil
	}
	in := d.inUseRowLocked()
	var out []int64
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if !addedByAdmin(r) || r.SpaceChecked != nil || in != nil && in.ID == r.ID || w == nil || d.spaceChecking[r.ID] {
			continue
		}
		if w.state != DiskOK && w.state != DiskFull && w.state != DiskDraining {
			continue
		}
		if at, ok := d.spaceTried[r.ID]; ok && now.Sub(at) < toolSpaceAgain && !now.Before(at) {
			continue
		}
		d.spaceChecking[r.ID] = true
		out = append(out, r.ID)
	}
	return out
}

// removedLocked is what row's last count found on it. Call with d.mu
// held.
func (d *Disks) removedLocked(row store.RecordingDisk) DiskRemoved {
	out := DiskRemoved{Disk: row}
	for _, p := range d.paths[row.ID] {
		if p.Files == 0 {
			continue
		}
		out.Bytes += p.Bytes
		out.Files += p.Files
		if out.Oldest.IsZero() || p.Oldest.Before(out.Oldest) {
			out.Oldest = p.Oldest
		}
		if p.Newest.After(out.Newest) {
			out.Newest = p.Newest
		}
	}
	return out
}

// countWait is how long CountDisk waits for a disk's folder to be
// counted.
var countWait = 30 * time.Second

// CountDisk counts the recordings on disk id now, rather than at its next
// scan (up to 5 minutes away): before a disk is removed, what it holds
// decides whether the admin's password is asked again, and what the
// answer and the audit log say was left. A disk that can't be read keeps
// its last count. A folder that is not counted within countWait gives
// ErrNoAnswer.
func (d *Disks) CountDisk(ctx context.Context, id int64) error {
	d.mu.Lock()
	row, ok := d.rowLocked(id)
	w := d.watch[id]
	d.mu.Unlock()
	if !ok || id == 0 {
		return store.ErrNotFound
	}
	if w == nil || !(DiskStatus{State: w.state, Reason: w.reason}).Readable() {
		return nil
	}
	var keep *Retention
	if d.policy != nil {
		if r, err := d.policy(ctx); err == nil {
			keep = &r
		}
	}
	at := d.now()
	gen := d.scanStart(id)
	type result struct {
		paths []store.DiskPath
		err   error
	}
	done := make(chan result, 1)
	go func() {
		p, err := scanFolder(row.Path, keep, at)
		done <- result{p, err}
	}()
	t := time.NewTimer(countWait)
	defer t.Stop()
	select {
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		d.noteScanOf(ctx, id, row.Path, r.paths, at, gen)
		return nil
	case <-t.C:
		return fmt.Errorf("%w within %s", errNoAnswer, countWait)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// homedOnLocked reports whether a stream records onto disk id now. Call
// with d.mu held.
func (d *Disks) homedOnLocked(id int64) bool {
	for _, h := range d.homes {
		if h.DiskID == id {
			return true
		}
	}
	return false
}

// recordsLocked reports whether cameras record: a plan pass gave a stream
// a disk, or found one with none. Call with d.mu held.
func (d *Disks) recordsLocked() bool {
	if len(d.plan.noHome) > 0 {
		return true
	}
	for _, h := range d.homes {
		if h.DiskID != 0 {
			return true
		}
	}
	return false
}

// DiskRemoved is what RemoveDisk took off the list.
type DiskRemoved struct {
	Disk store.RecordingDisk
	// Bytes, Oldest and Newest are the recordings its last scan found
	// there, which stay in its folder.
	Bytes          int64
	Files          int
	Oldest, Newest time.Time
}

// RemoveDisk takes disk id off the list (DELETE
// /api/v1/recording-disks/{id}). Its streams move to other disks first
// (reason removed), then it is removed; its files stay in its folder. It
// refuses the -recordings disk (fixed), and the only disk that takes
// recordings while cameras record, or a disk cameras still record onto
// that no other disk can take them from (a draining one, last_disk). The folder in use passes
// to another disk that takes recordings, which the recordings-folder
// file then names; without one, removing it is refused (last_disk).
func (d *Disks) RemoveDisk(ctx context.Context, id int64) (DiskRemoved, error) {
	d.admin.Lock()
	defer d.admin.Unlock()
	d.mu.Lock()
	row, ok := d.rowLocked(id)
	if !ok || id == 0 {
		d.mu.Unlock()
		return DiskRemoved{}, store.ErrNotFound
	}
	now := d.now()
	in := d.inUseRowLocked()
	inUse := in != nil && in.ID == id
	var takes bool
	if w := d.watch[id]; w != nil {
		takes = d.planDiskLocked(row, w, inUse, now).takes()
	}
	others := d.otherTakesLocked(id, now)
	records := d.recordsLocked()
	homed := d.homedOnLocked(id)
	next := ""
	if inUse {
		for _, r := range d.rows {
			w := d.watch[r.ID]
			if r.ID != id && w != nil && d.planDiskLocked(r, w, false, now).takes() {
				next = r.Path
				break
			}
		}
	}
	out := d.removedLocked(row)
	d.mu.Unlock()
	switch {
	case inUse && d.fixed:
		return out, folderErr(FolderFixed, "", id, "%s is the folder the service's -recordings argument names, so it can't be removed here", row.Label)
	case (takes || homed) && !others && records:
		// A draining or retired disk the cameras still record onto
		// (no other disk can take them) counts as well.
		return out, folderErr(FolderLastDisk, "", id, "%s is the only disk that can take recordings; add another disk first", row.Label)
	case inUse && next == "":
		return out, folderErr(FolderLastDisk, "", id, "%s is the recordings folder in use, and no other disk can take recordings; add another disk first", row.Label)
	}

	// Its streams move first, so MediaMTX never records into a folder no
	// disk is at.
	d.mu.Lock()
	d.removing[id] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.removing, id)
		d.mu.Unlock()
	}()
	d.planPass(ctx)
	// A stream the pass found no other disk for stays here: removing the
	// disk would leave it with none.
	d.mu.Lock()
	stuck := d.homedOnLocked(id) && d.recordsLocked()
	d.mu.Unlock()
	if stuck {
		return out, folderErr(FolderLastDisk, "", id, "cameras still record onto %s and no other disk can take them; add another disk first", row.Label)
	}
	// What is left in its folder is counted now its streams have moved
	// away: the last count may be up to 5 minutes old.
	if err := d.CountDisk(ctx, id); err != nil {
		d.log.Warn("cannot count the recordings on a recording disk before removing it; its last count is reported", "disk", row.Label, "err", err)
	}
	d.mu.Lock()
	out = d.removedLocked(row)
	d.mu.Unlock()
	// The folder in use passes to the next disk before the row goes, so
	// that a start after a crash in between never finds the
	// recordings-folder file naming a folder that is no longer listed
	// (it would record there, with the planner off).
	if inUse {
		if err := d.setInUse(next); err != nil {
			d.log.Warn("cannot hand the recordings folder in use to another disk; the disk stays listed", "disk", row.Label, "next", next, "err", err)
			return out, fmt.Errorf("the recordings folder in use can't be handed to another disk: %w", err)
		}
	}
	if err := d.db.RemoveRecordingDisk(ctx, id); err != nil {
		if inUse {
			if rerr := d.setInUse(row.Path); rerr != nil {
				d.log.Warn("cannot name the recordings folder in use again after a failed removal", "dir", row.Path, "err", rerr)
			}
		}
		return out, err
	}
	d.log.Info("a recording disk is removed from the list; its files stay", "disk", row.Label, "dir", row.Path, "bytes", out.Bytes)
	if err := d.reload(ctx); err != nil {
		d.log.Warn("cannot read the recording disks after one was removed", "err", err)
	}
	d.mu.Lock()
	delete(d.toldAt, id)
	delete(d.held, id)
	d.mu.Unlock()
	d.replan(0)
	if d.changed != nil {
		d.changed(DiskChange{DiskID: id, Label: row.Label, Mode: row.Mode, Change: ChangeRemoved})
	}
	return out, nil
}

// DiskVolume is one of the server's volumes, for the Add disk dialog
// (GET /api/v1/recording-disks/volumes).
type DiskVolume struct {
	Volume
	// DiskID is the recording disk on it; 0 for none.
	DiskID  int64  `json:"disk_id,omitempty"`
	FSType  string `json:"fs_type"`
	Network bool   `json:"network"`
	// MountWarning says why the volume may not be there when the server
	// starts: "desktop" (mounted by a desktop for a person who signed
	// in), "macos_login" (macOS mounts it only once someone logs in) or
	// "network".
	MountWarning string `json:"mount_warning,omitempty"`
}

// Mount warnings (DiskVolume.MountWarning).
const (
	MountDesktop    = "desktop"
	MountMacOSLogin = "macos_login"
	MountNetwork    = "network"
)

// listVolumes is Volumes; tests replace it.
var listVolumes = Volumes

// DiskVolumes lists the server's volumes, each with the recording disk on
// it, its file system, and whether it may be missing when the server
// starts. Each look waits at most probeWait.
func (d *Disks) DiskVolumes(ctx context.Context) ([]DiskVolume, error) {
	vols, err := adminWait(ctx, func() ([]Volume, error) { return listVolumes(), nil })
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	rows := slices.Clone(d.rows)
	d.mu.Unlock()
	out := make([]DiskVolume, len(vols))
	// What each volume, and each disk's folder, is on. A disk whose
	// folder can't be read is on none of them.
	volInfo := make([]*VolumeInfo, len(vols))
	diskInfo := make([]*VolumeInfo, len(rows))
	var wg sync.WaitGroup
	look := func(dir string, into **VolumeInfo) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if info, err := adminWait(ctx, func() (VolumeInfo, error) { return VolumeOf(dir) }); err == nil {
				*into = &info
			}
		}()
	}
	for i, v := range vols {
		out[i].Volume = v
		look(v.Path, &volInfo[i])
	}
	for i, r := range rows {
		look(r.Path, &diskInfo[i])
	}
	wg.Wait()
	for i, v := range vols {
		if info := volInfo[i]; info != nil {
			out[i].FSType, out[i].Network = info.FSType, info.Network
		}
		// The disk on it: the volume with the longest path that holds
		// it, and only when the disk's folder is on that volume. One on a
		// volume that is not listed (a separate /home or /opt partition)
		// is on none of them, not on the volume whose path holds it.
		for j, r := range rows {
			if !inside(r.Path, v.Path) || volInfo[i] == nil || diskInfo[j] == nil || !diskInfo[j].SharesWith(*volInfo[i]) {
				continue
			}
			best := true
			for _, o := range vols {
				if len(o.Path) > len(v.Path) && inside(r.Path, o.Path) {
					best = false
				}
			}
			if best && out[i].DiskID == 0 {
				out[i].DiskID = r.ID
			}
		}
	}
	hints, err := adminWait(ctx, func() (mountHints, error) { return readMountHints(runtime.GOOS), nil })
	if err != nil {
		hints = mountHints{} // the warnings by path alone
	}
	for i := range out {
		out[i].MountWarning = mountWarning(runtime.GOOS, out[i].Path, out[i].Network, hints)
	}
	return out, nil
}

// GrantForDisk is the advice for a disk waiting for access, from what was
// found of its volume when it was added; nil for a disk that is not.
// It reads no disk.
func GrantForDisk(s DiskStatus) *Grant {
	if s.State != DiskNoAccess {
		return nil
	}
	g := GrantFor(s.Path, VolumeInfo{FSType: s.FSType, Network: s.Network}, CurrentAccount())
	return &g
}

// ErrNoAnswer means a folder did not answer in time.
var ErrNoAnswer = errNoAnswer

// RecordsOn is, by camera and role (hi, lo), the disk each recorded
// stream records onto now: with the planner, its home (none while no disk
// can take it); without, the folder in use (0 when it is no recording
// disk). It reads only memory.
func (d *Disks) RecordsOn(cams []store.Camera) map[int64]map[string]int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	planning := d.planningLocked()
	in := int64(0)
	if r := d.inUseRowLocked(); r != nil {
		in = r.ID
	}
	out := map[int64]map[string]int64{}
	for _, c := range cams {
		sel := SelectStreams(c)
		for _, role := range []string{"hi", "lo"} {
			if _, ok := sel[role]; !ok || !Recorded(c, role) {
				continue
			}
			id := in
			if planning {
				id = d.homes[PathName(c.ID, role)].DiskID
				if id == 0 {
					continue
				}
			} else if d.inUse == "" {
				continue
			}
			if out[c.ID] == nil {
				out[c.ID] = map[string]int64{}
			}
			out[c.ID][role] = id
		}
	}
	return out
}
