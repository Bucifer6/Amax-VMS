package main

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// While the clock has jumped ahead, event history is not deleted: a
// clock a year ahead would otherwise take a year of alarms with it.
// Once the hold ends, the next look deletes what is past retention.
func TestPruneAlarmsWaitsWhileTheClockIsHeld(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := time.Now().AddDate(0, 0, -400)
	a, _, err := db.StartAlarm(ctx, 0, "intruder", "", old)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.EndAlarm(ctx, 0, "intruder", "", old.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	defer func(every, held time.Duration) { pruneEvery, pruneHeldEvery = every, held }(pruneEvery, pruneHeldEvery)
	pruneEvery, pruneHeldEvery = time.Hour, 10*time.Millisecond

	var held atomic.Bool
	held.Store(true)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		pruneAlarms(run, db, 30, held.Load, slog.New(slog.NewTextHandler(io.Discard, nil)))
		close(done)
	}()
	defer func() { stop(); <-done }()

	time.Sleep(100 * time.Millisecond) // several held looks
	if _, err := db.Alarm(ctx, a.ID); err != nil {
		t.Fatalf("the alarm was deleted while the clock was held: %v", err)
	}
	held.Store(false)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := db.Alarm(ctx, a.ID); err != nil {
			break // deleted
		}
		if time.Now().After(deadline) {
			t.Fatal("the alarm past retention was not deleted once the hold ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// daily prunes at once when nothing holds it, skips while held, and
// prunes again soon after the hold ends.
func TestDailyPrunesOnlyWhenNotHeld(t *testing.T) {
	defer func(every, held time.Duration) { pruneEvery, pruneHeldEvery = every, held }(pruneEvery, pruneHeldEvery)
	pruneEvery, pruneHeldEvery = time.Hour, 5*time.Millisecond
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	var runs atomic.Int32
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { daily(ctx, nil, "x", log, func() { runs.Add(1) }); close(done) }()
	waitFor(t, func() bool { return runs.Load() == 1 })
	stop()
	<-done

	var held atomic.Bool
	held.Store(true)
	runs.Store(0)
	ctx, stop = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { daily(ctx, held.Load, "x", log, func() { runs.Add(1) }); close(done) }()
	time.Sleep(50 * time.Millisecond)
	if n := runs.Load(); n != 0 {
		t.Fatalf("pruned %d times while held", n)
	}
	held.Store(false)
	waitFor(t, func() bool { return runs.Load() == 1 })
	stop()
	<-done
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
