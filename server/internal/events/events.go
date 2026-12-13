// Package events carries things that happen in the system (a camera going
// offline, a camera being added) to live clients and to webhooks.
package events

import (
	"crypto/rand"
	"encoding/hex"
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

// Bus fans events out to subscribers. A slow subscriber misses events
// rather than blocking the rest of the system.
type Bus struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

// Publish sends e to every subscriber that has room for it.
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Subscribe returns a channel of events and a function that ends the subscription.
func (b *Bus) Subscribe(buffer int) (<-chan Event, func()) {
	ch := make(chan Event, buffer)
	b.mu.Lock()
	if b.subs == nil {
		b.subs = map[chan Event]struct{}{}
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			b.mu.Unlock()
			close(ch)
		})
	}
}
