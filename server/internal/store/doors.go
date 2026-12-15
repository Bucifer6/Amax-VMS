package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// AccessSystem is an access control system that sends door events to the
// server. It signs in with a token, which is shown once, when the system
// is added or its token is replaced.
type AccessSystem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind says how the server and the system talk: AccessPush systems
	// send events with a token; the others are reached by the server,
	// which signs in with an integration user (see AccessKinds).
	Kind     string     `json:"kind"`
	Token    string     `json:"token,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	Created  time.Time  `json:"created_at"`
	// Address, Username and Password reach a connected system. The
	// password is kept encrypted and never sent to clients.
	Address     string `json:"address,omitempty"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"-"`
	PasswordSet bool   `json:"password_set,omitempty"`
	// ClientID is the API licence id some systems ask for (Paxton Net2).
	ClientID string `json:"client_id,omitempty"`
	// Fingerprint pins the system's HTTPS certificate (SHA-256, hex),
	// trusted the first time the server connects.
	Fingerprint string `json:"tls_fingerprint,omitempty"`
	// Disabled stops the server connecting to the system.
	Disabled bool `json:"disabled,omitempty"`
	// EventCursor is when the newest event recorded from a connected
	// system happened (in the system's clock); zero if none was.
	EventCursor time.Time `json:"-"`
	// SilentMinutes, when not 0, is how often a system that sends its
	// events must send something (an event or a heartbeat): the health
	// page says when it has gone quiet for longer. The server watches its
	// connection to the other kinds, which have none.
	SilentMinutes int `json:"silent_minutes"`
}

// Access system kinds.
const (
	AccessPush = "push"
	Access2N   = "2n"
	AccessNet2 = "net2"
	AccessACM  = "acm"
)

// AccessKinds lists the access system kinds.
var AccessKinds = []string{AccessPush, Access2N, AccessNet2, AccessACM}

// Connected reports whether the server connects to the system, rather
// than the system sending events.
func (a AccessSystem) Connected() bool { return a.Kind != "" && a.Kind != AccessPush }

// Door is a door of an access control system, linked to the cameras that
// watch it.
type Door struct {
	ID       int64 `json:"id"`
	SystemID int64 `json:"system_id"`
	// ExternalID is the door's id in the access control system.
	ExternalID string  `json:"external_id"`
	Name       string  `json:"name"`
	Cameras    []int64 `json:"cameras"`
	// Unlock is an address the server calls to open the door; it can hold
	// a password, so it is kept encrypted and never sent to clients.
	Unlock    string `json:"-"`
	UnlockSet bool   `json:"unlock_set"`
	// CanOpen says the server can open the door, through its unlock
	// address or the connected system it belongs to.
	CanOpen bool `json:"can_open"`
	// Controlled says the connected system can open the door itself.
	Controlled bool       `json:"-"`
	Last       *DoorEvent `json:"last_event,omitempty"`
}

// DoorEvent is something that happened at a door.
type DoorEvent struct {
	ID int64 `json:"id"`
	// DoorID is 0 once the door has been deleted; DoorName is the name it
	// had when the event happened.
	DoorID   int64  `json:"door_id"`
	DoorName string `json:"door_name"`
	Kind     string `json:"kind"`
	// Person and Credential say who, when the system knows.
	Person     string    `json:"person,omitempty"`
	Credential string    `json:"credential,omitempty"`
	At         time.Time `json:"at"`
}

// Door event kinds.
const (
	DoorGranted  = "granted"
	DoorDenied   = "denied"
	DoorForced   = "forced"
	DoorHeld     = "held"
	DoorOpened   = "opened"
	DoorClosed   = "closed"
	DoorUnlocked = "unlocked"
)

// DoorKinds lists the door event kinds.
var DoorKinds = []string{DoorGranted, DoorDenied, DoorForced, DoorHeld, DoorOpened, DoorClosed, DoorUnlocked}

// DoorAlarmKind is the alarm kind recorded on a door's cameras for an
// event kind, or "" when the event is not an alarm.
func DoorAlarmKind(kind string) string {
	switch kind {
	case DoorDenied:
		return "access_denied"
	case DoorForced:
		return "door_forced"
	case DoorHeld:
		return "door_held"
	}
	return ""
}

// ErrBadDoor is returned for an invalid door, system or event.
var ErrBadDoor = errors.New("invalid door")

func badDoor(msg string) error { return fmt.Errorf("%w: %s", ErrBadDoor, msg) }

const doorsSchema = `
CREATE TABLE IF NOT EXISTS access_systems (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	last_seen  INTEGER,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS doors (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	system_id   INTEGER NOT NULL REFERENCES access_systems(id) ON DELETE CASCADE,
	external_id TEXT NOT NULL,
	name        TEXT NOT NULL,
	cameras     TEXT NOT NULL DEFAULT '[]',
	unlock_enc  TEXT NOT NULL DEFAULT '',
	UNIQUE (system_id, external_id)
);
CREATE TABLE IF NOT EXISTS door_events (` + doorEventColumns + `);
` + doorEventIndexes

// doorEventColumns are door_events' columns. An event outlives its door:
// deleting the door, or the access system with its doors, leaves door_id
// empty and the name the door had in door_name, so the access history
// stays for as long as history is kept.
const doorEventColumns = `
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	door_id    INTEGER REFERENCES doors(id) ON DELETE SET NULL,
	door_name  TEXT NOT NULL DEFAULT '',
	kind       TEXT NOT NULL,
	person     TEXT NOT NULL DEFAULT '',
	credential TEXT NOT NULL DEFAULT '',
	at         INTEGER NOT NULL
`

const doorEventIndexes = `
CREATE INDEX IF NOT EXISTS door_events_at ON door_events (at);
CREATE INDEX IF NOT EXISTS door_events_door ON door_events (door_id, at);
`

// keepDoorHistory rebuilds a door_events table made before events
// outlived their doors, when deleting a door deleted its events too
// (ON DELETE CASCADE). SQLite can't change a foreign key in place, so the
// events are copied into a table made as doorEventColumns says, with each
// door's name, in one transaction.
func keepDoorHistory(db *sql.DB) error {
	var done int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('door_events') WHERE name = 'door_name'`).Scan(&done); err != nil || done > 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TABLE door_events_new (` + doorEventColumns + `)`,
		`INSERT INTO door_events_new (id, door_id, door_name, kind, person, credential, at)
			SELECT e.id, e.door_id, COALESCE(d.name, ''), e.kind, e.person, e.credential, e.at
			FROM door_events e LEFT JOIN doors d ON d.id = e.door_id`,
		`DROP TABLE door_events`,
		`ALTER TABLE door_events_new RENAME TO door_events`,
		doorEventIndexes,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("keep door history: %w", err)
		}
	}
	return tx.Commit()
}

func cleanName(name string, max int, what string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > max {
		return "", badDoor(fmt.Sprintf("a %s name must be 1 to %d characters", what, max))
	}
	return name, nil
}

func newAccessToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "acs_" + hex.EncodeToString(b), nil
}

// AddAccessSystem saves a system that sends its events with a new token,
// returned in it. silentMinutes is its SilentMinutes.
func (s *Store) AddAccessSystem(ctx context.Context, name string, silentMinutes int) (AccessSystem, error) {
	name, err := cleanName(name, 100, "system")
	if err != nil {
		return AccessSystem{}, err
	}
	if err := CheckAccessSilentMinutes(AccessPush, silentMinutes); err != nil {
		return AccessSystem{}, err
	}
	tok, err := newAccessToken()
	if err != nil {
		return AccessSystem{}, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	res, err := s.db.ExecContext(ctx, `INSERT INTO access_systems (name, token_hash, created_at, silent_minutes) VALUES (?, ?, ?, ?)`,
		name, hashToken(tok), now.UnixMilli(), silentMinutes)
	if err != nil {
		return AccessSystem{}, err
	}
	id, err := res.LastInsertId()
	return AccessSystem{ID: id, Name: name, Kind: AccessPush, Token: tok, Created: now, SilentMinutes: silentMinutes}, err
}

// CheckAccessSilentMinutes checks a system's SilentMinutes: 0 to
// MaxSilentMinutes for a system of kind that sends its events, and 0 for
// one the server connects to.
func CheckAccessSilentMinutes(kind string, minutes int) error {
	if minutes < 0 || minutes > MaxSilentMinutes {
		return badDoor(fmt.Sprintf("expect a message every 1 to %d minutes (a week), or 0 for no check", MaxSilentMinutes))
	}
	if minutes != 0 && kind != "" && kind != AccessPush {
		return badDoor("the server watches its connection to this system; expecting a message every so often is for systems that send their events")
	}
	return nil
}

// NewAccessSystemToken replaces a system's token; the old one stops working.
func (s *Store) NewAccessSystemToken(ctx context.Context, id int64) (AccessSystem, error) {
	tok, err := newAccessToken()
	if err != nil {
		return AccessSystem{}, err
	}
	if err := affected(s.db.ExecContext(ctx, `UPDATE access_systems SET token_hash = ? WHERE id = ?`, hashToken(tok), id)); err != nil {
		return AccessSystem{}, err
	}
	sys, err := s.AccessSystem(ctx, id)
	sys.Token = tok
	return sys, err
}

// AccessSystems lists the systems, without tokens.
func (s *Store) AccessSystems(ctx context.Context) ([]AccessSystem, error) {
	return s.accessSystems(ctx, `ORDER BY name, id`)
}

// AccessSystem returns one system, without its token.
func (s *Store) AccessSystem(ctx context.Context, id int64) (AccessSystem, error) {
	list, err := s.accessSystems(ctx, `WHERE id = ?`, id)
	if err != nil {
		return AccessSystem{}, err
	}
	if len(list) == 0 {
		return AccessSystem{}, ErrNotFound
	}
	return list[0], nil
}

func (s *Store) accessSystems(ctx context.Context, where string, args ...any) ([]AccessSystem, error) {
	return s.readAccessSystems(ctx, false, where, args...)
}

// readAccessSystems reads systems; withSecrets decrypts their passwords.
func (s *Store) readAccessSystems(ctx context.Context, withSecrets bool, where string, args ...any) ([]AccessSystem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, last_seen, created_at, kind, address, username, password_enc,
		client_id, tls_fingerprint, disabled, event_cursor, silent_minutes FROM access_systems `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccessSystem{}
	for rows.Next() {
		var a AccessSystem
		var seen, cursor sql.NullInt64
		var created int64
		var pass string
		if err := rows.Scan(&a.ID, &a.Name, &seen, &created, &a.Kind, &a.Address, &a.Username, &pass,
			&a.ClientID, &a.Fingerprint, &a.Disabled, &cursor, &a.SilentMinutes); err != nil {
			return nil, err
		}
		if cursor.Valid {
			a.EventCursor = time.UnixMilli(cursor.Int64).UTC()
		}
		if seen.Valid {
			t := time.UnixMilli(seen.Int64).UTC()
			a.LastSeen = &t
		}
		a.Created = time.UnixMilli(created).UTC()
		a.PasswordSet = pass != ""
		if withSecrets && pass != "" {
			if a.Password, err = s.decrypt(pass); err != nil {
				return nil, err
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccessSystemForToken returns the system a token belongs to and notes
// that it was seen, or ErrNotFound.
func (s *Store) AccessSystemForToken(ctx context.Context, token string, now time.Time) (AccessSystem, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM access_systems WHERE token_hash = ?`, hashToken(token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessSystem{}, ErrNotFound
	}
	if err != nil {
		return AccessSystem{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE access_systems SET last_seen = ? WHERE id = ?`, now.UTC().UnixMilli(), id); err != nil {
		return AccessSystem{}, err
	}
	return s.AccessSystem(ctx, id)
}

// DeleteAccessSystem removes a system with its doors and their events.
func (s *Store) DeleteAccessSystem(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM access_systems WHERE id = ?`, id))
}

// Doors lists every door with its last event.
func (s *Store) Doors(ctx context.Context) ([]Door, error) {
	return s.doors(ctx, `ORDER BY d.name, d.id`)
}

// Door returns one door, with its unlock address.
func (s *Store) Door(ctx context.Context, id int64) (Door, error) {
	list, err := s.doors(ctx, `WHERE d.id = ?`, id)
	if err != nil {
		return Door{}, err
	}
	if len(list) == 0 {
		return Door{}, ErrNotFound
	}
	return list[0], nil
}

func (s *Store) doors(ctx context.Context, where string, args ...any) ([]Door, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id, d.system_id, d.external_id, d.name, d.cameras, d.unlock_enc, d.controlled,
		e.id, e.kind, e.person, e.credential, e.at
		FROM doors d LEFT JOIN door_events e ON e.id = (SELECT MAX(id) FROM door_events WHERE door_id = d.id) `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Door{}
	for rows.Next() {
		var d Door
		var cams, unlock string
		var eid, eat sql.NullInt64
		var ekind, eperson, ecred sql.NullString
		if err := rows.Scan(&d.ID, &d.SystemID, &d.ExternalID, &d.Name, &cams, &unlock, &d.Controlled, &eid, &ekind, &eperson, &ecred, &eat); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(cams), &d.Cameras) != nil || d.Cameras == nil {
			d.Cameras = []int64{}
		}
		if unlock != "" {
			if d.Unlock, err = s.decrypt(unlock); err != nil {
				return nil, err
			}
			d.UnlockSet = true
		}
		d.CanOpen = d.UnlockSet || d.Controlled
		if eid.Valid {
			d.Last = &DoorEvent{ID: eid.Int64, DoorID: d.ID, Kind: ekind.String, Person: eperson.String,
				Credential: ecred.String, At: time.UnixMilli(eat.Int64).UTC()}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DoorUpdate changes a door; nil fields stay as they are.
type DoorUpdate struct {
	Name    *string
	Cameras []int64
	// SetCameras applies Cameras, so an empty list can unlink them all.
	SetCameras bool
	// Unlock, when not nil, replaces the unlock address; "" removes it.
	Unlock *string
}

// CheckUnlockURL checks an unlock address: http or https, with a host.
func CheckUnlockURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return badDoor("the unlock address must be an http:// or https:// address")
	}
	return nil
}

// UpdateDoor changes a door and returns it.
func (s *Store) UpdateDoor(ctx context.Context, id int64, u DoorUpdate) (Door, error) {
	d, err := s.Door(ctx, id)
	if err != nil {
		return Door{}, err
	}
	enc := ""
	if d.Unlock != "" {
		// Re-encrypt only when it changes; keep the stored value otherwise.
		if err := s.db.QueryRowContext(ctx, `SELECT unlock_enc FROM doors WHERE id = ?`, id).Scan(&enc); err != nil {
			return Door{}, err
		}
	}
	if u.Name != nil {
		if d.Name, err = cleanName(*u.Name, 100, "door"); err != nil {
			return Door{}, err
		}
	}
	if u.SetCameras {
		if len(u.Cameras) > 64 {
			return Door{}, badDoor("a door can have at most 64 cameras")
		}
		d.Cameras = slices.Compact(slices.Sorted(slices.Values(u.Cameras)))
		if d.Cameras == nil {
			d.Cameras = []int64{}
		}
	}
	if u.Unlock != nil {
		raw := strings.TrimSpace(*u.Unlock)
		enc = ""
		if raw != "" {
			if len(raw) > 2000 {
				return Door{}, badDoor("the unlock address is too long")
			}
			if err := CheckUnlockURL(raw); err != nil {
				return Door{}, err
			}
			if enc, err = s.encrypt(raw); err != nil {
				return Door{}, err
			}
		}
	}
	cams, _ := json.Marshal(d.Cameras)
	if _, err := s.db.ExecContext(ctx, `UPDATE doors SET name = ?, cameras = ?, unlock_enc = ? WHERE id = ?`,
		d.Name, string(cams), enc, id); err != nil {
		return Door{}, err
	}
	return s.Door(ctx, id)
}

// DeleteDoor removes a door and its events. The system adds it again the
// next time it sends an event for it.
func (s *Store) DeleteDoor(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM doors WHERE id = ?`, id))
}

// EnsureDoor returns a system's door by its id there, adding it when it
// is new. A name, when given, renames it.
func (s *Store) EnsureDoor(ctx context.Context, systemID int64, externalID, name string) (Door, error) {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" || len(externalID) > 200 {
		return Door{}, badDoor("door must be 1 to 200 characters")
	}
	if strings.TrimSpace(name) != "" {
		var err error
		if name, err = cleanName(name, 100, "door"); err != nil {
			return Door{}, err
		}
	}
	insertName := name
	if insertName == "" {
		insertName = externalID
		if len([]rune(insertName)) > 100 {
			insertName = string([]rune(insertName)[:100])
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO doors (system_id, external_id, name) VALUES (?, ?, ?)
		ON CONFLICT (system_id, external_id) DO UPDATE SET name = CASE WHEN ? = '' THEN name ELSE ? END`,
		systemID, externalID, insertName, name, name)
	if err != nil {
		return Door{}, err
	}
	var id int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM doors WHERE system_id = ? AND external_id = ?`, systemID, externalID).Scan(&id); err != nil {
		return Door{}, err
	}
	return s.Door(ctx, id)
}

// AddDoorEvent records an event at a door.
func (s *Store) AddDoorEvent(ctx context.Context, e *DoorEvent) error {
	if !slices.Contains(DoorKinds, e.Kind) {
		return badDoor("event must be one of " + strings.Join(DoorKinds, ", "))
	}
	e.Person = strings.TrimSpace(e.Person)
	e.Credential = strings.TrimSpace(e.Credential)
	if len(e.Person) > 200 || len(e.Credential) > 200 {
		return badDoor("person and credential must be at most 200 characters")
	}
	e.At = e.At.UTC().Truncate(time.Millisecond)
	err := s.db.QueryRowContext(ctx, `INSERT INTO door_events (door_id, door_name, kind, person, credential, at)
		VALUES (?, COALESCE((SELECT name FROM doors WHERE id = ?), ''), ?, ?, ?, ?) RETURNING id, door_name`,
		e.DoorID, e.DoorID, e.Kind, e.Person, e.Credential, e.At.UnixMilli()).Scan(&e.ID, &e.DoorName)
	return err
}

// DoorEventFilter picks which events DoorEvents lists.
type DoorEventFilter struct {
	// Doors, when not nil, keeps to these doors.
	Doors         Restriction
	After, Before time.Time
	// Kinds, when not empty, keeps to these kinds.
	Kinds []string
	// Person keeps to events whose person or credential contains it.
	Person string
	Limit  int
}

// DoorEvents lists events before f.Before, newest first.
func (s *Store) DoorEvents(ctx context.Context, f DoorEventFilter) ([]DoorEvent, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var after int64
	if !f.After.IsZero() {
		after = f.After.UTC().UnixMilli()
	}
	restrict, only := f.Doors.sqlArgs()
	kinds, _ := json.Marshal(f.Kinds)
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(f.Person)) + "%"
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(door_id, 0), door_name, kind, person, credential, at FROM door_events
		WHERE (? = 0 OR door_id IN (SELECT value FROM json_each(?)))
		AND (? = 0 OR kind IN (SELECT value FROM json_each(?)))
		AND (? = '' OR lower(person) LIKE ? ESCAPE '\' OR lower(credential) LIKE ? ESCAPE '\')
		AND at < ? AND at >= ? ORDER BY at DESC, id DESC LIMIT ?`,
		restrict, only, len(f.Kinds), string(kinds), f.Person, like, like, f.Before.UTC().UnixMilli(), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DoorEvent{}
	for rows.Next() {
		var e DoorEvent
		var at int64
		if err := rows.Scan(&e.ID, &e.DoorID, &e.DoorName, &e.Kind, &e.Person, &e.Credential, &at); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneDoorEvents deletes events from before 'before'.
func (s *Store) PruneDoorEvents(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM door_events WHERE at < ?`, before.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
