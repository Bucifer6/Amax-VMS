package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Object is one person or vehicle the server's analytics followed through
// a camera's view, with what it looked like, for searching footage.
type Object struct {
	ID       int64  `json:"id"`
	CameraID int64  `json:"camera_id"`
	Kind     string `json:"kind"`  // person or vehicle
	Class    string `json:"class"` // the detector's class: person, car, truck, bus, motorcycle, bicycle
	// Started and Ended are when it was first and last seen.
	Started time.Time `json:"started_at"`
	Ended   time.Time `json:"ended_at"`
	// Colour is a vehicle's main colour; Upper and Lower a person's
	// clothing colours, top and bottom. Empty when unclear.
	Colour string `json:"colour,omitempty"`
	Upper  string `json:"upper,omitempty"`
	Lower  string `json:"lower,omitempty"`
	// Carrying lists what a person was seen with: backpack, handbag,
	// suitcase, umbrella.
	Carrying []string `json:"carrying,omitempty"`
	Score    float64  `json:"score"`
	// Picture is a small JPEG of the object at its clearest.
	Picture []byte `json:"-"`
}

const objectsSchema = `
CREATE TABLE IF NOT EXISTS objects (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id  INTEGER NOT NULL,
	kind       TEXT NOT NULL,
	class      TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	ended_at   INTEGER NOT NULL,
	colour     TEXT NOT NULL DEFAULT '',
	upper      TEXT NOT NULL DEFAULT '',
	lower      TEXT NOT NULL DEFAULT '',
	carrying   TEXT NOT NULL DEFAULT '',
	score      REAL NOT NULL DEFAULT 0,
	picture    BLOB
);
CREATE INDEX IF NOT EXISTS objects_started ON objects (started_at);
`

// AddObject records an object once it has left the view.
func (s *Store) AddObject(ctx context.Context, o *Object) error {
	carrying := ""
	if len(o.Carrying) > 0 {
		carrying = "," + strings.Join(o.Carrying, ",") + ","
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO objects (camera_id, kind, class, started_at, ended_at, colour, upper, lower, carrying, score, picture)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.CameraID, o.Kind, o.Class, o.Started.UTC().UnixMilli(), o.Ended.UTC().UnixMilli(),
		o.Colour, o.Upper, o.Lower, carrying, o.Score, o.Picture)
	if err != nil {
		return err
	}
	o.ID, err = res.LastInsertId()
	return err
}

// ObjectFilter picks which objects Objects lists. Empty fields match all.
type ObjectFilter struct {
	// Only, when not nil, keeps to these cameras.
	Only     Restriction
	CameraID int64
	// After and Before bound when it was seen; zero After means no bound.
	After, Before time.Time
	Kind          string
	// Classes, when set, are the detector classes that match, such as car
	// and truck for "car".
	Classes []string
	// Colour matches a vehicle's colour or either of a person's; Upper
	// and Lower match a person's top and bottom.
	Colour, Upper, Lower string
	// Carrying lists things a person must have been seen with.
	Carrying []string
	Limit    int
}

// Objects lists objects first seen before f.Before, newest first.
func (s *Store) Objects(ctx context.Context, f ObjectFilter) ([]Object, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var after int64
	if !f.After.IsZero() {
		after = f.After.UTC().UnixMilli()
	}
	restrict, only := f.Only.sqlArgs()
	classes, _ := json.Marshal(f.Classes)
	if f.Classes == nil {
		classes = []byte("[]")
	}
	q := `SELECT id, camera_id, kind, class, started_at, ended_at, colour, upper, lower, carrying, score FROM objects
		WHERE (? = 0 OR camera_id = ?) AND (? = 0 OR camera_id IN (SELECT value FROM json_each(?)))
		AND started_at < ? AND ended_at >= ?
		AND (? = '' OR kind = ?)
		AND (json_array_length(?) = 0 OR class IN (SELECT value FROM json_each(?)))
		AND (? = '' OR colour = ? OR upper = ? OR lower = ?)
		AND (? = '' OR upper = ?) AND (? = '' OR lower = ?)`
	args := []any{f.CameraID, f.CameraID, restrict, only, f.Before.UTC().UnixMilli(), after,
		f.Kind, f.Kind, string(classes), string(classes),
		f.Colour, f.Colour, f.Colour, f.Colour, f.Upper, f.Upper, f.Lower, f.Lower}
	for _, c := range f.Carrying {
		q += ` AND carrying LIKE ?`
		args = append(args, "%,"+c+",%")
	}
	q += ` ORDER BY started_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var o Object
		var started, ended int64
		var carrying string
		if err := rows.Scan(&o.ID, &o.CameraID, &o.Kind, &o.Class, &started, &ended, &o.Colour, &o.Upper, &o.Lower, &carrying, &o.Score); err != nil {
			return nil, err
		}
		o.Started, o.Ended = time.UnixMilli(started).UTC(), time.UnixMilli(ended).UTC()
		for _, c := range strings.Split(carrying, ",") {
			if c != "" {
				o.Carrying = append(o.Carrying, c)
			}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ObjectPicture returns an object's picture and its camera.
func (s *Store) ObjectPicture(ctx context.Context, id int64) ([]byte, int64, error) {
	var pic []byte
	var cam int64
	err := s.db.QueryRowContext(ctx, `SELECT picture, camera_id FROM objects WHERE id = ?`, id).Scan(&pic, &cam)
	if err == sql.ErrNoRows {
		return nil, 0, ErrNotFound
	}
	return pic, cam, err
}

// PruneObjects deletes objects seen before the given time.
func (s *Store) PruneObjects(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM objects WHERE started_at < ?`, before.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
