package analytics

import (
	"context"
	"image"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ruleSteps feeds a follower a look a second and keeps which rules are
// on, and how many times each started.
type ruleSteps struct {
	f      *follower
	now    time.Time
	on     map[string]bool
	starts map[string]int
}

func newRuleSteps(t *testing.T, a store.Analytics) *ruleSteps {
	return &ruleSteps{f: newRuleFollower(t, a), now: time.Unix(0, 0), on: map[string]bool{}, starts: map[string]int{}}
}

func (s *ruleSteps) step(dets ...Detection) {
	for _, ev := range s.f.feed(dets, nil, s.now) {
		if ev.active && !ev.pulse {
			s.starts[ev.source]++
		}
		s.on[ev.source] = ev.active
	}
	s.now = s.now.Add(time.Second)
}

func unsure(p Detection, score float64) Detection {
	p.Score = score
	return p
}

// Area intrusion with a number of objects and a time: it starts once
// that many have each been in the area that long, and not before.
func TestIntrusionWithCountAndTime(t *testing.T) {
	area := [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}
	s := newRuleSteps(t, store.Analytics{Objects: true, Targets: []string{"person"}, Rules: []store.AnalyticsRule{
		{Name: "Two for 3 s", Type: store.RuleIntrusion, Area: area, Count: 2, Seconds: 3},
		{Name: "One for 2 s", Type: store.RuleIntrusion, Area: area, Seconds: 2},
		{Name: "At once", Type: store.RuleIntrusion, Area: area},
	}})
	a, b := person(0.1, 0.5), person(0.3, 0.8)
	s.step(a) // a enters at 0 s
	if !s.on["At once"] || s.on["One for 2 s"] || s.on["Two for 3 s"] {
		t.Fatalf("on entering: %v", s.on)
	}
	s.step(a)
	if s.on["One for 2 s"] {
		t.Fatalf("one for 2 s after 1 s: %v", s.on)
	}
	s.step(a, b) // b enters at 2 s
	if !s.on["One for 2 s"] || s.on["Two for 3 s"] {
		t.Fatalf("after 2 s: %v", s.on)
	}
	for range 2 {
		s.step(a, b)
	}
	if s.on["Two for 3 s"] {
		t.Fatalf("two for 3 s with b in for 2 s: %v", s.on)
	}
	s.step(a, b) // b in for 3 s
	if !s.on["Two for 3 s"] {
		t.Fatalf("two in for 3 s: %v", s.on)
	}
	// One leaves: two at once no longer holds, and it ends.
	for range offAfter {
		s.step(a)
	}
	if s.on["Two for 3 s"] || !s.on["One for 2 s"] {
		t.Fatalf("after one left: %v", s.on)
	}
	// Leaving the area resets an object's time.
	s.step(person(0.8, 0.5))
	s.step(a)
	s.step(a, b)
	s.step(a, b)
	if s.on["Two for 3 s"] {
		t.Fatalf("time not reset on leaving: %v", s.on)
	}
}

// A timeout ends the event; the next starts only once the area clears.
func TestRuleTimeout(t *testing.T) {
	s := newRuleSteps(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{
		{Name: "Yard", Type: store.RuleIntrusion, TimeoutSeconds: 10},
		{Name: "Held", Type: store.RuleIntrusion},
	}})
	p := person(0.3, 0.5)
	for range 10 {
		s.step(p)
	}
	if !s.on["Yard"] {
		t.Fatalf("not on after 9 s: %v", s.on)
	}
	s.step(p) // 10 s
	if s.on["Yard"] || !s.on["Held"] {
		t.Fatalf("timeout did not end it, or ended the other: %v", s.on)
	}
	if !s.f.busy(1) || s.f.idle() {
		t.Error("follower stops looking while it waits for the area to clear")
	}
	for range 30 {
		s.step(p)
	}
	if s.on["Yard"] || s.starts["Yard"] != 1 {
		t.Fatalf("started again while the area stayed busy: on %v, starts %v", s.on, s.starts)
	}
	// A short gap is not the area clearing.
	s.step()
	s.step(p)
	if s.starts["Yard"] != 1 {
		t.Fatalf("a one-look gap restarted it: %v", s.starts)
	}
	for range offAfter {
		s.step()
	}
	if s.on["Held"] || !s.f.idle() {
		t.Fatalf("not over once clear: %v idle %t", s.on, s.f.idle())
	}
	s.step(p)
	if !s.on["Yard"] || s.starts["Yard"] != 2 {
		t.Fatalf("no new event after the area cleared: on %v, starts %v", s.on, s.starts)
	}
	// Ends after the timeout even while it is already ending.
	for range 8 {
		s.step(p)
	}
	s.step()
	if !s.on["Yard"] {
		t.Fatalf("ended early: %v", s.on)
	}
	s.step() // 10 s since it started, 2 empty looks
	if s.on["Yard"] {
		t.Fatalf("timeout did not end it during the gap: %v", s.on)
	}
}

// The timeout counts for a left object, and a bag left there doesn't
// start it again.
func TestLeftObjectTimeout(t *testing.T) {
	s := newRuleSteps(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Name: "Bag", Type: store.RuleLeft, Seconds: 2, TimeoutSeconds: 10}}})
	bagAt := Detection{Class: "backpack", Score: 0.8, Box: [4]float64{0.5, 0.7, 0.54, 0.76}}
	for range 30 {
		s.step(bagAt)
	}
	if s.on["Bag"] || s.starts["Bag"] != 1 {
		t.Fatalf("bag: on %v starts %v", s.on, s.starts)
	}
	if s.f.busy(1) || !s.f.busy(5) {
		t.Error("a bag that stays should be looked at every few pictures only")
	}
}

// Rules that are off raise nothing; a camera with only rules that are
// off has no follower.
func TestOffRulesRaiseNothing(t *testing.T) {
	s := newRuleSteps(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{
		{Name: "Off", Type: store.RuleIntrusion, Off: true},
		{Name: "Line off", Type: store.RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, Off: true},
		{Name: "On", Type: store.RuleIntrusion},
	}})
	for _, y := range []float64{0.4, 0.45, 0.55, 0.6} {
		s.step(person(0.5, y))
	}
	if s.on["Off"] || s.on["Line off"] || !s.on["On"] {
		t.Fatalf("events %v", s.on)
	}
	if active := s.f.active(); len(active) != 1 || active[0].source != "On" {
		t.Errorf("active %+v", active)
	}
	a := store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Type: store.RuleIntrusion, Off: true}}}
	if f := newRuleFollower(t, a); f != nil {
		t.Error("a follower for rules that are all off")
	}
}

// Each rule applies its own floor, or the camera's; the follower gets
// finds down to the lowest any rule that is on asks for.
func TestRuleFloors(t *testing.T) {
	s := newRuleSteps(t, store.Analytics{Objects: true, DetectSensitivity: 5, Rules: []store.AnalyticsRule{
		{Name: "Camera's", Type: store.RuleIntrusion},
		{Name: "Keen", Type: store.RuleIntrusion, Sensitivity: 10},
		{Name: "Strict", Type: store.RuleIntrusion, Sensitivity: 1},
	}})
	s.step(unsure(person(0.3, 0.5), 0.35))
	if s.on["Camera's"] || !s.on["Keen"] || s.on["Strict"] {
		t.Fatalf("at 0.35: %v", s.on)
	}
	s.step(unsure(person(0.3, 0.5), 0.5))
	if !s.on["Camera's"] || s.on["Strict"] {
		t.Fatalf("at 0.5: %v", s.on)
	}
	s.step(unsure(person(0.3, 0.5), 0.75))
	if !s.on["Strict"] {
		t.Fatalf("at 0.75: %v", s.on)
	}
	// Finds below a rule's floor are not that rule's: they don't keep
	// its object found, so it ends as if the object had gone, while the
	// rules that are keen enough stay on.
	for range offAfter {
		s.step(unsure(person(0.3, 0.5), 0.4))
	}
	if s.on["Strict"] || s.on["Camera's"] || !s.on["Keen"] {
		t.Fatalf("after %d looks at 0.4: %v", offAfter, s.on)
	}

	a := store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Type: store.RuleIntrusion, Sensitivity: 10}, {Type: store.RuleIntrusion, Sensitivity: 1}}}
	if got := RulesFloor(&a); got != store.LowestDetectFloor {
		t.Errorf("rules floor %v, want %v", got, store.LowestDetectFloor)
	}
	a.Rules[0].Off = true
	if got := RulesFloor(&a); got != store.DefaultDetectFloor {
		t.Errorf("rules floor with the keen rule off %v, want the camera's", got)
	}
	a.Rules = nil
	a.DetectSensitivity = 9
	if got := RulesFloor(&a); got != store.DetectFloor(9) {
		t.Errorf("no rules: %v", got)
	}
}

// A rule with its own sensitivity doesn't change the others: a person
// found only sure enough for a keen rule is not by a bag for a left
// object rule at the camera's floor, and doesn't keep its objects found.
func TestKeenRuleLeavesOthersAlone(t *testing.T) {
	bagAt := Detection{Class: "backpack", Score: 0.8, Box: [4]float64{0.5, 0.7, 0.54, 0.76}}
	unsurePerson := unsure(person(0.56, 0.76), 0.35)
	bagRule := store.AnalyticsRule{Name: "Bag", Type: store.RuleLeft, Seconds: 5}
	keen := store.AnalyticsRule{Name: "Keen", Type: store.RuleIntrusion, Sensitivity: 10, Area: [][2]float64{{0, 0}, {0.2, 0}, {0.2, 0.2}, {0, 0.2}}}
	run := func(rules ...store.AnalyticsRule) map[string]bool {
		t.Helper()
		a := store.Analytics{Objects: true, DetectSensitivity: 5, Rules: rules}
		s := newRuleSteps(t, a)
		for range 30 {
			// As objects.feed passes them on: down to the lowest floor.
			s.step(AboveFloor([]Detection{bagAt, unsurePerson}, RulesFloor(&a))...)
		}
		return s.on
	}
	if on := run(bagRule); !on["Bag"] {
		t.Fatalf("left object alone: %v", on)
	}
	if on := run(bagRule, keen); !on["Bag"] {
		t.Fatalf("adding a keen rule stops the left object rule: %v", on)
	}
	// A left object rule as keen as the person sees them by the bag.
	keenBag := bagRule
	keenBag.Name, keenBag.Sensitivity = "Keen bag", 10
	if on := run(bagRule, keenBag); !on["Bag"] || on["Keen bag"] {
		t.Fatalf("each left object rule with its own floor: %v", on)
	}

	// An area rule at the camera's floor: its object ends once found
	// only below that floor, whether or not a keen rule is there.
	area := store.AnalyticsRule{Name: "Yard", Type: store.RuleIntrusion}
	for _, rules := range [][]store.AnalyticsRule{{area}, {area, keen}} {
		a := store.Analytics{Objects: true, DetectSensitivity: 5, Rules: rules}
		s := newRuleSteps(t, a)
		s.step(person(0.5, 0.5))
		for range offAfter {
			s.step(AboveFloor([]Detection{unsure(person(0.5, 0.5), 0.35)}, RulesFloor(&a))...)
		}
		if s.on["Yard"] {
			t.Errorf("with %d rules, unsure finds keep the area rule on", len(rules))
		}
	}
}

// A stricter left object rule, or a stricter camera, needs to be surer
// of the bag, not of its owner: a person by the bag found as sure as the
// default sensitivity asks still counts, so a stricter floor never
// raises more left objects. A person found less sure than that does not.
func TestStrictBagRuleSeesTheOwner(t *testing.T) {
	bagAt := Detection{Class: "backpack", Score: 0.8, Box: [4]float64{0.5, 0.7, 0.54, 0.76}}
	owner := unsure(person(0.56, 0.76), 0.6)
	run := func(camera int, rule store.AnalyticsRule, dets ...Detection) map[string]bool {
		t.Helper()
		a := store.Analytics{Objects: true, DetectSensitivity: camera, Rules: []store.AnalyticsRule{rule}}
		s := newRuleSteps(t, a)
		for range 30 {
			// As objects.feed passes them on: down to the lowest floor.
			s.step(AboveFloor(dets, RulesFloor(&a))...)
		}
		return s.on
	}
	bagRule := store.AnalyticsRule{Name: "Bag", Type: store.RuleLeft, Seconds: 5}
	strict := bagRule
	strict.Sensitivity = 1
	for _, c := range []struct {
		name   string
		camera int
		rule   store.AnalyticsRule
	}{
		{"the camera's default", 0, bagRule},
		{"rule sensitivity 1", 0, strict},
		{"camera sensitivity 1", 1, bagRule},
	} {
		if on := run(c.camera, c.rule, bagAt, owner); on["Bag"] {
			t.Errorf("%s: bag with its owner beside it raised left object", c.name)
		}
		if on := run(c.camera, c.rule, bagAt, unsure(owner, 0.4)); !on["Bag"] {
			t.Errorf("%s: a person found less sure than the default counts as its owner", c.name)
		}
	}
	// The bag itself must be as sure as the rule asks.
	if on := run(0, strict, unsure(bagAt, 0.6)); on["Bag"] {
		t.Error("a bag less sure than the strict rule asks raised left object")
	}
}

// The camera's floor still applies to its own events, the search and
// live outlines, while rules get the less sure finds they ask for.
func TestObjectsFeedSplitsByFloor(t *testing.T) {
	sure := person(0.3, 0.5)
	weak := unsure(person(0.7, 0.5), 0.35)
	a := &store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Type: store.RuleIntrusion, Sensitivity: 10}}}
	o := newObjects(a, sameDetector{[]Detection{sure, weak}})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	_, dets, forRules := o.feed(context.Background(), img, log, 1)
	if len(dets) != 1 || dets[0].Score != sure.Score || len(forRules) != 2 {
		t.Fatalf("camera's %v, rules' %v", dets, forRules)
	}
	// With no rule asking for less, both are the camera's.
	o = newObjects(&store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Type: store.RuleIntrusion, Sensitivity: 10, Off: true}}}, sameDetector{[]Detection{sure, weak}})
	_, dets, forRules = o.feed(context.Background(), img, log, 1)
	if len(dets) != 1 || len(forRules) != 1 {
		t.Fatalf("camera's %v, rules' %v", dets, forRules)
	}
}
