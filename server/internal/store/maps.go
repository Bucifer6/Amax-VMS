package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Map is a site plan with cameras placed on it and drawings over it.
type Map struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Width   int       `json:"width"`
	Height  int       `json:"height"`
	Updated time.Time `json:"updated_at"`
	// HasImage is false until a plan image is uploaded.
	HasImage bool       `json:"has_image"`
	Layout   *MapLayout `json:"layout,omitempty"`
}

// MapLayout is what is drawn on a map. Positions are fractions of the
// plan's width and height, from 0 to 1, so they survive a new image.
type MapLayout struct {
	Cameras []MapCamera `json:"cameras"`
	Shapes  []MapShape  `json:"shapes"`
	Devices []MapDevice `json:"devices"`
}

// MapDevice is an icon on a plan: a detector, door, sign or other symbol.
// Linked to a point or door, it shows that point's state (flashing red
// when active); clicking it opens its cameras.
type MapDevice struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Icon names the symbol, such as smoke, call_point, exit or
	// extinguisher; the app draws it.
	Icon  string `json:"icon"`
	Label string `json:"label,omitempty"`
	Color string `json:"color,omitempty"`
	// Size scales the icon, from 0.5 to 4; 0 means 1.
	Size    float64 `json:"size,omitempty"`
	PointID int64   `json:"point_id,omitempty"`
	DoorID  int64   `json:"door_id,omitempty"`
	// Cameras open when it is clicked; empty uses the point's or door's.
	Cameras []int64 `json:"cameras,omitempty"`
}

// MapCamera places a camera, pointing Angle degrees clockwise from up.
type MapCamera struct {
	CameraID int64   `json:"camera_id"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Angle    float64 `json:"angle"`
}

// MapShape is a line, rectangle, zone or text label.
type MapShape struct {
	Type   string       `json:"type"`
	Points [][2]float64 `json:"points"`
	Text   string       `json:"text,omitempty"`
	Color  string       `json:"color,omitempty"`
}

const (
	maxMapShapes  = 2000
	maxMapPoints  = 500
	maxMapDevices = 2000
)

// Validate checks a layout before it is saved.
func (l *MapLayout) Validate() error {
	if len(l.Shapes) > maxMapShapes {
		return fmt.Errorf("a map can hold at most %d drawings", maxMapShapes)
	}
	in := func(v float64) bool { return !math.IsNaN(v) && v >= 0 && v <= 1 }
	seen := map[int64]bool{}
	for _, c := range l.Cameras {
		if !in(c.X) || !in(c.Y) {
			return errors.New("camera positions must be between 0 and 1")
		}
		if seen[c.CameraID] {
			return fmt.Errorf("camera %d is on the map twice", c.CameraID)
		}
		seen[c.CameraID] = true
	}
	for _, s := range l.Shapes {
		switch s.Type {
		case "line", "rect", "zone", "text", "circle", "arrow":
		default:
			return fmt.Errorf("unknown drawing type %q", s.Type)
		}
		if len(s.Points) == 0 || len(s.Points) > maxMapPoints {
			return fmt.Errorf("a drawing needs 1 to %d points", maxMapPoints)
		}
		for _, p := range s.Points {
			if !in(p[0]) || !in(p[1]) {
				return errors.New("drawing points must be between 0 and 1")
			}
		}
		if len(s.Text) > 200 {
			return errors.New("labels can be at most 200 characters")
		}
		if s.Color != "" && !validColor(s.Color) {
			return fmt.Errorf("colour %q must look like #RRGGBB", s.Color)
		}
	}
	if len(l.Devices) > maxMapDevices {
		return fmt.Errorf("a map can hold at most %d icons", maxMapDevices)
	}
	for _, d := range l.Devices {
		if !in(d.X) || !in(d.Y) {
			return errors.New("icon positions must be between 0 and 1")
		}
		if d.Icon == "" || len(d.Icon) > 30 || strings.Trim(d.Icon, "abcdefghijklmnopqrstuvwxyz_0123456789") != "" {
			return fmt.Errorf("icon name %q is not valid", d.Icon)
		}
		if len(d.Label) > 100 {
			return errors.New("icon labels can be at most 100 characters")
		}
		if d.Color != "" && !validColor(d.Color) {
			return fmt.Errorf("colour %q must look like #RRGGBB", d.Color)
		}
		if d.Size != 0 && (math.IsNaN(d.Size) || d.Size < 0.5 || d.Size > 4) {
			return errors.New("icon sizes must be from 0.5 to 4")
		}
		if len(d.Cameras) > 20 || d.PointID < 0 || d.DoorID < 0 {
			return errors.New("an icon can open at most 20 cameras")
		}
	}
	return nil
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	return strings.Trim(strings.ToLower(c[1:]), "0123456789abcdef") == ""
}

const mapsSchema = `
CREATE TABLE IF NOT EXISTS maps (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL,
	image      BLOB,
	image_type TEXT NOT NULL DEFAULT '',
	width      INTEGER NOT NULL DEFAULT 0,
	height     INTEGER NOT NULL DEFAULT 0,
	layout     TEXT NOT NULL DEFAULT '{"cameras":[],"shapes":[]}',
	updated_at INTEGER NOT NULL
);
`

// Maps lists every map without its image or layout, by name.
func (s *Store) Maps(ctx context.Context) ([]Map, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, width, height, updated_at, image IS NOT NULL FROM maps ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Map{}
	for rows.Next() {
		var m Map
		var updated int64
		if err := rows.Scan(&m.ID, &m.Name, &m.Width, &m.Height, &updated, &m.HasImage); err != nil {
			return nil, err
		}
		m.Updated = time.UnixMilli(updated).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

// Map returns one map with its layout.
func (s *Store) Map(ctx context.Context, id int64) (Map, error) {
	var m Map
	var updated int64
	var layout string
	err := s.db.QueryRowContext(ctx, `SELECT id, name, width, height, updated_at, image IS NOT NULL, layout FROM maps WHERE id = ?`, id).
		Scan(&m.ID, &m.Name, &m.Width, &m.Height, &updated, &m.HasImage, &layout)
	if errors.Is(err, sql.ErrNoRows) {
		return Map{}, ErrNotFound
	}
	if err != nil {
		return Map{}, err
	}
	m.Updated = time.UnixMilli(updated).UTC()
	m.Layout = &MapLayout{}
	if err := json.Unmarshal([]byte(layout), m.Layout); err != nil {
		return Map{}, err
	}
	if m.Layout.Cameras == nil {
		m.Layout.Cameras = []MapCamera{}
	}
	if m.Layout.Shapes == nil {
		m.Layout.Shapes = []MapShape{}
	}
	return m, nil
}

// CreateMap adds an empty map.
func (s *Store) CreateMap(ctx context.Context, name string) (Map, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO maps (name, updated_at) VALUES (?, ?)`, name, time.Now().UnixMilli())
	if err != nil {
		return Map{}, err
	}
	id, _ := res.LastInsertId()
	return s.Map(ctx, id)
}

// UpdateMap renames a map and replaces its layout. A nil layout keeps it.
func (s *Store) UpdateMap(ctx context.Context, id int64, name string, layout *MapLayout) (Map, error) {
	var res sql.Result
	var err error
	if layout != nil {
		if err := layout.Validate(); err != nil {
			return Map{}, err
		}
		b, _ := json.Marshal(layout)
		res, err = s.db.ExecContext(ctx, `UPDATE maps SET name = ?, layout = ?, updated_at = ? WHERE id = ?`, name, string(b), time.Now().UnixMilli(), id)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE maps SET name = ?, updated_at = ? WHERE id = ?`, name, time.Now().UnixMilli(), id)
	}
	if err != nil {
		return Map{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Map{}, ErrNotFound
	}
	return s.Map(ctx, id)
}

// SetMapImage replaces a map's plan image.
func (s *Store) SetMapImage(ctx context.Context, id int64, data []byte, contentType string, width, height int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE maps SET image = ?, image_type = ?, width = ?, height = ?, updated_at = ? WHERE id = ?`,
		data, contentType, width, height, time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MapImage returns a map's plan image and its content type.
func (s *Store) MapImage(ctx context.Context, id int64) ([]byte, string, error) {
	var data []byte
	var typ string
	err := s.db.QueryRowContext(ctx, `SELECT image, image_type FROM maps WHERE id = ?`, id).Scan(&data, &typ)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && data == nil) {
		return nil, "", ErrNotFound
	}
	return data, typ, err
}

// DeleteMap removes a map.
func (s *Store) DeleteMap(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM maps WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
