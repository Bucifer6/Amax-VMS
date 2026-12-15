package accessctl

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeStore is the manager's store for one system.
type fakeStore struct {
	mu     sync.Mutex
	sys    store.AccessSystem
	cursor time.Time
}

func (f *fakeStore) ConnectedAccessSystems(context.Context) ([]store.AccessSystem, error) {
	return []store.AccessSystem{f.sys}, nil
}
func (f *fakeStore) SetAccessFingerprint(context.Context, int64, string) error { return nil }
func (f *fakeStore) TouchAccessSystem(context.Context, int64, time.Time) error { return nil }
func (f *fakeStore) SetAccessEventCursor(_ context.Context, _ int64, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = at
	return nil
}

// fakeSink records door events.
type fakeSink struct {
	mu     sync.Mutex
	events []Event
}

func (f *fakeSink) SyncDoors(context.Context, store.AccessSystem, []store.SystemDoor) error {
	return nil
}
func (f *fakeSink) DoorEvent(_ context.Context, _ int64, e Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
}

// cursorConn reports one event and remembers where it was asked to
// catch up from.
type cursorConn struct {
	since chan time.Time
	at    time.Time
}

func (c *cursorConn) Info(context.Context) (string, error)              { return "test", nil }
func (c *cursorConn) Doors(context.Context) ([]store.SystemDoor, error) { return nil, nil }
func (c *cursorConn) Open(context.Context, string) error                { return nil }
func (c *cursorConn) Events(ctx context.Context, since time.Time, emit func(Event)) error {
	c.since <- since
	emit(Event{Door: "1", Kind: store.DoorForced, At: c.at})
	<-ctx.Done()
	return nil
}

// TestManagerCatchesUpFromCursor checks that a connection starts from the
// saved point its events got to, and saves the newest event it records.
func TestManagerCatchesUpFromCursor(t *testing.T) {
	saved := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	st := &fakeStore{sys: store.AccessSystem{ID: 4, Name: "Gate", Kind: store.Access2N, EventCursor: saved}}
	sink := &fakeSink{}
	conn := &cursorConn{since: make(chan time.Time, 1), at: saved.Add(time.Minute)}
	m := &Manager{Store: st, Sink: sink, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		New: func(store.AccessSystem) (Connector, *Pin, error) { return conn, &Pin{}, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	select {
	case since := <-conn.since:
		if !since.Equal(saved) {
			t.Errorf("caught up from %v, want %v", since, saved)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never asked for events")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		got := st.cursor
		st.mu.Unlock()
		if got.Equal(conn.at) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("cursor not saved after the event")
}
