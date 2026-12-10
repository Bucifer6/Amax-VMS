package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// TrainingPicture is a camera picture with boxes drawn around things, for
// training the detector to find new kinds of things on site, such as
// forklifts or hard hats.
type TrainingPicture struct {
	ID       int64 `json:"id"`
	CameraID int64 `json:"camera_id"`
	Width    int   `json:"width"`
	Height   int   `json:"height"`
	// Boxes are what is in the picture. A picture with none teaches what
	// isn't there.
	Boxes   []TrainingBox `json:"boxes"`
	By      string        `json:"by"`
	Created time.Time     `json:"created_at"`
	Picture []byte        `json:"-"`
}

// TrainingBox is one thing in a training picture: its class name and
// x0, y0, x1, y1 as fractions of the picture.
type TrainingBox struct {
	Class string     `json:"class"`
	Box   [4]float64 `json:"box"`
}

const trainingSchema = `
CREATE TABLE IF NOT EXISTS training_pictures (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id  INTEGER NOT NULL DEFAULT 0,
	width      INTEGER NOT NULL,
	height     INTEGER NOT NULL,
	boxes      TEXT NOT NULL DEFAULT '[]',
	by_user    TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	picture    BLOB NOT NULL
);
`

// AddTrainingPicture saves a picture and its boxes.
func (s *Store) AddTrainingPicture(ctx context.Context, p *TrainingPicture) error {
	boxes, _ := json.Marshal(nonNilBoxes(p.Boxes))
	p.Created = time.Now().UTC().Truncate(time.Millisecond)
	res, err := s.db.ExecContext(ctx, `INSERT INTO training_pictures (camera_id, width, height, boxes, by_user, created_at, picture) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.CameraID, p.Width, p.Height, string(boxes), p.By, p.Created.UnixMilli(), p.Picture)
	if err != nil {
		return err
	}
	p.ID, err = res.LastInsertId()
	return err
}

// SetTrainingBoxes replaces a picture's boxes.
func (s *Store) SetTrainingBoxes(ctx context.Context, id int64, boxes []TrainingBox) error {
	b, _ := json.Marshal(nonNilBoxes(boxes))
	res, err := s.db.ExecContext(ctx, `UPDATE training_pictures SET boxes = ? WHERE id = ?`, string(b), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TrainingPictures lists the pictures, newest first, with their pictures
// only when withPictures is set.
func (s *Store) TrainingPictures(ctx context.Context, withPictures bool) ([]TrainingPicture, error) {
	pic := "NULL"
	if withPictures {
		pic = "picture"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, camera_id, width, height, boxes, by_user, created_at, `+pic+` FROM training_pictures ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrainingPicture{}
	for rows.Next() {
		p, err := scanTraining(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TrainingPicture returns one picture, with its picture.
func (s *Store) TrainingPicture(ctx context.Context, id int64) (TrainingPicture, error) {
	p, err := scanTraining(s.db.QueryRowContext(ctx, `SELECT id, camera_id, width, height, boxes, by_user, created_at, picture FROM training_pictures WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// DeleteTrainingPicture removes a picture.
func (s *Store) DeleteTrainingPicture(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM training_pictures WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanTraining(row interface{ Scan(...any) error }) (TrainingPicture, error) {
	var p TrainingPicture
	var boxes string
	var created int64
	if err := row.Scan(&p.ID, &p.CameraID, &p.Width, &p.Height, &boxes, &p.By, &created, &p.Picture); err != nil {
		return p, err
	}
	json.Unmarshal([]byte(boxes), &p.Boxes)
	if p.Boxes == nil {
		p.Boxes = []TrainingBox{}
	}
	p.Created = time.UnixMilli(created).UTC()
	return p, nil
}

func nonNilBoxes(b []TrainingBox) []TrainingBox {
	if b == nil {
		return []TrainingBox{}
	}
	return b
}
