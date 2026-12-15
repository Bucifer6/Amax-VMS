package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Incident groups what an investigation gathers (alarms, recordings,
// bookmarks, exports and notes) with an owner, a status and an outcome.
type Incident struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	// Owner is the user in charge; at first, whoever opened it.
	Owner     string    `json:"owner"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when it, or what it holds, last changed.
	UpdatedAt time.Time  `json:"updated_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
	ClosedBy  string     `json:"closed_by,omitempty"`
	Summary   string     `json:"summary"`
	// Outcome is how it ended, written when it was closed. It is kept if
	// the incident is opened again.
	Outcome string `json:"outcome"`
	// ItemCount is how many items the reader may see.
	ItemCount int `json:"item_count"`
}

// IncidentItem is one thing in an incident's timeline.
type IncidentItem struct {
	ID         int64  `json:"id"`
	IncidentID int64  `json:"incident_id"`
	Type       string `json:"type"`
	// RefID is the alarm, bookmark or export the item is; 0 for clips
	// and notes.
	RefID int64 `json:"ref_id"`
	// CameraID is the item's camera, 0 for notes and alarms with none.
	// CameraName is its name now, or as it was when the item was added
	// if the camera has gone.
	CameraID   int64  `json:"camera_id"`
	CameraName string `json:"camera_name,omitempty"`
	// At is when it happened (an alarm's start, a clip's or bookmark's
	// start, a note's writing); EndAt when it stopped, if it lasted.
	At    time.Time  `json:"at"`
	EndAt *time.Time `json:"end_at,omitempty"`
	// Text is a note's text, or what the user wrote about another item.
	Text    string    `json:"text"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
	// BookmarkID is the bookmark that keeps an alarm's or clip's video
	// while the incident holds it; 0 when none was needed.
	BookmarkID int64 `json:"bookmark_id,omitempty"`
	// Alarm (with its notes), Bookmark and Export are what an item of
	// that type refers to, when it is still there.
	Alarm    *Alarm    `json:"alarm,omitempty"`
	Bookmark *Bookmark `json:"bookmark,omitempty"`
	Export   *Export   `json:"export,omitempty"`
}

// Incident statuses.
const (
	IncidentOpen   = "open"
	IncidentClosed = "closed"
)

// Incident item types.
const (
	IncidentAlarm    = "alarm"
	IncidentBookmark = "bookmark"
	IncidentExport   = "export"
	IncidentClip     = "clip"
	IncidentNote     = "note"
)

// IncidentItemTypes lists the types of item an incident can hold.
var IncidentItemTypes = []string{IncidentAlarm, IncidentBookmark, IncidentExport, IncidentClip, IncidentNote}

// Limits on incidents.
const (
	MaxIncidentTitle   = 200
	MaxIncidentSummary = 5000
	MaxIncidentOutcome = 2000
	MaxIncidentText    = 2000
	MaxIncidentItems   = 1000
	// MaxIncidentClip is the longest clip an incident can keep.
	MaxIncidentClip = 24 * time.Hour
)

// Errors from incidents.
var (
	ErrBadIncidentTitle    = fmt.Errorf("give the incident a title of 1 to %d characters on one line", MaxIncidentTitle)
	ErrBadIncidentPriority = errors.New("priority must be 1 (low) to 4 (critical)")
	ErrBadIncidentSummary  = fmt.Errorf("a summary is at most %d characters", MaxIncidentSummary)
	ErrBadIncidentOutcome  = fmt.Errorf("an outcome is at most %d characters", MaxIncidentOutcome)
	ErrNeedIncidentOutcome = fmt.Errorf("say how the incident ended: an outcome of 1 to %d characters", MaxIncidentOutcome)
	ErrBadIncidentStatus   = errors.New("status must be open or closed")
	ErrBadIncidentText     = fmt.Errorf("a note is 1 to %d characters", MaxIncidentText)
	ErrIncidentClosed      = errors.New("the incident is closed: open it again first")
	ErrIncidentFull        = fmt.Errorf("an incident can hold at most %d items", MaxIncidentItems)
	ErrIncidentItemExists  = errors.New("that is already in the incident")
	ErrNothingToChange     = errors.New("nothing to change")
)

// BookmarkInIncidentError says a bookmark can't be removed because an
// incident holds it, keeping its video.
type BookmarkInIncidentError struct{ Incident int64 }

func (e BookmarkInIncidentError) Error() string {
	return fmt.Sprintf("this bookmark is part of incident #%d: remove it from the incident first", e.Incident)
}

// Incidents are kept until an admin deletes them; so are the alarms in
// them (PruneAlarms leaves them), and bookmarks keep their video.
const incidentsSchema = `
CREATE TABLE IF NOT EXISTS incidents (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	title      TEXT NOT NULL,
	status     TEXT NOT NULL DEFAULT 'open',
	priority   INTEGER NOT NULL,
	owner      TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	closed_at  INTEGER,
	closed_by  TEXT NOT NULL DEFAULT '',
	summary    TEXT NOT NULL DEFAULT '',
	outcome    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS incidents_updated ON incidents (updated_at);
CREATE TABLE IF NOT EXISTS incident_items (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
	type        TEXT NOT NULL,
	ref_id      INTEGER NOT NULL DEFAULT 0,
	camera_id   INTEGER NOT NULL DEFAULT 0,
	camera_name TEXT NOT NULL DEFAULT '',
	at          INTEGER NOT NULL,
	end_at      INTEGER,
	text        TEXT NOT NULL DEFAULT '',
	bookmark_id INTEGER NOT NULL DEFAULT 0,
	added_by    TEXT NOT NULL,
	added_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS incident_items_incident ON incident_items (incident_id, at);
CREATE INDEX IF NOT EXISTS incident_items_ref ON incident_items (type, ref_id);
CREATE INDEX IF NOT EXISTS incident_items_bookmark ON incident_items (bookmark_id) WHERE bookmark_id != 0;
`

// itemNoCamera is SQL, for an item row t, that is true when the item is
// about no camera: a note, or an alarm with no camera (a point or door
// linked to none, a rule's own alarm), which every user who gets alarms
// sees in their queue.
const itemNoCamera = `(t.type = 'note' OR (t.type = 'alarm' AND t.camera_id = 0))`

// incidentVisible is SQL, for an incident row i, that is true when a
// user limited to the cameras in the JSON list (the second argument;
// the first is 0 for no limit) may see it: it holds nothing about a
// camera, or something about one of their cameras.
const incidentVisible = `(? = 0 OR NOT EXISTS (SELECT 1 FROM incident_items t WHERE t.incident_id = i.id AND NOT ` + itemNoCamera + `)
	OR EXISTS (SELECT 1 FROM incident_items t WHERE t.incident_id = i.id AND NOT ` + itemNoCamera + ` AND t.camera_id IN (SELECT value FROM json_each(?))))`

// itemVisible is SQL, for an item row t, that is true when the same
// user may see the item: one about no camera, or about one of theirs.
const itemVisible = `(? = 0 OR ` + itemNoCamera + ` OR t.camera_id IN (SELECT value FROM json_each(?)))`

const incidentColumns = `i.id, i.title, i.status, i.priority, i.owner, i.created_by, i.created_at, i.updated_at, i.closed_at, i.closed_by, i.summary, i.outcome`

func scanIncident(row scanner, more ...any) (Incident, error) {
	var in Incident
	var created, updated int64
	var closed sql.NullInt64
	dst := append([]any{&in.ID, &in.Title, &in.Status, &in.Priority, &in.Owner, &in.CreatedBy, &created, &updated, &closed, &in.ClosedBy, &in.Summary, &in.Outcome}, more...)
	if err := row.Scan(dst...); err != nil {
		return Incident{}, err
	}
	in.CreatedAt, in.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	if closed.Valid {
		t := time.UnixMilli(closed.Int64).UTC()
		in.ClosedAt = &t
	}
	return in, nil
}

// CleanIncidentTitle trims a title and checks it: 1 to MaxIncidentTitle
// characters with no line breaks or other control characters.
func CleanIncidentTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > MaxIncidentTitle || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return "", ErrBadIncidentTitle
	}
	return title, nil
}

// IncidentFilter picks which incidents Incidents lists.
type IncidentFilter struct {
	// Only, when not nil, keeps to incidents a user limited to these
	// cameras may see, and counts only the items they may see.
	Only Restriction
	// Status is open, closed or "" for both.
	Status string
	// Text is searched for in the title, summary and outcome, any case;
	// "12" or "#12" also finds incident 12.
	Text  string
	Limit int // default 200, at most 1000
}

// Incidents lists incidents, the most recently changed first.
func (s *Store) Incidents(ctx context.Context, f IncidentFilter) ([]Incident, error) {
	if f.Status != "" && f.Status != IncidentOpen && f.Status != IncidentClosed {
		return nil, ErrBadIncidentStatus
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	text := strings.TrimSpace(f.Text)
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(text)) + "%"
	var byID int64
	if n, err := strconv.ParseInt(strings.TrimPrefix(text, "#"), 10, 64); err == nil && n > 0 {
		byID = n
	}
	restrict, only := f.Only.sqlArgs()
	rows, err := s.db.QueryContext(ctx, `SELECT `+incidentColumns+`,
			(SELECT COUNT(*) FROM incident_items t WHERE t.incident_id = i.id AND `+itemVisible+`)
		FROM incidents i
		WHERE (? = '' OR i.status = ?)
			AND (? = '' OR lower(i.title) LIKE ? ESCAPE '\' OR lower(i.summary) LIKE ? ESCAPE '\' OR lower(i.outcome) LIKE ? ESCAPE '\' OR i.id = ?)
			AND `+incidentVisible+`
		ORDER BY i.updated_at DESC, i.id DESC LIMIT ?`,
		restrict, only, f.Status, f.Status, text, like, like, like, byID, restrict, only, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var n int
		in, err := scanIncident(rows, &n)
		if err != nil {
			return nil, err
		}
		in.ItemCount = n
		out = append(out, in)
	}
	return out, rows.Err()
}

// Incident returns an incident and the items in it a user limited to
// only may see, oldest first. An incident they may not see is
// ErrNotFound.
func (s *Store) Incident(ctx context.Context, id int64, only Restriction) (Incident, []IncidentItem, error) {
	restrict, list := only.sqlArgs()
	in, err := scanIncident(s.db.QueryRowContext(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE i.id = ? AND `+incidentVisible,
		id, restrict, list))
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, nil, ErrNotFound
	}
	if err != nil {
		return Incident{}, nil, err
	}
	items, err := s.incidentItems(ctx, id, only)
	if err != nil {
		return Incident{}, nil, err
	}
	in.ItemCount = len(items)
	return in, items, nil
}

// incidentItems reads an incident's items, with the alarms, bookmarks
// and exports they refer to, a few queries for all of them.
func (s *Store) incidentItems(ctx context.Context, id int64, only Restriction) ([]IncidentItem, error) {
	restrict, list := only.sqlArgs()
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.incident_id, t.type, t.ref_id, t.camera_id, coalesce(c.name, t.camera_name), t.at, t.end_at, t.text, t.added_by, t.added_at, t.bookmark_id
		FROM incident_items t LEFT JOIN cameras c ON c.id = t.camera_id
		WHERE t.incident_id = ? AND `+itemVisible+` ORDER BY t.at, t.id`, id, restrict, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []IncidentItem{}
	for rows.Next() {
		var it IncidentItem
		var at, added int64
		var end sql.NullInt64
		if err := rows.Scan(&it.ID, &it.IncidentID, &it.Type, &it.RefID, &it.CameraID, &it.CameraName, &at, &end, &it.Text, &it.AddedBy, &added, &it.BookmarkID); err != nil {
			return nil, err
		}
		it.At, it.AddedAt = time.UnixMilli(at).UTC(), time.UnixMilli(added).UTC()
		if end.Valid {
			e := time.UnixMilli(end.Int64).UTC()
			it.EndAt = &e
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	alarms := map[int64]*Alarm{}
	arows, err := s.db.QueryContext(ctx, `SELECT `+alarmColumns+` FROM alarms WHERE id IN (SELECT ref_id FROM incident_items WHERE incident_id = ? AND type = 'alarm')`, id)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		a, err := scanAlarm(arows)
		if err != nil {
			return nil, err
		}
		a.Notes = []AlarmNote{}
		alarms[a.ID] = &a
	}
	if err := arows.Err(); err != nil {
		return nil, err
	}
	arows.Close()
	nrows, err := s.db.QueryContext(ctx, `SELECT alarm_id, id, at, author, action, text, detail FROM alarm_notes
		WHERE text != '' AND alarm_id IN (SELECT ref_id FROM incident_items WHERE incident_id = ? AND type = 'alarm') ORDER BY at, id`, id)
	if err != nil {
		return nil, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var n AlarmNote
		var alarm, at int64
		if err := nrows.Scan(&alarm, &n.ID, &at, &n.By, &n.Action, &n.Text, &n.Detail); err != nil {
			return nil, err
		}
		n.At = time.UnixMilli(at).UTC()
		if a := alarms[alarm]; a != nil {
			a.Notes = append(a.Notes, n)
		}
	}
	if err := nrows.Err(); err != nil {
		return nil, err
	}
	nrows.Close()

	bookmarks := map[int64]*Bookmark{}
	brows, err := s.db.QueryContext(ctx, `SELECT id, camera_id, start_at, end_at, note, created_by, created_at FROM bookmarks
		WHERE id IN (SELECT ref_id FROM incident_items WHERE incident_id = ? AND type = 'bookmark')`, id)
	if err != nil {
		return nil, err
	}
	defer brows.Close()
	for brows.Next() {
		b, err := scanBookmark(brows)
		if err != nil {
			return nil, err
		}
		bookmarks[b.ID] = &b
	}
	if err := brows.Err(); err != nil {
		return nil, err
	}
	brows.Close()

	exports := map[int64]*Export{}
	erows, err := s.db.QueryContext(ctx, `SELECT `+exportColumns+` FROM exports
		WHERE id IN (SELECT ref_id FROM incident_items WHERE incident_id = ? AND type = 'export')`, id)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		e, err := scanExport(erows)
		if err != nil {
			return nil, err
		}
		exports[e.ID] = &e
	}
	if err := erows.Err(); err != nil {
		return nil, err
	}

	for i := range items {
		it := &items[i]
		switch it.Type {
		case IncidentAlarm:
			if a := alarms[it.RefID]; a != nil {
				it.Alarm = a
				// An alarm still going when it was added has ended since.
				it.At, it.EndAt = a.Started, a.Ended
			}
		case IncidentBookmark:
			it.Bookmark = bookmarks[it.RefID]
		case IncidentExport:
			it.Export = exports[it.RefID]
		}
	}
	return items, nil
}

// IncidentCameras lists the cameras of what an incident holds, other
// than notes: 0 for an alarm with no camera. A user limited to some
// cameras sees the incident when one of these is theirs, or it is empty.
func (s *Store) IncidentCameras(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT camera_id FROM incident_items WHERE incident_id = ? AND type != 'note' ORDER BY camera_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var c int64
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateIncident opens an incident, owned by whoever opened it, with
// the given items (alarms, usually) in it. It fills in in's ID, times
// and status and returns the items as saved.
func (s *Store) CreateIncident(ctx context.Context, in *Incident, items []IncidentItem, at time.Time) ([]IncidentItem, error) {
	title, err := CleanIncidentTitle(in.Title)
	if err != nil {
		return nil, err
	}
	in.Title = title
	if in.Priority < PriorityLow || in.Priority > PriorityCritical {
		return nil, ErrBadIncidentPriority
	}
	in.Summary = strings.TrimSpace(in.Summary)
	if len([]rune(in.Summary)) > MaxIncidentSummary {
		return nil, ErrBadIncidentSummary
	}
	if len(items) > MaxIncidentItems {
		return nil, ErrIncidentFull
	}
	at = at.UTC().Truncate(time.Millisecond)
	in.Status, in.Owner, in.CreatedAt, in.UpdatedAt, in.ClosedAt, in.ClosedBy, in.Outcome = IncidentOpen, in.CreatedBy, at, at, nil, "", ""
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO incidents (title, status, priority, owner, created_by, created_at, updated_at, summary) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Title, in.Status, in.Priority, in.Owner, in.CreatedBy, at.UnixMilli(), at.UnixMilli(), in.Summary)
	if err != nil {
		return nil, err
	}
	if in.ID, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	saved := make([]IncidentItem, 0, len(items))
	for _, it := range items {
		it.AddedBy = in.CreatedBy
		if err := addIncidentItem(ctx, tx, *in, &it, at); err != nil {
			return nil, err
		}
		saved = append(saved, it)
	}
	return saved, tx.Commit()
}

// AddIncidentItem adds an item to an open incident: an alarm, bookmark
// or export (RefID), a clip (CameraID, At, EndAt) or a note (Text). The
// caller has checked the user may see what it refers to and filled in
// its camera and times. An alarm with a camera, or a clip, gets a
// bookmark that keeps its video while the incident holds it. Errors:
// ErrNotFound, ErrIncidentClosed, ErrIncidentItemExists, ErrIncidentFull,
// ErrBadIncidentText.
func (s *Store) AddIncidentItem(ctx context.Context, incidentID int64, it IncidentItem, at time.Time) (IncidentItem, error) {
	at = at.UTC().Truncate(time.Millisecond)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return IncidentItem{}, err
	}
	defer tx.Rollback()
	in, err := scanIncident(tx.QueryRowContext(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE i.id = ?`, incidentID))
	if errors.Is(err, sql.ErrNoRows) {
		return IncidentItem{}, ErrNotFound
	}
	if err != nil {
		return IncidentItem{}, err
	}
	if in.Status == IncidentClosed {
		return IncidentItem{}, ErrIncidentClosed
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_items WHERE incident_id = ?`, incidentID).Scan(&n); err != nil {
		return IncidentItem{}, err
	}
	if n >= MaxIncidentItems {
		return IncidentItem{}, ErrIncidentFull
	}
	if err := addIncidentItem(ctx, tx, in, &it, at); err != nil {
		return IncidentItem{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET updated_at = ? WHERE id = ?`, at.UnixMilli(), incidentID); err != nil {
		return IncidentItem{}, err
	}
	return it, tx.Commit()
}

// incidentBookmarkNote is the note on the bookmarks an incident makes.
func incidentBookmarkNote(id int64, title string) string {
	note := fmt.Sprintf("Incident #%d: %s", id, title)
	if r := []rune(note); len(r) > MaxBookmarkNote {
		note = string(r[:MaxBookmarkNote])
	}
	return note
}

func addIncidentItem(ctx context.Context, tx *sql.Tx, in Incident, it *IncidentItem, at time.Time) error {
	it.IncidentID, it.AddedAt, it.BookmarkID = in.ID, at, 0
	it.Alarm, it.Bookmark, it.Export = nil, nil, nil
	it.Text = strings.TrimSpace(it.Text)
	if len([]rune(it.Text)) > MaxIncidentText || it.Type == IncidentNote && it.Text == "" {
		return ErrBadIncidentText
	}
	switch it.Type {
	case IncidentNote:
		it.RefID, it.CameraID, it.CameraName, it.At, it.EndAt = 0, 0, "", at, nil
	case IncidentClip:
		it.RefID = 0
	}
	it.At = it.At.UTC().Truncate(time.Millisecond)
	var end any
	if it.EndAt != nil {
		e := it.EndAt.UTC().Truncate(time.Millisecond)
		it.EndAt = &e
		end = e.UnixMilli()
	}
	if it.Type == IncidentAlarm || it.Type == IncidentBookmark || it.Type == IncidentExport {
		// The same alarm, bookmark or export once only; nor a bookmark
		// the incident made itself.
		var dup int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM incident_items WHERE incident_id = ? AND (type = ? AND ref_id = ? OR ? = 'bookmark' AND bookmark_id = ?) LIMIT 1`,
			in.ID, it.Type, it.RefID, it.Type, it.RefID).Scan(&dup)
		if err == nil {
			return ErrIncidentItemExists
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if (it.Type == IncidentAlarm || it.Type == IncidentClip) && it.CameraID != 0 {
		b := Bookmark{CameraID: it.CameraID, Start: it.At, End: it.EndAt, Note: incidentBookmarkNote(in.ID, in.Title), By: it.AddedBy, CreatedAt: at}
		if b.End != nil && !b.End.After(b.Start) {
			b.End = nil
		}
		var bend any
		if b.End != nil {
			bend = b.End.UnixMilli()
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO bookmarks (camera_id, start_at, end_at, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			b.CameraID, b.Start.UnixMilli(), bend, b.Note, b.By, at.UnixMilli())
		if err != nil {
			return err
		}
		if it.BookmarkID, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO incident_items (incident_id, type, ref_id, camera_id, camera_name, at, end_at, text, bookmark_id, added_by, added_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, it.Type, it.RefID, it.CameraID, it.CameraName, it.At.UnixMilli(), end, it.Text, it.BookmarkID, it.AddedBy, at.UnixMilli())
	if err != nil {
		return err
	}
	it.ID, err = res.LastInsertId()
	return err
}

// IncidentChange is a change to an incident; nil fields stay as they are.
type IncidentChange struct {
	Title    *string
	Priority *int
	Summary  *string
	Owner    *string
	Status   *string
	Outcome  *string
}

// UpdateIncident changes an incident. Closing it needs an outcome
// (given now or written before) and records who closed it and when;
// opening it again clears that but keeps the outcome. A closed incident
// can only be changed by opening it again (ErrIncidentClosed). The
// caller checks the owner may hold it. It returns the incident before
// and after.
func (s *Store) UpdateIncident(ctx context.Context, id int64, c IncidentChange, by string, at time.Time) (before, after Incident, err error) {
	if c == (IncidentChange{}) {
		return Incident{}, Incident{}, ErrNothingToChange
	}
	at = at.UTC().Truncate(time.Millisecond)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Incident{}, Incident{}, err
	}
	defer tx.Rollback()
	before, err = scanIncident(tx.QueryRowContext(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, Incident{}, ErrNotFound
	}
	if err != nil {
		return Incident{}, Incident{}, err
	}
	in := before
	if c.Status != nil {
		if *c.Status != IncidentOpen && *c.Status != IncidentClosed {
			return Incident{}, Incident{}, ErrBadIncidentStatus
		}
		in.Status = *c.Status
	}
	if before.Status == IncidentClosed && in.Status == IncidentClosed {
		return Incident{}, Incident{}, ErrIncidentClosed
	}
	if c.Title != nil {
		if in.Title, err = CleanIncidentTitle(*c.Title); err != nil {
			return Incident{}, Incident{}, err
		}
	}
	if c.Priority != nil {
		if *c.Priority < PriorityLow || *c.Priority > PriorityCritical {
			return Incident{}, Incident{}, ErrBadIncidentPriority
		}
		in.Priority = *c.Priority
	}
	if c.Summary != nil {
		if in.Summary = strings.TrimSpace(*c.Summary); len([]rune(in.Summary)) > MaxIncidentSummary {
			return Incident{}, Incident{}, ErrBadIncidentSummary
		}
	}
	if c.Owner != nil {
		in.Owner = *c.Owner
	}
	if c.Outcome != nil {
		if in.Outcome = strings.TrimSpace(*c.Outcome); len([]rune(in.Outcome)) > MaxIncidentOutcome {
			return Incident{}, Incident{}, ErrBadIncidentOutcome
		}
	}
	switch {
	case in.Status == IncidentClosed && before.Status == IncidentOpen:
		if in.Outcome == "" {
			return Incident{}, Incident{}, ErrNeedIncidentOutcome
		}
		in.ClosedAt, in.ClosedBy = &at, by
	case in.Status == IncidentOpen:
		in.ClosedAt, in.ClosedBy = nil, ""
	}
	in.UpdatedAt = at
	var closed any
	if in.ClosedAt != nil {
		closed = in.ClosedAt.UnixMilli()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET title = ?, status = ?, priority = ?, owner = ?, updated_at = ?, closed_at = ?, closed_by = ?, summary = ?, outcome = ? WHERE id = ?`,
		in.Title, in.Status, in.Priority, in.Owner, at.UnixMilli(), closed, in.ClosedBy, in.Summary, in.Outcome, id); err != nil {
		return Incident{}, Incident{}, err
	}
	if in.Title != before.Title {
		// The bookmarks it made carry its title.
		if _, err := tx.ExecContext(ctx, `UPDATE bookmarks SET note = ? WHERE id IN (SELECT bookmark_id FROM incident_items WHERE incident_id = ? AND bookmark_id != 0)`,
			incidentBookmarkNote(id, in.Title), id); err != nil {
			return Incident{}, Incident{}, err
		}
	}
	return before, in, tx.Commit()
}

// IncidentItem returns one item of an incident, without what it refers
// to, or ErrNotFound.
func (s *Store) IncidentItem(ctx context.Context, incidentID, itemID int64) (IncidentItem, error) {
	var it IncidentItem
	var at, added int64
	var end sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id, incident_id, type, ref_id, camera_id, camera_name, at, end_at, text, added_by, added_at, bookmark_id
		FROM incident_items WHERE incident_id = ? AND id = ?`, incidentID, itemID).
		Scan(&it.ID, &it.IncidentID, &it.Type, &it.RefID, &it.CameraID, &it.CameraName, &at, &end, &it.Text, &it.AddedBy, &added, &it.BookmarkID)
	if errors.Is(err, sql.ErrNoRows) {
		return IncidentItem{}, ErrNotFound
	}
	if err != nil {
		return IncidentItem{}, err
	}
	it.At, it.AddedAt = time.UnixMilli(at).UTC(), time.UnixMilli(added).UTC()
	if end.Valid {
		e := time.UnixMilli(end.Int64).UTC()
		it.EndAt = &e
	}
	return it, nil
}

// RemovedBookmark is a bookmark an incident made that went with it.
type RemovedBookmark struct {
	ID       int64
	CameraID int64
}

// DeleteIncidentItem takes an item out of an open incident, with the
// bookmark it made unless another incident holds that too. It returns
// the bookmarks removed. Errors: ErrNotFound, ErrIncidentClosed.
func (s *Store) DeleteIncidentItem(ctx context.Context, incidentID, itemID int64, at time.Time) ([]RemovedBookmark, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status string
	var bookmark int64
	err = tx.QueryRowContext(ctx, `SELECT i.status, t.bookmark_id FROM incident_items t JOIN incidents i ON i.id = t.incident_id WHERE t.incident_id = ? AND t.id = ?`,
		incidentID, itemID).Scan(&status, &bookmark)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if status == IncidentClosed {
		return nil, ErrIncidentClosed
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM incident_items WHERE id = ?`, itemID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET updated_at = ? WHERE id = ?`, at.UTC().UnixMilli(), incidentID); err != nil {
		return nil, err
	}
	removed, err := dropUnheldBookmarks(ctx, tx, []int64{bookmark})
	if err != nil {
		return nil, err
	}
	return removed, tx.Commit()
}

// DeleteIncident deletes an incident and its items, with the bookmarks
// it made, and returns those bookmarks.
func (s *Store) DeleteIncident(ctx context.Context, id int64) ([]RemovedBookmark, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT bookmark_id FROM incident_items WHERE incident_id = ? AND bookmark_id != 0`, id)
	if err != nil {
		return nil, err
	}
	var marks []int64
	for rows.Next() {
		var b int64
		if err := rows.Scan(&b); err != nil {
			rows.Close()
			return nil, err
		}
		marks = append(marks, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM incidents WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	removed, err := dropUnheldBookmarks(ctx, tx, marks)
	if err != nil {
		return nil, err
	}
	return removed, tx.Commit()
}

// dropUnheldBookmarks deletes the bookmarks no incident holds any more.
func dropUnheldBookmarks(ctx context.Context, tx *sql.Tx, ids []int64) ([]RemovedBookmark, error) {
	var out []RemovedBookmark
	for _, id := range ids {
		if id == 0 {
			continue
		}
		held, err := bookmarkHolder(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if held != 0 {
			continue
		}
		var cam int64
		err = tx.QueryRowContext(ctx, `DELETE FROM bookmarks WHERE id = ? RETURNING camera_id`, id).Scan(&cam)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, RemovedBookmark{ID: id, CameraID: cam})
	}
	return out, nil
}

// bookmarkHolder returns the incident that holds a bookmark, as an item
// or as the keeper of an item's video, or 0 for none.
func bookmarkHolder(ctx context.Context, q queryRower, id int64) (int64, error) {
	var inc int64
	err := q.QueryRowContext(ctx, `SELECT incident_id FROM incident_items WHERE bookmark_id = ? OR type = 'bookmark' AND ref_id = ? ORDER BY incident_id LIMIT 1`, id, id).Scan(&inc)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return inc, err
}
