package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
)

// Webhook is an HTTP endpoint that receives events.
type Webhook struct {
	ID int64 `json:"id"`
	// URL receives a POST for each matching event.
	URL string `json:"url"`
	// Events lists event types to send, or "*" for all. A prefix ending in
	// ".*" matches a family, for example "camera.*".
	Events []string `json:"events"`
	// Secret signs every delivery; it is shown once, when the webhook is created.
	Secret    string    `json:"secret,omitempty"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	// Delivery state: when an event last reached the receiver, when a
	// delivery last failed and why, how many events wait to be sent, and
	// how many were given up after a day of retries.
	LastSuccess *time.Time `json:"last_success_at,omitempty"`
	LastFailure *time.Time `json:"last_failure_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	Pending     int        `json:"pending"`
	GaveUp      int        `json:"failed"`
}

// ErrBadWebhook is returned for an invalid URL or event list.
var ErrBadWebhook = errors.New("webhook needs an http(s) URL and at least one event type")

const webhooksSchema = `
CREATE TABLE IF NOT EXISTS webhooks (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	url        TEXT NOT NULL,
	events     TEXT NOT NULL,
	secret_enc TEXT NOT NULL,
	enabled    INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS webhook_deliveries (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	webhook_id INTEGER NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
	event_id   TEXT NOT NULL,
	event_type TEXT NOT NULL,
	body       BLOB NOT NULL,
	created_at INTEGER NOT NULL,
	attempts   INTEGER NOT NULL DEFAULT 0,
	next_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS webhook_deliveries_hook ON webhook_deliveries (webhook_id, id);
`

// Matches reports whether the webhook wants an event type.
func (w Webhook) Matches(eventType string) bool {
	for _, e := range w.Events {
		if e == "*" || e == eventType {
			return true
		}
		if p, ok := strings.CutSuffix(e, ".*"); ok && strings.HasPrefix(eventType, p+".") {
			return true
		}
	}
	return false
}

// AddWebhook saves a webhook with a new random secret, which is returned in it.
func (s *Store) AddWebhook(ctx context.Context, rawURL string, eventTypes []string) (Webhook, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Webhook{}, ErrBadWebhook
	}
	var evs []string
	for _, e := range eventTypes {
		if e = strings.TrimSpace(e); e != "" && !strings.Contains(e, ",") {
			evs = append(evs, e)
		}
	}
	if len(evs) == 0 {
		return Webhook{}, ErrBadWebhook
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Webhook{}, err
	}
	secret := hex.EncodeToString(raw[:])
	enc, err := s.encrypt(secret)
	if err != nil {
		return Webhook{}, err
	}
	w := Webhook{URL: u.String(), Events: evs, Secret: secret, Enabled: true, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	res, err := s.db.ExecContext(ctx, `INSERT INTO webhooks (url, events, secret_enc, created_at) VALUES (?, ?, ?, ?)`,
		w.URL, strings.Join(evs, ","), enc, w.CreatedAt.Unix())
	if err != nil {
		return Webhook{}, err
	}
	w.ID, err = res.LastInsertId()
	return w, err
}

// Webhooks lists webhooks. withSecrets includes the decrypted secrets, for delivery only.
func (s *Store) Webhooks(ctx context.Context, withSecrets bool) ([]Webhook, error) {
	return s.readWebhooks(ctx, withSecrets, `ORDER BY id`)
}

func (s *Store) readWebhooks(ctx context.Context, withSecrets bool, where string, args ...any) ([]Webhook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, url, events, secret_enc, enabled, created_at, last_success_at,
		last_failure_at, last_error, failed, (SELECT COUNT(*) FROM webhook_deliveries d WHERE d.webhook_id = webhooks.id)
		FROM webhooks `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var w Webhook
		var evs, enc string
		var enabled, created int64
		var ok, failed sql.NullInt64
		if err := rows.Scan(&w.ID, &w.URL, &evs, &enc, &enabled, &created, &ok, &failed, &w.LastError, &w.GaveUp, &w.Pending); err != nil {
			return nil, err
		}
		w.Events, w.Enabled, w.CreatedAt = strings.Split(evs, ","), enabled != 0, time.Unix(created, 0).UTC()
		w.LastSuccess, w.LastFailure = msTime(ok), msTime(failed)
		if withSecrets {
			if w.Secret, err = s.decrypt(enc); err != nil {
				return nil, err
			}
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Webhook returns one webhook, with its secret when withSecret is true.
func (s *Store) Webhook(ctx context.Context, id int64, withSecret bool) (Webhook, error) {
	list, err := s.readWebhooks(ctx, withSecret, `WHERE id = ?`, id)
	if err != nil {
		return Webhook{}, err
	}
	if len(list) == 0 {
		return Webhook{}, ErrNotFound
	}
	return list[0], nil
}

// SetWebhookEnabled turns a webhook on or off. Turned off, it drops the
// events waiting for it.
func (s *Store) SetWebhookEnabled(ctx context.Context, id int64, enabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, `UPDATE webhooks SET enabled = ? WHERE id = ?`, boolInt(enabled), id)); err != nil {
		return err
	}
	if !enabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE webhook_id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MaxWebhookBacklog is how many events may wait for one webhook. Past it,
// the oldest are given up, so a receiver that is gone for good cannot
// fill the disk.
const MaxWebhookBacklog = 10000

// WebhookDelivery is an event waiting to be sent to a webhook.
type WebhookDelivery struct {
	ID        int64
	WebhookID int64
	EventID   string
	EventType string
	Body      []byte
	Created   time.Time
	Attempts  int
	Next      time.Time
}

// QueueWebhookDeliveries saves an event for each of the webhooks, to be
// sent in order by DeliverWebhooks' workers.
func (s *Store) QueueWebhookDeliveries(ctx context.Context, hooks []int64, eventID, eventType string, body []byte, at time.Time) error {
	if len(hooks) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ms := at.UTC().UnixMilli()
	for _, id := range hooks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, body, created_at, next_at)
			VALUES (?, ?, ?, ?, ?, ?)`, id, eventID, eventType, body, ms, ms); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE webhook_id = ? AND id <= (
			SELECT id FROM webhook_deliveries WHERE webhook_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, id, id, MaxWebhookBacklog)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET failed = failed + ?, last_failure_at = ?,
				last_error = 'too many events were waiting; the oldest were dropped' WHERE id = ?`, n, ms, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// NextWebhookDelivery returns the oldest event waiting for a webhook, if
// there is one.
func (s *Store) NextWebhookDelivery(ctx context.Context, hookID int64) (WebhookDelivery, bool, error) {
	var d WebhookDelivery
	var created, next int64
	err := s.db.QueryRowContext(ctx, `SELECT id, webhook_id, event_id, event_type, body, created_at, attempts, next_at
		FROM webhook_deliveries WHERE webhook_id = ? ORDER BY id LIMIT 1`, hookID).
		Scan(&d.ID, &d.WebhookID, &d.EventID, &d.EventType, &d.Body, &created, &d.Attempts, &next)
	if errors.Is(err, sql.ErrNoRows) {
		return WebhookDelivery{}, false, nil
	}
	if err != nil {
		return WebhookDelivery{}, false, err
	}
	d.Created, d.Next = time.UnixMilli(created).UTC(), time.UnixMilli(next).UTC()
	return d, true, nil
}

// WebhooksWithDeliveries lists the webhooks that have events waiting.
func (s *Store) WebhooksWithDeliveries(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT webhook_id FROM webhook_deliveries ORDER BY webhook_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// WebhookDelivered notes that a waiting event reached its receiver.
func (s *Store) WebhookDelivered(ctx context.Context, d WebhookDelivery, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE id = ?`, d.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET last_success_at = ? WHERE id = ?`, at.UTC().UnixMilli(), d.WebhookID); err != nil {
		return err
	}
	return tx.Commit()
}

// WebhookDeliveryFailed notes a failed attempt. With giveUp the event is
// dropped and counted as failed; otherwise it is tried again at next.
func (s *Store) WebhookDeliveryFailed(ctx context.Context, d WebhookDelivery, reason string, at, next time.Time, giveUp bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if giveUp {
		_, err = tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE id = ?`, d.ID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE webhook_deliveries SET attempts = attempts + 1, next_at = ? WHERE id = ?`,
			next.UTC().UnixMilli(), d.ID)
	}
	if err != nil {
		return err
	}
	if len(reason) > 300 {
		reason = reason[:300]
	}
	if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET last_failure_at = ?, last_error = ?, failed = failed + ? WHERE id = ?`,
		at.UTC().UnixMilli(), reason, boolInt(giveUp), d.WebhookID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteWebhook removes a webhook.
func (s *Store) DeleteWebhook(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// msTime reads a nullable UnixMilli column.
func msTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}
