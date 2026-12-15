package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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
	// ID stays the same when the template is renamed. The server sets it.
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Windows []RuleSchedule `json:"windows"`
}

// TemplateMove is a camera that SetRecordingTemplates moved to another
// template, because its own was renamed or removed.
type TemplateMove struct {
	CameraID int64  `json:"camera_id"`
	Camera   string `json:"camera"`
	From     string `json:"from"`
	// To is "" when the camera goes back to its own schedule.
	To string `json:"to"`
}

// Limits on recording templates.
const (
	MaxRecordingTemplates = 50
	MaxTemplateWindows    = 50
)

// ErrBadTemplate is wrapped by every recording template error.
var ErrBadTemplate = errors.New("invalid recording schedule")

// ErrTemplateInUse is wrapped when a template that cameras use is
// removed without saying where they go.
var ErrTemplateInUse = errors.New("recording schedule in use")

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
		if len(t.ID) > 40 {
			return nil, bad("%q has an id that is too long", name)
		}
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
		out = append(out, RecordingTemplate{ID: t.ID, Name: name, Windows: ws})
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
	return readTemplates(ctx, s.db)
}

func readTemplates(ctx context.Context, q queryRower) ([]RecordingTemplate, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, templatesKey).Scan(&v)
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
	for i := range out {
		if out[i].ID == "" {
			// Saved before templates had ids: derive one that stays put
			// until the next save stores it.
			sum := sha256.Sum256([]byte(strings.ToLower(out[i].Name)))
			out[i].ID = "sch_" + hex.EncodeToString(sum[:6])
		}
	}
	return out, nil
}

// SetRecordingTemplates replaces the templates. A template keeps its id
// when renamed, and its cameras follow the new name. Cameras on a removed
// template go where reassign says, by the removed template's name: to
// another template, or "" for their own schedule. Removing a template
// that cameras use without saying where they go fails with
// ErrTemplateInUse. It returns the templates and the cameras it moved.
func (s *Store) SetRecordingTemplates(ctx context.Context, ts []RecordingTemplate, reassign map[string]string) ([]RecordingTemplate, []TemplateMove, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	ts, _, moves, err := planTemplates(ctx, tx, ts, reassign)
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(ts)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, templatesKey, string(b)); err != nil {
		return nil, nil, err
	}
	for _, m := range moves {
		if _, err := tx.ExecContext(ctx, `UPDATE cameras SET record_template = ? WHERE id = ?`, m.To, m.CameraID); err != nil {
			return nil, nil, err
		}
	}
	return ts, moves, tx.Commit()
}

// querier reads from the database or a transaction.
type querier interface {
	queryRower
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// planTemplates works out what SetRecordingTemplates does, without
// changing anything: the templates as they will be saved, the ones saved
// now, and the cameras that move. It fails as SetRecordingTemplates
// does.
func planTemplates(ctx context.Context, q querier, ts []RecordingTemplate, reassign map[string]string) (_, old []RecordingTemplate, moves []TemplateMove, err error) {
	ts, err = CleanRecordingTemplates(ts)
	if err != nil {
		return nil, nil, nil, err
	}
	old, err = readTemplates(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	// Match each template to the one it was: by id, then by name.
	was := make([]int, len(ts))
	taken := make([]bool, len(old))
	for i := range ts {
		was[i] = -1
		if j := slices.IndexFunc(old, func(o RecordingTemplate) bool { return o.ID == ts[i].ID }); ts[i].ID != "" && j >= 0 && !taken[j] {
			was[i], taken[j] = j, true
		}
	}
	for i := range ts {
		if was[i] >= 0 {
			continue
		}
		if j := findTemplate(old, ts[i].Name); j >= 0 && !taken[j] {
			was[i], taken[j] = j, true
			continue
		}
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, nil, err
		}
		ts[i].ID = "sch_" + hex.EncodeToString(b)
	}
	// Where the cameras of each old template go.
	dest := make([]string, len(old))
	gone := make([]bool, len(old))
	for i, j := range was {
		if j >= 0 {
			ts[i].ID, dest[j] = old[j].ID, ts[i].Name
		}
	}
	for j := range old {
		if taken[j] {
			continue
		}
		to, ok := "", false
		for k, v := range reassign {
			if strings.EqualFold(strings.Join(strings.Fields(k), " "), old[j].Name) {
				to, ok = strings.Join(strings.Fields(v), " "), true
			}
		}
		if !ok {
			gone[j] = true
			continue
		}
		if to != "" {
			k := findTemplate(ts, to)
			if k < 0 {
				return nil, nil, nil, fmt.Errorf("%w: cameras on %q cannot move to %q: there is no schedule called that", ErrBadTemplate, old[j].Name, to)
			}
			to = ts[k].Name
		}
		dest[j] = to
	}
	rows, err := q.QueryContext(ctx, `SELECT id, name, record_template FROM cameras WHERE record_template != '' ORDER BY name, id`)
	if err != nil {
		return nil, nil, nil, err
	}
	inUse := map[int][]string{}
	for rows.Next() {
		var m TemplateMove
		if err := rows.Scan(&m.CameraID, &m.Camera, &m.From); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		switch j := findTemplate(old, m.From); {
		case j >= 0 && gone[j]:
			inUse[j] = append(inUse[j], m.Camera)
		case j >= 0:
			m.To = dest[j]
		case findTemplate(ts, m.From) >= 0:
			m.To = ts[findTemplate(ts, m.From)].Name
		}
		if m.To != m.From {
			moves = append(moves, m)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	for j := range old {
		if names := inUse[j]; len(names) > 0 {
			if len(names) > 5 {
				names = append(names[:5:5], fmt.Sprintf("%d more", len(names)-5))
			}
			return nil, nil, nil, fmt.Errorf("%w: %q is used by %s; move them to another schedule first", ErrTemplateInUse, old[j].Name, strings.Join(names, ", "))
		}
	}
	return ts, old, moves, nil
}

func findTemplate(ts []RecordingTemplate, name string) int {
	return slices.IndexFunc(ts, func(t RecordingTemplate) bool { return strings.EqualFold(t.Name, name) })
}
