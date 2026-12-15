package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestDataRecords(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	old := DataRecord{SourceID: 1, Text: "old", At: time.Now().Add(-48 * time.Hour)}
	if err := s.AddData(ctx, &old); err != nil {
		t.Fatal(err)
	}
	d := DataRecord{SourceID: 1, Fields: map[string]string{"plate": "AB12_CDE", "lane": " 1 ", "": "x"}, Cameras: []int64{3, 3, 2}}
	if err := s.AddData(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if d.Text != "lane: 1, plate: AB12_CDE" || len(d.Cameras) != 2 {
		t.Errorf("cleaned %+v", d)
	}
	if err := s.AddData(ctx, &DataRecord{SourceID: 1}); err == nil {
		t.Error("empty record saved")
	}
	for _, c := range []struct {
		q    DataQuery
		want int
	}{
		{DataQuery{}, 2}, {DataQuery{Text: "ab12_"}, 1}, {DataQuery{Text: "%"}, 0}, {DataQuery{CameraID: 3}, 1}, {DataQuery{CameraID: 9}, 0},
		{DataQuery{From: time.Now().Add(-time.Hour)}, 1}, {DataQuery{Before: d.ID}, 1},
		{DataQuery{Only: Restriction{2, 7}}, 1}, {DataQuery{Only: Restriction{7}}, 0}, {DataQuery{Only: Restriction{}}, 0},
	} {
		got, err := s.Data(ctx, c.q)
		if err != nil || len(got) != c.want {
			t.Errorf("%+v: %d records (%v), want %d", c.q, len(got), err, c.want)
		}
	}
	if n, _ := s.PruneData(ctx, time.Now().Add(-24*time.Hour)); n != 1 {
		t.Errorf("pruned %d", n)
	}
}

func TestAxisStyleRules(t *testing.T) {
	ok := []Rule{
		{Name: "b", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionHTTP, Method: "put", URL: "https://x/{camera_id}", Body: "{}", Headers: map[string]string{"X-Key": "1"}}}},
		{Name: "t", When: RuleTrigger{Event: RuleTime, Times: []string{"18:00", "06:30", "18:00"}}, Actions: []RuleAction{{Type: ActionRecord}}},
		{Name: "d", When: RuleTrigger{Event: RuleData, Match: " ab "}, Actions: []RuleAction{{Type: ActionMQTT, IntegrationID: 1, Topic: "a/{rule}"}, {Type: ActionSetPoint, PointID: 2, State: PointActive}}},
	}
	for i := range ok {
		if err := ok[i].Validate(); err != nil {
			t.Errorf("%s: %v", ok[i].Name, err)
		}
	}
	if len(ok[1].When.Times) != 2 || ok[1].Actions[0].Seconds != 60 || ok[2].When.Match != "ab" || ok[0].Actions[0].Method != "PUT" {
		t.Errorf("not cleaned: %+v", ok)
	}
	bad := []Rule{
		{Name: "no times", When: RuleTrigger{Event: RuleTime}, Actions: []RuleAction{{Type: ActionRecord}}},
		{Name: "bad time", When: RuleTrigger{Event: RuleTime, Times: []string{"25:00"}}, Actions: []RuleAction{{Type: ActionRecord}}},
		{Name: "header", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionHTTP, URL: "https://x", Headers: map[string]string{"X": "a\r\nB: c"}}}},
		{Name: "host", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionHTTP, URL: "https://x", Headers: map[string]string{"Host": "a"}}}},
		{Name: "patch", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionHTTP, Method: "PATCH", URL: "https://x"}}},
		{Name: "wild", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionMQTT, IntegrationID: 1, Topic: "a/#"}}},
		{Name: "long rec", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionRecord, Seconds: 7200}}},
		{Name: "host placeholder", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionHTTP, URL: "https://{text}.example/x"}}},
		{Name: "fault", When: RuleTrigger{Event: RuleButton}, Actions: []RuleAction{{Type: ActionSetPoint, PointID: 1, State: PointFault}}},
	}
	for _, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: saved", r.Name)
		}
	}
	tr := Rule{When: RuleTrigger{Event: RuleTime, Times: []string{"18:00"}, Schedule: &RuleSchedule{Days: []int{1}}}}
	if !tr.AtTime(time.Date(2026, 12, 14, 18, 0, 30, 0, time.UTC)) || tr.AtTime(time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)) {
		t.Error("AtTime")
	}
}

// TestDataPagesForRestrictedUsers checks that records of other cameras
// don't use up a restricted user's page, which made it look as if there
// were no more.
func TestDataPagesForRestrictedUsers(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	mine := DataRecord{SourceID: 1, Text: "gate", Cameras: []int64{1}}
	if err := s.AddData(ctx, &mine); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := s.AddData(ctx, &DataRecord{SourceID: 1, Text: "yard " + strconv.Itoa(i), Cameras: []int64{2}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Data(ctx, DataQuery{Limit: 3, Only: Restriction{1}})
	if err != nil || len(got) != 1 || got[0].ID != mine.ID {
		t.Fatalf("got %+v (%v), want the gate record on the first page", got, err)
	}
}
