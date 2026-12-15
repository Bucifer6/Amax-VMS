package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// Health areas: what a problem on the health page is about, and what a
// "health.problem" or "health.resolved" rule can pick (RuleTrigger.Kinds).
const (
	HealthCameras      = "cameras"
	HealthRecording    = "recording"
	HealthStorage      = "storage"
	HealthIntegrations = "integrations"
	HealthAccess       = "access"
	HealthServer       = "server"
	HealthTime         = "time"
	HealthCertificate  = "certificate"
	HealthBackup       = "backup"
)

// HealthAreas lists the health areas.
var HealthAreas = []string{HealthCameras, HealthRecording, HealthStorage, HealthIntegrations, HealthAccess,
	HealthServer, HealthTime, HealthCertificate, HealthBackup}

const lastBackupKey = "last_backup"

// healthRaisedKey keeps the problems the health monitor raised. A
// settings backup leaves it out: they are this server's problems at this
// moment, not settings.
const healthRaisedKey = "health_raised"

// RaisedHealthProblem is a problem the health monitor raised and that had
// not cleared, kept so a restart neither raises it again, with its
// messages, nor forgets to say when it clears.
type RaisedHealthProblem struct {
	Key            string    `json:"key"`
	Severity       string    `json:"severity"`
	Area           string    `json:"area"`
	Title          string    `json:"title"`
	Since          time.Time `json:"since"`
	CameraID       int64     `json:"camera_id,omitempty"`
	IntegrationID  int64     `json:"integration_id,omitempty"`
	AccessSystemID int64     `json:"access_system_id,omitempty"`
	// Cameras are those linked to an integration or access system.
	Cameras []int64 `json:"cameras,omitempty"`
}

// RaisedHealthProblems returns the problems the health monitor had
// raised, in the order they were saved.
func (s *Store) RaisedHealthProblems(ctx context.Context) ([]RaisedHealthProblem, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, healthRaisedKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RaisedHealthProblem
	err = json.Unmarshal([]byte(v), &out)
	return out, err
}

// SetRaisedHealthProblems replaces the problems the health monitor has
// raised.
func (s *Store) SetRaisedHealthProblems(ctx context.Context, list []RaisedHealthProblem) error {
	if len(list) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, healthRaisedKey)
		return err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, healthRaisedKey, string(b))
	return err
}

// LastBackup returns when a settings backup was last made from the app;
// zero for never. Backups made before the time was kept are found in the
// audit log, once.
func (s *Store) LastBackup(ctx context.Context) (time.Time, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, lastBackupKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		var at sql.NullInt64
		if err := s.db.QueryRowContext(ctx, `SELECT MAX(at) FROM audit WHERE action = 'settings.backup'`).Scan(&at); err != nil {
			return time.Time{}, err
		}
		var ms int64
		if at.Valid {
			ms = at.Int64 * 1000
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, lastBackupKey, strconv.FormatInt(ms, 10)); err != nil {
			return time.Time{}, err
		}
		v = strconv.FormatInt(ms, 10)
	} else if err != nil {
		return time.Time{}, err
	}
	ms, _ := strconv.ParseInt(v, 10, 64)
	if ms <= 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(ms).UTC(), nil
}

// SetLastBackup records that a settings backup was made at at.
func (s *Store) SetLastBackup(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		lastBackupKey, strconv.FormatInt(at.UTC().UnixMilli(), 10))
	return err
}

// LastDoorEvents returns when each access system's doors last had an
// event, by system id. Systems with none are left out.
func (s *Store) LastDoorEvents(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.system_id, (SELECT MAX(e.at) FROM door_events e WHERE e.door_id = d.id) FROM doors d`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var sys int64
		var at sql.NullInt64
		if err := rows.Scan(&sys, &at); err != nil {
			return nil, err
		}
		if !at.Valid {
			continue
		}
		if t := time.UnixMilli(at.Int64).UTC(); t.After(out[sys]) {
			out[sys] = t
		}
	}
	return out, rows.Err()
}
