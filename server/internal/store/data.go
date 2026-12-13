package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DataRecord is a piece of external data another system sent, such as a
// number plate read, a till receipt or a weighbridge ticket. It is linked
// to cameras and a time, so operators can find it and watch the video.
type DataRecord struct {
	ID int64 `json:"id"`
	// SourceID is the HTTP integration that sent it; Source is its name.
	SourceID int64     `json:"source_id"`
	Source   string    `json:"source"`
	At       time.Time `json:"at"`
	// Text is the one-line summary that is searched and shown.
	Text string `json:"text"`
	// Fields are named values, such as plate, lane or amount.
	Fields  map[string]string `json:"fields"`
	Cameras []int64           `json:"cameras"`
}

// Limits on a data record.
const (
	MaxDataText   = 500
	MaxDataFields = 30
	MaxDataField  = 500
)

const dataSchema = `
CREATE TABLE IF NOT EXISTS data_records (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	source_id INTEGER NOT NULL,
	at        INTEGER NOT NULL,
	text      TEXT NOT NULL,
	fields    TEXT NOT NULL DEFAULT '{}',
	cameras   TEXT NOT NULL DEFAULT '[]',
	search    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS data_records_at ON data_records(at);
`

// Clean checks a record and trims its text and fields.
func (d *DataRecord) Clean() error {
	d.Text = strings.Join(strings.Fields(d.Text), " ")
	fields := map[string]string{}
	for k, v := range d.Fields {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		if len([]rune(k)) > 50 || len([]rune(v)) > MaxDataField {
			return fmt.Errorf("%w: field names are at most 50 characters and values %d", ErrBadIntegration, MaxDataField)
		}
		fields[k] = v
	}
	if len(fields) > MaxDataFields {
		return fmt.Errorf("%w: at most %d fields", ErrBadIntegration, MaxDataFields)
	}
	d.Fields = fields
	if d.Text == "" {
		// A record with only fields is summed up by them.
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+": "+fields[k])
		}
		d.Text = strings.Join(parts, ", ")
	}
	if d.Text == "" {
		return fmt.Errorf("%w: send text or fields", ErrBadIntegration)
	}
	if r := []rune(d.Text); len(r) > MaxDataText {
		d.Text = string(r[:MaxDataText])
	}
	if len(d.Cameras) > 50 {
		return fmt.Errorf("%w: at most 50 cameras", ErrBadIntegration)
	}
	slices.Sort(d.Cameras)
	d.Cameras = slices.Compact(d.Cameras)
	if d.Cameras == nil {
		d.Cameras = []int64{}
	}
	return nil
}

// AddData saves a record after cleaning it.
func (s *Store) AddData(ctx context.Context, d *DataRecord) error {
	if err := d.Clean(); err != nil {
		return err
	}
	if d.At.IsZero() {
		d.At = time.Now()
	}
	d.At = d.At.UTC().Truncate(time.Millisecond)
	fields, _ := json.Marshal(d.Fields)
	cams, _ := json.Marshal(d.Cameras)
	search := strings.ToLower(d.Text)
	for _, v := range d.Fields {
		search += "\n" + strings.ToLower(v)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO data_records (source_id, at, text, fields, cameras, search) VALUES (?, ?, ?, ?, ?, ?)`,
		d.SourceID, d.At.UnixMilli(), d.Text, string(fields), string(cams), search)
	if err != nil {
		return err
	}
	d.ID, err = res.LastInsertId()
	return err
}

// DataQuery filters data records; zero fields don't filter.
type DataQuery struct {
	// Text is looked for in the text and field values, in any case.
	Text     string
	SourceID int64
	CameraID int64
	From, To time.Time
	// Before pages back: records with smaller ids only.
	Before int64
	Limit  int
	// Only, when not nil, keeps records linked to at least one of these
	// cameras, before the limit is applied, so a user limited to some
	// cameras gets full pages.
	Only Restriction
}

// Data lists matching records, newest first.
func (s *Store) Data(ctx context.Context, q DataQuery) ([]DataRecord, error) {
	where := []string{"1=1"}
	var args []any
	if t := strings.ToLower(strings.TrimSpace(q.Text)); t != "" {
		t = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(t)
		where = append(where, `d.search LIKE ? ESCAPE '\'`)
		args = append(args, "%"+t+"%")
	}
	if q.SourceID != 0 {
		where = append(where, "d.source_id = ?")
		args = append(args, q.SourceID)
	}
	if q.CameraID != 0 {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(d.cameras) WHERE value = ?)")
		args = append(args, q.CameraID)
	}
	if q.Only != nil {
		_, only := q.Only.sqlArgs()
		where = append(where, "EXISTS (SELECT 1 FROM json_each(d.cameras) c WHERE c.value IN (SELECT value FROM json_each(?)))")
		args = append(args, only)
	}
	if !q.From.IsZero() {
		where = append(where, "d.at >= ?")
		args = append(args, q.From.UnixMilli())
	}
	if !q.To.IsZero() {
		where = append(where, "d.at < ?")
		args = append(args, q.To.UnixMilli())
	}
	if q.Before > 0 {
		where = append(where, "d.id < ?")
		args = append(args, q.Before)
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT d.id, d.source_id, COALESCE(i.name, ''), d.at, d.text, d.fields, d.cameras
		FROM data_records d LEFT JOIN integrations i ON i.id = d.source_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY d.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DataRecord{}
	for rows.Next() {
		var d DataRecord
		var at int64
		var fields, cams string
		if err := rows.Scan(&d.ID, &d.SourceID, &d.Source, &at, &d.Text, &fields, &cams); err != nil {
			return nil, err
		}
		d.At = time.UnixMilli(at).UTC()
		_ = json.Unmarshal([]byte(fields), &d.Fields)
		_ = json.Unmarshal([]byte(cams), &d.Cameras)
		if d.Fields == nil {
			d.Fields = map[string]string{}
		}
		if d.Cameras == nil {
			d.Cameras = []int64{}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PruneData deletes records from before 'before'.
func (s *Store) PruneData(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM data_records WHERE at < ?`, before.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
