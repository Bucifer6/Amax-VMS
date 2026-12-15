package integrations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// When the database refused a point or alarm a panel or broker sent, only
// a log line said so (QUAL-5). The integration's status now says so until
// a save works again, for System health to show.
func TestSaveFailuresShowInStatus(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	next := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.WriteString(c, "FIRE L1 D012 Kitchen\r\n")
		<-next
		io.WriteString(c, "RESET\r\n")
		time.Sleep(5 * time.Second)
	}()
	var calls atomic.Int32
	sink := func(context.Context, int64, Update) error {
		if calls.Add(1) == 1 {
			return errors.New("database is locked")
		}
		return nil
	}
	fs := &fakeStore{list: []store.Integration{{ID: 1, Type: store.IntegrationSerial, Name: "Panel", Enabled: true,
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Patterns: FirePanelPatterns, Kind: "smoke"}}}}
	m := &Manager{Store: fs, Sink: sink, Log: slog.New(slog.DiscardHandler)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	waitStatus := func(what string, ok func(Status) bool) Status {
		t.Helper()
		for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(10 * time.Millisecond) {
			if st := m.Status()[1]; ok(st) {
				return st
			}
		}
		t.Fatalf("%s: status %+v", what, m.Status()[1])
		return Status{}
	}
	st := waitStatus("after a refused save", func(st Status) bool { return st.SaveError != "" })
	if st.SaveError != "database is locked" || time.Since(st.SaveFailingSince) > time.Minute || !st.Connected {
		t.Errorf("after a refused save: %+v", st)
	}
	close(next)
	waitStatus("after a save that works", func(st Status) bool { return calls.Load() >= 2 && st.SaveError == "" && st.SaveFailingSince.IsZero() })
}

// A message that could never be saved, such as one on a topic too long to
// be a point's key, is acknowledged and skipped: the broker doesn't send
// it again and nothing is wrong with saving. It must not show as saving
// having failed, which System health raises as critical and blames on the
// server's disk, nor clear a real save failure.
func TestMessagesThatCanNeverBeSavedAreNotSaveFailures(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	acks := make(chan bool, 4)
	go redeliverBroker(ln, "site/fire/1", acks)
	in := store.Integration{ID: 3, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true, Created: time.UnixMilli(1700000000000),
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Topics: []string{"site/fire/+"}}}
	sink := func(context.Context, int64, Update) error {
		return fmt.Errorf("%w: a point key must be 1 to 100 characters", store.ErrBadIntegration)
	}
	m := &Manager{Store: &fakeStore{list: []store.Integration{in}}, Sink: sink, Log: slog.New(slog.DiscardHandler), InstallID: "a1b2c3d4e5f6a7b8"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	select {
	case acked := <-acks:
		if !acked {
			t.Fatal("a message that can never be saved was not acknowledged")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the broker heard nothing")
	}
	if st := m.Status()[3]; st.SaveError != "" || !st.SaveFailingSince.IsZero() {
		t.Errorf("a message skipped for its topic shows as a failed save: %+v", st)
	}

	// Nor does it clear a save that really failed.
	since := time.Now().Add(-time.Hour).UTC()
	m.setStatus(3, func(s *Status) { s.SaveError, s.SaveFailingSince = "disk I/O error", since })
	m.recordSave(3, fmt.Errorf("%w: a point key must be 1 to 100 characters", store.ErrBadIntegration))
	if st := m.Status()[3]; st.SaveError != "disk I/O error" || !st.SaveFailingSince.Equal(since) {
		t.Errorf("a message skipped for its topic changed a real save failure: %+v", st)
	}
}
