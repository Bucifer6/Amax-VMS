package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

// AccessConnection is how the server reaches a connected access system:
// the fields an admin sets when adding or changing one.
type AccessConnection struct {
	Kind     string
	Address  string
	Username string
	// Password, when nil on a change, stays as it is.
	Password *string
	ClientID string
}

// CleanAccessAddress checks a connected system's address and returns it
// as scheme://host[:port], adding https:// when no scheme is given.
func CleanAccessAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", badDoor("enter the system's address, such as 192.168.1.50")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || len(raw) > 300 {
		return "", badDoor("the address must be a host name or IP address, with an optional port, such as 192.168.1.50 or https://acm.example:443")
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" {
		host = net.JoinHostPort(u.Hostname(), p)
	}
	return u.Scheme + "://" + host, nil
}

func (s *Store) checkConnection(c *AccessConnection, havePassword bool) error {
	if !slices.Contains(AccessKinds, c.Kind) || c.Kind == AccessPush {
		return badDoor("kind must be one of 2n, net2, acm")
	}
	var err error
	if c.Address, err = CleanAccessAddress(c.Address); err != nil {
		return err
	}
	c.Username = strings.TrimSpace(c.Username)
	if c.Username == "" || len(c.Username) > 200 {
		return badDoor("enter the integration user's name (at most 200 characters)")
	}
	if c.Password != nil && len(*c.Password) > 500 {
		return badDoor("the password is too long")
	}
	if (c.Password == nil || *c.Password == "") && !havePassword {
		return badDoor("enter the integration user's password")
	}
	c.ClientID = strings.TrimSpace(c.ClientID)
	if len(c.ClientID) > 200 {
		return badDoor("the client ID is too long")
	}
	if c.Kind == AccessNet2 && c.ClientID == "" {
		return badDoor("Paxton Net2 needs the client ID from its API licence")
	}
	return nil
}

// AddConnectedAccessSystem saves a system the server connects to.
func (s *Store) AddConnectedAccessSystem(ctx context.Context, name string, c AccessConnection) (AccessSystem, error) {
	name, err := cleanName(name, 100, "system")
	if err != nil {
		return AccessSystem{}, err
	}
	if err := s.checkConnection(&c, false); err != nil {
		return AccessSystem{}, err
	}
	enc, err := s.encrypt(*c.Password)
	if err != nil {
		return AccessSystem{}, err
	}
	// Connected systems send nothing, but the column needs a token; this
	// one is never shown, so nothing can use it.
	tok, err := newAccessToken()
	if err != nil {
		return AccessSystem{}, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	res, err := s.db.ExecContext(ctx, `INSERT INTO access_systems (name, token_hash, created_at, kind, address, username,
		password_enc, client_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		name, hashToken(tok), now.UnixMilli(), c.Kind, c.Address, c.Username, enc, c.ClientID)
	if err != nil {
		return AccessSystem{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return AccessSystem{}, err
	}
	return s.AccessSystem(ctx, id)
}

// AccessSystemUpdate changes a system; nil fields stay as they are.
type AccessSystemUpdate struct {
	Name *string
	// Connection, for a connected system, replaces how it is reached.
	Connection *AccessConnection
	Disabled   *bool
	// SilentMinutes changes how often a system that sends its events
	// must send something.
	SilentMinutes *int
	// ResetCertificate forgets the pinned certificate, so the next one
	// the system shows is trusted.
	ResetCertificate bool
}

// ErrPasswordForNewAddress means a connected system's address changed
// without its password being entered again.
var ErrPasswordForNewAddress = fmt.Errorf("%w: %s", ErrBadDoor, "the address has changed, so enter the integration user's password again")

// UpdateAccessSystem changes a system and returns it. A new address needs
// the password again and forgets the pinned certificate.
func (s *Store) UpdateAccessSystem(ctx context.Context, id int64, u AccessSystemUpdate) (AccessSystem, error) {
	list, err := s.readAccessSystems(ctx, true, `WHERE id = ?`, id)
	if err != nil {
		return AccessSystem{}, err
	}
	if len(list) == 0 {
		return AccessSystem{}, ErrNotFound
	}
	a := list[0]
	if u.Name != nil {
		if a.Name, err = cleanName(*u.Name, 100, "system"); err != nil {
			return AccessSystem{}, err
		}
	}
	if u.Disabled != nil {
		a.Disabled = *u.Disabled
	}
	if u.SilentMinutes != nil {
		if err := CheckAccessSilentMinutes(a.Kind, *u.SilentMinutes); err != nil {
			return AccessSystem{}, err
		}
		a.SilentMinutes = *u.SilentMinutes
	}
	if u.ResetCertificate {
		a.Fingerprint = ""
	}
	newAddress := false
	if u.Connection != nil {
		if !a.Connected() {
			return AccessSystem{}, badDoor("this system sends its events with a token; it has no connection to change")
		}
		c := *u.Connection
		if c.Kind == "" {
			c.Kind = a.Kind
		}
		if c.Kind != a.Kind {
			return AccessSystem{}, badDoor("a system's kind cannot change; add a new system instead")
		}
		if err := s.checkConnection(&c, a.PasswordSet); err != nil {
			return AccessSystem{}, err
		}
		if c.Address != a.Address {
			// The saved password is only ever sent to the address it was
			// entered for, so a new address needs it typed again.
			if c.Password == nil || *c.Password == "" {
				return AccessSystem{}, ErrPasswordForNewAddress
			}
			// A new address may be another system, with its own
			// certificate and events.
			a.Fingerprint = ""
			newAddress = true
		}
		a.Address, a.Username, a.ClientID = c.Address, c.Username, c.ClientID
		if c.Password != nil && *c.Password != "" {
			a.Password = *c.Password
		}
	}
	enc := ""
	if a.Password != "" {
		if enc, err = s.encrypt(a.Password); err != nil {
			return AccessSystem{}, err
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE access_systems SET name = ?, address = ?, username = ?, password_enc = ?,
		client_id = ?, tls_fingerprint = ?, disabled = ?, silent_minutes = ?,
		event_cursor = CASE WHEN ? THEN NULL ELSE event_cursor END WHERE id = ?`,
		a.Name, a.Address, a.Username, enc, a.ClientID, a.Fingerprint, a.Disabled, a.SilentMinutes, newAddress, id); err != nil {
		return AccessSystem{}, err
	}
	return s.AccessSystem(ctx, id)
}

// ConnectedAccessSystems lists the systems the server connects to, with
// their passwords.
func (s *Store) ConnectedAccessSystems(ctx context.Context) ([]AccessSystem, error) {
	return s.readAccessSystems(ctx, true, `WHERE kind != 'push' ORDER BY id`)
}

// SetAccessFingerprint pins a system's certificate when none is pinned.
func (s *Store) SetAccessFingerprint(ctx context.Context, id int64, fingerprint string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE access_systems SET tls_fingerprint = ? WHERE id = ? AND tls_fingerprint = ''`,
		strings.ToLower(fingerprint), id)
	return err
}

// SetAccessEventCursor notes when the newest event recorded from a system
// happened. It never moves back, unless it is ahead of now: then the
// system's clock was ahead when it was saved, and has been put right.
func (s *Store) SetAccessEventCursor(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE access_systems SET event_cursor = CASE
		WHEN COALESCE(event_cursor, 0) > ?2 THEN ?1 ELSE MAX(COALESCE(event_cursor, 0), ?1) END WHERE id = ?3`,
		at.UTC().UnixMilli(), time.Now().UTC().UnixMilli(), id)
	return err
}

// TouchAccessSystem notes that the server reached a system.
func (s *Store) TouchAccessSystem(ctx context.Context, id int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE access_systems SET last_seen = ? WHERE id = ?`, now.UTC().UnixMilli(), id)
	return err
}

// SystemDoor is a door as a connected system lists it.
type SystemDoor struct {
	ExternalID string
	Name       string
	// Controlled says the system can open it on the server's request.
	Controlled bool
}

// SyncSystemDoors adds a connected system's new doors and notes which of
// them the system can open. Doors keep the names an admin gave them, and
// doors the system no longer lists stay, with their events. It returns
// the doors that were added.
func (s *Store) SyncSystemDoors(ctx context.Context, systemID int64, doors []SystemDoor) ([]Door, error) {
	var added []int64
	for _, d := range doors {
		ext := strings.TrimSpace(d.ExternalID)
		if ext == "" || len(ext) > 200 {
			continue
		}
		name, err := cleanName(d.Name, 100, "door")
		if err != nil {
			name = ext
			if len([]rune(name)) > 100 {
				name = string([]rune(name)[:100])
			}
		}
		var id int64
		err = s.db.QueryRowContext(ctx, `SELECT id FROM doors WHERE system_id = ? AND external_id = ?`, systemID, ext).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := s.db.ExecContext(ctx, `INSERT INTO doors (system_id, external_id, name, controlled) VALUES (?, ?, ?, ?)`,
				systemID, ext, name, d.Controlled)
			if err != nil {
				return nil, err
			}
			if id, err = res.LastInsertId(); err != nil {
				return nil, err
			}
			added = append(added, id)
		case err != nil:
			return nil, err
		default:
			if _, err := s.db.ExecContext(ctx, `UPDATE doors SET controlled = ? WHERE id = ?`, d.Controlled, id); err != nil {
				return nil, err
			}
		}
	}
	out := make([]Door, 0, len(added))
	for _, id := range added {
		d, err := s.Door(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// SystemDoorByExternal returns a system's door by its id there.
func (s *Store) SystemDoorByExternal(ctx context.Context, systemID int64, externalID string) (Door, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM doors WHERE system_id = ? AND external_id = ?`, systemID, externalID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Door{}, ErrNotFound
	}
	if err != nil {
		return Door{}, err
	}
	return s.Door(ctx, id)
}
