package media

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// How the planner's coordinator works (sections 3.1, 4.3, 4.4 and 4.6 of
// docs/product/recording-disks-design.md). Tests shorten some.
var (
	// planDelay is how long after a disk changes state the plan runs.
	planDelay = 2 * time.Second
	// freshEvery is the time between freshness checks.
	freshEvery = 30 * time.Second
	// dogEvery is the time between looks at the streams that left a
	// failing disk.
	dogEvery = 5 * time.Second
)

const (
	// freshLimit: a stream whose newest file has not grown for this long
	// (freshNetLimit on a network disk, whose file times are cached) is
	// stale.
	freshLimit    = 60 * time.Second
	freshNetLimit = 120 * time.Second
	// dogWait: a stream that left a failing disk and has not written to
	// its new one after this long has MediaMTX restarted, at most once
	// every restartEvery.
	dogWait      = 45 * time.Second
	restartEvery = 10 * time.Minute
	// extraProbeEvery: a recorder error probes the disk at once, at most
	// once in this time per disk.
	extraProbeEvery = 2 * time.Second
	// errCount recorder errors of one stream within errWindow, while its
	// disk passes its probe, mark it write_error; markCount streams of one
	// disk marked within markWindow bar the disk for barFor.
	errWindow  = 60 * time.Second
	errCount   = 3
	markWindow = 5 * time.Minute
	markCount  = 2
	barFor     = time.Hour
)

// ReasonWriteErrors is why a disk MediaMTX keeps failing to write to is
// in state error, though it passes its probe (section 4.3).
const ReasonWriteErrors = "write_errors"

// MediaControl is what the planner needs of the media manager
// (*Manager is one).
type MediaControl interface {
	// SetHomes makes each stream record into its disk's folder.
	SetHomes(homes map[string]string)
	// RecordingUntil lists the cameras made to record (Record now).
	RecordingUntil() map[int64]time.Time
	// Restart stops MediaMTX, which starts again at once.
	Restart(reason string) bool
}

// NotRecording is a stream that should be recording onto its disk but
// writes nothing there: its newest file has stopped growing (section
// 4.4), or it did not start on its new disk after leaving one that failed
// and MediaMTX was restarted for another stream not long before (section
// 4.6).
type NotRecording struct {
	DiskID int64
	Disk   string // the disk's label
	// Since is when it last wrote.
	Since time.Time
	// Stuck: it did not start after a move.
	Stuck bool
}

// PlanStatus is what the planner last decided, for health.
type PlanStatus struct {
	// Planning is true while the planner gives each stream its disk: the
	// folder in use is a recording disk.
	Planning bool
	// NoHome lists the streams no disk can take, which don't record.
	NoHome []string
	// DrainStuck lists the draining disks whose streams can go nowhere.
	DrainStuck []int64
	// PoolFull: every disk that takes recordings is full.
	PoolFull bool
	// NotRecording lists, by path, the streams that write nothing.
	NotRecording map[string]NotRecording
}

// planState is what the planner keeps between passes. Fields are guarded
// by Disks.mu unless said otherwise.
type planState struct {
	// Set once before Start.
	cameras func(context.Context) ([]store.Camera, error)
	busy    func() map[int64]bool
	ctx     context.Context

	media MediaControl
	ready func() map[string]bool

	// passMu lets one plan pass run at a time; it is not held with mu.
	passMu sync.Mutex
	kick   chan struct{}
	timer  *time.Timer

	cams       []store.Camera
	load       map[int64]float64
	waiting    map[string]time.Time
	noHome     []string
	drainStuck []int64
	poolFull   bool

	// The log watch: each stream's recent recorder errors, the streams
	// marked write_error (when), each disk's recent marks and extra probes.
	errs       map[string][]time.Time
	writeErr   map[string]time.Time
	marks      map[int64][]time.Time
	extraProbe map[int64]time.Time

	// Freshness: the newest segment known of each stream, since when it
	// should have been recording, and those that write nothing.
	fresh     map[string]freshFile
	want      map[string]time.Time
	notRec    map[string]NotRecording
	freshBusy map[int64]bool

	// The watchdog: streams that left a failing disk, the disks whose
	// folders it is reading, and when MediaMTX was last restarted for one.
	dog         map[string]dogMove
	dogBusy     map[int64]bool
	lastRestart time.Time

	// Shared space: the free space of each connected disk at the last
	// samples.
	samples   []map[int64]uint64
	sampledAt time.Time
}

func newPlanState() planState {
	return planState{kick: make(chan struct{}, 1), load: map[int64]float64{}, waiting: map[string]time.Time{},
		errs: map[string][]time.Time{}, writeErr: map[string]time.Time{}, marks: map[int64][]time.Time{}, extraProbe: map[int64]time.Time{},
		fresh: map[string]freshFile{}, want: map[string]time.Time{}, notRec: map[string]NotRecording{}, freshBusy: map[int64]bool{},
		dog: map[string]dogMove{}, dogBusy: map[int64]bool{}}
}

// freshFile is the newest segment known of a stream, in its disk's
// folder dir.
type freshFile struct {
	dir, name string
	mod       time.Time
}

// dogMove is a stream that left a failing disk at at, for disk to.
type dogMove struct {
	to int64
	at time.Time
}

// planningLocked reports whether the planner gives each stream its disk:
// the folder in use is one of the recording disks. While it is not (the
// recordings-folder file, or the data folder, names a folder that is no
// disk: disk 0), every stream records into the folder in use, as before
// recording disks. Call with d.mu held.
func (d *Disks) planningLocked() bool {
	return d.plan.cameras != nil && len(d.rows) > 0 && d.watch[0] == nil
}

// UseMedia has the planner tell m where each stream records, and runs a
// plan pass now, so that the configuration MediaMTX starts with already
// has each stream's disk (section 13, Restart). Call it before the
// first Manager.Sync.
func (d *Disks) UseMedia(ctx context.Context, m MediaControl) {
	d.mu.Lock()
	d.plan.media = m
	d.mu.Unlock()
	d.planPass(ctx)
}

// SetSourceReady gives the freshness check and the watchdog the streams
// whose camera sends video now (the media Monitor's view).
func (d *Disks) SetSourceReady(ready func() map[string]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.plan.ready = ready
}

// Replan runs a plan pass soon: the cameras, a schedule or Record now
// changed (Manager.OnSync). It does not block.
func (d *Disks) Replan() { d.replan(0) }

// replan runs a plan pass after delay; with a delay, several calls make
// one pass. Call without d.mu.
func (d *Disks) replan(delay time.Duration) {
	if d.plan.cameras == nil {
		return
	}
	if delay <= 0 {
		select {
		case d.plan.kick <- struct{}{}:
		default:
		}
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.plan.timer != nil {
		return
	}
	d.plan.timer = time.AfterFunc(delay, func() {
		d.mu.Lock()
		d.plan.timer = nil
		d.mu.Unlock()
		d.replan(0)
	})
}

// runPlanner runs plan passes when asked, the freshness check every 30
// seconds and the watchdog every 5, until ctx ends. The pass every
// minute runs with the disks' upkeep, before the guards (runUpkeep); with
// no upkeep, here.
func (d *Disks) runPlanner(ctx context.Context) {
	fresh := time.NewTicker(freshEvery)
	defer fresh.Stop()
	dog := time.NewTicker(dogEvery)
	defer dog.Stop()
	var minute <-chan time.Time
	if d.policy == nil {
		t := time.NewTicker(guardEvery)
		defer t.Stop()
		minute = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.plan.kick:
			d.planPass(ctx)
		case <-minute:
			d.planPass(ctx)
		case <-fresh.C:
			d.freshPass(ctx)
		case <-dog.C:
			d.watchdogPass(ctx)
		}
	}
}

// planDiskLocked is disk r as the planner sees it. Call with d.mu held.
func (d *Disks) planDiskLocked(r store.RecordingDisk, w *diskWatch, inUse bool, now time.Time) PlanDisk {
	pd := PlanDisk{ID: r.ID, Label: r.Label, Mode: r.Mode, WritableSince: w.goodSince,
		Unstable: now.Before(w.unstableUntil), Barred: now.Before(w.barredUntil),
		// The first disk, a -recordings disk and setup's need no check:
		// they were never added beside another (section 4.5).
		SpaceChecked: r.SpaceChecked != nil || known(r),
		// A disk other than the folder in use that no admin added is a
		// folder recorded into before -recordings changed, which may be
		// retired for good (on the system disk, say): its streams move to
		// the folder in use, as they recorded there before the planner,
		// until an admin lets it take recordings (retired).
		Retired:    retired(r, inUse),
		ForcedFull: now.Before(w.fullUntil),
		Slow:       w.state == DiskError && w.reason == ReasonNotAnswering,
	}
	switch {
	case w.state == "" || w.fresh:
		pd.State = "" // not probed yet
	case bad(w.state):
		pd.State = w.state
	default:
		pd.State = DiskOK
	}
	if r.SpaceGroup != nil {
		pd.Group = *r.SpaceGroup
	}
	if w.spaceKnown {
		disk := Disk{Total: w.space.Total, Free: w.space.Free}
		pd.Free, pd.Reserve, pd.Margin = int64(disk.Free), int64(d.reserve(r, disk)), int64(FreeMargin(disk))
	}
	for _, p := range d.paths[r.ID] {
		pd.RecBytes += p.Bytes
		pd.Protected += p.ProtectedBytes
	}
	return pd
}

// planDays is Days(s): the camera's retention days, or when it keeps
// video until the disk needs the space, the longest of any camera's and
// the default, at least 1, as FreeUp counts it.
func (r Retention) planDays(cam int64) int {
	if d := r.days(cam); d > 0 {
		return d
	}
	longest := r.DefaultDays
	for _, d := range r.CameraDays {
		longest = max(longest, d)
	}
	return max(longest, 1)
}

// planPass is one pass of the planner (section 3.4, step 7): it plans,
// saves the moves in one transaction, then tells the media manager each
// stream's folder, and logs each move.
func (d *Disks) planPass(ctx context.Context) {
	if d.plan.cameras == nil {
		return
	}
	d.plan.passMu.Lock()
	defer d.plan.passMu.Unlock()
	cams, err := d.plan.cameras(ctx)
	if err != nil {
		if ctx.Err() == nil {
			d.log.Warn("cannot read the cameras to plan where they record", "err", err)
		}
		return
	}
	homes, err := d.db.StreamHomes(ctx)
	if err != nil {
		if ctx.Err() == nil {
			d.log.Warn("cannot read where each camera records", "err", err)
		}
		return
	}
	var keep Retention
	if d.policy != nil {
		if keep, err = d.policy(ctx); err != nil {
			if ctx.Err() == nil {
				d.log.Warn("cannot read the retention rules to plan where cameras record", "err", err)
			}
			return
		}
	}
	var busy map[int64]bool
	if d.plan.busy != nil {
		busy = d.plan.busy()
	}
	d.mu.Lock()
	m := d.plan.media
	d.mu.Unlock()
	var extra map[int64]time.Time
	if m != nil {
		extra = m.RecordingUntil()
	}
	now := d.now()
	d.sampleSpace(ctx, now)

	d.mu.Lock()
	d.plan.cams = cams
	if !d.planningLocked() {
		d.mu.Unlock()
		if m != nil {
			m.SetHomes(nil)
		}
		return
	}
	byPath := make(map[string]store.StreamHome, len(homes))
	for _, h := range homes {
		byPath[h.Path] = h
	}
	in := PlanInput{Now: now, Waiting: d.plan.waiting}
	inUse := d.inUseRowLocked()
	rows := map[int64]store.RecordingDisk{}
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if w == nil || d.removing[r.ID] {
			// A disk being removed is left out, so its streams move
			// (reason removed) before it leaves the list.
			continue
		}
		rows[r.ID] = r
		in.Disks = append(in.Disks, d.planDiskLocked(r, w, inUse != nil && inUse.ID == r.ID, now))
	}
	live := map[string]bool{}
	for _, c := range cams {
		sel := SelectStreams(c)
		share := -1.0
		for _, role := range []string{"hi", "lo"} {
			st, ok := sel[role]
			if !ok || !Recorded(c, role) {
				continue
			}
			if share < 0 {
				share = RecordShare(c, extra[c.ID], now)
			}
			path := PathName(c.ID, role)
			live[path] = true
			h := byPath[path]
			var found []store.DiskPath
			for _, byDisk := range d.paths {
				if p, ok := byDisk[path]; ok {
					found = append(found, p)
				}
			}
			in.Streams = append(in.Streams, PlanStream{Path: path, Camera: c.ID, Role: role,
				Home: h.DiskID, Preferred: h.PreferredID, Since: h.Since, Reason: h.Reason,
				Rate: StreamRate(now, role, found, h.FirstHomed, st.BitrateKbps, share),
				Days: keep.planDays(c.ID), Busy: busy[c.ID], WriteError: !d.plan.writeErr[path].IsZero()})
		}
	}
	d.mu.Unlock()

	if last, err := d.db.RecordingBalanceAt(ctx); err == nil {
		in.Balance = BalanceDue(now, last)
	}
	res := Plan(in)

	var save []store.StreamHome
	for _, mv := range res.Moves {
		h := byPath[mv.Path]
		save = append(save, store.StreamHome{Path: mv.Path, DiskID: mv.To, PreferredID: mv.Preferred, Since: now, FirstHomed: h.FirstHomed, Reason: mv.Reason})
	}
	for path, pref := range res.Prefer {
		h := byPath[path]
		h.PreferredID = pref
		save = append(save, h)
	}
	slices.SortFunc(save, func(a, b store.StreamHome) int { return compareStrings(a.Path, b.Path) })
	var gone []string
	for _, h := range homes {
		if !live[h.Path] {
			gone = append(gone, h.Path)
		}
	}
	if len(save) > 0 || len(gone) > 0 {
		// The homes are committed before MediaMTX is told, and never while
		// the media lock is held (section 4.6).
		if err := d.db.SaveStreamHomes(ctx, save, gone); err != nil {
			if ctx.Err() == nil {
				d.log.Error("cannot save where each camera records; nothing moves this time", "err", err)
			}
			return
		}
	}
	if res.Balanced {
		if err := d.db.SetRecordingBalanceAt(ctx, now); err != nil && ctx.Err() == nil {
			d.log.Warn("cannot note when the recording disks were last balanced", "err", err)
		}
	}

	d.mu.Lock()
	for _, p := range gone {
		delete(byPath, p)
	}
	for _, h := range save {
		if old, ok := byPath[h.Path]; ok && h.FirstHomed.IsZero() {
			h.FirstHomed = old.FirstHomed
		}
		if h.FirstHomed.IsZero() {
			h.FirstHomed = h.Since
		}
		byPath[h.Path] = h
	}
	d.homes = byPath
	for path := range d.plan.writeErr {
		if !live[path] {
			delete(d.plan.writeErr, path)
		}
	}
	for path := range d.plan.errs {
		if !live[path] {
			delete(d.plan.errs, path)
		}
	}
	d.plan.load = res.Load
	d.plan.waiting = res.Waiting
	d.plan.noHome = res.NoHome
	d.plan.drainStuck = res.DrainStuck
	d.plan.poolFull = res.PoolFull
	for _, mv := range res.Moves {
		delete(d.plan.writeErr, mv.Path)
		delete(d.plan.errs, mv.Path)
		delete(d.plan.want, mv.Path)
		delete(d.plan.fresh, mv.Path)
		if nr, ok := d.plan.notRec[mv.Path]; ok && !nr.Stuck {
			delete(d.plan.notRec, mv.Path)
		}
		if w := d.watch[mv.From]; w != nil && mv.To != 0 && (w.state == DiskOffline || w.state == DiskError) {
			d.plan.dog[mv.Path] = dogMove{to: mv.To, at: now}
		}
	}
	folders := map[string]string{}
	for path, h := range byPath {
		if r, ok := rows[h.DiskID]; ok && live[path] {
			folders[path] = r.Path
		}
	}
	d.mu.Unlock()

	label := func(id int64) string {
		if r, ok := rows[id]; ok {
			return fmt.Sprintf("%q", r.Label)
		}
		return fmt.Sprintf("disk %d", id)
	}
	for _, mv := range res.Moves {
		if mv.To == 0 {
			d.log.Error(fmt.Sprintf("%s can't record: no recording disk can take it", mv.Path), "from", label(mv.From), "reason", mv.Reason)
			continue
		}
		if mv.From == 0 {
			d.log.Info(fmt.Sprintf("%s records on %s", mv.Path, label(mv.To)), "reason", mv.Reason)
			continue
		}
		d.log.Info(fmt.Sprintf("%s moves from %s to %s: %s", mv.Path, label(mv.From), label(mv.To), moveWhy(mv, label)))
	}
	if m != nil {
		m.SetHomes(folders)
	}
	moved := 0
	for _, mv := range res.Moves {
		if mv.From != 0 {
			moved++
		}
	}
	if moved > 0 {
		// One storage.disks event a pass, however many streams moved
		// from one disk to another (or to none).
		d.tell(DiskChange{Change: ChangeMoved, Moves: moved})
	}
}

// moveWhy says why a stream moved, for the log.
func moveWhy(mv Move, label func(int64) string) string {
	from := label(mv.From)
	switch mv.Reason {
	case MoveFull:
		return from + " is full"
	case MoveOffline:
		return from + " is not connected"
	case MoveNoAccess:
		return "the server can't write to " + from
	case MoveError:
		return from + " fails"
	case MoveWriteError:
		return "MediaMTX can't write to " + from
	case MoveDrain:
		return from + " takes no new recordings"
	case MoveRemoved:
		return "its disk was removed"
	case MoveRetired:
		return from + " is no longer the recordings folder"
	case MoveBack:
		return label(mv.To) + " works again"
	case MoveBalance:
		return "to balance the disks"
	}
	return mv.Reason
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// PlanStatus is what the planner last decided. It reads only memory.
func (d *Disks) PlanStatus() PlanStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := PlanStatus{Planning: d.planningLocked(), NoHome: slices.Clone(d.plan.noHome), DrainStuck: slices.Clone(d.plan.drainStuck),
		PoolFull: d.plan.poolFull}
	if len(d.plan.notRec) > 0 {
		st.NotRecording = make(map[string]NotRecording, len(d.plan.notRec))
		for p, nr := range d.plan.notRec {
			st.NotRecording[p] = nr
		}
	}
	return st
}

// RecorderError is told of an error MediaMTX's recorder logged for path
// (Manager.OnRecorderError; section 4.3). Only an error writing a file
// counts (WriteFailure): MediaMTX logs a camera's or codec's faults the
// same way, and restarts the recorder every 2 seconds after each. For
// one, the stream's disk is probed at once (at most once every 2 seconds). When the disk passes its probe but
// the stream keeps failing (3 errors within a minute), the stream is
// marked write_error and moves to another disk, keeping its preference;
// when 2 streams of one disk are marked within 5 minutes, the disk is
// barred from new recordings for an hour. A write refused for want of
// space or quota (spaceFailure) only makes the disk full for a minute, as
// the probe's would.
func (d *Disks) RecorderError(path, msg string) {
	if !WriteFailure(msg) {
		return
	}
	d.mu.Lock()
	now := d.now()
	id := int64(0)
	if h, ok := d.homes[path]; ok && d.planningLocked() {
		id = h.DiskID
	} else if r := d.inUseRowLocked(); r != nil {
		id = r.ID
	}
	w := d.watch[id]
	if w == nil {
		d.mu.Unlock()
		return
	}
	if reason, ok := spaceFailure(msg); ok {
		// The disk is full for a minute, as when the probe's write is
		// refused for want of space; it does not fail.
		w.fullUntil, w.fullReason = now.Add(fullFor), reason
		probe := now.Sub(d.plan.extraProbe[id]) >= extraProbeEvery
		if probe {
			d.plan.extraProbe[id] = now
		}
		ctx := d.plan.ctx
		d.mu.Unlock()
		if probe && ctx != nil {
			go d.probeDisks(ctx, id)
		}
		return
	}
	cut := now.Add(-errWindow)
	errs := slices.DeleteFunc(d.plan.errs[path], func(t time.Time) bool { return !t.After(cut) })
	errs = append(errs, now)
	d.plan.errs[path] = errs
	probe := now.Sub(d.plan.extraProbe[id]) >= extraProbeEvery
	if probe {
		d.plan.extraProbe[id] = now
	}
	mark := d.planningLocked() && len(errs) >= errCount && w.state != "" && !bad(w.state) && d.plan.writeErr[path].IsZero()
	barred := false
	if mark {
		d.plan.writeErr[path] = now
		delete(d.plan.errs, path)
		mcut := now.Add(-markWindow)
		marks := slices.DeleteFunc(d.plan.marks[id], func(t time.Time) bool { return !t.After(mcut) })
		marks = append(marks, now)
		d.plan.marks[id] = marks
		if len(marks) >= markCount && !now.Before(w.barredUntil) {
			w.barredUntil, barred = now.Add(barFor), true
			d.plan.marks[id] = nil
		}
	}
	row, _ := d.rowLocked(id)
	other := (mark || barred) && d.otherTakesLocked(id, now)
	ctx := d.plan.ctx
	d.mu.Unlock()
	if mark {
		what := "the stream moves to another disk"
		if !other {
			what = "no other disk can take it, so it keeps recording there"
		}
		d.log.Warn("MediaMTX keeps failing to write a stream's recordings, though the disk passes the server's test; "+what,
			"path", path, "disk", row.Label, "dir", row.Path, "err", msg)
	}
	if barred {
		what := "it takes no new recordings for an hour"
		if !other {
			what = "no other disk can take its recordings, so they stay on it"
		}
		d.log.Error("MediaMTX keeps failing to write recordings onto a disk; "+what,
			"disk", row.Label, "dir", row.Path)
	}
	if probe && ctx != nil {
		go d.probeDisks(ctx, id)
	}
	if mark {
		d.replan(0)
	}
}

// otherTakesLocked reports whether a recording disk other than id takes
// new streams now (PlanDisk.takes). Call with d.mu held.
func (d *Disks) otherTakesLocked(id int64, now time.Time) bool {
	in := d.inUseRowLocked()
	for _, r := range d.rows {
		w := d.watch[r.ID]
		if r.ID == id || w == nil {
			continue
		}
		if d.planDiskLocked(r, w, in != nil && in.ID == r.ID, now).takes() {
			return true
		}
	}
	return false
}

// probeDisks probes the disks ids at once, outside the probes' rounds.
func (d *Disks) probeDisks(ctx context.Context, ids ...int64) {
	only := map[int64]bool{}
	for _, id := range ids {
		only[id] = true
	}
	d.round.Lock()
	defer d.round.Unlock()
	if d.probeOnce(ctx, only) {
		if err := d.reload(ctx); err == nil {
			d.probeOnce(ctx, nil)
		}
	}
}

// probeSoon probes disk id at once, at most once every 2 seconds.
func (d *Disks) probeSoon(id int64) {
	d.mu.Lock()
	now := d.now()
	ok := now.Sub(d.plan.extraProbe[id]) >= extraProbeEvery
	if ok {
		d.plan.extraProbe[id] = now
	}
	ctx := d.plan.ctx
	d.mu.Unlock()
	if ok && ctx != nil {
		go d.probeDisks(ctx, id)
	}
}

// freshJob is one stream the freshness check looks at.
type freshJob struct {
	path  string
	dir   string
	known freshFile
	limit time.Duration
	since time.Time
}

// freshPass is the freshness check (section 4.4): for each stream that
// has a disk, should be recording now and whose camera sends video, the
// newest segment it wrote must have grown in the last minute (two on a
// network disk). One that has not is stale: its disk is probed at once,
// and health counts its camera as not recording. Each disk's files are
// read in a goroutine of its own, skipped while the last is still
// running, so a disk that hangs holds up nothing.
func (d *Disks) freshPass(ctx context.Context) {
	d.mu.Lock()
	m, ready := d.plan.media, d.plan.ready
	planning := d.planningLocked()
	d.mu.Unlock()
	if !planning || m == nil || ready == nil {
		return
	}
	readyPaths := ready()
	extra := m.RecordingUntil()
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	jobs := map[int64][]freshJob{}
	seen := map[string]bool{}
	for _, c := range d.plan.cams {
		should := c.RecordingAt(now) || now.Before(extra[c.ID])
		for _, role := range []string{"hi", "lo"} {
			if !Recorded(c, role) {
				continue
			}
			path := PathName(c.ID, role)
			h, ok := d.homes[path]
			row, rok := d.rowLocked(h.DiskID)
			w := d.watch[h.DiskID]
			if !ok || h.DiskID == 0 || !rok || w == nil || bad(w.state) || !should || !readyPaths[path] {
				continue
			}
			seen[path] = true
			if d.plan.want[path].IsZero() {
				d.plan.want[path] = now
			}
			limit := freshLimit
			if row.Network {
				limit = freshNetLimit
			}
			since := d.plan.want[path]
			if h.Since.After(since) {
				since = h.Since
			}
			if now.Sub(since) < limit {
				continue // too soon after it began, or moved
			}
			known := d.plan.fresh[path]
			if !store.SameDiskPath(known.dir, row.Path) {
				known = freshFile{}
			}
			jobs[h.DiskID] = append(jobs[h.DiskID], freshJob{path: path, dir: row.Path, known: known, limit: limit, since: since})
		}
	}
	for path := range d.plan.want {
		if !seen[path] {
			delete(d.plan.want, path)
			delete(d.plan.fresh, path)
			if nr, ok := d.plan.notRec[path]; ok && !nr.Stuck {
				delete(d.plan.notRec, path)
			}
		}
	}
	for id, js := range jobs {
		if d.plan.freshBusy[id] {
			continue
		}
		d.plan.freshBusy[id] = true
		row, _ := d.rowLocked(id)
		go d.freshDisk(ctx, id, row.Label, js, now)
	}
}

// freshDisk checks the streams js of disk id.
func (d *Disks) freshDisk(_ context.Context, id int64, label string, js []freshJob, now time.Time) {
	type result struct {
		job   freshJob
		f     freshFile
		fresh bool
	}
	results := make([]result, 0, len(js))
	for _, j := range js {
		f, ok := newestSegment(j.dir, j.path, j.known, now, j.limit)
		results = append(results, result{j, f, ok})
	}
	d.mu.Lock()
	d.plan.freshBusy[id] = false
	stale := false
	for _, r := range results {
		if h, ok := d.homes[r.job.path]; !ok || h.DiskID != id {
			continue // it moved meanwhile
		}
		if r.f.name != "" {
			d.plan.fresh[r.job.path] = r.f
		}
		if r.fresh {
			delete(d.plan.notRec, r.job.path)
			if at, ok := d.plan.writeErr[r.job.path]; ok && r.f.mod.After(at) {
				// Marked for write errors, it stayed (no other disk could
				// take it) and writes again.
				delete(d.plan.writeErr, r.job.path)
			}
			continue
		}
		if _, ok := d.plan.notRec[r.job.path]; !ok {
			since := r.f.mod
			if since.IsZero() || since.Before(r.job.since) {
				since = r.job.since
			}
			d.plan.notRec[r.job.path] = NotRecording{DiskID: id, Disk: label, Since: since}
			d.log.Warn("a stream should be recording, but no new video reaches its disk", "path", r.job.path, "disk", label, "since", since)
		}
		stale = true
	}
	d.mu.Unlock()
	if stale {
		d.probeSoon(id)
	}
}

// newestSegment finds the newest segment of stream path in the disk
// folder dir, starting from the one known, and reports whether it was
// changed within limit before now.
func newestSegment(dir, path string, known freshFile, now time.Time, limit time.Duration) (freshFile, bool) {
	if known.name != "" {
		if fi, err := os.Stat(filepath.Join(dir, path, known.name)); err == nil {
			known.mod = fi.ModTime()
			if now.Sub(known.mod) < limit {
				return known, true
			}
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, path))
	if err != nil {
		return known, false
	}
	best := freshFile{dir: dir}
	var bestStart time.Time
	for _, e := range entries {
		start, ok := recordings.SegmentStart(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		if best.name == "" || start.After(bestStart) {
			best.name, bestStart = e.Name(), start
		}
	}
	if best.name == "" {
		return known, false
	}
	fi, err := os.Stat(filepath.Join(dir, path, best.name))
	if err != nil {
		return known, false
	}
	best.mod = fi.ModTime()
	return best, now.Sub(best.mod) < limit
}

// watchdogPass is the post-move watchdog (section 4.6): a stream that
// left a disk that failed, whose camera sends video, but which has written
// nothing on its new disk 45 seconds later, may be stuck in MediaMTX on
// the old disk, which does not answer: MediaMTX is restarted, at most
// once every 10 minutes (one restart serves every stream stuck at that
// look). A stream stuck again within that time is counted as not
// recording instead. Each disk's folders are read in a goroutine of its
// own; while one has not returned, that disk's streams wait for a later
// look, so a disk that hangs holds up nothing else (section 4.6).
func (d *Disks) watchdogPass(_ context.Context) {
	d.mu.Lock()
	if len(d.plan.dog) == 0 {
		d.mu.Unlock()
		return
	}
	m, ready := d.plan.media, d.plan.ready
	now := d.now()
	checks := map[int64][]dogCheck{}
	for path, mv := range d.plan.dog {
		if now.Sub(mv.at) < dogWait || d.plan.dogBusy[mv.to] {
			continue
		}
		delete(d.plan.dog, path)
		if h := d.homes[path]; h.DiskID != mv.to {
			continue // it moved again
		}
		row, ok := d.rowLocked(mv.to)
		if !ok {
			continue
		}
		checks[mv.to] = append(checks[mv.to], dogCheck{path: path, dir: row.Path, label: row.Label, to: mv.to, at: mv.at})
	}
	d.mu.Unlock()
	if len(checks) == 0 || m == nil || ready == nil {
		return
	}
	readyPaths := ready()
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, cs := range checks {
		cs = slices.DeleteFunc(cs, func(c dogCheck) bool { return !readyPaths[c.path] })
		if len(cs) == 0 {
			continue
		}
		d.plan.dogBusy[id] = true
		go d.dogDisk(m, id, cs, now)
	}
}

// dogCheck is a stream the watchdog looks at: it left a failing disk at
// at for disk to, at the folder dir.
type dogCheck struct {
	path, dir, label string
	to               int64
	at               time.Time
}

// dogDisk reads the folders of disk id's streams cs, at the watchdog's
// look at look, and restarts MediaMTX for those that wrote nothing, or
// reports them.
func (d *Disks) dogDisk(m MediaControl, id int64, cs []dogCheck, look time.Time) {
	var stuck []dogCheck
	for _, c := range cs {
		if !wroteSince(c.dir, c.path, c.at) {
			stuck = append(stuck, c)
		}
	}
	d.mu.Lock()
	delete(d.plan.dogBusy, id)
	if len(stuck) == 0 {
		d.mu.Unlock()
		return
	}
	// One restart serves every stream stuck at one look, whatever its
	// disk; those stuck again within 10 minutes are reported instead.
	restart := false
	switch {
	case d.plan.lastRestart.Equal(look):
		// Another disk's streams, stuck at the same look, restarted it.
	case d.plan.lastRestart.IsZero() || look.Sub(d.plan.lastRestart) >= restartEvery:
		d.plan.lastRestart, restart = look, true
	default:
		for _, c := range stuck {
			d.plan.notRec[c.path] = NotRecording{DiskID: c.to, Disk: c.label, Since: c.at, Stuck: true}
			d.log.Error("a stream did not start recording on its new disk, and the media server was restarted not long ago; it is reported as not recording",
				"path", c.path, "disk", c.label)
		}
	}
	d.mu.Unlock()
	if restart {
		m.Restart(fmt.Sprintf("%s did not start recording on its new disk after leaving one that failed", stuck[0].path))
	}
}

// dogReadDir reads a stream's folder for the watchdog; tests replace it.
var dogReadDir = os.ReadDir

// wroteSince reports whether a segment of stream path in the disk folder
// dir was written after at.
func wroteSince(dir, path string, at time.Time) bool {
	entries, err := dogReadDir(filepath.Join(dir, path))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if _, ok := recordings.SegmentStart(e.Name()); !ok {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().After(at) {
			return true
		}
	}
	return false
}
