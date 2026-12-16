package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultPriority(t *testing.T) {
	for kind, want := range map[string]int{
		"motion": 1, "person": 2, "vehicle": 2, "forklift": 2, "door_held": 2,
		"tamper": 3, "door_forced": 3, "intruder": 3, "sprinkler": 3, "input": 3, "rule": 3,
		"fire": 4, "smoke": 4, "heat": 4, "call_point": 4, "panic": 4, "manual": 4,
	} {
		if got := DefaultPriority(kind); got != want {
			t.Errorf("%s: %d, want %d", kind, got, want)
		}
	}
}

func TestAlarmSettingsCheck(t *testing.T) {
	def := DefaultAlarmSettings()
	if len(def.Dispositions) != 6 || def.Dispositions[0].Code != "genuine" || def.RequireDisposition ||
		def.Escalation["4"] != 2 || def.Escalation["3"] != 5 || def.Escalation["2"] != 15 || def.Escalation["1"] != 0 {
		t.Fatalf("defaults: %+v", def)
	}
	ok := func() AlarmSettings { return DefaultAlarmSettings() }
	for name, c := range map[string]struct {
		change func(*AlarmSettings)
		bad    string
	}{
		"defaults":                {change: func(*AlarmSettings) {}},
		"priority 0":              {change: func(a *AlarmSettings) { a.Priorities["motion"] = 0 }, bad: "1 (low) to 4"},
		"priority 5":              {change: func(a *AlarmSettings) { a.Priorities["motion"] = 5 }, bad: "1 (low) to 4"},
		"empty kind":              {change: func(a *AlarmSettings) { a.Priorities[" "] = 2 }, bad: "kinds are 1 to 64"},
		"same kind twice":         {change: func(a *AlarmSettings) { a.Priorities["Motion"], a.Priorities["motion"] = 2, 3 }, bad: "two priorities"},
		"code with capitals":      {change: func(a *AlarmSettings) { a.Dispositions[0].Code = "Genuine" }, bad: "lower-case"},
		"code too long":           {change: func(a *AlarmSettings) { a.Dispositions[0].Code = strings.Repeat("a", 33) }, bad: "lower-case"},
		"same code twice":         {change: func(a *AlarmSettings) { a.Dispositions[1].Code = "genuine" }, bad: "two outcomes"},
		"empty label":             {change: func(a *AlarmSettings) { a.Dispositions[0].Label = "  " }, bad: "needs a label"},
		"label too long":          {change: func(a *AlarmSettings) { a.Dispositions[0].Label = strings.Repeat("é", 101) }, bad: "needs a label"},
		"required but none":       {change: func(a *AlarmSettings) { a.Dispositions, a.RequireDisposition = nil, true }, bad: "at least one"},
		"none and not required":   {change: func(a *AlarmSettings) { a.Dispositions = []Disposition{} }},
		"escalation for 5":        {change: func(a *AlarmSettings) { a.Escalation["5"] = 3 }, bad: "priorities 1 to 4"},
		"escalation negative":     {change: func(a *AlarmSettings) { a.Escalation["4"] = -1 }, bad: "0 (never) to 1440"},
		"escalation over a day":   {change: func(a *AlarmSettings) { a.Escalation["2"] = 1441 }, bad: "0 (never) to 1440"},
		"escalation for a day":    {change: func(a *AlarmSettings) { a.Escalation["2"] = 1440 }},
		"thirty outcomes is fine": {change: func(a *AlarmSettings) { a.Dispositions = manyDispositions(30) }},
		"thirty-one outcomes":     {change: func(a *AlarmSettings) { a.Dispositions = manyDispositions(31) }, bad: "at most 30"},
	} {
		a := ok()
		c.change(&a)
		err := a.Check()
		if c.bad == "" && err != nil || c.bad != "" && (err == nil || !errors.Is(err, ErrBadAlarmSettings) || !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v, want %q", name, err, c.bad)
		}
	}

	// Kinds go to lower case, labels are tidied, a missing escalation keeps
	// its default.
	a := AlarmSettings{Priorities: map[string]int{" Motion ": 2}, Dispositions: []Disposition{{Code: "ok", Label: "  All   fine "}},
		Escalation: map[string]int{"4": 1}}
	if err := a.Check(); err != nil {
		t.Fatal(err)
	}
	if a.Priorities["motion"] != 2 || a.Dispositions[0].Label != "All fine" || a.Escalation["4"] != 1 || a.Escalation["2"] != 15 {
		t.Fatalf("tidied: %+v", a)
	}
	if a.PriorityFor("motion") != 2 || a.PriorityFor("fire") != 4 || a.EscalationMinutes(1) != 0 || !a.HasDisposition("ok") || a.HasDisposition("genuine") {
		t.Fatalf("lookups: %+v", a)
	}
}

func manyDispositions(n int) []Disposition {
	out := make([]Disposition, n)
	for i := range out {
		out[i] = Disposition{Code: "d" + strings.Repeat("x", i), Label: "Outcome"}
	}
	return out
}

func TestAlarmSettingsSaved(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	got, err := s.AlarmSettings(ctx)
	if err != nil || len(got.Dispositions) != 6 {
		t.Fatalf("defaults: %+v %v", got, err)
	}
	if _, err := s.SetAlarmSettings(ctx, AlarmSettings{Priorities: map[string]int{"motion": 9}}); !errors.Is(err, ErrBadAlarmSettings) {
		t.Fatalf("bad settings saved: %v", err)
	}
	want := AlarmSettings{Priorities: map[string]int{"person": 3}, Dispositions: []Disposition{{Code: "seen", Label: "Seen to"}},
		RequireDisposition: true, Escalation: map[string]int{"1": 0, "2": 0, "3": 10, "4": 1}}
	if _, err := s.SetAlarmSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, _ = s.AlarmSettings(ctx)
	if got.Priorities["person"] != 3 || len(got.Dispositions) != 1 || !got.RequireDisposition || got.Escalation["3"] != 10 {
		t.Fatalf("saved: %+v", got)
	}

	// New alarms take their kind's priority from the settings; old ones
	// keep theirs, and a priority given outright wins.
	a, _, _ := s.StartAlarm(ctx, 1, "person", "", time.Now())
	b, _, _ := s.StartAlarm(ctx, 1, "fire", "Zone 1", time.Now())
	c, _, _ := s.StartAlarmPriority(ctx, 1, "rule", "Gate", time.Now(), PriorityLow)
	d, _, _ := s.StartAlarmPriority(ctx, 1, "rule", "Door", time.Now(), 7)
	if a.Priority != 3 || b.Priority != 4 || c.Priority != 1 || d.Priority != 3 {
		t.Fatalf("priorities: %d %d %d %d", a.Priority, b.Priority, c.Priority, d.Priority)
	}
	// The same alarm again while open keeps the priority it started with.
	again, isNew, _ := s.StartAlarmPriority(ctx, 1, "rule", "Gate", time.Now(), PriorityCritical)
	if isNew || again.ID != c.ID || again.Priority != 1 {
		t.Fatalf("open again: %+v %v", again, isNew)
	}
	if got, _ := s.Alarm(ctx, a.ID); got.Priority != 3 || got.State != AlarmWaiting {
		t.Fatalf("read: %+v", got)
	}
	ended, _, _ := s.EndAlarm(ctx, 1, "fire", "Zone 1", time.Now())
	if ended.Priority != 4 || ended.Ended == nil {
		t.Fatalf("ended: %+v", ended)
	}
}

// Alarms recorded before priorities existed get their kind's default when
// the database is upgraded.
func TestLegacyAlarmsGetPriority(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "amaxvms.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(alarmsSchema + `INSERT INTO alarms (camera_id, kind, source, started_at) VALUES
		(1, 'motion', '', 1), (1, 'fire', 'Zone 1', 2), (1, 'person', '', 3), (1, 'tamper', '', 4);
		INSERT INTO alarm_notes (alarm_id, at, author, text) VALUES (2, 5, 'sam', 'Brigade called')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	list, err := s.Alarms(ctx, AlarmFilter{})
	if err != nil || len(list) != 4 {
		t.Fatalf("list: %+v %v", list, err)
	}
	var got []int
	for _, a := range list {
		got = append(got, a.Priority)
	}
	if !slices.Equal(got, []int{3, 2, 4, 1}) {
		t.Fatalf("priorities, newest first: %v", got)
	}
	// Old notes are notes.
	if h, _ := s.AlarmHistory(ctx, 2); len(h) != 1 || h[0].Action != AlarmActionNote || h[0].Text != "Brigade called" {
		t.Fatalf("old note: %+v", h)
	}
	// A filter by priority sees the filled-in values.
	if high, _ := s.Alarms(ctx, AlarmFilter{PriorityMin: 3}); len(high) != 2 {
		t.Fatalf("high: %+v", high)
	}
}

func TestAlarmLifecycle(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	start := func(kind string) Alarm {
		t.Helper()
		a, _, err := s.StartAlarm(ctx, 1, kind, "", now.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Acknowledging with a note: one timeline entry carries the note.
	a := start("tamper")
	got, entry, err := s.AcknowledgeAlarm(ctx, a.ID, "sam", "  Gate checked ", now)
	if err != nil || got.State != AlarmAcknowledged || got.AckedBy != "sam" || entry.Action != AlarmActionAcknowledged || entry.Text != "Gate checked" {
		t.Fatalf("ack: %+v %+v %v", got, entry, err)
	}
	if _, _, err := s.AcknowledgeAlarm(ctx, a.ID, "jo", "", now); err != ErrAlarmAcked {
		t.Fatalf("ack twice: %v", err)
	}
	if _, _, err := s.AcknowledgeAlarm(ctx, 999, "jo", "", now); err != ErrNotFound {
		t.Fatalf("ack missing: %v", err)
	}
	if _, _, err := s.AcknowledgeAlarm(ctx, a.ID, "jo", strings.Repeat("x", MaxAlarmNote+1), now); err != ErrBadNote {
		t.Fatalf("long note: %v", err)
	}

	// Resolving an acknowledged alarm.
	got, acked, entry, err := s.ResolveAlarm(ctx, a.ID, "jo", "false_environment", "Fox on the fence", now.Add(time.Second))
	if err != nil || acked || got.State != AlarmResolved || got.ResolvedBy != "jo" || got.Disposition != "false_environment" ||
		got.AckedBy != "sam" || entry.Detail != "false_environment" || entry.Text != "Fox on the fence" {
		t.Fatalf("resolve: %+v %v %+v %v", got, acked, entry, err)
	}
	if _, _, _, err := s.ResolveAlarm(ctx, a.ID, "jo", "", "", now); err != ErrAlarmResolved {
		t.Fatalf("resolve twice: %v", err)
	}

	// Resolving a waiting alarm acknowledges it too.
	b := start("intruder")
	if _, _, _, err := s.ResolveAlarm(ctx, b.ID, "jo", "made_up", "", now); err != ErrBadDisposition {
		t.Fatalf("unknown outcome: %v", err)
	}
	got, acked, _, err = s.ResolveAlarm(ctx, b.ID, "jo", "", "", now)
	if err != nil || !acked || got.AckedBy != "jo" || got.Acked == nil || got.Resolved == nil || got.Disposition != "" {
		t.Fatalf("resolve waiting: %+v %v %v", got, acked, err)
	}
	h, _ := s.AlarmHistory(ctx, b.ID)
	if len(h) != 2 || h[0].Action != AlarmActionAcknowledged || h[1].Action != AlarmActionResolved || h[1].By != "jo" {
		t.Fatalf("history: %+v", h)
	}
	// An outcome can be required.
	set := DefaultAlarmSettings()
	set.RequireDisposition = true
	if _, err := s.SetAlarmSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	c := start("smoke")
	if _, _, _, err := s.ResolveAlarm(ctx, c.ID, "jo", "", "", now); err != ErrNeedDisposition {
		t.Fatalf("outcome required: %v", err)
	}
	if _, _, _, err := s.ResolveAlarm(ctx, c.ID, "jo", "test", "", now); err != nil {
		t.Fatal(err)
	}

	// Snoozing hides an alarm until the time is up; waking brings it back.
	d := start("input")
	for _, m := range []int{-1, MaxSnoozeMinutes + 1} {
		if _, _, err := s.SnoozeAlarm(ctx, d.ID, "sam", m, "", now); err != ErrBadSnooze {
			t.Fatalf("snooze %d: %v", m, err)
		}
	}
	if _, _, err := s.SnoozeAlarm(ctx, d.ID, "sam", 0, "", now); err != ErrAlarmNotSnoozed {
		t.Fatalf("wake an awake alarm: %v", err)
	}
	got, entry, err = s.SnoozeAlarm(ctx, d.ID, "sam", 15, "Contractor on site", now)
	if err != nil || got.State != AlarmSnoozed || got.SnoozedBy != "sam" || got.SnoozedUntil == nil ||
		got.SnoozedUntil.Sub(now) < 14*time.Minute || entry.Detail != "15" || entry.Text != "Contractor on site" {
		t.Fatalf("snooze: %+v %+v %v", got, entry, err)
	}
	if waiting, _ := s.Alarms(ctx, AlarmFilter{State: AlarmWaiting}); slices.ContainsFunc(waiting, func(x Alarm) bool { return x.ID == d.ID }) {
		t.Fatal("a snoozed alarm is waiting")
	}
	if later, _ := s.Alarms(ctx, AlarmFilter{State: AlarmWaiting, Now: now.Add(16 * time.Minute)}); !slices.ContainsFunc(later, func(x Alarm) bool { return x.ID == d.ID && x.State == AlarmWaiting }) {
		t.Fatal("the alarm did not come back by itself")
	}
	got, entry, err = s.SnoozeAlarm(ctx, d.ID, "jo", 0, "", time.Now())
	if err != nil || got.State != AlarmWaiting || got.SnoozedUntil != nil || entry.Detail != "0" {
		t.Fatalf("wake: %+v %+v %v", got, entry, err)
	}

	// Forwarding claims the alarm for the other user and wakes it.
	if _, _, err := s.SnoozeAlarm(ctx, d.ID, "sam", 60, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, entry, err = s.ForwardAlarm(ctx, d.ID, "sam", "alex", "Can you look?", time.Now())
	if err != nil || got.ClaimedBy != "alex" || got.ForwardedTo != "alex" || got.State != AlarmInHand || got.SnoozedUntil != nil ||
		entry.Action != AlarmActionForwarded || entry.Detail != "alex" || entry.By != "sam" {
		t.Fatalf("forward: %+v %+v %v", got, entry, err)
	}
	// Taking it over ends the forward; claiming it again yourself adds
	// nothing to the timeline.
	got, _ = s.ClaimAlarm(ctx, d.ID, "jo", false, time.Now())
	if got.ClaimedBy != "jo" || got.ForwardedTo != "" {
		t.Fatalf("take over: %+v", got)
	}
	s.ClaimAlarm(ctx, d.ID, "jo", false, time.Now())
	s.ClaimAlarm(ctx, d.ID, "jo", true, time.Now())
	s.ClaimAlarm(ctx, d.ID, "jo", true, time.Now())
	var actions []string
	h, _ = s.AlarmHistory(ctx, d.ID)
	for _, e := range h {
		actions = append(actions, e.Action)
	}
	if strings.Join(actions, ",") != "snoozed,snoozed,snoozed,forwarded,claimed,released" {
		t.Fatalf("timeline: %v", actions)
	}
	// Notes are the entries with text.
	if notes, _ := s.AlarmNotes(ctx, d.ID); len(notes) != 2 || notes[0].Text != "Contractor on site" || notes[1].Text != "Can you look?" {
		t.Fatalf("notes: %+v", notes)
	}
	if _, _, err := s.AcknowledgeAlarm(ctx, d.ID, "jo", "", now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ForwardAlarm(ctx, d.ID, "jo", "alex", "", now); err != ErrAlarmAcked {
		t.Fatalf("forward acknowledged: %v", err)
	}
	if _, _, err := s.SnoozeAlarm(ctx, d.ID, "jo", 5, "", now); err != ErrAlarmAcked {
		t.Fatalf("snooze acknowledged: %v", err)
	}
	if _, _, err := s.ForwardAlarm(ctx, 999, "jo", "alex", "", now); err != ErrNotFound {
		t.Fatalf("forward missing: %v", err)
	}
}

func TestAlarmFilters(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	ids := map[string]int64{}
	for i, kind := range []string{"motion", "fire", "person", "tamper", "smoke", "door_forced"} {
		a, _, err := s.StartAlarm(ctx, 1, kind, "", now.Add(time.Duration(i-10)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		ids[kind] = a.ID
	}
	s.ClaimAlarm(ctx, ids["person"], "sam", false, now)
	s.SnoozeAlarm(ctx, ids["tamper"], "sam", 30, "", now)
	s.AckAlarm(ctx, ids["smoke"], "sam", now)
	s.ResolveAlarm(ctx, ids["door_forced"], "sam", "genuine", "", now)

	kinds := func(f AlarmFilter) string {
		t.Helper()
		list, err := s.Alarms(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.Kind+":"+a.State)
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct {
		f    AlarmFilter
		want string
	}{
		"newest first":    {AlarmFilter{}, "door_forced:resolved smoke:acknowledged tamper:snoozed person:in_hand fire:waiting motion:waiting"},
		"by priority":     {AlarmFilter{ByPriority: true}, "smoke:acknowledged fire:waiting door_forced:resolved tamper:snoozed person:in_hand motion:waiting"},
		"high and above":  {AlarmFilter{PriorityMin: 3, ByPriority: true}, "smoke:acknowledged fire:waiting door_forced:resolved tamper:snoozed"},
		"waiting":         {AlarmFilter{State: AlarmWaiting, ByPriority: true}, "fire:waiting person:in_hand motion:waiting"},
		"in hand":         {AlarmFilter{State: AlarmInHand}, "person:in_hand"},
		"snoozed":         {AlarmFilter{State: AlarmSnoozed}, "tamper:snoozed"},
		"acknowledged":    {AlarmFilter{State: AlarmAcknowledged}, "smoke:acknowledged"},
		"resolved":        {AlarmFilter{State: AlarmResolved}, "door_forced:resolved"},
		"snooze over":     {AlarmFilter{State: AlarmWaiting, Now: now.Add(time.Hour)}, "tamper:waiting person:in_hand fire:waiting motion:waiting"},
		"kinds":           {AlarmFilter{Kinds: []string{"fire", "motion"}}, "fire:waiting motion:waiting"},
		"unacked":         {AlarmFilter{Unacked: true, PriorityMin: 2}, "tamper:snoozed person:in_hand fire:waiting"},
		"other camera":    {AlarmFilter{CameraID: 2}, ""},
		"no cameras":      {AlarmFilter{Only: Restriction{}}, ""},
		"allowed cameras": {AlarmFilter{Only: Restriction{1}, Kinds: []string{"fire"}}, "fire:waiting"},
	} {
		if got := kinds(c.f); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
	if _, err := s.Alarms(ctx, AlarmFilter{State: "lost"}); err != ErrBadAlarmState {
		t.Errorf("unknown state: %v", err)
	}
}

// Alarms by who has them: taken, forwarded, or nobody's, whatever the
// case of the username, and kept with the claim once acknowledged.
func TestAlarmFilterClaimed(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	ids := map[string]int64{}
	for i, kind := range []string{"fire", "tamper", "smoke", "input", "intruder"} {
		a, _, err := s.StartAlarm(ctx, 1, kind, "", now.Add(time.Duration(i-10)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		ids[kind] = a.ID
	}
	s.ClaimAlarm(ctx, ids["fire"], "Sam", false, now)
	s.ForwardAlarm(ctx, ids["tamper"], "alex", "sam", "", now)
	s.ClaimAlarm(ctx, ids["smoke"], "alex", false, now)
	s.ClaimAlarm(ctx, ids["input"], "sam", false, now)
	s.AckAlarm(ctx, ids["input"], "sam", now)

	kinds := func(f AlarmFilter) string {
		t.Helper()
		list, err := s.Alarms(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.Kind)
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct {
		f    AlarmFilter
		want string
	}{
		"mine":              {AlarmFilter{Claimed: ClaimedMine, User: "sam"}, "input tamper fire"},
		"mine, any case":    {AlarmFilter{Claimed: ClaimedMine, User: "SAM"}, "input tamper fire"},
		"mine, waiting":     {AlarmFilter{Claimed: ClaimedMine, User: "sam", State: AlarmWaiting}, "tamper fire"},
		"others have":       {AlarmFilter{Claimed: ClaimedOthers, User: "sam"}, "smoke"},
		"others, for alex":  {AlarmFilter{Claimed: ClaimedOthers, User: "alex"}, "input tamper fire"},
		"nobody has":        {AlarmFilter{Claimed: ClaimedNobody, User: "sam"}, "intruder"},
		"no name is nobody": {AlarmFilter{Claimed: ClaimedMine}, ""},
		"all":               {AlarmFilter{User: "sam"}, "intruder input smoke tamper fire"},
		"limited":           {AlarmFilter{Claimed: ClaimedMine, User: "sam", Only: Restriction{2}}, ""},
	} {
		if got := kinds(c.f); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
	if _, err := s.Alarms(ctx, AlarmFilter{Claimed: "mine"}); err != ErrBadClaimed {
		t.Errorf("unknown claimed: %v", err)
	}
}

func TestEscalateAlarms(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	fire, _, _ := s.StartAlarm(ctx, 1, "fire", "Zone 1", t0)        // critical: 2 min
	tamper, _, _ := s.StartAlarm(ctx, 1, "tamper", "", t0)          // high: 5 min
	motion, _, _ := s.StartAlarm(ctx, 1, "motion", "", t0)          // low: never
	acked, _, _ := s.StartAlarm(ctx, 1, "panic", "", t0)            // acknowledged
	snoozed, _, _ := s.StartAlarm(ctx, 1, "call_point", "Hall", t0) // snoozed for 10 min
	s.AckAlarm(ctx, acked.ID, "sam", t0.Add(time.Minute))
	s.SnoozeAlarm(ctx, snoozed.ID, "sam", 10, "", t0)
	old, _, _ := s.StartAlarm(ctx, 1, "heat", "", t0.Add(-EscalationWindow-time.Minute))

	at := func(d time.Duration) []int64 {
		t.Helper()
		list, err := s.EscalateAlarms(ctx, t0.Add(d))
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, a := range list {
			ids = append(ids, a.ID)
		}
		return ids
	}
	for _, c := range []struct {
		at   time.Duration
		want []int64
	}{
		{time.Minute, nil},
		{2 * time.Minute, []int64{fire.ID}},
		// Not again within the interval, however often it is checked.
		{2*time.Minute + 30*time.Second, nil},
		{3 * time.Minute, nil},
		{4 * time.Minute, []int64{fire.ID}},
		{5 * time.Minute, []int64{tamper.ID}},
		// The snoozed alarm waits from the end of its snooze.
		{10 * time.Minute, []int64{fire.ID, tamper.ID}},
		{11 * time.Minute, nil},
		{12 * time.Minute, []int64{fire.ID, snoozed.ID}},
	} {
		if got := at(c.at); !slices.Equal(got, c.want) {
			t.Errorf("at %s: escalated %v, want %v", c.at, got, c.want)
		}
	}
	got, _ := s.Alarm(ctx, fire.ID)
	if got.Escalations != 4 || got.Escalated == nil || !got.Escalated.Equal(t0.Add(12*time.Minute)) || got.Priority != 4 {
		t.Fatalf("fire: %+v", got)
	}
	h, _ := s.AlarmHistory(ctx, fire.ID)
	if len(h) != 4 || h[3].Action != AlarmActionEscalated || h[3].Detail != "4" || h[3].By != "" {
		t.Fatalf("history: %+v", h)
	}
	for _, id := range []int64{motion.ID, acked.ID, old.ID} {
		if a, _ := s.Alarm(ctx, id); a.Escalations != 0 {
			t.Errorf("alarm %d (%s) escalated", id, a.Kind)
		}
	}
	// An alarm escalates at most MaxEscalations times.
	for i := range 20 {
		at(time.Duration(14+2*i) * time.Minute)
	}
	if got, _ := s.Alarm(ctx, fire.ID); got.Escalations != MaxEscalations {
		t.Fatalf("escalations: %d", got.Escalations)
	}
	// With escalation off, nothing escalates.
	set := DefaultAlarmSettings()
	set.Escalation = map[string]int{"1": 0, "2": 0, "3": 0, "4": 0}
	s.SetAlarmSettings(ctx, set)
	if got := at(time.Hour); got != nil {
		t.Fatalf("escalation off: %v", got)
	}
}

// Motion and detections need no acknowledgement, so they never escalate,
// whatever their priority; an area intrusion is an alarm and does.
func TestEscalateSkipsDetections(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	var ids []int64
	for _, kind := range []string{"motion", "person", "vehicle", "object", "line_crossing", "loitering", "crowd"} {
		a, _, err := s.StartAlarmPriority(ctx, 1, kind, "", t0, PriorityCritical)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	intrusion, _, _ := s.StartAlarmPriority(ctx, 1, "intrusion", "", t0, PriorityCritical)
	list, err := s.EscalateAlarms(ctx, t0.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != intrusion.ID {
		t.Fatalf("escalated %+v, want only the intrusion", list)
	}
	for _, id := range ids {
		if a, _ := s.Alarm(ctx, id); a.Escalations != 0 {
			t.Errorf("%s escalated", a.Kind)
		}
	}
	for kind, want := range map[string]bool{"motion": false, "person": false, "crowd": false, "intrusion": true, "left_object": true, "fire": true, "manual": true, "rule": true} {
		if got := NeedsAcknowledging(kind); got != want {
			t.Errorf("NeedsAcknowledging(%q) = %v, want %v", kind, got, want)
		}
	}
}
