package store

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

// alarmsPlan is how SQLite reads the alarms Alarms lists for f.
func alarmsPlan(t *testing.T, s *Store, f AlarmFilter) string {
	t.Helper()
	ctx := context.Background()
	query, args, _, err := s.alarmsQuery(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.QueryContext(ctx, `EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatalf("%v: %s", err, query)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return strings.Join(plan, "; ")
}

// The alarm lists read only the alarms they need, though most alarms are
// motion nobody acknowledges: snoozed, in hand, acknowledged and resolved
// alarms have indexes of their own, and someone limited to cameras with
// few alarms reads only theirs (review F8).
func TestAlarmListsUseTheirIndexes(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	// Camera 1 has many alarms; cameras 2 and 3 have none.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range fewOnCameras + 10 {
		if _, err := tx.Exec(`INSERT INTO alarms (camera_id, kind, started_at, priority) VALUES (1, 'motion', ?, 1)`, now.Add(-time.Duration(i)*time.Second).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	few, many := Restriction{2, 3, 0}, Restriction{1, 0}
	for _, c := range []struct {
		name   string
		f      AlarmFilter
		index  string
		sorted bool // no sort after reading
	}{
		{"snoozed", AlarmFilter{State: AlarmSnoozed}, "alarms_snoozed", false},
		{"in hand", AlarmFilter{State: AlarmInHand, ByPriority: true}, "alarms_in_hand", true},
		{"acknowledged", AlarmFilter{State: AlarmAcknowledged}, "alarms_acknowledged", true},
		{"resolved", AlarmFilter{State: AlarmResolved}, "alarms_resolved", true},
		{"queue", AlarmFilter{Unacked: true, ByPriority: true}, "alarms_queue", true},
		{"waiting, newest first", AlarmFilter{State: AlarmWaiting}, "alarms_started", true},
		{"limited queue, few alarms", AlarmFilter{Unacked: true, ByPriority: true, Only: few}, "alarms_camera_queue", false},
		{"limited waiting, few alarms", AlarmFilter{State: AlarmWaiting, Only: few}, "alarms_camera_queue", false},
		{"limited history, few alarms", AlarmFilter{Only: few}, "alarms_camera", false},
		{"limited queue, many alarms", AlarmFilter{Unacked: true, ByPriority: true, Only: many}, "alarms_queue", true},
		{"limited history, many alarms", AlarmFilter{Only: many}, "alarms_started", true},
		// Paging by start and id still walks the index, in order.
		{"older page", AlarmFilter{Before: now, BeforeID: 5}, "alarms_started", true},
		{"older acknowledged page", AlarmFilter{State: AlarmAcknowledged, Before: now, BeforeID: 5}, "alarms_acknowledged", true},
		{"older resolved page", AlarmFilter{State: AlarmResolved, Before: now, BeforeID: 5}, "alarms_resolved", true},
		{"older waiting page", AlarmFilter{State: AlarmWaiting, Before: now, BeforeID: 5}, "alarms_started", true},
		{"older limited page, few alarms", AlarmFilter{Only: few, Before: now, BeforeID: 5}, "alarms_camera", false},
		{"older limited page, many alarms", AlarmFilter{Only: many, Before: now, BeforeID: 5}, "alarms_started", true},
		{"older camera page", AlarmFilter{CameraID: 1, Before: now, BeforeID: 5}, "alarms_camera", true},
		// Who has an alarm: nobody claims the motion, so History's Mine
		// reads only the user's own, in order (review B37-2).
		{"mine", AlarmFilter{Claimed: ClaimedMine, User: "sam"}, "alarms_claimed_by", true},
		{"older mine page", AlarmFilter{Claimed: ClaimedMine, User: "sam", Before: now, BeforeID: 5}, "alarms_claimed_by", true},
		{"mine, acknowledged", AlarmFilter{Claimed: ClaimedMine, User: "sam", State: AlarmAcknowledged}, "alarms_claimed_by", true},
		{"mine, limited", AlarmFilter{Claimed: ClaimedMine, User: "sam", Only: many}, "alarms_claimed_by", true},
		{"mine, in hand", AlarmFilter{Claimed: ClaimedMine, User: "sam", State: AlarmInHand, ByPriority: true}, "alarms_in_hand", true},
		{"others have", AlarmFilter{Claimed: ClaimedOthers, User: "sam"}, "alarms_claimed", true},
		{"older others page", AlarmFilter{Claimed: ClaimedOthers, User: "sam", Before: now, BeforeID: 5}, "alarms_claimed", true},
		{"others, resolved", AlarmFilter{Claimed: ClaimedOthers, User: "sam", State: AlarmResolved}, "alarms_resolved", true},
	} {
		plan := alarmsPlan(t, s, c.f)
		if !regexp.MustCompile(`INDEX `+c.index+`\b`).MatchString(plan) || c.sorted && strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s: %s", c.name, plan)
		}
	}
	// Every list works, whatever else it asks for.
	for _, state := range append([]string{""}, AlarmStates...) {
		for _, only := range []Restriction{nil, few, many} {
			for _, f := range []AlarmFilter{{}, {ByPriority: true}, {Unacked: true}, {CameraID: 1}, {PriorityMin: 3, Kinds: []string{"fire"}},
				{Claimed: ClaimedMine, User: "sam"}, {Claimed: ClaimedOthers, User: "sam", ByPriority: true}, {Claimed: ClaimedNobody, Unacked: true}} {
				f.State, f.Only = state, only
				if _, err := s.Alarms(ctx, f); err != nil {
					t.Errorf("%+v: %v", f, err)
				}
			}
		}
	}
}
