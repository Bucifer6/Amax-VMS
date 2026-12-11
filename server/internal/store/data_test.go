package store

import (
	"context"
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
	for q, want := range map[DataQuery]int{
		{}: 2, {Text: "ab12_"}: 1, {Text: "%"}: 0, {CameraID: 3}: 1, {CameraID: 9}: 0,
		{From: time.Now().Add(-time.Hour)}: 1, {Before: d.ID}: 1,
	} {
		got, err := s.Data(ctx, q)
		if err != nil || len(got) != want {
			t.Errorf("%+v: %d records (%v), want %d", q, len(got), err, want)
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
