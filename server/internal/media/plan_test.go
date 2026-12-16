package media

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

const (
	gB = 1 << 30
	tB = 1 << 40
)

var planNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// planDisk is a disk that takes recordings and has room free beyond its
// 10 GiB reserve and 1 GiB margin.
func planDisk(id int64, room int64) PlanDisk {
	return PlanDisk{ID: id, Label: fmt.Sprintf("Disk %d", id), Mode: store.DiskRecord, State: DiskOK,
		WritableSince: planNow.Add(-time.Hour), SpaceChecked: true,
		Free: room + 11*gB, Reserve: 10 * gB, Margin: gB}
}

// fullDisk is a disk with half a gigabyte of room (full: no more than its
// margin) that holds rec bytes of recordings, so its Cap is rec + 0.5 GiB.
func fullDisk(id int64, rec int64) PlanDisk {
	d := planDisk(id, gB/2)
	d.RecBytes = rec
	return d
}

func planStream(cam int64, role string, home int64, rate float64) PlanStream {
	return PlanStream{Path: fmt.Sprintf("cam%d_%s", cam, role), Camera: cam, Role: role, Home: home, Preferred: home,
		Since: planNow.Add(-48 * time.Hour), Reason: MoveNew, Rate: rate, Days: 30}
}

// homes is each stream's home after the plan's moves.
func homes(in PlanInput, res PlanResult) map[string]int64 {
	h := map[string]int64{}
	for _, s := range in.Streams {
		h[s.Path] = s.Home
	}
	for _, m := range res.Moves {
		h[m.Path] = m.To
	}
	return h
}

func moveOf(res PlanResult, path string) (Move, bool) {
	for _, m := range res.Moves {
		if m.Path == path {
			return m, true
		}
	}
	return Move{}, false
}

func TestPlanNewStreamsSpreadByScore(t *testing.T) {
	in := PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 500*gB)}}
	for cam := int64(1); cam <= 6; cam++ {
		in.Streams = append(in.Streams, planStream(cam, "hi", 0, 500_000))
	}
	res := Plan(in)
	n := map[int64]int{}
	for _, m := range res.Moves {
		if m.Reason != MoveNew || !m.Urgent || m.Preferred != m.To {
			t.Errorf("move %+v: want an urgent new move that sets the preferred disk", m)
		}
		n[m.To]++
	}
	if n[1]+n[2] != 6 || n[1] != 4 || n[2] != 2 {
		t.Errorf("streams on disks = %v, want 4 on the larger and 2 on the smaller", n)
	}
	if len(res.NoHome) != 0 {
		t.Errorf("NoHome = %v", res.NoHome)
	}
	if want := 4 * 500_000.0; res.Load[1] != want {
		t.Errorf("Load[1] = %v, want %v", res.Load[1], want)
	}

	// The preferred disk wins when it can receive, even with less room.
	in = PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 500*gB)}}
	s := planStream(1, "hi", 0, 500_000)
	s.Preferred = 2
	in.Streams = []PlanStream{s}
	if m, ok := moveOf(Plan(in), "cam1_hi"); !ok || m.To != 2 || m.Preferred != 2 {
		t.Errorf("move = %+v, want onto its preferred Disk 2", m)
	}
	// Not when the preferred disk can't take six hours more.
	in.Disks[1] = planDisk(2, 10*gB)
	if m, ok := moveOf(Plan(in), "cam1_hi"); !ok || m.To != 1 {
		t.Errorf("move = %+v, want onto Disk 1", m)
	}

	// Within 10% of the best, a disk not holding the camera's other
	// stream wins over the lower id.
	in = PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 950*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 1), planStream(2, "hi", 2, 1), planStream(1, "lo", 0, 62_500)}}
	if m, ok := moveOf(Plan(in), "cam1_lo"); !ok || m.To != 2 {
		t.Errorf("move = %+v, want onto Disk 2, away from cam1_hi", m)
	}
}

func TestPlanFullDiskMovesOnlyToDisksThatCanReceive(t *testing.T) {
	// Disk 1 is full: 0.5 GiB of room. Disk 3 has room but not six hours
	// of 500 kB/s (10.8 GB).
	in := PlanInput{Now: planNow, Disks: []PlanDisk{fullDisk(1, 100*gB), planDisk(3, 10*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 500_000), planStream(2, "hi", 1, 500_000)}}
	res := Plan(in)
	if len(res.Moves) != 0 {
		t.Fatalf("moves = %+v, want none: no disk can receive", res.Moves)
	}
	if res.PoolFull {
		t.Error("PoolFull with Disk 3 not full")
	}

	// With a disk that can receive, they move, non-urgent, and prefer it.
	in.Disks = append(in.Disks, planDisk(2, 1000*gB))
	res = Plan(in)
	h := homes(in, res)
	if h["cam1_hi"] != 2 || h["cam2_hi"] != 2 {
		t.Fatalf("homes = %v, want both on Disk 2", h)
	}
	for _, m := range res.Moves {
		if m.Reason != MoveFull || m.Urgent || m.Preferred != 2 || m.From != 1 {
			t.Errorf("move %+v: want a non-urgent full move from Disk 1 that prefers Disk 2", m)
		}
	}
}

func TestPlanFullAndPoolFullAtTheThresholds(t *testing.T) {
	one := func(d PlanDisk, rate float64) PlanResult {
		return Plan(PlanInput{Now: planNow, Disks: []PlanDisk{d}, Streams: []PlanStream{planStream(1, "hi", d.ID, rate)}})
	}
	// Room equal to an hour of its own writing is full; a byte more is not.
	d := planDisk(1, 3_600_000_000)
	if !one(d, 1e6).PoolFull {
		t.Error("room of one hour's writing: want full")
	}
	d.Free++
	if one(d, 1e6).PoolFull {
		t.Error("room of one hour's writing and a byte: want not full")
	}
	// With little load, the margin counts.
	d = planDisk(1, gB)
	if !one(d, 1).PoolFull {
		t.Error("room equal to the margin: want full")
	}
	d.Free++
	if one(d, 1).PoolFull {
		t.Error("room above the margin: want not full")
	}
	// A refused write makes it full for its minute.
	d = planDisk(1, 1000*gB)
	d.ForcedFull = true
	if !one(d, 1).PoolFull {
		t.Error("forced full: want full")
	}

	// P2: two 8 TB disks at 75%, 2 TB a day between them, are not full.
	day := 2e12 / 86400 / 2
	in := PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 2e12-11*gB), planDisk(2, 2e12-11*gB)}}
	in.Disks[0].RecBytes, in.Disks[1].RecBytes = 6e12, 6e12
	for cam := int64(1); cam <= 20; cam++ {
		in.Streams = append(in.Streams, planStream(cam, "hi", 1+cam%2, day/10))
	}
	res := Plan(in)
	if res.PoolFull || len(res.Moves) != 0 {
		t.Errorf("P2: PoolFull = %v, moves = %v; want not full and no moves", res.PoolFull, res.Moves)
	}
	// Both full: pool full.
	in.Disks = []PlanDisk{fullDisk(1, 6e12), fullDisk(2, 6e12)}
	if !Plan(in).PoolFull {
		t.Error("both disks full: want PoolFull")
	}
}

func TestPlanUrgentMoves(t *testing.T) {
	cases := []struct {
		name     string
		change   func(d *PlanDisk, s *PlanStream)
		reason   string
		keepPref bool
	}{
		{"offline", func(d *PlanDisk, s *PlanStream) { d.State = DiskOffline }, MoveOffline, true},
		{"error", func(d *PlanDisk, s *PlanStream) { d.State = DiskError }, MoveError, true},
		{"no access", func(d *PlanDisk, s *PlanStream) { d.State = DiskNoAccess }, MoveNoAccess, true},
		{"barred", func(d *PlanDisk, s *PlanStream) { d.Barred = true }, MoveWriteError, true},
		{"write error", func(d *PlanDisk, s *PlanStream) { s.WriteError = true }, MoveWriteError, true},
		{"drain", func(d *PlanDisk, s *PlanStream) { d.Mode = store.DiskDrain }, MoveDrain, false},
		{"removed", func(d *PlanDisk, s *PlanStream) { s.Home, s.Preferred, d.Free = 9, 9, 20*gB }, MoveRemoved, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 100*gB)},
				Streams: []PlanStream{planStream(1, "hi", 1, 500_000)}}
			c.change(&in.Disks[0], &in.Streams[0])
			res := Plan(in)
			m, ok := moveOf(res, "cam1_hi")
			if !ok || m.To != 2 || m.Reason != c.reason || !m.Urgent {
				t.Fatalf("move = %+v, want an urgent %s move onto Disk 2", m, c.reason)
			}
			want := int64(2)
			if c.keepPref {
				want = 1
			}
			if m.Preferred != want {
				t.Errorf("Preferred = %d, want %d", m.Preferred, want)
			}
		})
	}

	// Every taking disk full: an urgent stream goes to the disk with the
	// least demand for its size, (W + r·Days) ÷ Cap.
	in := PlanInput{Now: planNow, Disks: []PlanDisk{fullDisk(1, 1000*gB), fullDisk(2, 4000*gB), fullDisk(3, 1000*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 1e6), planStream(2, "hi", 2, 1e6), planStream(3, "hi", 3, 1e6), planStream(4, "hi", 0, 1e6)}}
	in.Disks[2].State = DiskOffline
	res := Plan(in)
	if !res.PoolFull {
		t.Error("want PoolFull")
	}
	if m, ok := moveOf(res, "cam4_hi"); !ok || m.To != 2 {
		t.Errorf("new stream = %+v, want onto Disk 2 (lowest demand for its size)", m)
	}
	if m, ok := moveOf(res, "cam3_hi"); !ok || m.To != 2 || m.Reason != MoveOffline {
		t.Errorf("offline disk's stream = %+v, want onto Disk 2", m)
	}
}

func TestPlanNoCandidate(t *testing.T) {
	// A draining disk whose streams have nowhere to go keeps them.
	in := PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 1000*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 500_000)}}
	in.Disks[0].Mode = store.DiskDrain
	in.Disks[1].State = DiskOffline
	res := Plan(in)
	if len(res.Moves) != 0 || !slices.Equal(res.DrainStuck, []int64{1}) || len(res.NoHome) != 0 {
		t.Errorf("moves %v, DrainStuck %v, NoHome %v; want no moves, Disk 1 stuck", res.Moves, res.DrainStuck, res.NoHome)
	}

	// The only disk goes offline: no home, preference kept.
	in = PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 500_000)}}
	in.Disks[0].State = DiskOffline
	in.Disks[0].WritableSince = time.Time{}
	res = Plan(in)
	m, ok := moveOf(res, "cam1_hi")
	if !ok || m.To != 0 || m.Preferred != 1 || m.Reason != MoveOffline {
		t.Errorf("move = %+v, want to no disk, keeping Disk 1 preferred", m)
	}
	if !slices.Equal(res.NoHome, []string{"cam1_hi"}) {
		t.Errorf("NoHome = %v", res.NoHome)
	}
	// While it stays offline, nothing changes.
	in.Streams[0].Home = 0
	res = Plan(in)
	if len(res.Moves) != 0 || !slices.Equal(res.NoHome, []string{"cam1_hi"}) {
		t.Errorf("moves %v NoHome %v", res.Moves, res.NoHome)
	}
	// Back: it goes home.
	in.Disks[0].State = DiskOK
	in.Disks[0].WritableSince = planNow
	if m, ok := moveOf(Plan(in), "cam1_hi"); !ok || m.To != 1 || m.Preferred != 1 {
		t.Errorf("move = %+v, want back onto Disk 1", m)
	}

	// The only disk drops out often: it still records rather than stop.
	in.Disks[0].Unstable = true
	if m, ok := moveOf(Plan(in), "cam1_hi"); !ok || m.To != 1 {
		t.Errorf("move = %+v, want onto the unstable Disk 1 as a last resort", m)
	}
}

func TestPlanPairBusyAndCap(t *testing.T) {
	base := func() PlanInput {
		return PlanInput{Now: planNow, Disks: []PlanDisk{fullDisk(1, 100*gB), planDisk(2, 1000*gB)},
			Streams: []PlanStream{planStream(1, "hi", 1, 500_000), planStream(1, "lo", 1, 62_500)}}
	}
	// Pair rule: lo moves first; hi waits two minutes after it.
	in := base()
	res := Plan(in)
	if len(res.Moves) != 1 || res.Moves[0].Path != "cam1_lo" {
		t.Fatalf("moves = %+v, want only cam1_lo", res.Moves)
	}
	in.Streams[1].Home, in.Streams[1].Reason, in.Streams[1].Since = 2, MoveFull, planNow
	in.Now = planNow.Add(time.Minute)
	if res = Plan(in); len(res.Moves) != 0 {
		t.Fatalf("a minute after: moves = %+v, want none", res.Moves)
	}
	in.Now = planNow.Add(pairWait)
	if res = Plan(in); len(res.Moves) != 1 || res.Moves[0].Path != "cam1_hi" {
		t.Fatalf("two minutes after: moves = %+v, want cam1_hi", res.Moves)
	}

	// Busy rule: a busy camera's streams wait, at most ten minutes.
	in = base()
	in.Streams = in.Streams[1:]
	in.Streams[0].Busy = true
	res = Plan(in)
	if len(res.Moves) != 0 || !res.Waiting["cam1_lo"].Equal(planNow) {
		t.Fatalf("busy: moves %+v waiting %v", res.Moves, res.Waiting)
	}
	in.Waiting = res.Waiting
	in.Now = planNow.Add(9 * time.Minute)
	if res = Plan(in); len(res.Moves) != 0 || !res.Waiting["cam1_lo"].Equal(planNow) {
		t.Fatalf("busy after 9 minutes: moves %+v waiting %v", res.Moves, res.Waiting)
	}
	in.Now = planNow.Add(busyWait)
	if res = Plan(in); len(res.Moves) != 1 || len(res.Waiting) != 0 {
		t.Fatalf("busy after 10 minutes: moves %+v waiting %v", res.Moves, res.Waiting)
	}
	// An urgent move does not wait.
	in = base()
	in.Streams[0].Busy, in.Streams[1].Busy = true, true
	in.Disks[0].State = DiskOffline
	if res = Plan(in); len(res.Moves) != 2 {
		t.Fatalf("urgent and busy: moves %+v, want both", res.Moves)
	}

	// The cap: 20 non-urgent moves a pass...
	in = PlanInput{Now: planNow, Disks: []PlanDisk{fullDisk(1, 100*gB), planDisk(2, 10*tB)}}
	for cam := int64(1); cam <= 30; cam++ {
		in.Streams = append(in.Streams, planStream(cam, "lo", 1, 62_500))
	}
	if res = Plan(in); len(res.Moves) != moveCap {
		t.Fatalf("moves = %d, want %d", len(res.Moves), moveCap)
	}
	// ...but every one when the full disk is below its reserve.
	in.Disks[0].Free = 5 * gB
	if res = Plan(in); len(res.Moves) != 30 {
		t.Fatalf("below the reserve: moves = %d, want 30", len(res.Moves))
	}
}

func TestPlanMoveBack(t *testing.T) {
	// cam1_hi left Disk 1 when it went offline; Disk 1 is back.
	in := PlanInput{Now: planNow, Disks: []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 1000*gB)},
		Streams: []PlanStream{planStream(1, "hi", 2, 500_000)}}
	in.Streams[0].Preferred, in.Streams[0].Reason, in.Streams[0].Since = 1, MoveOffline, planNow.Add(-time.Hour)
	in.Disks[0].WritableSince = planNow.Add(-time.Minute)
	if res := Plan(in); len(res.Moves) != 0 {
		t.Fatalf("after a minute: moves = %+v, want none", res.Moves)
	}
	in.Disks[0].WritableSince = planNow.Add(-backAfter)
	res := Plan(in)
	if m, ok := moveOf(res, "cam1_hi"); !ok || m.To != 1 || m.Reason != MoveBack || m.Preferred != 1 || m.Urgent {
		t.Fatalf("after two minutes: move = %+v, want back onto Disk 1", m)
	}

	// An unstable disk gets nothing back, and keeps the preference.
	in.Disks[0].Unstable = true
	if res = Plan(in); len(res.Moves) != 0 || len(res.Prefer) != 0 {
		t.Fatalf("unstable: moves %+v prefer %v", res.Moves, res.Prefer)
	}
	// One that came back without room: the preference is given up.
	in.Disks[0] = planDisk(1, 5*gB)
	in.Disks[0].WritableSince = planNow.Add(-time.Hour)
	res = Plan(in)
	if len(res.Moves) != 0 || res.Prefer["cam1_hi"] != 2 {
		t.Fatalf("no room: moves %+v prefer %v; want Disk 2 preferred", res.Moves, res.Prefer)
	}
}

// A retired disk (an old folder, recorded into before the folder in use
// changed) keeps no stream: its streams move at once, as from a removed
// disk, and prefer their new disk. They stay only while no other disk
// can take them, and nothing goes back to it.
func TestPlanRetiredDisk(t *testing.T) {
	old := planDisk(1, 1000*gB)
	old.Retired = true
	in := PlanInput{Now: planNow, Disks: []PlanDisk{old, planDisk(2, 1000*gB)},
		Streams: []PlanStream{planStream(1, "hi", 1, 500_000), planStream(1, "lo", 1, 60_000), planStream(2, "hi", 2, 500_000)}}
	in.Streams[2].Preferred = 1 // it once recorded there
	res := Plan(in)
	for _, path := range []string{"cam1_hi", "cam1_lo"} {
		if m, ok := moveOf(res, path); !ok || m.From != 1 || m.To != 2 || m.Reason != MoveRetired || !m.Urgent || m.Preferred != 2 {
			t.Errorf("%s: move %+v, want an urgent move onto Disk 2 that prefers it", path, m)
		}
	}
	if _, ok := moveOf(res, "cam2_hi"); ok || res.Prefer["cam2_hi"] != 2 {
		t.Errorf("cam2_hi: moves %+v prefer %v, want it to stay and prefer Disk 2", res.Moves, res.Prefer)
	}

	// No other disk can take them: they stay rather than stop.
	in.Disks[1].State = DiskOffline
	in.Disks[1].WritableSince = time.Time{}
	in.Streams = in.Streams[:2]
	res = Plan(in)
	if len(res.Moves) != 0 || len(res.NoHome) != 0 || len(res.DrainStuck) != 0 {
		t.Errorf("nowhere to go: moves %+v, no home %v, drain stuck %v; want them to stay", res.Moves, res.NoHome, res.DrainStuck)
	}
	// A stream with no home never goes onto a retired disk.
	in.Streams = []PlanStream{planStream(3, "hi", 0, 500_000)}
	in.Streams[0].Preferred = 1
	if res = Plan(in); len(res.Moves) != 0 || len(res.NoHome) != 1 {
		t.Errorf("no home: moves %+v, no home %v", res.Moves, res.NoHome)
	}
}

func TestStreamRate(t *testing.T) {
	rows := func(oldest time.Time, day int64) []store.DiskPath {
		return []store.DiskPath{{DiskID: 1, Path: "cam1_hi", Files: 10, Oldest: oldest, DayBytes: day}}
	}
	// Two hours a day of 500 kB/s: averaged over the day, not scaled up.
	got := StreamRate(planNow, "hi", rows(planNow.AddDate(0, 0, -10), 2*3600*500_000), time.Time{}, 4000, 1)
	if want := 2 * 3600 * 500_000.0 / 86400; math.Abs(got-want) > 1 {
		t.Errorf("two hours a day: %v, want %v", got, want)
	}
	// Recording off for the next day: nothing.
	if got := StreamRate(planNow, "hi", rows(planNow.AddDate(0, 0, -10), 1e9), time.Time{}, 4000, 0); got != 0 {
		t.Errorf("recording off: %v", got)
	}
	// Younger than a day: over the time since it began.
	got = StreamRate(planNow, "hi", rows(planNow.Add(-10*time.Hour), 10*3600*100_000), time.Time{}, 0, 1)
	if math.Abs(got-100_000) > 1 {
		t.Errorf("ten hours old: %v, want 100000", got)
	}
	// Homed two hours ago, recordings from ten: only the last two count.
	got = StreamRate(planNow, "hi", rows(planNow.Add(-10*time.Hour), 10*3600*100_000), planNow.Add(-2*time.Hour), 0, 1)
	if math.Abs(got-100_000) > 1 {
		t.Errorf("homed two hours ago: %v, want 100000", got)
	}
	// The upgrade homed it an hour (or twelve) ago, with 30 days of
	// recordings at 1 MB/s: the day's bytes over the day, not over the
	// time since it was homed.
	for _, homed := range []time.Duration{time.Hour, 12 * time.Hour, 25 * time.Hour} {
		got = StreamRate(planNow, "hi", rows(planNow.AddDate(0, 0, -30), 86400*1_000_000), planNow.Add(-homed), 0, 1)
		if math.Abs(got-1_000_000) > 1 {
			t.Errorf("homed %v ago after 30 days of recordings: %v, want 1000000", homed, got)
		}
	}
	// Homed an hour ago, recordings from ten hours: the ten hours' rate.
	got = StreamRate(planNow, "hi", rows(planNow.Add(-10*time.Hour), 10*3600*100_000), planNow.Add(-time.Hour), 0, 1)
	if math.Abs(got-100_000) > 1 {
		t.Errorf("homed an hour ago: %v, want 100000", got)
	}

	// New streams: the bitrate times the share of the day to record.
	if got := StreamRate(planNow, "hi", nil, time.Time{}, 2000, 0.5); got != 125_000 {
		t.Errorf("new, 2000 kbit/s half the day: %v", got)
	}
	if got := StreamRate(planNow, "hi", rows(planNow.Add(-30*time.Minute), 1e9), time.Time{}, 0, 1); got != defaultHiRate {
		t.Errorf("new hi: %v", got)
	}
	if got := StreamRate(planNow, "lo", nil, time.Time{}, 0, 1); got != defaultLoRate {
		t.Errorf("new lo: %v", got)
	}

	// The share follows the switch, the schedule and a rule's extra time.
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.Local)
	c := store.Camera{}
	if got := RecordShare(c, time.Time{}, now); got != 1 {
		t.Errorf("always: %v", got)
	}
	c.RecordSchedule = &store.RuleSchedule{From: "00:00", To: "12:00"}
	if got := RecordShare(c, time.Time{}, now); got != 0.5 {
		t.Errorf("half the day: %v", got)
	}
	c = store.Camera{RecordingOff: true}
	if got := RecordShare(c, time.Time{}, now); got != 0 {
		t.Errorf("off: %v", got)
	}
	if got := RecordShare(c, now.Add(6*time.Hour), now); got != 0.25 {
		t.Errorf("off, made to record six hours: %v", got)
	}
}

// balanceInput: Disks 1 and 2 both full, Cap 1000 GiB each; disk 1 holds
// onA streams and disk 2 onB, each keeping w GiB (Rate × 86400 × Days).
func balanceInput(onA, onB int, w float64) PlanInput {
	in := PlanInput{Now: planNow, Balance: true, Disks: []PlanDisk{fullDisk(1, 1000*gB-gB/2), fullDisk(2, 1000*gB-gB/2)}}
	rate := w * gB / 86400 / 10
	cam := int64(0)
	for range onA {
		cam++
		s := planStream(cam, "lo", 1, rate)
		s.Days = 10
		in.Streams = append(in.Streams, s)
	}
	for range onB {
		cam++
		s := planStream(cam, "lo", 2, rate)
		s.Days = 10
		in.Streams = append(in.Streams, s)
	}
	return in
}

func TestPlanBalance(t *testing.T) {
	count := func(res PlanResult) int {
		n := 0
		for _, m := range res.Moves {
			if m.Reason != MoveBalance || m.From != 1 || m.To != 2 || m.Preferred != 2 || m.Urgent {
				t.Errorf("move %+v: want a balance move from Disk 1 to Disk 2", m)
			}
			n++
		}
		return n
	}
	// f(A) = 0.115, f(B) = 0.1: under 1.2 f(B), nothing moves.
	res := Plan(balanceInput(23, 20, 5))
	if !res.Balanced || count(res) != 0 {
		t.Errorf("under 1.2 f(B): Balanced %v, moves %+v", res.Balanced, res.Moves)
	}
	// f(A) = 0.125, f(B) = 0.1: above it, it acts.
	if n := count(Plan(balanceInput(25, 20, 5))); n == 0 {
		t.Error("above 1.2 f(B): no moves")
	}
	// f(A) = 0.16, f(B) = 0.04, f* = 0.1: moves while f(B) stays at or
	// below f* (seven moves).
	if n := count(Plan(balanceInput(20, 5, 8))); n != 7 {
		t.Errorf("B reaches f*: %d moves, want 7", n)
	}
	// With a third disk at 0.13, f* = 0.11: moves until f(A) ≤ 1.05 f(B)
	// (eight moves: 0.096 against 0.104).
	in := balanceInput(20, 5, 8)
	in.Disks = append(in.Disks, fullDisk(3, 1000*gB-gB/2))
	c := planStream(99, "lo", 3, 130*gB/86400.0)
	c.Days = 1
	in.Streams = append(in.Streams, c)
	if n := count(Plan(in)); n != 8 {
		t.Errorf("stop at 1.05 f(B): %d moves, want 8", n)
	}
	// Not when the window is closed.
	in = balanceInput(20, 5, 8)
	in.Balance = false
	if res := Plan(in); res.Balanced || len(res.Moves) != 0 {
		t.Errorf("window closed: Balanced %v moves %+v", res.Balanced, res.Moves)
	}
	// At most max(10, 10% of A's streams).
	if n := count(Plan(balanceInput(60, 0, 8))); n != 10 {
		t.Errorf("60 streams: %d moves, want 10", n)
	}
	// Capped at 30.
	if n := count(Plan(balanceInput(400, 0, 1))); n != balanceMax {
		t.Errorf("400 streams: %d moves, want %d", n, balanceMax)
	}
	// Streams that moved in the last day, or whose camera is busy, stay.
	in = balanceInput(20, 5, 8)
	for i := range in.Streams[:20] {
		if i%2 == 0 {
			in.Streams[i].Since = planNow.Add(-time.Hour)
		} else {
			in.Streams[i].Busy = true
		}
	}
	if res := Plan(in); len(res.Moves) != 0 {
		t.Errorf("cooldown and busy: moves %+v", res.Moves)
	}
	// Stops when B would go over f*: three disks, B at 0.064, f* = 0.1.
	in = balanceInput(20, 8, 8)
	in.Disks = append(in.Disks, fullDisk(3, 1000*gB-gB/2))
	c = planStream(99, "lo", 3, 76*gB/86400.0)
	c.Days = 1
	in.Streams = append(in.Streams, c)
	if n := count(Plan(in)); n != 4 {
		t.Errorf("B reaches f* with three disks: %d moves, want 4", n)
	}
	// Nothing to balance while no disk is full.
	in = balanceInput(20, 5, 8)
	in.Disks = []PlanDisk{planDisk(1, 1000*gB), planDisk(2, 1000*gB)}
	if res := Plan(in); len(res.Moves) != 0 {
		t.Errorf("none full: moves %+v", res.Moves)
	}
}

func TestPlanBalanceDue(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.Local) }
	cases := []struct {
		now, last time.Time
		want      bool
	}{
		{at(16, 3), time.Time{}, true},
		{at(16, 1), at(15, 3), false},
		{at(16, 3), at(15, 3), true},
		{at(16, 3), at(16, 2), false},
		{at(16, 1), at(14, 22), true}, // over 26 hours
	}
	for _, c := range cases {
		if got := BalanceDue(c.now, c.last); got != c.want {
			t.Errorf("BalanceDue(%v, %v) = %v, want %v", c.now, c.last, got, c.want)
		}
	}
}

func TestPlanSameInputSamePlan(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	in := PlanInput{Now: planNow, Balance: true, Disks: []PlanDisk{fullDisk(1, 500*gB), planDisk(2, 800*gB), planDisk(3, 20*gB), fullDisk(4, 900*gB)}}
	in.Disks[3].State = DiskOffline
	for cam := int64(1); cam <= 40; cam++ {
		for _, role := range []string{"hi", "lo"} {
			s := planStream(cam, role, int64(rng.Intn(5)), float64(rng.Intn(1_000_000)))
			s.Busy = rng.Intn(5) == 0
			in.Streams = append(in.Streams, s)
		}
	}
	want := Plan(in)
	if len(want.Moves) == 0 {
		t.Fatal("want some moves")
	}
	for range 10 {
		shuffled := in
		shuffled.Disks = slices.Clone(in.Disks)
		shuffled.Streams = slices.Clone(in.Streams)
		rng.Shuffle(len(shuffled.Disks), func(i, j int) { shuffled.Disks[i], shuffled.Disks[j] = shuffled.Disks[j], shuffled.Disks[i] })
		rng.Shuffle(len(shuffled.Streams), func(i, j int) {
			shuffled.Streams[i], shuffled.Streams[j] = shuffled.Streams[j], shuffled.Streams[i]
		})
		if got := Plan(shuffled); !reflect.DeepEqual(got, want) {
			t.Fatalf("plans differ:\n%+v\n%+v", got, want)
		}
	}
}
