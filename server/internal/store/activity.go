package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

// What a camera's timeline shows for a window: when motion and the
// detections ran (activityKinds), joined into periods per kind, and the
// alarms that wait for acknowledging.
const (
	// MaxActivityWindow is the longest window ActivitySpans reads.
	MaxActivityWindow = 7 * 24 * time.Hour
	// MaxActivitySpans and MaxActivityAlarms cap one window's answer.
	MaxActivitySpans  = 20_000
	MaxActivityAlarms = 1000
	// ActivityGap joins periods of one kind less than this apart, so a
	// camera that flickers between motion and none reads as one period.
	ActivityGap = 2 * time.Second
	// ActivityLookBack is how long before a window an activity may have
	// started and still be read. Bounding the start keeps the query on
	// the camera's index; activity still going after longer is missed.
	ActivityLookBack = 6 * time.Hour
	// maxActivityRows stops a window with an endless flood of rows
	// being read to the end; what was read is returned, truncated.
	maxActivityRows = 500_000
)

// ActivitySpan is a period of one kind of activity on a camera.
type ActivitySpan struct {
	Kind  string    `json:"kind"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Kept is false for plain motion on a camera that keeps only the
	// video around detections: the sweep deletes that video.
	Kept bool `json:"kept"`
	// Open is true when the period was still going when it was read; it
	// ends then.
	Open bool `json:"open,omitempty"`
}

// ActivityAlarm is an alarm of a kind that needs acknowledging, as a
// timeline marks it.
type ActivityAlarm struct {
	ID    int64     `json:"id"`
	Kind  string    `json:"kind"`
	Start time.Time `json:"start"`
	// End is nil while the alarm is going on.
	End      *time.Time `json:"end"`
	Priority int        `json:"priority"`
}

// Activity is what ActivitySpans returns for one camera and window.
type Activity struct {
	// Spans are the periods of activity, by start, clipped to the window.
	Spans []ActivitySpan
	// Alarms are the other alarms that ran in the window, newest first.
	Alarms []ActivityAlarm
	// Truncated is true when there was more than the caps let through.
	Truncated bool
	// CameraMotion is true when the camera itself reported motion in the
	// window, rather than the server's own motion detection.
	CameraMotion bool
}

// activityKindsJSON is activityKinds for json_each.
var activityKindsJSON = func() string {
	b, _ := json.Marshal(activityKinds)
	return string(b)
}()

// ActivitySpans reads the activity and alarms of cam that ran between
// from and to: those that started before to (and no more than
// ActivityLookBack before from) and ended after from, or are still
// going, which end at now. Periods of one kind that overlap or are less
// than ActivityGap apart are joined, then clipped to the window. At most
// MaxActivitySpans periods and MaxActivityAlarms alarms come back.
func (s *Store) ActivitySpans(ctx context.Context, cam Camera, from, to, now time.Time) (Activity, error) {
	out := Activity{Spans: []ActivitySpan{}, Alarms: []ActivityAlarm{}}
	if !from.Before(to) {
		return out, nil
	}
	lo, hi := from.Add(-ActivityLookBack).UTC().UnixMilli(), to.UTC().UnixMilli()
	after := from.UTC().UnixMilli()
	// Plain motion on a camera that keeps only detections' video, since
	// it started to, is not kept.
	swept := func(sp ActivitySpan) bool {
		return sp.Kind == "motion" && cam.RecordMode == RecordDetections && sp.End.After(cam.RecordModeSince)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT kind, source, started_at, ended_at FROM alarms INDEXED BY alarms_camera
		WHERE camera_id = ? AND started_at >= ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)
		AND kind IN (SELECT value FROM json_each(?))
		ORDER BY started_at, id`, cam.ID, lo, hi, after, activityKindsJSON)
	if err != nil {
		return Activity{}, err
	}
	open := map[string]*ActivitySpan{}
	flush := func(sp *ActivitySpan) {
		if sp.Start.Before(from) {
			sp.Start = from
		}
		if sp.End.After(to) {
			sp.End = to
		}
		if sp.End.Before(sp.Start) {
			return
		}
		sp.Kept = !swept(*sp)
		out.Spans = append(out.Spans, *sp)
	}
	read := 0
	for rows.Next() {
		if read++; read > maxActivityRows || len(out.Spans) >= MaxActivitySpans {
			out.Truncated = true
			break
		}
		var kind, source string
		var started int64
		var ended sql.NullInt64
		if err := rows.Scan(&kind, &source, &started, &ended); err != nil {
			rows.Close()
			return Activity{}, err
		}
		if kind == "motion" && source != serverSource {
			out.CameraMotion = true
		}
		start, end, going := time.UnixMilli(started).UTC(), now.UTC(), true
		if ended.Valid {
			end, going = time.UnixMilli(ended.Int64).UTC(), false
		}
		if end.Before(start) {
			end = start
		}
		if !end.After(from) {
			// Still going, but "now" is before the window.
			continue
		}
		cur := open[kind]
		if cur != nil && !start.After(cur.End.Add(ActivityGap)) {
			if !end.Before(cur.End) {
				cur.End, cur.Open = end, going
			}
			continue
		}
		if cur != nil {
			flush(cur)
		}
		open[kind] = &ActivitySpan{Kind: kind, Start: start, End: end, Open: going}
	}
	if err := rows.Close(); err != nil {
		return Activity{}, err
	}
	if err := rows.Err(); err != nil {
		return Activity{}, err
	}
	for _, sp := range open {
		flush(sp)
	}
	slices.SortStableFunc(out.Spans, func(a, b ActivitySpan) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return slices.Index(activityKinds, a.Kind) - slices.Index(activityKinds, b.Kind)
	})
	if len(out.Spans) > MaxActivitySpans {
		out.Spans, out.Truncated = out.Spans[:MaxActivitySpans], true
	}

	alarms, err := s.db.QueryContext(ctx, `SELECT id, kind, started_at, ended_at, priority FROM alarms INDEXED BY alarms_camera
		WHERE camera_id = ? AND started_at >= ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)
		AND kind NOT IN (SELECT value FROM json_each(?))
		ORDER BY started_at DESC, id DESC LIMIT ?`, cam.ID, lo, hi, after, activityKindsJSON, MaxActivityAlarms+1)
	if err != nil {
		return Activity{}, err
	}
	defer alarms.Close()
	for alarms.Next() {
		var a ActivityAlarm
		var started int64
		var ended sql.NullInt64
		if err := alarms.Scan(&a.ID, &a.Kind, &started, &ended, &a.Priority); err != nil {
			return Activity{}, err
		}
		if len(out.Alarms) == MaxActivityAlarms {
			out.Truncated = true
			break
		}
		a.Start = time.UnixMilli(started).UTC()
		if ended.Valid {
			e := time.UnixMilli(ended.Int64).UTC()
			a.End = &e
		} else if !now.After(from) {
			continue
		}
		if a.Priority < PriorityLow || a.Priority > PriorityCritical {
			a.Priority = DefaultPriority(a.Kind)
		}
		out.Alarms = append(out.Alarms, a)
	}
	return out, alarms.Err()
}

// serverSource is the source of the server's own analytics' alarms
// (analytics.Source); anything else came from the camera.
const serverSource = "server"

// ReportsMotion reports whether a camera itself (not the server's own
// motion detection) sent motion since a time.
func (s *Store) ReportsMotion(ctx context.Context, cameraID int64, since time.Time) (bool, error) {
	var yes bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM alarms INDEXED BY alarms_camera
		WHERE camera_id = ? AND started_at >= ? AND kind = 'motion' AND source != ?)`, cameraID, since.UTC().UnixMilli(), serverSource).Scan(&yes)
	return yes, err
}
