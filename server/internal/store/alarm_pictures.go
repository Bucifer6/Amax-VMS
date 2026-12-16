package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Event pictures are small stills of a camera's view as an alarm or
// event started, for apps to show beside it. Each picture is kept once,
// in event_pictures, however many alarms share it (alarms on a camera
// within a few seconds of each other do), and alarm_pictures gives each
// alarm at most one. A picture goes when no alarm has it any more: its
// alarms were pruned from history (an incident keeps its alarms, and so
// their pictures), or PrunePictures made room.
const picturesSchema = `
CREATE TABLE IF NOT EXISTS event_pictures (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id INTEGER NOT NULL,
	taken_at  INTEGER NOT NULL,
	bytes     INTEGER NOT NULL,
	jpeg      BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS event_pictures_bytes ON event_pictures (id, bytes);
CREATE TABLE IF NOT EXISTS alarm_pictures (
	alarm_id   INTEGER PRIMARY KEY REFERENCES alarms(id) ON DELETE CASCADE,
	picture_id INTEGER NOT NULL REFERENCES event_pictures(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS alarm_pictures_picture ON alarm_pictures (picture_id);
`

// The ids of event pictures are never used again (AUTOINCREMENT), so an
// id remembered for sharing can't come to mean another camera's picture.
// event_pictures_bytes lets the space they take be added up, and the
// oldest found, without reading the pictures themselves.

// upgradePictures makes the event picture tables. A test build before
// any release kept a JPEG per alarm in alarm_pictures; those pictures
// are let go, as the table is made anew.
func upgradePictures(db *sql.DB) error {
	var old int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('alarm_pictures') WHERE name = 'jpeg'`).Scan(&old); err != nil {
		return err
	}
	if old > 0 {
		if _, err := db.Exec(`DROP TABLE alarm_pictures`); err != nil {
			return err
		}
	}
	_, err := db.Exec(picturesSchema)
	return err
}

// MaxAlarmPicture is the largest event picture kept, in bytes: far more
// than a 320-pixel-wide JPEG needs.
const MaxAlarmPicture = 512 << 10

// ErrBadAlarmPicture means a picture to keep was empty or too big.
var ErrBadAlarmPicture = errors.New("an alarm picture must be 1 byte to 512 KB")

// SaveAlarmPicture keeps a JPEG of a camera's view, taken at takenAt, as
// the picture of alarms on that camera, once for all of them. An alarm
// keeps the first picture it is given; one that has a picture already,
// is gone or is on another camera doesn't get it. It returns the
// picture's id, for ShareAlarmPicture, and the alarms that got it. When
// none did, nothing is kept and the id is 0.
func (s *Store) SaveAlarmPicture(ctx context.Context, cameraID int64, takenAt time.Time, jpeg []byte, alarmIDs []int64) (int64, []int64, error) {
	if len(jpeg) == 0 || len(jpeg) > MaxAlarmPicture {
		return 0, nil, ErrBadAlarmPicture
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO event_pictures (camera_id, taken_at, bytes, jpeg) VALUES (?, ?, ?, ?)`,
		cameraID, takenAt.UTC().UnixMilli(), len(jpeg), jpeg)
	if err != nil {
		return 0, nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, nil, err
	}
	var got []int64
	for _, a := range alarmIDs {
		ok, err := linkPicture(ctx, tx, a, id)
		if err != nil {
			return 0, nil, err
		}
		if ok {
			got = append(got, a)
		}
	}
	if len(got) == 0 {
		return 0, nil, nil
	}
	return id, got, tx.Commit()
}

// ShareAlarmPicture gives an alarm a picture SaveAlarmPicture kept, as
// long as it is still kept and of the alarm's camera. It reports false,
// changing nothing, when the alarm has a picture already, is gone, or is
// on another camera, or when the picture is gone.
func (s *Store) ShareAlarmPicture(ctx context.Context, alarmID, pictureID int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	ok, err := linkPicture(ctx, tx, alarmID, pictureID)
	if err != nil || !ok {
		return false, err
	}
	return true, tx.Commit()
}

// linkPicture gives an alarm a kept picture of its camera, unless it has
// one.
func linkPicture(ctx context.Context, tx *sql.Tx, alarmID, pictureID int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO alarm_pictures (alarm_id, picture_id)
		SELECT a.id, p.id FROM alarms a JOIN event_pictures p ON p.camera_id = a.camera_id
		WHERE a.id = ? AND p.id = ?
		ON CONFLICT (alarm_id) DO NOTHING`, alarmID, pictureID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// AlarmPicture returns an alarm's picture and when it was taken, or
// ErrNotFound when it has none.
func (s *Store) AlarmPicture(ctx context.Context, alarmID int64) ([]byte, time.Time, error) {
	var jpeg []byte
	var taken int64
	err := s.db.QueryRowContext(ctx, `SELECT p.jpeg, p.taken_at FROM alarm_pictures l JOIN event_pictures p ON p.id = l.picture_id
		WHERE l.alarm_id = ?`, alarmID).Scan(&jpeg, &taken)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	return jpeg, time.UnixMilli(taken).UTC(), nil
}

// PictureSpace returns how many event pictures are kept and the bytes
// they take.
func (s *Store) PictureSpace(ctx context.Context) (int64, int64, error) {
	var n, bytes int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(bytes), 0) FROM event_pictures INDEXED BY event_pictures_bytes`).Scan(&n, &bytes)
	return n, bytes, err
}

// pruneBatch is how many pictures PrunePictures looks at, and removes,
// at a time.
const pruneBatch = 500

// PrunePictures removes the event pictures no alarm has any more, and
// then, while the rest take more than maxBytes, the oldest: first those
// only of motion and detections, then those of alarms that need
// acknowledging. Pictures of alarms in an incident are kept, as the
// incident keeps the alarms. It returns how many it removed.
func (s *Store) PrunePictures(ctx context.Context, maxBytes int64) (int64, error) {
	removed, err := s.dropUnusedPictures(ctx)
	if err != nil {
		return removed, err
	}
	_, total, err := s.PictureSpace(ctx)
	if err != nil {
		return removed, err
	}
	for _, activityOnly := range []int{1, 0} {
		var after int64
		for total > maxBytes {
			ids, last, err := s.oldestPictures(ctx, after, activityOnly, maxBytes, &total)
			if err != nil {
				return removed, err
			}
			if last == 0 {
				break // none left of this sort
			}
			after = last
			if len(ids) == 0 {
				continue
			}
			list, _ := json.Marshal(ids)
			res, err := s.db.ExecContext(ctx, `DELETE FROM event_pictures WHERE id IN (SELECT value FROM json_each(?))`, string(list))
			if err != nil {
				return removed, err
			}
			n, err := res.RowsAffected()
			removed += n
			if err != nil {
				return removed, err
			}
		}
	}
	return removed, nil
}

// oldestPictures reads up to pruneBatch pictures after id after, oldest
// first, that are in no incident and, with activityOnly 1, are only of
// motion and detections. It picks those to remove while *total is over
// maxBytes, taking each one's bytes off *total, and returns them with
// the last id read (0 when it read none).
func (s *Store) oldestPictures(ctx context.Context, after int64, activityOnly int, maxBytes int64, total *int64) ([]int64, int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.bytes FROM event_pictures p INDEXED BY event_pictures_bytes
		WHERE p.id > ?
		AND NOT EXISTS (SELECT 1 FROM alarm_pictures l WHERE l.picture_id = p.id
			AND EXISTS (SELECT 1 FROM incident_items i WHERE i.type = 'alarm' AND i.ref_id = l.alarm_id))
		AND (? = 0 OR NOT EXISTS (SELECT 1 FROM alarm_pictures l JOIN alarms a ON a.id = l.alarm_id
			WHERE l.picture_id = p.id AND a.kind NOT IN (SELECT value FROM json_each(?))))
		ORDER BY p.id LIMIT ?`, after, activityOnly, activityKindsJSON, pruneBatch)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var ids []int64
	var last int64
	for rows.Next() {
		var id, bytes int64
		if err := rows.Scan(&id, &bytes); err != nil {
			return nil, 0, err
		}
		last = id
		if *total > maxBytes {
			ids = append(ids, id)
			*total -= bytes
		}
	}
	return ids, last, rows.Err()
}

// dropUnusedPictures removes the event pictures no alarm has any more.
func (s *Store) dropUnusedPictures(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM event_pictures WHERE id IN (SELECT p.id FROM event_pictures p INDEXED BY event_pictures_bytes
		WHERE NOT EXISTS (SELECT 1 FROM alarm_pictures l WHERE l.picture_id = p.id))`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
