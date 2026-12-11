package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// RecordingTemplate is a named weekly recording plan, such as "Office
// hours" or "Nights and weekends", that cameras pick. A camera records
// while any of its windows is open; a template with no windows never
// records. Changing a template changes every camera using it.
type RecordingTemplate struct {
	Name    string         `json:"name"`
	Windows []RuleSchedule `json:"windows"`
}

// Limits on recording templates.
const (
	MaxRecordingTemplates = 50
	MaxTemplateWindows    = 50
)

// ErrBadTemplate is wrapped by every recording template error.
var ErrBadTemplate = errors.New("invalid recording schedule")

const templatesKey = "recording_templates"

// CleanRecordingTemplates checks templates: names trimmed and unique,
// windows valid.
func CleanRecordingTemplates(ts []RecordingTemplate) ([]RecordingTemplate, error) {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrBadTemplate, fmt.Sprintf(format, a...))
	}
	if len(ts) > MaxRecordingTemplates {
		return nil, bad("at most %d recording schedules", MaxRecordingTemplates)
	}
	out := make([]RecordingTemplate, 0, len(ts))
	seen := map[string]bool{}
	for _, t := range ts {
		name := strings.Join(strings.Fields(t.Name), " ")
		if name == "" || len([]rune(name)) > 60 {
			return nil, bad("a schedule needs a name of up to 60 characters")
		}
		if seen[strings.ToLower(name)] {
			return nil, bad("two schedules are called %q", name)
		}
		seen[strings.ToLower(name)] = true
		if len(t.Windows) > MaxTemplateWindows {
			return nil, bad("%q has more than %d time windows", name, MaxTemplateWindows)
		}
		ws := make([]RuleSchedule, 0, len(t.Windows))
		for _, w := range t.Windows {
			w.Days = slices.Clone(w.Days)
			if err := w.Validate(); err != nil {
				return nil, bad("%q: %v", name, err)
			}
			ws = append(ws, w)
		}
		out = append(out, RecordingTemplate{Name: name, Windows: ws})
	}
	slices.SortFunc(out, func(a, b RecordingTemplate) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// Contains reports whether the template records at t.
func (t RecordingTemplate) Contains(at time.Time) bool {
	for i := range t.Windows {
		if t.Windows[i].Contains(at) {
			return true
		}
	}
	return false
}

// RecordingTemplates returns the recording templates, by name.
func (s *Store) RecordingTemplates(ctx context.Context) ([]RecordingTemplate, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, templatesKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return []RecordingTemplate{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RecordingTemplate
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []RecordingTemplate{}
	}
	return out, nil
}

// SetRecordingTemplates replaces the templates. Cameras using a template
// that is no longer there go back to their own schedule.
func (s *Store) SetRecordingTemplates(ctx context.Context, ts []RecordingTemplate) ([]RecordingTemplate, error) {
	ts, err := CleanRecordingTemplates(ts)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(ts)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, templatesKey, string(b)); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, record_template FROM cameras WHERE record_template != ''`)
	if err != nil {
		return nil, err
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		if findTemplate(ts, name) < 0 {
			gone = append(gone, id)
		}
	}
	rows.Close()
	for _, id := range gone {
		if _, err := tx.ExecContext(ctx, `UPDATE cameras SET record_template = '' WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	return ts, tx.Commit()
}

func findTemplate(ts []RecordingTemplate, name string) int {
	return slices.IndexFunc(ts, func(t RecordingTemplate) bool { return strings.EqualFold(t.Name, name) })
}
