package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Bookmark marks a moment, or a stretch, of a camera's recording with a note.
type Bookmark struct {
	ID        int64      `json:"id"`
	CameraID  int64      `json:"camera_id"`
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end,omitempty"`
	Note      string     `json:"note"`
	By        string     `json:"by"`
	CreatedAt time.Time  `json:"created_at"`
}

// ErrBadBookmark means a bookmark had no note, a note that is too long, or
// an end before its start.
// MaxBookmarkNote is the longest a bookmark note may be, in characters.
const MaxBookmarkNote = 500

var ErrBadBookmark = errors.New("a bookmark needs a note of up to 500 characters, and its end must be after its start")

const bookmarksSchema = `
CREATE TABLE IF NOT EXISTS bookmarks (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id  INTEGER NOT NULL,
	start_at   INTEGER NOT NULL,
	end_at     INTEGER,
	note       TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS bookmarks_start ON bookmarks (start_at);
`

// AddBookmark saves a bookmark, filling in its ID and CreatedAt.
func (s *Store) AddBookmark(ctx context.Context, b *Bookmark) error {
	b.Note = strings.TrimSpace(b.Note)
	if b.Note == "" || len([]rune(b.Note)) > MaxBookmarkNote || (b.End != nil && !b.End.After(b.Start)) {
		return ErrBadBookmark
	}
	b.CreatedAt = time.Now().UTC().Truncate(time.Millisecond)
	b.Start = b.Start.UTC().Truncate(time.Millisecond)
	var end any
	if b.End != nil {
		e := b.End.UTC().Truncate(time.Millisecond)
		b.End = &e
		end = e.UnixMilli()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO bookmarks (camera_id, start_at, end_at, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		b.CameraID, b.Start.UnixMilli(), end, b.Note, b.By, b.CreatedAt.UnixMilli())
	if err != nil {
		return err
	}
	b.ID, err = res.LastInsertId()
	return err
}

// BookmarkFilter narrows a bookmark search. Zero values match everything.
type BookmarkFilter struct {
	// Only, when not nil, keeps to these cameras.
	Only          Restriction
	CameraID      int64
	After, Before time.Time // on start time
	Text          string    // in the note, any case
	Limit         int       // default 200, at most 1000
}

// Bookmarks lists bookmarks, newest first.
func (s *Store) Bookmarks(ctx context.Context, f BookmarkFilter) ([]Bookmark, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	before := int64(1) << 62
	if !f.Before.IsZero() {
		before = f.Before.UnixMilli()
	}
	var after int64
	if !f.After.IsZero() {
		after = f.After.UnixMilli()
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(f.Text)) + "%"
	restrict, only := f.Only.sqlArgs()
	rows, err := s.db.QueryContext(ctx, `SELECT id, camera_id, start_at, end_at, note, created_by, created_at FROM bookmarks
		WHERE (? = 0 OR camera_id = ?) AND (? = 0 OR camera_id IN (SELECT value FROM json_each(?))) AND start_at >= ? AND start_at < ? AND lower(note) LIKE ? ESCAPE '\'
		ORDER BY start_at DESC, id DESC LIMIT ?`,
		f.CameraID, f.CameraID, restrict, only, after, before, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bookmark{}
	for rows.Next() {
		b, err := scanBookmark(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Bookmark returns one bookmark.
func (s *Store) Bookmark(ctx context.Context, id int64) (Bookmark, error) {
	b, err := scanBookmark(s.db.QueryRowContext(ctx, `SELECT id, camera_id, start_at, end_at, note, created_by, created_at FROM bookmarks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Bookmark{}, ErrNotFound
	}
	return b, err
}

// DeleteBookmark removes a bookmark, unless an incident holds it (a
// BookmarkInIncidentError): its video is kept for the incident.
func (s *Store) DeleteBookmark(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	held, err := bookmarkHolder(ctx, tx, id)
	if err != nil {
		return err
	}
	if held != 0 {
		return BookmarkInIncidentError{Incident: held}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM bookmarks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func scanBookmark(row interface{ Scan(...any) error }) (Bookmark, error) {
	var b Bookmark
	var start, created int64
	var end sql.NullInt64
	if err := row.Scan(&b.ID, &b.CameraID, &start, &end, &b.Note, &b.By, &created); err != nil {
		return Bookmark{}, err
	}
	b.Start = time.UnixMilli(start).UTC()
	b.CreatedAt = time.UnixMilli(created).UTC()
	if end.Valid {
		e := time.UnixMilli(end.Int64).UTC()
		b.End = &e
	}
	return b, nil
}

// BookmarkedRanges returns, by camera, the stretches of recording that
// bookmarks cover. A bookmark of a single moment covers a minute either
// side, so the recording around it is kept.
func (s *Store) BookmarkedRanges(ctx context.Context) (map[int64][][2]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT camera_id, start_at, end_at FROM bookmarks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][][2]time.Time{}
	for rows.Next() {
		var cam, start int64
		var end sql.NullInt64
		if err := rows.Scan(&cam, &start, &end); err != nil {
			return nil, err
		}
		from, to := time.UnixMilli(start), time.UnixMilli(start)
		if end.Valid {
			to = time.UnixMilli(end.Int64)
		}
		out[cam] = append(out[cam], [2]time.Time{from.Add(-time.Minute), to.Add(time.Minute)})
	}
	return out, rows.Err()
}
