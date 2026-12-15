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
//
// The times saved with a delivery are by the wall clock, so they still
// mean something after a restart. Where the clock may have moved, the
// dispatcher doesn't trust them alone: a delivery never waits longer
// than its own backoff, however far ahead its next try was saved, and it
// is given up after being tried for MaxAge even if by the clock it is
// not yet that old. Nor is a delivery given up for looking MaxAge old
// until its receiver has been failing for MaxAge while this server ran,
// by a clock that never jumps, and its age leaves out how far the wall
// clock has jumped ahead since the server started: a jump ahead, while
// running or while stopped, can't make it give up early.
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

	mu        sync.Mutex
	ctx       context.Context
	hooks     []store.Webhook // without secrets; nil means read them again
	workers   map[int64]chan struct{}
	clockHeld func() bool
	// started is when Run started, with its monotonic reading, and
	// startedWall the wall clock then, to tell how far it has jumped.
	started, startedWall time.Time
}

// storeRetry is how long a worker waits before trying the database
// again after an error.
var storeRetry = 5 * time.Second

// storeRetryMax is the longest it waits when the error persists.
const storeRetryMax = 5 * time.Minute

// SetClockHeld gives the dispatcher a way to tell that the server's clock
// has jumped ahead and nobody has said the new time is right (as
// media.Manager.RetentionPaused does). While held reports true, a
// delivery that looks older than MaxAge only by the clock is not given
// up; it still is after being tried for MaxAge.
func (d *Dispatcher) SetClockHeld(held func() bool) {
	d.mu.Lock()
	d.clockHeld = held
	d.mu.Unlock()
}

func (d *Dispatcher) heldByClock() bool {
	d.mu.Lock()
	held := d.clockHeld
	d.mu.Unlock()
	return held != nil && held()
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
	d.started, d.startedWall = time.Now(), d.clock().Round(0)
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
	// After a database error the worker waits and tries again, longer
	// each time while the error lasts.
	retry := storeRetry
	// failing is when the receiver started failing, by the monotonic
	// clock; zero while it takes deliveries.
	var failing time.Time
	failed := func(what string, err error) bool {
		if ctx.Err() != nil {
			return false
		}
		d.Log.Error("webhooks: cannot "+what+"; trying again", "webhook", id, "in", retry, "err", err)
		ok := wait(ctx, retry)
		retry = min(2*retry, storeRetryMax)
		return ok
	}
	for ctx.Err() == nil {
		del, ok, err := d.Source.NextWebhookDelivery(ctx, id)
		if err != nil {
			if !failed("read the next delivery", err) {
				return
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
		// A delivery waits until its next try, but never longer than the
		// backoff asked for when it last failed (none if it hasn't been
		// tried): one saved while the clock was ahead would otherwise
		// hold up every later event for the webhook once the clock is
		// set right, even across a restart.
		limit := time.Duration(0)
		if del.Attempts > 0 {
			limit = d.backoff(del.Attempts - 1)
		}
		if !wait(ctx, min(del.Next.Sub(d.clock()), limit)) {
			return
		}
		h, err := d.Source.Webhook(ctx, id, true)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !h.Enabled) {
			// A webhook removed or turned off drops what waited for it.
			quit()
			return
		}
		if err != nil {
			if !failed("load the webhook", err) {
				return
			}
			continue
		}
		retry = storeRetry
		err = d.post(ctx, h, del.EventType, del.EventID, del.Body)
		if ctx.Err() != nil {
			return
		}
		now := d.clock()
		if err == nil {
			failing = time.Time{}
			if err := d.Source.WebhookDelivered(ctx, del, now); err != nil {
				d.Log.Error("webhooks: cannot save a delivery", "webhook", id, "err", err)
			}
			continue
		}
		if failing.IsZero() && !final(err) {
			failing = time.Now()
		}
		// Given up once it is MaxAge old, leaving out jumps of the clock,
		// if the receiver has been failing for MaxAge while this server
		// ran (then the rest of a long backlog goes quickly, one try
		// each), and in any case once it has been tried for MaxAge (by
		// its backoffs, which don't go by the clock).
		stale := now.Sub(del.Created)-d.jumped() >= d.maxAge() && !failing.IsZero() && time.Since(failing) >= d.maxAge() && !d.heldByClock()
		giveUp := stale || d.tried(del.Attempts+1) >= d.maxAge()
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
			if !failed("save a failed delivery", err) {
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

// tried is how long a delivery has been tried for after attempts tries:
// the waits after all but the last.
func (d *Dispatcher) tried(attempts int) time.Duration {
	var sum time.Duration
	for i := range attempts - 1 {
		if sum += d.backoff(i); sum >= d.maxAge() {
			break
		}
	}
	return sum
}

func (d *Dispatcher) maxAge() time.Duration {
	if d.MaxAge > 0 {
		return d.MaxAge
	}
	return 24 * time.Hour
}

// jumped is how far the wall clock has jumped ahead, in all, since Run
// started: how much more it has moved than the time that passed. A jump
// back counts against a jump ahead, as clockWatch in media counts them.
func (d *Dispatcher) jumped() time.Duration {
	d.mu.Lock()
	started, wall := d.started, d.startedWall
	d.mu.Unlock()
	if started.IsZero() {
		return 0
	}
	return max(d.clock().Round(0).Sub(wall)-time.Since(started), 0)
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
