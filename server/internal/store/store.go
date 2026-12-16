// Package store keeps cameras and their streams in a SQLite database.
// Camera passwords are encrypted with a key kept beside the database.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no cgo needed
)

// ErrNotFound is returned when a camera does not exist.
var ErrNotFound = errors.New("not found")

// Stream is one video stream a camera offers (an ONVIF media profile).
type Stream struct {
	ProfileToken string `json:"profile_token"`
	Name         string `json:"name"`
	Encoding     string `json:"encoding"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	FrameRate    int    `json:"frame_rate"`
	BitrateKbps  int    `json:"bitrate_kbps"`
	RTSPURL      string `json:"rtsp_url"`
	// TLSFingerprint pins the camera's certificate (SHA-256, hex) when
	// RTSPURL is rtsps; cameras use their own certificates, which no
	// authority signs, so the one seen when the camera was added is kept.
	TLSFingerprint string `json:"tls_fingerprint,omitempty"`
}

// Encryption says how the server reaches a camera: "https" or "http"
// for control (ONVIF), and "rtsps", "rtsp" or "mixed" for video.
type Encryption struct {
	Control string `json:"control"`
	Video   string `json:"video"`
}

// Encryption reports how the server talks to the camera.
func (c Camera) Encryption() Encryption {
	e := Encryption{Control: "http", Video: ""}
	if strings.HasPrefix(c.DeviceURL, "https://") {
		e.Control = "https"
	}
	for _, st := range c.Streams {
		v := "rtsp"
		if strings.HasPrefix(st.RTSPURL, "rtsps://") {
			v = "rtsps"
		}
		switch {
		case e.Video == "":
			e.Video = v
		case e.Video != v:
			e.Video = "mixed"
		}
	}
	if e.Video == "" {
		e.Video = "rtsp"
	}
	return e
}

// Camera is a camera added to the system. Password is never sent to API clients.
type Camera struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	DeviceURL string `json:"device_url"`
	Username  string `json:"username"`
	Password  string `json:"-"`
	// TLSFingerprint pins the camera's HTTPS certificate when DeviceURL
	// is https (SHA-256, hex).
	TLSFingerprint string `json:"tls_fingerprint,omitempty"`
	// PlainVideo keeps the camera's video on plain RTSP even if it offers
	// RTSPS, as an admin chose for a camera whose RTSPS misbehaves.
	PlainVideo bool `json:"plain_video"`
	// Secure is Encryption(), filled in when the camera is read.
	Secure Encryption `json:"encryption"`
	// PasswordUnreadable is true when the camera's password can't be
	// decrypted (secret.key does not match the database): enter it again.
	PasswordUnreadable bool   `json:"password_unreadable,omitempty"`
	Manufacturer       string `json:"manufacturer"`
	Model              string `json:"model"`
	Firmware           string `json:"firmware"`
	Serial             string `json:"serial"`
	// Group places the camera in the camera list, as a path such as
	// "Head office/Car park". Empty means ungrouped.
	Group string `json:"group"`
	// Location says where the camera is, in the installer's words, such
	// as "Above the loading bay door".
	Location string `json:"location"`
	// RecordingOff stops the camera recording; live video still works.
	RecordingOff bool `json:"recording_off"`
	// RecordStreams picks the streams recorded: "" both, "hi" the main
	// stream only (to save disk). The main stream is always recorded.
	RecordStreams string `json:"record_streams"`
	// RecordMode says what video is kept: "" all of it (continuous),
	// "motion" only the minutes around motion and detections, or
	// "detections" only those around detections and alarms (not plain
	// motion). New cameras record on motion.
	RecordMode string `json:"record_mode"`
	// PreEventSeconds and PostEventSeconds are how much video before and
	// after an event a motion-recording camera keeps; 0 uses the default.
	PreEventSeconds  int `json:"pre_event_seconds"`
	PostEventSeconds int `json:"post_event_seconds"`
	// RecordModeSince is when RecordMode last changed: video from before
	// it is kept as the earlier mode left it.
	RecordModeSince time.Time `json:"-"`
	// RetentionDays keeps this camera's recordings for a different time
	// than the server's default; 0 uses the default.
	RetentionDays int `json:"retention_days"`
	// KeepAllDays, when more than 0, keeps all of the camera's video only
	// that many days; after that only the recording around its events
	// (alarms, detections, motion) and bookmarks is kept.
	KeepAllDays int `json:"keep_all_days"`
	// RecordSchedule limits recording to a weekly window; nil means
	// always (unless RecordingOff).
	RecordSchedule *RuleSchedule `json:"record_schedule"`
	// RecordTemplate names a RecordingTemplate the camera records by, in
	// place of RecordSchedule; "" uses RecordSchedule.
	RecordTemplate string `json:"record_template"`
	// template is RecordTemplate's plan, read with the camera; nil when
	// the camera has none.
	template *RecordingTemplate
	// Analytics are the server's own analytics; nil means off.
	Analytics *Analytics `json:"analytics"`
	// Privacy holds areas hidden from operators; nil means none.
	Privacy *Privacy `json:"privacy"`
	// Turn is how far apps turn the camera's picture, clockwise: 0, 90,
	// 180 or 270 degrees, for a camera that can't turn it itself. It
	// changes only how the video is shown, not what is recorded.
	Turn      int       `json:"turn"`
	Streams   []Stream  `json:"streams"`
	CreatedAt time.Time `json:"created_at"`
}

// Store is the database handle.
type Store struct {
	db   *sql.DB
	aead cipher.AEAD
	dir  string // the data directory
}

const schema = `
CREATE TABLE IF NOT EXISTS cameras (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	name         TEXT NOT NULL,
	device_url   TEXT NOT NULL UNIQUE,
	username     TEXT NOT NULL,
	password_enc TEXT NOT NULL,
	manufacturer TEXT NOT NULL DEFAULT '',
	model        TEXT NOT NULL DEFAULT '',
	firmware     TEXT NOT NULL DEFAULT '',
	serial       TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS streams (
	camera_id     INTEGER NOT NULL REFERENCES cameras(id) ON DELETE CASCADE,
	position      INTEGER NOT NULL,
	profile_token TEXT NOT NULL,
	name          TEXT NOT NULL,
	encoding      TEXT NOT NULL,
	width         INTEGER NOT NULL,
	height        INTEGER NOT NULL,
	frame_rate    INTEGER NOT NULL,
	bitrate_kbps  INTEGER NOT NULL,
	rtsp_url      TEXT NOT NULL,
	PRIMARY KEY (camera_id, profile_token)
);
`

// Open opens (or creates) amaxvms.db and secret.key in dataDir.
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateKey(filepath.Join(dataDir, "secret.key"), filepath.Join(dataDir, "amaxvms.db"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dataDir, "amaxvms.db") + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema + usersSchema + webhooksSchema + alarmsSchema + mapsSchema + bookmarksSchema + rulesSchema + doorsSchema + exportsSchema + pointsSchema + objectsSchema + classesSchema + trainingSchema + dataSchema + clocksSchema + eventPrefsSchema + incidentsSchema + recordingWindowsSchema + recordingDisksSchema + systemEventsSchema + cameraDevicesSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	// When a session was last used, for ending idle ones; 0 means never
	// since it started. It is the first column v0.19.0 added, so a
	// database from before gets what it needs from that release with it.
	if err := addColumn(db, "sessions", "last_seen", "INTEGER NOT NULL DEFAULT 0", fromV018); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	// Columns added after a release: databases made before have none.
	for _, col := range [][3]string{
		{"cameras", "grp", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "recording_off", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "record_streams", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "retention_days", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "keep_all_days", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "record_schedule", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "analytics", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "record_template", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "privacy", "TEXT NOT NULL DEFAULT ''"},
		// Pinned certificates for cameras reached over HTTPS and RTSPS.
		{"cameras", "tls_fingerprint", "TEXT NOT NULL DEFAULT ''"},
		{"streams", "tls_fingerprint", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "plain_video", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "location", "TEXT NOT NULL DEFAULT ''"},
		// Recording on motion: what is kept, and the buffers around events.
		{"cameras", "record_mode", "TEXT NOT NULL DEFAULT ''"},
		{"cameras", "pre_event_seconds", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "post_event_seconds", "INTEGER NOT NULL DEFAULT 0"},
		{"cameras", "record_mode_since", "INTEGER NOT NULL DEFAULT 0"},
		// Two-factor sign-in: the secret (encrypted), one being set up, and
		// the last time step used, so a code works once.
		{"users", "totp_secret", "TEXT NOT NULL DEFAULT ''"},
		{"users", "totp_pending", "TEXT NOT NULL DEFAULT ''"},
		{"users", "totp_last", "INTEGER NOT NULL DEFAULT 0"},
		// Cameras a user may see, as JSON; empty means all.
		{"users", "camera_access", "TEXT NOT NULL DEFAULT ''"},
		// Who is dealing with an alarm, and the rule whose plan applies.
		{"alarms", "claimed_at", "INTEGER"},
		{"alarms", "claimed_by", "TEXT NOT NULL DEFAULT ''"},
		{"alarms", "rule_id", "INTEGER NOT NULL DEFAULT 0"},
		// Access systems the server connects to with an integration user.
		{"access_systems", "kind", "TEXT NOT NULL DEFAULT 'push'"},
		{"access_systems", "address", "TEXT NOT NULL DEFAULT ''"},
		{"access_systems", "username", "TEXT NOT NULL DEFAULT ''"},
		{"access_systems", "password_enc", "TEXT NOT NULL DEFAULT ''"},
		{"access_systems", "client_id", "TEXT NOT NULL DEFAULT ''"},
		{"access_systems", "tls_fingerprint", "TEXT NOT NULL DEFAULT ''"},
		{"access_systems", "disabled", "INTEGER NOT NULL DEFAULT 0"},
		// How each webhook's deliveries are going.
		{"webhooks", "last_success_at", "INTEGER"},
		{"webhooks", "last_failure_at", "INTEGER"},
		{"webhooks", "last_error", "TEXT NOT NULL DEFAULT ''"},
		{"webhooks", "failed", "INTEGER NOT NULL DEFAULT 0"},
		// When the newest event recorded from a connected system happened,
		// so the server can catch up from there after an outage.
		{"access_systems", "event_cursor", "INTEGER"},
		{"doors", "controlled", "INTEGER NOT NULL DEFAULT 0"},
		// Alarm handling: outcome, snooze, escalation and forwarding.
		{"alarms", "resolved_at", "INTEGER"},
		{"alarms", "resolved_by", "TEXT NOT NULL DEFAULT ''"},
		{"alarms", "disposition", "TEXT NOT NULL DEFAULT ''"},
		{"alarms", "snoozed_until", "INTEGER"},
		{"alarms", "snoozed_by", "TEXT NOT NULL DEFAULT ''"},
		{"alarms", "escalated_at", "INTEGER"},
		{"alarms", "escalations", "INTEGER NOT NULL DEFAULT 0"},
		{"alarms", "forwarded_to", "TEXT NOT NULL DEFAULT ''"},
		// The alarm timeline: what happened (a note, acknowledged,
		// snoozed...) and its detail.
		{"alarm_notes", "action", "TEXT NOT NULL DEFAULT 'note'"},
		{"alarm_notes", "detail", "TEXT NOT NULL DEFAULT ''"},
		// When an integration last sent anything, for the health page.
		{"integrations", "last_message", "INTEGER"},
		// How often a system that sends events must send something.
		{"access_systems", "silent_minutes", "INTEGER NOT NULL DEFAULT 0"},
		// How far apps turn a camera's picture (Camera.Turn).
		{"cameras", "turn", "INTEGER NOT NULL DEFAULT 0"},
		// Whether the server acknowledged an alarm as it started
		// (AlarmSettings.AutoAcknowledge).
		{"alarms", "acked_auto", "INTEGER NOT NULL DEFAULT 0"},
		// What an export was asked for, when the clip covers less, and the
		// gaps inside it (JSON); start_ms and end_ms are what it covers.
		// Older rows have none: what was asked is what they cover.
		{"exports", "asked_start_ms", "INTEGER"},
		{"exports", "asked_end_ms", "INTEGER"},
		{"exports", "gaps", "TEXT NOT NULL DEFAULT ''"},
		// A recording disk's drop-outs in the last hour, and until when it
		// is unstable, kept across a restart.
		{"recording_disks", "drop_outs", "TEXT NOT NULL DEFAULT ''"},
		{"recording_disks", "unstable_until", "INTEGER"},
		// A disk added in the app whose folder the server could not make
		// or mark: it waits for access (build step 7).
		{"recording_disks", "await_access", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := addColumn(db, col[0], col[1], col[2], ""); err != nil {
			db.Close()
			return nil, fmt.Errorf("upgrade schema: %w", err)
		}
	}
	// Alarm priority: alarms recorded before it get their kind's default,
	// in the same step, so none is left without one.
	if err := addColumn(db, "alarms", "priority", "INTEGER NOT NULL DEFAULT 0", backfillPriority()); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	if _, err := db.Exec(alarmsQueueIndex); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	if err := upgradeSessions(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	if err := keepDoorHistory(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	if err := upgradePictures(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade schema: %w", err)
	}
	return &Store{db: db, aead: aead, dir: dataDir}, nil
}

// fromV018 readies a database from v0.18.4 or before for this release.
// It runs once, as sessions.last_seen is added, in the same transaction,
// so a site upgrading keeps what it had:
//   - sessions in use stay signed in: their idle time starts now rather
//     than when they started;
//   - the audit log, which v0.18.4 kept for ever, is still kept for ever
//     until an admin chooses a time;
//   - alarms from before the upgrade, which nobody had to acknowledge
//     in time, never escalate.
const fromV018 = `
UPDATE sessions SET last_seen = CAST(strftime('%s', 'now') AS INTEGER);
INSERT OR IGNORE INTO settings (key, value) SELECT '` + auditSettingsKey + `', '{"retention_days":0}' WHERE EXISTS (SELECT 1 FROM audit);
INSERT OR IGNORE INTO settings (key, value) SELECT '` + escalateFromKey + `', CAST(strftime('%s', 'now') AS INTEGER) * 1000 WHERE EXISTS (SELECT 1 FROM alarms);
`

// addColumn adds a column to a table unless it is there already, then
// runs fill, if any, in the same transaction.
func addColumn(db *sql.DB, table, column, decl, fill string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl); err != nil {
		return err
	}
	if fill != "" {
		if _, err := tx.Exec(fill); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MaxGroup is the longest a camera group path may be.
const MaxGroup = 200

// ErrBadGroup means a group path had an empty part or was too long.
// ErrBadName means a camera name was empty or longer than 100 characters.
var ErrBadName = errors.New("a camera name must be 1 to 100 characters")

// MaxLocation is the longest location a camera can have.
const MaxLocation = 200

// ErrBadLocation means a camera's location is too long.
var ErrBadLocation = errors.New("a location is at most 200 characters")

var ErrBadGroup = errors.New(`a group is names separated by "/", such as "Head office/Car park", at most 200 characters`)

// CleanGroup trims a group path ("  Site A / Car park " becomes
// "Site A/Car park"), or returns ErrBadGroup.
func CleanGroup(g string) (string, error) {
	g = strings.TrimSpace(g)
	if g == "" {
		return "", nil
	}
	parts := strings.Split(g, "/")
	for i, p := range parts {
		parts[i] = strings.Join(strings.Fields(p), " ")
		if parts[i] == "" {
			return "", ErrBadGroup
		}
	}
	g = strings.Join(parts, "/")
	if len([]rune(g)) > MaxGroup {
		return "", ErrBadGroup
	}
	return g, nil
}

// CameraUpdate changes a camera's name or group; nil fields stay as they are.
type CameraUpdate struct {
	Name          *string
	Group         *string
	Location      *string
	RecordingOff  *bool
	RecordStreams *string
	// RecordMode is "", "motion" or "detections"; see Camera.RecordMode.
	RecordMode       *string
	PreEventSeconds  *int
	PostEventSeconds *int
	RetentionDays    *int
	KeepAllDays      *int
	// SetSchedule changes RecordSchedule to Schedule (nil: always).
	SetSchedule bool
	Schedule    *RuleSchedule
	// RecordTemplate picks a recording template by name; "" goes back to
	// the camera's own schedule.
	RecordTemplate *string
	// SetAnalytics changes Analytics (nil: off).
	SetAnalytics bool
	Analytics    *Analytics
}

// MaxRetentionDays is the longest a camera's recordings can be kept.
const MaxRetentionDays = 3650

// ErrBadRetention means a retention outside 0 to MaxRetentionDays days.
var ErrBadRetention = errors.New("keep recordings for 0 (the server default) to 3650 days")

// ErrBadRecordStreams is returned for a record_streams other than "" or
// "hi".
var ErrBadRecordStreams = errors.New(`record_streams is "" (both streams) or "hi" (main stream only)`)

// clean checks an update and tidies its values: names trimmed, the
// schedule and analytics checked on copies of their own. It is what
// UpdateCamera refuses before it saves anything.
func (u *CameraUpdate) clean() error {
	if u.Name != nil {
		n := strings.TrimSpace(*u.Name)
		if n == "" || len([]rune(n)) > 100 {
			return ErrBadName
		}
		u.Name = &n
	}
	if u.Group != nil {
		g, err := CleanGroup(*u.Group)
		if err != nil {
			return err
		}
		u.Group = &g
	}
	if u.Location != nil {
		l := strings.Join(strings.Fields(*u.Location), " ")
		if len(l) > MaxLocation || strings.ContainsAny(l, "\x00") {
			return ErrBadLocation
		}
		u.Location = &l
	}
	if u.RecordStreams != nil && *u.RecordStreams != "" && *u.RecordStreams != "hi" {
		return ErrBadRecordStreams
	}
	if u.RecordMode != nil && !ValidRecordMode(*u.RecordMode) {
		return ErrBadRecordMode
	}
	for _, v := range []*int{u.PreEventSeconds, u.PostEventSeconds} {
		if v != nil && (*v < 0 || *v > MaxEventBuffer) {
			return ErrBadRecordMode
		}
	}
	if u.RetentionDays != nil && (*u.RetentionDays < 0 || *u.RetentionDays > MaxRetentionDays) {
		return ErrBadRetention
	}
	if u.KeepAllDays != nil && (*u.KeepAllDays < 0 || *u.KeepAllDays > MaxRetentionDays) {
		return ErrBadRetention
	}
	if u.SetSchedule && u.Schedule != nil {
		sc := *u.Schedule
		sc.Days = slices.Clone(sc.Days)
		if err := sc.Validate(); err != nil {
			return err
		}
		u.Schedule = &sc
	}
	if u.SetAnalytics && u.Analytics != nil {
		a := *u.Analytics
		a.Zones = slices.Clone(a.Zones)
		if err := a.Validate(); err != nil {
			return err
		}
		u.Analytics = &a
	}
	return nil
}

// templateNamed returns the recording template called name, in any case, or
// an ErrBadTemplate error when there is none.
func (s *Store) templateNamed(ctx context.Context, name string) (*RecordingTemplate, error) {
	ts, err := s.RecordingTemplates(ctx)
	if err != nil {
		return nil, err
	}
	i := findTemplate(ts, name)
	if i < 0 {
		return nil, fmt.Errorf("%w: there is no schedule called %q", ErrBadTemplate, name)
	}
	return &ts[i], nil
}

// UpdateCamera renames or regroups a camera and returns it as saved.
func (s *Store) UpdateCamera(ctx context.Context, id int64, u CameraUpdate) (Camera, error) {
	if err := u.clean(); err != nil {
		return Camera{}, err
	}
	var schedule *string
	if u.SetSchedule {
		enc := ""
		if u.Schedule != nil {
			b, _ := json.Marshal(*u.Schedule)
			enc = string(b)
		}
		schedule = &enc
	}
	if u.RecordTemplate != nil && *u.RecordTemplate != "" {
		t, err := s.templateNamed(ctx, *u.RecordTemplate)
		if err != nil {
			return Camera{}, err
		}
		u.RecordTemplate = &t.Name
	}
	var analytics *string
	if u.SetAnalytics {
		enc := ""
		if u.Analytics != nil {
			b, _ := json.Marshal(*u.Analytics)
			enc = string(b)
		}
		analytics = &enc
	}
	res, err := s.db.ExecContext(ctx, `UPDATE cameras SET name = COALESCE(?, name), grp = COALESCE(?, grp),
		recording_off = COALESCE(?, recording_off), record_streams = COALESCE(?, record_streams), retention_days = COALESCE(?, retention_days),
		keep_all_days = COALESCE(?, keep_all_days), record_schedule = COALESCE(?, record_schedule),
		record_template = COALESCE(?, record_template), analytics = COALESCE(?, analytics),
		location = COALESCE(?, location),
		record_mode_since = CASE WHEN ? IS NOT NULL AND ? != record_mode THEN ? ELSE record_mode_since END,
		record_mode = COALESCE(?, record_mode),
		pre_event_seconds = COALESCE(?, pre_event_seconds), post_event_seconds = COALESCE(?, post_event_seconds) WHERE id = ?`,
		u.Name, u.Group, u.RecordingOff, u.RecordStreams, u.RetentionDays, u.KeepAllDays, schedule, u.RecordTemplate, analytics, u.Location,
		u.RecordMode, u.RecordMode, time.Now().UnixMilli(), u.RecordMode, u.PreEventSeconds, u.PostEventSeconds, id)
	if err != nil {
		return Camera{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Camera{}, ErrNotFound
	}
	return s.Camera(ctx, id)
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// AddCamera saves a new camera and its streams, filling in ID and CreatedAt.
func (s *Store) AddCamera(ctx context.Context, c *Camera) error {
	enc, err := s.encrypt(c.Password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c.CreatedAt = time.Now().UTC().Truncate(time.Second)
	if !ValidRecordMode(c.RecordMode) {
		return ErrBadRecordMode
	}
	if c.RecordStreams != "" && c.RecordStreams != "hi" {
		return ErrBadRecordStreams
	}
	analytics := ""
	if c.Analytics != nil {
		a := *c.Analytics
		a.Zones = slices.Clone(a.Zones)
		if err := a.Validate(); err != nil {
			return err
		}
		b, _ := json.Marshal(a)
		analytics = string(b)
		c.Analytics = &a
	}
	c.RecordModeSince = c.CreatedAt
	res, err := tx.ExecContext(ctx,
		`INSERT INTO cameras (name, device_url, username, password_enc, manufacturer, model, firmware, serial, grp, created_at, tls_fingerprint,
		   record_mode, record_streams, analytics, record_mode_since)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Name, c.DeviceURL, c.Username, enc, c.Manufacturer, c.Model, c.Firmware, c.Serial, c.Group, c.CreatedAt.Unix(), c.TLSFingerprint,
		c.RecordMode, c.RecordStreams, analytics, c.RecordModeSince.UnixMilli())
	if err != nil {
		return err
	}
	if c.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	if err := insertStreams(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func insertStreams(ctx context.Context, tx *sql.Tx, c *Camera) error {
	for i, st := range c.Streams {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO streams (camera_id, position, profile_token, name, encoding, width, height, frame_rate, bitrate_kbps, rtsp_url, tls_fingerprint)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, i, st.ProfileToken, st.Name, st.Encoding, st.Width, st.Height, st.FrameRate, st.BitrateKbps, st.RTSPURL, st.TLSFingerprint); err != nil {
			return err
		}
	}
	return nil
}

// SetCameraSecurity saves a camera's ONVIF address and pinned certificate,
// and each stream's URL and certificate by profile token, after the
// server found the camera can be reached encrypted.
// plainVideo records an admin's choice to keep video on plain RTSP.
func (s *Store) SetCameraSecurity(ctx context.Context, id int64, deviceURL, fingerprint string, plainVideo bool, streams []Stream) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE cameras SET device_url = ?, tls_fingerprint = ?, plain_video = ? WHERE id = ?`, deviceURL, fingerprint, plainVideo, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for _, st := range streams {
		if _, err := tx.ExecContext(ctx, `UPDATE streams SET rtsp_url = ?, tls_fingerprint = ? WHERE camera_id = ? AND profile_token = ?`,
			st.RTSPURL, st.TLSFingerprint, id, st.ProfileToken); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HasDeviceURL reports whether a camera with this device URL already exists.
func (s *Store) HasDeviceURL(ctx context.Context, deviceURL string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cameras WHERE device_url = ?`, deviceURL).Scan(&n)
	return n > 0, err
}

// Camera returns one camera with its streams and decrypted password.
func (s *Store) Camera(ctx context.Context, id int64) (Camera, error) {
	cams, err := s.query(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Camera{}, err
	}
	if len(cams) == 0 {
		return Camera{}, ErrNotFound
	}
	return cams[0], nil
}

// Cameras returns every camera, ordered by ID.
func (s *Store) Cameras(ctx context.Context) ([]Camera, error) {
	return s.query(ctx, ``)
}

// DeleteCamera removes a camera and its streams.
func (s *Store) DeleteCamera(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM cameras WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) query(ctx context.Context, where string, args ...any) ([]Camera, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, device_url, username, password_enc, manufacturer, model, firmware, serial, grp, recording_off, record_streams, retention_days, keep_all_days, record_schedule, record_template, analytics, privacy, created_at, tls_fingerprint, plain_video, location,
		   record_mode, pre_event_seconds, post_event_seconds, record_mode_since, turn
		 FROM cameras `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var cams []Camera
	for rows.Next() {
		var c Camera
		var enc, schedule, analytics, privacy string
		var created, modeSince int64
		if err := rows.Scan(&c.ID, &c.Name, &c.DeviceURL, &c.Username, &enc, &c.Manufacturer, &c.Model, &c.Firmware, &c.Serial, &c.Group, &c.RecordingOff, &c.RecordStreams, &c.RetentionDays, &c.KeepAllDays, &schedule, &c.RecordTemplate, &analytics, &privacy, &created, &c.TLSFingerprint, &c.PlainVideo, &c.Location,
			&c.RecordMode, &c.PreEventSeconds, &c.PostEventSeconds, &modeSince, &c.Turn); err != nil {
			rows.Close()
			return nil, err
		}
		if c.Password, err = s.decrypt(enc); err != nil {
			// One unreadable password must not stop every other camera
			// recording: this one is listed, flagged, without it.
			c.Password, c.PasswordUnreadable = "", true
		}
		c.CreatedAt = time.Unix(created, 0).UTC()
		c.RecordModeSince = time.UnixMilli(modeSince).UTC()
		if schedule != "" {
			c.RecordSchedule = &RuleSchedule{}
			if json.Unmarshal([]byte(schedule), c.RecordSchedule) != nil {
				c.RecordSchedule = nil // unreadable: record rather than lose video
			}
		}
		if privacy != "" {
			c.Privacy = &Privacy{}
			if json.Unmarshal([]byte(privacy), c.Privacy) != nil {
				c.Privacy = nil
			}
		}
		if analytics != "" {
			c.Analytics = &Analytics{}
			if json.Unmarshal([]byte(analytics), c.Analytics) != nil {
				c.Analytics = nil
			}
		}
		cams = append(cams, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Every camera's streams in one query, not one query per camera.
	streams, err := s.streamsOf(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	var templates []RecordingTemplate
	for i := range cams {
		cams[i].Streams = streams[cams[i].ID]
		if cams[i].Streams == nil {
			cams[i].Streams = []Stream{}
		}
		cams[i].Secure = cams[i].Encryption()
		if cams[i].RecordTemplate == "" {
			continue
		}
		if templates == nil {
			if templates, err = s.RecordingTemplates(ctx); err != nil {
				return nil, err
			}
		}
		if j := findTemplate(templates, cams[i].RecordTemplate); j >= 0 {
			cams[i].template = &templates[j]
		}
	}
	return cams, nil
}

// streamsOf returns the streams of the cameras a query's where clause
// picks, by camera id, each camera's in order.
func (s *Store) streamsOf(ctx context.Context, where string, args ...any) (map[int64][]Stream, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT camera_id, profile_token, name, encoding, width, height, frame_rate, bitrate_kbps, rtsp_url, tls_fingerprint
		 FROM streams WHERE camera_id IN (SELECT id FROM cameras `+where+`) ORDER BY camera_id, position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Stream{}
	for rows.Next() {
		var id int64
		var st Stream
		if err := rows.Scan(&id, &st.ProfileToken, &st.Name, &st.Encoding, &st.Width, &st.Height, &st.FrameRate, &st.BitrateKbps, &st.RTSPURL, &st.TLSFingerprint); err != nil {
			return nil, err
		}
		out[id] = append(out[id], st)
	}
	return out, rows.Err()
}

func (s *Store) encrypt(plain string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := s.aead.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *Store) decrypt(enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	ns := s.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("encrypted password is too short")
	}
	plain, err := s.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt password: secret.key does not match the database")
	}
	return string(plain), nil
}

// ErrKeyMissing means secret.key is gone from beside a database that
// was used with it, so the database's passwords can't be read.
var ErrKeyMissing = errors.New("secret.key is missing beside a database in use: put it back from where it was copied, or from a settings backup; to start again with no settings, move amaxvms.db away")

// loadOrCreateKey reads the key that encrypts the database's secrets, or
// makes one for a new database. It never makes one beside a database that
// has cameras or users already: they were saved with a key that has been
// lost (a copy of the data folder without it, say), and a new key would
// leave every camera without its password.
func loadOrCreateKey(path, dbPath string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			return nil, fmt.Errorf("%s must be 32 bytes", path)
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if used, err := databaseInUse(dbPath); err != nil {
		return nil, err
	} else if used {
		return nil, fmt.Errorf("%s: %w", path, ErrKeyMissing)
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, os.WriteFile(path, key, 0o600)
}

// installIDFile holds the server's install id, in the data directory.
// It is not in a backup, so a server restored from one on another
// computer gets its own.
const installIDFile = "install.id"

// InstallID returns the id that tells this server from others, made the
// first time it is asked for. It names things the server keeps on other
// systems, such as its sessions on MQTT brokers, so a replacement
// server restored from a backup while the old one still runs doesn't
// take them over.
func InstallID(dataDir string) (string, error) {
	path := filepath.Join(dataDir, installIDFile)
	b, err := os.ReadFile(path)
	if id := strings.TrimSpace(string(b)); err == nil && len(id) >= 8 {
		return id, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	s := hex.EncodeToString(id)
	return s, os.WriteFile(path, []byte(s+"\n"), 0o600)
}

// databaseInUse reports whether the database at path holds cameras or
// users. A missing or empty file holds neither.
func databaseInUse(path string) (bool, error) {
	if fi, err := os.Stat(path); errors.Is(err, os.ErrNotExist) || err == nil && fi.Size() == 0 {
		return false, nil
	} else if err != nil {
		return false, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return false, err
	}
	defer db.Close()
	for _, table := range []string{"cameras", "users"} {
		var n int
		err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM ` + table + `)`).Scan(&n)
		if err != nil && strings.Contains(err.Error(), "no such table") {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("check %s: %w", path, err)
		}
		if n == 1 {
			return true, nil
		}
	}
	return false, nil
}

// RecordingAt reports whether the camera should be recording at t, by its
// on/off switch and schedule. t's location is the schedule's time zone.
func (c Camera) RecordingAt(t time.Time) bool {
	if c.RecordingOff {
		return false
	}
	if c.template != nil {
		return c.template.Contains(t)
	}
	return c.RecordSchedule.Contains(t)
}

// AlwaysRecord returns the camera with its schedule and template set
// aside, as for a rule that makes it record.
func (c Camera) AlwaysRecord() Camera {
	c.RecordingOff, c.RecordSchedule, c.RecordTemplate, c.template = false, nil, "", nil
	return c
}

// SetStreamFormat records a stream's new size, frame rate and bitrate
// after its encoder was changed; zero values are left as they are.
func (s *Store) SetStreamFormat(ctx context.Context, cameraID int64, profileToken string, width, height, frameRate, bitrateKbps int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE streams SET
		   width = CASE WHEN ? > 0 THEN ? ELSE width END,
		   height = CASE WHEN ? > 0 THEN ? ELSE height END,
		   frame_rate = CASE WHEN ? > 0 THEN ? ELSE frame_rate END,
		   bitrate_kbps = CASE WHEN ? > 0 THEN ? ELSE bitrate_kbps END
		 WHERE camera_id = ? AND profile_token = ?`,
		width, width, height, height, frameRate, frameRate, bitrateKbps, bitrateKbps, cameraID, profileToken)
	return err
}

// ErrBadTurn means a turn other than 0, 90, 180 or 270 degrees.
var ErrBadTurn = errors.New("turn must be 0, 90, 180 or 270")

// ValidTurn reports whether apps can turn a picture by t degrees.
func ValidTurn(t int) bool { return t == 0 || t == 90 || t == 180 || t == 270 }

// SetCameraTurn sets how far apps turn a camera's picture (Camera.Turn)
// and returns the camera as saved.
func (s *Store) SetCameraTurn(ctx context.Context, id int64, turn int) (Camera, error) {
	if !ValidTurn(turn) {
		return Camera{}, ErrBadTurn
	}
	res, err := s.db.ExecContext(ctx, `UPDATE cameras SET turn = ? WHERE id = ?`, turn, id)
	if err != nil {
		return Camera{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Camera{}, ErrNotFound
	}
	return s.Camera(ctx, id)
}

// ReplaceCameraDevice points a camera at another device (a replacement
// for a broken one), with its login, make, model and streams. The camera
// keeps its id, name, group, settings, recordings and rules.
func (s *Store) ReplaceCameraDevice(ctx context.Context, c *Camera) error {
	enc, err := s.encrypt(c.Password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE cameras SET device_url = ?, username = ?, password_enc = ?, manufacturer = ?, model = ?, firmware = ?, serial = ?, tls_fingerprint = ?, plain_video = 0 WHERE id = ?`,
		c.DeviceURL, c.Username, enc, c.Manufacturer, c.Model, c.Firmware, c.Serial, c.TLSFingerprint, c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM streams WHERE camera_id = ?`, c.ID); err != nil {
		return err
	}
	if err := insertStreams(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

// SetCameraLogin changes the username and password the server signs in to
// a camera with, for ONVIF and its video streams.
func (s *Store) SetCameraLogin(ctx context.Context, id int64, username, password string) error {
	enc, err := s.encrypt(password)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE cameras SET username = ?, password_enc = ? WHERE id = ?`, username, enc, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
