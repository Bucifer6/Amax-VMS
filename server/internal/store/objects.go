package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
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
	// Match is how well it matched a free-text search, 0 to 1.
	Match float64 `json:"match,omitempty"`
	// Picture is a small JPEG of the object at its clearest.
	Picture []byte `json:"-"`
	// Embedding is the search model's packed embedding of the picture.
	Embedding []byte `json:"-"`
	// Labels are the classes users taught that it matches, by ID.
	Labels []int64 `json:"labels,omitempty"`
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
	picture    BLOB,
	embedding  BLOB,
	labels     TEXT NOT NULL DEFAULT ''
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
	// IDs, when set, keeps to these objects.
	IDs []int64
	// Classes taught by users the object must match, by class ID.
	Labels []int64
	Limit  int
	// WithEmbedding loads each object's embedding, and skips objects
	// that have none yet.
	WithEmbedding bool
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
	emb := "NULL"
	if f.WithEmbedding {
		emb = "embedding"
	}
	q := `SELECT id, camera_id, kind, class, started_at, ended_at, colour, upper, lower, carrying, score, labels, ` + emb + ` FROM objects
		WHERE (? = 0 OR camera_id = ?) AND (? = 0 OR camera_id IN (SELECT value FROM json_each(?)))
		AND started_at < ? AND ended_at >= ?
		AND (? = '' OR kind = ?)
		AND (json_array_length(?) = 0 OR class IN (SELECT value FROM json_each(?)))
		AND (? = '' OR colour = ? OR upper = ? OR lower = ?)
		AND (? = '' OR upper = ?) AND (? = '' OR lower = ?)`
	args := []any{f.CameraID, f.CameraID, restrict, only, f.Before.UTC().UnixMilli(), after,
		f.Kind, f.Kind, string(classes), string(classes),
		f.Colour, f.Colour, f.Colour, f.Colour, f.Upper, f.Upper, f.Lower, f.Lower}
	if f.WithEmbedding {
		q += ` AND length(embedding) > 4`
	}
	if f.IDs != nil {
		ids, _ := json.Marshal(f.IDs)
		q += ` AND id IN (SELECT value FROM json_each(?))`
		args = append(args, string(ids))
	}
	for _, c := range f.Labels {
		q += ` AND labels LIKE ?`
		args = append(args, "%,"+labelOf(c)+",%")
	}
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
		var carrying, labels string
		if err := rows.Scan(&o.ID, &o.CameraID, &o.Kind, &o.Class, &started, &ended, &o.Colour, &o.Upper, &o.Lower, &carrying, &o.Score, &labels, &o.Embedding); err != nil {
			return nil, err
		}
		o.Started, o.Ended = time.UnixMilli(started).UTC(), time.UnixMilli(ended).UTC()
		for _, c := range strings.Split(carrying, ",") {
			if c != "" {
				o.Carrying = append(o.Carrying, c)
			}
		}
		for _, l := range strings.Split(labels, ",") {
			if id, err := strconv.ParseInt(strings.TrimPrefix(l, "c"), 10, 64); err == nil && strings.HasPrefix(l, "c") {
				o.Labels = append(o.Labels, id)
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

// ObjectsToEmbed returns objects whose pictures the search model has not
// looked at yet, newest first, so recent footage is searchable soonest.
func (s *Store) ObjectsToEmbed(ctx context.Context, limit int) ([]Object, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, camera_id, kind, started_at, ended_at, picture FROM objects WHERE embedding IS NULL ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		var o Object
		var started, ended int64
		if err := rows.Scan(&o.ID, &o.CameraID, &o.Kind, &started, &ended, &o.Picture); err != nil {
			return nil, err
		}
		o.Started, o.Ended = time.UnixMilli(started).UTC(), time.UnixMilli(ended).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

// SetObjectEmbedding saves an object's embedding; an empty one marks a
// picture the model could not read, so it is not tried again.
func (s *Store) SetObjectEmbedding(ctx context.Context, id int64, emb []byte) error {
	if emb == nil {
		emb = []byte{}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE objects SET embedding = ? WHERE id = ?`, emb, id)
	return err
}

// EmbeddingCounts says how many objects have been looked at by the search
// model and how many wait.
func (s *Store) EmbeddingCounts(ctx context.Context) (done, waiting int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(embedding), COUNT(*) - COUNT(embedding) FROM objects`).Scan(&done, &waiting)
	return
}

// ObjectEmbedding returns one object's embedding and camera.
func (s *Store) ObjectEmbedding(ctx context.Context, id int64) ([]byte, int64, error) {
	var emb []byte
	var cam int64
	err := s.db.QueryRowContext(ctx, `SELECT embedding, camera_id FROM objects WHERE id = ?`, id).Scan(&emb, &cam)
	if err == sql.ErrNoRows {
		return nil, 0, ErrNotFound
	}
	return emb, cam, err
}
