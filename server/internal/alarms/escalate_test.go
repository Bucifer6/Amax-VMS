package alarms

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestEscalatorPublishes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	fire, _, _ := st.StartAlarm(ctx, 3, "fire", "Zone 1", t0)
	st.StartAlarm(ctx, 3, "motion", "", t0)

	bus := &events.Bus{}
	ch, stop := bus.Subscribe(16)
	defer stop()
	now := t0
	e := &Escalator{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	for _, c := range []struct {
		after time.Duration
		want  int
	}{{time.Minute, 0}, {2*time.Minute + 5*time.Second, 1}, {3 * time.Minute, 0}, {4*time.Minute + 10*time.Second, 1}} {
		now = t0.Add(c.after)
		if got := e.Check(ctx); len(got) != c.want {
			t.Fatalf("after %s: %d escalated, want %d", c.after, len(got), c.want)
		}
	}
	var got []events.Event
	for len(got) < 2 {
		select {
		case ev := <-ch:
			got = append(got, ev)
		case <-time.After(time.Second):
			t.Fatalf("events: %+v", got)
		}
	}
	d := got[1].Data
	if got[1].Type != Escalated || got[1].CameraID != 3 || d["alarm_id"] != fire.ID || d["kind"] != "fire" || d["source"] != "Zone 1" ||
		d["priority"] != store.PriorityCritical || d["escalations"] != 2 || d["waiting_seconds"] != int64(250) ||
		!got[1].At.Equal(t0.Add(4*time.Minute+10*time.Second)) {
		t.Fatalf("event: %+v", got[1])
	}
}

func TestEscalatorRunStops(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	st.StartAlarm(ctx, 1, "panic", "", time.Now().Add(-10*time.Minute))
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(4)
	defer stop()
	done := make(chan struct{})
	go func() {
		(&Escalator{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Every: 10 * time.Millisecond}).Run(ctx)
		close(done)
	}()
	select {
	case ev := <-ch:
		if ev.Type != Escalated {
			t.Fatalf("event %s", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not escalated")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// A rule that raises an alarm when alarms escalate must not start again
// when its own alarm escalates, or each escalation would raise one more
// alarm for ever (review F1).
func TestEscalatedRuleAlarmsDoNotFeedTheRule(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	r := store.Rule{Name: "Ignored alarm", Enabled: true,
		When:    store.RuleTrigger{Event: store.RuleAlarmEscalated},
		Actions: []store.RuleAction{{Type: store.ActionAlarm}}}
	if err := st.SaveRule(ctx, &r); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-6 * time.Hour).UTC().Truncate(time.Second)
	if _, _, err := st.StartAlarm(ctx, 0, "fire", "Zone 1", t0); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(1000)
	defer stop()
	now := t0
	clock := func() time.Time { return now }
	esc := &Escalator{Store: st, Bus: bus, Log: log, Now: clock}
	engine := &rules.Engine{Store: st, Bus: bus, Log: log, Now: clock}
	var ruleEscalations int
	for step := 0; step < 60; step++ {
		now = now.Add(5 * time.Minute)
		esc.Check(ctx)
		for drained := false; !drained; {
			select {
			case ev := <-ch:
				if ev.Type == Escalated && ev.Data["kind"] == rules.AlarmKind {
					ruleEscalations++
					if ev.Data["rule_id"] != r.ID {
						t.Fatalf("a rule's alarm escalated without its rule: %+v", ev.Data)
					}
				}
				engine.Handle(ctx, ev)
				engine.Wait()
			default:
				drained = true
			}
		}
	}
	if ruleEscalations == 0 {
		t.Fatal("the rule's alarms never escalated, so the test proves nothing")
	}
	raised, err := st.Alarms(ctx, store.AlarmFilter{Kinds: []string{rules.AlarmKind}, Now: now, Limit: 10000})
	if err != nil {
		t.Fatal(err)
	}
	// One alarm per escalation of the fire alarm, and no more.
	if len(raised) != store.MaxEscalations {
		t.Fatalf("%d rule alarms after 5 hours, want %d", len(raised), store.MaxEscalations)
	}
}
