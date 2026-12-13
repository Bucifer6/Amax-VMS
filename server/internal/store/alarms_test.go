package store

import (
	"context"
	"testing"
	"time"
)

func TestAlarms(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	a, isNew, err := s.StartAlarm(ctx, 1, "motion", "", t0)
	if err != nil || !isNew || a.ID == 0 {
		t.Fatalf("start: %+v %v %v", a, isNew, err)
	}
	// A repeated start while open is not a new alarm.
	if _, isNew, _ := s.StartAlarm(ctx, 1, "motion", "", t0.Add(time.Second)); isNew {
		t.Fatal("second start made a new alarm")
	}
	// Different source or camera is a separate alarm.
	if _, isNew, _ := s.StartAlarm(ctx, 1, "input", "1", t0.Add(2*time.Second)); !isNew {
		t.Fatal("input alarm not new")
	}
	if _, isNew, _ := s.StartAlarm(ctx, 2, "motion", "", t0.Add(3*time.Second)); !isNew {
		t.Fatal("camera 2 alarm not new")
	}

	ended, ok, err := s.EndAlarm(ctx, 1, "motion", "", t0.Add(10*time.Second))
	if err != nil || !ok || ended.ID != a.ID || ended.Ended == nil || ended.Ended.Sub(ended.Started) != 10*time.Second {
		t.Fatalf("end: %+v %v %v", ended, ok, err)
	}
	if _, ok, _ := s.EndAlarm(ctx, 1, "motion", "", t0.Add(11*time.Second)); ok {
		t.Fatal("ended an alarm that was not open")
	}

	all, err := s.Alarms(ctx, AlarmFilter{CameraID: 0, Before: t0.Add(time.Hour)})
	if err != nil || len(all) != 3 || all[0].CameraID != 2 {
		t.Fatalf("list all: %+v %v", all, err)
	}
	cam1, _ := s.Alarms(ctx, AlarmFilter{CameraID: 1, Before: t0.Add(time.Hour)})
	if len(cam1) != 2 || cam1[1].Ended == nil || cam1[0].Ended != nil {
		t.Fatalf("list camera 1: %+v", cam1)
	}
	page, _ := s.Alarms(ctx, AlarmFilter{CameraID: 0, Before: all[0].Started}) // paging: started strictly before
	if len(page) != 2 {
		t.Fatalf("page: %+v", page)
	}

	if err := s.CloseOpenAlarms(ctx, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	all, _ = s.Alarms(ctx, AlarmFilter{CameraID: 0, Before: t0.Add(time.Hour)})
	for _, a := range all {
		if a.Ended == nil {
			t.Fatalf("alarm %d still open", a.ID)
		}
	}
	n, err := s.PruneAlarms(ctx, t0.Add(2500*time.Millisecond))
	if err != nil || n != 2 {
		t.Fatalf("prune: %d %v", n, err)
	}
}

func TestAckAlarm(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	a, _, _ := s.StartAlarm(ctx, 1, "tamper", "", t0)
	b, _, _ := s.StartAlarm(ctx, 1, "input", "DI_1", t0.Add(time.Minute))

	got, ok, err := s.AckAlarm(ctx, a.ID, "guard", t0.Add(2*time.Minute))
	if err != nil || !ok || got.AckedBy != "guard" || got.Acked == nil || !got.Started.Equal(t0) {
		t.Fatalf("ack: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.AckAlarm(ctx, a.ID, "other", t0.Add(3*time.Minute)); ok {
		t.Fatal("acknowledged twice")
	}
	if _, ok, _ := s.AckAlarm(ctx, 999, "guard", t0); ok {
		t.Fatal("acknowledged a missing alarm")
	}
	open, _ := s.Alarms(ctx, AlarmFilter{Before: t0.Add(time.Hour), Unacked: true})
	if len(open) != 1 || open[0].ID != b.ID {
		t.Fatalf("unacked: %+v", open)
	}
	later, _ := s.Alarms(ctx, AlarmFilter{After: t0.Add(30 * time.Second), Before: t0.Add(time.Hour)})
	if len(later) != 1 || later[0].ID != b.ID {
		t.Fatalf("after: %+v", later)
	}
}

func TestAlarmClaimNotesAndPlan(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	a, _, err := s.StartAlarm(ctx, 1, "person", "", t0)
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.ClaimAlarm(ctx, a.ID, "sam", false, t0.Add(time.Minute))
	if err != nil || got.ClaimedBy != "sam" || got.Claimed == nil {
		t.Fatalf("claim: %+v %v", got, err)
	}
	// Someone else can take it over, and a claim can be let go.
	if got, _ = s.ClaimAlarm(ctx, a.ID, "jo", false, t0.Add(2*time.Minute)); got.ClaimedBy != "jo" {
		t.Fatalf("take over: %+v", got)
	}
	if got, _ = s.ClaimAlarm(ctx, a.ID, "jo", true, t0); got.ClaimedBy != "" || got.Claimed != nil {
		t.Fatalf("release: %+v", got)
	}
	if _, err := s.ClaimAlarm(ctx, 999, "jo", false, t0); err != ErrNotFound {
		t.Fatalf("claim missing alarm: %v", err)
	}

	if _, err := s.AddAlarmNote(ctx, a.ID, "jo", "   ", t0); err != ErrBadNote {
		t.Fatalf("empty note: %v", err)
	}
	if _, err := s.AddAlarmNote(ctx, 999, "jo", "hello", t0); err != ErrNotFound {
		t.Fatalf("note on missing alarm: %v", err)
	}
	for i, text := range []string{"Called the guard", " Guard on site, all clear "} {
		if _, err := s.AddAlarmNote(ctx, a.ID, "jo", text, t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := s.AlarmNotes(ctx, a.ID)
	if err != nil || len(notes) != 2 || notes[1].Text != "Guard on site, all clear" || notes[0].By != "jo" {
		t.Fatalf("notes: %+v %v", notes, err)
	}

	if err := s.SetAlarmRule(ctx, a.ID, 7); err != nil {
		t.Fatal(err)
	}
	// The first rule to set its plan keeps it.
	_ = s.SetAlarmRule(ctx, a.ID, 8)
	if got, _ := s.Alarm(ctx, a.ID); got.RuleID != 7 {
		t.Fatalf("rule: %+v", got)
	}

	// An acknowledged alarm can't be claimed, and pruning removes notes.
	if _, ok, err := s.AckAlarm(ctx, a.ID, "jo", t0.Add(3*time.Minute)); !ok || err != nil {
		t.Fatalf("ack: %v %v", ok, err)
	}
	if _, err := s.ClaimAlarm(ctx, a.ID, "sam", false, t0); err != ErrAlarmAcked {
		t.Fatalf("claim acknowledged alarm: %v", err)
	}
	if _, err := s.PruneAlarms(ctx, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if notes, _ := s.AlarmHistory(ctx, a.ID); len(notes) != 0 {
		t.Fatalf("notes left after prune: %+v", notes)
	}
}

func TestRulePlanIsTidied(t *testing.T) {
	r := Rule{Name: "Out of hours", Enabled: true, When: RuleTrigger{Event: RuleAlarmStarts},
		Actions: []RuleAction{{Type: ActionBookmark}},
		Plan:    []string{"  Check   the camera ", "", "Call the keyholder"}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(r.Plan) != 2 || r.Plan[0] != "Check the camera" {
		t.Fatalf("plan: %q", r.Plan)
	}
	r.Plan = make([]string, MaxPlanSteps+1)
	for i := range r.Plan {
		r.Plan[i] = "step"
	}
	if err := r.Validate(); err == nil {
		t.Fatal("too many steps accepted")
	}
}
