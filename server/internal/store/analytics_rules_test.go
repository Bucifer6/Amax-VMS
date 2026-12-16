package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestRuleSettingsValidate(t *testing.T) {
	ok := []AnalyticsRule{
		{Type: RuleIntrusion, TimeoutSeconds: 10},
		{Type: RuleIntrusion, TimeoutSeconds: MaxRuleTimeout, Sensitivity: 10, Count: 3, Seconds: 3600},
		{Type: RuleCrowd, Sensitivity: 1, Off: true},
	}
	for _, r := range ok {
		a := Analytics{Objects: true, Rules: []AnalyticsRule{r}}
		if err := a.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []AnalyticsRule{
		{Type: RuleIntrusion, TimeoutSeconds: 9},
		{Type: RuleIntrusion, TimeoutSeconds: -1},
		{Type: RuleIntrusion, TimeoutSeconds: MaxRuleTimeout + 1},
		{Type: RuleIntrusion, Sensitivity: 11},
		{Type: RuleIntrusion, Sensitivity: -1},
		{Type: RuleIntrusion, Seconds: 3601},
		{Type: RuleIntrusion, Count: 501},
	}
	for _, r := range bad {
		a := Analytics{Objects: true, Rules: []AnalyticsRule{r}}
		if err := a.Validate(); !errors.Is(err, ErrBadAnalytics) {
			t.Errorf("%+v: %v", r, err)
		}
	}
}

func TestRuleSettingsDefaults(t *testing.T) {
	r := AnalyticsRule{Type: RuleIntrusion}
	if r.Objects() != 1 || r.Dwell() != 0 || r.Timeout() != 0 || r.Floor(0.42) != 0.42 {
		t.Errorf("defaults: %d %v %v %v", r.Objects(), r.Dwell(), r.Timeout(), r.Floor(0.42))
	}
	r = AnalyticsRule{Type: RuleIntrusion, Count: 3, Seconds: 2, TimeoutSeconds: 120, Sensitivity: 1}
	if r.Objects() != 3 || r.Dwell() != 2*time.Second || r.Timeout() != 2*time.Minute || r.Floor(0.42) != 0.70 {
		t.Errorf("set: %d %v %v %v", r.Objects(), r.Dwell(), r.Timeout(), r.Floor(0.42))
	}
	// A line crossing raises a moment, so a timeout means nothing.
	if (AnalyticsRule{Type: RuleLine, TimeoutSeconds: 60}).Timeout() != 0 {
		t.Error("line crossing with a timeout")
	}
}

// A save from an older app sends each rule without off, timeout_seconds
// or sensitivity; each rule keeps its stored ones, matched by type and
// name, or by type, place and drawing when renamed. Rules sent with them
// change.
func TestPatchKeepsRuleFields(t *testing.T) {
	gate := [][2]float64{{0, 0}, {0.5, 0}, {0.5, 0.5}}
	yard := [][2]float64{{0.5, 0.5}, {1, 0.5}, {1, 1}}
	door := [][2]float64{{0, 0.5}, {0.5, 0.5}, {0.5, 1}}
	stored := &Analytics{Objects: true, Rules: []AnalyticsRule{
		{Name: "Gate", Type: RuleIntrusion, Area: gate, Off: true, TimeoutSeconds: 120, Sensitivity: 8, Count: 2},
		{Name: "Yard", Type: RuleLoitering, Area: yard, Off: true, TimeoutSeconds: 60},
		{Name: "Door", Type: RuleCrowd, Area: door, Sensitivity: 3},
	}}
	areas := map[string][][2]float64{"Gate": gate, "Front gate": gate, "Yard": yard, "Door": door}
	patch := func(rules ...map[string]any) []AnalyticsRule {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"rules": rules})
		got, err := PatchAnalytics(stored, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := got.Validate(); err != nil {
			t.Fatal(err)
		}
		return got.Rules
	}
	// An older app sends these, with the app's first line on every rule.
	old := func(name, typ string, count int) map[string]any {
		area := areas[name]
		if area == nil {
			area = [][2]float64{}
		}
		return map[string]any{"name": name, "type": typ, "targets": []string{}, "line": [][2]float64{{0.2, 0.6}, {0.8, 0.6}}, "direction": "both", "area": area, "seconds": 0, "count": count, "colour": ""}
	}
	// Unchanged: all kept.
	got := patch(old("Gate", RuleIntrusion, 2), old("Yard", RuleLoitering, 0), old("Door", RuleCrowd, 0))
	if !got[0].Off || got[0].TimeoutSeconds != 120 || got[0].Sensitivity != 8 || !got[1].Off || got[1].TimeoutSeconds != 60 || got[2].Sensitivity != 3 {
		t.Errorf("unchanged: %+v", got)
	}
	// The first removed and the others moved up: matched by name, not place.
	got = patch(old("Yard", RuleLoitering, 0), old("Door", RuleCrowd, 0))
	if len(got) != 2 || !got[0].Off || got[0].TimeoutSeconds != 60 || got[0].Sensitivity != 0 || got[1].Sensitivity != 3 || got[1].Off {
		t.Errorf("after removing one: %+v", got)
	}
	// Renamed in place: kept. A new rule: the defaults.
	got = patch(old("Front gate", RuleIntrusion, 2), old("Yard", RuleLoitering, 0), old("Door", RuleCrowd, 0), old("New", RuleIntrusion, 0))
	if got[0].Name != "Front gate" || !got[0].Off || got[0].TimeoutSeconds != 120 || got[3].Off || got[3].TimeoutSeconds != 0 || got[3].Sensitivity != 0 {
		t.Errorf("renamed and new: %+v", got)
	}
	// A different type in the same place is a new rule.
	got = patch(old("Gate", RuleCrowd, 0))
	if got[0].Off || got[0].Sensitivity != 0 {
		t.Errorf("new type: %+v", got)
	}
	// The last removed and a new one of the same type added in its
	// place, with its own area or none: new, so it raises events.
	for _, area := range [][][2]float64{{{0.1, 0.1}, {0.9, 0.1}, {0.9, 0.9}}, {}} {
		added := old("Car park", RuleCrowd, 0)
		added["area"] = area
		got = patch(old("Gate", RuleIntrusion, 2), old("Yard", RuleLoitering, 0), added)
		if len(got) != 3 || got[2].Name != "Car park" || got[2].Off || got[2].TimeoutSeconds != 0 || got[2].Sensitivity != 0 || !got[0].Off {
			t.Errorf("removed and added, area %v: %+v", area, got)
		}
	}
	// A renamed rule with no area: new too, as an added one could be
	// the same.
	whole := &Analytics{Objects: true, Rules: []AnalyticsRule{{Name: "All", Type: RuleIntrusion, Off: true, Sensitivity: 2}}}
	b, _ := json.Marshal(map[string]any{"rules": []any{old("Everywhere", RuleIntrusion, 0)}})
	if got, err := PatchAnalytics(whole, b); err != nil || got.Rules[0].Off || got.Rules[0].Sensitivity != 0 {
		t.Errorf("renamed with no area: %+v %v", got, err)
	}

	// Line crossing: renamed with the same line and direction, kept;
	// with another line or direction, or the app's first line, new.
	lines := &Analytics{Objects: true, Rules: []AnalyticsRule{
		{Name: "Gate line", Type: RuleLine, Line: [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, Direction: "forward", Off: true, TimeoutSeconds: 60},
		{Name: "First", Type: RuleLine, Line: [2][2]float64{{0.2, 0.6}, {0.8, 0.6}}, Direction: "both", Off: true},
	}}
	line := func(name string, l [2][2]float64, dir string) map[string]any {
		m := old(name, RuleLine, 0)
		m["line"], m["direction"] = l, dir
		return m
	}
	first := [2][2]float64{{0.2, 0.6}, {0.8, 0.6}}
	for _, c := range []struct {
		sent map[string]any
		kept bool
	}{
		{line("Gate crossing", [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, "forward"), true},
		{line("Gate crossing", [2][2]float64{{0.1, 0.5}, {0.9, 0.4}}, "forward"), false},
		{line("Gate crossing", [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, "back"), false},
	} {
		b, _ := json.Marshal(map[string]any{"rules": []any{c.sent, line("First", first, "both")}})
		got, err := PatchAnalytics(lines, b)
		if err != nil || got.Rules[0].Off != c.kept || !got.Rules[1].Off {
			t.Errorf("line %v %v: %+v %v", c.sent["line"], c.sent["direction"], got, err)
		}
	}
	b, _ = json.Marshal(map[string]any{"rules": []any{line("Gate line", [2][2]float64{{0.1, 0.5}, {0.9, 0.5}}, "forward"), line("New line", first, "both")}})
	if got, err := PatchAnalytics(lines, b); err != nil || !got.Rules[0].Off || got.Rules[1].Off {
		t.Errorf("new line in the place of one with the app's first line: %+v %v", got, err)
	}
	// Rules of one name, as both apps name a new rule after its type:
	// each is matched to the stored rule with its drawing too. One
	// removed in an older app leaves the other as it was, and a rule
	// removed and another of that name added in its place is new.
	twins := &Analytics{Objects: true, Rules: []AnalyticsRule{
		{Name: "Area intrusion", Type: RuleIntrusion, Area: gate, Off: true, Sensitivity: 1, TimeoutSeconds: 30},
		{Name: "Area intrusion", Type: RuleIntrusion, Area: yard},
	}}
	kept := old("Area intrusion", RuleIntrusion, 0)
	kept["area"] = yard
	b, _ = json.Marshal(map[string]any{"rules": []any{kept}})
	if got, err := PatchAnalytics(twins, b); err != nil || len(got.Rules) != 1 || got.Rules[0].Off || got.Rules[0].Sensitivity != 0 || got.Rules[0].TimeoutSeconds != 0 {
		t.Errorf("kept rule took the removed rule's settings: %+v %v", got, err)
	}
	kept["area"] = gate
	b, _ = json.Marshal(map[string]any{"rules": []any{kept}})
	if got, err := PatchAnalytics(twins, b); err != nil || len(got.Rules) != 1 || !got.Rules[0].Off || got.Rules[0].TimeoutSeconds != 30 {
		t.Errorf("the other kept: %+v %v", got, err)
	}
	single := &Analytics{Objects: true, Rules: []AnalyticsRule{{Name: "Area intrusion", Type: RuleIntrusion, Area: gate, Off: true, Sensitivity: 1, TimeoutSeconds: 30}}}
	added := old("Area intrusion", RuleIntrusion, 0)
	added["area"] = door
	b, _ = json.Marshal(map[string]any{"rules": []any{added}})
	if got, err := PatchAnalytics(single, b); err != nil || got.Rules[0].Off || got.Rules[0].Sensitivity != 0 || got.Rules[0].TimeoutSeconds != 0 {
		t.Errorf("new rule added in an older app is off: %+v %v", got, err)
	}
	// Sent fields change, whatever their case; what the older app does
	// change (here, the count) changes too.
	on := old("Gate", RuleIntrusion, 4)
	on["Off"], on["timeout_seconds"], on["sensitivity"] = false, 0, 0
	got = patch(on)
	if got[0].Off || got[0].TimeoutSeconds != 0 || got[0].Sensitivity != 0 || got[0].Count != 4 {
		t.Errorf("sent: %+v", got)
	}
	// No rules stored, or rules that can't be read, are left as sent.
	if b := patchRules(nil, json.RawMessage(`[{"type":"intrusion"}]`)); string(b) != `[{"type":"intrusion"}]` {
		t.Errorf("no stored rules: %s", b)
	}
	if _, err := PatchAnalytics(stored, []byte(`{"rules":"x"}`)); !errors.Is(err, ErrBadAnalytics) {
		t.Errorf("rules not a list: %v", err)
	}
	if got, err := PatchAnalytics(stored, []byte(`{"rules":null}`)); err != nil || len(got.Rules) != 0 {
		t.Errorf("rules null: %+v %v", got, err)
	}
}
