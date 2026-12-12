package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const clocksSchema = `
CREATE TABLE IF NOT EXISTS camera_clocks (
	camera_id  INTEGER PRIMARY KEY REFERENCES cameras(id) ON DELETE CASCADE,
	sync       INTEGER NOT NULL DEFAULT 1,
	offset_ms  INTEGER,
	checked_at INTEGER NOT NULL DEFAULT 0,
	set_at     INTEGER NOT NULL DEFAULT 0,
	method     TEXT NOT NULL DEFAULT '',
	tz_applied TEXT NOT NULL DEFAULT '',
	error      TEXT NOT NULL DEFAULT ''
);
`

// Ways the server keeps a camera's clock.
const (
	// ClockNTP: the camera sets its clock from the server's NTP service.
	ClockNTP = "ntp"
	// ClockDirect: the server sets the camera's clock itself, by ONVIF,
	// whenever it has drifted.
	ClockDirect = "direct"
)

// TimeSync says how the server keeps cameras' clocks on its own.
type TimeSync struct {
	// Mode is "auto" (cameras use the server as their NTP server when it
	// answers NTP, else the server sets their clocks directly), "direct"
	// (always set directly) or "off" (only measure).
	Mode string `json:"mode"`
	// IntervalMinutes is how often every camera is checked.
	IntervalMinutes int `json:"interval_minutes"`
	// MaxDriftSeconds is how far a camera may be out before the server
	// sets its clock directly.
	MaxDriftSeconds int `json:"max_drift_seconds"`
	// SetTimeZone gives cameras the server's time zone too, so the time
	// they print on the picture is the server's local time.
	SetTimeZone bool `json:"set_time_zone"`
}

// Time sync modes.
const (
	TimeSyncAuto   = "auto"
	TimeSyncDirect = "direct"
	TimeSyncOff    = "off"
)

const timeSyncKey = "time_sync"

// DefaultTimeSync is used until an admin changes it: on, checking hourly.
func DefaultTimeSync() TimeSync {
	return TimeSync{Mode: TimeSyncAuto, IntervalMinutes: 60, MaxDriftSeconds: 2, SetTimeZone: true}
}

// ErrBadTimeSync is wrapped by every time sync settings error.
var ErrBadTimeSync = errors.New("invalid camera clock settings")

// Check fills in defaults and checks the settings.
func (t *TimeSync) Check() error {
	switch t.Mode {
	case "":
		t.Mode = TimeSyncAuto
	case TimeSyncAuto, TimeSyncDirect, TimeSyncOff:
	default:
		return fmt.Errorf("%w: mode must be auto, direct or off", ErrBadTimeSync)
	}
	if t.IntervalMinutes == 0 {
		t.IntervalMinutes = 60
	}
	if t.IntervalMinutes < 5 || t.IntervalMinutes > 24*60 {
		return fmt.Errorf("%w: check cameras every 5 to 1440 minutes", ErrBadTimeSync)
	}
	if t.MaxDriftSeconds == 0 {
		t.MaxDriftSeconds = 2
	}
	if t.MaxDriftSeconds < 1 || t.MaxDriftSeconds > 300 {
		return fmt.Errorf("%w: allowed drift is 1 to 300 seconds", ErrBadTimeSync)
	}
	return nil
}

// TimeSync returns the camera clock settings.
func (s *Store) TimeSync(ctx context.Context) (TimeSync, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, timeSyncKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultTimeSync(), nil
	}
	if err != nil {
		return TimeSync{}, err
	}
	t := DefaultTimeSync()
	if err := json.Unmarshal([]byte(v), &t); err != nil {
		return TimeSync{}, err
	}
	if t.Check() != nil {
		return DefaultTimeSync(), nil
	}
	return t, nil
}

// SetTimeSync saves the camera clock settings.
func (s *Store) SetTimeSync(ctx context.Context, t TimeSync) (TimeSync, error) {
	if err := t.Check(); err != nil {
		return TimeSync{}, err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return TimeSync{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, timeSyncKey, string(b))
	return t, err
}

// CameraClock is what the server last saw of one camera's clock.
type CameraClock struct {
	CameraID int64 `json:"camera_id"`
	// Sync is false when an admin has told the server to leave this
	// camera's clock alone; it is still measured.
	Sync bool `json:"sync"`
	// OffsetMs is the camera's clock minus the server's, when last
	// checked; nil before the first check or when it could not be read.
	OffsetMs *int64 `json:"offset_ms"`
	// CheckedAt is when the camera was last checked; zero means never.
	CheckedAt time.Time `json:"checked_at"`
	// SetAt is when the server last set the camera's clock or NTP server.
	SetAt time.Time `json:"set_at"`
	// Method is how the clock is kept: ClockNTP, ClockDirect or "" when
	// the server has not changed it.
	Method string `json:"method"`
	// TZApplied is the time zone the server last gave the camera.
	TZApplied string `json:"-"`
	// Error says why the last check or change failed; "" when it worked.
	Error string `json:"error"`
}

func unixOrZero(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

func zeroOrUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// CameraClocks returns the clock state of every camera, including
// cameras never checked (with Sync true).
func (s *Store) CameraClocks(ctx context.Context) ([]CameraClock, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, COALESCE(k.sync, 1), k.offset_ms, COALESCE(k.checked_at, 0), COALESCE(k.set_at, 0),
		COALESCE(k.method, ''), COALESCE(k.tz_applied, ''), COALESCE(k.error, '')
		FROM cameras c LEFT JOIN camera_clocks k ON k.camera_id = c.id ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CameraClock{}
	for rows.Next() {
		var k CameraClock
		var off sql.NullInt64
		var checked, set int64
		if err := rows.Scan(&k.CameraID, &k.Sync, &off, &checked, &set, &k.Method, &k.TZApplied, &k.Error); err != nil {
			return nil, err
		}
		if off.Valid {
			v := off.Int64
			k.OffsetMs = &v
		}
		k.CheckedAt, k.SetAt = unixOrZero(checked), unixOrZero(set)
		out = append(out, k)
	}
	return out, rows.Err()
}

// CameraClock returns one camera's clock state.
func (s *Store) CameraClock(ctx context.Context, cameraID int64) (CameraClock, error) {
	all, err := s.CameraClocks(ctx)
	if err != nil {
		return CameraClock{}, err
	}
	for _, k := range all {
		if k.CameraID == cameraID {
			return k, nil
		}
	}
	return CameraClock{}, ErrNotFound
}

// SaveCameraClock records a camera's clock state, keeping its Sync
// setting as it is.
func (s *Store) SaveCameraClock(ctx context.Context, k CameraClock) error {
	var off any
	if k.OffsetMs != nil {
		off = *k.OffsetMs
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO camera_clocks (camera_id, offset_ms, checked_at, set_at, method, tz_applied, error)
		SELECT ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM cameras WHERE id = ?)
		ON CONFLICT(camera_id) DO UPDATE SET offset_ms = excluded.offset_ms, checked_at = excluded.checked_at,
		set_at = excluded.set_at, method = excluded.method, tz_applied = excluded.tz_applied, error = excluded.error`,
		k.CameraID, off, zeroOrUnix(k.CheckedAt), zeroOrUnix(k.SetAt), k.Method, k.TZApplied, k.Error, k.CameraID)
	return err
}

// SetCameraClockSync turns keeping one camera's clock on or off.
func (s *Store) SetCameraClockSync(ctx context.Context, cameraID int64, on bool) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO camera_clocks (camera_id, sync) SELECT ?, ? WHERE EXISTS (SELECT 1 FROM cameras WHERE id = ?)
		ON CONFLICT(camera_id) DO UPDATE SET sync = excluded.sync`, cameraID, on, cameraID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
