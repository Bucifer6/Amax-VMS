package store

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// AlarmName is one kind and source of alarm, such as a camera's own
// "Day activity" rule raising person alarms, with the cameras it came
// from and how many alarms there were.
type AlarmName struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	// Cameras are the cameras the alarms came from, lowest id first;
	// empty for alarms with no camera.
	Cameras []int64 `json:"camera_ids"`
	Count   int     `json:"count"`
	// Origin says what raised the alarms, as AlarmNameFilter.Origin
	// works it out, such as "camera" for the camera's own events; empty
	// without one.
	Origin string `json:"origin,omitempty"`
}

// AlarmNameFilter limits AlarmNames.
type AlarmNameFilter struct {
	// Only, when not nil, keeps to these cameras (and 0 for alarms with
	// no camera, when it lists 0).
	Only     Restriction
	CameraID int64
	// After and Before bound the start time; zero means no bound.
	After, Before time.Time
	// Origin, when not nil, says what raised an alarm of this kind and
	// source on this camera (0 for none). Names from different origins
	// are listed apart.
	Origin func(kind, source string, camera int64) string
}

// MaxAlarmNames is the most kinds and sources AlarmNames returns: the
// ones with the most alarms.
const MaxAlarmNames = 500

// AlarmNames returns each kind and source of alarm that started in f's
// time, with its cameras and count: most alarms first, then by kind and
// source.
func (s *Store) AlarmNames(ctx context.Context, f AlarmNameFilter) ([]AlarmName, error) {
	query := `SELECT kind, source, camera_id, COUNT(*) FROM alarms WHERE 1 = 1`
	var args []any
	if f.CameraID != 0 {
		query += ` AND camera_id = ?`
		args = append(args, f.CameraID)
	}
	if f.Only != nil {
		_, only := f.Only.sqlArgs()
		query += ` AND camera_id IN (SELECT value FROM json_each(?))`
		args = append(args, only)
	}
	if !f.After.IsZero() {
		query += ` AND started_at >= ?`
		args = append(args, f.After.UTC().UnixMilli())
	}
	if !f.Before.IsZero() {
		query += ` AND started_at < ?`
		args = append(args, f.Before.UTC().UnixMilli())
	}
	query += ` GROUP BY kind, source, camera_id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct{ kind, source, origin string }
	byName := map[key]*AlarmName{}
	for rows.Next() {
		var k key
		var cam int64
		var n int
		if err := rows.Scan(&k.kind, &k.source, &cam, &n); err != nil {
			return nil, err
		}
		if f.Origin != nil {
			k.origin = f.Origin(k.kind, k.source, cam)
		}
		a := byName[k]
		if a == nil {
			a = &AlarmName{Kind: k.kind, Source: k.source, Origin: k.origin, Cameras: []int64{}}
			byName[k] = a
		}
		a.Count += n
		if cam != 0 {
			a.Cameras = append(a.Cameras, cam)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]AlarmName, 0, len(byName))
	for _, a := range byName {
		slices.Sort(a.Cameras)
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b AlarmName) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Origin, b.Origin))
	})
	if len(out) > MaxAlarmNames {
		out = out[:MaxAlarmNames]
	}
	return out, nil
}
