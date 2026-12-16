package accessctl

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Store is what the manager reads and writes.
type Store interface {
	ConnectedAccessSystems(ctx context.Context) ([]store.AccessSystem, error)
	SetAccessFingerprint(ctx context.Context, id int64, fingerprint string) error
	TouchAccessSystem(ctx context.Context, id int64, now time.Time) error
	// SetAccessEventCursor saves when the newest event the server
	// recorded from a system happened, so it can catch up from there
	// after a reconnect or a restart.
	SetAccessEventCursor(ctx context.Context, id int64, at time.Time) error
}

// Sink takes what connected systems report.
type Sink interface {
	// SyncDoors saves a system's door list.
	SyncDoors(ctx context.Context, sys store.AccessSystem, doors []store.SystemDoor) error
	// DoorEvent records an event at one of a system's doors.
	DoorEvent(ctx context.Context, systemID int64, e Event)
}

// ConnectionSink is a Sink that is also told when the server connects to
// a system and when it loses it, for the site logs. It hears of each
// change once: of a first try that fails, then of each connection and
// each loss of one, not of every retry while a system stays away.
type ConnectionSink interface {
	Connected(sys store.AccessSystem, info string)
	Disconnected(sys store.AccessSystem, err error)
}

// Status is how a connected system is doing.
type Status struct {
	Connected bool      `json:"connected"`
	Since     time.Time `json:"since,omitzero"`
	Error     string    `json:"error,omitempty"`
	// Info describes the system, such as its model and firmware.
	Info string `json:"info,omitempty"`
	// LastEvent is when the system last reported a door event since the
	// server started.
	LastEvent time.Time `json:"last_event_at,omitzero"`
}

// ErrNotConnected means the server is not connected to the system now.
var ErrNotConnected = errors.New("the server is not connected to this access system now; see its status under Access systems")

// reconnectAfter is how long the server waits before it tries a system
// again, at first; it waits twice as long after each failure, up to two
// minutes.
var reconnectAfter = 5 * time.Second

// doorRefresh is how often the server asks a system for its doors again.
const doorRefresh = 10 * time.Minute

// Manager keeps the server connected to every enabled connected system,
// and reconnects when one changes.
type Manager struct {
	Store Store
	Sink  Sink
	Log   *slog.Logger
	// New makes connectors; nil uses accessctl.New. Tests replace it.
	New func(store.AccessSystem) (Connector, *Pin, error)

	mu      sync.Mutex
	ctx     context.Context
	cancel  map[int64]context.CancelFunc
	configs map[int64]store.AccessSystem
	status  map[int64]*Status
	conns   map[int64]Connector
}

func (m *Manager) newConnector(sys store.AccessSystem) (Connector, *Pin, error) {
	if m.New != nil {
		return m.New(sys)
	}
	return New(sys)
}

// Start connects to the systems until ctx ends.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.cancel = map[int64]context.CancelFunc{}
	m.configs = map[int64]store.AccessSystem{}
	m.status = map[int64]*Status{}
	m.conns = map[int64]Connector{}
	m.mu.Unlock()
	m.Reload()
}

// Reload connects, disconnects and reconnects to match the store.
func (m *Manager) Reload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return
	}
	list, err := m.Store.ConnectedAccessSystems(m.ctx)
	if err != nil {
		m.Log.Warn("access systems: cannot load", "err", err)
		return
	}
	want := map[int64]store.AccessSystem{}
	for _, a := range list {
		if !a.Disabled {
			want[a.ID] = a
		}
	}
	for id, stop := range m.cancel {
		if w, ok := want[id]; !ok || !sameSystem(w, m.configs[id]) {
			stop()
			delete(m.cancel, id)
			delete(m.configs, id)
			delete(m.status, id)
			delete(m.conns, id)
		}
	}
	for id, a := range want {
		if _, running := m.cancel[id]; running {
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		m.cancel[id], m.configs[id], m.status[id] = cancel, a, &Status{}
		go m.run(ctx, a)
	}
}

// sameSystem reports whether two configurations connect the same way. A
// pin learned while connected is no reason to reconnect.
func sameSystem(a, b store.AccessSystem) bool {
	return a.Name == b.Name && a.Kind == b.Kind && a.Address == b.Address && a.Username == b.Username &&
		a.Password == b.Password && a.ClientID == b.ClientID && (b.Fingerprint == "" || a.Fingerprint == b.Fingerprint)
}

// Status reports every connected system, by id.
func (m *Manager) Status() map[int64]Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]Status, len(m.status))
	for id, s := range m.status {
		out[id] = *s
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

// Open asks a connected system to open one of its doors.
func (m *Manager) Open(ctx context.Context, systemID int64, door string) error {
	m.mu.Lock()
	c := m.conns[systemID]
	st := m.status[systemID]
	connected := st != nil && st.Connected
	m.mu.Unlock()
	if c == nil || !connected {
		return ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return c.Open(ctx, door)
}

// Test connects to a system once, without saving anything, and returns
// what it is and its doors.
func (m *Manager) Test(ctx context.Context, sys store.AccessSystem) (string, []store.SystemDoor, error) {
	c, _, err := m.newConnector(sys)
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	info, err := c.Info(ctx)
	if err != nil {
		return "", nil, err
	}
	doors, err := c.Doors(ctx)
	return info, doors, err
}

func (m *Manager) run(ctx context.Context, sys store.AccessSystem) {
	log := m.Log.With("access_system", sys.ID, "name", sys.Name, "kind", sys.Kind)
	backoff := reconnectAfter
	// cursor is when the newest recorded event happened; each new session
	// catches up on what happened after it.
	cursor := sys.EventCursor
	first := true
	for ctx.Err() == nil {
		start := time.Now()
		err := m.session(ctx, sys, &cursor, log)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the connection ended")
		}
		was := false
		m.setStatus(sys.ID, func(s *Status) { was, s.Connected, s.Error = s.Connected, false, err.Error() })
		if cs, ok := m.Sink.(ConnectionSink); ok && (was || first) {
			cs.Disconnected(sys, err)
		}
		first = false
		m.mu.Lock()
		delete(m.conns, sys.ID)
		m.mu.Unlock()
		log.Warn("access system: disconnected", "err", err)
		if time.Since(start) > 2*time.Minute {
			backoff = reconnectAfter
		}
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, 2*time.Minute)
	}
}

// session connects once and follows the system until the connection fails.
func (m *Manager) session(ctx context.Context, sys store.AccessSystem, cursor *time.Time, log *slog.Logger) error {
	c, pin, err := m.newConnector(sys)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	info, err := c.Info(callCtx)
	cancel()
	if err != nil {
		return err
	}
	if seen := pin.Seen(); seen != "" && sys.Fingerprint == "" {
		if err := m.Store.SetAccessFingerprint(ctx, sys.ID, seen); err != nil {
			log.Warn("access system: cannot save certificate", "err", err)
		}
	}
	syncDoors := func() error {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		doors, err := c.Doors(callCtx)
		if err != nil {
			return err
		}
		return m.Sink.SyncDoors(ctx, sys, doors)
	}
	if err := syncDoors(); err != nil {
		return err
	}
	_ = m.Store.TouchAccessSystem(ctx, sys.ID, time.Now())
	m.mu.Lock()
	m.conns[sys.ID] = c
	m.mu.Unlock()
	m.setStatus(sys.ID, func(s *Status) {
		s.Connected, s.Since, s.Error, s.Info = true, time.Now().UTC(), "", info
	})
	log.Info("access system: connected", "info", info)
	if cs, ok := m.Sink.(ConnectionSink); ok {
		cs.Connected(sys, info)
	}

	evCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	m.mu.Lock()
	since := *cursor
	m.mu.Unlock()
	go func() {
		done <- c.Events(evCtx, since, func(e Event) {
			now := time.Now()
			_ = m.Store.TouchAccessSystem(ctx, sys.ID, now)
			m.setStatus(sys.ID, func(s *Status) { s.LastEvent = now.UTC() })
			m.Sink.DoorEvent(ctx, sys.ID, e)
			m.mu.Lock()
			newer := e.At.After(*cursor)
			if newer {
				*cursor = e.At
			}
			m.mu.Unlock()
			if newer {
				if err := m.Store.SetAccessEventCursor(ctx, sys.ID, e.At); err != nil {
					log.Warn("access system: cannot save where its events got to", "err", err)
				}
			}
		})
	}()
	tick := time.NewTicker(doorRefresh)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case <-tick.C:
			if err := syncDoors(); err != nil {
				return err
			}
			_ = m.Store.TouchAccessSystem(ctx, sys.ID, time.Now())
		}
	}
}
