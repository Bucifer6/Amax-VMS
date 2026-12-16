package media

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// simChunk is an hour of one stream's recordings on one disk.
type simChunk struct {
	start time.Time
	bytes float64
}

// simDisk is a disk of the simulation: its size, and each stream's
// recordings on it, oldest first.
type simDisk struct {
	PlanDisk
	size   float64
	chunks map[string][]simChunk
	used   float64
	added  bool
}

func (d *simDisk) free() float64 { return d.size - d.used }

// write adds bytes of path at now to the disk.
func (d *simDisk) write(path string, now time.Time, bytes float64) {
	hour := now.Truncate(time.Hour)
	cs := d.chunks[path]
	if n := len(cs); n > 0 && cs[n-1].start.Equal(hour) {
		cs[n-1].bytes += bytes
	} else {
		cs = append(cs, simChunk{start: hour, bytes: bytes})
	}
	d.chunks[path] = cs
	d.used += bytes
}

// dropOldest deletes path's oldest hour on the disk.
func (d *simDisk) dropOldest(path string) {
	cs := d.chunks[path]
	d.used -= cs[0].bytes
	d.chunks[path] = cs[1:]
}

// retention deletes the hours older than each stream's days.
func (d *simDisk) retention(now time.Time, days map[string]int) {
	for path, cs := range d.chunks {
		cut := now.AddDate(0, 0, -days[path])
		for len(cs) > 0 && !cs[0].start.Add(time.Hour).After(cut) {
			d.dropOldest(path)
			cs = d.chunks[path]
		}
	}
}

// freeUp is the guard: below the reserve, it deletes the hour furthest
// through its stream's retention first, then the oldest, then by path,
// until reserve and margin are free. The newest hour of a stream is kept
// on its home disk. It reports whether it deleted anything.
func (d *simDisk) freeUp(now time.Time, days map[string]int, home map[string]int64) bool {
	if d.free() >= float64(d.Reserve) {
		return false
	}
	deleted := false
	for d.free() < float64(d.Reserve+d.Margin) {
		pick, best := "", -1.0
		for path, cs := range d.chunks {
			if len(cs) == 0 || len(cs) == 1 && home[path] == d.ID {
				continue
			}
			through := now.Sub(cs[0].start).Hours() / 24 / float64(days[path])
			if through > best || through == best && path < pick {
				pick, best = path, through
			}
		}
		if pick == "" {
			break
		}
		d.dropOldest(pick)
		deleted = true
	}
	return deleted
}

// TestPlanSimulation runs the planner for 90 simulated days at one-minute
// steps (section 16.2): Disk 1 of 8 TB from the start, Disk 2 of 4 TB
// added on day 20 and offline for two hours on day 40, and 50 cameras
// (100 streams) that want more than both disks can keep.
func TestPlanSimulation(t *testing.T) {
	if testing.Short() {
		t.Skip("long simulation")
	}
	t.Parallel()
	rng := rand.New(rand.NewSource(7))
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
	day := func(n float64) time.Time { return start.Add(time.Duration(n * 24 * float64(time.Hour))) }
	mk := func(id int64, size float64) *simDisk {
		return &simDisk{PlanDisk: PlanDisk{ID: id, Label: fmt.Sprintf("Disk %d", id), Mode: store.DiskRecord, State: DiskOK,
			SpaceChecked: true, Reserve: 50 * gB, Margin: 10 * gB}, size: size, chunks: map[string][]simChunk{}}
	}
	disks := []*simDisk{mk(1, 8e12), mk(2, 4e12)}
	disks[0].added, disks[0].WritableSince = true, start

	var streams []*PlanStream
	days := map[string]int{}
	retentions := []int{14, 30, 45, 60}
	for cam := int64(1); cam <= 50; cam++ {
		hi := 40_000 + rng.Float64()*120_000
		d := retentions[rng.Intn(len(retentions))]
		for _, role := range []string{"hi", "lo"} {
			r := hi
			if role == "lo" {
				r = hi / 8
			}
			s := &PlanStream{Path: fmt.Sprintf("cam%d_%s", cam, role), Camera: cam, Role: role, Rate: r, Days: d}
			streams = append(streams, s)
			days[s.Path] = d
		}
	}
	slices.SortFunc(streams, func(a, b *PlanStream) int { return strings.Compare(a.Path, b.Path) })
	byPath := map[string]*PlanStream{}
	for _, s := range streams {
		byPath[s.Path] = s
	}
	var buf []PlanStream
	moves := map[string][]time.Time{}
	home := map[string]int64{}
	var waiting map[string]time.Time
	var lastBalance time.Time
	// early: minutes in a row a disk deleted early while another could
	// receive six hours of its smallest stream.
	early := map[int64]int{}
	maxEarly := 0
	var fWorst, shareWorst float64

	for now := start; now.Before(day(90)); now = now.Add(time.Minute) {
		switch {
		case now.Equal(day(20)):
			disks[1].added, disks[1].WritableSince = true, now
		case now.Equal(day(40)):
			disks[1].State, disks[1].WritableSince = DiskOffline, time.Time{}
		case now.Equal(day(40).Add(2 * time.Hour)):
			disks[1].State, disks[1].WritableSince = DiskOK, now
		}
		in := PlanInput{Now: now, Waiting: waiting, Balance: BalanceDue(now, lastBalance)}
		for _, d := range disks {
			if !d.added {
				continue
			}
			pd := d.PlanDisk
			pd.Free, pd.RecBytes = int64(d.free()), int64(d.used)
			in.Disks = append(in.Disks, pd)
		}
		in.Streams = buf[:0]
		for _, s := range streams {
			in.Streams = append(in.Streams, *s)
		}
		buf = in.Streams
		res := Plan(in)
		waiting = res.Waiting
		if res.Balanced {
			lastBalance = now
		}
		for _, m := range res.Moves {
			s := byPath[m.Path]
			s.Home, s.Preferred, s.Since, s.Reason = m.To, m.Preferred, now, m.Reason
			if now.After(start) {
				moves[m.Path] = append(moves[m.Path], now)
			}
		}
		for path, p := range res.Prefer {
			byPath[path].Preferred = p
		}
		load := map[int64]float64{}
		for _, s := range streams {
			home[s.Path] = s.Home
			load[s.Home] += s.Rate
		}

		// A minute of writing, then the guard; retention every 5 minutes.
		for _, d := range disks {
			if !d.added || !d.writable() {
				continue
			}
			for _, s := range streams {
				if s.Home == d.ID {
					d.write(s.Path, now, s.Rate*60)
				}
			}
			if now.Minute()%5 == 0 {
				d.retention(now, days)
			}
			if !d.freeUp(now, days, home) {
				early[d.ID] = 0
				continue
			}
			smallest := math.Inf(1)
			for _, s := range streams {
				if s.Home == d.ID {
					smallest = math.Min(smallest, s.Rate)
				}
			}
			receives := false
			for _, e := range disks {
				if e == d || !e.added || !e.takes() {
					continue
				}
				room := e.free() - float64(e.Reserve+e.Margin)
				full := room <= math.Max(float64(e.Margin), fullSeconds*load[e.ID])
				if !full && room >= math.Max(receiveMargins*float64(e.Margin), receiveSeconds*(load[e.ID]+smallest)) {
					receives = true
				}
			}
			if receives {
				early[d.ID]++
				maxEarly = max(maxEarly, early[d.ID])
			} else {
				early[d.ID] = 0
			}
		}

		if now.Hour() != 12 || now.Minute() != 0 || now.Before(day(60)) {
			continue
		}
		// After day 60, once a day: each disk's demand for its size, which
		// sets the share of retention it keeps in the end (1 ÷ f).
		w := map[int64]float64{}
		for _, s := range streams {
			w[s.Home] += s.Rate * 86400 * float64(s.Days)
		}
		var fs []float64
		for _, d := range disks {
			fs = append(fs, w[d.ID]/(d.free()+d.used-float64(d.Reserve+d.Margin)))
		}
		fWorst = math.Max(fWorst, 1-slices.Min(fs)/slices.Max(fs))
		if now.Before(day(80)) {
			continue
		}
		// After day 80, once the recordings the outage on day 40 moved
		// have aged out (the longest retention, 60 days, times the share
		// kept, about 0.6): each stream's kept share of its retention,
		// from its oldest recording on any disk.
		lo, hi := math.Inf(1), 0.0
		for _, s := range streams {
			oldest := now
			for _, d := range disks {
				if cs := d.chunks[s.Path]; len(cs) > 0 && cs[0].start.Before(oldest) {
					oldest = cs[0].start
				}
			}
			share := math.Min(1, now.Sub(oldest).Hours()/24/float64(s.Days))
			lo, hi = math.Min(lo, share), math.Max(hi, share)
		}
		shareWorst = math.Max(shareWorst, 1-lo/hi)
	}

	for _, s := range streams {
		var after []time.Time
		for _, at := range moves[s.Path] {
			if !at.Before(day(30)) {
				after = append(after, at)
			}
		}
		for i := 0; i+4 < len(after); i++ {
			if after[i+4].Sub(after[i]) < 30*24*time.Hour {
				t.Errorf("%s moved 5 times in 30 days: %v", s.Path, after[i:i+5])
				break
			}
		}
	}
	if fWorst > 0.10 {
		t.Errorf("the disks' demand for their size differs by %.1f%% after day 60, want within 10%%", fWorst*100)
	}
	if shareWorst > 0.10 {
		t.Errorf("kept shares of retention differ by %.1f%% after day 80, want within 10%%", shareWorst*100)
	}
	if maxEarly > 5 {
		t.Errorf("a disk deleted early for %d minutes in a row while another could receive six hours", maxEarly)
	}
	onDisk := map[int64]int{}
	for _, s := range streams {
		onDisk[s.Home]++
	}
	t.Logf("streams per disk at the end: %v; worst differences: demand %.1f%%, kept share %.1f%%; longest early deletion %d min",
		onDisk, fWorst*100, shareWorst*100, maxEarly)
	if onDisk[1] == 0 || onDisk[2] == 0 {
		t.Errorf("streams per disk = %v, want both disks used", onDisk)
	}
}
