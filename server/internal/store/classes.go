package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Class is something users taught the footage search from examples, such
// as "hi-vis vest" or "our delivery van".
type Class struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind keeps it to people or vehicles; empty means either.
	Kind string `json:"kind"`
	// Positives and Negatives are the objects picked as examples of it and
	// of what it isn't.
	Positives []int64 `json:"positives"`
	Negatives []int64 `json:"negatives"`
	// Weights is the trained classifier: one weight per embedding value,
	// then the bias.
	Weights []float32 `json:"-"`
	// Accuracy is the share of examples the classifier gets right.
	Accuracy float64   `json:"accuracy"`
	Matches  int64     `json:"matches"`
	By       string    `json:"by"`
	Updated  time.Time `json:"updated_at"`
}

// ErrClassExists is returned for a second class with the same name.
var ErrClassExists = errors.New("a class with that name exists")

const classesSchema = `
CREATE TABLE IF NOT EXISTS classes (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL UNIQUE,
	kind       TEXT NOT NULL DEFAULT '',
	positives  TEXT NOT NULL DEFAULT '[]',
	negatives  TEXT NOT NULL DEFAULT '[]',
	weights    BLOB,
	accuracy   REAL NOT NULL DEFAULT 0,
	by_user    TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL
);
`

// SaveClass adds a class (ID 0) or replaces one.
func (s *Store) SaveClass(ctx context.Context, c *Class) error {
	pos, _ := json.Marshal(nonNil(c.Positives))
	neg, _ := json.Marshal(nonNil(c.Negatives))
	w := floatsToBytes(c.Weights)
	c.Updated = time.Now().UTC().Truncate(time.Millisecond)
	var err error
	if c.ID == 0 {
		var res sql.Result
		res, err = s.db.ExecContext(ctx, `INSERT INTO classes (name, kind, positives, negatives, weights, accuracy, by_user, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			c.Name, c.Kind, string(pos), string(neg), w, c.Accuracy, c.By, c.Updated.UnixMilli())
		if err == nil {
			c.ID, err = res.LastInsertId()
		}
	} else {
		var res sql.Result
		res, err = s.db.ExecContext(ctx, `UPDATE classes SET name = ?, kind = ?, positives = ?, negatives = ?, weights = ?, accuracy = ?, by_user = ?, updated_at = ? WHERE id = ?`,
			c.Name, c.Kind, string(pos), string(neg), w, c.Accuracy, c.By, c.Updated.UnixMilli(), c.ID)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
	}
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrClassExists
	}
	return err
}

func nonNil(v []int64) []int64 {
	if v == nil {
		return []int64{}
	}
	return v
}

// Classes lists the classes, by name, with how many objects match each.
func (s *Store) Classes(ctx context.Context) ([]Class, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, kind, positives, negatives, weights, accuracy, by_user, updated_at FROM classes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Class{}
	for rows.Next() {
		var c Class
		var pos, neg string
		var w []byte
		var updated int64
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &pos, &neg, &w, &c.Accuracy, &c.By, &updated); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(pos), &c.Positives)
		json.Unmarshal([]byte(neg), &c.Negatives)
		c.Weights = bytesToFloats(w)
		c.Updated = time.UnixMilli(updated).UTC()
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects WHERE labels LIKE ?`, "%,"+labelOf(out[i].ID)+",%").Scan(&out[i].Matches)
	}
	return out, nil
}

// DeleteClass removes a class and its labels.
func (s *Store) DeleteClass(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM classes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `UPDATE objects SET labels = replace(labels, ?, ',') WHERE labels LIKE ?`, ","+labelOf(id)+",", "%,"+labelOf(id)+",%")
	return err
}

// labelOf is how a class is written in an object's labels: by ID, so
// renaming a class keeps its matches.
func labelOf(id int64) string { return "c" + strconv.FormatInt(id, 10) }

// SetObjectLabels records which classes an object matches.
func (s *Store) SetObjectLabels(ctx context.Context, id int64, classes []int64) error {
	labels := ""
	if len(classes) > 0 {
		var parts []string
		for _, c := range classes {
			parts = append(parts, labelOf(c))
		}
		labels = "," + strings.Join(parts, ",") + ","
	}
	_, err := s.db.ExecContext(ctx, `UPDATE objects SET labels = ? WHERE id = ?`, labels, id)
	return err
}

// EmbeddedObjects calls f for every object that has an embedding, in
// pages, for labelling them again after a class changes.
func (s *Store) EmbeddedObjects(ctx context.Context, f func(o Object) error) error {
	var last int64 = 1 << 62
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT id, kind, embedding FROM objects WHERE length(embedding) > 4 AND id < ? ORDER BY id DESC LIMIT 500`, last)
		if err != nil {
			return err
		}
		var page []Object
		for rows.Next() {
			var o Object
			if err := rows.Scan(&o.ID, &o.Kind, &o.Embedding); err != nil {
				rows.Close()
				return err
			}
			page = append(page, o)
		}
		rows.Close()
		if len(page) == 0 {
			return nil
		}
		for _, o := range page {
			if err := f(o); err != nil {
				return err
			}
			last = o.ID
		}
	}
}
