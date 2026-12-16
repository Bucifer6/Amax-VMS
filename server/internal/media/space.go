package media

import (
	"context"
	"slices"
	"time"
)

// Shared space at run time (section 4.5 of
// docs/product/recording-disks-design.md): two disks whose free space
// stays the same while it moves are folders on one volume.
const (
	// spaceSame: free space within this of each other is the same.
	spaceSame = 64 << 20
	// spaceMoved: the free space must have changed by more than this over
	// the samples, so that two idle disks with equal free space are not
	// taken for one.
	spaceMoved = 1 << 30
	// spaceScans samples in a row decide.
	spaceScans = 3
)

// spaceEvery is the time between samples of the disks' free space, as
// often as each disk is scanned.
var spaceEvery = scanEvery

// spaceGroups finds the disks that share their free space, from the last
// samples of each connected disk's free space (oldest first): two disks
// whose free space is within 64 MiB at each of the last three samples,
// while it changed by more than 1 GiB over them. It returns, for each disk
// in a group, the group's id: its lowest member's.
func spaceGroups(samples []map[int64]uint64) map[int64]int64 {
	if len(samples) < spaceScans {
		return nil
	}
	last := samples[len(samples)-spaceScans:]
	var ids []int64
	for id := range last[0] {
		in := true
		for _, s := range last[1:] {
			if _, ok := s[id]; !ok {
				in = false
			}
		}
		if in {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	parent := map[int64]int64{}
	var find func(int64) int64
	find = func(id int64) int64 {
		p, ok := parent[id]
		if !ok || p == id {
			return id
		}
		r := find(p)
		parent[id] = r
		return r
	}
	diff := func(a, b uint64) uint64 {
		if a > b {
			return a - b
		}
		return b - a
	}
	for i, a := range ids {
		for _, b := range ids[i+1:] {
			same := true
			for _, s := range last {
				if diff(s[a], s[b]) > spaceSame {
					same = false
				}
			}
			if !same || diff(last[0][a], last[len(last)-1][a]) <= spaceMoved {
				continue
			}
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[max(ra, rb)] = min(ra, rb)
			}
		}
	}
	byRoot := map[int64][]int64{}
	for _, id := range ids {
		r := find(id)
		byRoot[r] = append(byRoot[r], id)
	}
	out := map[int64]int64{}
	for r, members := range byRoot {
		if len(members) > 1 {
			for _, id := range members {
				out[id] = r
			}
		}
	}
	return out
}

// sampleSpace takes a sample of every connected disk's free space, from
// its last probe (all disks are probed in one round), every spaceEvery,
// and groups the disks that share their space (SetDiskSpaceGroup). A
// group that lost its other members, which an admin removed, ends.
func (d *Disks) sampleSpace(ctx context.Context, now time.Time) {
	d.mu.Lock()
	if !d.plan.sampledAt.IsZero() && now.Sub(d.plan.sampledAt) < spaceEvery {
		d.mu.Unlock()
		return
	}
	d.plan.sampledAt = now
	sample := map[int64]uint64{}
	in := d.inUseRowLocked()
	for _, r := range d.rows {
		// A retired disk (build step 6: an old folder recorded into before
		// -recordings changed, often on the same disk as the folder in
		// use) is left out: nothing records onto it, and until disks can
		// be removed (step 7) the warning could never be cleared.
		if retired := (in == nil || in.ID != r.ID) && known(r); retired {
			continue
		}
		if w := d.watch[r.ID]; w != nil && w.spaceKnown && w.state != "" && !bad(w.state) {
			sample[r.ID] = w.space.Free
		}
	}
	d.plan.samples = append(d.plan.samples, sample)
	if len(d.plan.samples) > spaceScans {
		d.plan.samples = d.plan.samples[len(d.plan.samples)-spaceScans:]
	}
	found := spaceGroups(d.plan.samples)
	type change struct {
		id    int64
		group *int64
	}
	var changes []change
	members := map[int64]int{}
	for _, r := range d.rows {
		if r.SpaceGroup != nil {
			members[*r.SpaceGroup]++
		}
	}
	for _, r := range d.rows {
		g, ok := found[r.ID]
		switch {
		case ok && (r.SpaceGroup == nil || *r.SpaceGroup > g):
			changes = append(changes, change{r.ID, &g})
			d.log.Warn("two recording disks share their free space: they are folders on one disk, so the server treats them as one",
				"disk", r.Label, "dir", r.Path, "group", g)
		case !ok && r.SpaceGroup != nil && members[*r.SpaceGroup] < 2:
			// The others of its group left the list.
			changes = append(changes, change{r.ID, nil})
		}
	}
	d.mu.Unlock()
	for _, c := range changes {
		if err := d.db.SetDiskSpaceGroup(ctx, c.id, c.group); err != nil && ctx.Err() == nil {
			d.log.Warn("cannot note that recording disks share their space", "disk", c.id, "err", err)
		}
	}
	if len(changes) > 0 {
		if err := d.reload(ctx); err != nil && ctx.Err() == nil {
			d.log.Warn("cannot read the recording disks", "err", err)
		}
	}
}
