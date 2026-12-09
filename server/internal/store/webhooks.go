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
	rows, err := s.db.QueryContext(ctx, `SELECT id, url, events, secret_enc, enabled, created_at FROM webhooks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var w Webhook
		var evs, enc string
		var enabled, created int64
		if err := rows.Scan(&w.ID, &w.URL, &evs, &enc, &enabled, &created); err != nil {
			return nil, err
		}
		w.Events, w.Enabled, w.CreatedAt = strings.Split(evs, ","), enabled != 0, time.Unix(created, 0).UTC()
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
	all, err := s.Webhooks(ctx, withSecret)
	if err != nil {
		return Webhook{}, err
	}
	for _, w := range all {
		if w.ID == id {
			return w, nil
		}
	}
	return Webhook{}, ErrNotFound
}

// SetWebhookEnabled turns a webhook on or off.
func (s *Store) SetWebhookEnabled(ctx context.Context, id int64, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE webhooks SET enabled = ? WHERE id = ?`, boolInt(enabled), id)
	return affected(res, err)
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
