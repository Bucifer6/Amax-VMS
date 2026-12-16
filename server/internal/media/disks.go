package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Recording disk states (DiskStatus.State), as section 4.2 of
// docs/product/recording-disks-design.md lists them.
const (
	DiskOK       = "ok"
	DiskFull     = "full"
	DiskDraining = "draining"
	DiskOffline  = "offline"
	DiskNoAccess = "no_access"
	DiskError    = "error"
)

// Why a recording disk is in its state (DiskStatus.Reason).
const (
	ReasonMissingFolder = "missing_folder"
	ReasonMissingMarker = "missing_marker"
	ReasonWrongDisk     = "wrong_disk"
	ReasonReadOnly      = "read_only"
	ReasonIOError       = "io_error"
	ReasonNotAnswering  = "not_answering"
	ReasonLink          = "link"
	ReasonNoAccess      = "no_access"
	ReasonFull          = "full"
	ReasonNoSpace       = "no_space"
	ReasonQuota         = "quota"
)

// How the disks are probed (section 4.1).
var (
	// probeEvery is the time between probes of each disk, and between
	// readings of the disk list.
	probeEvery = 10 * time.Second
	// probeWait is how long a probe may take before its disk is not
	// answering.
	probeWait = 5 * time.Second
)

const (
	// goodProbes is how many passing probes in a row bring a disk that
	// failed back.
	goodProbes = 3
	// dropWindow and unstableDrops: a disk that drops out unstableDrops
	// times within dropWindow is unstable until dropWindow after the last
	// drop-out; one more while it is unstable keeps it so for dropWindow
	// after that one.
	dropWindow    = time.Hour
	unstableDrops = 3
	// fullFor is how long a disk counts as full after a write was refused
	// for want of space or quota.
	fullFor = time.Minute
)

// DiskStatus is what the server knows of a recording disk now, from its
// row in the disk list and its last probe. It is read from memory only.
type DiskStatus struct {
	// ID is the disk's id; 0 for the recordings folder in use while it is
	// not one of the recording disks, which is checked as before
	// recording disks: it only needs its marker file.
	ID     int64
	UID    string
	Label  string
	Path   string
	Mode   string // store.DiskRecord or store.DiskDrain
	Origin string // store.DiskFirst and the others; "" for ID 0
	// Reserve is the disk's own free space to keep, in bytes; nil uses
	// the server's.
	Reserve *int64
	// State and Reason are as section 4.2 says; both "" before the first
	// probe.
	State, Reason string
	// Since is when State or Reason last changed.
	Since time.Time
	// OfflineSince is when the disk stopped being connected or working,
	// while it isn't; zero while it is.
	OfflineSince time.Time
	// Detail is the error the last failing probe met.
	Detail string
	// Total and Free are the volume's size and free space; SpaceKnown is
	// false while they can't be read.
	Total, Free uint64
	SpaceKnown  bool
	// CheckedAt is when the disk was last probed.
	CheckedAt time.Time
	// Unstable is true from the disk's unstableDrops-th drop-out within an
	// hour until UnstableUntil, an hour after its last drop-out; DropOuts
	// counts its drop-outs in the last hour.
	Unstable      bool
	UnstableUntil time.Time
	DropOuts      int
	// InUse is true for the folder the server records into now.
	InUse bool
	// Paths is what the disk's last scan found of each stream's
	// recordings, by path, and ScannedAt when that was; zero when it has
	// not been scanned (build step 5).
	Paths     []store.DiskPath
	ScannedAt time.Time
	// SetAside counts the recordings in the disk's UnplayableFolder, at
	// its last unreadable check.
	SetAside int
	// What the planner gives the disk (build step 6). Takes is true when
	// new streams may go onto it. Load is the bytes a second of the streams
	// homed on it, Streams how many there are and Cameras of how many
	// cameras. Away counts the cameras whose streams prefer it but record
	// on another disk now, and Stopped those that prefer it and record
	// nowhere.
	Takes                           bool
	Load                            float64
	Streams, Cameras, Away, Stopped int
	// BarredUntil: MediaMTX kept failing to write to it, so it takes no new
	// recordings until then (state error, reason write_errors).
	BarredUntil time.Time
	// Group is the lowest id of the disks it shares its space with; 0
	// when it shares it with none.
	Group int64
	// Retired: a folder recorded into before the folder in use changed,
	// which takes no recordings until an admin lets it (see retired).
	Retired bool
	// Fixed: the service's -recordings argument names it.
	Fixed bool
	// FSType and Network are what its volume was found to be when it was
	// added; AwaitAccess, that the server could not make or mark its
	// folder then.
	FSType      string
	Network     bool
	AwaitAccess bool
	AddedAt     time.Time
	AddedBy     string
}

// RecordingsBytes adds up the recordings the disk's last scan found.
func (s DiskStatus) RecordingsBytes() int64 {
	var n int64
	for _, p := range s.Paths {
		n += p.Bytes
	}
	return n
}

// Readable reports whether recordings may be read from the disk: in
// every state but offline and not answering.
func (s DiskStatus) Readable() bool {
	switch s.State {
	case DiskOffline:
		return false
	case DiskError:
		return s.Reason != ReasonNotAnswering
	}
	return true
}

// Writable reports whether recordings can be written to the disk: ok,
// full or draining, or not probed yet, or barred for MediaMTX's write
// errors (it passes the server's own test).
func (s DiskStatus) Writable() bool {
	switch s.State {
	case DiskOK, DiskFull, DiskDraining, "":
		return true
	case DiskError:
		return s.Reason == ReasonWriteErrors
	}
	return false
}

// bad reports whether a state is one a disk fails in.
func bad(state string) bool {
	return state == DiskOffline || state == DiskError || state == DiskNoAccess
}

// DisksConfig configures the recording disks.
type DisksConfig struct {
	Store *store.Store
	// DataDir is the data folder. <data>/recordings is the one disk folder
	// the server makes and marks when it is missing: it is on the data
	// folder's own disk, so it can't be the empty mount point of a disk
	// that is not connected.
	DataDir string
	// InUse is the recordings folder the server records into now: the
	// -recordings argument, else the recordings-folder file's, else
	// <data>/recordings.
	InUse string
	// Fixed is true when InUse is the service's -recordings argument: that
	// disk can't be removed in the app, nor moved to another folder.
	Fixed bool
	// ServerID is this server's install id (store.InstallID); "" when it
	// can't be read, and then no marker's server line is rewritten.
	ServerID string
	// MinFree is the free space to keep on a disk with no reserve of its
	// own (-min-free-gb); 0 uses MinFree of each disk.
	MinFree uint64
	// Retention gives the rules recordings are kept by: each camera's
	// retention and the recordings bookmarks keep. With it, Start also
	// runs each disk's upkeep (build step 5): the storage guard, the
	// retention sweep, the check for unreadable recordings and the scan.
	// Nil runs none, as in tests of the probes.
	Retention func(context.Context) (Retention, error)
	// Pruned is told when a disk's storage guard deleted the oldest
	// recordings to keep its free space; nil: nobody is.
	Pruned func(DiskPruned)
	// Cameras reads the cameras. With it, Start also runs the planner
	// (build step 6), which gives each recorded stream a disk of its own
	// (section 3 of docs/product/recording-disks-design.md); nil runs
	// none, and every stream records into the folder in use.
	Cameras func(context.Context) ([]store.Camera, error)
	// Busy lists the cameras with an open alarm or an event in the last 2
	// minutes, whose streams the planner moves only when it must; nil:
	// none is.
	Busy func() map[int64]bool
	// Changed is told of each change of a recording disk, for the
	// storage.disks event (section 10.9): at most one per disk every 10
	// seconds, and one for the streams each plan pass moved. Nil: nobody
	// is.
	Changed func(DiskChange)
	Log     *slog.Logger
}

// Disks is the server's list of recording disks, with each disk's state
// (build step 4 of docs/product/recording-disks-design.md). It reads the
// list from the store at start and every 10 seconds, and probes each
// disk every 10 seconds: its folder, its marker file, its free space and
// a small write, within 5 seconds. A disk that fails a probe is offline,
// in error or waiting for access at once, and works again after three
// probes in a row pass. The recorded-video server finds recordings
// through Lookup, which reads only memory.
//
// Until the planner of build step 6 gives each camera stream a disk of
// its own, every stream records into the folder in use (DisksConfig.InUse),
// as before; while that folder can't take recordings, watchers registered
// with OnRecordingsDown are told so, and the media manager switches
// recording off until it can.
//
// It is built whether or not MediaMTX is installed. It is safe for
// concurrent use.
type Disks struct {
	db       *store.Store
	log      *slog.Logger
	dataRec  string // <data>/recordings, absolute
	inUse    string
	fixed    bool
	serverID string
	minFree  uint64
	fs       diskFS
	now      func() time.Time

	cams atomic.Pointer[map[int64]bool]

	// policy and pruned are DisksConfig's Retention and Pruned.
	policy func(context.Context) (Retention, error)
	pruned func(DiskPruned)
	// up is what every disk's upkeep keeps between turns.
	up upkeep
	// hold, in tests, is called at the start of each disk's turn, and
	// holdUnreadable before its unreadable check.
	hold, holdUnreadable func(id int64)

	round sync.Mutex // one probe round at a time

	mu      sync.Mutex
	rows    []store.RecordingDisk
	watch   map[int64]*diskWatch
	homes   map[string]store.StreamHome
	paths   map[int64]map[string]store.DiskPath
	scanned map[int64]time.Time
	// scanMem is when each disk was scanned in this run, which the store
	// can't say of a disk that holds nothing (it keeps a row per stream),
	// nor of the folder in use while it is no recording disk (id 0).
	scanMem map[int64]time.Time
	// scanGen numbers scans as they start, and scanKept is the number of
	// the scan each disk's count is from: a scan that started before it
	// is not kept.
	scanGen  uint64
	scanKept map[int64]uint64
	// work is each disk's upkeep.
	work map[int64]*diskWork
	// paused counts, by disk, the shared-space tests that keep its guard
	// and retention from starting (pauseUpkeep).
	paused map[int64]int
	// downTold is what the watchers were last told, and told whether they
	// have been told anything.
	watchers []func(since time.Time)
	downTold time.Time
	told     bool
	// plan is the planner's (build step 6).
	plan planState
	// admin lets one admin change of the disk list run at a time.
	admin sync.Mutex
	// removing are the disks being removed: the plan pass leaves them out,
	// so their streams move first.
	removing map[int64]bool
	// changed is DisksConfig.Changed; told is when each disk's last change
	// was told, and held the change waiting for its 10 seconds.
	changed func(DiskChange)
	toldAt  map[int64]time.Time
	held    map[int64]DiskChange
	// spaceChecking are the disks added with a tool whose space is being
	// checked now, and spaceTried when a check that could not run ended
	// (checkToolSpace).
	spaceChecking map[int64]bool
	spaceTried    map[int64]time.Time
}

// diskWatch is what the probes found of one disk.
type diskWatch struct {
	// inFlight is true while a probe runs; no other starts until it
	// returns, so at most one goroutine per disk is stuck on a disk that
	// hangs.
	inFlight bool
	// fresh is true until the first probe, which decides at once.
	fresh         bool
	state, reason string
	since         time.Time
	offlineSince  time.Time
	savedOffline  time.Time // what the store holds
	detail        string
	good          int
	drops         []time.Time // drop-outs in the last dropWindow
	unstableUntil time.Time
	// dropsChanged: drops or unstableUntil changed since the store last
	// saved them (the disk list keeps them across a restart).
	dropsChanged bool
	fullUntil    time.Time
	fullReason   string
	space        volumeSpace
	spaceKnown   bool
	checkedAt    time.Time
	// goodSince is since when the disk can be written to without a
	// break; zero while it can't.
	goodSince time.Time
	// barredUntil: MediaMTX kept failing to write to the disk, though it
	// passes its probe; it takes no new recordings until then (section
	// 4.3).
	barredUntil time.Time
	// found is the disk id in the marker of a disk with another disk's
	// marker.
	found string
}

// NewDisks reads the recording disks from the store. Start probes them.
func NewDisks(ctx context.Context, c DisksConfig) (*Disks, error) {
	if c.Store == nil {
		return nil, errors.New("recording disks need the store")
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	d := &Disks{db: c.Store, log: log, serverID: c.ServerID, minFree: c.MinFree, fs: osDiskFS{}, now: time.Now, fixed: c.Fixed,
		changed: c.Changed, removing: map[int64]bool{}, toldAt: map[int64]time.Time{}, held: map[int64]DiskChange{},
		spaceChecking: map[int64]bool{}, spaceTried: map[int64]time.Time{},
		policy: c.Retention, pruned: c.Pruned,
		watch: map[int64]*diskWatch{}, scanMem: map[int64]time.Time{}, scanKept: map[int64]uint64{}, work: map[int64]*diskWork{}, paused: map[int64]int{},
		plan: newPlanState()}
	d.plan.cameras, d.plan.busy = c.Cameras, c.Busy
	if c.DataDir != "" {
		rec, err := filepath.Abs(filepath.Join(c.DataDir, "recordings"))
		if err != nil {
			return nil, err
		}
		d.dataRec = rec
	}
	if c.InUse != "" {
		in, err := filepath.Abs(c.InUse)
		if err != nil {
			return nil, err
		}
		d.inUse = in
	}
	if err := d.reload(ctx); err != nil {
		return nil, fmt.Errorf("read the recording disks: %w", err)
	}
	return d, nil
}

// Start probes every disk once, so the media configuration written next
// knows whether recordings can be written, then keeps probing them, and
// reading the disk list, every 10 seconds until ctx ends. With the
// retention rules (DisksConfig.Retention) it runs each disk's upkeep
// too: at once, then every minute (see upkeepTurn).
//
// With the cameras (DisksConfig.Cameras) it runs the planner too: a pass
// every minute before the upkeep's guards, and whenever a disk changes
// state, the cameras change or MediaMTX fails to write; the freshness
// check every 30 seconds; and the watchdog of streams that left a disk
// that failed.
func (d *Disks) Start(ctx context.Context) {
	d.mu.Lock()
	d.plan.ctx = ctx
	d.mu.Unlock()
	d.probeRound(ctx)
	go d.run(ctx)
	if d.plan.cameras != nil {
		go d.runPlanner(ctx)
	}
	if d.policy != nil {
		go d.runUpkeep(ctx)
	}
}

func (d *Disks) run(ctx context.Context) {
	t := time.NewTicker(probeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := d.reload(ctx); err != nil && ctx.Err() == nil {
			d.log.Warn("cannot read the recording disks; the list read before is used", "err", err)
		}
		d.probeRound(ctx)
	}
}

// reload reads the disk list, the streams' homes and the scans.
func (d *Disks) reload(ctx context.Context) error {
	rows, err := d.db.RecordingDisks(ctx)
	if err != nil {
		return err
	}
	homes, err := d.db.StreamHomes(ctx)
	if err != nil {
		return err
	}
	paths, err := d.db.DiskPaths(ctx)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	old := map[int64]store.RecordingDisk{}
	for _, r := range d.rows {
		old[r.ID] = r
	}
	keep := map[int64]bool{}
	left := false // a disk moved to another folder or left the list
	for _, r := range rows {
		keep[r.ID] = true
		w := d.watch[r.ID]
		if w == nil {
			w = &diskWatch{fresh: true, drops: slices.Clone(r.DropOuts)}
			if r.OfflineSince != nil {
				w.savedOffline = *r.OfflineSince
			}
			if r.UnstableUntil != nil {
				// Drop-outs before a restart count, and an unstable disk
				// stays so (section 4.1).
				w.unstableUntil = *r.UnstableUntil
			}
			d.watch[r.ID] = w
		} else if o, ok := old[r.ID]; ok && !store.SameDiskPath(o.Path, r.Path) {
			// Another folder now (a swap or a move): the next probe
			// decides at once, and the next turn scans it.
			w.fresh, w.good, w.found = true, 0, ""
			delete(d.scanMem, r.ID)
			left = true
		}
	}
	for id := range old {
		left = left || !keep[id]
	}
	d.rows = rows
	if left {
		// What could not be read in a folder no disk is at now is not
		// checked again by any.
		dirs := make([]string, 0, len(rows)+1)
		for _, r := range rows {
			dirs = append(dirs, r.Path)
		}
		if d.inUse != "" {
			dirs = append(dirs, d.inUse)
		}
		d.up.forgetOutside(dirs)
	}
	if d.inUseRowLocked() == nil && d.inUse != "" {
		keep[0] = true
		if d.watch[0] == nil {
			d.watch[0] = &diskWatch{fresh: true}
		}
	}
	for id := range d.watch {
		if !keep[id] {
			delete(d.watch, id)
		}
	}
	d.homes = make(map[string]store.StreamHome, len(homes))
	for _, h := range homes {
		d.homes[h.Path] = h
	}
	inUse0 := d.paths[0]
	d.paths = map[int64]map[string]store.DiskPath{}
	d.scanned = map[int64]time.Time{}
	if inUse0 != nil && keep[0] {
		d.paths[0] = inUse0
	}
	for id, at := range d.scanMem {
		if !keep[id] {
			delete(d.scanMem, id)
			continue
		}
		d.scanned[id] = at
	}
	for _, p := range paths {
		if d.paths[p.DiskID] == nil {
			d.paths[p.DiskID] = map[string]store.DiskPath{}
		}
		d.paths[p.DiskID][p.Path] = p
		if p.ScannedAt.After(d.scanned[p.DiskID]) {
			d.scanned[p.DiskID] = p.ScannedAt
		}
	}
	return nil
}

// inUseRowLocked is the listed disk the folder in use is; nil when it is
// none. Call with d.mu held.
func (d *Disks) inUseRowLocked() *store.RecordingDisk {
	if d.inUse == "" {
		return nil
	}
	for i := range d.rows {
		if store.SameDiskPath(d.rows[i].Path, d.inUse) {
			return &d.rows[i]
		}
	}
	return nil
}

// rowLocked is the row of disk id; for 0, the folder in use. Call with
// d.mu held.
func (d *Disks) rowLocked(id int64) (store.RecordingDisk, bool) {
	if id == 0 {
		return store.RecordingDisk{Path: d.inUse, Mode: store.DiskRecord}, d.inUse != ""
	}
	for _, r := range d.rows {
		if r.ID == id {
			return r, true
		}
	}
	return store.RecordingDisk{}, false
}

// InUse is the id of the recording disk the folder in use is; 0 when it
// is not one.
func (d *Disks) InUse() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r := d.inUseRowLocked(); r != nil {
		return r.ID
	}
	return 0
}

// probeRound probes every disk that has no probe running, waits for the
// probes at most probeWait, and takes in what they found. Two disks that
// changed places swap folders; they are probed again at once.
func (d *Disks) probeRound(ctx context.Context) {
	d.round.Lock()
	defer d.round.Unlock()
	for range 2 {
		if !d.probeOnce(ctx, nil) {
			return
		}
		if err := d.reload(ctx); err != nil {
			d.log.Warn("cannot read the recording disks after a swap", "err", err)
			return
		}
	}
}

// probeJob is one probe in a round.
type probeJob struct {
	id   int64
	row  store.RecordingDisk
	w    *diskWatch
	done chan probeResult
}

// probeResult is what one probe found.
type probeResult struct {
	state, reason string
	err           error
	space         volumeSpace
	spaceOK       bool
	found         string
}

func failed(err error) probeResult {
	state, reason := classifyDiskErr(err)
	return probeResult{state: state, reason: reason, err: err}
}

// probeOnce is one round of probes: of every disk, or of those in only.
// It reports whether two disks swapped folders. A disk that changed state
// has the planner run 2 seconds later.
func (d *Disks) probeOnce(ctx context.Context, only map[int64]bool) bool {
	d.mu.Lock()
	var jobs []probeJob
	ids := make([]int64, 0, len(d.watch))
	for id := range d.watch {
		if only == nil || only[id] {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		w := d.watch[id]
		if w.inFlight {
			continue
		}
		row, ok := d.rowLocked(id)
		if !ok {
			continue
		}
		w.inFlight = true
		jobs = append(jobs, probeJob{id: id, row: row, w: w, done: make(chan probeResult, 1)})
	}
	d.mu.Unlock()

	for _, j := range jobs {
		go func() {
			r := d.check(ctx, j.row)
			// Free the disk before answering, so the next round, which
			// may start as soon as this answer is read, probes it again.
			d.mu.Lock()
			j.w.inFlight = false
			d.mu.Unlock()
			j.done <- r
		}()
	}
	timer := time.NewTimer(probeWait)
	defer timer.Stop()
	results := make([]probeResult, len(jobs))
	late := probeResult{state: DiskError, reason: ReasonNotAnswering, err: fmt.Errorf("the disk did not answer within %s", probeWait)}
	expired := false
	for i, j := range jobs {
		if expired {
			// Out of time too, unless it has answered already.
			select {
			case results[i] = <-j.done:
			default:
				results[i] = late
			}
			continue
		}
		select {
		case results[i] = <-j.done:
		case <-timer.C:
			expired, results[i] = true, late
		case <-ctx.Done():
			return false
		}
	}
	now := d.now()
	type save struct {
		id    int64
		since *time.Time
	}
	var saves []save
	type dropSave struct {
		id    int64
		drops []time.Time
		until *time.Time
	}
	var dropSaves []dropSave
	changed := false
	var tells []DiskChange
	var accessGiven []int64
	d.mu.Lock()
	for i, j := range jobs {
		if d.watch[j.id] != j.w {
			continue // the disk left the list meanwhile
		}
		was := [3]any{j.w.state, j.w.reason, now.Before(j.w.unstableUntil)}
		wasState, wasUnstable := j.w.state, now.Before(j.w.unstableUntil)
		d.applyLocked(j.id, j.row, j.w, results[i], now)
		changed = changed || was != [3]any{j.w.state, j.w.reason, now.Before(j.w.unstableUntil)}
		if j.id != 0 {
			if c := stateChange(wasState, j.w.state, wasUnstable, now.Before(j.w.unstableUntil)); c != "" {
				tells = append(tells, d.changeLocked(j.row, c, now))
			}
			if j.row.AwaitAccess && j.w.state != "" && !bad(j.w.state) {
				accessGiven = append(accessGiven, j.id)
			}
		}
		if j.id != 0 && !j.w.offlineSince.Equal(j.w.savedOffline) {
			var since *time.Time
			if !j.w.offlineSince.IsZero() {
				t := j.w.offlineSince
				since = &t
			}
			saves = append(saves, save{j.id, since})
			j.w.savedOffline = j.w.offlineSince
		}
		if j.id != 0 && j.w.dropsChanged {
			ds := dropSave{id: j.id, drops: slices.Clone(j.w.drops)}
			if !j.w.unstableUntil.IsZero() {
				t := j.w.unstableUntil
				ds.until = &t
			}
			dropSaves = append(dropSaves, ds)
			j.w.dropsChanged = false
		}
	}
	a, b := d.swapLocked()
	down, tell, watchers := d.recordingsDownLocked()
	spaceDue := d.toolSpaceDueLocked(now)
	d.mu.Unlock()

	for _, s := range saves {
		if err := d.db.SetDiskOffline(ctx, s.id, s.since); err != nil && !errors.Is(err, store.ErrNotFound) {
			d.log.Warn("cannot save since when a recording disk is not connected", "disk", s.id, "err", err)
		}
	}
	for _, s := range dropSaves {
		if err := d.db.SetDiskDropOuts(ctx, s.id, s.drops, s.until); err != nil && !errors.Is(err, store.ErrNotFound) {
			d.log.Warn("cannot save when a recording disk dropped out", "disk", s.id, "err", err)
		}
	}
	for _, id := range accessGiven {
		// The server may write to it now: it no longer waits for access.
		no := false
		if _, err := d.db.UpdateRecordingDisk(ctx, id, store.DiskPatch{AwaitAccess: &no}); err != nil && !errors.Is(err, store.ErrNotFound) {
			d.log.Warn("cannot note that a recording disk no longer waits for access", "disk", id, "err", err)
		} else if err == nil {
			d.log.Info("the server can write to a recording disk now", "disk", id)
		}
	}
	for _, c := range tells {
		d.tell(c)
	}
	d.flushTold()
	// After the round's changes are told, so that a disk that has just
	// come online is told so before its space check says it is updated.
	for _, id := range spaceDue {
		go d.checkToolSpace(ctx, id)
	}
	if tell {
		for _, f := range watchers {
			f(down)
		}
	}
	if changed {
		d.replan(planDelay)
	}
	if a.ID == 0 {
		return false
	}
	if err := d.db.SwapDiskPaths(ctx, a.ID, b.ID); err != nil {
		d.log.Error("two recording disks changed places, but their folders can't be swapped in the disk list", "disk", a.Label, "other", b.Label, "err", err)
		return false
	}
	d.log.Warn("two recording disks changed places; their folders are swapped in the disk list",
		"disk", a.Label, "now_at", b.Path, "other", b.Label, "other_now_at", a.Path)
	d.mu.Lock()
	ca, cb := d.changeLocked(a, ChangeSwapped, now), d.changeLocked(b, ChangeSwapped, now)
	d.mu.Unlock()
	d.tell(ca)
	d.tell(cb)
	return true
}

// applyLocked takes in what a probe of disk id found. Call with d.mu held.
func (d *Disks) applyLocked(id int64, row store.RecordingDisk, w *diskWatch, r probeResult, now time.Time) {
	fresh := w.fresh
	w.fresh = false
	w.checkedAt = now
	if r.spaceOK {
		w.space, w.spaceKnown = r.space, true
	} else if bad(r.state) {
		w.spaceKnown = false
	}
	w.found = r.found
	name := row.Label
	if id == 0 {
		name = "the recordings folder"
	}
	if bad(r.state) {
		w.good, w.goodSince = 0, time.Time{}
		was := bad(w.state)
		if !was {
			if !fresh && w.state != "" && r.state != DiskNoAccess {
				w.dropOut(now)
			}
			w.offlineSince = now
			if fresh && !w.savedOffline.IsZero() {
				// It was not connected before the restart either.
				w.offlineSince = w.savedOffline
			}
		}
		if !was || w.state != r.state || w.reason != r.reason {
			w.since = now
			if fresh && !w.offlineSince.IsZero() {
				w.since = w.offlineSince
			}
			d.log.Error("a recording disk can't be used", "disk", name, "dir", row.Path, "state", r.state, "reason", r.reason, "err", r.err)
		}
		w.state, w.reason = r.state, r.reason
		if r.err != nil {
			w.detail = r.err.Error()
		}
		return
	}
	if r.state == DiskFull {
		w.fullUntil, w.fullReason = now.Add(fullFor), r.reason
	}
	if bad(w.state) && !fresh {
		w.good++
		if w.good < goodProbes {
			return
		}
	}
	was := w.state
	w.good, w.detail, w.offlineSince = 0, "", time.Time{}
	if w.goodSince.IsZero() {
		w.goodSince = now
	}
	state, reason := d.goodStateLocked(row, w, now)
	if state != w.state || reason != w.reason {
		w.since = now
	}
	if bad(was) {
		d.log.Info("a recording disk works again", "disk", name, "dir", row.Path)
	}
	w.state, w.reason = state, reason
}

// goodStateLocked is the state of a disk whose probe passed: draining,
// full or ok. A disk is full (Full(d), section 3.2) once its room (free
// space above its reserve and margin) is no more than an hour of the
// writing of the streams the planner homed on it, or its margin if more,
// or for a minute after a write was refused for want of space or quota.
func (d *Disks) goodStateLocked(row store.RecordingDisk, w *diskWatch, now time.Time) (string, string) {
	if row.Mode == store.DiskDrain {
		return DiskDraining, ""
	}
	if now.Before(w.fullUntil) {
		return DiskFull, w.fullReason
	}
	if w.spaceKnown && w.space.Total > 0 {
		disk := Disk{Total: w.space.Total, Free: w.space.Free}
		reserve := d.reserve(row, disk)
		margin := FreeMargin(disk)
		limit := max(float64(margin), fullSeconds*d.plan.load[row.ID])
		if room := float64(int64(disk.Free) - int64(reserve) - int64(margin)); room <= limit {
			return DiskFull, ReasonFull
		}
	}
	return DiskOK, ""
}

// reserve is the free space to keep on a disk: its own, else the
// server's, else MinFree.
func (d *Disks) reserve(row store.RecordingDisk, disk Disk) uint64 {
	switch {
	case row.Reserve != nil:
		return uint64(*row.Reserve)
	case d.minFree > 0:
		return d.minFree
	}
	return MinFree(disk)
}

// swapLocked finds two disks each connected at the other's folder: two
// USB disks or drive letters that changed places. Call with d.mu held.
func (d *Disks) swapLocked() (a, b store.RecordingDisk) {
	byUID := map[string]store.RecordingDisk{}
	for _, r := range d.rows {
		byUID[r.UID] = r
	}
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if w == nil || w.found == "" {
			continue
		}
		other, ok := byUID[w.found]
		if !ok || other.ID <= r.ID {
			continue
		}
		if ow := d.watch[other.ID]; ow != nil && ow.found == r.UID {
			return r, other
		}
	}
	return store.RecordingDisk{}, store.RecordingDisk{}
}

// recordingsDownLocked is since when the folder in use can't take
// recordings (zero while it can), and whether the watchers must be told,
// with them. Call with d.mu held.
func (d *Disks) recordingsDownLocked() (time.Time, bool, []func(time.Time)) {
	down := d.inUseDownLocked()
	if d.told && down.IsZero() == d.downTold.IsZero() {
		return down, false, nil
	}
	d.told, d.downTold = true, down
	return down, true, slices.Clone(d.watchers)
}

func (d *Disks) inUseDownLocked() time.Time {
	if d.planningLocked() {
		// Each stream records while its own disk can take it.
		return time.Time{}
	}
	id := int64(0)
	if r := d.inUseRowLocked(); r != nil {
		id = r.ID
	}
	w := d.watch[id]
	if w == nil || !bad(w.state) {
		return time.Time{}
	}
	return w.offlineSince
}

// OnRecordingsDown has f told since when the folder in use can't take
// recordings (zero once it can), now and at each change. The media
// manager switches recording off while it can't (Manager.SetRecordingsDown).
func (d *Disks) OnRecordingsDown(f func(since time.Time)) {
	// Not while a probe round tells the watchers of a change.
	d.round.Lock()
	defer d.round.Unlock()
	d.mu.Lock()
	d.watchers = append(d.watchers, f)
	down := d.inUseDownLocked()
	// Every watcher knows this now: those before were told each change.
	d.told, d.downTold = true, down
	d.mu.Unlock()
	f(down)
}

// check probes one disk (section 4.1): its folder, its marker file, its
// free space and a small write. It brings the marker up to date (section
// 6.1) once the write passed. It does not wait for itself: probeOnce
// does.
func (d *Disks) check(ctx context.Context, row store.RecordingDisk) probeResult {
	dir := row.Path
	data := d.dataRec != "" && store.SameDiskPath(dir, d.dataRec)
	// A disk added in the app whose folder the server could not make or
	// mark waits for access: a folder or marker missing means the server
	// may not write there yet (an administrator gives it the folder, or
	// its parent, with the grant's command), and once it may, the server
	// makes and marks the folder itself.
	wait := row.AwaitAccess
	noAccess := func(why string) probeResult {
		return probeResult{state: DiskNoAccess, reason: ReasonNoAccess, err: fmt.Errorf("the server can't write to %s: %s", dir, why)}
	}
	fi, err := d.fs.Lstat(dir)
	if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		if row.Origin == store.DiskApp || row.Origin == store.DiskTool {
			// It was checked not to be a link when it was added.
			return probeResult{state: DiskError, reason: ReasonLink, err: fmt.Errorf("%s is now a link to another folder", dir)}
		}
		// The folder an earlier version recorded into may be a link.
		fi, err = d.fs.Stat(dir)
	}
	switch {
	case err != nil && data && errors.Is(err, fs.ErrNotExist):
		if err := d.fs.MkdirAll(dir); err != nil {
			return failed(err)
		}
	case err != nil && wait && errors.Is(err, fs.ErrNotExist):
		if _, perr := d.fs.Stat(filepath.Dir(dir)); perr != nil {
			return failed(err) // its disk is not connected
		}
		// Make it once the server may: the access given since it was
		// added may be to the parent folder.
		if merr := d.fs.MkdirAll(dir); merr != nil {
			if errors.Is(merr, fs.ErrPermission) {
				return noAccess("the folder has not been made yet")
			}
			return failed(merr)
		}
	case err != nil:
		return failed(err)
	case !fi.IsDir():
		return probeResult{state: DiskOffline, reason: ReasonMissingFolder, err: fmt.Errorf("%s is not a folder", dir)}
	}

	want := Marker{Server: d.serverID, Disk: row.UID}
	var fill *Marker
	adopt := ""
	m, err := d.fs.ReadMarker(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !data && !wait {
			return probeResult{state: DiskOffline, reason: ReasonMissingMarker,
				err: fmt.Errorf("the folder %s has no %s file", dir, RecordingsMarker)}
		}
		fill = &want
	case errors.Is(err, ErrBadMarker):
		// A line the server did not write: one written or changed by
		// hand. It is left as it is.
		switch {
		case row.ID == 0:
			// Not a recording disk: any marker will do, as before
			// recording disks.
		case m.Disk == row.UID && m.Disk != "":
			// This disk's own: it is here.
		case m.Disk != "":
			return probeResult{state: DiskOffline, reason: ReasonWrongDisk, err: errors.New("a different disk is connected at this folder"), found: m.Disk}
		case known(row):
			// A folder an earlier version recorded into, with no disk
			// line the server can read: before recording disks any
			// marker file would do.
		default:
			return probeResult{state: DiskOffline, reason: ReasonWrongDisk, err: err}
		}
	case errors.Is(err, fs.ErrPermission) && known(row):
		// A marker written by an administrator that the server's account
		// can't read: before recording disks it only had to be there.
		if _, serr := d.fs.Stat(filepath.Join(dir, RecordingsMarker)); serr != nil {
			return failed(err)
		}
	case err != nil:
		return failed(err)
	case row.ID == 0:
		// Not a recording disk: any marker will do, as before recording
		// disks.
	case m.Disk == row.UID:
		if d.serverID != "" && m.Server != d.serverID {
			fill, adopt = &want, m.Server
		}
	case m.Disk == "" && known(row):
		// A marker written before recording disks.
		fill = &want
		if m.Server != d.serverID {
			adopt = m.Server
		}
	default:
		r := probeResult{state: DiskOffline, reason: ReasonWrongDisk, err: errors.New("a different disk is connected at this folder")}
		if m.Disk != "" {
			r.found = m.Disk
		}
		return r
	}
	if want.Server == "" && fill != nil {
		fill.Server = m.Server
	}

	space, err := d.fs.Space(dir)
	if err != nil {
		return failed(err)
	}
	if space.ReadOnly {
		return probeResult{state: DiskError, reason: ReasonReadOnly, err: errors.New("the disk is read-only"), space: space, spaceOK: true}
	}
	if err := d.fs.WriteProbe(dir); err != nil {
		r := failed(err)
		r.space, r.spaceOK = space, true
		return r
	}
	if fill != nil && (fill.Server != m.Server || fill.Disk != m.Disk) {
		if !d.fillMarker(ctx, row, dir, *fill, adopt) && wait {
			return noAccess("its marker file can't be written")
		}
	}
	return probeResult{state: DiskOK, space: space, spaceOK: true}
}

// retired reports whether a disk takes no recordings because it is a
// folder recorded into before the folder in use changed (-recordings now
// names another): a first, -recordings or setup disk other than the
// folder in use, which no admin has let take recordings since. Such a
// folder may be retired for good, on the system disk say, so its streams
// move to the folder in use, as they recorded there before the planner.
// An admin lets it take recordings again by choosing "Take new
// recordings" (UpdateDisk with mode record), which checks it does not
// share its space with another disk (SpaceChecked).
func retired(r store.RecordingDisk, inUse bool) bool {
	return !inUse && known(r) && r.SpaceChecked == nil
}

// known reports whether a disk's folder was one an earlier version may
// have recorded into, whose marker may have no ids: the first disk, a
// -recordings disk, one picked at setup, or the folder in use while it
// is not a disk.
func known(row store.RecordingDisk) bool {
	return row.ID == 0 || row.Origin == store.DiskFirst || row.Origin == store.DiskFlag || row.Origin == store.DiskSetup
}

// fillMarker writes m into the marker in dir, and reports whether it
// did. The server named in the marker before, adopt (or ""), joins the
// servers whose recordings this server took over first, so its id is
// never lost from both.
func (d *Disks) fillMarker(ctx context.Context, row store.RecordingDisk, dir string, m Marker, adopt string) bool {
	if row.ID == 0 {
		m.Disk = ""
	}
	if adopt != "" {
		if err := d.db.AddAdoptedServer(ctx, adopt); err != nil {
			d.log.Warn("cannot note the server whose recordings were taken over; the disk's marker file is left as it is", "dir", dir, "server", adopt, "err", err)
			return false
		}
		d.log.Info("a recording disk's recordings from another server are taken over", "disk", row.Label, "dir", dir, "server", adopt)
		if row.ID != 0 {
			d.mu.Lock()
			c := d.changeLocked(row, ChangeAdopted, d.now())
			d.mu.Unlock()
			d.tell(c)
		}
	}
	if err := d.fs.WriteMarker(dir, m); err != nil {
		d.log.Warn("cannot write the server's and the disk's ids into a recording disk's marker file; it is tried again", "dir", dir, "err", err)
		return false
	}
	return true
}

// DiskStatuses lists every recording disk's status by id, and the
// recordings folder in use (ID 0) when it is not one of them. It reads
// only memory, so a disk that hangs can't hold it up.
func (d *Disks) DiskStatuses() []DiskStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	in := d.inUseRowLocked()
	var out []DiskStatus
	if w := d.watch[0]; w != nil && in == nil {
		row, _ := d.rowLocked(0)
		out = append(out, d.statusLocked(row, w, now, true))
	}
	for _, r := range d.rows {
		if w := d.watch[r.ID]; w != nil {
			out = append(out, d.statusLocked(r, w, now, in != nil && in.ID == r.ID))
		}
	}
	return out
}

func (d *Disks) statusLocked(r store.RecordingDisk, w *diskWatch, now time.Time, inUse bool) DiskStatus {
	s := DiskStatus{ID: r.ID, UID: r.UID, Label: r.Label, Path: r.Path, Mode: r.Mode, Origin: r.Origin, Reserve: r.Reserve,
		State: w.state, Reason: w.reason, Since: w.since, OfflineSince: w.offlineSince, Detail: w.detail,
		CheckedAt: w.checkedAt, InUse: inUse}
	if w.spaceKnown {
		s.Total, s.Free, s.SpaceKnown = w.space.Total, w.space.Free, true
	}
	if !bad(w.state) && w.state != "" {
		// Draining or not, full or not, as of now.
		s.State, s.Reason = d.goodStateLocked(r, w, now)
		if now.Before(w.barredUntil) {
			s.State, s.Reason, s.BarredUntil = DiskError, ReasonWriteErrors, w.barredUntil
		}
	}
	if r.SpaceGroup != nil {
		s.Group = *r.SpaceGroup
	}
	if r.ID != 0 {
		s.Retired = retired(r, inUse)
		s.Fixed = d.fixed && inUse
		s.FSType, s.Network, s.AwaitAccess, s.AddedAt, s.AddedBy = r.FSType, r.Network, r.AwaitAccess, r.AddedAt, r.AddedBy
	}
	if r.ID != 0 && d.planningLocked() {
		s.Takes = d.planDiskLocked(r, w, inUse, now).takes()
		s.Load = d.plan.load[r.ID]
		cams, away, stopped := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
		for path, h := range d.homes {
			cam := pathCamera(path)
			switch {
			case h.DiskID == r.ID:
				s.Streams++
				cams[cam] = true
			case h.PreferredID == r.ID && h.DiskID == 0:
				stopped[cam] = true
			case h.PreferredID == r.ID:
				away[cam] = true
			}
		}
		s.Cameras, s.Away, s.Stopped = len(cams), len(away), len(stopped)
	}
	if paths := d.paths[r.ID]; len(paths) > 0 {
		s.Paths = make([]store.DiskPath, 0, len(paths))
		for _, p := range paths {
			s.Paths = append(s.Paths, p)
		}
		slices.SortFunc(s.Paths, func(a, b store.DiskPath) int { return strings.Compare(a.Path, b.Path) })
	}
	s.ScannedAt = d.scanned[r.ID]
	if wk := d.work[r.ID]; wk != nil {
		s.SetAside = wk.setAside
	}
	w.forgetDrops(now)
	s.DropOuts = len(w.drops)
	if now.Before(w.unstableUntil) {
		s.Unstable, s.UnstableUntil = true, w.unstableUntil
	}
	return s
}

// dropOut counts a drop-out at now (section 4.1): the unstableDrops-th
// within dropWindow, or any while the disk is unstable, makes it
// unstable until dropWindow after this one.
func (w *diskWatch) dropOut(now time.Time) {
	w.forgetDrops(now)
	w.drops = append(w.drops, now)
	if len(w.drops) >= unstableDrops || now.Before(w.unstableUntil) {
		w.unstableUntil = now.Add(dropWindow)
	}
	w.dropsChanged = true
}

// forgetDrops forgets the drop-outs more than dropWindow before now.
func (w *diskWatch) forgetDrops(now time.Time) {
	cut := now.Add(-dropWindow)
	kept := w.drops[:0]
	for _, t := range w.drops {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	w.drops = kept
}

// Lookup is the recordings.Folders of the recorded-video server (section
// 10.7). It reads only memory. A path is known when it is a stream of a
// camera the server has (SetCameras), whether or not it records now.
//
// A readable disk is searched when the stream records onto it, when its
// last scan found the stream's recordings near the time asked, or when
// it has not been scanned since the stream last moved (or not at all).
// Without the planner (the folder in use is no recording disk), every
// stream records onto the folder in use, so it is always searched.
//
// A disk that can't be read now is reported unavailable when it may hold
// some of the stream's recordings in the time asked, by the same rules,
// with the time its last scan found there, or up to the stream's last
// move when that scan was before it (the stream may have recorded there
// until it moved away). A disk that has never been
// scanned is not known to hold anything, and is left out (build step 7):
// one that has not been readable since the scans began (build step 5)
// may be gone for good, such as a folder used before -recordings changed,
// since unplugged or wiped, and every export would be refused for it
// until an admin removes it. Only when it is the stream's preferred disk,
// which the stream left (so it recorded there and moved away when the
// disk failed, before its first scan), is it reported, up to that move.
// The disk in use, listed or not, is reported whenever it
// can't be read and may hold some of the time asked, as the one
// recordings folder was before recording disks: from the oldest recording
// its last scan found, or, when that scan found none of the stream's,
// from the scan (see inUseGone).
func (d *Disks) Lookup(_ context.Context, path string, from, to time.Time) (recordings.Lookup, bool) {
	if !d.knownPath(path) {
		return recordings.Lookup{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var l recordings.Lookup
	moved, homed := d.homes[path]
	planning := d.planningLocked()
	in := d.inUseRowLocked()
	if w := d.watch[0]; w != nil && in == nil {
		// The folder in use, which is not a disk, may hold anything.
		if (DiskStatus{State: w.state, Reason: w.reason}).Readable() {
			l.Roots = append(l.Roots, recordings.Root{Dir: d.inUse})
		} else if u, ok := inUseGone(0, d.paths[0], path, d.scanned[0], to); ok {
			l.Unavailable = append(l.Unavailable, u)
		}
	}
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if w == nil {
			continue
		}
		p, scanned := d.paths[r.ID][path]
		has := scanned && p.Files > 0
		near := has && (to.IsZero() || !p.Oldest.After(to)) && (from.IsZero() || !p.Newest.Before(from.Add(-15*time.Minute)))
		last := d.scanned[r.ID]
		stale := last.IsZero() || (homed && !last.After(moved.Since))
		// The disk the stream records onto now: with the planner, its home;
		// the folder in use is searched too, as before the planner.
		inUse := in != nil && in.ID == r.ID || planning && homed && moved.DiskID == r.ID
		if (DiskStatus{State: w.state, Reason: w.reason}).Readable() {
			if near || stale || inUse {
				l.Roots = append(l.Roots, recordings.Root{ID: r.ID, Dir: r.Path})
			}
			continue
		}
		if inUse {
			if u, ok := inUseGone(r.ID, d.paths[r.ID], path, last, to); ok {
				l.Unavailable = append(l.Unavailable, u)
			}
			continue
		}
		u := recordings.Unavailable{DiskID: r.ID}
		switch {
		case last.IsZero():
			// Never scanned: nothing says it holds the stream's video,
			// unless the stream recorded onto it and left it because it
			// failed (its preferred disk), before its first scan. Then it
			// holds what was recorded up to that move. An old folder gone
			// for good is left out, until an admin removes it.
			if !homed || moved.PreferredID != r.ID || moved.DiskID == r.ID || !from.IsZero() && from.After(moved.Since) {
				continue
			}
			u.To = moved.Since
		case !near && !stale:
			continue
		case has:
			u.From, u.To = p.Oldest, p.Newest
			if stale && moved.Since.After(u.To) {
				// Scanned before the stream last moved: it may have
				// recorded here after the scan, up to the move.
				u.To = moved.Since
			}
		}
		l.Unavailable = append(l.Unavailable, u)
	}
	return l, true
}

// inUseGone is the disk in use (id; 0 for the folder in use that is no
// disk), which can't be read now, as Lookup reports it for path up to
// to: it records on to now, so from the oldest recording of path its
// last scan (at last; zero for none) found. When that scan found none, it
// holds only what was recorded since, from a segment before the scan on.
// Never scanned, it may hold anything. It is left out (false) when what
// it may hold all starts after to.
func inUseGone(id int64, paths map[string]store.DiskPath, path string, last, to time.Time) (recordings.Unavailable, bool) {
	u := recordings.Unavailable{DiskID: id}
	if p, ok := paths[path]; ok && p.Files > 0 {
		u.From = p.Oldest
	} else if !last.IsZero() {
		u.From = last.Add(-segmentSpan)
	}
	if !u.From.IsZero() && !to.IsZero() && u.From.After(to) {
		return u, false
	}
	return u, true
}

// knownPath reports whether path is a stream path of a camera the server
// has, by the name MediaMTX records under (cam1_hi, not cam01_hi).
func (d *Disks) knownPath(path string) bool {
	if !recordings.IsStreamPath(path) {
		return false
	}
	id := pathCamera(path)
	if _, role, _ := strings.Cut(path, "_"); PathName(id, role) != path {
		return false
	}
	ids := d.cams.Load()
	return ids != nil && (*ids)[id]
}

// SetCameras makes cams the cameras whose recordings can be played. The
// server calls it at start and whenever the camera list changes.
func (d *Disks) SetCameras(cams []store.Camera) {
	ids := make(map[int64]bool, len(cams))
	for _, cam := range cams {
		ids[cam.ID] = true
	}
	d.cams.Store(&ids)
}

// Follow reads the camera list every interval until ctx ends, so a camera
// changed some other way than through the API is known within that time.
func (d *Disks) Follow(ctx context.Context, every time.Duration, cameras func(context.Context) ([]store.Camera, error)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if cams, err := cameras(ctx); err == nil {
			d.SetCameras(cams)
		}
	}
}

// BelongsToError means a folder holds another recording disk's marker.
type BelongsToError struct{ DiskID int64 }

func (e BelongsToError) Error() string {
	return fmt.Sprintf("the folder holds recording disk %d's marker file", e.DiskID)
}

// ErrNotConnected means a disk's folder can't be found.
var ErrNotConnected = errors.New("the disk's folder can't be found; check that the disk is connected")

// UseFound makes disk id use its folder as it is (section 10.1,
// use_found): an admin's answer to a disk whose folder has lost its
// marker file, or holds one this disk did not write, when the right disk
// is connected there. The marker gets this server's and the disk's ids;
// a server named in it before has its recordings taken over. The audit
// log says so (recording_disk.use_found) by actor, from ip. It refuses a
// folder that holds another listed disk's marker (BelongsToError) and one
// that can't be found (ErrNotConnected), and waits for the folder at
// most probeWait. The disk is probed again at once.
func (d *Disks) UseFound(ctx context.Context, id int64, actor, ip string) error {
	d.mu.Lock()
	row, ok := d.rowLocked(id)
	rows := slices.Clone(d.rows)
	d.mu.Unlock()
	if !ok || id == 0 {
		return store.ErrNotFound
	}
	type found struct {
		m   Marker
		err error
	}
	waitFor := func(f func() found) found {
		done := make(chan found, 1)
		go func() { done <- f() }()
		t := time.NewTimer(probeWait)
		defer t.Stop()
		select {
		case r := <-done:
			return r
		case <-t.C:
			return found{err: fmt.Errorf("%w within %s", errNoAnswer, probeWait)}
		case <-ctx.Done():
			return found{err: ctx.Err()}
		}
	}
	f := waitFor(func() found {
		if fi, err := d.fs.Stat(row.Path); err != nil || !fi.IsDir() {
			return found{err: ErrNotConnected}
		}
		m, err := d.fs.ReadMarker(row.Path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrBadMarker) {
			return found{}
		}
		return found{m: m, err: err}
	})
	if f.err != nil {
		return f.err
	}
	for _, r := range rows {
		if r.ID != id && f.m.Disk != "" && r.UID == f.m.Disk {
			return BelongsToError{DiskID: r.ID}
		}
	}
	adopted := ""
	if f.m.Server != "" && f.m.Server != d.serverID {
		adopted = f.m.Server
	}
	if err := d.db.NoteUseFound(ctx, row, adopted, actor, ip); err != nil {
		return err
	}
	want := Marker{Server: d.serverID, Disk: row.UID}
	if want.Server == "" {
		want.Server = f.m.Server
	}
	if w := waitFor(func() found { return found{err: d.fs.WriteMarker(row.Path, want)} }); w.err != nil {
		return fmt.Errorf("cannot write the disk's marker file: %w", w.err)
	}
	d.log.Info("a recording disk's folder is used as it is", "disk", row.Label, "dir", row.Path, "by", actor, "taken_over_from", adopted)
	d.mu.Lock()
	if w := d.watch[id]; w != nil {
		w.fresh, w.good = true, 0
	}
	d.mu.Unlock()
	d.probeRound(ctx)
	return nil
}
