package media

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The planner's numbers (section 3.2 of
// docs/product/recording-disks-design.md). Units are bytes and seconds.
const (
	// fullSeconds: a disk is full when its room is no more than this many
	// seconds of its own writing (an hour), or its margin if larger.
	fullSeconds = 3600.0
	// receiveSeconds: a stream moves onto a disk only if the disk keeps
	// at least this many seconds of room after taking it (six hours), or
	// receiveMargins times its margin if larger.
	receiveSeconds = 21600.0
	receiveMargins = 4
	// moveCap is how many non-urgent moves one pass makes at most.
	moveCap = 20
	// pairWait: a camera's hi stream waits at least this long after its lo
	// stream moved, so that both never move at once (section 3.9).
	pairWait = 2 * time.Minute
	// busyWait is how long a busy camera's streams wait at most.
	busyWait = 10 * time.Minute
	// backAfter: a stream moves back to its preferred disk once that disk
	// has worked this long without a break.
	backAfter = 2 * time.Minute
	// scoreTie: scores within this share of the best are ties.
	scoreTie = 0.10
	// balanceHour is the local hour after which the daily balance runs;
	// balanceLate runs it at any pass when the last ran longer ago.
	balanceHour = 2
	balanceLate = 26 * time.Hour
	// balanceAct and balanceStop: the balance acts when the disk with the
	// most demand for its size has more than balanceAct times that of the
	// one with the least, and stops at balanceStop times. (The design's
	// 1.2 and 1.1 times the pool's ratio left a small disk at 0.8 of it
	// beside a large one at 1.1: their kept shares of retention differed
	// by more than a quarter.)
	balanceAct  = 1.2
	balanceStop = 1.05
	// settled: a stream moved by the balance, or one the balance would
	// move, has not moved for this long.
	settled = 24 * time.Hour
	// balanceMin, balanceShare and balanceMax bound one balance's moves:
	// max(balanceMin, balanceShare of the worst disk's streams), at most
	// balanceMax.
	balanceMin   = 10
	balanceShare = 0.10
	balanceMax   = 30
	// Rate of a stream with less than rateHistory of recordings and no
	// known bitrate: 4 Mbit/s for hi, 0.5 Mbit/s for lo.
	defaultHiRate = 500_000.0
	defaultLoRate = 62_500.0
	rateHistory   = time.Hour
	rateWindow    = 24 * time.Hour
	// scheduleMarks ten-minute marks make up the next 24 hours.
	scheduleMarks = 144
)

// Why a stream moves (store.StreamHome.Reason).
const (
	MoveNew        = "new"
	MoveRemoved    = "removed"
	MoveOffline    = "offline"
	MoveNoAccess   = "no_access"
	MoveError      = "error"
	MoveWriteError = "write_error"
	MoveDrain      = "drain"
	MoveFull       = "full"
	MoveBack       = "back"
	MoveBalance    = "balance"
	// MoveRetired: its disk is a folder recorded into before the folder in
	// use changed (PlanDisk.Retired).
	MoveRetired = "retired"
)

// PlanDisk is one recording disk as the planner sees it.
type PlanDisk struct {
	ID    int64
	Label string
	Mode  string // store.DiskRecord or store.DiskDrain
	// State is the disk's state (DiskOK and the others); its streams leave
	// it while it can't be written to.
	State string
	// WritableSince is since when it can be written to without a break;
	// zero while it can't.
	WritableSince time.Time
	// Unstable disks drop out often; Barred ones failed MediaMTX's writes
	// (section 4.3). Neither takes streams.
	Unstable, Barred bool
	// Slow: its last probe did not answer within 5 seconds (state error,
	// reason not_answering). Its streams leave it for another disk, but
	// stay on it while none can take them: MediaMTX may still be writing
	// to it, and a busy disk or a NAS can be slow to answer for a moment.
	Slow bool
	// SpaceChecked is true once it passed the shared-space check, or when
	// it needs none.
	SpaceChecked bool
	// Retired disks take no streams (build step 6: an old folder the
	// server recorded into before the folder in use changed). Streams
	// homed on one leave it at once, as from a removed disk, and stay only
	// while no other disk can take them; none goes back to it.
	Retired bool
	// Group is the space group: the lowest id of the disks it shares its
	// space with; 0 when it shares it with none.
	Group int64
	// Free is the free space; Reserve and Margin what the guard keeps.
	Free, Reserve, Margin int64
	// RecBytes and Protected are the recordings its last scan found, and
	// those a bookmark or incident keeps.
	RecBytes, Protected int64
	// ForcedFull: a write was refused for want of space or quota in the
	// last minute.
	ForcedFull bool
}

// writable reports whether recordings can be written to the disk: ok,
// full or draining.
func (d PlanDisk) writable() bool {
	switch d.State {
	case DiskOK, DiskFull, DiskDraining:
		return true
	}
	return false
}

// takes reports whether new streams may go onto the disk (Takes(d)).
func (d PlanDisk) takes() bool {
	return d.Mode == store.DiskRecord && d.writable() && !d.Unstable && !d.Barred && d.SpaceChecked && !d.Retired
}

// PlanStream is one recorded stream as the planner sees it.
type PlanStream struct {
	Path   string // cam<ID>_hi or cam<ID>_lo
	Camera int64
	Role   string // hi or lo
	// Home is the disk it records onto, and Preferred the one it goes
	// back to; 0 for none.
	Home, Preferred int64
	// Since is when it last moved, and Reason why.
	Since  time.Time
	Reason string
	// Rate is the bytes a second it is expected to write (section 3.3).
	Rate float64
	// Days is how many days of it are to be kept (Days(s)).
	Days int
	// Busy: its camera has an open alarm or a recent event.
	Busy bool
	// WriteError: the log watch saw MediaMTX fail to write it (section
	// 4.3), though its disk passes its probe.
	WriteError bool
}

// PlanInput is the snapshot a plan is made from.
type PlanInput struct {
	Now     time.Time
	Disks   []PlanDisk
	Streams []PlanStream
	// Waiting is, by path, since when a busy camera's stream has waited
	// to move (PlanResult.Waiting of the pass before).
	Waiting map[string]time.Time
	// Balance: the daily balance's window is open (section 3.6).
	Balance bool
}

// Move is one stream changing disks.
type Move struct {
	Path     string
	From, To int64 // To 0: no disk can take it
	Reason   string
	// Preferred is the stream's preferred disk after the move.
	Preferred int64
	// Urgent moves leave a disk the stream can't record onto, or one
	// being drained.
	Urgent bool
}

// PlanResult is what a plan decided.
type PlanResult struct {
	Moves []Move
	// Prefer gives streams that keep their home a new preferred disk: the
	// disk they would go back to came back without room for them.
	Prefer map[string]int64
	// NoHome lists the streams no disk can take: they don't record.
	NoHome []string
	// DrainStuck lists the draining disks whose streams have nowhere to go.
	DrainStuck []int64
	// Waiting is, by path, since when a busy camera's stream has waited.
	Waiting map[string]time.Time
	// Balanced is true when the daily balance ran.
	Balanced bool
	// Load is each disk's bytes a second after the moves.
	Load map[int64]float64
	// PoolFull: every disk that takes recordings is full.
	PoolFull bool
}

// space is one disk, or the disks of a space group, which share their
// free space and are planned as one (section 4.5).
type space struct {
	id      int64 // the lowest member's id
	members []*PlanDisk
	// target is the member new streams go to: the lowest-id one that
	// takes recordings; nil when none does.
	target                *PlanDisk
	free, reserve, margin float64
	recBytes, protected   float64
	load, demand          float64
	forced                bool
}

func (sp *space) room() float64 { return sp.free - sp.reserve - sp.margin }

func (sp *space) full() bool {
	return sp.forced || sp.room() <= math.Max(sp.margin, fullSeconds*sp.load)
}

// capacity is the bytes of recordings the space can hold (Cap(d)).
func (sp *space) capacity() float64 {
	return sp.free + sp.recBytes - sp.protected - sp.reserve - sp.margin
}

// canReceive reports whether the space takes new streams, is not full,
// and keeps six hours of room after taking r more bytes a second.
func (sp *space) canReceive(r float64) bool {
	return sp.target != nil && !sp.full() && sp.room() >= math.Max(receiveMargins*sp.margin, receiveSeconds*(sp.load+r))
}

// score is how many seconds until the space is full after taking r more.
func (sp *space) score(r float64) float64 {
	if sp.load+r <= 0 {
		return math.Inf(1)
	}
	return sp.room() / (sp.load + r)
}

// planner is one pass of Plan.
type planner struct {
	in     PlanInput
	disks  map[int64]*PlanDisk
	spaces []*space // by id
	of     map[int64]*space
	// streams by path, and each stream's current (planned) home.
	streams []*PlanStream
	byPath  map[string]*PlanStream
	home    map[string]int64
	pref    map[string]int64
	// moved are the paths given a new home in this pass, urgent or not.
	moved   map[string]bool
	urgent  map[string]bool
	waiting map[string]time.Time
	nonUrg  int
	res     PlanResult
}

// Plan decides which streams move to which disk (section 3.4). It reads
// only its input and does no input or output, and the same input always
// gives the same plan.
func Plan(in PlanInput) PlanResult {
	n := len(in.Streams)
	p := &planner{in: in, disks: map[int64]*PlanDisk{}, of: map[int64]*space{}, byPath: make(map[string]*PlanStream, n),
		home: make(map[string]int64, n), pref: make(map[string]int64, n), moved: map[string]bool{}, urgent: map[string]bool{},
		waiting: map[string]time.Time{}}
	p.res.Prefer = map[string]int64{}
	p.res.Load = map[int64]float64{}
	disks := slices.Clone(in.Disks)
	slices.SortFunc(disks, func(a, b PlanDisk) int { return cmpInt(a.ID, b.ID) })
	for i := range disks {
		p.disks[disks[i].ID] = &disks[i]
	}
	p.buildSpaces(disks)
	streams := slices.Clone(in.Streams)
	p.streams = make([]*PlanStream, len(streams))
	for i := range streams {
		p.streams[i] = &streams[i]
	}
	slices.SortFunc(p.streams, func(a, b *PlanStream) int { return strings.Compare(a.Path, b.Path) })
	for _, s := range p.streams {
		p.byPath[s.Path] = s
		h := s.Home
		if p.disks[h] == nil {
			h = 0 // its disk left the list
		}
		pr := s.Preferred
		if p.disks[pr] == nil {
			pr = 0 // ON DELETE SET NULL
		}
		p.home[s.Path], p.pref[s.Path] = h, pr
		if sp := p.of[h]; sp != nil {
			sp.load += s.Rate
			sp.demand += s.Rate * 86400 * float64(max(s.Days, 1))
		}
	}
	p.res.PoolFull = p.poolFull()

	// Urgent: streams that can't stay where they are.
	type urgentStream struct {
		s      *PlanStream
		reason string
		drain  bool
	}
	var urgents []urgentStream
	var full, back []*PlanStream
	for _, s := range p.streams {
		h := p.home[s.Path]
		d := p.disks[h]
		switch {
		case s.Home == 0:
			urgents = append(urgents, urgentStream{s: s, reason: MoveNew})
		case d == nil:
			urgents = append(urgents, urgentStream{s: s, reason: MoveRemoved})
		case !d.writable():
			urgents = append(urgents, urgentStream{s: s, reason: stateMove(d.State)})
		case d.Retired:
			urgents = append(urgents, urgentStream{s: s, reason: MoveRetired})
		case d.Barred || s.WriteError:
			urgents = append(urgents, urgentStream{s: s, reason: MoveWriteError})
		case d.Mode == store.DiskDrain:
			urgents = append(urgents, urgentStream{s: s, reason: MoveDrain, drain: true})
		case p.of[h].full():
			full = append(full, s)
		case p.backDue(s):
			back = append(back, s)
		}
	}
	byRate := func(a, b *PlanStream) int {
		if a.Rate != b.Rate {
			if a.Rate > b.Rate {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	}
	slices.SortStableFunc(urgents, func(a, b urgentStream) int {
		if a.drain != b.drain {
			if !a.drain {
				return -1
			}
			return 1
		}
		return byRate(a.s, b.s)
	})
	stuck := map[int64]bool{}
	for _, u := range urgents {
		p.placeUrgent(u.s, u.reason, stuck)
	}
	for id := range stuck {
		p.res.DrainStuck = append(p.res.DrainStuck, id)
	}
	slices.Sort(p.res.DrainStuck)

	// Full disks' streams, when another disk can take them.
	if p.anyReceiving() {
		slices.SortStableFunc(full, func(a, b *PlanStream) int {
			ha, hb := p.of[p.home[a.Path]].id, p.of[p.home[b.Path]].id
			if ha != hb {
				return cmpInt(ha, hb)
			}
			return byRate(a, b)
		})
		p.nonUrgent(full, MoveFull, func(s *PlanStream) *space { return p.best(s, s.Rate, true) })
	}
	// Streams going back to the disk they prefer.
	slices.SortStableFunc(back, byRate)
	p.nonUrgent(back, MoveBack, func(s *PlanStream) *space {
		sp := p.of[p.pref[s.Path]]
		if sp == nil || sp.target == nil || sp.target.ID != p.pref[s.Path] || !sp.canReceive(s.Rate) {
			return nil
		}
		return sp
	})
	if in.Balance {
		p.balance()
	}

	for path, at := range p.waiting {
		if !p.moved[path] {
			if p.res.Waiting == nil {
				p.res.Waiting = map[string]time.Time{}
			}
			p.res.Waiting[path] = at
		}
	}
	for _, sp := range p.spaces {
		for _, m := range sp.members {
			p.res.Load[m.ID] = 0
		}
	}
	for _, s := range p.streams {
		if h := p.home[s.Path]; h != 0 {
			p.res.Load[h] += s.Rate
		} else {
			p.res.NoHome = append(p.res.NoHome, s.Path)
		}
	}
	return p.res
}

// buildSpaces groups the disks into spaces: a disk alone, or the disks of
// a space group as one.
func (p *planner) buildSpaces(disks []PlanDisk) {
	byID := map[int64]*space{}
	for i := range disks {
		d := &disks[i]
		key := d.ID
		if d.Group != 0 && p.disks[d.Group] != nil {
			key = d.Group
		}
		sp := byID[key]
		if sp == nil {
			sp = &space{id: key}
			byID[key] = sp
			p.spaces = append(p.spaces, sp)
		}
		sp.members = append(sp.members, d)
		p.of[d.ID] = sp
	}
	for _, sp := range p.spaces {
		slices.SortFunc(sp.members, func(a, b *PlanDisk) int { return cmpInt(a.ID, b.ID) })
		sp.id = sp.members[0].ID
		// One free space, counted once: the figures of the lowest member
		// that can be written to (whose were read last), else the lowest.
		first := sp.members[0]
		for _, m := range sp.members {
			if m.writable() {
				first = m
				break
			}
		}
		sp.free, sp.reserve, sp.margin = float64(first.Free), float64(first.Reserve), float64(first.Margin)
		for _, m := range sp.members {
			sp.recBytes += float64(m.RecBytes)
			sp.protected += float64(m.Protected)
			sp.forced = sp.forced || m.ForcedFull
			if sp.target == nil && m.takes() {
				sp.target = m
			}
		}
	}
	slices.SortFunc(p.spaces, func(a, b *space) int { return cmpInt(a.id, b.id) })
}

// stateMove is why a stream leaves a disk in state.
func stateMove(state string) string {
	switch state {
	case DiskOffline:
		return MoveOffline
	case DiskNoAccess:
		return MoveNoAccess
	}
	return MoveError
}

// temporary reports whether a move for reason keeps the stream's
// preferred disk (section 3.5).
func temporary(reason string) bool {
	switch reason {
	case MoveOffline, MoveNoAccess, MoveError, MoveWriteError:
		return true
	}
	return false
}

func (p *planner) poolFull() bool {
	taking := false
	for _, sp := range p.spaces {
		if sp.target == nil {
			continue
		}
		taking = true
		if !sp.full() {
			return false
		}
	}
	return taking
}

// anyReceiving reports whether some space takes streams and is not full
// (C is not empty).
func (p *planner) anyReceiving() bool {
	for _, sp := range p.spaces {
		if sp.target != nil && !sp.full() {
			return true
		}
	}
	return false
}

// backDue reports whether s goes back to its preferred disk now (section
// 3.5). A preferred disk that has worked for two minutes but can't take
// s back is given up: s prefers its home from now on.
func (p *planner) backDue(s *PlanStream) bool {
	pr, h := p.pref[s.Path], p.home[s.Path]
	if pr == 0 || pr == h {
		return false
	}
	d := p.disks[pr]
	if !d.writable() || d.WritableSince.IsZero() || p.in.Now.Sub(d.WritableSince) < backAfter {
		return false
	}
	sp := p.of[pr]
	if d.Unstable || !d.takes() || sp.target != d || !sp.canReceive(s.Rate) {
		if !d.Unstable {
			p.pref[s.Path] = h
			p.res.Prefer[s.Path] = h
		}
		return false
	}
	return true
}

// placeUrgent finds s a home now: its preferred disk when it can take
// it, else the disk with the most time left, else, when every disk is
// full, the one with the least demand for its size; else it stays on a
// disk it can still be written to, or one only slow to answer; else it
// has none.
func (p *planner) placeUrgent(s *PlanStream, reason string, stuck map[int64]bool) {
	h := p.home[s.Path]
	var to *space
	if pr := p.pref[s.Path]; pr != h {
		if sp := p.of[pr]; sp != nil && sp.target != nil && sp.target.ID == pr && sp.canReceive(s.Rate) {
			to = sp
		}
	}
	if to == nil {
		to = p.best(s, s.Rate, false)
	}
	if to == nil {
		to = p.leastDemand(s)
	}
	if to == nil {
		to = p.lastResort(s)
	}
	target := int64(0)
	if to != nil {
		target = to.target.ID
	} else if d := p.disks[h]; d != nil && (d.writable() || d.Slow) {
		// A draining disk, one barred for write errors, or one slow to
		// answer: the stream stays rather than stop.
		if d.Mode == store.DiskDrain {
			stuck[h] = true
		}
		return
	}
	if target == h {
		return
	}
	if target == 0 && s.Home == 0 {
		return // still nowhere to go
	}
	pref := p.pref[s.Path]
	switch {
	case target == 0:
		// It keeps its preference while it can't record.
	case p.disks[pref] != nil && p.disks[pref].Retired:
		// No stream goes back to a retired disk.
		pref = target
	case reason == MoveNew && pref != 0:
		// It had a home that could not take it; it goes back there.
	case !temporary(reason):
		pref = target
	case pref == 0:
		pref = target
	}
	p.move(s, target, reason, pref, true)
}

// best is the space in C (it takes recordings and is not full) with the
// most time left after taking r more of s's bytes a second (Score); with
// receive, only one that keeps six hours of room after (CanReceive).
// Ties within 10% go to a disk not holding s's camera's other stream,
// then to the lower id. Nil when there is none.
func (p *planner) best(s *PlanStream, r float64, receive bool) *space {
	var cands []*space
	best := math.Inf(-1)
	for _, sp := range p.spaces {
		inC := sp.target != nil && !sp.full()
		if !inC || receive && !sp.canReceive(r) || sp.id == p.of[p.home[s.Path]].orNil() {
			continue
		}
		cands = append(cands, sp)
		best = math.Max(best, sp.score(r))
	}
	if len(cands) == 0 {
		return nil
	}
	other := p.otherHome(s)
	var pick *space
	for _, sp := range cands {
		sc := sp.score(r)
		if !math.IsInf(best, 1) && sc < best-math.Abs(best)*scoreTie {
			continue
		}
		if math.IsInf(best, 1) && !math.IsInf(sc, 1) {
			continue
		}
		if pick == nil {
			pick = sp
			continue
		}
		pickOther, spOther := p.of[other] == pick, p.of[other] == sp
		if pickOther && !spOther {
			pick = sp
		}
	}
	return pick
}

// orNil is the space's id, or -1 for no space: a stream's own full space
// is never a target.
func (sp *space) orNil() int64 {
	if sp == nil {
		return -1
	}
	return sp.id
}

// leastDemand is, when every disk that takes recordings is full, the one
// with the lowest demand for its size after taking s; nil when no disk
// takes recordings.
func (p *planner) leastDemand(s *PlanStream) *space {
	var pick *space
	bestRatio := math.Inf(1)
	add := s.Rate * 86400 * float64(max(s.Days, 1))
	for _, sp := range p.spaces {
		if sp.target == nil {
			continue
		}
		c := sp.capacity()
		ratio := math.Inf(1)
		if c > 0 {
			ratio = (sp.demand + add) / c
		}
		if pick == nil || ratio < bestRatio {
			pick, bestRatio = sp, ratio
		}
	}
	return pick
}

// lastResort is, when no disk takes recordings, one that only drops out
// often (unstable) or failed MediaMTX's writes (barred) but can be written
// to now: losing recording is worse than a disk that may drop out again
// (P6). The stream's preferred disk first, else the lowest id. Nil when
// there is none.
func (p *planner) lastResort(s *PlanStream) *space {
	ok := func(d *PlanDisk) bool {
		return d != nil && d.Mode == store.DiskRecord && d.writable() && d.SpaceChecked && !d.Retired
	}
	if d := p.disks[p.pref[s.Path]]; ok(d) && d.ID != p.home[s.Path] {
		return &space{id: d.ID, target: d}
	}
	for _, sp := range p.spaces {
		for _, d := range sp.members {
			if ok(d) && d.ID != p.home[s.Path] {
				return &space{id: d.ID, target: d}
			}
		}
	}
	return nil
}

// otherHome is the disk s's camera's other stream records onto; 0 for
// none.
func (p *planner) otherHome(s *PlanStream) int64 {
	if o := p.byPath[otherPath(s.Path)]; o != nil {
		return p.home[o.Path]
	}
	return 0
}

// otherPath is the path of the camera's other recorded stream.
func otherPath(path string) string {
	if base, ok := strings.CutSuffix(path, "_hi"); ok {
		return base + "_lo"
	}
	if base, ok := strings.CutSuffix(path, "_lo"); ok {
		return base + "_hi"
	}
	return ""
}

// move gives s a new home, and keeps the spaces' figures up to date.
func (p *planner) move(s *PlanStream, to int64, reason string, pref int64, urgent bool) {
	from := p.home[s.Path]
	dem := s.Rate * 86400 * float64(max(s.Days, 1))
	if sp := p.of[from]; sp != nil {
		sp.load -= s.Rate
		sp.demand -= dem
	}
	if sp := p.of[to]; sp != nil {
		sp.load += s.Rate
		sp.demand += dem
	}
	p.home[s.Path], p.pref[s.Path] = to, pref
	delete(p.res.Prefer, s.Path)
	p.moved[s.Path] = true
	if urgent {
		p.urgent[s.Path] = true
	} else {
		p.nonUrg++
	}
	p.res.Moves = append(p.res.Moves, Move{Path: s.Path, From: s.Home, To: to, Reason: reason, Preferred: pref, Urgent: urgent})
}

// unmove undoes the last move of s in this pass (the pair rule).
func (p *planner) unmove(s *PlanStream) {
	for i := len(p.res.Moves) - 1; i >= 0; i-- {
		m := p.res.Moves[i]
		if m.Path != s.Path {
			continue
		}
		dem := s.Rate * 86400 * float64(max(s.Days, 1))
		if sp := p.of[m.To]; sp != nil {
			sp.load -= s.Rate
			sp.demand -= dem
		}
		if sp := p.of[m.From]; sp != nil {
			sp.load += s.Rate
			sp.demand += dem
		}
		p.home[s.Path] = m.From
		p.pref[s.Path] = s.Preferred
		if p.disks[s.Preferred] == nil {
			p.pref[s.Path] = 0
		}
		delete(p.moved, s.Path)
		if !m.Urgent {
			p.nonUrg--
		}
		p.res.Moves = slices.Delete(p.res.Moves, i, i+1)
		return
	}
}

// settledMove reports whether s may make a non-urgent move: not within a
// day of a balance move.
func (p *planner) settledMove(s *PlanStream) bool {
	return s.Reason != MoveBalance || p.in.Now.Sub(s.Since) >= settled
}

// pairWaits reports whether s, a camera's hi stream, waits for its lo
// stream, which moves in this pass or moved less than two minutes ago
// (the pair rule: the two never move at once).
func (p *planner) pairWaits(s *PlanStream) bool {
	if s.Role != "hi" {
		return false
	}
	o := p.byPath[otherPath(s.Path)]
	if o == nil {
		return false
	}
	if p.moved[o.Path] {
		return true
	}
	switch o.Reason {
	case MoveFull, MoveBack, MoveBalance:
		return p.in.Now.Sub(o.Since) < pairWait
	}
	return false
}

// busyWaits reports whether s waits because its camera is busy, and
// notes since when it has waited; it waits at most busyWait.
func (p *planner) busyWaits(s *PlanStream) bool {
	if !s.Busy {
		return false
	}
	since, ok := p.in.Waiting[s.Path]
	if !ok {
		since = p.in.Now
	}
	if p.in.Now.Sub(since) >= busyWait {
		return false
	}
	p.waiting[s.Path] = since
	return true
}

// nonUrgent moves the streams in order, each to the space target gives
// (nil: it stays), with the 20-move cap (lifted for a full disk below
// its reserve), the pair rule and the busy rule.
func (p *planner) nonUrgent(streams []*PlanStream, reason string, target func(*PlanStream) *space) {
	// A camera whose lo stream is among these waits with its hi stream:
	// lo goes first (the pair rule).
	pending := map[string]bool{}
	for _, s := range streams {
		pending[s.Path] = true
	}
	for _, s := range streams {
		if p.moved[s.Path] || !p.settledMove(s) {
			continue
		}
		h := p.home[s.Path]
		below := reason == MoveFull && p.of[h] != nil && p.of[h].room() < 0
		if !below && p.nonUrg >= moveCap {
			continue
		}
		sp := target(s)
		if sp == nil {
			continue
		}
		if s.Role == "hi" {
			if o := p.byPath[otherPath(s.Path)]; o != nil && pending[o.Path] && !p.moved[o.Path] {
				// Its lo stream qualifies too: lo moves first, if it can.
				if lt := target(o); lt != nil {
					continue
				}
			}
		}
		if p.pairWaits(s) || p.busyWaits(s) {
			continue
		}
		pref := p.pref[s.Path]
		if reason != MoveBack {
			pref = sp.target.ID
		}
		p.move(s, sp.target.ID, reason, pref, false)
	}
}

// balance is the daily balance (section 3.6): when some disk is full, the
// streams of the disk with the most demand for its size move to the one
// with the least, until the two are within 5% of each other, and the one
// with the least stays at or below the pool's ratio.
func (p *planner) balance() {
	p.res.Balanced = true
	var taking []*space
	someFull := false
	for _, sp := range p.spaces {
		if sp.target == nil {
			continue
		}
		someFull = someFull || sp.full()
		if sp.capacity() > 0 {
			taking = append(taking, sp)
		}
	}
	if !someFull || len(taking) < 2 {
		return
	}
	var sumW, sumC float64
	for _, sp := range taking {
		sumW += sp.demand
		sumC += sp.capacity()
	}
	fStar := sumW / sumC
	f := func(sp *space) float64 { return sp.demand / sp.capacity() }
	onSpace := func(sp *space) []*PlanStream {
		var out []*PlanStream
		for _, s := range p.streams {
			if p.of[p.home[s.Path]] == sp {
				out = append(out, s)
			}
		}
		return out
	}
	var a, b *space
	for _, sp := range taking {
		if len(onSpace(sp)) > 0 && (a == nil || f(sp) > f(a)) {
			a = sp
		}
		if b == nil || f(sp) < f(b) {
			b = sp
		}
	}
	if a == nil || a == b || f(a) <= balanceAct*f(b) {
		return
	}
	cands := onSpace(a)
	limit := min(max(balanceMin, int(math.Ceil(balanceShare*float64(len(cands))))), balanceMax)
	slices.SortStableFunc(cands, func(x, y *PlanStream) int {
		vx, vy := x.Rate*float64(max(x.Days, 1)), y.Rate*float64(max(y.Days, 1))
		if vx != vy {
			if vx > vy {
				return -1
			}
			return 1
		}
		return strings.Compare(x.Path, y.Path)
	})
	n := 0
	for _, s := range cands {
		if n >= limit || f(a) <= balanceStop*f(b) {
			break
		}
		if p.moved[s.Path] || s.Busy || p.in.Now.Sub(s.Since) < settled {
			continue
		}
		if o := p.byPath[otherPath(s.Path)]; o != nil && p.moved[o.Path] {
			continue
		}
		add := s.Rate * 86400 * float64(max(s.Days, 1))
		if (b.demand+add)/b.capacity() > fStar {
			continue
		}
		p.move(s, b.target.ID, MoveBalance, b.target.ID, false)
		n++
	}
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// BalanceDue reports whether the daily balance's window is open at now
// (section 3.6): the first pass after 02:00 local time since the last
// balance, or any pass once it last ran more than 26 hours ago.
func BalanceDue(now, last time.Time) bool {
	if last.IsZero() || now.Sub(last) > balanceLate {
		return true
	}
	local := now.Local()
	at := time.Date(local.Year(), local.Month(), local.Day(), balanceHour, 0, 0, 0, local.Location())
	return !local.Before(at) && last.Before(at)
}

// StreamRate is Rate(s) (section 3.3): the bytes a second a stream is
// expected to write. rows are what the disks' last scans found of it,
// firstHomed when it first got a home. With an hour or more of history,
// it is the bytes of the segments that started in the last day (or since
// it began, when younger) over the wall-clock time that covers, so a
// camera that records two hours a day is not counted twelve times over.
// When it was homed after its oldest recording (at the upgrade, say), the
// history counts only from then: the day's bytes are scaled to that part
// of the day.
// With less, it is its bitrate (bitrateKbps; 0: 4 Mbit/s for hi, 0.5 for
// lo) times share, the share of the next day it is to record. A stream
// whose camera is not to record in the next day writes nothing.
func StreamRate(now time.Time, role string, rows []store.DiskPath, firstHomed time.Time, bitrateKbps int, share float64) float64 {
	if share <= 0 {
		return 0
	}
	var oldest time.Time
	var day int64
	for _, r := range rows {
		if r.Files == 0 {
			continue
		}
		if oldest.IsZero() || r.Oldest.Before(oldest) {
			oldest = r.Oldest
		}
		day += r.DayBytes
	}
	begin := oldest
	if firstHomed.After(begin) {
		begin = firstHomed
	}
	h := min(rateWindow, now.Sub(begin))
	if !oldest.IsZero() && h >= rateHistory {
		bytes := float64(day)
		if win := min(now.Sub(oldest), rateWindow); win > h {
			// It began before it was homed: count only what it wrote since,
			// as the share of the day's bytes the time since then makes up.
			bytes *= float64(h) / float64(win)
		}
		return bytes / h.Seconds()
	}
	b := float64(bitrateKbps) * 125
	if b <= 0 {
		b = defaultLoRate
		if role == "hi" {
			b = defaultHiRate
		}
	}
	return b * share
}

// RecordShare is the share of the next 24 hours from now, at its 144
// ten-minute marks, at which camera c is to record: by its switch and
// schedule, or because it was made to record until extra.
func RecordShare(c store.Camera, extra, now time.Time) float64 {
	n := 0
	for i := range scheduleMarks {
		t := now.Add(time.Duration(i) * 10 * time.Minute)
		if t.Before(extra) || c.RecordingAt(t) {
			n++
		}
	}
	return float64(n) / scheduleMarks
}
