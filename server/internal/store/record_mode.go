package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Recording modes: what video a camera keeps while it records.
const (
	// RecordContinuous keeps all video.
	RecordContinuous = ""
	// RecordMotion keeps the video around motion, detections and alarms.
	RecordMotion = "motion"
	// RecordDetections keeps the video around detections and alarms
	// only, not plain motion: for busy scenes such as trees or traffic.
	RecordDetections = "detections"
)

// Buffers kept around events by cameras that record on motion.
const (
	DefaultPreEventSeconds  = 10
	DefaultPostEventSeconds = 30
	MaxEventBuffer          = 600
)

// ErrBadRecordMode is returned for an unknown recording mode or a buffer
// outside 0 to MaxEventBuffer seconds.
var ErrBadRecordMode = errors.New(`record_mode is "" (all the time), "motion" or "detections"; buffers run from 0 to 600 seconds`)

// ValidRecordMode reports whether m is a recording mode.
func ValidRecordMode(m string) bool {
	return m == RecordContinuous || m == RecordMotion || m == RecordDetections
}

// OnEvents reports whether the camera keeps only the video around events.
func (c Camera) OnEvents() bool {
	return c.RecordMode == RecordMotion || c.RecordMode == RecordDetections
}

// PreEvent is how much video before an event the camera keeps.
func (c Camera) PreEvent() time.Duration {
	if c.PreEventSeconds > 0 {
		return time.Duration(c.PreEventSeconds) * time.Second
	}
	return DefaultPreEventSeconds * time.Second
}

// PostEvent is how much video after an event the camera keeps.
func (c Camera) PostEvent() time.Duration {
	if c.PostEventSeconds > 0 {
		return time.Duration(c.PostEventSeconds) * time.Second
	}
	return DefaultPostEventSeconds * time.Second
}

// NewCameraDefaults sets what a newly added camera starts with: it
// records on motion, keeps only the main (full resolution) stream, and
// the server watches it for motion (and people and vehicles, when it has
// a detection model), so motion recording works whether or not the
// camera sends its own motion events.
func NewCameraDefaults(c *Camera) {
	c.RecordMode = RecordMotion
	c.RecordStreams = "hi"
	c.Analytics = &Analytics{Motion: true, Sensitivity: 5, Objects: true, Zones: []Zone{}}
}

// EventSpan is when an alarm on a camera ran.
type EventSpan struct {
	Kind       string
	Start, End time.Time
}

// EventSpans lists, by camera, the alarms that ran at or after since; an
// alarm still going ends now.
func (s *Store) EventSpans(ctx context.Context, since time.Time) (map[int64][]EventSpan, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT camera_id, kind, started_at, ended_at FROM alarms WHERE ended_at IS NULL OR ended_at >= ?`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]EventSpan{}
	now := time.Now()
	for rows.Next() {
		var cam, started int64
		var kind string
		var ended sql.NullInt64
		if err := rows.Scan(&cam, &kind, &started, &ended); err != nil {
			return nil, err
		}
		end := now
		if ended.Valid {
			end = time.UnixMilli(ended.Int64)
		}
		out[cam] = append(out[cam], EventSpan{Kind: kind, Start: time.UnixMilli(started), End: end})
	}
	return out, rows.Err()
}

const recordingWindowsSchema = `
CREATE TABLE IF NOT EXISTS recording_windows (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id INTEGER NOT NULL,
	from_at   INTEGER NOT NULL,
	until_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS recording_windows_until ON recording_windows (until_at);
`

// AddRecordingWindow notes that a camera was made to record, by an
// operator or a rule, from from until until. A camera that records on
// motion keeps that video as it keeps events, and recording still to
// come carries on after a restart.
func (s *Store) AddRecordingWindow(ctx context.Context, cameraID int64, from, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO recording_windows (camera_id, from_at, until_at) VALUES (?, ?, ?)`,
		cameraID, from.UnixMilli(), until.UnixMilli())
	return err
}

// EndRecordingWindows ends a camera's recording windows still running at
// at, when recording on demand is stopped early.
func (s *Store) EndRecordingWindows(ctx context.Context, cameraID int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE recording_windows SET until_at = max(from_at, ?) WHERE camera_id = ? AND until_at > ?`,
		at.UnixMilli(), cameraID, at.UnixMilli())
	return err
}

// RecordingWindows lists, by camera, the recording windows that run
// until since or later.
func (s *Store) RecordingWindows(ctx context.Context, since time.Time) (map[int64][][2]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT camera_id, from_at, until_at FROM recording_windows WHERE until_at >= ? ORDER BY from_at`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][][2]time.Time{}
	for rows.Next() {
		var cam, from, until int64
		if err := rows.Scan(&cam, &from, &until); err != nil {
			return nil, err
		}
		out[cam] = append(out[cam], [2]time.Time{time.UnixMilli(from), time.UnixMilli(until)})
	}
	return out, rows.Err()
}

// PruneRecordingWindows deletes recording windows that ended before
// before, once their video has gone.
func (s *Store) PruneRecordingWindows(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM recording_windows WHERE until_at < ?`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
