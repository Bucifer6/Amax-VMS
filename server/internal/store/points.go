package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Integration types.
const (
	// IntegrationSerial reads a fire or intruder panel's printer output
	// through an IP serial converter (a raw TCP port) and turns lines into
	// point changes with patterns.
	IntegrationSerial = "serial"
	// IntegrationMQTT subscribes to topics on an MQTT broker, one point per
	// topic, and can publish the server's events too.
	IntegrationMQTT = "mqtt"
	// IntegrationHTTP has other systems send point changes to the API with
	// the integration's token.
	IntegrationHTTP = "http"
)

// IntegrationTypes lists the types.
var IntegrationTypes = []string{IntegrationSerial, IntegrationMQTT, IntegrationHTTP}

// Point states.
const (
	PointNormal = "normal"
	PointActive = "active"
	PointFault  = "fault"
)

// PointKinds are what a point is; they set its alarm kind and map icon.
var PointKinds = []string{"fire", "smoke", "heat", "call_point", "sprinkler", "intruder", "pir", "contact", "panic", "tamper", "fault", "technical", "other"}

// Integration is a link to another system that reports points: detectors,
// zones, inputs. Config depends on Type and is kept encrypted, since it can
// hold passwords.
type Integration struct {
	ID      int64             `json:"id"`
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Config  IntegrationConfig `json:"config"`
	// Token is shown once, for HTTP integrations, when made or replaced.
	Token   string    `json:"token,omitempty"`
	Created time.Time `json:"created_at"`
	// LastMessage is when the integration last sent anything: a panel
	// line, an MQTT message or a call with its token. It is saved at most
	// once a minute for chatty serial and MQTT links (their live status
	// has the exact time); nil before the first.
	LastMessage *time.Time `json:"last_message_at,omitempty"`
}

// IntegrationConfig holds every type's settings; unused ones stay empty.
type IntegrationConfig struct {
	// Address is host:port: the serial converter's TCP port, or the MQTT
	// broker.
	Address string `json:"address,omitempty"`
	// TLS connects to the MQTT broker with TLS.
	TLS      bool   `json:"tls,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// PasswordSet is reported instead of the password.
	PasswordSet bool `json:"password_set,omitempty"`
	// Topics are MQTT topic filters to subscribe to, such as "site/+/state".
	Topics []string `json:"topics,omitempty"`
	// Publish, when set, sends every server event to MQTT under this
	// topic prefix, as prefix/<event type>.
	Publish string `json:"publish,omitempty"`
	// Patterns turn serial lines into point changes, tried in order.
	Patterns []LinePattern `json:"patterns,omitempty"`
	// Kind is given to new points from this integration.
	Kind string `json:"kind,omitempty"`
	// SilentMinutes, when not 0, is how often the integration must send
	// something (a panel line, an MQTT message or a call): quiet for
	// longer, it shows as silent on the health page, so a panel whose
	// printer port died, or a broker no one publishes to, is noticed.
	SilentMinutes int `json:"silent_minutes,omitempty"`
}

// MaxSilentMinutes is the longest an integration may be expected to be
// quiet: a week, for panels that print only a weekly test.
const MaxSilentMinutes = 7 * 24 * 60

// LinePattern matches a line of panel output. The regular expression's
// named group "point" picks the point (a zone or device address); without
// it the whole integration is one point. Action is active, normal, fault
// or reset (every point back to normal).
type LinePattern struct {
	Match  string `json:"match"`
	Action string `json:"action"`
	// Kind, if set, overrides the integration's kind for new points.
	Kind string `json:"kind,omitempty"`
}

// Point is one detector, zone or input of an integration.
type Point struct {
	ID            int64     `json:"id"`
	IntegrationID int64     `json:"integration_id"`
	Key           string    `json:"key"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	Cameras       []int64   `json:"cameras"`
	State         string    `json:"state"`
	Text          string    `json:"text,omitempty"`
	Changed       time.Time `json:"changed_at"`
}

// ErrBadIntegration wraps validation errors, which are the caller's to fix.
var ErrBadIntegration = errors.New("bad integration")

func badIntegration(msg string) error { return fmt.Errorf("%w: %s", ErrBadIntegration, msg) }

const pointsSchema = `
CREATE TABLE IF NOT EXISTS integrations (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	type       TEXT NOT NULL,
	name       TEXT NOT NULL,
	enabled    INTEGER NOT NULL DEFAULT 1,
	config     TEXT NOT NULL DEFAULT '',
	token_hash TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS points (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	integration_id INTEGER NOT NULL REFERENCES integrations(id) ON DELETE CASCADE,
	key            TEXT NOT NULL,
	name           TEXT NOT NULL,
	kind           TEXT NOT NULL,
	cameras        TEXT NOT NULL DEFAULT '[]',
	state          TEXT NOT NULL DEFAULT 'normal',
	text           TEXT NOT NULL DEFAULT '',
	changed_at     INTEGER NOT NULL,
	UNIQUE (integration_id, key)
);
`

// Validate checks an integration and tidies it.
func (in *Integration) Validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return badIntegration("a name must be 1 to 100 characters")
	}
	if !slices.Contains(IntegrationTypes, in.Type) {
		return badIntegration("type must be one of " + strings.Join(IntegrationTypes, ", "))
	}
	c := &in.Config
	c.Address = strings.TrimSpace(c.Address)
	if c.Kind == "" {
		c.Kind = "other"
	}
	if !slices.Contains(PointKinds, c.Kind) {
		return badIntegration("kind must be one of " + strings.Join(PointKinds, ", "))
	}
	if c.SilentMinutes < 0 || c.SilentMinutes > MaxSilentMinutes {
		return badIntegration(fmt.Sprintf("expect a message every 1 to %d minutes (a week), or 0 for no check", MaxSilentMinutes))
	}
	switch in.Type {
	case IntegrationSerial, IntegrationMQTT:
		if !validHostPort(c.Address) {
			return badIntegration("address must be host:port")
		}
	}
	if in.Type == IntegrationSerial {
		if len(c.Patterns) == 0 {
			return badIntegration("add at least one line pattern")
		}
		if len(c.Patterns) > 50 {
			return badIntegration("at most 50 line patterns")
		}
		for i, p := range c.Patterns {
			if _, err := CompilePattern(p); err != nil {
				return badIntegration(fmt.Sprintf("pattern %d: %v", i+1, err))
			}
		}
	}
	if in.Type == IntegrationMQTT {
		if len(c.Topics) == 0 || len(c.Topics) > 50 {
			return badIntegration("add 1 to 50 topics")
		}
		for _, t := range c.Topics {
			if t == "" || len(t) > 200 || strings.ContainsAny(t, "\x00") {
				return badIntegration(fmt.Sprintf("topic %q is not valid", t))
			}
		}
		if strings.ContainsAny(c.Publish, "+#\x00") || len(c.Publish) > 100 {
			return badIntegration("the publish prefix can't hold + or #")
		}
	}
	return nil
}

// CompilePattern checks a line pattern and compiles its expression.
func CompilePattern(p LinePattern) (*regexp.Regexp, error) {
	switch p.Action {
	case PointActive, PointNormal, PointFault, "reset":
	default:
		return nil, errors.New("action must be active, normal, fault or reset")
	}
	if p.Kind != "" && !slices.Contains(PointKinds, p.Kind) {
		return nil, fmt.Errorf("unknown kind %q", p.Kind)
	}
	if p.Match == "" || len(p.Match) > 500 {
		return nil, errors.New("a pattern must be 1 to 500 characters")
	}
	return regexp.Compile(p.Match)
}

func validHostPort(a string) bool {
	i := strings.LastIndexByte(a, ':')
	if i <= 0 || i == len(a)-1 || strings.ContainsAny(a, " /") {
		return false
	}
	for _, c := range a[i+1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func newIntegrationToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "int_" + hex.EncodeToString(b), nil
}

func (s *Store) sealConfig(c IntegrationConfig) (string, error) {
	c.PasswordSet = false
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return s.encrypt(string(b))
}

func (s *Store) openConfig(enc string) (IntegrationConfig, error) {
	var c IntegrationConfig
	if enc == "" {
		return c, nil
	}
	plain, err := s.decrypt(enc)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(plain), &c)
}

// AddIntegration saves a new integration. HTTP ones get a token, returned
// in the result only.
func (s *Store) AddIntegration(ctx context.Context, in Integration) (Integration, error) {
	if err := in.Validate(); err != nil {
		return Integration{}, err
	}
	enc, err := s.sealConfig(in.Config)
	if err != nil {
		return Integration{}, err
	}
	hash := ""
	if in.Type == IntegrationHTTP {
		tok, err := newIntegrationToken()
		if err != nil {
			return Integration{}, err
		}
		in.Token, hash = tok, hashToken(tok)
	}
	in.Created = time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `INSERT INTO integrations (type, name, enabled, config, token_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		in.Type, in.Name, in.Enabled, enc, hash, in.Created.UnixMilli())
	if err != nil {
		return Integration{}, err
	}
	in.ID, err = res.LastInsertId()
	return in, err
}

// UpdateIntegration replaces an integration's name, settings and enabled
// flag; its type stays. An empty password keeps the saved one unless
// clearPassword, but only for the address it was typed for, and only
// while TLS stays on if it was: otherwise it is needed again
// (ErrIntegrationPasswordAgain).
func (s *Store) UpdateIntegration(ctx context.Context, in Integration, clearPassword bool) (Integration, error) {
	old, err := s.Integration(ctx, in.ID, true)
	if err != nil {
		return Integration{}, err
	}
	in.Type, in.Created = old.Type, old.Created
	if in.Config.Password == "" && !clearPassword {
		if old.Config.Password != "" && (endpoint(in.Config.Address, "") != endpoint(old.Config.Address, "") || old.Config.TLS && !in.Config.TLS) {
			return Integration{}, ErrIntegrationPasswordAgain
		}
		in.Config.Password = old.Config.Password
	}
	if err := in.Validate(); err != nil {
		return Integration{}, err
	}
	enc, err := s.sealConfig(in.Config)
	if err != nil {
		return Integration{}, err
	}
	if err := affected(s.db.ExecContext(ctx, `UPDATE integrations SET name = ?, enabled = ?, config = ? WHERE id = ?`,
		in.Name, in.Enabled, enc, in.ID)); err != nil {
		return Integration{}, err
	}
	return s.Integration(ctx, in.ID, false)
}

// NewIntegrationToken replaces an HTTP integration's token.
func (s *Store) NewIntegrationToken(ctx context.Context, id int64) (Integration, error) {
	in, err := s.Integration(ctx, id, false)
	if err != nil {
		return in, err
	}
	if in.Type != IntegrationHTTP {
		return in, badIntegration("only HTTP integrations have a token")
	}
	tok, err := newIntegrationToken()
	if err != nil {
		return in, err
	}
	if err := affected(s.db.ExecContext(ctx, `UPDATE integrations SET token_hash = ? WHERE id = ?`, hashToken(tok), id)); err != nil {
		return in, err
	}
	in.Token = tok
	return in, nil
}

// IntegrationForToken finds the enabled HTTP integration a token belongs to.
func (s *Store) IntegrationForToken(ctx context.Context, token string) (Integration, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM integrations WHERE token_hash = ? AND type = ? AND enabled = 1`,
		hashToken(token), IntegrationHTTP).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Integration{}, ErrNotFound
	}
	if err != nil {
		return Integration{}, err
	}
	return s.Integration(ctx, id, false)
}

// Integration returns one integration. Unless withSecrets, its password
// is left out and PasswordSet says whether there is one.
func (s *Store) Integration(ctx context.Context, id int64, withSecrets bool) (Integration, error) {
	list, err := s.integrations(ctx, `WHERE id = ?`, withSecrets, id)
	if err != nil {
		return Integration{}, err
	}
	if len(list) == 0 {
		return Integration{}, ErrNotFound
	}
	return list[0], nil
}

// Integrations lists every integration; see Integration for withSecrets.
func (s *Store) Integrations(ctx context.Context, withSecrets bool) ([]Integration, error) {
	return s.integrations(ctx, `ORDER BY name, id`, withSecrets)
}

func (s *Store) integrations(ctx context.Context, tail string, withSecrets bool, args ...any) ([]Integration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, type, name, enabled, config, created_at, last_message FROM integrations `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		var (
			in      Integration
			enc     string
			created int64
			heard   sql.NullInt64
		)
		if err := rows.Scan(&in.ID, &in.Type, &in.Name, &in.Enabled, &enc, &created, &heard); err != nil {
			return nil, err
		}
		in.Created = time.UnixMilli(created).UTC()
		if heard.Valid {
			t := time.UnixMilli(heard.Int64).UTC()
			in.LastMessage = &t
		}
		if in.Config, err = s.openConfig(enc); err != nil {
			return nil, fmt.Errorf("integration %d settings: %w", in.ID, err)
		}
		if !withSecrets {
			in.Config.PasswordSet = in.Config.Password != ""
			in.Config.Password = ""
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// TouchIntegration records that an integration sent something at at. An
// earlier time than the one saved is ignored.
func (s *Store) TouchIntegration(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE integrations SET last_message = ? WHERE id = ? AND (last_message IS NULL OR last_message < ?)`,
		at.UTC().UnixMilli(), id, at.UTC().UnixMilli())
	return err
}

// DeleteIntegration removes an integration and its points.
func (s *Store) DeleteIntegration(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM points WHERE integration_id = ?`, id); err != nil {
		return err
	}
	return affected(s.db.ExecContext(ctx, `DELETE FROM integrations WHERE id = ?`, id))
}

// SetPointState records a point's state, making the point the first time
// its key is seen. changed is false when the state was already that.
func (s *Store) SetPointState(ctx context.Context, integrationID int64, key, kind, state, text string, at time.Time) (p Point, changed bool, err error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 100 {
		return p, false, badIntegration("a point key must be 1 to 100 characters")
	}
	if len(text) > 500 {
		text = text[:500]
	}
	if !slices.Contains(PointKinds, kind) {
		kind = "other"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, false, err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, `SELECT state FROM points WHERE integration_id = ? AND key = ?`, integrationID, key).Scan(&old)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, `INSERT INTO points (integration_id, key, name, kind, state, text, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			integrationID, key, key, kind, state, text, at.UnixMilli())
		changed = state != PointNormal
	case err == nil:
		changed = old != state
		if changed {
			_, err = tx.ExecContext(ctx, `UPDATE points SET state = ?, text = ?, changed_at = ? WHERE integration_id = ? AND key = ?`,
				state, text, at.UnixMilli(), integrationID, key)
		}
	}
	if err != nil {
		return p, false, err
	}
	// The point is read back before the commit, so a read that fails
	// leaves the state as it was: a message sent again then changes it,
	// and raises its alarms, instead of finding it already changed.
	list, err := readPoints(ctx, tx, `WHERE integration_id = ? AND key = ?`, integrationID, key)
	if err != nil {
		return p, false, err
	}
	if len(list) == 0 {
		return p, false, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return p, false, err
	}
	return list[0], changed, nil
}

// ResetPoints puts every point of an integration back to normal, as a panel
// reset does, and returns the points that changed.
func (s *Store) ResetPoints(ctx context.Context, integrationID int64, at time.Time) ([]Point, error) {
	list, err := s.points(ctx, `WHERE integration_id = ? AND state != ?`, integrationID, PointNormal)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE points SET state = ?, text = '', changed_at = ? WHERE integration_id = ? AND state != ?`,
		PointNormal, at.UnixMilli(), integrationID, PointNormal); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].State, list[i].Text, list[i].Changed = PointNormal, "", at.UTC()
	}
	return list, nil
}

// UpdatePoint sets a point's name, kind and linked cameras.
func (s *Store) UpdatePoint(ctx context.Context, id int64, name, kind string, cameras []int64) (Point, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return Point{}, badIntegration("a name must be 1 to 100 characters")
	}
	if !slices.Contains(PointKinds, kind) {
		return Point{}, badIntegration("kind must be one of " + strings.Join(PointKinds, ", "))
	}
	if cameras == nil {
		cameras = []int64{}
	}
	if len(cameras) > 50 {
		return Point{}, badIntegration("at most 50 cameras")
	}
	b, _ := json.Marshal(cameras)
	if err := affected(s.db.ExecContext(ctx, `UPDATE points SET name = ?, kind = ?, cameras = ? WHERE id = ?`, name, kind, string(b), id)); err != nil {
		return Point{}, err
	}
	return s.Point(ctx, id)
}

// Point returns one point.
func (s *Store) Point(ctx context.Context, id int64) (Point, error) {
	list, err := s.points(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Point{}, err
	}
	if len(list) == 0 {
		return Point{}, ErrNotFound
	}
	return list[0], nil
}

// Points lists points; integrationID 0 means every integration's.
func (s *Store) Points(ctx context.Context, integrationID int64) ([]Point, error) {
	if integrationID != 0 {
		return s.points(ctx, `WHERE integration_id = ? ORDER BY name, id`, integrationID)
	}
	return s.points(ctx, `ORDER BY name, id`)
}

// DeletePoint removes a point; it comes back if its integration reports it.
func (s *Store) DeletePoint(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM points WHERE id = ?`, id))
}

func (s *Store) points(ctx context.Context, tail string, args ...any) ([]Point, error) {
	return readPoints(ctx, s.db, tail, args...)
}

// readPoints reads points from the database or a transaction.
func readPoints(ctx context.Context, q querier, tail string, args ...any) ([]Point, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, integration_id, key, name, kind, cameras, state, text, changed_at FROM points `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Point{}
	for rows.Next() {
		var (
			p       Point
			cams    string
			changed int64
		)
		if err := rows.Scan(&p.ID, &p.IntegrationID, &p.Key, &p.Name, &p.Kind, &cams, &p.State, &p.Text, &changed); err != nil {
			return nil, err
		}
		p.Changed = time.UnixMilli(changed).UTC()
		if err := json.Unmarshal([]byte(cams), &p.Cameras); err != nil || p.Cameras == nil {
			p.Cameras = []int64{}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
