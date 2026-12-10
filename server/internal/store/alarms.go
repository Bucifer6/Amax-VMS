package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Alarm is a period when a camera reported motion, tampering or an active input.
type Alarm struct {
	ID       int64      `json:"id"`
	CameraID int64      `json:"camera_id"`
	Kind     string     `json:"kind"`
	Source   string     `json:"source,omitempty"`
	Started  time.Time  `json:"started_at"`
	Ended    *time.Time `json:"ended_at,omitempty"`
	// Acked is when someone acknowledged it, and AckedBy who.
	Acked   *time.Time `json:"acked_at,omitempty"`
	AckedBy string     `json:"acked_by,omitempty"`
}

const alarmsSchema = `
CREATE TABLE IF NOT EXISTS alarms (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id  INTEGER NOT NULL,
	kind       TEXT NOT NULL,
	source     TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at   INTEGER,
	acked_at   INTEGER,
	acked_by   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS alarms_started ON alarms (started_at);
CREATE INDEX IF NOT EXISTS alarms_open ON alarms (camera_id, kind, source) WHERE ended_at IS NULL;
`

// StartAlarm records that an alarm began, unless the same one is already open.
// It returns the alarm, and false when it was already open.
func (s *Store) StartAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (Alarm, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Alarm{}, false, err
	}
	defer tx.Rollback()
	var open int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM alarms WHERE camera_id = ? AND kind = ? AND source = ? AND ended_at IS NULL`,
		cameraID, kind, source).Scan(&open)
	if err == nil {
		return Alarm{ID: open, CameraID: cameraID, Kind: kind, Source: source}, false, nil
	}
	if err != sql.ErrNoRows {
		return Alarm{}, false, err
	}
	at = at.UTC().Truncate(time.Millisecond)
	res, err := tx.ExecContext(ctx, `INSERT INTO alarms (camera_id, kind, source, started_at) VALUES (?, ?, ?, ?)`,
		cameraID, kind, source, at.UnixMilli())
	if err != nil {
		return Alarm{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Alarm{}, false, err
	}
	return Alarm{ID: id, CameraID: cameraID, Kind: kind, Source: source, Started: at}, true, tx.Commit()
}

// EndAlarm closes the open alarm, if there is one, and returns it.
func (s *Store) EndAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (Alarm, bool, error) {
	var a Alarm
	var started int64
	err := s.db.QueryRowContext(ctx, `SELECT id, started_at FROM alarms WHERE camera_id = ? AND kind = ? AND source = ? AND ended_at IS NULL`,
		cameraID, kind, source).Scan(&a.ID, &started)
	if err == sql.ErrNoRows {
		return Alarm{}, false, nil
	}
	if err != nil {
		return Alarm{}, false, err
	}
	at = at.UTC().Truncate(time.Millisecond)
	if at.UnixMilli() < started {
		at = time.UnixMilli(started).UTC()
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE alarms SET ended_at = ? WHERE id = ?`, at.UnixMilli(), a.ID); err != nil {
		return Alarm{}, false, err
	}
	a.CameraID, a.Kind, a.Source, a.Started, a.Ended = cameraID, kind, source, time.UnixMilli(started).UTC(), &at
	return a, true, nil
}

// CloseOpenAlarms ends every open alarm at the given time. The server
// calls it at start, since it can't know what happened while it was down.
func (s *Store) CloseOpenAlarms(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE alarms SET ended_at = MAX(started_at, ?) WHERE ended_at IS NULL`, at.UTC().UnixMilli())
	return err
}

// AlarmFilter picks which alarms Alarms lists. CameraID 0 means every camera.
type AlarmFilter struct {
	// Only, when not nil, keeps to these cameras.
	Only     Restriction
	CameraID int64
	// After and Before bound the start time; zero After means no bound.
	After, Before time.Time
	// Unacked lists only alarms nobody has acknowledged.
	Unacked bool
	Limit   int
}

// Alarms lists alarms that started before f.Before, newest first.
func (s *Store) Alarms(ctx context.Context, f AlarmFilter) ([]Alarm, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var after int64
	if !f.After.IsZero() {
		after = f.After.UTC().UnixMilli()
	}
	restrict, only := f.Only.sqlArgs()
	rows, err := s.db.QueryContext(ctx, `SELECT id, camera_id, kind, source, started_at, ended_at, acked_at, acked_by FROM alarms
		WHERE (? = 0 OR camera_id = ?) AND (? = 0 OR camera_id IN (SELECT value FROM json_each(?)))
		AND started_at < ? AND started_at >= ? AND (? = 0 OR acked_at IS NULL)
		ORDER BY started_at DESC, id DESC LIMIT ?`,
		f.CameraID, f.CameraID, restrict, only, f.Before.UTC().UnixMilli(), after, f.Unacked, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alarm{}
	for rows.Next() {
		var a Alarm
		var started int64
		var ended, acked sql.NullInt64
		if err := rows.Scan(&a.ID, &a.CameraID, &a.Kind, &a.Source, &started, &ended, &acked, &a.AckedBy); err != nil {
			return nil, err
		}
		if acked.Valid {
			t := time.UnixMilli(acked.Int64).UTC()
			a.Acked = &t
		}
		a.Started = time.UnixMilli(started).UTC()
		if ended.Valid {
			e := time.UnixMilli(ended.Int64).UTC()
			a.Ended = &e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AckAlarm records that a user acknowledged an alarm. It returns false when
// there is no such alarm or it was already acknowledged.
func (s *Store) AckAlarm(ctx context.Context, id int64, by string, at time.Time) (Alarm, bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE alarms SET acked_at = ?, acked_by = ? WHERE id = ? AND acked_at IS NULL`,
		at.UTC().UnixMilli(), by, id)
	if err != nil {
		return Alarm{}, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return Alarm{}, false, err
	}
	var a Alarm
	var started int64
	var ended, acked sql.NullInt64
	err = s.db.QueryRowContext(ctx, `SELECT id, camera_id, kind, source, started_at, ended_at, acked_at, acked_by FROM alarms WHERE id = ?`, id).
		Scan(&a.ID, &a.CameraID, &a.Kind, &a.Source, &started, &ended, &acked, &a.AckedBy)
	if err != nil {
		return Alarm{}, false, err
	}
	a.Started = time.UnixMilli(started).UTC()
	if ended.Valid {
		t := time.UnixMilli(ended.Int64).UTC()
		a.Ended = &t
	}
	t := time.UnixMilli(acked.Int64).UTC()
	a.Acked = &t
	return a, true, nil
}

// PruneAlarms deletes alarms that started before 'before'.
func (s *Store) PruneAlarms(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alarms WHERE started_at < ?`, before.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// EventPadding is how much recording around an alarm counts as part of
// it, so the moments before and after are kept with it.
const EventPadding = time.Minute

// AlarmRanges returns, by camera ID, the stretches alarms cover, padded by
// EventPadding; an alarm still going runs to now.
func (s *Store) AlarmRanges(ctx context.Context) (map[int64][][2]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT camera_id, started_at, ended_at FROM alarms`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][][2]time.Time{}
	now := time.Now()
	for rows.Next() {
		var cam, started int64
		var ended sql.NullInt64
		if err := rows.Scan(&cam, &started, &ended); err != nil {
			return nil, err
		}
		end := now
		if ended.Valid {
			end = time.UnixMilli(ended.Int64)
		}
		out[cam] = append(out[cam], [2]time.Time{time.UnixMilli(started).Add(-EventPadding), end.Add(EventPadding)})
	}
	return out, rows.Err()
}

// AlarmCamera returns the camera an alarm belongs to, or ErrNotFound.
func (s *Store) AlarmCamera(ctx context.Context, id int64) (int64, error) {
	var cam int64
	err := s.db.QueryRowContext(ctx, `SELECT camera_id FROM alarms WHERE id = ?`, id).Scan(&cam)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return cam, err
}
