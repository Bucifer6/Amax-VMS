// Package events carries things that happen in the system (a camera going
// offline, a camera being added) to live clients and to webhooks.
package events

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"
)

// Event types.
const (
	CameraAdded    = "camera.added"
	CameraRemoved  = "camera.removed"
	CameraChanged  = "camera.changed"
	CameraOnline   = "camera.online"
	CameraOffline  = "camera.offline"
	RecordingStart = "recording.started"
	RecordingStop  = "recording.stopped"
	WebhookTest    = "webhook.test"
	LoginFailed    = "security.login_failed"
	LoginRateLimit = "security.login_blocked"
	// MediaDown and MediaUp say the media server (MediaMTX), which carries
	// all live video and recording, stopped answering and came back.
	MediaDown = "media.down"
	MediaUp   = "media.up"
	// Resync tells a live subscriber that it missed events because it
	// fell behind (data.missed says how many), so it should read the
	// current state again, such as the list of alarms.
	Resync = "events.resync"
)

// Event is one thing that happened.
type Event struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	At       time.Time      `json:"at"`
	CameraID int64          `json:"camera_id,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
}

// New returns an event with a fresh ID and the current time.
func New(typ string, cameraID int64, data map[string]any) Event {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return Event{ID: hex.EncodeToString(b[:]), Type: typ, At: time.Now().UTC(), CameraID: cameraID, Data: data}
}

// Bus fans events out to subscribers without ever blocking the publisher.
// A live subscriber (Subscribe) that falls behind misses events, and is
// then sent a Resync event so it can catch up. Subscribers that act on
// every event, such as rules and webhooks, use SubscribeQueue, which keeps
// a long backlog instead. Missed events are counted and logged.
type Bus struct {
	// Log gets a warning when a subscriber misses events; nil uses the
	// default logger.
	Log *slog.Logger

	mu      sync.Mutex
	subs    map[chan Event]*subscriber
	queues  map[*queue]struct{}
	dropped int64
}

// subscriber is a live subscription's state.
type subscriber struct {
	missed int64 // since the last Resync it was sent
	warned time.Time
	retry  *time.Timer // while missed: tries to send the Resync
}

// warnEvery limits how often the bus logs one subscriber's missed events.
const warnEvery = time.Minute

// resyncRetry is how often the bus tries again to send a Resync to a
// subscriber that missed events, until it has room.
var resyncRetry = 500 * time.Millisecond

func (b *Bus) log() *slog.Logger {
	if b.Log != nil {
		return b.Log
	}
	return slog.Default()
}

// Publish sends e to every subscriber.
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for ch, s := range b.subs {
		// Only Publish sends, under the lock, so a channel with room takes
		// an event without blocking. The last place in each channel is
		// kept for a Resync: a subscriber that missed events hears so
		// first, once it has room for that and the new event.
		room := len(ch) < cap(ch)-1
		if room {
			b.resync(ch, s)
			ch <- e
		} else {
			s.missed++
			b.dropped++
			// Tell it as soon as it has room, without waiting for
			// another event, which on a quiet site may not come for a
			// long time.
			if s.retry == nil {
				s.retry = time.AfterFunc(resyncRetry, func() { b.retryResync(ch) })
			}
			if now.Sub(s.warned) >= warnEvery {
				s.warned = now
				b.log().Warn("events: a live subscriber fell behind and missed events; it will be told to read them again",
					"type", e.Type, "missed_total", b.dropped)
			}
		}
	}
	for q := range b.queues {
		if !q.push(e) {
			b.dropped++
			if now.Sub(q.warned) >= warnEvery {
				q.warned = now
				b.log().Warn("events: a queue is full and missed events", "queue", q.name, "limit", q.limit,
					"type", e.Type, "missed_total", b.dropped)
			}
		}
	}
}

// resync sends s a Resync if it missed events. The caller holds the lock
// and has checked ch has room.
func (b *Bus) resync(ch chan Event, s *subscriber) {
	if s.missed > 0 {
		ch <- New(Resync, 0, map[string]any{"missed": s.missed})
		s.missed = 0
	}
}

// retryResync sends a subscriber that missed events its Resync once it
// has room for that and an event, trying again until it does.
func (b *Bus) retryResync(ch chan Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.subs[ch]
	if s == nil {
		return // it stopped
	}
	if s.missed > 0 && len(ch) >= cap(ch)-1 {
		s.retry.Reset(resyncRetry)
		return
	}
	b.resync(ch, s)
	s.retry = nil
}

// Dropped reports how many deliveries to subscribers were missed since
// the bus started.
func (b *Bus) Dropped() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dropped
}

// Subscribe returns a channel of events and a function that ends the
// subscription. When the subscriber falls more than buffer events behind,
// it misses events and is sent a Resync event once it has room, within
// resyncRetry.
func (b *Bus) Subscribe(buffer int) (<-chan Event, func()) {
	// Room for a Resync event next to a full buffer.
	ch := make(chan Event, max(buffer, 1)+1)
	b.mu.Lock()
	if b.subs == nil {
		b.subs = map[chan Event]*subscriber{}
	}
	b.subs[ch] = &subscriber{}
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			if s := b.subs[ch]; s != nil && s.retry != nil {
				s.retry.Stop()
			}
			delete(b.subs, ch)
			b.mu.Unlock()
			close(ch)
		})
	}
}

// SubscribeQueue returns a channel that gets every event, in order, and a
// function that ends the subscription. Events wait in a queue while the
// subscriber is busy; only when limit events are waiting are new ones
// missed (and logged). name says who is subscribing, for the log.
func (b *Bus) SubscribeQueue(name string, limit int) (<-chan Event, func()) {
	q := &queue{name: name, limit: max(limit, 1), wake: make(chan struct{}, 1), done: make(chan struct{})}
	out := make(chan Event)
	b.mu.Lock()
	if b.queues == nil {
		b.queues = map[*queue]struct{}{}
	}
	b.queues[q] = struct{}{}
	b.mu.Unlock()
	go q.pump(out)
	var once sync.Once
	return out, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.queues, q)
			b.mu.Unlock()
			close(q.done)
		})
	}
}

// queue holds events for a SubscribeQueue subscriber.
type queue struct {
	name   string
	limit  int
	warned time.Time // guarded by the bus's lock

	mu     sync.Mutex
	events []Event
	wake   chan struct{}
	done   chan struct{}
}

func (q *queue) push(e Event) bool {
	q.mu.Lock()
	if len(q.events) >= q.limit {
		q.mu.Unlock()
		return false
	}
	q.events = append(q.events, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

// pump hands queued events to out until the subscription ends, then
// closes out.
func (q *queue) pump(out chan<- Event) {
	defer close(out)
	for {
		q.mu.Lock()
		var e Event
		have := len(q.events) > 0
		if have {
			e = q.events[0]
			q.events[0] = Event{}
			q.events = q.events[1:]
		}
		q.mu.Unlock()
		if !have {
			select {
			case <-q.done:
				return
			case <-q.wake:
			}
			continue
		}
		select {
		case <-q.done:
			return
		case out <- e:
		}
	}
}
