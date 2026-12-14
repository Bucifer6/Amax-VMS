package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// reportFixture is a store with a few days of alarms handled in known ways.
type reportFixture struct {
	s          *Store
	f          ReportFilter
	camA, camB int64
	ids        []int64 // the in-range alarms, oldest first
}

func newReportFixture(t *testing.T) reportFixture {
	t.Helper()
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	zone := time.FixedZone("TST", 2*60*60)
	day := func(d, h, m, sec int) time.Time { return time.Date(2026, 12, d, h, m, sec, 0, zone) }
	fx := reportFixture{s: s, f: ReportFilter{After: day(1, 0, 0, 0), Before: day(4, 0, 0, 0), Zone: zone, Now: day(4, 0, 0, 0)}}
	for i, name := range []string{"Gate", "Yard"} {
		c := Camera{Name: name, DeviceURL: "http://10.0.0." + string(rune('1'+i)) + "/onvif/device_service"}
		if err := s.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			fx.camA = c.ID
		} else {
			fx.camB = c.ID
		}
	}
	start := func(cam int64, kind, source string, at time.Time) int64 {
		t.Helper()
		a, _, err := s.StartAlarm(ctx, cam, kind, source, at)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start(fx.camA, "motion", "before", day(1, 0, 0, 0).Add(-time.Second))
	start(fx.camA, "motion", "after", day(4, 0, 0, 0))

	// Three alarms within ten minutes on the gate.
	a1 := start(fx.camA, "motion", "one", day(1, 10, 0, 0))
	_, _, err = s.AcknowledgeAlarm(ctx, a1, "sam", "", day(1, 10, 0, 30))
	check(err)
	_, _, _, err = s.ResolveAlarm(ctx, a1, "sam", "false_environment", "", day(1, 10, 2, 0))
	check(err)
	a2 := start(fx.camA, "motion", "two", day(1, 10, 5, 0))
	_, _, err = s.AcknowledgeAlarm(ctx, a2, "jo", "", day(1, 10, 6, 0))
	check(err)
	_, _, _, err = s.ResolveAlarm(ctx, a2, "jo", "genuine", "", day(1, 10, 10, 0))
	check(err)
	a3 := start(fx.camA, "fire", "three", day(1, 10, 9, 59))
	_, _, err = s.AcknowledgeAlarm(ctx, a3, "sam", "", day(1, 10, 10, 9))
	check(err)
	// One still waiting, one snoozed and escalated twice.
	a4 := start(fx.camB, "tamper", "four", day(2, 23, 30, 0))
	a5 := start(fx.camB, "tamper", "five", day(3, 1, 0, 0))
	_, _, err = s.SnoozeAlarm(ctx, a5, "jo", 60, "", fx.f.Now.Add(-time.Minute))
	check(err)
	_, err = s.db.Exec(`UPDATE alarms SET escalations = 2 WHERE id = ?`, a5)
	check(err)
	// An alarm with no camera, resolved with no outcome.
	a6 := start(0, "rule", "six", day(3, 12, 0, 0))
	_, _, _, err = s.ResolveAlarm(ctx, a6, "sam", "", "", day(3, 12, 10, 0))
	check(err)
	fx.ids = []int64{a1, a2, a3, a4, a5, a6}
	return fx
}

func TestAlarmReport(t *testing.T) {
	fx := newReportFixture(t)
	rep, err := fx.s.AlarmReport(context.Background(), fx.f)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals != (ReportTotals{Alarms: 6, Acknowledged: 4, Resolved: 3, Escalated: 1, Waiting: 1, FalseAlarms: 1}) {
		t.Errorf("totals: %+v", rep.Totals)
	}
	if rep.TimeZone != "TST" || rep.Truncated || !rep.After.Equal(fx.f.After) || !rep.Before.Equal(fx.f.Before) {
		t.Errorf("header: %s %v %v %v", rep.TimeZone, rep.Truncated, rep.After, rep.Before)
	}
	want := func(name string, got any, want string) {
		t.Helper()
		b, _ := json.Marshal(got)
		if string(b) != want {
			t.Errorf("%s:\n got %s\nwant %s", name, b, want)
		}
	}
	want("by_priority", rep.ByPriority, `{"1":2,"2":0,"3":3,"4":1}`)
	want("by_kind", rep.ByKind, `[{"kind":"motion","count":2},{"kind":"tamper","count":2},{"kind":"fire","count":1},{"kind":"rule","count":1}]`)
	want("by_disposition", rep.ByDisposition, `[{"code":"genuine","label":"Genuine: police or keyholder called","count":1},`+
		`{"code":"false_environment","label":"False alarm: weather, animals or light","count":1},{"code":"","label":"No outcome given","count":1}]`)
	want("false_alarm_rate", rep.FalseAlarmRate, `0.3333`)
	want("by_day", rep.ByDay, `[{"day":"2026-12-01","count":3,"by_priority":{"1":2,"2":0,"3":0,"4":1}},`+
		`{"day":"2026-12-02","count":1,"by_priority":{"1":0,"2":0,"3":1,"4":0}},`+
		`{"day":"2026-12-03","count":2,"by_priority":{"1":0,"2":0,"3":2,"4":0}}]`)
	want("by_hour", rep.ByHour, `[0,1,0,0,0,0,0,0,0,0,3,0,1,0,0,0,0,0,0,0,0,0,0,1]`)
	want("top_cameras", rep.TopCameras, `[{"camera_id":1,"name":"Gate","count":3,"false_alarms":1},{"camera_id":2,"name":"Yard","count":2,"false_alarms":0}]`)
	// Acknowledged after 30, 60, 10 and 600 seconds (resolving acknowledges).
	want("time_to_ack", rep.TimeToAck, `{"median_seconds":45,"p90_seconds":438,"count":4,"by_priority":{`+
		`"1":{"median_seconds":45,"p90_seconds":57,"count":2},"2":{"median_seconds":null,"p90_seconds":null,"count":0},`+
		`"3":{"median_seconds":600,"p90_seconds":600,"count":1},"4":{"median_seconds":10,"p90_seconds":10,"count":1}}}`)
	want("time_to_resolve", rep.TimeToResolve.Durations, `{"median_seconds":300,"p90_seconds":540,"count":3}`)
	want("operators", rep.Operators, `[{"username":"sam","acknowledged":3,"resolved":2,"median_ack_seconds":30},`+
		`{"username":"jo","acknowledged":1,"resolved":1,"median_ack_seconds":60}]`)
	// 6 alarms over 3 days (432 periods of 10 minutes); 3 in 10 minutes
	// from 10:00 on the first day.
	want("alarm_rate", rep.AlarmRate, `{"average_per_10_minutes":0.01,"peak_per_10_minutes":3,"peak_at":"2026-12-01T08:00:00Z"}`)
}

func TestAlarmReportScopeAndLimits(t *testing.T) {
	fx := newReportFixture(t)
	ctx := context.Background()

	// A user who sees only the yard counts only its alarms.
	f := fx.f
	f.Only = Restriction{fx.camB}
	rep, err := fx.s.AlarmReport(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Alarms != 2 || len(rep.TopCameras) != 1 || rep.TopCameras[0].CameraID != fx.camB || len(rep.Operators) != 0 ||
		rep.FalseAlarmRate != nil || rep.TimeToAck.Count != 0 || rep.TimeToAck.MedianSeconds != nil {
		t.Errorf("only the yard: %+v", rep)
	}

	// None: an empty report that still has every day and hour.
	f.Only = Restriction{}
	rep, err = fx.s.AlarmReport(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rep)
	if rep.Totals.Alarms != 0 || len(rep.ByDay) != 3 || rep.ByDay[0].Count != 0 || len(rep.ByHour) != 24 ||
		rep.ByKind == nil || rep.ByDisposition == nil || rep.TopCameras == nil || rep.Operators == nil ||
		rep.AlarmRate.PeakAt != nil || rep.AlarmRate.PeakPer10Minutes != 0 {
		t.Errorf("no cameras: %s", b)
	}

	// The newest alarms are kept when there are too many.
	f = fx.f
	f.Limit = 2
	rep, err = fx.s.AlarmReport(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Truncated || rep.Totals.Alarms != 2 || rep.ByDay[2].Count != 2 {
		t.Errorf("limited: truncated %v, %+v", rep.Truncated, rep.Totals)
	}
	for limit, want := range map[int]bool{2: true, 5: true, 6: false, 0: false} {
		f.Limit = limit
		if got, err := fx.s.ReportTruncated(ctx, f); err != nil || got != want {
			t.Errorf("limit %d: truncated %v %v, want %v", limit, got, err, want)
		}
	}

	// Each alarm, newest first, with what it was and how it went.
	var got []ReportAlarm
	truncated, err := fx.s.EachReportAlarm(ctx, fx.f, func(a ReportAlarm) error {
		got = append(got, a)
		return nil
	})
	if err != nil || truncated || len(got) != 6 {
		t.Fatalf("each: %v %v %d", err, truncated, len(got))
	}
	for i, a := range got {
		if a.ID != fx.ids[5-i] {
			t.Errorf("row %d is alarm %d, want %d", i, a.ID, fx.ids[5-i])
		}
	}
	first, waiting, snoozed, noCamera := got[5], got[2], got[1], got[0]
	if secs, ok := first.SecondsToAck(); !ok || secs != 30 || first.CameraName != "Gate" || first.Priority != PriorityLow || !first.FalseAlarm() {
		t.Errorf("first: %+v", first)
	}
	if secs, ok := first.SecondsToResolve(); !ok || secs != 120 {
		t.Errorf("first resolved after %v %v", secs, ok)
	}
	if !waiting.Waiting || snoozed.Waiting || snoozed.Escalations != 2 || noCamera.CameraName != "" || noCamera.Disposition != "" || noCamera.FalseAlarm() {
		t.Errorf("waiting %+v, snoozed %+v, no camera %+v", waiting, snoozed, noCamera)
	}
	if _, ok := waiting.SecondsToAck(); ok {
		t.Error("an alarm nobody acknowledged has a time to acknowledge")
	}
}

func TestPercentile(t *testing.T) {
	for _, c := range []struct {
		in       []float64
		med, p90 float64
	}{
		{[]float64{7}, 7, 7},
		{[]float64{10, 20}, 15, 19},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 5.5, 9.1},
	} {
		d := summarise(c.in)
		if *d.MedianSeconds != c.med || *d.P90Seconds != c.p90 || d.Count != len(c.in) {
			t.Errorf("%v: median %v, p90 %v", c.in, *d.MedianSeconds, *d.P90Seconds)
		}
	}
	if d := summarise(nil); d.MedianSeconds != nil || d.P90Seconds != nil || d.Count != 0 {
		t.Errorf("none: %+v", d)
	}
}

// Motion and detections need no acknowledgement, so a report never counts
// them as waiting, however long ago they started.
func TestAlarmReportDetectionsDontWait(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, kind := range []string{"motion", "person", "vehicle", "line_crossing", "intrusion"} {
		if _, _, err := s.StartAlarm(ctx, 1, kind, "", now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	f := ReportFilter{After: now.Add(-2 * time.Hour), Before: now, Zone: time.UTC, Now: now}
	rep, err := s.AlarmReport(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Alarms != 5 || rep.Totals.Waiting != 1 {
		t.Fatalf("totals %+v, want 5 alarms and only the intrusion waiting", rep.Totals)
	}
	if _, err := s.EachReportAlarm(ctx, f, func(a ReportAlarm) error {
		if a.Waiting != (a.Kind == "intrusion") {
			t.Errorf("%s waiting %v", a.Kind, a.Waiting)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
