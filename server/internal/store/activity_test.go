package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// addRows inserts alarms straight into the table, many at a time: kind,
// source, start and end (zero for still going) on camera cam.
func addRows(t *testing.T, s *Store, cam int64, rows ...activityRow) {
	t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		var end sql.NullInt64
		if !r.end.IsZero() {
			end = sql.NullInt64{Int64: r.end.UnixMilli(), Valid: true}
		}
		if _, err := tx.Exec(`INSERT INTO alarms (camera_id, kind, source, started_at, ended_at, priority) VALUES (?, ?, ?, ?, ?, ?)`,
			cam, r.kind, r.source, r.start.UnixMilli(), end, DefaultPriority(r.kind)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

type activityRow struct {
	kind, source string
	start, end   time.Time
}

func TestActivitySpansMergeAndClip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	from, to := day, day.Add(24*time.Hour)
	now := day.Add(15 * time.Hour)
	at := func(h, m, sec int) time.Time {
		return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second)
	}
	addRows(t, s, 1,
		// Across midnight: started the evening before.
		activityRow{"motion", "server", day.Add(-2 * time.Minute), at(0, 3, 0)},
		// Two periods 1 s apart join; the next, 3 s later, does not.
		activityRow{"motion", "server", at(9, 0, 0), at(9, 0, 10)},
		activityRow{"motion", "server", at(9, 0, 11), at(9, 0, 20)},
		activityRow{"motion", "server", at(9, 0, 23), at(9, 0, 30)},
		// Overlapping people join, and a period inside another adds nothing.
		activityRow{"person", "server", at(10, 0, 0), at(10, 1, 0)},
		activityRow{"person", "server", at(10, 0, 30), at(10, 2, 0)},
		activityRow{"person", "server", at(10, 0, 40), at(10, 0, 50)},
		// A vehicle at the same time is a period of its own.
		activityRow{"vehicle", "server", at(10, 0, 30), at(10, 0, 45)},
		// A line crossed is a moment.
		activityRow{"line_crossing", "Gate", at(11, 0, 0), at(11, 0, 0)},
		// Still going: ends now.
		activityRow{"motion", "server", at(14, 59, 0), time.Time{}},
		// Alarms that need acknowledging are listed apart.
		activityRow{"tamper", "", at(12, 0, 0), at(12, 0, 5)},
		activityRow{"input", "1", at(13, 0, 0), time.Time{}},
		activityRow{"motion", "server", at(9, 30, 0), at(9, 31, 0)},
		// The day before, and another camera, are left out.
		activityRow{"motion", "server", day.Add(-time.Hour), day.Add(-50 * time.Minute)},
	)
	addRows(t, s, 2, activityRow{"motion", "server", at(9, 0, 0), at(9, 5, 0)})

	got, err := s.ActivitySpans(ctx, Camera{ID: 1, RecordMode: RecordMotion}, from, to, now)
	if err != nil {
		t.Fatal(err)
	}
	type span struct {
		kind       string
		start, end time.Time
		open       bool
	}
	want := []span{
		{"motion", day, at(0, 3, 0), false},
		{"motion", at(9, 0, 0), at(9, 0, 20), false},
		{"motion", at(9, 0, 23), at(9, 0, 30), false},
		{"motion", at(9, 30, 0), at(9, 31, 0), false},
		{"person", at(10, 0, 0), at(10, 2, 0), false},
		{"vehicle", at(10, 0, 30), at(10, 0, 45), false},
		{"line_crossing", at(11, 0, 0), at(11, 0, 0), false},
		{"motion", at(14, 59, 0), now, true},
	}
	if len(got.Spans) != len(want) {
		t.Fatalf("got %d spans, want %d: %+v", len(got.Spans), len(want), got.Spans)
	}
	for i, w := range want {
		g := got.Spans[i]
		if g.Kind != w.kind || !g.Start.Equal(w.start) || !g.End.Equal(w.end) || g.Open != w.open || !g.Kept {
			t.Errorf("span %d: got %+v, want %+v", i, g, w)
		}
	}
	if got.Truncated || got.CameraMotion {
		t.Errorf("truncated %v, camera motion %v", got.Truncated, got.CameraMotion)
	}
	if len(got.Alarms) != 2 || got.Alarms[0].Kind != "input" || got.Alarms[0].End != nil || got.Alarms[1].Kind != "tamper" || got.Alarms[1].End == nil ||
		got.Alarms[1].Priority != DefaultPriority("tamper") {
		t.Errorf("alarms: %+v", got.Alarms)
	}

	// A window inside the day clips the periods to it.
	got, _ = s.ActivitySpans(ctx, Camera{ID: 1}, at(9, 0, 5), at(10, 0, 40), now)
	if len(got.Spans) != 5 || !got.Spans[0].Start.Equal(at(9, 0, 5)) || !got.Spans[3].End.Equal(at(10, 0, 40)) || !got.Spans[4].End.Equal(at(10, 0, 40)) {
		t.Errorf("clipped: %+v", got.Spans)
	}
	if len(got.Alarms) != 0 {
		t.Errorf("clipped alarms: %+v", got.Alarms)
	}
}

// A busy day has more than the 1000 motion rows the alarms list gives:
// all of them come back, the morning's too.
func TestActivitySpansBusyDay(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var rows []activityRow
	for i := range 1500 {
		start := day.Add(time.Duration(i) * 10 * time.Second)
		rows = append(rows, activityRow{"motion", "VideoSource_1", start, start.Add(3 * time.Second)})
	}
	// A burst of short motion every second for a minute is one period.
	for i := range 60 {
		start := day.Add(6*time.Hour + time.Duration(i)*time.Second)
		rows = append(rows, activityRow{"motion", "VideoSource_1", start, start.Add(500 * time.Millisecond)})
	}
	addRows(t, s, 1, rows...)
	got, err := s.ActivitySpans(ctx, Camera{ID: 1, RecordMode: RecordDetections}, day, day.Add(24*time.Hour), day.Add(25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Spans) != 1501 || got.Truncated {
		t.Fatalf("got %d spans (truncated %v), want 1501", len(got.Spans), got.Truncated)
	}
	if !got.Spans[0].Start.Equal(day) || !got.Spans[1500].End.Equal(day.Add(6*time.Hour+59*time.Second+500*time.Millisecond)) {
		t.Errorf("first %+v, last %+v", got.Spans[0], got.Spans[1500])
	}
	// The camera sent the motion itself, and keeps only detections' video.
	if !got.CameraMotion || got.Spans[0].Kept {
		t.Errorf("camera motion %v, kept %v", got.CameraMotion, got.Spans[0].Kept)
	}
	if yes, err := s.ReportsMotion(ctx, 1, day); err != nil || !yes {
		t.Errorf("reports motion: %v %v", yes, err)
	}
	if yes, _ := s.ReportsMotion(ctx, 2, day); yes {
		t.Error("camera 2 reports motion")
	}
	// Motion from before the camera kept only detections' video was kept.
	got, _ = s.ActivitySpans(ctx, Camera{ID: 1, RecordMode: RecordDetections, RecordModeSince: day.Add(time.Hour)}, day, day.Add(30*time.Minute), day.Add(25*time.Hour))
	if len(got.Spans) == 0 || !got.Spans[0].Kept {
		t.Errorf("motion before detections only: %+v", got.Spans)
	}
}

func TestActivitySpansCaps(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var rows []activityRow
	for i := range MaxActivitySpans + 10 {
		start := day.Add(time.Duration(i) * 4 * time.Second)
		rows = append(rows, activityRow{"motion", "server", start, start.Add(time.Second)})
	}
	for i := range MaxActivityAlarms + 5 {
		start := day.Add(time.Duration(i) * time.Minute)
		rows = append(rows, activityRow{"tamper", "", start, start.Add(time.Second)})
	}
	addRows(t, s, 1, rows...)
	got, err := s.ActivitySpans(ctx, Camera{ID: 1}, day, day.Add(24*time.Hour), day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Spans) != MaxActivitySpans || len(got.Alarms) != MaxActivityAlarms || !got.Truncated {
		t.Fatalf("spans %d, alarms %d, truncated %v", len(got.Spans), len(got.Alarms), got.Truncated)
	}
	// The alarms are the newest.
	if !got.Alarms[0].Start.Equal(day.Add(time.Duration(MaxActivityAlarms+4) * time.Minute)) {
		t.Errorf("first alarm %v", got.Alarms[0].Start)
	}
	// Activity that started more than 6 hours before the window is not
	// read, so the query stays on the camera's index.
	addRows(t, s, 3, activityRow{"motion", "server", day.Add(-7 * time.Hour), day.Add(time.Hour)})
	if got, _ := s.ActivitySpans(ctx, Camera{ID: 3}, day, day.Add(2*time.Hour), day.Add(24*time.Hour)); len(got.Spans) != 0 {
		t.Errorf("long period read: %+v", got.Spans)
	}
	// An empty or backward window has nothing.
	if got, err := s.ActivitySpans(ctx, Camera{ID: 1}, day, day, day); err != nil || len(got.Spans) != 0 || got.Spans == nil {
		t.Errorf("empty window: %+v %v", got, err)
	}
}
