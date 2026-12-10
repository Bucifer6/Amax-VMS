package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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
	// ClaimedBy is the operator dealing with it, since Claimed, so others
	// know it is in hand before it is acknowledged.
	Claimed   *time.Time `json:"claimed_at,omitempty"`
	ClaimedBy string     `json:"claimed_by,omitempty"`
	// RuleID is the rule whose response plan applies, if any.
	RuleID int64 `json:"rule_id,omitempty"`
	// Notes and Plan are filled in only for a single alarm (AlarmNotes,
	// and the rule's plan).
	Notes []AlarmNote `json:"notes,omitempty"`
	Plan  []string    `json:"plan,omitempty"`
}

// AlarmNote is something an operator wrote about an alarm.
type AlarmNote struct {
	ID   int64     `json:"id"`
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Text string    `json:"text"`
}

// MaxAlarmNote is the longest note, in characters.
const MaxAlarmNote = 2000

// ErrBadNote means a note was empty or too long.
var ErrBadNote = errors.New("a note must be 1 to 2000 characters")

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
CREATE TABLE IF NOT EXISTS alarm_notes (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	alarm_id INTEGER NOT NULL REFERENCES alarms(id) ON DELETE CASCADE,
	at       INTEGER NOT NULL,
	author   TEXT NOT NULL,
	text     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS alarm_notes_alarm ON alarm_notes (alarm_id);
`

// alarmColumns are the columns scanAlarm reads, in order.
const alarmColumns = `id, camera_id, kind, source, started_at, ended_at, acked_at, acked_by, claimed_at, claimed_by, rule_id`

func scanAlarm(row scanner) (Alarm, error) {
	var a Alarm
	var started int64
	var ended, acked, claimed sql.NullInt64
	if err := row.Scan(&a.ID, &a.CameraID, &a.Kind, &a.Source, &started, &ended, &acked, &a.AckedBy, &claimed, &a.ClaimedBy, &a.RuleID); err != nil {
		return Alarm{}, err
	}
	a.Started = time.UnixMilli(started).UTC()
	for _, v := range []struct {
		n   sql.NullInt64
		dst **time.Time
	}{{ended, &a.Ended}, {acked, &a.Acked}, {claimed, &a.Claimed}} {
		if v.n.Valid {
			t := time.UnixMilli(v.n.Int64).UTC()
			*v.dst = &t
		}
	}
	return a, nil
}

// Alarm returns one alarm, or ErrNotFound.
func (s *Store) Alarm(ctx context.Context, id int64) (Alarm, error) {
	a, err := scanAlarm(s.db.QueryRowContext(ctx, `SELECT `+alarmColumns+` FROM alarms WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, ErrNotFound
	}
	return a, err
}

// SetAlarmRule records which rule's response plan applies to an alarm,
// unless one already does.
func (s *Store) SetAlarmRule(ctx context.Context, id, ruleID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE alarms SET rule_id = ? WHERE id = ? AND rule_id = 0`, ruleID, id)
	return err
}

// ClaimAlarm records that a user is dealing with an alarm, or with
// release that they no longer are. Anyone may take over a claim; only an
// unacknowledged alarm can be claimed.
func (s *Store) ClaimAlarm(ctx context.Context, id int64, by string, release bool, at time.Time) (Alarm, error) {
	var res sql.Result
	var err error
	if release {
		res, err = s.db.ExecContext(ctx, `UPDATE alarms SET claimed_at = NULL, claimed_by = '' WHERE id = ?`, id)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE alarms SET claimed_at = ?, claimed_by = ? WHERE id = ? AND acked_at IS NULL`,
			at.UTC().UnixMilli(), by, id)
	}
	if err != nil {
		return Alarm{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err == nil {
			err = ErrNotFound
		}
		return Alarm{}, err
	}
	return s.Alarm(ctx, id)
}

// AddAlarmNote adds an operator's note to an alarm.
func (s *Store) AddAlarmNote(ctx context.Context, id int64, by, text string, at time.Time) (AlarmNote, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > MaxAlarmNote {
		return AlarmNote{}, ErrBadNote
	}
	if _, err := s.AlarmCamera(ctx, id); err != nil {
		return AlarmNote{}, err
	}
	at = at.UTC().Truncate(time.Millisecond)
	res, err := s.db.ExecContext(ctx, `INSERT INTO alarm_notes (alarm_id, at, author, text) VALUES (?, ?, ?, ?)`,
		id, at.UnixMilli(), by, text)
	if err != nil {
		return AlarmNote{}, err
	}
	nid, err := res.LastInsertId()
	return AlarmNote{ID: nid, At: at, By: by, Text: text}, err
}

// AlarmNotes lists an alarm's notes, oldest first.
func (s *Store) AlarmNotes(ctx context.Context, id int64) ([]AlarmNote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, author, text FROM alarm_notes WHERE alarm_id = ? ORDER BY at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlarmNote{}
	for rows.Next() {
		var n AlarmNote
		var at int64
		if err := rows.Scan(&n.ID, &at, &n.By, &n.Text); err != nil {
			return nil, err
		}
		n.At = time.UnixMilli(at).UTC()
		out = append(out, n)
	}
	return out, rows.Err()
}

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
	rows, err := s.db.QueryContext(ctx, `SELECT `+alarmColumns+` FROM alarms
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
		a, err := scanAlarm(rows)
		if err != nil {
			return nil, err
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
	a, err := s.Alarm(ctx, id)
	return a, err == nil, err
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
