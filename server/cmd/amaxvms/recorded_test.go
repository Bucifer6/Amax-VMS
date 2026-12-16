package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// When recorded video can't be served, whatever the reason (here the
// port refused with "access denied", as Windows refuses a port in a range
// it keeps), the server tries again, waiting longer each time up to its
// limit, and logs it once a minute, until it serves. It stops with the
// server.
func TestServeRecordedVideoTriesAgain(t *testing.T) {
	recordedRetry, recordedRetryMax = 10*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { recordedRetry, recordedRetryMax = 5*time.Second, time.Minute })
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refused := &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EACCES)}
	var calls []time.Time
	serve := func(ctx context.Context) error {
		calls = append(calls, time.Now())
		switch len(calls) {
		case 1, 2, 3, 4:
			return refused
		case 5:
			return nil // stopped, though the server did not
		}
		cancel() // serves until the server stops
		<-ctx.Done()
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveRecordedVideo(ctx, serve, ":9996", log)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it did not stop with the server")
	}

	if len(calls) != 6 {
		t.Fatalf("served %d times, want 6", len(calls))
	}
	for i, want := range []time.Duration{10, 20, 40, 40, 40} {
		if got := calls[i+1].Sub(calls[i]); got < want*time.Millisecond {
			t.Errorf("try %d came %v after the one before, want at least %v", i+2, got, want*time.Millisecond)
		}
	}
	if n := strings.Count(logs.String(), "recorded video can't be served"); n != 1 || !strings.Contains(logs.String(), "addr=:9996") {
		t.Errorf("logged %d times, want once a minute:\n%s", n, logs.String())
	}

	// A server stopping ends it at once, even while it waits.
	ctx, cancel = context.WithCancel(context.Background())
	calls = nil
	done = make(chan struct{})
	recordedRetry = time.Hour
	go func() {
		defer close(done)
		serveRecordedVideo(ctx, func(context.Context) error { calls = append(calls, time.Now()); return refused }, ":9996", log)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it did not stop while waiting")
	}
	if len(calls) != 1 {
		t.Errorf("served %d times while waiting an hour", len(calls))
	}
}
