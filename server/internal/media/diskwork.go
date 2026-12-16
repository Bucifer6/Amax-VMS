package media

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// How often each recording disk's upkeep runs (section 3.7 of
// docs/product/recording-disks-design.md). Tests shorten them.
var (
	// guardEvery is the time between turns: the storage guard and the
	// unreadable check run at each.
	guardEvery = time.Minute
	// retainEvery is the time between retention sweeps of a disk.
	retainEvery = 5 * time.Minute
	// scanEvery is the time between scans of a disk.
	scanEvery = 5 * time.Minute
)

// segmentSpan is how long a segment runs at most: MediaMTX starts a new
// one every 10 minutes (recordSegmentDuration).
const segmentSpan = 10 * time.Minute

// DiskPruned is one pass of a disk's storage guard that deleted the
// oldest recordings to keep its free space.
type DiskPruned struct {
	// DiskID is the disk's id, and Label its name; 0 and "" for the
	// recordings folder in use while it is not a recording disk.
	DiskID int64
	Label  string
	Files  int
	Bytes  int64
	// Disk is the disk's size and free space after.
	Disk Disk
}

// diskWork is the upkeep of one recording disk: whether its turn runs,
// and what its last turns did.
type diskWork struct {
	// dir is the folder the marks below are for: they start again when
	// the disk moves to another folder.
	dir string
	// busy is true while a turn runs. A turn that is due while the last
	// is still running (a disk that hangs) is skipped; skipped says that
	// was logged, once until the running turn ends.
	busy, skipped bool
	// unreadableTo is how far the unreadable check has looked (see
	// upkeep.checkUnreadable).
	unreadableTo time.Time
	// retained and scanned are when retention and the scan last ran, on
	// the clock that never jumps; retainedOK and scannedOK say they ran.
	retained, scanned     time.Duration
	retainedOK, scannedOK bool
	// setAside counts the segments in the disk's UnplayableFolder.
	setAside int
}

// diskJob is one disk's turn: what runs, on which folder.
type diskJob struct {
	id    int64
	row   store.RecordingDisk
	work  *diskWork
	guard bool
	// roots are the folders the guard frees space in: the disk's, or the
	// folders of its space group (section 4.5); nil: the disk's own, with
	// every stream recording into it, as before the planner.
	roots []FreeRoot
	// unreadable and retain delete recordings: they run on a disk that
	// can be written to. scan only reads.
	unreadable, retain, scan bool
	// scanFirst is true for the disk's first scan (since the start, or
	// since it moved to another folder). It runs before the unreadable
	// check and retention, which on a first turn may take minutes (the
	// first unreadable pass opens every segment): until a disk is
	// scanned, nothing knows what it holds, and System health can't
	// count the recordings.
	scanFirst bool
}

// runUpkeep runs a turn of every disk's upkeep at once, then every
// guardEvery, until ctx ends.
func (d *Disks) runUpkeep(ctx context.Context) {
	since := sinceStart()
	t := time.NewTicker(guardEvery)
	defer t.Stop()
	for {
		// The plan runs before the guards, so a full disk's streams have
		// left it, when another disk has room, before its oldest go.
		d.planPass(ctx)
		// Round(0) drops the monotonic reading: the wall clock is what
		// retention goes by, and what may jump.
		d.upkeepTurn(ctx, d.now().Round(0), since())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// upkeepTurn starts the turn of each disk that has one due, each in a
// goroutine of its own, so a disk that hangs holds up only its own
// upkeep (section 4.6). wall is the wall clock now, and mono the time
// since the upkeep began on a clock that never jumps. It returns a group
// the turns are done with.
//
// At each turn, every minute:
//   - the storage guard keeps the free space of each disk the cameras
//     record into: with the planner (build step 6), of each space that
//     takes recordings or has streams homed on it, over the folders of
//     the space; without it, of the folder in use (no other disk takes
//     recordings, so none needs room kept);
//   - the unreadable check runs, on a disk that can be written to;
//   - every 5 minutes, retention, on a disk that can be written to, unless
//     the wall clock has jumped ahead (a pause for every disk);
//   - every 5 minutes, the scan, on a disk that can be read, whatever the
//     retention settings or the clock.
func (d *Disks) upkeepTurn(ctx context.Context, wall time.Time, mono time.Duration) *sync.WaitGroup {
	paused := d.up.observeClock(wall, mono, d.log)
	var wg sync.WaitGroup
	d.mu.Lock()
	defer d.mu.Unlock()
	in := int64(0)
	if r := d.inUseRowLocked(); r != nil {
		in = r.ID
	}
	ids := make([]int64, 0, len(d.watch))
	for id := range d.watch {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	guards := d.guardRootsLocked()
	for _, id := range ids {
		w := d.watch[id]
		row, ok := d.rowLocked(id)
		if !ok || w.state == "" || w.fresh {
			continue // not probed yet
		}
		wk := d.work[id]
		if wk == nil || !wk.busy && !store.SameDiskPath(wk.dir, row.Path) {
			// A disk that moves to another folder starts again; one whose
			// turn still runs on the old folder waits for it.
			wk = &diskWork{dir: row.Path}
			d.work[id] = wk
		}
		writable := !bad(w.state)
		readable := (DiskStatus{State: w.state, Reason: w.reason}).Readable()
		roots, guarded := guards[id]
		if guards == nil {
			guarded = id == in && d.inUse != ""
		}
		// A shared-space test against the disk keeps its guard and
		// retention from freeing space meanwhile.
		held := d.paused[id] > 0
		j := diskJob{id: id, row: row, work: wk, roots: roots,
			guard:      writable && guarded && !held,
			unreadable: writable,
			retain:     writable && !paused && !held && (!wk.retainedOK || mono-wk.retained >= retainEvery),
			scan:       readable && (!wk.scannedOK || mono-wk.scanned >= scanEvery),
		}
		j.scanFirst = j.scan && !wk.scannedOK
		if !j.guard && !j.unreadable && !j.retain && !j.scan {
			continue
		}
		if wk.busy {
			if !wk.skipped {
				wk.skipped = true
				d.log.Warn("a recording disk's upkeep is still running from before, so it is skipped this time: the disk may not be answering",
					"disk", row.Label, "dir", row.Path)
			}
			continue
		}
		wk.busy = true
		// Retention and the scan count as run when they start: one that
		// hangs is not started again at each turn.
		if j.retain {
			wk.retained, wk.retainedOK = mono, true
		}
		if j.scan {
			wk.scanned, wk.scannedOK = mono, true
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.maintain(ctx, j, wall)
		}()
	}
	for id, wk := range d.work {
		if d.watch[id] == nil && !wk.busy {
			delete(d.work, id) // the disk left the list
		}
	}
	return &wg
}

// maintain runs one disk's turn: the storage guard, the unreadable check,
// retention and the scan, in turn, as j says; a disk's first scan comes
// before the unreadable check (diskJob.scanFirst).
func (d *Disks) maintain(ctx context.Context, j diskJob, wall time.Time) {
	defer func() {
		d.mu.Lock()
		j.work.busy, j.work.skipped = false, false
		d.mu.Unlock()
	}()
	if d.hold != nil {
		d.hold(j.id)
	}
	dir := j.row.Path
	log := d.log.With("disk", j.row.Label, "dir", dir)
	if j.id == 0 {
		log = d.log.With("dir", dir)
	}
	// The rules are read once a turn, and only when needed.
	var rules *Retention
	policy := func(ctx context.Context) (Retention, error) {
		if rules != nil {
			return *rules, nil
		}
		r, err := d.policy(ctx)
		if err == nil {
			rules = &r
		}
		return r, err
	}

	if j.guard {
		space := func() (Disk, error) {
			s, err := d.fs.Space(dir)
			return Disk{Total: s.Total, Free: s.Free}, err
		}
		reserve := func(disk Disk) uint64 { return d.reserve(j.row, disk) }
		roots := j.roots
		if roots == nil {
			roots = []FreeRoot{{Dir: dir, Home: EveryStream}}
		}
		freed, disk := guardSpace(ctx, roots, space, reserve, policy, &d.up, wall, log)
		if freed.Files > 0 && d.pruned != nil {
			d.pruned(DiskPruned{DiskID: j.id, Label: j.row.Label, Files: freed.Files, Bytes: freed.Bytes, Disk: disk})
		}
	}
	// The scan only lists the folders and reads the files' sizes.
	scan := func() {
		// Without the rules, nothing counts as kept by a bookmark.
		var keep *Retention
		if r, err := policy(ctx); err == nil {
			keep = &r
		}
		gen := d.scanStart(j.id)
		paths, err := scanFolder(dir, keep, wall)
		if err != nil {
			log.Warn("cannot count the recordings on a recording disk", "err", err)
			return
		}
		d.noteScanOf(ctx, j.id, j.row.Path, paths, wall, gen)
	}
	if j.scan && j.scanFirst {
		scan()
	}
	if j.unreadable {
		if d.holdUnreadable != nil {
			d.holdUnreadable(j.id)
		}
		d.mu.Lock()
		since := j.work.unreadableTo
		d.mu.Unlock()
		to := d.up.checkUnreadable(ctx, dir, since, wall, policy, log)
		aside := countSetAside(dir)
		d.mu.Lock()
		j.work.unreadableTo, j.work.setAside = to, aside
		d.mu.Unlock()
	}
	if j.retain {
		if r, err := policy(ctx); err != nil {
			if ctx.Err() == nil {
				log.Warn("cannot read the retention rules", "err", err)
			}
		} else {
			n, err := ApplyRetention(dir, r, wall)
			if n > 0 {
				log.Info("deleted recordings past their retention", "files", n)
			}
			if err != nil {
				log.Warn("cannot delete some old recordings", "err", err)
			}
		}
	}
	if j.scan && !j.scanFirst {
		scan()
	}
}

// guardRootsLocked gives, with the planner, the disks whose storage guard
// runs, each with the folders it frees space in: each space (a disk, or
// the disks of a space group, by its lowest member that can be written
// to) that takes recordings or has streams homed on it. The newest
// segment of a stream is kept only in the folder of its home disk
// (section 3.7). Nil without the planner. Call with d.mu held.
func (d *Disks) guardRootsLocked() map[int64][]FreeRoot {
	if !d.planningLocked() {
		return nil
	}
	now := d.now()
	in := d.inUseRowLocked()
	homes := make(map[string]int64, len(d.homes))
	used := map[int64]bool{}
	for p, h := range d.homes {
		homes[p] = h.DiskID
		used[h.DiskID] = true
	}
	groups := map[int64][]store.RecordingDisk{}
	var order []int64
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if w == nil || w.state == "" || bad(w.state) {
			continue
		}
		g := r.ID
		if r.SpaceGroup != nil {
			g = *r.SpaceGroup
		}
		if groups[g] == nil {
			order = append(order, g)
		}
		groups[g] = append(groups[g], r)
	}
	out := map[int64][]FreeRoot{}
	for _, g := range order {
		members := groups[g]
		needed := false
		var roots []FreeRoot
		for _, r := range members {
			w := d.watch[r.ID]
			needed = needed || used[r.ID] || d.planDiskLocked(r, w, in != nil && in.ID == r.ID, now).takes()
			id := r.ID
			roots = append(roots, FreeRoot{Dir: r.Path, Home: func(path string) bool { return homes[path] == id }})
		}
		if needed {
			out[members[0].ID] = roots
		}
	}
	return out
}

// noteScan keeps what a scan of disk id at dir found, at at: in the store
// for a recording disk, in memory for the folder in use that is none.
// Nothing is kept once the disk has left dir (a swap or a move while the
// scan ran): what it found is another disk's, and the disk's next turn
// scans its new folder. Nor is a scan that started before the last one
// kept (an upkeep scan that ends after CountDisk's): gen is the scan's
// number from scanStart.
func (d *Disks) noteScan(ctx context.Context, id int64, dir string, paths []store.DiskPath, at time.Time) {
	d.noteScanOf(ctx, id, dir, paths, at, d.scanStart(id))
}

// scanStart numbers a scan of disk id as it starts.
func (d *Disks) scanStart(id int64) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.scanGen++
	return d.scanGen
}

// noteScanOf is noteScan for the scan numbered gen.
func (d *Disks) noteScanOf(ctx context.Context, id int64, dir string, paths []store.DiskPath, at time.Time, gen uint64) {
	still := func() bool {
		row, ok := d.rowLocked(id)
		return ok && store.SameDiskPath(row.Path, dir)
	}
	d.mu.Lock()
	ok := still() && gen > d.scanKept[id]
	d.mu.Unlock()
	if !ok {
		return // removed or moved meanwhile, or counted again since
	}
	if id != 0 {
		// The store saves it only while the disk is at dir there too: the
		// list in memory is read from it every 10 seconds.
		if err := d.db.SetDiskPaths(ctx, id, dir, paths, at); err != nil {
			if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrDiskMoved) && ctx.Err() == nil {
				d.log.Warn("cannot save what a recording disk holds", "disk", id, "err", err)
			}
			return
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !still() || gen <= d.scanKept[id] {
		return // removed or moved meanwhile, or counted again since
	}
	d.scanKept[id] = gen
	byPath := make(map[string]store.DiskPath, len(paths))
	for _, p := range paths {
		p.DiskID, p.ScannedAt = id, at
		byPath[p.Path] = p
	}
	d.paths[id] = byPath
	d.scanMem[id] = at
	if at.After(d.scanned[id]) {
		d.scanned[id] = at
	}
}

// scanFolder adds up the recordings in the recording disk folder dir by
// stream (section 5.1, recording_disk_paths): how many files and bytes,
// how many bytes a bookmark keeps (keep; nil: none), the start of the
// oldest segment, the start of the newest plus 10 minutes, or its last
// change if sooner, and the bytes of the segments that started in the 24
// hours before now. A folder that is missing holds nothing.
func scanFolder(dir string, keep *Retention, now time.Time) ([]store.DiskPath, error) {
	segs, err := segments(dir)
	if err != nil {
		return nil, err
	}
	byPath := map[string]*store.DiskPath{}
	newest := map[string]time.Time{}
	for _, s := range segs {
		p := byPath[s.path]
		if p == nil {
			p = &store.DiskPath{Path: s.path}
			byPath[s.path] = p
		}
		p.Files++
		p.Bytes += s.size
		if keep != nil && keep.protected(pathCamera(s.path), s.start, s.end) {
			p.ProtectedBytes += s.size
		}
		if p.Oldest.IsZero() || s.start.Before(p.Oldest) {
			p.Oldest = s.start
		}
		if !s.start.Before(newest[s.path]) {
			newest[s.path] = s.start
			p.Newest = s.start.Add(segmentSpan)
			if s.end.After(s.start) && s.end.Before(p.Newest) {
				p.Newest = s.end
			}
		}
		if s.start.After(now.Add(-24 * time.Hour)) {
			p.DayBytes += s.size
		}
	}
	out := make([]store.DiskPath, 0, len(byPath))
	for _, p := range byPath {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b store.DiskPath) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		}
		return 0
	})
	return out, nil
}

// RetentionPaused says whether deleting old recordings is paused on every
// disk because the wall clock jumped forward.
func (d *Disks) RetentionPaused() ClockJump { return d.up.retentionPaused() }

// AcceptClock is an admin saying the server's clock is right after it
// jumped forward: the jump is forgotten, and the disks' next retention
// sweeps delete old recordings past their retention at the new time. It
// returns how far the clock had jumped, and false when deleting was not
// paused (nothing is changed then).
func (d *Disks) AcceptClock() (time.Duration, bool) { return d.up.acceptClock(d.log) }

// DeletedEarly lists, by camera, the recording the storage guards deleted
// before the camera's retention was up, since the server started.
func (d *Disks) DeletedEarly() map[int64]Early { return d.up.deletedEarly() }

// UncheckedRecordings sums up the recordings the disks' unreadable checks
// could not read on their last passes, which they keep.
func (d *Disks) UncheckedRecordings() UncheckedRecordings { return d.up.uncheckedRecordings() }

// NoteSkipped is told of a recording the recorded-video server left out
// (recordings.Config.OnSkipped). A segment of a stream's folder on a
// recording disk, or in the folder in use, that it could not open or read
// (reason "open") is kept with those the unreadable check could not read
// (UncheckedRecordings): System health lists it, and the check of its
// disk tries it again at the next turn. Only a disk whose unreadable
// check runs (one that can be written to, or is not probed yet) keeps
// it: on another, nothing would try it again. The others are left
// alone, as Manager.NoteSkipped says. It reads only memory, so it may be
// called from a request.
func (d *Disks) NoteSkipped(sk recordings.Skipped) {
	if sk.Reason != "open" || sk.File == "" || errors.Is(sk.Err, fs.ErrNotExist) {
		return
	}
	file := filepath.Clean(sk.File)
	folder := filepath.Dir(file)
	d.mu.Lock()
	checked := func(id int64) bool {
		w := d.watch[id]
		return w != nil && !bad(w.state)
	}
	found := d.inUse != "" && d.inUseRowLocked() == nil && checked(0) && isStreamFolder(d.inUse, folder)
	for _, r := range d.rows {
		found = found || checked(r.ID) && isStreamFolder(r.Path, folder)
	}
	now := d.now()
	d.mu.Unlock()
	if found {
		d.up.note(file, sk.Err, now)
	}
}
