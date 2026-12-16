package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The site logs' system events go with the rest of the event history.
func TestPruneHistoryTakesSystemEvents(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	for _, age := range []int{40, 10} {
		if _, err := db.AddSystemEvent(ctx, store.SystemEvent{At: now.AddDate(0, 0, -age), Type: store.LogDevice, Severity: store.LogError,
			SourceKind: store.SourceCamera, SourceID: 1, Code: "camera.offline"}); err != nil {
			t.Fatal(err)
		}
	}
	pruneHistory(ctx, db, 30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	entries, _, err := db.Logs(ctx, store.LogFilter{})
	if err != nil || len(entries) != 1 || entries[0].At.Before(now.AddDate(0, 0, -30)) {
		t.Errorf("%v %+v", err, entries)
	}
}

// While event history is kept for good, the site logs still keep at most
// siteLogMost system events.
func TestPruneHistoryCapsSystemEvents(t *testing.T) {
	most := siteLogMost
	siteLogMost = 4
	t.Cleanup(func() { siteLogMost = most })
	ctx := context.Background()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := time.Now().AddDate(-3, 0, 0)
	for i := range 6 {
		if _, err := db.AddSystemEvent(ctx, store.SystemEvent{At: old.Add(time.Duration(i) * time.Hour), Type: store.LogDevice, Severity: store.LogError,
			SourceKind: store.SourceCamera, SourceID: 1, Code: "camera.offline"}); err != nil {
			t.Fatal(err)
		}
	}
	pruneHistory(ctx, db, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	entries, _, err := db.Logs(ctx, store.LogFilter{})
	if err != nil || len(entries) != 4 || !entries[3].At.Equal(old.Add(2*time.Hour).Truncate(time.Second)) {
		t.Errorf("%v %+v", err, entries)
	}
}
