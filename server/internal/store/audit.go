package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Audit log limits: a page lists at most MaxAuditPage entries, and a
// download at most MaxAuditExport.
const (
	MaxAuditPage     = 1000
	DefaultAuditPage = 200
	MaxAuditExport   = 100_000
	// MaxAuditQuery is the longest text an audit search takes.
	MaxAuditQuery = 200
)

// Audit log retention, in days: entries older are deleted each day. 0
// keeps them forever; otherwise at least MinAuditRetentionDays.
const (
	DefaultAuditRetentionDays = 365
	MinAuditRetentionDays     = 30
	MaxAuditRetentionDays     = 3660
)

// ErrBadAuditRetention means an audit retention was out of range.
var ErrBadAuditRetention = fmt.Errorf("keep the audit log for %d to %d days, or 0 to keep it forever", MinAuditRetentionDays, MaxAuditRetentionDays)

const auditSettingsKey = "audit_settings"

// AuditFilter picks audit entries. Empty fields pick everything.
type AuditFilter struct {
	// Actor is who did it: the whole name, in any case.
	Actor string
	// Action is the start of the action, such as "user." or "alarm.".
	Action string
	// Query is text in the action, target or address, in any case.
	Query string
	// After and Before bound when it happened: at or after After, before
	// Before.
	After, Before time.Time
	// BeforeID lists only entries older than this one, for paging.
	BeforeID int64
	// Limit is the most entries listed: DefaultAuditPage when 0, at most
	// MaxAuditPage (or MaxAuditExport, for EachAudit).
	Limit int
}

func (f AuditFilter) where() (string, []any) {
	where := []string{"1 = 1"}
	var args []any
	add := func(clause string, a ...any) {
		where = append(where, clause)
		args = append(args, a...)
	}
	if f.Actor != "" {
		add("actor = ? COLLATE NOCASE", f.Actor)
	}
	if f.Action != "" {
		add("substr(action, 1, ?) = ?", utf8.RuneCountInString(f.Action), f.Action)
	}
	if q := strings.ToLower(f.Query); q != "" {
		add("(instr(lower(action), ?) > 0 OR instr(lower(target), ?) > 0 OR instr(lower(ip), ?) > 0)", q, q, q)
	}
	if !f.After.IsZero() {
		add("at >= ?", f.After.Unix())
	}
	if !f.Before.IsZero() {
		// Entries are kept to the second: one in the second Before falls
		// in is before it only when Before is past the second's start.
		before := f.Before.Unix()
		if f.Before.Nanosecond() > 0 {
			before++
		}
		add("at < ?", before)
	}
	if f.BeforeID > 0 {
		add("id < ?", f.BeforeID)
	}
	return strings.Join(where, " AND "), args
}

// AuditEntries lists the entries f picks, newest first. More is true when
// there are older ones past the limit; page on with BeforeID set to the
// last entry's id.
func (s *Store) AuditEntries(ctx context.Context, f AuditFilter) (entries []AuditEntry, more bool, err error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = DefaultAuditPage
	case limit > MaxAuditPage:
		limit = MaxAuditPage
	}
	entries = []AuditEntry{}
	err = s.eachAudit(ctx, f, limit+1, func(e AuditEntry) error {
		if len(entries) == limit {
			more = true
			return errStop
		}
		entries = append(entries, e)
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return entries, more, err
}

// errStop ends a walk over rows early.
var errStop = errors.New("stop")

// EachAudit calls fn for each entry f picks, newest first, up to
// MaxAuditExport.
func (s *Store) EachAudit(ctx context.Context, f AuditFilter, fn func(AuditEntry) error) error {
	return s.eachAudit(ctx, f, MaxAuditExport, fn)
}

// AuditTruncated reports whether f picks more entries than EachAudit gives.
func (s *Store) AuditTruncated(ctx context.Context, f AuditFilter) (bool, error) {
	where, args := f.where()
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM audit WHERE `+where+` ORDER BY id DESC LIMIT 1 OFFSET ?`, append(args, MaxAuditExport)...).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// eachAudit calls fn for up to limit entries f picks, newest first. It
// reads them a page at a time (see eachPage).
func (s *Store) eachAudit(ctx context.Context, f AuditFilter, limit int, fn func(AuditEntry) error) error {
	where, args := f.where()
	var last int64
	for n := 0; n < limit; {
		want := min(eachPage, limit-n)
		page, err := s.auditPage(ctx, where, args, last, want)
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
			break
		}
		last = page[len(page)-1].ID
	}
	return nil
}

// auditPage reads up to size of the entries a filter picks, newest first,
// older than the entry with id before (0 from the newest).
func (s *Store) auditPage(ctx context.Context, where string, args []any, before int64, size int) ([]AuditEntry, error) {
	args = slices.Clone(args)
	if before != 0 {
		where += " AND id < ?"
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, actor, action, target, ip FROM audit WHERE `+where+` ORDER BY id DESC LIMIT ?`, append(args, size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]AuditEntry, 0, size)
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.Actor, &e.Action, &e.Target, &e.IP); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		page = append(page, e)
	}
	return page, rows.Err()
}

// SignIn is an address a user signed in from, and when they last did.
type SignIn struct {
	Username string
	IP       string
	At       time.Time
}

// SignIns lists, from the audit log, each address a user signed in from
// since since, with when they last did.
func (s *Store) SignIns(ctx context.Context, since time.Time) ([]SignIn, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT actor, ip, MAX(at) FROM audit WHERE at >= ? AND action = 'login' GROUP BY actor, ip`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ins []SignIn
	for rows.Next() {
		var in SignIn
		var at int64
		if err := rows.Scan(&in.Username, &in.IP, &at); err != nil {
			return nil, err
		}
		in.At = time.Unix(at, 0).UTC()
		ins = append(ins, in)
	}
	return ins, rows.Err()
}

// AuditSettings says how long the audit log is kept.
type AuditSettings struct {
	// RetentionDays is how many days entries are kept; 0 is forever.
	RetentionDays int `json:"retention_days"`
}

// Check reports whether the settings are allowed.
func (a AuditSettings) Check() error {
	if a.RetentionDays != 0 && (a.RetentionDays < MinAuditRetentionDays || a.RetentionDays > MaxAuditRetentionDays) {
		return ErrBadAuditRetention
	}
	return nil
}

// AuditSettings returns how long the audit log is kept.
func (s *Store) AuditSettings(ctx context.Context) (AuditSettings, error) {
	a := AuditSettings{RetentionDays: DefaultAuditRetentionDays}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, auditSettingsKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil || a.Check() != nil {
		// Damaged settings keep the log for the default time rather
		// than deleting it early.
		return AuditSettings{RetentionDays: DefaultAuditRetentionDays}, nil
	}
	return a, nil
}

// SetAuditSettings saves how long the audit log is kept. Errors:
// ErrBadAuditRetention.
func (s *Store) SetAuditSettings(ctx context.Context, a AuditSettings) error {
	if err := a.Check(); err != nil {
		return err
	}
	b, _ := json.Marshal(a)
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, auditSettingsKey, string(b))
	return err
}

// auditPruneBatch is how many entries one delete takes, so pruning a
// large log doesn't hold the database for long.
const auditPruneBatch = 5000

// PruneAudit deletes audit entries older than the retention allows, as
// of now, and records that it did. It returns how many went.
func (s *Store) PruneAudit(ctx context.Context, now time.Time) (int64, error) {
	set, err := s.AuditSettings(ctx)
	if err != nil || set.RetentionDays == 0 {
		return 0, err
	}
	cutoff := now.AddDate(0, 0, -set.RetentionDays)
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM audit WHERE id IN (SELECT id FROM audit WHERE at < ? ORDER BY id LIMIT ?)`, cutoff.Unix(), auditPruneBatch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < auditPruneBatch {
			break
		}
	}
	if total > 0 {
		target := fmt.Sprintf("%d entries from before %s (kept %d days)", total, cutoff.UTC().Format(time.RFC3339), set.RetentionDays)
		if err := s.Audit(ctx, "server", "audit.prune", target, ""); err != nil {
			return total, err
		}
	}
	return total, nil
}
