package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Event preferences say which events an operator wants brought to their
// attention, so six cameras' worth of motion does not bury the alarms
// that matter. Every event is still recorded and searchable; these only
// decide what the app shows, sounds or pops up for that user.
//
// A user's own preferences win; without them the admin's default for the
// user's role applies; without that, the built-in default.

// Event delivery levels, quietest first.
const (
	// LevelLog keeps the event in history and search only.
	LevelLog = "log"
	// LevelShow lists it in the Event monitor and colours Focus.
	LevelShow = "show"
	// LevelSound also plays an alert sound.
	LevelSound = "sound"
	// LevelPopup also brings the camera up on screen.
	LevelPopup = "popup"
)

func validLevel(l string) bool {
	return l == LevelLog || l == LevelShow || l == LevelSound || l == LevelPopup
}

// EventPrefs are one user's (or one role's) choices.
type EventPrefs struct {
	// Kinds maps an event kind (motion, person, tamper, fire, offline...)
	// to its level.
	Kinds map[string]string `json:"kinds"`
	// Other is the level for kinds not in Kinds, such as a class taught
	// on site.
	Other string `json:"other"`
	// Cameras and Groups limit events to those cameras and camera
	// groups; both empty means every camera. Events not tied to a camera
	// (doors, panel points) are not limited by them.
	Cameras []int64  `json:"cameras"`
	Groups  []string `json:"groups"`
	// MinPriority hides events below a priority: 0 or 1 shows all,
	// 2 hides low (raw motion), 3 shows only high and critical, 4 only
	// critical (fire, panic, operator alarms).
	MinPriority int `json:"min_priority"`
}

// DefaultEventPrefs are quiet: raw motion is logged only, detections are
// listed, alarms sound, and life-safety and operator alarms pop up.
func DefaultEventPrefs() EventPrefs {
	return EventPrefs{
		Kinds: map[string]string{
			"motion":        LevelLog,
			"person":        LevelShow,
			"vehicle":       LevelShow,
			"object":        LevelShow,
			"line_crossing": LevelShow,
			"intrusion":     LevelSound,
			"loitering":     LevelShow,
			"crowd":         LevelShow,
			"left_object":   LevelSound,
			"tamper":        LevelSound,
			"input":         LevelSound,
			"door_forced":   LevelSound,
			"door_held":     LevelShow,
			"access_denied": LevelShow,
			"rule":          LevelSound,
			"manual":        LevelPopup,
			"fire":          LevelPopup,
			"smoke":         LevelPopup,
			"heat":          LevelPopup,
			"call_point":    LevelPopup,
			"sprinkler":     LevelSound,
			"panic":         LevelPopup,
			"intruder":      LevelSound,
			"pir":           LevelShow,
			"contact":       LevelShow,
			"fault":         LevelShow,
			"technical":     LevelShow,
			"offline":       LevelShow,
		},
		Other:       LevelShow,
		Cameras:     []int64{},
		Groups:      []string{},
		MinPriority: 0,
	}
}

// Validate checks the preferences are well formed.
func (p EventPrefs) Validate() error {
	if len(p.Kinds) > 300 {
		return fmt.Errorf("too many event kinds")
	}
	for k, l := range p.Kinds {
		if k == "" || len(k) > 64 {
			return fmt.Errorf("event kind names must be 1 to 64 characters")
		}
		if !validLevel(l) {
			return fmt.Errorf("level for %q must be log, show, sound or popup", k)
		}
	}
	if p.Other != "" && !validLevel(p.Other) {
		return fmt.Errorf("other must be log, show, sound or popup")
	}
	if len(p.Cameras) > 10000 {
		return fmt.Errorf("too many cameras")
	}
	if len(p.Groups) > 500 {
		return fmt.Errorf("too many groups")
	}
	for _, g := range p.Groups {
		if len(g) > 128 {
			return fmt.Errorf("group names must be at most 128 characters")
		}
	}
	if p.MinPriority < 0 || p.MinPriority > 4 {
		return fmt.Errorf("min_priority must be 0 to 4")
	}
	return nil
}

// normal fills empty fields so clients always get lists and a level.
func (p EventPrefs) normal() EventPrefs {
	if p.Kinds == nil {
		p.Kinds = map[string]string{}
	}
	if p.Other == "" {
		p.Other = LevelShow
	}
	if p.Cameras == nil {
		p.Cameras = []int64{}
	}
	if p.Groups == nil {
		p.Groups = []string{}
	}
	return p
}

const eventPrefsSchema = `
CREATE TABLE IF NOT EXISTS event_prefs (
	user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	prefs   TEXT NOT NULL
);
`

const eventDefaultsKey = "event_prefs_defaults"

// Where a user's effective preferences came from.
const (
	PrefsMine    = "mine"
	PrefsRole    = "role"
	PrefsBuiltIn = "built-in"
)

// EventDefaults returns the admin's default preferences by role; a role
// missing from the map uses DefaultEventPrefs.
func (s *Store) EventDefaults(ctx context.Context) (map[Role]EventPrefs, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, eventDefaultsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return map[Role]EventPrefs{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[Role]EventPrefs{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return map[Role]EventPrefs{}, nil
	}
	for r, p := range m {
		if !r.Valid() || p.Validate() != nil {
			delete(m, r)
			continue
		}
		m[r] = p.normal()
	}
	return m, nil
}

// SetEventDefaults saves the default preferences by role. When
// resetUsers is true, users of those roles lose their own choices and
// follow the new defaults.
func (s *Store) SetEventDefaults(ctx context.Context, m map[Role]EventPrefs, resetUsers bool) error {
	for r, p := range m {
		if !r.Valid() {
			return ErrBadRole
		}
		if err := p.Validate(); err != nil {
			return fmt.Errorf("%s: %w", r, err)
		}
		m[r] = p.normal()
	}
	b, _ := json.Marshal(m)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, eventDefaultsKey, string(b)); err != nil {
		return err
	}
	if resetUsers {
		for r := range m {
			if _, err := tx.ExecContext(ctx, `DELETE FROM event_prefs WHERE user_id IN (SELECT id FROM users WHERE role = ?)`, string(r)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// RoleEventPrefs is the default a user of role r starts with, and where
// it comes from (PrefsRole or PrefsBuiltIn).
func (s *Store) RoleEventPrefs(ctx context.Context, r Role) (EventPrefs, string, error) {
	m, err := s.EventDefaults(ctx)
	if err != nil {
		return EventPrefs{}, "", err
	}
	if p, ok := m[r]; ok {
		return p, PrefsRole, nil
	}
	return DefaultEventPrefs(), PrefsBuiltIn, nil
}

// EventPrefsFor returns a user's effective preferences and where they
// come from: PrefsMine, PrefsRole or PrefsBuiltIn.
func (s *Store) EventPrefsFor(ctx context.Context, userID int64, r Role) (EventPrefs, string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT prefs FROM event_prefs WHERE user_id = ?`, userID).Scan(&v)
	if err == nil {
		var p EventPrefs
		if json.Unmarshal([]byte(v), &p) == nil && p.Validate() == nil {
			return p.normal(), PrefsMine, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return EventPrefs{}, "", err
	}
	return s.RoleEventPrefs(ctx, r)
}

// SetEventPrefs saves a user's own preferences.
func (s *Store) SetEventPrefs(ctx context.Context, userID int64, p EventPrefs) (EventPrefs, error) {
	if err := p.Validate(); err != nil {
		return EventPrefs{}, err
	}
	p = p.normal()
	b, _ := json.Marshal(p)
	res, err := s.db.ExecContext(ctx, `INSERT INTO event_prefs (user_id, prefs) SELECT id, ? FROM users WHERE id = ? ON CONFLICT(user_id) DO UPDATE SET prefs = excluded.prefs`, string(b), userID)
	if err != nil {
		return EventPrefs{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return EventPrefs{}, ErrNotFound
	}
	return p, nil
}

// ClearEventPrefs drops a user's own preferences, so the role default
// applies again.
func (s *Store) ClearEventPrefs(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM event_prefs WHERE user_id = ?`, userID)
	return err
}
