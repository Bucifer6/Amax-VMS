package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// RelaySettings say which relay, if any, lets apps reach this server from
// outside its site.
type RelaySettings struct {
	// Address is the relay's host name; empty turns remote access off.
	Address string `json:"address"`
	// JoinKey is the relay's key for servers. It is never sent to clients;
	// JoinKeySet says whether there is one.
	JoinKey    string `json:"join_key,omitempty"`
	JoinKeySet bool   `json:"join_key_set"`
	// keyFor is the relay the join key was typed for.
	keyFor string
}

// storedRelay is the relay settings as saved.
type storedRelay struct {
	Address string `json:"address"`
	JoinKey string `json:"join_key,omitempty"`
	// KeyFor is the relay the join key was typed for; settings saved
	// before v0.19.1 have none, and mean their own address.
	KeyFor string `json:"key_for,omitempty"`
}

// relayEndpoint is the relay an address names.
func relayEndpoint(address string) string {
	if address == "" {
		return ""
	}
	return endpoint(address, "443")
}

const relayKey = "relay"

// ErrBadRelay is returned for a relay address that is not a host name.
var ErrBadRelay = errors.New("the relay address must be a host name, such as relay.example.com, optionally with a port")

// Relay returns the relay settings, with the join key.
func (s *Store) Relay(ctx context.Context) (RelaySettings, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, relayKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return RelaySettings{}, nil
	}
	if err != nil {
		return RelaySettings{}, err
	}
	var saved storedRelay
	if err := json.Unmarshal([]byte(v), &saved); err != nil {
		return RelaySettings{}, err
	}
	r := RelaySettings{Address: saved.Address, keyFor: saved.KeyFor}
	if saved.JoinKey != "" {
		if r.JoinKey, err = s.decrypt(saved.JoinKey); err != nil {
			return RelaySettings{}, err
		}
		r.JoinKeySet = true
		if r.keyFor == "" {
			r.keyFor = relayEndpoint(r.Address)
		}
	}
	return r, nil
}

// SetRelay saves the relay settings. An empty join key keeps the old one
// unless clearKey is set, but only for the relay it was typed for: another
// relay needs it again (ErrJoinKeyAgain). Turning remote access off keeps
// it for that relay.
func (s *Store) SetRelay(ctx context.Context, r RelaySettings, clearKey bool) (RelaySettings, error) {
	r.Address = strings.TrimSpace(r.Address)
	r.Address = strings.TrimSuffix(strings.TrimPrefix(r.Address, "https://"), "/")
	if r.Address != "" && (strings.ContainsAny(r.Address, " /@?#") || len(r.Address) > 253) {
		return RelaySettings{}, ErrBadRelay
	}
	r.JoinKey = strings.TrimSpace(r.JoinKey)
	stored := storedRelay{Address: r.Address}
	switch {
	case r.JoinKey != "":
		stored.KeyFor = relayEndpoint(r.Address)
	case !clearKey:
		old, err := s.Relay(ctx)
		if err != nil {
			return RelaySettings{}, err
		}
		if old.JoinKey != "" && r.Address != "" && relayEndpoint(r.Address) != old.keyFor {
			return RelaySettings{}, ErrJoinKeyAgain
		}
		r.JoinKey, stored.KeyFor = old.JoinKey, old.keyFor
	}
	if r.JoinKey != "" {
		enc, err := s.encrypt(r.JoinKey)
		if err != nil {
			return RelaySettings{}, err
		}
		stored.JoinKey = enc
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return RelaySettings{}, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, relayKey, string(b)); err != nil {
		return RelaySettings{}, err
	}
	r.JoinKeySet = r.JoinKey != ""
	return r, nil
}

// RelayOff is a camera output switched on for a while, waiting to be
// switched off.
type RelayOff struct {
	CameraID int64     `json:"camera_id"`
	Token    string    `json:"token"`
	At       time.Time `json:"at"`
}

const relayOffsKey = "relay_offs"

// RelayOffs lists the camera outputs waiting to be switched off, so that
// a restart in the middle of a pulse still switches them off.
func (s *Store) RelayOffs(ctx context.Context) ([]RelayOff, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, relayOffsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RelayOff
	err = json.Unmarshal([]byte(v), &out)
	return out, err
}

// SetRelayOffs replaces the list of camera outputs waiting to be switched
// off.
func (s *Store) SetRelayOffs(ctx context.Context, offs []RelayOff) error {
	if len(offs) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, relayOffsKey)
		return err
	}
	b, err := json.Marshal(offs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, relayOffsKey, string(b))
	return err
}
