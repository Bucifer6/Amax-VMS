package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Event history retention, in days: how long alarms and their notes,
// door events, external data and the footage search index are kept.
// Alarms in an incident are kept as long as the incident.
const (
	// DefaultHistoryDays is how long history is kept, when it follows the
	// video, while video is kept until the disk needs the space.
	DefaultHistoryDays = 365
	MinHistoryDays     = 7
	MaxHistoryDays     = 3660
)

// ErrBadHistoryRetention means a history retention was out of range.
var ErrBadHistoryRetention = fmt.Errorf("keep event history for %d to %d days, or 0 to keep it as long as video", MinHistoryDays, MaxHistoryDays)

const historySettingsKey = "history_settings"

// HistorySettings says how long event history is kept.
type HistorySettings struct {
	// RetentionDays is how many days history is kept. 0, the default,
	// keeps it as long as any camera keeps video (see Days).
	RetentionDays int `json:"retention_days"`
}

// Check reports whether the settings are allowed.
func (h HistorySettings) Check() error {
	if h.RetentionDays != 0 && (h.RetentionDays < MinHistoryDays || h.RetentionDays > MaxHistoryDays) {
		return ErrBadHistoryRetention
	}
	return nil
}

// Days is how many days history is kept, given the server's video
// retention (0 or less: until the disk needs the space) and the cameras'
// own; 0 means it is not deleted. Following the video, history lasts as
// long as the camera that keeps video longest; with video kept until the
// disk is full, DefaultHistoryDays. Either way a camera that keeps only
// its events' video after a while (KeepAllDays) needs their alarms as
// long as that video, so history is kept at least that long, and not
// deleted while such a camera keeps video until the disk is full.
func (h HistorySettings) Days(videoDays int, cams []Camera) int {
	days := h.RetentionDays
	if days <= 0 {
		days = videoDays
		if days <= 0 {
			days = DefaultHistoryDays
		}
		for _, c := range cams {
			days = max(days, c.RetentionDays)
		}
	}
	for _, c := range cams {
		if c.KeepAllDays <= 0 || c.RecordingOff {
			continue
		}
		video := c.RetentionDays
		if video <= 0 {
			video = videoDays
		}
		if video <= 0 {
			return 0
		}
		days = max(days, video)
	}
	return days
}

// HistorySettings returns how long event history is kept.
func (s *Store) HistorySettings(ctx context.Context) (HistorySettings, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, historySettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return HistorySettings{}, nil
	}
	if err != nil {
		return HistorySettings{}, err
	}
	var h HistorySettings
	if json.Unmarshal([]byte(raw), &h) != nil || h.Check() != nil {
		// Damaged settings follow the video rather than deleting
		// history early.
		return HistorySettings{}, nil
	}
	return h, nil
}

// SetHistorySettings saves how long event history is kept. Errors:
// ErrBadHistoryRetention.
func (s *Store) SetHistorySettings(ctx context.Context, h HistorySettings) error {
	if err := h.Check(); err != nil {
		return err
	}
	b, _ := json.Marshal(h)
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, historySettingsKey, string(b))
	return err
}
