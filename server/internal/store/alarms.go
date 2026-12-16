package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Alarm is a period when a camera reported motion, tampering or an active input.
type Alarm struct {
	ID       int64      `json:"id"`
	CameraID int64      `json:"camera_id"`
	Kind     string     `json:"kind"`
	Source   string     `json:"source,omitempty"`
	Started  time.Time  `json:"started_at"`
	Ended    *time.Time `json:"ended_at,omitempty"`
	// Priority is 1 (low) to 4 (critical), set from the kind when the
	// alarm starts.
	Priority int `json:"priority"`
	// State is waiting, in_hand, snoozed, acknowledged or resolved, as
	// it was when the alarm was read.
	State string `json:"state"`
	// Acked is when someone acknowledged it, and AckedBy who.
	Acked   *time.Time `json:"acked_at,omitempty"`
	AckedBy string     `json:"acked_by,omitempty"`
	// AutoAcknowledged says the server acknowledged it as it started,
	// because the alarm settings ask for that for its kind
	// (AlarmSettings.AutoAcknowledge). AckedBy is then AutoAckBy.
	AutoAcknowledged bool `json:"auto_acknowledged"`
	// HasPicture says the server kept a picture of the camera's view from
	// when the alarm started (AlarmPicture).
	HasPicture bool `json:"has_picture"`
	// ClaimedBy is the operator dealing with it, since Claimed, so others
	// know it is in hand before it is acknowledged.
	Claimed   *time.Time `json:"claimed_at,omitempty"`
	ClaimedBy string     `json:"claimed_by,omitempty"`
	// ForwardedTo is who the alarm was passed to, while they hold it.
	ForwardedTo string `json:"forwarded_to,omitempty"`
	// Resolved is when someone closed the handling, ResolvedBy who, and
	// Disposition the outcome they picked (empty for none).
	Resolved    *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy  string     `json:"resolved_by,omitempty"`
	Disposition string     `json:"disposition,omitempty"`
	// SnoozedUntil is when a snoozed alarm comes back to the waiting
	// queue, and SnoozedBy who snoozed it. Both are left out once the
	// snooze is over.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	SnoozedBy    string     `json:"snoozed_by,omitempty"`
	// Escalations counts how often the alarm waited too long, the last
	// time at Escalated.
	Escalated   *time.Time `json:"escalated_at,omitempty"`
	Escalations int        `json:"escalations"`
	// RuleID is the rule whose response plan applies, if any.
	RuleID int64 `json:"rule_id,omitempty"`
	// Notes, History and Plan are filled in only for a single alarm: the
	// entries with text, every timeline entry, and the rule's plan.
	Notes   []AlarmNote `json:"notes,omitempty"`
	History []AlarmNote `json:"history,omitempty"`
	Plan    []string    `json:"plan,omitempty"`
}

// Alarm states.
const (
	// AlarmWaiting: nobody has acknowledged or claimed it.
	AlarmWaiting = "waiting"
	// AlarmInHand: someone claimed it and has not acknowledged it yet.
	AlarmInHand = "in_hand"
	// AlarmSnoozed: hidden from the waiting queue until SnoozedUntil.
	AlarmSnoozed = "snoozed"
	// AlarmAcknowledged: acknowledged, not yet resolved.
	AlarmAcknowledged = "acknowledged"
	// AlarmResolved: handled, usually with an outcome.
	AlarmResolved = "resolved"
)

// AlarmStates lists the states, in the order an alarm goes through them.
var AlarmStates = []string{AlarmWaiting, AlarmInHand, AlarmSnoozed, AlarmAcknowledged, AlarmResolved}

// StateAt is the alarm's state at a time.
func (a Alarm) StateAt(now time.Time) string {
	switch {
	case a.Resolved != nil:
		return AlarmResolved
	case a.Acked != nil:
		return AlarmAcknowledged
	case a.SnoozedUntil != nil && a.SnoozedUntil.After(now):
		return AlarmSnoozed
	case a.ClaimedBy != "":
		return AlarmInHand
	}
	return AlarmWaiting
}

// AlarmNote is an entry in an alarm's timeline: something an operator
// wrote, or something that happened to it.
type AlarmNote struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
	// By is who did it; empty for the server itself (escalation).
	By string `json:"by"`
	// Action is one of the AlarmAction constants.
	Action string `json:"action"`
	// Text is what the user wrote, if anything.
	Text string `json:"text"`
	// Detail is the outcome code (resolved), minutes (snoozed, 0 when
	// woken early), the user it went to (forwarded), the count
	// (escalated) or AutoAckDetail (acknowledged by the server as the
	// alarm started).
	Detail string `json:"detail,omitempty"`
}

// An alarm the server acknowledges as it starts, as the alarm settings
// ask for its kind, has AutoAckBy as its acked_by, and its timeline
// entry has AutoAckBy as by and AutoAckDetail as detail. AutoAckBy can
// also be someone's username, so Alarm.AutoAcknowledged and the detail
// are what tell it apart.
const (
	AutoAckBy     = "Automatic"
	AutoAckDetail = "automatic"
)

// Timeline actions.
const (
	AlarmActionClaimed      = "claimed"
	AlarmActionReleased     = "released"
	AlarmActionAcknowledged = "acknowledged"
	AlarmActionResolved     = "resolved"
	AlarmActionSnoozed      = "snoozed"
	AlarmActionForwarded    = "forwarded"
	AlarmActionEscalated    = "escalated"
	AlarmActionNote         = "note"
)

// MaxAlarmNote is the longest note, in characters.
const MaxAlarmNote = 2000

// MaxSnoozeMinutes is the longest snooze: 8 hours.
const MaxSnoozeMinutes = 480

// Escalation limits: an alarm is escalated at most MaxEscalations times,
// and not once it is older than EscalationWindow, when it is no longer
// waiting but forgotten. At most maxEscalationsPerRun go at once.
const (
	MaxEscalations       = 10
	EscalationWindow     = 24 * time.Hour
	maxEscalationsPerRun = 200
)

// escalateFromKey, in settings, holds when a database from before
// escalation was upgraded, in Unix milliseconds: older alarms never
// escalate.
const escalateFromKey = "alarms_escalate_from"

// activityKinds report activity in view: motion, and the cameras'
// analytics detections of a person, a vehicle or another object. Like
// the app, the server treats them as needing no acknowledgement: they
// never escalate and don't count as waiting in reports. Area intrusion
// and left objects are not among them; they are alarms.
var activityKinds = []string{"motion", "person", "vehicle", "object", "line_crossing", "loitering", "crowd"}

// NeedsAcknowledging reports whether alarms of a kind wait for someone to
// acknowledge them: every kind but motion and detections.
func NeedsAcknowledging(kind string) bool { return !slices.Contains(activityKinds, kind) }

// Errors from alarm handling.
var (
	// ErrBadNote means a note was empty or too long.
	ErrBadNote         = errors.New("a note must be 1 to 2000 characters")
	ErrAlarmAcked      = errors.New("the alarm is already acknowledged")
	ErrAlarmResolved   = errors.New("the alarm is already resolved")
	ErrAlarmNotSnoozed = errors.New("the alarm is not snoozed")
	ErrBadSnooze       = errors.New("snooze for 1 to 480 minutes, or 0 to wake it now")
	ErrNeedDisposition = errors.New("choose an outcome")
	ErrBadDisposition  = errors.New("that outcome is not in the list")
)

const alarmsSchema = `
CREATE TABLE IF NOT EXISTS alarms (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	camera_id  INTEGER NOT NULL,
	kind       TEXT NOT NULL,
	source     TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at   INTEGER,
	acked_at   INTEGER,
	acked_by   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS alarms_started ON alarms (started_at);
CREATE INDEX IF NOT EXISTS alarms_camera ON alarms (camera_id, started_at);
CREATE INDEX IF NOT EXISTS alarms_open ON alarms (camera_id, kind, source) WHERE ended_at IS NULL;
CREATE TABLE IF NOT EXISTS alarm_notes (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	alarm_id INTEGER NOT NULL REFERENCES alarms(id) ON DELETE CASCADE,
	at       INTEGER NOT NULL,
	author   TEXT NOT NULL,
	text     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS alarm_notes_alarm ON alarm_notes (alarm_id);
`

// alarmsQueueIndex suits the open queue: unacknowledged alarms by
// priority, then time. The others suit the lists of one state, which
// would otherwise walk the many unacknowledged motion alarms, and users
// limited to a few cameras. They are made once the columns exist.
const alarmsQueueIndex = `CREATE INDEX IF NOT EXISTS alarms_queue ON alarms (acked_at, priority, started_at);
CREATE INDEX IF NOT EXISTS alarms_camera_queue ON alarms (camera_id, acked_at, priority, started_at);
CREATE INDEX IF NOT EXISTS alarms_snoozed ON alarms (snoozed_until) WHERE snoozed_until IS NOT NULL;
CREATE INDEX IF NOT EXISTS alarms_in_hand ON alarms (priority, started_at) WHERE acked_at IS NULL AND claimed_by != '';
CREATE INDEX IF NOT EXISTS alarms_acknowledged ON alarms (started_at) WHERE acked_at IS NOT NULL AND resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS alarms_resolved ON alarms (started_at) WHERE resolved_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS alarms_claimed_by ON alarms (claimed_by COLLATE NOCASE, started_at) WHERE claimed_by != '';
CREATE INDEX IF NOT EXISTS alarms_claimed ON alarms (started_at) WHERE claimed_by != ''`

// stateIndex is the index that lists the alarms of a state, when one
// does better than the planner's choice: with no statistics it takes
// "acked_at IS NULL" to pick few alarms, when most are motion
// nobody acknowledges.
var stateIndex = map[string]string{
	AlarmSnoozed:      "alarms_snoozed",
	AlarmInHand:       "alarms_in_hand",
	AlarmAcknowledged: "alarms_acknowledged",
	AlarmResolved:     "alarms_resolved",
}

// claimedIndex is the index that lists the alarms someone has, for
// AlarmFilter.Claimed: one user's by name, or anyone's in time order.
// Nobody claims motion, so either walks far fewer alarms than the time
// order would to find a user's few (as History's Mine pages through).
// A state's own index wins, except over one user's: in hand is the only
// state with fewer alarms than one user has had.
func claimedIndex(f AlarmFilter) string {
	switch {
	case f.Claimed == ClaimedMine && f.State != AlarmInHand:
		return "alarms_claimed_by"
	case f.Claimed == ClaimedOthers && stateIndex[f.State] == "":
		return "alarms_claimed"
	}
	return ""
}

// fewOnCameras is how many alarms a user limited to some cameras may
// have on them for their list to be read camera by camera and sorted.
// With more, walking every alarm in order finds theirs soon enough.
const fewOnCameras = 10_000

// alarmColumns are the columns scanAlarm reads, in order, from the
// alarms table (which must be called alarms in the query).
const alarmColumns = `id, camera_id, kind, source, started_at, ended_at, acked_at, acked_by, claimed_at, claimed_by, rule_id,
	priority, resolved_at, resolved_by, disposition, snoozed_until, snoozed_by, escalated_at, escalations, forwarded_to,
	acked_auto, EXISTS (SELECT 1 FROM alarm_pictures WHERE alarm_pictures.alarm_id = alarms.id)`

func scanAlarm(row scanner) (Alarm, error) { return scanAlarmAt(row, time.Now()) }

// scanAlarmAt reads an alarm, with its state at now.
func scanAlarmAt(row scanner, now time.Time) (Alarm, error) {
	var a Alarm
	var started int64
	var ended, acked, claimed, resolved, snoozed, escalated sql.NullInt64
	if err := row.Scan(&a.ID, &a.CameraID, &a.Kind, &a.Source, &started, &ended, &acked, &a.AckedBy, &claimed, &a.ClaimedBy, &a.RuleID,
		&a.Priority, &resolved, &a.ResolvedBy, &a.Disposition, &snoozed, &a.SnoozedBy, &escalated, &a.Escalations, &a.ForwardedTo,
		&a.AutoAcknowledged, &a.HasPicture); err != nil {
		return Alarm{}, err
	}
	a.Started = time.UnixMilli(started).UTC()
	for _, v := range []struct {
		n   sql.NullInt64
		dst **time.Time
	}{{ended, &a.Ended}, {acked, &a.Acked}, {claimed, &a.Claimed}, {resolved, &a.Resolved}, {snoozed, &a.SnoozedUntil}, {escalated, &a.Escalated}} {
		if v.n.Valid {
			t := time.UnixMilli(v.n.Int64).UTC()
			*v.dst = &t
		}
	}
	if a.Priority < PriorityLow || a.Priority > PriorityCritical {
		a.Priority = DefaultPriority(a.Kind)
	}
	if a.SnoozedUntil != nil && (!a.SnoozedUntil.After(now) || a.Acked != nil) {
		// The snooze is over; when it ended still counts for escalation.
		a.SnoozedUntil, a.SnoozedBy = nil, ""
	}
	a.State = a.StateAt(now)
	return a, nil
}

// Alarm returns one alarm, or ErrNotFound.
func (s *Store) Alarm(ctx context.Context, id int64) (Alarm, error) {
	a, err := scanAlarm(s.db.QueryRowContext(ctx, `SELECT `+alarmColumns+` FROM alarms WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, ErrNotFound
	}
	return a, err
}

// SetAlarmRule records which rule's response plan applies to an alarm,
// unless one already does.
func (s *Store) SetAlarmRule(ctx context.Context, id, ruleID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE alarms SET rule_id = ? WHERE id = ? AND rule_id = 0`, ruleID, id)
	return err
}

// alarmTx runs fn in a transaction with the alarm's handling state,
// then returns the alarm as it is after. fn's error is returned as is,
// so callers see ErrAlarmAcked and the like.
func (s *Store) alarmTx(ctx context.Context, id int64, fn func(tx *sql.Tx, l alarmHandling) error) (Alarm, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Alarm{}, err
	}
	defer tx.Rollback()
	var l alarmHandling
	var acked, resolved sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT acked_at, resolved_at, snoozed_until, claimed_by FROM alarms WHERE id = ?`, id).
		Scan(&acked, &resolved, &l.snoozedUntil, &l.claimedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, ErrNotFound
	}
	if err != nil {
		return Alarm{}, err
	}
	l.acked, l.resolved = acked.Valid, resolved.Valid
	if err := fn(tx, l); err != nil {
		return Alarm{}, err
	}
	if err := tx.Commit(); err != nil {
		return Alarm{}, err
	}
	return s.Alarm(ctx, id)
}

// alarmHandling is what the handling of an alarm depends on.
type alarmHandling struct {
	acked, resolved bool
	snoozedUntil    sql.NullInt64
	claimedBy       string
}

// snoozedAt reports whether the alarm is snoozed at t.
func (l alarmHandling) snoozedAt(t time.Time) bool {
	return l.snoozedUntil.Valid && l.snoozedUntil.Int64 > t.UTC().UnixMilli()
}

// addAlarmEntry writes an entry in an alarm's timeline.
func addAlarmEntry(ctx context.Context, tx *sql.Tx, id int64, at time.Time, by, action, text, detail string) (AlarmNote, error) {
	at = at.UTC().Truncate(time.Millisecond)
	res, err := tx.ExecContext(ctx, `INSERT INTO alarm_notes (alarm_id, at, author, text, action, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		id, at.UnixMilli(), by, text, action, detail)
	if err != nil {
		return AlarmNote{}, err
	}
	nid, err := res.LastInsertId()
	return AlarmNote{ID: nid, At: at, By: by, Action: action, Text: text, Detail: detail}, err
}

// cleanNote trims an optional note and checks its length.
func cleanNote(text string) (string, error) {
	text = strings.TrimSpace(text)
	if len([]rune(text)) > MaxAlarmNote {
		return "", ErrBadNote
	}
	return text, nil
}

// ClaimAlarm records that a user is dealing with an alarm, or with
// release that they no longer are. Anyone may take over a claim; only an
// unacknowledged alarm can be claimed (ErrAlarmAcked). A change of hands
// ends a forward.
func (s *Store) ClaimAlarm(ctx context.Context, id int64, by string, release bool, at time.Time) (Alarm, error) {
	return s.alarmTx(ctx, id, func(tx *sql.Tx, l alarmHandling) error {
		if release {
			if l.claimedBy == "" {
				return nil
			}
			if _, err := tx.ExecContext(ctx, `UPDATE alarms SET claimed_at = NULL, claimed_by = '', forwarded_to = '' WHERE id = ?`, id); err != nil {
				return err
			}
			_, err := addAlarmEntry(ctx, tx, id, at, by, AlarmActionReleased, "", "")
			return err
		}
		if l.acked {
			return ErrAlarmAcked
		}
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET claimed_at = ?, claimed_by = ?, forwarded_to = '' WHERE id = ?`,
			at.UTC().UnixMilli(), by, id); err != nil {
			return err
		}
		if l.claimedBy == by {
			return nil
		}
		_, err := addAlarmEntry(ctx, tx, id, at, by, AlarmActionClaimed, "", "")
		return err
	})
}

// AddAlarmNote adds an operator's note to an alarm.
func (s *Store) AddAlarmNote(ctx context.Context, id int64, by, text string, at time.Time) (AlarmNote, error) {
	text, err := cleanNote(text)
	if err != nil || text == "" {
		return AlarmNote{}, ErrBadNote
	}
	var n AlarmNote
	_, err = s.alarmTx(ctx, id, func(tx *sql.Tx, _ alarmHandling) error {
		var err error
		n, err = addAlarmEntry(ctx, tx, id, at, by, AlarmActionNote, text, "")
		return err
	})
	return n, err
}

// AlarmNotes lists an alarm's timeline entries that have text, oldest
// first: notes, and what operators wrote when acknowledging, resolving,
// snoozing or forwarding it.
func (s *Store) AlarmNotes(ctx context.Context, id int64) ([]AlarmNote, error) {
	return s.alarmEntries(ctx, id, true)
}

// AlarmHistory lists every entry in an alarm's timeline, oldest first.
func (s *Store) AlarmHistory(ctx context.Context, id int64) ([]AlarmNote, error) {
	return s.alarmEntries(ctx, id, false)
}

func (s *Store) alarmEntries(ctx context.Context, id int64, withText bool) ([]AlarmNote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, author, action, text, detail FROM alarm_notes
		WHERE alarm_id = ? AND (? = 0 OR text != '') ORDER BY at, id`, id, withText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlarmNote{}
	for rows.Next() {
		var n AlarmNote
		var at int64
		if err := rows.Scan(&n.ID, &at, &n.By, &n.Action, &n.Text, &n.Detail); err != nil {
			return nil, err
		}
		n.At = time.UnixMilli(at).UTC()
		out = append(out, n)
	}
	return out, rows.Err()
}

// StartAlarm records that an alarm began, unless the same one is already
// open, with its kind's priority from the alarm settings. It returns the
// alarm, and false when it was already open.
func (s *Store) StartAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (Alarm, bool, error) {
	return s.StartAlarmPriority(ctx, cameraID, kind, source, at, PriorityUnknown)
}

// StartAlarmPriority is StartAlarm with a priority from 1 to 4; another
// value means the kind's. An alarm already open keeps its own.
//
// An alarm of a kind the alarm settings acknowledge automatically
// (AlarmSettings.AutoAcknowledge) is acknowledged in the same step, as
// it starts, by AutoAckBy: it never waits or escalates, and its timeline
// says so. The caller announces that as it would any acknowledgement.
func (s *Store) StartAlarmPriority(ctx context.Context, cameraID int64, kind, source string, at time.Time, priority int) (Alarm, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Alarm{}, false, err
	}
	defer tx.Rollback()
	open, err := scanAlarm(tx.QueryRowContext(ctx, `SELECT `+alarmColumns+` FROM alarms WHERE camera_id = ? AND kind = ? AND source = ? AND ended_at IS NULL`,
		cameraID, kind, source))
	if err == nil {
		return open, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, false, err
	}
	set, err := alarmSettings(ctx, tx)
	if err != nil {
		return Alarm{}, false, err
	}
	if priority < PriorityLow || priority > PriorityCritical {
		priority = set.PriorityFor(kind)
	}
	at = at.UTC().Truncate(time.Millisecond)
	res, err := tx.ExecContext(ctx, `INSERT INTO alarms (camera_id, kind, source, started_at, priority) VALUES (?, ?, ?, ?, ?)`,
		cameraID, kind, source, at.UnixMilli(), priority)
	if err != nil {
		return Alarm{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Alarm{}, false, err
	}
	a := Alarm{ID: id, CameraID: cameraID, Kind: kind, Source: source, Started: at, Priority: priority, State: AlarmWaiting}
	if set.AutoAcknowledges(kind) {
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET acked_at = ?, acked_by = ?, acked_auto = 1 WHERE id = ?`, at.UnixMilli(), AutoAckBy, id); err != nil {
			return Alarm{}, false, err
		}
		if _, err := addAlarmEntry(ctx, tx, id, at, AutoAckBy, AlarmActionAcknowledged, "", AutoAckDetail); err != nil {
			return Alarm{}, false, err
		}
		a.Acked, a.AckedBy, a.AutoAcknowledged, a.State = &at, AutoAckBy, true, AlarmAcknowledged
	}
	return a, true, tx.Commit()
}

// EndAlarm closes the open alarm, if there is one, and returns it. It
// finds and closes it in one transaction, so it cannot miss an alarm
// that StartAlarm opens at the same moment.
func (s *Store) EndAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (Alarm, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Alarm{}, false, err
	}
	defer tx.Rollback()
	at = at.UTC().Truncate(time.Millisecond)
	var id, ended int64
	err = tx.QueryRowContext(ctx, `UPDATE alarms SET ended_at = MAX(started_at, ?)
		WHERE camera_id = ? AND kind = ? AND source = ? AND ended_at IS NULL RETURNING id, ended_at`,
		at.UnixMilli(), cameraID, kind, source).Scan(&id, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, false, nil
	}
	if err != nil {
		return Alarm{}, false, err
	}
	if err := keepIncidentVideo(ctx, tx, id, ended); err != nil {
		return Alarm{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Alarm{}, false, err
	}
	a, err := s.Alarm(ctx, id)
	return a, err == nil, err
}

// keepIncidentVideo runs the bookmark of an incident that took an alarm
// while it was going on to the alarm's end, in Unix milliseconds, so the
// incident keeps its video to the end.
func keepIncidentVideo(ctx context.Context, tx *sql.Tx, alarmID, ended int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE bookmarks SET end_at = ?
		WHERE id IN (SELECT bookmark_id FROM incident_items WHERE type = 'alarm' AND ref_id = ? AND bookmark_id != 0) AND start_at < ? AND (end_at IS NULL OR end_at < ?)`,
		ended, alarmID, ended, ended)
	return err
}

// CloseOpenAlarms ends every open alarm at the given time. The server
// calls it at start, since it can't know what happened while it was down.
// Like EndAlarm, it keeps the video of incidents that took them.
func (s *Store) CloseOpenAlarms(ctx context.Context, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `UPDATE alarms SET ended_at = MAX(started_at, ?) WHERE ended_at IS NULL RETURNING id, ended_at`, at.UTC().UnixMilli())
	if err != nil {
		return err
	}
	var closed [][2]int64
	for rows.Next() {
		var id, ended int64
		if err := rows.Scan(&id, &ended); err != nil {
			rows.Close()
			return err
		}
		closed = append(closed, [2]int64{id, ended})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range closed {
		if err := keepIncidentVideo(ctx, tx, c[0], c[1]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AlarmFilter picks which alarms Alarms lists. CameraID 0 means every camera.
type AlarmFilter struct {
	// Only, when not nil, keeps to these cameras.
	Only     Restriction
	CameraID int64
	// After and Before bound the start time; zero means no bound.
	After, Before time.Time
	// BeforeID, with Before, also keeps the alarms that start at Before
	// with a lower id: the next page after an alarm in the newest-first
	// order (started_at, then id, both descending), so alarms that
	// start in the same millisecond are neither lost nor repeated at a
	// page boundary. 0 keeps only those before Before.
	BeforeID int64
	// Unacked lists only alarms nobody has acknowledged.
	Unacked bool
	// PriorityMin keeps alarms of at least this priority; 0 is all.
	PriorityMin int
	// State keeps alarms in one state (AlarmStates). AlarmWaiting is the
	// whole queue still to acknowledge: waiting and in hand, not snoozed.
	State string
	// Kinds keeps alarms of these kinds; empty is all.
	Kinds []string
	// Claimed keeps alarms by who has them (ClaimedMine, ClaimedOthers or
	// ClaimedNobody), as the claim says now: whoever took it, or the one
	// it was forwarded to. Empty is all.
	Claimed string
	// User is who ClaimedMine and ClaimedOthers are about.
	User string
	// ByPriority sorts by priority, highest first, then newest first;
	// otherwise newest first.
	ByPriority bool
	// Now is the time states are judged at; zero is now.
	Now   time.Time
	Limit int
}

// ErrBadAlarmState means an AlarmFilter named an unknown state.
var ErrBadAlarmState = errors.New("state must be waiting, in_hand, snoozed, acknowledged or resolved")

// Who has an alarm, for AlarmFilter.Claimed: the user (who took it, or
// had it forwarded to them), someone else, or nobody.
const (
	ClaimedMine   = "me"
	ClaimedOthers = "others"
	ClaimedNobody = "none"
)

// ErrBadClaimed means an AlarmFilter named an unknown Claimed.
var ErrBadClaimed = errors.New("claimed must be me, others or none")

// Alarms lists the alarms f picks, newest (or most urgent) first.
func (s *Store) Alarms(ctx context.Context, f AlarmFilter) ([]Alarm, error) {
	query, args, now, err := s.alarmsQuery(ctx, f)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alarm{}
	for rows.Next() {
		a, err := scanAlarmAt(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// alarmsQuery is the query Alarms runs for f, its arguments and the time
// states are judged at.
func (s *Store) alarmsQuery(ctx context.Context, f AlarmFilter) (string, []any, time.Time, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	where := []string{"1 = 1"}
	var args []any
	add := func(clause string, a ...any) {
		where = append(where, clause)
		args = append(args, a...)
	}
	if f.CameraID != 0 {
		add("camera_id = ?", f.CameraID)
	}
	// SQLite has no statistics here, so it takes "acked_at IS NULL" and
	// a few cameras to pick few alarms, when most alarms are motion that
	// nobody acknowledges. The index is chosen for it: one for who has
	// the alarms (claimedIndex); one for the state;
	// for someone limited to cameras with few alarms, those cameras'
	// (else they would walk every alarm there is to find theirs);
	// otherwise the time or queue order, leaving the others out with a
	// unary + (as sorting every alarm takes longer than walking to theirs).
	index := claimedIndex(f)
	if index == "" {
		index = stateIndex[f.State]
	}
	restricted := f.Only != nil && f.CameraID == 0
	if index == "" && restricted {
		var err error
		if index, err = s.fewAlarmsOn(ctx, f.Only, f.Unacked || f.State == AlarmWaiting); err != nil {
			return "", nil, time.Time{}, err
		}
	}
	cameraColumn, ackedColumn := "camera_id", "acked_at"
	if index == "" {
		if restricted {
			cameraColumn = "+camera_id"
		}
		if !f.ByPriority {
			ackedColumn = "+acked_at"
		}
	}
	if f.Only != nil {
		_, only := f.Only.sqlArgs()
		add(cameraColumn+" IN (SELECT value FROM json_each(?))", only)
	}
	if !f.Before.IsZero() {
		before := f.Before.UTC().UnixMilli()
		if f.BeforeID > 0 {
			// The "<=" lets SQLite read a range of the time index; the
			// rest is the keyset.
			add("started_at <= ? AND (started_at < ? OR id < ?)", before, before, f.BeforeID)
		} else {
			add("started_at < ?", before)
		}
	}
	if !f.After.IsZero() {
		add("started_at >= ?", f.After.UTC().UnixMilli())
	}
	if f.Unacked {
		add(ackedColumn + " IS NULL")
	}
	if f.PriorityMin > PriorityLow {
		add("priority >= ?", f.PriorityMin)
	}
	if len(f.Kinds) > 0 {
		b, _ := json.Marshal(f.Kinds)
		add("kind IN (SELECT value FROM json_each(?))", string(b))
	}
	// Usernames match whatever their case, as at sign-in. Forwarding an
	// alarm claims it for the one it goes to, so claimed_by says both.
	switch f.Claimed {
	case "":
	case ClaimedMine:
		add("claimed_by != '' AND claimed_by = ? COLLATE NOCASE", f.User)
	case ClaimedOthers:
		add("claimed_by != '' AND claimed_by != ? COLLATE NOCASE", f.User)
	case ClaimedNobody:
		add("claimed_by = ''")
	default:
		return "", nil, time.Time{}, ErrBadClaimed
	}
	now := f.Now
	if now.IsZero() {
		now = time.Now()
	}
	ms := now.UTC().UnixMilli()
	switch f.State {
	case "":
	case AlarmWaiting:
		add(ackedColumn+" IS NULL AND (snoozed_until IS NULL OR snoozed_until <= ?)", ms)
	case AlarmInHand:
		add("acked_at IS NULL AND claimed_by != '' AND (snoozed_until IS NULL OR snoozed_until <= ?)", ms)
	case AlarmSnoozed:
		add("acked_at IS NULL AND snoozed_until > ?", ms)
	case AlarmAcknowledged:
		add("acked_at IS NOT NULL AND resolved_at IS NULL")
	case AlarmResolved:
		add("resolved_at IS NOT NULL")
	default:
		return "", nil, now, ErrBadAlarmState
	}
	order := "started_at DESC, id DESC"
	if f.ByPriority {
		order = "priority DESC, " + order
	}
	from := "alarms"
	if index != "" {
		from += " INDEXED BY " + index
	}
	return `SELECT ` + alarmColumns + ` FROM ` + from + ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + order + ` LIMIT ?`,
		append(args, limit), now, nil
}

// fewAlarmsOn returns the index to read the alarms on cams by, unacked
// ones only or all, when there are few enough of them to sort
// (fewOnCameras), or "" when there are more.
func (s *Store) fewAlarmsOn(ctx context.Context, cams Restriction, unacked bool) (string, error) {
	_, only := cams.sqlArgs()
	index, where := "alarms_camera", ""
	if unacked {
		index, where = "alarms_camera_queue", " AND acked_at IS NULL"
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM alarms INDEXED BY `+index+`
		WHERE camera_id IN (SELECT value FROM json_each(?))`+where+` LIMIT ?)`, only, fewOnCameras).Scan(&n)
	if err != nil || n >= fewOnCameras {
		return "", err
	}
	return index, nil
}

// AckAlarm records that a user acknowledged an alarm. It returns false when
// there is no such alarm or it was already acknowledged.
func (s *Store) AckAlarm(ctx context.Context, id int64, by string, at time.Time) (Alarm, bool, error) {
	a, _, err := s.AcknowledgeAlarm(ctx, id, by, "", at)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrAlarmAcked) {
		return Alarm{}, false, nil
	}
	return a, err == nil, err
}

// AcknowledgeAlarm records that a user acknowledged an alarm, with an
// optional note, and returns the alarm and its timeline entry. Errors:
// ErrNotFound, ErrAlarmAcked, ErrBadNote.
func (s *Store) AcknowledgeAlarm(ctx context.Context, id int64, by, note string, at time.Time) (Alarm, AlarmNote, error) {
	note, err := cleanNote(note)
	if err != nil {
		return Alarm{}, AlarmNote{}, err
	}
	var entry AlarmNote
	a, err := s.alarmTx(ctx, id, func(tx *sql.Tx, l alarmHandling) error {
		if l.acked {
			return ErrAlarmAcked
		}
		var err error
		entry, err = ack(ctx, tx, id, by, note, at)
		return err
	})
	return a, entry, err
}

func ack(ctx context.Context, tx *sql.Tx, id int64, by, note string, at time.Time) (AlarmNote, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE alarms SET acked_at = ?, acked_by = ? WHERE id = ?`, at.UTC().UnixMilli(), by, id); err != nil {
		return AlarmNote{}, err
	}
	return addAlarmEntry(ctx, tx, id, at, by, AlarmActionAcknowledged, note, "")
}

// ResolveAlarm closes a user's handling of an alarm with an outcome
// (disposition) and an optional note, acknowledging it first if nobody
// had. The outcome must be one of the alarm settings' outcomes, or empty
// when they don't ask for one. It reports whether it acknowledged the
// alarm too. Errors: ErrNotFound, ErrAlarmResolved, ErrNeedDisposition,
// ErrBadDisposition, ErrBadNote.
func (s *Store) ResolveAlarm(ctx context.Context, id int64, by, disposition, note string, at time.Time) (Alarm, bool, AlarmNote, error) {
	note, err := cleanNote(note)
	if err != nil {
		return Alarm{}, false, AlarmNote{}, err
	}
	disposition = strings.TrimSpace(disposition)
	var acked bool
	var entry AlarmNote
	a, err := s.alarmTx(ctx, id, func(tx *sql.Tx, l alarmHandling) error {
		if l.resolved {
			return ErrAlarmResolved
		}
		set, err := alarmSettings(ctx, tx)
		if err != nil {
			return err
		}
		switch {
		case disposition == "" && set.RequireDisposition:
			return ErrNeedDisposition
		case disposition != "" && !set.HasDisposition(disposition):
			return ErrBadDisposition
		}
		if !l.acked {
			if _, err := ack(ctx, tx, id, by, "", at); err != nil {
				return err
			}
			acked = true
		}
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET resolved_at = ?, resolved_by = ?, disposition = ? WHERE id = ?`,
			at.UTC().UnixMilli(), by, disposition, id); err != nil {
			return err
		}
		entry, err = addAlarmEntry(ctx, tx, id, at, by, AlarmActionResolved, note, disposition)
		return err
	})
	return a, acked, entry, err
}

// SnoozeAlarm hides an unacknowledged alarm from the waiting queue for
// 1 to MaxSnoozeMinutes minutes, after which it comes back by itself; 0
// minutes wakes a snoozed alarm now. Snoozing again starts the time
// again. Errors: ErrNotFound, ErrAlarmAcked, ErrAlarmNotSnoozed,
// ErrBadSnooze, ErrBadNote.
func (s *Store) SnoozeAlarm(ctx context.Context, id int64, by string, minutes int, note string, at time.Time) (Alarm, AlarmNote, error) {
	if minutes < 0 || minutes > MaxSnoozeMinutes {
		return Alarm{}, AlarmNote{}, ErrBadSnooze
	}
	note, err := cleanNote(note)
	if err != nil {
		return Alarm{}, AlarmNote{}, err
	}
	var entry AlarmNote
	a, err := s.alarmTx(ctx, id, func(tx *sql.Tx, l alarmHandling) error {
		if l.acked {
			return ErrAlarmAcked
		}
		if minutes == 0 && !l.snoozedAt(at) {
			return ErrAlarmNotSnoozed
		}
		// Waking early ends the snooze now, which is when waiting starts
		// counting again for escalation.
		until := at.Add(time.Duration(minutes) * time.Minute)
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET snoozed_until = ?, snoozed_by = ? WHERE id = ?`,
			until.UTC().UnixMilli(), by, id); err != nil {
			return err
		}
		var err error
		entry, err = addAlarmEntry(ctx, tx, id, at, by, AlarmActionSnoozed, note, strconv.Itoa(minutes))
		return err
	})
	return a, entry, err
}

// ForwardAlarm passes an unacknowledged alarm to another user: it is
// claimed for them and wakes if it was snoozed, so they see it. The
// caller checks the user may handle it. Errors: ErrNotFound,
// ErrAlarmAcked, ErrBadNote.
func (s *Store) ForwardAlarm(ctx context.Context, id int64, by, to, note string, at time.Time) (Alarm, AlarmNote, error) {
	note, err := cleanNote(note)
	if err != nil {
		return Alarm{}, AlarmNote{}, err
	}
	var entry AlarmNote
	a, err := s.alarmTx(ctx, id, func(tx *sql.Tx, l alarmHandling) error {
		if l.acked {
			return ErrAlarmAcked
		}
		ms := at.UTC().UnixMilli()
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET claimed_at = ?, claimed_by = ?, forwarded_to = ?,
			snoozed_until = CASE WHEN snoozed_until > ? THEN ? ELSE snoozed_until END WHERE id = ?`,
			ms, to, to, ms, ms, id); err != nil {
			return err
		}
		var err error
		entry, err = addAlarmEntry(ctx, tx, id, at, by, AlarmActionForwarded, note, to)
		return err
	})
	return a, entry, err
}

// EscalateAlarms escalates the alarms that have waited too long at now:
// not acknowledged, not snoozed, of a priority the alarm settings give an
// escalation time, and waiting that long since they started, since a
// snooze ended or since they were last escalated, so never more than once
// per that time. Escalating counts and records it; it doesn't change the
// priority. It returns the alarms escalated.
func (s *Store) EscalateAlarms(ctx context.Context, now time.Time) ([]Alarm, error) {
	set, err := s.AlarmSettings(ctx)
	if err != nil {
		return nil, err
	}
	var priorities []int
	for p := PriorityLow; p <= PriorityCritical; p++ {
		if set.EscalationMinutes(p) > 0 {
			priorities = append(priorities, p)
		}
	}
	if len(priorities) == 0 {
		return nil, nil
	}
	pri, _ := json.Marshal(priorities)
	// Motion and detections need no acknowledgement, so nobody would
	// ever stop them escalating.
	activity, _ := json.Marshal(activityKinds)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ms := now.UTC().UnixMilli()
	from := ms - EscalationWindow.Milliseconds()
	// Alarms from before the server was upgraded to a release that
	// escalates were never meant to be acknowledged in time.
	var upgraded sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM settings WHERE key = ?`, escalateFromKey).Scan(&upgraded); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if upgraded.Valid && upgraded.Int64 > from {
		from = upgraded.Int64
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, priority, started_at, snoozed_until, escalated_at, escalations FROM alarms
		WHERE acked_at IS NULL AND priority IN (SELECT value FROM json_each(?)) AND started_at >= ? AND started_at <= ?
		AND escalations < ? AND (snoozed_until IS NULL OR snoozed_until <= ?)
		AND kind NOT IN (SELECT value FROM json_each(?))
		ORDER BY priority DESC, started_at, id`, string(pri), from, ms, MaxEscalations, ms, string(activity))
	if err != nil {
		return nil, err
	}
	type due struct {
		id    int64
		count int
	}
	var list []due
	for rows.Next() && len(list) < maxEscalationsPerRun {
		var id, started int64
		var priority, count int
		var snoozed, escalated sql.NullInt64
		if err := rows.Scan(&id, &priority, &started, &snoozed, &escalated, &count); err != nil {
			rows.Close()
			return nil, err
		}
		since := started
		for _, t := range []sql.NullInt64{snoozed, escalated} {
			if t.Valid && t.Int64 > since {
				since = t.Int64
			}
		}
		if ms-since >= int64(set.EscalationMinutes(priority))*time.Minute.Milliseconds() {
			list = append(list, due{id, count + 1})
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, d := range list {
		if _, err := tx.ExecContext(ctx, `UPDATE alarms SET escalated_at = ?, escalations = ? WHERE id = ?`, ms, d.count, d.id); err != nil {
			return nil, err
		}
		if _, err := addAlarmEntry(ctx, tx, d.id, now, "", AlarmActionEscalated, "", strconv.Itoa(d.count)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]Alarm, 0, len(list))
	for _, d := range list {
		a, err := s.Alarm(ctx, d.id)
		if err != nil {
			return out, err
		}
		out = append(out, a)
	}
	return out, nil
}

// PruneAlarms deletes alarms that started before 'before', except the
// ones in an incident, which keeps them until it is deleted. Their notes
// go with them, and so do their event pictures, unless an alarm kept
// shares one.
func (s *Store) PruneAlarms(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alarms WHERE started_at < ? AND id NOT IN (SELECT ref_id FROM incident_items WHERE type = 'alarm')`,
		before.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return n, err
	}
	_, err = s.dropUnusedPictures(ctx)
	return n, err
}

// EventPadding is how much recording around an alarm counts as part of
// it, so the moments before and after are kept with it.
const EventPadding = time.Minute

// AlarmRanges returns, by camera ID, the stretches the alarms of cams
// cover, padded by EventPadding, leaving out those over before since; an
// alarm still going runs to now. The recordings sweep asks only for the
// cameras and the time it judges, so it doesn't read every alarm there
// is every few minutes.
func (s *Store) AlarmRanges(ctx context.Context, cams []int64, since time.Time) (map[int64][][2]time.Time, error) {
	ids, _ := json.Marshal(cams)
	var from int64
	if !since.IsZero() {
		from = since.Add(-EventPadding).UTC().UnixMilli()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT camera_id, started_at, ended_at FROM alarms
		WHERE camera_id IN (SELECT value FROM json_each(?)) AND (ended_at IS NULL OR ended_at >= ?)
		ORDER BY camera_id, started_at`, string(ids), from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][][2]time.Time{}
	now := time.Now()
	for rows.Next() {
		var cam, started int64
		var ended sql.NullInt64
		if err := rows.Scan(&cam, &started, &ended); err != nil {
			return nil, err
		}
		end := now
		if ended.Valid {
			end = time.UnixMilli(ended.Int64)
		}
		out[cam] = append(out[cam], [2]time.Time{time.UnixMilli(started).Add(-EventPadding), end.Add(EventPadding)})
	}
	return out, rows.Err()
}

// AlarmCamera returns the camera an alarm belongs to, or ErrNotFound.
func (s *Store) AlarmCamera(ctx context.Context, id int64) (int64, error) {
	var cam int64
	err := s.db.QueryRowContext(ctx, `SELECT camera_id FROM alarms WHERE id = ?`, id).Scan(&cam)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return cam, err
}
