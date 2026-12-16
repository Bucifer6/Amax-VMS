package rules

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A rule with source names runs only for alarms from those sources, such
// as a camera's own "Day activity" rule, whatever the case; one without
// runs for any source. Its schedule still counts, so it can act on "Day
// activity" only by day.
func TestRuleSourceNames(t *testing.T) {
	day := &store.RuleSchedule{From: "08:00", To: "18:00"}
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Gate"}, 2: {ID: 2, Name: "Yard"}},
		rules: []store.Rule{
			{ID: 1, Name: "Day activity", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts, SourceNames: []string{"Day activity"}, Schedule: day},
				Actions: []store.RuleAction{{Type: store.ActionBookmark, Note: "day"}}},
			{ID: 2, Name: "Any source", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts, Kinds: []string{"input"}},
				Actions: []store.RuleAction{{Type: store.ActionBookmark, Note: "any"}}},
			{ID: 3, Name: "Gate input ends", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmEnds, SourceNames: []string{"gate"}},
				Actions: []store.RuleAction{{Type: store.ActionBookmark, Note: "ended"}}},
		},
	}
	noon := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
	clock := noon
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return clock }}
	ctx := context.Background()
	alarm := func(typ string, cam int64, kind, source string) {
		data := map[string]any{"kind": kind}
		if source != "" {
			data["source"] = source
		}
		e.Handle(ctx, events.New(typ, cam, data))
		e.Wait()
	}
	alarm(store.RuleAlarmStarts, 1, "person", "day  ACTIVITY") // day: once
	alarm(store.RuleAlarmStarts, 2, "person", "Night activity")
	alarm(store.RuleAlarmStarts, 2, "person", "")
	alarm(store.RuleAlarmStarts, 2, "input", "Gate") // any: once
	alarm(store.RuleAlarmEnds, 2, "input", "Gate")   // ended: once
	alarm(store.RuleAlarmEnds, 1, "input", "Door")
	clock = noon.Add(9 * time.Hour) // 21:00, out of the schedule
	alarm(store.RuleAlarmStarts, 2, "person", "Day activity")

	st.mu.Lock()
	defer st.mu.Unlock()
	notes := map[string]int{}
	for _, b := range st.bookmarks {
		notes[b.Note]++
	}
	if notes["day"] != 1 || notes["any"] != 1 || notes["ended"] != 1 || len(st.bookmarks) != 3 {
		t.Errorf("bookmarks: %v", notes)
	}
}

// Source names are tidied when a rule is saved, and only alarm events
// keep them.
func TestRuleSourceNamesValidate(t *testing.T) {
	r := store.Rule{Name: "x", When: store.RuleTrigger{Event: store.RuleAlarmEscalated, SourceNames: []string{" Gate ", "day  activity", "GATE", "Day activity"}},
		Actions: []store.RuleAction{{Type: store.ActionBookmark}}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := r.When.SourceNames; len(got) != 2 || got[0] != "day activity" || got[1] != "Gate" {
		t.Errorf("names = %q", got)
	}
	if !r.MatchesSource("Day Activity") || r.MatchesSource("Night") || r.MatchesSource("") {
		t.Error("MatchesSource")
	}
	r.When.Event = store.RuleCameraOffline
	if err := r.Validate(); err != nil || r.When.SourceNames != nil {
		t.Errorf("camera.offline keeps names %q (%v)", r.When.SourceNames, err)
	}
	if !(&store.Rule{}).MatchesSource("") {
		t.Error("a rule with no names refused an alarm with no source")
	}
}
