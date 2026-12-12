package analytics

import (
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func person(x, y float64) Detection {
	return Detection{Kind: "person", Class: "person", Score: 0.9, Box: [4]float64{x - 0.03, y - 0.15, x + 0.03, y}}
}

func car(x, y float64) Detection {
	return Detection{Kind: "vehicle", Class: "car", Score: 0.9, Box: [4]float64{x - 0.08, y - 0.08, x + 0.08, y}}
}

func newRuleFollower(t *testing.T, a store.Analytics) *follower {
	t.Helper()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	return newFollower(&a)
}

func TestLineCrossingDirection(t *testing.T) {
	// A line across the middle, from left to right: forward is downwards.
	f := newRuleFollower(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{
		{Name: "Down", Type: store.RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, Direction: "forward"},
		{Name: "Any", Type: store.RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}},
		{Name: "Cars", Type: store.RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, Targets: []string{"car"}},
	}})
	now := time.Unix(0, 0)
	var got []string
	for _, y := range []float64{0.40, 0.45, 0.52, 0.58, 0.52, 0.46} {
		for _, ev := range f.feed([]Detection{person(0.5, y)}, nil, now) {
			if !ev.pulse || ev.kind != store.RuleLine {
				t.Fatalf("event %+v", ev)
			}
			got = append(got, ev.source)
		}
		now = now.Add(time.Second)
	}
	want := []string{"Down", "Any", "Any"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("crossings %v, want %v", got, want)
	}
	// Beyond the line's end does not count.
	g := newRuleFollower(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Type: store.RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.4, 0.5}}}}})
	for _, y := range []float64{0.45, 0.55} {
		if evs := g.feed([]Detection{person(0.7, y)}, nil, now); len(evs) > 0 {
			t.Fatalf("crossed beyond the end: %+v", evs)
		}
	}
}

func TestIntrusionLoiteringCrowd(t *testing.T) {
	area := [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}
	f := newRuleFollower(t, store.Analytics{Objects: true, Targets: []string{"person"}, Rules: []store.AnalyticsRule{
		{Name: "Yard", Type: store.RuleIntrusion, Area: area},
		{Name: "Hang", Type: store.RuleLoitering, Area: area, Seconds: 5},
		{Name: "Busy", Type: store.RuleCrowd, Area: area, Count: 2},
	}})
	now := time.Unix(0, 0)
	on := map[string]bool{}
	step := func(dets ...Detection) {
		for _, ev := range f.feed(dets, nil, now) {
			on[ev.source] = ev.active
		}
		now = now.Add(time.Second)
	}
	step(person(0.8, 0.5), car(0.2, 0.5)) // outside; a car is not a target
	if on["Yard"] {
		t.Fatal("intrusion from outside the area or a car")
	}
	step(person(0.45, 0.5))
	if !on["Yard"] || on["Hang"] || on["Busy"] {
		t.Fatalf("after entering: %v", on)
	}
	for range 5 {
		step(person(0.44, 0.5))
	}
	if !on["Hang"] {
		t.Fatalf("no loitering after 5 s: %v", on)
	}
	step(person(0.44, 0.5), person(0.2, 0.8))
	if !on["Busy"] {
		t.Fatalf("no crowd with two: %v", on)
	}
	for range offAfter {
		step()
	}
	if on["Yard"] || on["Hang"] || on["Busy"] {
		t.Fatalf("still on after everyone left: %v", on)
	}
	if !f.idle() {
		t.Error("not idle after everyone left")
	}
}

func TestLeftObject(t *testing.T) {
	f := newRuleFollower(t, store.Analytics{Objects: true, Rules: []store.AnalyticsRule{{Name: "Bag", Type: store.RuleLeft, Seconds: 10}}})
	bagAt := Detection{Class: "backpack", Score: 0.8, Box: [4]float64{0.5, 0.7, 0.54, 0.76}}
	now := time.Unix(0, 0)
	on := false
	step := func(dets ...Detection) {
		for _, ev := range f.feed(dets, nil, now) {
			on = ev.active
		}
		now = now.Add(time.Second)
	}
	for range 5 {
		step(bagAt, person(0.52, 0.78)) // carried
	}
	for range 9 {
		step(bagAt)
	}
	if on {
		t.Fatal("left too soon")
	}
	step(bagAt)
	step(bagAt)
	if !on {
		t.Fatal("bag left alone 10 s is not reported")
	}
	if !f.busy(1) && !f.busy(5) {
		t.Error("follower does not want to keep looking at the bag")
	}
}

func TestColourFilterAndTargets(t *testing.T) {
	if !store.Wants(nil, "person", "person", false) || store.Wants([]string{"vehicle"}, "person", "person", false) {
		t.Error("default or vehicle-only targets")
	}
	if !store.Wants([]string{"truck"}, "vehicle", "truck", false) || store.Wants([]string{"truck"}, "vehicle", "car", false) {
		t.Error("kind of vehicle")
	}
	if !store.Wants([]string{"site"}, "", "forklift", true) || !store.Wants([]string{"forklift"}, "", "Forklift", true) || store.Wants([]string{"person"}, "", "forklift", true) {
		t.Error("site classes")
	}
	a := store.Analytics{Rules: []store.AnalyticsRule{{Type: store.RuleIntrusion, Colour: "mauve"}}}
	if a.Validate() == nil {
		t.Error("unknown colour accepted")
	}
	a = store.Analytics{Rules: []store.AnalyticsRule{{Type: store.RuleLine}}}
	if a.Validate() == nil {
		t.Error("line with no length accepted")
	}
	a = store.Analytics{Targets: []string{" Person ", "person", "Car"}, Rules: []store.AnalyticsRule{{Type: store.RuleCrowd}}}
	if err := a.Validate(); err != nil || len(a.Targets) != 2 || a.Targets[1] != "car" || a.Rules[0].Name != "Rule 1" {
		t.Errorf("tidy: %v %+v", err, a)
	}
}
