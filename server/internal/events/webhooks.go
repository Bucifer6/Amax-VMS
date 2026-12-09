package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Sign returns the signature header value for a delivery:
// "sha256=" + hex(HMAC-SHA256(secret, timestamp + "." + body)).
// Receivers recompute it and reject old timestamps to stop replays.
func Sign(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a delivery's signature and that its timestamp is within maxAge.
func Verify(secret, signature string, timestamp int64, body []byte, maxAge time.Duration, now time.Time) bool {
	age := now.Sub(time.Unix(timestamp, 0))
	if age > maxAge || age < -maxAge {
		return false
	}
	return hmac.Equal([]byte(signature), []byte(Sign(secret, timestamp, body)))
}

// WebhookSource lists webhooks with their secrets.
type WebhookSource interface {
	Webhooks(ctx context.Context, withSecrets bool) ([]store.Webhook, error)
}

// Dispatcher sends events from a bus to matching webhooks.
type Dispatcher struct {
	Source WebhookSource
	Log    *slog.Logger
	HTTP   *http.Client
	// Backoff between attempts; three attempts are made in total.
	Backoff []time.Duration
	now     func() time.Time
}

// Run delivers events until ctx ends.
func (d *Dispatcher) Run(ctx context.Context, bus *Bus) {
	ch, stop := bus.Subscribe(256)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			d.Dispatch(ctx, e)
		}
	}
}

// Dispatch sends one event to every enabled webhook that wants it. Each
// webhook is delivered to in its own goroutine so a slow one doesn't hold up others.
func (d *Dispatcher) Dispatch(ctx context.Context, e Event) {
	hooks, err := d.Source.Webhooks(ctx, true)
	if err != nil {
		d.Log.Error("cannot load webhooks", "err", err)
		return
	}
	body, _ := json.Marshal(e)
	for _, h := range hooks {
		if !h.Enabled || !h.Matches(e.Type) {
			continue
		}
		go d.deliver(ctx, h, e, body)
	}
}

// DeliverNow sends an event to one webhook and returns the outcome, for the test button.
func (d *Dispatcher) DeliverNow(ctx context.Context, h store.Webhook, e Event) error {
	body, _ := json.Marshal(e)
	return d.post(ctx, h, e, body)
}

func (d *Dispatcher) deliver(ctx context.Context, h store.Webhook, e Event, body []byte) {
	backoff := d.Backoff
	if backoff == nil {
		backoff = []time.Duration{5 * time.Second, 30 * time.Second}
	}
	var err error
	for attempt := 0; attempt <= len(backoff); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff[attempt-1]):
			}
		}
		if err = d.post(ctx, h, e, body); err == nil {
			return
		}
	}
	d.Log.Warn("webhook delivery failed", "webhook", h.ID, "event", e.Type, "err", err)
}

func (d *Dispatcher) post(ctx context.Context, h store.Webhook, e Event, body []byte) error {
	now := time.Now
	if d.now != nil {
		now = d.now
	}
	client := d.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	ts := now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Amax-VMS-Webhook/1")
	req.Header.Set("X-AmaxVMS-Event", e.Type)
	req.Header.Set("X-AmaxVMS-Delivery", e.ID)
	req.Header.Set("X-AmaxVMS-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-AmaxVMS-Signature", Sign(h.Secret, ts, body))
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("receiver answered HTTP %d", res.StatusCode)
	}
	return nil
}
