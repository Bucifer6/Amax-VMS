package analytics

import (
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The enhanced analytics: rules that follow each person, vehicle or site
// class from picture to picture, and raise an alarm when one crosses a
// line, enters an area, stays too long, when too many gather, or when a
// bag or case is left alone.

// bagClasses are the detector classes a left object can be.
var bagClasses = []string{"backpack", "handbag", "suitcase"}

// ruleEvent is an alarm change a rule raises.
type ruleEvent struct {
	kind, source  string
	active, pulse bool
}

// follower runs a camera's analytics rules.
type follower struct {
	rules   []store.AnalyticsRule
	targets []string
	// groups follow the objects for the rules that share a floor, each
	// from only what was found sure enough for them. So a rule with its
	// own sensitivity can't change how the others follow an object, or
	// whether a person is by a bag. group is, per rule, its group.
	groups []*ruleGroup
	group  []int
	// on and off are, per rule, whether its alarm is on and how many
	// looks in a row found it over.
	on  []bool
	off []int
	// since is, per rule, when its alarm came on; ended is true once its
	// timeout ended it, until what it watches for stops.
	since []time.Time
	ended []bool
	// colours is true when a rule filters on colour.
	colours bool
}

// ruleGroup follows the objects found at or above one floor.
type ruleGroup struct {
	floor float64
	// ownerFloor is how sure a person must be to count as by a bag: the
	// group's floor, or the default floor when that is stricter. A
	// stricter floor asks to be surer of the bag, not of its owner,
	// so it never raises more left objects (ownerFloor).
	ownerFloor float64
	tracks     []*ftrack
	bags       []*bag
}

// ownerFloor is how sure a person must be to count as by a bag for a
// rule at floor.
func ownerFloor(floor float64) float64 { return min(floor, store.DefaultDetectFloor) }

// ftrack is one object followed for the rules.
type ftrack struct {
	key        string // kind, or the class of a site class
	kind       string
	class      string
	custom     bool
	box        [4]float64
	foot, prev [2]float64
	moved      bool // prev is the foot in the previous look
	last       time.Time
	misses     int
	colours    []string
	entered    map[int]time.Time // when it entered each rule's area
}

type bag struct {
	box    [4]float64
	last   time.Time
	misses int
	alone  time.Time // since when no person is by it; zero while one is
}

// offAfter is how many looks in a row without what a rule watches for
// end its alarm.
const offAfter = 3

// newFollower follows the objects for a camera's rules that are on; nil
// when none is.
func newFollower(a *store.Analytics) *follower {
	if a == nil {
		return nil
	}
	f := &follower{targets: a.Targets}
	for _, r := range a.Rules {
		if r.Off {
			continue
		}
		f.rules = append(f.rules, r)
		floor := r.Floor(a.Floor())
		g := slices.IndexFunc(f.groups, func(g *ruleGroup) bool { return g.floor == floor })
		if g < 0 {
			g = len(f.groups)
			f.groups = append(f.groups, &ruleGroup{floor: floor, ownerFloor: ownerFloor(floor)})
		}
		f.group = append(f.group, g)
		if r.Colour != "" {
			f.colours = true
		}
	}
	if len(f.rules) == 0 {
		return nil
	}
	n := len(f.rules)
	f.on, f.off, f.since, f.ended = make([]bool, n), make([]int, n), make([]time.Time, n), make([]bool, n)
	return f
}

// RulesFloor is the lowest confidence any of the camera's rules that are
// on asks for, with the people a left object rule counts as by a bag
// (ownerFloor); the camera's own floor when none asks for less. The
// follower needs what the detector finds down to this.
func RulesFloor(a *store.Analytics) float64 {
	floor := a.Floor()
	for _, r := range a.Rules {
		switch {
		case r.Off:
		case r.Type == store.RuleLeft:
			floor = min(floor, ownerFloor(r.Floor(a.Floor())))
		default:
			floor = min(floor, r.Floor(a.Floor()))
		}
	}
	return floor
}

// busy reports whether the follower wants pictures looked at even with
// nothing moving: while it follows something or an alarm is on. A bag
// standing alone only needs a look every few pictures.
func (f *follower) busy(tick int) bool {
	if f == nil {
		return false
	}
	if f.following() || slices.Contains(f.on, true) {
		return true
	}
	// A rule its timeout ended looks until what it watches for stops,
	// so the next one starts an event; a bag only every few pictures.
	for i, e := range f.ended {
		if e && f.rules[i].Type != store.RuleLeft {
			return true
		}
	}
	return (f.hasBags() || slices.Contains(f.ended, true)) && tick%5 == 0
}

// idle reports whether the follower follows nothing; nil is idle.
func (f *follower) idle() bool {
	return f == nil || (!f.following() && !f.hasBags() && !slices.Contains(f.on, true) && !slices.Contains(f.ended, true))
}

// following reports whether any group follows an object.
func (f *follower) following() bool {
	return slices.ContainsFunc(f.groups, func(g *ruleGroup) bool { return len(g.tracks) > 0 })
}

// hasBags reports whether any group watches a bag or case.
func (f *follower) hasBags() bool {
	return slices.ContainsFunc(f.groups, func(g *ruleGroup) bool { return len(g.bags) > 0 })
}

// active lists the alarms on, to end them when the analytics stop.
func (f *follower) active() []ruleEvent {
	if f == nil {
		return nil
	}
	var out []ruleEvent
	for i, on := range f.on {
		if on {
			out = append(out, ruleEvent{kind: f.rules[i].Type, source: f.rules[i].Name})
		}
	}
	return out
}

func footOf(box [4]float64) [2]float64 { return [2]float64{(box[0] + box[2]) / 2, box[3]} }

// feed takes one look's detections and returns the alarm changes.
func (f *follower) feed(dets []Detection, img image.Image, now time.Time) []ruleEvent {
	if f == nil {
		return nil
	}
	for _, g := range f.groups {
		var mains, bags, people []Detection
		for _, d := range AboveFloor(dets, g.ownerFloor) {
			sure := d.Score >= g.floor
			switch {
			case d.Kind != "" || d.Custom:
				if sure {
					mains = append(mains, d)
				}
				if d.Kind == "person" {
					people = append(people, d)
				}
			case slices.Contains(bagClasses, d.Class) && sure:
				bags = append(bags, d)
			}
		}
		g.follow(mains, img, now, f.colours)
		g.watchBags(bags, people, now)
	}
	var out []ruleEvent
	for i, r := range f.rules {
		if r.Type == store.RuleLine {
			for _, t := range f.groups[f.group[i]].tracks {
				if t.misses == 0 && t.moved && f.wants(r, t) && crosses(r, t.prev, t.foot) {
					out = append(out, ruleEvent{kind: r.Type, source: r.Name, active: true, pulse: true})
				}
			}
			continue
		}
		is := f.holds(i, r, now)
		if to := r.Timeout(); f.on[i] && to > 0 && now.Sub(f.since[i]) >= to {
			// The timeout ends the event; the next starts only once
			// what the rule watches for has stopped.
			f.on[i], f.ended[i] = false, true
			out = append(out, ruleEvent{kind: r.Type, source: r.Name})
		}
		switch {
		case f.ended[i]:
			if is {
				f.off[i] = 0
			} else if f.off[i]++; f.off[i] >= offAfter {
				f.ended[i], f.off[i] = false, 0
			}
		case is:
			f.off[i] = 0
			if !f.on[i] {
				f.on[i], f.since[i] = true, now
				out = append(out, ruleEvent{kind: r.Type, source: r.Name, active: true})
			}
		case f.on[i]:
			if f.off[i]++; f.off[i] >= offAfter {
				f.on[i] = false
				out = append(out, ruleEvent{kind: r.Type, source: r.Name})
			}
		}
	}
	return out
}

// holds reports whether what rule i watches for is happening now.
func (f *follower) holds(i int, r store.AnalyticsRule, now time.Time) bool {
	g := f.groups[f.group[i]]
	switch r.Type {
	case store.RuleLeft:
		for _, b := range g.bags {
			p := footOf(b.box)
			if b.misses == 0 && !b.alone.IsZero() && now.Sub(b.alone) >= r.Wait() && r.InArea(p[0], p[1]) {
				return true
			}
		}
		return false
	}
	// need objects must each have been in the area for wait.
	need, wait := 1, time.Duration(0)
	switch r.Type {
	case store.RuleIntrusion:
		need, wait = r.Objects(), r.Dwell()
	case store.RuleLoitering:
		wait = r.Wait()
	case store.RuleCrowd:
		need = r.Crowd()
	}
	n := 0
	for _, t := range g.tracks {
		in := t.misses == 0 && f.wants(r, t) && r.InArea(t.foot[0], t.foot[1])
		if !in {
			if t.misses == 0 {
				delete(t.entered, i)
			}
			continue
		}
		if _, ok := t.entered[i]; !ok {
			t.entered[i] = now
		}
		if now.Sub(t.entered[i]) >= wait {
			n++
		}
	}
	return n >= need
}

// wants reports whether a rule applies to an object: its targets (or the
// camera's) and colour.
func (f *follower) wants(r store.AnalyticsRule, t *ftrack) bool {
	targets := r.Targets
	if len(targets) == 0 {
		targets = f.targets
	}
	if !store.Wants(targets, t.kind, t.class, t.custom) {
		return false
	}
	return r.Colour == "" || slices.Contains(t.colours, r.Colour)
}

// follow matches detections to the objects followed, nearest first.
func (g *ruleGroup) follow(dets []Detection, img image.Image, now time.Time, colours bool) {
	type pair struct {
		ti, di int
		score  float64
	}
	keyOf := func(d Detection) string {
		if d.Custom {
			return "site:" + strings.ToLower(d.Class)
		}
		return d.Kind
	}
	var pairs []pair
	for ti, t := range g.tracks {
		for di, d := range dets {
			if keyOf(d) != t.key {
				continue
			}
			if s := closeness(t.box, d.Box); s > 0 {
				pairs = append(pairs, pair{ti, di, s})
			}
		}
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	usedT := make([]bool, len(g.tracks))
	usedD := make([]bool, len(dets))
	for _, p := range pairs {
		if usedT[p.ti] || usedD[p.di] {
			continue
		}
		usedT[p.ti], usedD[p.di] = true, true
		t, d := g.tracks[p.ti], dets[p.di]
		t.prev, t.moved = t.foot, t.misses == 0
		t.box, t.foot, t.last, t.misses = d.Box, footOf(d.Box), now, 0
		if d.Kind == "vehicle" {
			t.class = d.Class // the latest guess of the kind of vehicle
		}
		colour(t, img, colours)
	}
	keep := g.tracks[:0]
	for ti, t := range g.tracks {
		if !usedT[ti] {
			t.misses++
			t.moved = false
		}
		if t.misses < offAfter && now.Sub(t.last) <= 15*time.Second {
			keep = append(keep, t)
		}
	}
	g.tracks = keep
	for di, d := range dets {
		if usedD[di] {
			continue
		}
		t := &ftrack{key: keyOf(d), kind: d.Kind, class: d.Class, custom: d.Custom, box: d.Box, foot: footOf(d.Box), last: now, entered: map[int]time.Time{}}
		colour(t, img, colours)
		g.tracks = append(g.tracks, t)
	}
}

// colour names an object's colours once, when a rule filters on them.
func colour(t *ftrack, img image.Image, colours bool) {
	if !colours || len(t.colours) > 0 || img == nil {
		return
	}
	b := img.Bounds()
	px := func(v float64, n, o int) int { return o + int(math.Round(v*float64(n))) }
	box := image.Rect(px(t.box[0], b.Dx(), b.Min.X), px(t.box[1], b.Dy(), b.Min.Y), px(t.box[2], b.Dx(), b.Min.X), px(t.box[3], b.Dy(), b.Min.Y))
	if box.Dx() < 8 || box.Dy() < 8 {
		return // too small to tell; try again when nearer
	}
	if t.kind == "person" {
		t.colours = []string{
			dominantColour(img, box, [4]float64{0.25, 0.18, 0.75, 0.5}),
			dominantColour(img, box, [4]float64{0.3, 0.55, 0.7, 0.88}),
		}
		return
	}
	t.colours = []string{dominantColour(img, box, [4]float64{0.15, 0.25, 0.85, 0.75})}
}

// watchBags follows bags and cases that stay put, and since when no
// person has been by each.
func (g *ruleGroup) watchBags(dets, people []Detection, now time.Time) {
	used := make([]bool, len(dets))
	for _, b := range g.bags {
		best, bi := 0.3, -1
		for di, d := range dets {
			if v := iou(b.box, d.Box); !used[di] && v > best {
				best, bi = v, di
			}
		}
		if bi < 0 {
			b.misses++
			continue
		}
		used[bi] = true
		b.misses, b.last = 0, now
	}
	keep := g.bags[:0]
	for _, b := range g.bags {
		if b.misses < 5 {
			keep = append(keep, b)
		}
	}
	g.bags = keep
	for di, d := range dets {
		if !used[di] && len(g.bags) < 50 {
			g.bags = append(g.bags, &bag{box: d.Box, last: now})
		}
	}
	for _, b := range g.bags {
		if b.misses > 0 {
			continue
		}
		near := false
		w, h := b.box[2]-b.box[0], b.box[3]-b.box[1]
		around := [4]float64{b.box[0] - 2*w, b.box[1] - h, b.box[2] + 2*w, b.box[3] + h}
		for _, p := range people {
			if iou(around, p.Box) > 0 || overlapsBox(around, p.Box) {
				near = true
				break
			}
		}
		switch {
		case near:
			b.alone = time.Time{}
		case b.alone.IsZero():
			b.alone = now
		}
	}
}

func overlapsBox(a, b [4]float64) bool {
	return a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3]
}

// side says which side of the line from a to b the point p is on: above
// 0 to the right of the direction from a to b (as the picture shows it,
// y down), below 0 to the left.
func side(a, b, p [2]float64) float64 {
	return (b[0]-a[0])*(p[1]-a[1]) - (b[1]-a[1])*(p[0]-a[0])
}

// crosses reports whether moving from p to q crosses the rule's line in
// a direction it counts.
func crosses(r store.AnalyticsRule, p, q [2]float64) bool {
	a, b := r.Line[0], r.Line[1]
	s0, s1 := side(a, b, p), side(a, b, q)
	if s0 == 0 || s1 == 0 || (s0 > 0) == (s1 > 0) {
		return false
	}
	// The move must pass between the line's ends, not beyond them.
	t0, t1 := side(p, q, a), side(p, q, b)
	if (t0 > 0) == (t1 > 0) {
		return false
	}
	switch r.Direction {
	case "forward":
		return s0 < 0 && s1 > 0
	case "back":
		return s0 > 0 && s1 < 0
	}
	return true
}
