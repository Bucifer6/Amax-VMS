package store

import (
	"context"
	"encoding/hex"
	"strings"
	"time"
)

// Export records a clip handed out of the server, so a copy can later be
// checked: a file whose SHA-256 matches was not changed since.
type Export struct {
	ID       int64 `json:"id"`
	CameraID int64 `json:"camera_id"`
	// CameraName is the camera's name at the time, kept if the camera is
	// later removed or renamed.
	CameraName string    `json:"camera_name"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Stream     string    `json:"stream"`
	Bytes      int64     `json:"bytes"`
	SHA256     string    `json:"sha256"`
	By         string    `json:"by"`
	At         time.Time `json:"at"`
}

// Exports are evidence records, so they are kept when the camera goes.
const exportsSchema = `
CREATE TABLE IF NOT EXISTS exports (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id   INTEGER NOT NULL,
	camera_name TEXT NOT NULL,
	start_ms    INTEGER NOT NULL,
	end_ms      INTEGER NOT NULL,
	stream      TEXT NOT NULL,
	bytes       INTEGER NOT NULL,
	sha256      TEXT NOT NULL,
	by_user     TEXT NOT NULL,
	at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS exports_sha256 ON exports (sha256);
`

// AddExport records a finished export.
func (s *Store) AddExport(ctx context.Context, e *Export) error {
	e.SHA256 = strings.ToLower(e.SHA256)
	e.At = e.At.UTC().Truncate(time.Millisecond)
	res, err := s.db.ExecContext(ctx, `INSERT INTO exports (camera_id, camera_name, start_ms, end_ms, stream, bytes, sha256, by_user, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.CameraID, e.CameraName, e.Start.UnixMilli(), e.End.UnixMilli(), e.Stream, e.Bytes, e.SHA256, e.By, e.At.UnixMilli())
	if err != nil {
		return err
	}
	e.ID, err = res.LastInsertId()
	return err
}

// ValidSHA256 reports whether h is a SHA-256 in hex.
func ValidSHA256(h string) bool {
	b, err := hex.DecodeString(h)
	return err == nil && len(b) == 32
}

// ExportsWithHash lists the exports whose file had this SHA-256, oldest
// first.
func (s *Store) ExportsWithHash(ctx context.Context, sha string) ([]Export, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportColumns+` FROM exports WHERE sha256 = ? ORDER BY id`, strings.ToLower(sha))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Export{}
	for rows.Next() {
		e, err := scanExport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// exportColumns are the columns scanExport reads, in order.
const exportColumns = `id, camera_id, camera_name, start_ms, end_ms, stream, bytes, sha256, by_user, at`

func scanExport(row scanner) (Export, error) {
	var e Export
	var start, end, at int64
	if err := row.Scan(&e.ID, &e.CameraID, &e.CameraName, &start, &end, &e.Stream, &e.Bytes, &e.SHA256, &e.By, &at); err != nil {
		return Export{}, err
	}
	e.Start, e.End, e.At = time.UnixMilli(start).UTC(), time.UnixMilli(end).UTC(), time.UnixMilli(at).UTC()
	return e, nil
}
