package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
)

// The site logs are what happened to the server and its devices (the
// system_events table, written as things happen) together with what
// users did (the audit log, read in the same query rather than copied),
// newest first. System events are event history: they are deleted with
// alarms and door events (PruneSystemEvents), and at most
// MaxSystemEvents are kept (TrimSystemEvents).

// Log types: what an entry is about.
const (
	LogServer = "server"
	LogDevice = "device"
	LogUser   = "user"
	LogAccess = "access"
)

// LogTypes lists the log types.
var LogTypes = []string{LogServer, LogDevice, LogUser, LogAccess}

// Log severities.
const (
	LogInfo    = "info"
	LogWarning = "warning"
	LogError   = "error"
)

// LogSeverities lists the log severities.
var LogSeverities = []string{LogInfo, LogWarning, LogError}

// Log source kinds: what an entry came from. A user's entries (the audit
// log) are named, not numbered: their source is the user's name.
const (
	SourceServer       = "server"
	SourceDisk         = "disk"
	SourceIntegration  = "integration"
	SourceCamera       = "camera"
	SourceAccessSystem = "access_system"
	SourceUser         = "user"
)

// LogSourceKinds lists the log source kinds.
var LogSourceKinds = []string{SourceServer, SourceDisk, SourceIntegration, SourceCamera, SourceAccessSystem, SourceUser}

// Site log limits: a page lists at most MaxLogPage entries, and a
// download at most MaxLogExport.
const (
	MaxLogPage     = 1000
	DefaultLogPage = 200
	MaxLogExport   = 100_000
	// MaxLogQuery is the longest text a log search, or a user's name as a
	// source, takes.
	MaxLogQuery = 200
	// MaxLogSources is how many sources one search can pick.
	MaxLogSources = 500
	// maxLogText bounds an entry's message and source name, in
	// characters, and maxLogData its data, in bytes: larger data is left
	// out.
	maxLogText = 1000
	maxLogData = 4096
)

const systemEventsSchema = `
CREATE TABLE IF NOT EXISTS system_events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	at          INTEGER NOT NULL,
	type        TEXT NOT NULL,
	severity    TEXT NOT NULL,
	source_kind TEXT NOT NULL DEFAULT '',
	source_id   INTEGER NOT NULL DEFAULT 0,
	source_name TEXT NOT NULL DEFAULT '',
	code        TEXT NOT NULL,
	message     TEXT NOT NULL DEFAULT '',
	data        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS system_events_at ON system_events(at);
CREATE INDEX IF NOT EXISTS system_events_source ON system_events(source_kind, source_id, at);
`

// auditSeverity is an audit entry's severity: something refused or
// failed is a warning, anything else information.
const auditSeverity = `CASE WHEN action LIKE '%failed' OR action LIKE '%.refused' THEN 'warning' ELSE 'info' END`

// SystemEvent is something that happened to the server or a device, for
// the site logs.
type SystemEvent struct {
	At       time.Time
	Type     string // a LogTypes value
	Severity string // a LogSeverities value
	// SourceKind, SourceID and SourceName say what it came from, such as
	// camera 3, "Front door"; SourceID is 0 for the server itself.
	SourceKind string
	SourceID   int64
	SourceName string
	// Code is the event, such as "camera.offline".
	Code    string
	Message string
	// Data is more about it, such as the error; left out past 4 KB.
	Data map[string]any
}

// ErrBadSystemEvent means a system event had an unknown type or
// severity, or no code.
var ErrBadSystemEvent = errors.New("a system event needs a known type and severity, and a code")

// AddSystemEvent writes a system event to the site logs and returns its
// id. Errors: ErrBadSystemEvent.
func (s *Store) AddSystemEvent(ctx context.Context, e SystemEvent) (int64, error) {
	if !slices.Contains(LogTypes, e.Type) || !slices.Contains(LogSeverities, e.Severity) || e.Code == "" {
		return 0, ErrBadSystemEvent
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	data := ""
	if len(e.Data) > 0 {
		if b, err := json.Marshal(e.Data); err == nil && len(b) <= maxLogData {
			data = string(b)
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO system_events (at, type, severity, source_kind, source_id, source_name, code, message, data)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.At.Unix(), e.Type, e.Severity, e.SourceKind, e.SourceID,
		clip(e.SourceName, maxLogText), clip(e.Code, 64), clip(e.Message, maxLogText), data)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// clip cuts s to at most n characters.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// LogEntry is one entry of the site logs.
type LogEntry struct {
	// ID is "s" and a system event's id, or "a" and an audit entry's.
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Type     string    `json:"type"`
	Severity string    `json:"severity"`
	// SourceKind is a LogSourceKinds value; SourceID is 0 for the server
	// and for users, who are named.
	SourceKind string `json:"source_kind"`
	SourceID   int64  `json:"source_id,omitempty"`
	SourceName string `json:"source_name,omitempty"`
	// Code is the event (camera.offline) or, for a user, the audit
	// action (camera.update).
	Code    string `json:"code"`
	Message string `json:"message"`
	// Data is more about it, such as an error or, for a user, the address
	// they used.
	Data json.RawMessage `json:"data,omitempty"`

	cursor LogCursor
}

// Cursor is where the page after this entry starts.
func (e LogEntry) Cursor() LogCursor { return e.cursor }

// LogCursor marks a place in the site logs: entries older than it come
// after it. Entries are in order of time, to the second, then system
// events before audit entries, then newest id first.
type LogCursor struct {
	At int64 // Unix seconds
	// Src is 's' for a system event, 'a' for an audit entry.
	Src byte
	ID  int64
}

// IsZero reports whether c is no place: the newest entries.
func (c LogCursor) IsZero() bool { return c == LogCursor{} }

// String writes c as a before_id, such as "1765880000-s42".
func (c LogCursor) String() string {
	if c.IsZero() {
		return ""
	}
	return strconv.FormatInt(c.At, 10) + "-" + string(c.Src) + strconv.FormatInt(c.ID, 10)
}

// ErrBadLogCursor means a before_id was not one a page of the logs gave.
var ErrBadLogCursor = errors.New("before_id must be the next_before_id of a page of the logs")

// ParseLogCursor reads a cursor that LogCursor.String wrote.
func ParseLogCursor(s string) (LogCursor, error) {
	at, rest, ok := strings.Cut(s, "-")
	if !ok || len(rest) < 2 || (rest[0] != 's' && rest[0] != 'a') {
		return LogCursor{}, ErrBadLogCursor
	}
	t, err1 := strconv.ParseInt(at, 10, 64)
	id, err2 := strconv.ParseInt(rest[1:], 10, 64)
	if err1 != nil || err2 != nil || t < 0 || id <= 0 {
		return LogCursor{}, ErrBadLogCursor
	}
	return LogCursor{At: t, Src: rest[0], ID: id}, nil
}

// LogSource picks the entries of one source, such as camera 3, or of
// every source of a kind when ID is 0 and Name empty. Users are picked
// by Name, in any case.
type LogSource struct {
	Kind string
	ID   int64
	Name string
}

// LogFilter picks site log entries. Empty fields pick everything.
type LogFilter struct {
	Types      []string
	Severities []string
	Sources    []LogSource
	// From and To bound when it happened: at or after From, before To.
	From, To time.Time
	// Query is text in the message, source or code (for users: the
	// action, what it was done to, the user or the address), any case.
	Query string
	// Before lists only entries older than this place, for paging.
	Before LogCursor
	// Limit is the most entries listed: DefaultLogPage when 0, at most
	// MaxLogPage.
	Limit int
	// CamerasOnly limits the entries to device events of cameras, in
	// Only when it is not nil: what an operator sees. Users' entries are
	// left out.
	CamerasOnly bool
	Only        Restriction
}

// jsonList is a list as JSON, for json_each.
func jsonList[T any](v []T) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// systemWhere is the WHERE clause f puts on system events.
func (f LogFilter) systemWhere() (string, []any) {
	where := []string{"1 = 1"}
	var args []any
	add := func(clause string, a ...any) {
		where = append(where, clause)
		args = append(args, a...)
	}
	if len(f.Types) > 0 {
		add("type IN (SELECT value FROM json_each(?))", jsonList(f.Types))
	}
	if len(f.Severities) > 0 {
		add("severity IN (SELECT value FROM json_each(?))", jsonList(f.Severities))
	}
	if len(f.Sources) > 0 {
		var ors []string
		for _, src := range f.Sources {
			switch {
			case src.Name != "":
				ors = append(ors, "(source_kind = ? AND source_name = ? COLLATE NOCASE)")
				args = append(args, src.Kind, src.Name)
			case src.ID != 0:
				ors = append(ors, "(source_kind = ? AND source_id = ?)")
				args = append(args, src.Kind, src.ID)
			default:
				ors = append(ors, "source_kind = ?")
				args = append(args, src.Kind)
			}
		}
		where = append(where, "("+strings.Join(ors, " OR ")+")")
	}
	if f.CamerasOnly {
		add("type = ? AND source_kind = ?", LogDevice, SourceCamera)
		if f.Only != nil {
			add("source_id IN (SELECT value FROM json_each(?))", jsonList([]int64(f.Only)))
		}
	}
	if f.Query != "" {
		clause, a := textMatch(f.Query, "message", "source_name", "code")
		add(clause, a...)
	}
	f.addTimes(add)
	f.addCursor('s', add)
	return strings.Join(where, " AND "), args
}

// auditWhere is the WHERE clause f puts on the audit log, and false when
// f picks none of it.
func (f LogFilter) auditWhere() (string, []any, bool) {
	if f.CamerasOnly || (len(f.Types) > 0 && !slices.Contains(f.Types, LogUser)) {
		return "", nil, false
	}
	where := []string{"1 = 1"}
	var args []any
	add := func(clause string, a ...any) {
		where = append(where, clause)
		args = append(args, a...)
	}
	if len(f.Severities) > 0 {
		var want []string
		for _, s := range f.Severities {
			if s == LogInfo || s == LogWarning {
				want = append(want, s)
			}
		}
		switch len(want) {
		case 0:
			return "", nil, false
		case 1:
			add(auditSeverity+" = ?", want[0])
		}
	}
	if len(f.Sources) > 0 {
		var names []string
		all := false
		for _, src := range f.Sources {
			if src.Kind != SourceUser {
				continue
			}
			if src.Name == "" {
				all = true
			}
			names = append(names, src.Name)
		}
		switch {
		case len(names) == 0:
			return "", nil, false
		case !all:
			// Written so the audit_actor index (actor COLLATE NOCASE) is
			// used. Usernames are ASCII, so NOCASE matches any case.
			add("actor COLLATE NOCASE IN (SELECT value FROM json_each(?))", jsonList(names))
		}
	}
	// The server's own audit entries about a camera lost after a network
	// change are system events of the camera here (see serverAuditCodes).
	add("NOT (actor = ? AND action IN (SELECT value FROM json_each(?)))", ServerActor, jsonList(serverAuditCodes))
	if f.Query != "" {
		clause, a := textMatch(f.Query, "action", "target", "actor", "ip")
		add(clause, a...)
	}
	f.addTimes(add)
	f.addCursor('a', add)
	return strings.Join(where, " AND "), args, true
}

// ServerActor is the actor of the audit entries the server writes itself.
const ServerActor = "server"

// serverAuditCodes are the audit actions by ServerActor that the site logs
// show as system events of the camera (written from the camera.changed
// event), so they are not listed twice.
var serverAuditCodes = []string{"camera.network_lost", "camera.network_unconfirmed"}

// foldFunc is the SQL function that lowercases text as Go does, for
// letters past ASCII, which SQLite's lower() leaves as they are.
const foldFunc = "amax_lower"

func init() {
	sqlite.MustRegisterDeterministicScalarFunction(foldFunc, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return strings.ToLower(v), nil
		case []byte:
			return strings.ToLower(string(v)), nil
		case nil:
			return "", nil
		default:
			return fmt.Sprint(v), nil
		}
	})
}

// textMatch is a clause that finds q in any of cols, in any case. A
// search in plain ASCII uses SQLite's lower(), which is quicker; other
// text uses foldFunc, so "östra" finds "Östra port".
func textMatch(q string, cols ...string) (string, []any) {
	fold := "lower"
	for i := 0; i < len(q); i++ {
		if q[i] >= utf8.RuneSelf {
			fold = foldFunc
			break
		}
	}
	q = strings.ToLower(q)
	ors := make([]string, len(cols))
	args := make([]any, len(cols))
	for i, c := range cols {
		ors[i] = "instr(" + fold + "(" + c + "), ?) > 0"
		args[i] = q
	}
	return "(" + strings.Join(ors, " OR ") + ")", args
}

// addTimes adds f's From and To. Entries are kept to the second: one in
// the second To falls in is before it only when To is past the second's
// start.
func (f LogFilter) addTimes(add func(string, ...any)) {
	if !f.From.IsZero() {
		from := f.From.Unix()
		if f.From.Nanosecond() > 0 {
			from++
		}
		add("at >= ?", from)
	}
	if !f.To.IsZero() {
		to := f.To.Unix()
		if f.To.Nanosecond() > 0 {
			to++
		}
		add("at < ?", to)
	}
}

// addCursor adds the entries of table src (s or a) that come after
// f.Before.
func (f LogFilter) addCursor(src byte, add func(string, ...any)) {
	c := f.Before
	if c.IsZero() {
		return
	}
	switch {
	case src == c.Src:
		// The "<=" lets SQLite read a range of the time index; the rest
		// is the keyset.
		add("at <= ? AND (at < ? OR id < ?)", c.At, c.At, c.ID)
	case src > c.Src:
		// System events of the same second come before audit entries.
		add("at < ?", c.At)
	default:
		add("at <= ?", c.At)
	}
}

// Logs lists the entries f picks, newest first. More is true when there
// are older ones past the limit; page on with Before set to the last
// entry's Cursor.
func (s *Store) Logs(ctx context.Context, f LogFilter) (entries []LogEntry, more bool, err error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = DefaultLogPage
	case limit > MaxLogPage:
		limit = MaxLogPage
	}
	entries, err = s.logPage(ctx, f, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(entries) > limit {
		entries, more = entries[:limit], true
	}
	return entries, more, nil
}

// EachLog calls fn for each entry f picks, newest first, up to
// MaxLogExport (LogsTruncated says whether there are more). It reads
// them a page at a time (see eachPage).
func (s *Store) EachLog(ctx context.Context, f LogFilter, fn func(LogEntry) error) error {
	for n := 0; n < MaxLogExport; {
		want := min(eachPage, MaxLogExport-n)
		page, err := s.logPage(ctx, f, want)
		if err != nil {
			return err
		}
		for _, e := range page {
			n++
			if err := fn(e); err != nil {
				return err
			}
		}
		if len(page) < want {
			return nil
		}
		f.Before = page[len(page)-1].cursor
	}
	return nil
}

// logQuery is the query for up to size of the entries f picks, newest
// first, from f.Before.
func (f LogFilter) logQuery(size int) (string, []any) {
	sysWhere, args := f.systemWhere()
	q := `SELECT * FROM (SELECT at, 's', id, type, severity, source_kind, source_id, source_name, code, message, data
		FROM system_events WHERE ` + sysWhere + ` ORDER BY at DESC, id DESC LIMIT ?)`
	args = append(args, size)
	if auditWhere, auditArgs, ok := f.auditWhere(); ok {
		q += ` UNION ALL SELECT * FROM (SELECT at, 'a', id, '` + LogUser + `', ` + auditSeverity + `, '` + SourceUser + `', 0, actor, action, target,
			CASE WHEN ip = '' THEN '' ELSE json_object('ip', ip) END
			FROM audit WHERE ` + auditWhere + ` ORDER BY at DESC, id DESC LIMIT ?)`
		args = append(append(args, auditArgs...), size)
	}
	return q + ` ORDER BY 1 DESC, 2 DESC, 3 DESC LIMIT ?`, append(args, size)
}

// LogsTruncated reports whether f picks more entries than EachLog gives.
func (s *Store) LogsTruncated(ctx context.Context, f LogFilter) (bool, error) {
	f.Before = LogCursor{}
	q, args := f.logQuery(MaxLogExport + 1)
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM (`+q+`) LIMIT 1 OFFSET ?`, append(args, MaxLogExport)...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// logPage reads up to size of the entries f picks, newest first, from
// f.Before.
func (s *Store) logPage(ctx context.Context, f LogFilter, size int) ([]LogEntry, error) {
	q, args := f.logQuery(size)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]LogEntry, 0, min(size, 64))
	for rows.Next() {
		var e LogEntry
		var at, id int64
		var src, data string
		if err := rows.Scan(&at, &src, &id, &e.Type, &e.Severity, &e.SourceKind, &e.SourceID, &e.SourceName, &e.Code, &e.Message, &data); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.ID = src + strconv.FormatInt(id, 10)
		e.cursor = LogCursor{At: at, Src: src[0], ID: id}
		if data != "" && json.Valid([]byte(data)) {
			e.Data = json.RawMessage(data)
		}
		page = append(page, e)
	}
	return page, rows.Err()
}

// MaxSystemEvents is the most system events kept. Past it the oldest go,
// however long event history is kept, so that a source that keeps
// logging cannot fill the disk while history is kept for good
// (TrimSystemEvents).
const MaxSystemEvents = 500_000

// TrimSystemEvents deletes the oldest system events past the newest keep,
// in batches. It returns how many went.
func (s *Store) TrimSystemEvents(ctx context.Context, keep int) (int64, error) {
	var last int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM system_events ORDER BY id DESC LIMIT 1 OFFSET ?`, max(keep, 0)).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM system_events WHERE id IN (SELECT id FROM system_events WHERE id <= ? ORDER BY id LIMIT ?)`, last, systemPruneBatch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < systemPruneBatch {
			return total, nil
		}
	}
}

// systemPruneBatch is how many system events one delete takes, so
// pruning a large log doesn't hold the database for long.
const systemPruneBatch = 5000

// PruneSystemEvents deletes system events from before 'before', with the
// rest of the event history. It returns how many went.
func (s *Store) PruneSystemEvents(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM system_events WHERE id IN (SELECT id FROM system_events WHERE at < ? ORDER BY at LIMIT ?)`, before.Unix(), systemPruneBatch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < systemPruneBatch {
			return total, nil
		}
	}
}
