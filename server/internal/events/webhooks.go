package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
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

// WebhookStore lists webhooks and keeps the events waiting for them, so
// deliveries survive an outage of the receiver and a restart.
type WebhookStore interface {
	Webhooks(ctx context.Context, withSecrets bool) ([]store.Webhook, error)
	Webhook(ctx context.Context, id int64, withSecret bool) (store.Webhook, error)
	QueueWebhookDeliveries(ctx context.Context, hooks []int64, eventID, eventType string, body []byte, at time.Time) error
	NextWebhookDelivery(ctx context.Context, hookID int64) (store.WebhookDelivery, bool, error)
	WebhooksWithDeliveries(ctx context.Context) ([]int64, error)
	WebhookDelivered(ctx context.Context, d store.WebhookDelivery, at time.Time) error
	WebhookDeliveryFailed(ctx context.Context, d store.WebhookDelivery, reason string, at, next time.Time, giveUp bool) error
}

// Dispatcher sends events from a bus to matching webhooks. Each event is
// saved for each webhook that wants it, then one worker per webhook sends
// them in order, trying again with growing waits for up to a day.
type Dispatcher struct {
	Source WebhookStore
	Log    *slog.Logger
	HTTP   *http.Client
	// Backoff lists the waits between attempts at one delivery; the last
	// one repeats until the delivery is MaxAge old. nil means 5 s, 30 s,
	// 2 min, 10 min, 30 min, then every hour.
	Backoff []time.Duration
	// MaxAge is how long a delivery is tried before it is given up; 0
	// means a day.
	MaxAge time.Duration
	now    func() time.Time

	mu      sync.Mutex
	ctx     context.Context
	hooks   []store.Webhook // without secrets; nil means read them again
	workers map[int64]chan struct{}
}

var defaultBackoff = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour}

// Run delivers events until ctx ends, starting with those that were
// waiting when the server stopped.
func (d *Dispatcher) Run(ctx context.Context, bus *Bus) {
	ch, stop := bus.SubscribeQueue("webhooks", 10000)
	defer stop()
	d.mu.Lock()
	d.ctx = ctx
	d.workers = map[int64]chan struct{}{}
	d.mu.Unlock()
	if ids, err := d.Source.WebhooksWithDeliveries(ctx); err != nil {
		d.Log.Error("webhooks: cannot read waiting deliveries", "err", err)
	} else {
		for _, id := range ids {
			d.wake(id)
		}
	}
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

// Changed tells the dispatcher that webhooks were added, changed or
// removed.
func (d *Dispatcher) Changed() {
	d.mu.Lock()
	d.hooks = nil
	d.mu.Unlock()
}

func (d *Dispatcher) list(ctx context.Context) ([]store.Webhook, error) {
	d.mu.Lock()
	hooks := d.hooks
	d.mu.Unlock()
	if hooks != nil {
		return hooks, nil
	}
	hooks, err := d.Source.Webhooks(ctx, false)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.hooks = hooks
	d.mu.Unlock()
	return hooks, nil
}

// Dispatch saves one event for every enabled webhook that wants it and
// wakes their workers.
func (d *Dispatcher) Dispatch(ctx context.Context, e Event) {
	hooks, err := d.list(ctx)
	if err != nil {
		d.Log.Error("webhooks: cannot load webhooks", "err", err)
		return
	}
	var ids []int64
	for _, h := range hooks {
		if h.Enabled && h.Matches(e.Type) {
			ids = append(ids, h.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	body, _ := json.Marshal(e)
	if err := d.Source.QueueWebhookDeliveries(ctx, ids, e.ID, e.Type, body, d.clock()); err != nil {
		d.Log.Error("webhooks: cannot save an event to send", "event", e.Type, "err", err)
		return
	}
	for _, id := range ids {
		d.wake(id)
	}
}

// wake starts a webhook's worker, or tells the running one there is more.
func (d *Dispatcher) wake(id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx == nil {
		return // not running: the deliveries wait for Run
	}
	if w, ok := d.workers[id]; ok {
		select {
		case w <- struct{}{}:
		default:
		}
		return
	}
	w := make(chan struct{}, 1)
	d.workers[id] = w
	go d.work(d.ctx, id, w)
}

// work sends a webhook's waiting events, oldest first, until none are left.
func (d *Dispatcher) work(ctx context.Context, id int64, wake chan struct{}) {
	quit := func() {
		d.mu.Lock()
		delete(d.workers, id)
		d.mu.Unlock()
	}
	for ctx.Err() == nil {
		del, ok, err := d.Source.NextWebhookDelivery(ctx, id)
		if err != nil {
			if ctx.Err() == nil {
				d.Log.Error("webhooks: cannot read the next delivery", "webhook", id, "err", err)
				if !wait(ctx, 5*time.Second) {
					return
				}
			}
			continue
		}
		if !ok {
			// Stop, unless an event was saved since the check.
			d.mu.Lock()
			select {
			case <-wake:
				d.mu.Unlock()
				continue
			default:
				delete(d.workers, id)
				d.mu.Unlock()
				return
			}
		}
		if !wait(ctx, del.Next.Sub(d.clock())) {
			return
		}
		h, err := d.Source.Webhook(ctx, id, true)
		if err != nil || !h.Enabled {
			// A webhook removed or turned off drops what waited for it.
			if err != nil && !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
				d.Log.Error("webhooks: cannot load webhook", "webhook", id, "err", err)
			}
			quit()
			return
		}
		err = d.post(ctx, h, del.EventType, del.EventID, del.Body)
		if ctx.Err() != nil {
			return
		}
		now := d.clock()
		if err == nil {
			if err := d.Source.WebhookDelivered(ctx, del, now); err != nil {
				d.Log.Error("webhooks: cannot save a delivery", "webhook", id, "err", err)
			}
			continue
		}
		giveUp := now.Sub(del.Created) >= d.maxAge()
		switch {
		case final(err):
			// Sending it again would fail the same way, and hold up every
			// later event for the webhook meanwhile.
			giveUp = true
			d.Log.Warn("webhooks: the receiver refused a delivery, so it is not sent again", "webhook", id, "event", del.EventType, "err", err)
		case giveUp:
			d.Log.Warn("webhooks: gave up a delivery after retrying", "webhook", id, "event", del.EventType, "err", err)
		}
		if err := d.Source.WebhookDeliveryFailed(ctx, del, err.Error(), now, now.Add(d.backoff(del.Attempts)), giveUp); err != nil {
			d.Log.Error("webhooks: cannot save a failed delivery", "webhook", id, "err", err)
			if !wait(ctx, 5*time.Second) {
				return
			}
		}
	}
}

// statusError is a receiver's answer other than success.
type statusError struct {
	code     int
	location string // where a redirect points
}

func (e statusError) Error() string {
	if e.code >= 300 && e.code < 400 && e.location != "" {
		return fmt.Sprintf("receiver answered HTTP %d, sending it to %s; set the webhook to that address", e.code, e.location)
	}
	return fmt.Sprintf("receiver answered HTTP %d", e.code)
}

// final reports whether a failed delivery would fail again however often
// it was sent: the receiver refused it (HTTP 4xx, other than 408 Request
// Timeout, 425 Too Early and 429 Too Many Requests), pointed it elsewhere
// (3xx: redirects are not followed, as one would drop the event), or the
// server does not call its address.
func final(err error) bool {
	var s statusError
	if errors.As(err, &s) {
		switch s.code {
		case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
			return false
		}
		return s.code >= 300 && s.code < 500
	}
	return errors.Is(err, outbound.ErrRefused)
}

func (d *Dispatcher) backoff(attempts int) time.Duration {
	b := d.Backoff
	if b == nil {
		b = defaultBackoff
	}
	if len(b) == 0 {
		return 0
	}
	return b[min(attempts, len(b)-1)]
}

func (d *Dispatcher) maxAge() time.Duration {
	if d.MaxAge > 0 {
		return d.MaxAge
	}
	return 24 * time.Hour
}

func (d *Dispatcher) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// wait waits for dur, and reports false if ctx ended first.
func wait(ctx context.Context, dur time.Duration) bool {
	if dur <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(dur)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// DeliverNow sends an event to one webhook and returns the outcome, for the test button.
func (d *Dispatcher) DeliverNow(ctx context.Context, h store.Webhook, e Event) error {
	body, _ := json.Marshal(e)
	return d.post(ctx, h, e.Type, e.ID, body)
}

func (d *Dispatcher) post(ctx context.Context, h store.Webhook, eventType, eventID string, body []byte) error {
	client := d.HTTP
	if client == nil {
		client = outbound.Client(10 * time.Second)
	}
	ts := d.clock().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Amax-VMS-Webhook/1")
	req.Header.Set("X-AmaxVMS-Event", eventType)
	req.Header.Set("X-AmaxVMS-Delivery", eventID)
	req.Header.Set("X-AmaxVMS-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-AmaxVMS-Signature", Sign(h.Secret, ts, body))
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return statusError{code: res.StatusCode, location: res.Header.Get("Location")}
	}
	return nil
}
