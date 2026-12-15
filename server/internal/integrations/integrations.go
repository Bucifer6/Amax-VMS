// Package integrations links the server to other systems that report
// points: fire and intruder panels through their printer port and an IP
// serial converter, MQTT brokers, and anything that can call the API.
package integrations

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Update is a change an integration reports.
type Update struct {
	// Key names the point; empty with Reset.
	Key   string
	State string
	Kind  string
	Text  string
	// Reset puts every point of the integration back to normal.
	Reset bool
	At    time.Time
	// Again says the source sent it again because an earlier try may not
	// have been recorded in full (an MQTT message the broker sends again,
	// unacknowledged). The point's alarms are then brought in line with
	// its state even if the state is unchanged.
	Again bool
}

// Sink records updates: it saves the point, tells clients and raises
// alarms. It returns an error if the update wasn't recorded in full, so
// a source that can send it again (MQTT, QoS 1) does.
type Sink func(ctx context.Context, integrationID int64, u Update) error

// Store is what the manager reads and writes.
type Store interface {
	Integrations(ctx context.Context, withSecrets bool) ([]store.Integration, error)
	// TouchIntegration saves when an integration last sent something.
	TouchIntegration(ctx context.Context, id int64, at time.Time) error
}

// Status is how a running integration is doing.
type Status struct {
	Connected bool      `json:"connected"`
	Since     time.Time `json:"since,omitzero"`
	Error     string    `json:"error,omitempty"`
	// Lines are the last lines a serial panel sent, newest last, to help
	// write patterns.
	Lines []string `json:"lines,omitempty"`
	// LastMessage is when it last sent anything since the server started:
	// any line from a panel, matched or not, or any MQTT message on its
	// topics (the broker's own keep-alive answers don't count).
	LastMessage time.Time `json:"last_message_at,omitzero"`
	// SaveError is why the server could not save the last point or alarm
	// change it sent, such as the database refusing it, and
	// SaveFailingSince when saving began to fail. Both clear when a save
	// works again.
	SaveError        string    `json:"save_error,omitempty"`
	SaveFailingSince time.Time `json:"save_failing_since,omitzero"`
}

// touchEvery is how often a busy integration's last message time is
// saved; the live status has the exact time.
const touchEvery = time.Minute

// Manager runs the enabled integrations and restarts them when they change.
type Manager struct {
	Store Store
	Sink  Sink
	// Bus, if set, is what MQTT integrations with a publish prefix send.
	Bus *events.Bus
	Log *slog.Logger
	// InstallID tells this server's MQTT sessions from those of another
	// server with the same settings, such as one restored from a backup
	// of it (see store.InstallID).
	InstallID string

	mu      sync.Mutex
	ctx     context.Context
	cancel  map[int64]context.CancelFunc
	configs map[int64]store.Integration
	// done closes when an integration's run has ended.
	done   map[int64]chan struct{}
	status map[int64]*Status
	out    map[int64]chan outMsg
	// saved is when each integration's last message time was last saved.
	saved map[int64]time.Time
}

// outMsg is a message for an MQTT integration to publish.
type outMsg struct {
	topic   string
	payload []byte
	done    chan error
}

// ErrNotConnected is returned when an integration is not running or not
// connected.
var ErrNotConnected = errors.New("the integration is not connected")

// Publish sends payload to topic on the broker of MQTT integration id.
func (m *Manager) Publish(ctx context.Context, id int64, topic string, payload []byte) error {
	m.mu.Lock()
	ch := m.out[id]
	st := m.status[id]
	connected := st != nil && st.Connected
	m.mu.Unlock()
	if ch == nil || !connected {
		return ErrNotConnected
	}
	msg := outMsg{topic: topic, payload: payload, done: make(chan error, 1)}
	select {
	case ch <- msg:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-msg.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Start runs the integrations until ctx ends.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.cancel = map[int64]context.CancelFunc{}
	m.configs = map[int64]store.Integration{}
	m.done = map[int64]chan struct{}{}
	m.status = map[int64]*Status{}
	m.out = map[int64]chan outMsg{}
	m.saved = map[int64]time.Time{}
	m.mu.Unlock()
	m.Reload()
}

// Reload starts, stops and restarts integrations to match the store.
func (m *Manager) Reload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return
	}
	list, err := m.Store.Integrations(m.ctx, true)
	if err != nil {
		m.Log.Warn("integrations: cannot load", "err", err)
		return
	}
	want := map[int64]store.Integration{}
	for _, in := range list {
		if in.Enabled && in.Type != store.IntegrationHTTP {
			want[in.ID] = in
		}
	}
	for id, stop := range m.cancel {
		if w, ok := want[id]; !ok || !sameConfig(w, m.configs[id]) {
			stop()
			if old := m.configs[id]; old.Type == store.IntegrationMQTT && !m.sameSession(old, w, ok) {
				go m.forget(old, m.done[id])
			}
			delete(m.cancel, id)
			delete(m.configs, id)
			delete(m.done, id)
			delete(m.status, id)
			delete(m.out, id)
		}
	}
	for id, in := range want {
		if _, running := m.cancel[id]; running {
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		done := make(chan struct{})
		m.cancel[id], m.configs[id], m.done[id], m.status[id] = cancel, in, done, &Status{}
		out := make(chan outMsg)
		m.out[id] = out
		go func() {
			defer close(done)
			m.run(ctx, in, out)
		}()
	}
}

// sameSession reports whether the MQTT session the server kept for old
// on the broker goes on being used: by now (if on) on the same broker
// with the same client id, so the same topics.
func (m *Manager) sameSession(old, now store.Integration, on bool) bool {
	return on && now.Type == store.IntegrationMQTT && now.Config.Address == old.Config.Address &&
		mqttClientID(now, m.InstallID) == mqttClientID(old, m.InstallID)
}

// forget drops the MQTT session the server kept for an integration that
// was turned off, deleted, or changed to other topics or another broker,
// once its run (done) has ended. Otherwise the broker would keep the
// session's subscriptions and messages for good. It is done once: a
// broker that cannot be reached keeps the session until it expires it.
func (m *Manager) forget(in store.Integration, done <-chan struct{}) {
	if done != nil {
		<-done
	}
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	log := m.Log.With("integration", in.ID, "name", in.Name)
	if err := mqttForget(ctx, in.Config, mqttClientID(in, m.InstallID)); err != nil {
		if m.ctx.Err() == nil {
			log.Warn("integration: cannot drop the server's old session on the MQTT broker, so the broker keeps it until it expires it", "err", err)
		}
		return
	}
	log.Info("integration: dropped the server's old session on the MQTT broker")
}

func sameConfig(a, b store.Integration) bool {
	return a.Name == b.Name && a.Type == b.Type && a.Config.Address == b.Config.Address &&
		a.Config.TLS == b.Config.TLS && a.Config.Username == b.Config.Username &&
		a.Config.Password == b.Config.Password && slices.Equal(a.Config.Topics, b.Config.Topics) &&
		a.Config.Publish == b.Config.Publish && a.Config.Kind == b.Config.Kind &&
		slices.Equal(a.Config.Patterns, b.Config.Patterns)
}

// Status reports every running integration, by id.
func (m *Manager) Status() map[int64]Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]Status, len(m.status))
	for id, s := range m.status {
		c := *s
		c.Lines = slices.Clone(s.Lines)
		out[id] = c
	}
	return out
}

func (m *Manager) setStatus(id int64, f func(*Status)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.status[id]; s != nil {
		f(s)
	}
}

// heard records that an integration sent something, saving the time at
// most once every touchEvery.
func (m *Manager) heard(ctx context.Context, id int64) {
	now := time.Now().UTC()
	m.mu.Lock()
	if s := m.status[id]; s != nil {
		s.LastMessage = now
	}
	save := now.Sub(m.saved[id]) >= touchEvery
	if save {
		m.saved[id] = now
	}
	m.mu.Unlock()
	if save {
		if err := m.Store.TouchIntegration(ctx, id, now); err != nil && ctx.Err() == nil {
			m.Log.Warn("integrations: cannot save when it last sent something", "integration", id, "err", err)
		}
	}
}

// recordSave records whether the sink could save an integration's update, so
// that its status says when the server can't. An update that could never
// be saved, such as one whose key is too long for a point, says nothing
// of whether saving works: it is logged and skipped (an MQTT message is
// acknowledged), so it neither sets nor clears the save error.
func (m *Manager) recordSave(id int64, err error) {
	if errors.Is(err, store.ErrBadIntegration) {
		return
	}
	m.setStatus(id, func(s *Status) {
		if err == nil {
			s.SaveError, s.SaveFailingSince = "", time.Time{}
			return
		}
		if s.SaveError == "" {
			s.SaveFailingSince = time.Now().UTC()
		}
		s.SaveError = err.Error()
	})
}

func (m *Manager) connected(id int64, err error) {
	m.setStatus(id, func(s *Status) {
		if err != nil {
			s.Connected, s.Error = false, err.Error()
			return
		}
		s.Connected, s.Since, s.Error = true, time.Now().UTC(), ""
	})
}

func (m *Manager) run(ctx context.Context, in store.Integration, out chan outMsg) {
	log := m.Log.With("integration", in.ID, "name", in.Name)
	emit := func(u Update) error {
		if u.At.IsZero() {
			u.At = time.Now().UTC()
		}
		if m.Sink == nil {
			return nil
		}
		err := m.Sink(ctx, in.ID, u)
		if ctx.Err() == nil {
			m.recordSave(in.ID, err)
		}
		return err
	}
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		var err error
		switch in.Type {
		case store.IntegrationSerial:
			// A panel can't send a line again; the sink logs what it
			// couldn't record.
			err = runSerial(ctx, in, func(u Update) { _ = emit(u) }, func(line string) {
				m.heard(ctx, in.ID)
				m.setStatus(in.ID, func(s *Status) {
					s.Lines = append(s.Lines, line)
					if len(s.Lines) > 20 {
						s.Lines = s.Lines[len(s.Lines)-20:]
					}
				})
			}, func() { m.connected(in.ID, nil) })
		case store.IntegrationMQTT:
			err = runMQTT(ctx, in, m.InstallID, m.Bus, out, emit, func() { m.heard(ctx, in.ID) }, func() { m.connected(in.ID, nil) }, log)
		default:
			return
		}
		if ctx.Err() != nil {
			return
		}
		m.connected(in.ID, err)
		log.Warn("integration: disconnected", "err", err)
		if time.Since(start) > time.Minute {
			backoff = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

// StateFromText reads a state from a message: on, 1, true, active, alarm
// and fire are active; fault and trouble are faults; the rest are normal.
func StateFromText(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "1", "true", "active", "alarm", "fire", "open", "triggered", "detected":
		return store.PointActive
	case "fault", "trouble", "error":
		return store.PointFault
	}
	return store.PointNormal
}

// keyFrom builds a point key from a match's named groups: loop and device
// make "L1D12", zone makes "Z3", and point is used as written.
func keyFrom(names []string, groups []string) string {
	vals := map[string]string{}
	for i, n := range names {
		if n != "" && i < len(groups) && groups[i] != "" {
			vals[n] = strings.TrimSpace(groups[i])
		}
	}
	num := func(v string) string {
		v = strings.TrimLeft(v, "0")
		if v == "" {
			return "0"
		}
		if _, err := strconv.Atoi(v); err != nil {
			return strings.ToUpper(v)
		}
		return v
	}
	var b strings.Builder
	if v, ok := vals["panel"]; ok {
		b.WriteString("P" + num(v))
	}
	if v, ok := vals["loop"]; ok {
		b.WriteString("L" + num(v))
	}
	if v, ok := vals["device"]; ok {
		b.WriteString("D" + num(v))
	}
	if v, ok := vals["zone"]; ok && b.Len() == 0 {
		b.WriteString("Z" + num(v))
	}
	if b.Len() > 0 {
		return b.String()
	}
	if v, ok := vals["point"]; ok {
		return strings.ToUpper(strings.Join(strings.Fields(v), " "))
	}
	return ""
}
