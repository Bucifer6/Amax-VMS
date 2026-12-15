package integrations

import (
	"context"
	"errors"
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
