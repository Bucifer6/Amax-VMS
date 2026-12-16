package api

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// An upgrade while the recordings disk is full: the problem raised
// before stays raised, under the first recording disk's key, keeping when
// it began. Neither health.resolved nor health.problem is published for
// it (P14).
func TestHealthUpgradeKeepsTheRecordingsDisksProblem(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	st := ht.api.Store
	ht.api.MinFree = 1 << 62 // the disk is full
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	// What the earlier version saved: the disk was full.
	if err := st.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.full", Severity: SeverityCritical,
		Area: store.HealthStorage, Title: "The recordings disk is full", Since: began}}); err != nil {
		t.Fatal(err)
	}
	// The new version starts: the folder in use becomes Disk 1 before the
	// health monitor takes up what was raised.
	d, made, err := st.EnsureFirstDisk(ctx, store.FirstDisk{Path: ht.api.Media.RecordingsDir(), Origin: store.DiskFirst})
	if err != nil || !made {
		t.Fatal(made, err)
	}
	ht.api.RecordingsDisk = d.ID
	drain := func() []string { return storageEvents(ht) }
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := drain(); len(got) != 0 {
			t.Fatalf("events %v at %v after the upgrade", got, at)
		}
	}
	ov := ht.overview(t, ht.op)
	var full *HealthProblem
	for i, p := range ov.Problems {
		if strings.HasPrefix(p.Key, "storage.full") {
			if full != nil {
				t.Fatalf("raised twice: %q", keys(ov.Problems))
			}
			full = &ov.Problems[i]
		}
	}
	if full == nil || full.Key != "storage.full:1" || full.Since == nil || !full.Since.Equal(began) || full.Severity != SeverityCritical {
		t.Fatalf("full disk after the upgrade %+v in %q", full, keys(ov.Problems))
	}
	saved, _ := st.RaisedHealthProblems(ctx)
	for _, p := range saved {
		if p.Key == "storage.full" {
			t.Errorf("the old key is still saved: %+v", saved)
		}
	}

	// It resolves under that key once the disk has room.
	ht.api.MinFree = 1
	ht.api.healthTick(ctx, t0.Add(2*time.Minute))
	if got := drain(); len(got) != 1 || got[0] != HealthProblemResolved+" storage.full:1" {
		t.Errorf("when the disk has room: %v", got)
	}
}

// storageEvents takes the storage health events published so far.
func storageEvents(ht *healthTest) []string {
	var got []string
	for {
		select {
		case e := <-ht.seen:
			if (e.Type == HealthProblemRaised || e.Type == HealthProblemResolved) && strings.HasPrefix(e.Data["key"].(string), "storage.") {
				got = append(got, e.Type+" "+e.Data["key"].(string))
			}
		default:
			return got
		}
	}
}

// A downgrade to 0.19.x long enough for it to raise the bare key again,
// then an upgrade again, while the disk is full: the start takes the
// problem up under the disk's key, so rules and webhooks hear of it
// neither as resolved nor as raised (P14).
func TestHealthDowngradeAndUpgradeKeepsTheRecordingsDisksProblem(t *testing.T) {
	ht := newHealthTest(t)
	ctx := context.Background()
	st := ht.api.Store
	ht.api.MinFree = 1 << 62 // the disk is full
	in := media.RecordingsInUse{Dir: ht.api.Media.RecordingsDir(), ServerID: "1111222233334444"}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	// This version ran, and made the folder Disk 1.
	if id, err := media.StartRecordingDisks(ctx, st, in, nil, quiet); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	// 0.19.x ran long enough to resolve the disk's key and raise the bare one.
	began := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	if err := st.SetRaisedHealthProblems(ctx, []store.RaisedHealthProblem{{Key: "storage.full", Severity: SeverityCritical,
		Area: store.HealthStorage, Title: "The recordings disk is full", Since: began}}); err != nil {
		t.Fatal(err)
	}
	// This version starts again.
	id, err := media.StartRecordingDisks(ctx, st, in, nil, quiet)
	if err != nil || id != 1 {
		t.Fatal(id, err)
	}
	ht.api.RecordingsDisk = id
	t0 := time.Now()
	for _, at := range []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second, 2 * time.Minute} {
		ht.api.healthTick(ctx, t0.Add(at))
		if got := storageEvents(ht); len(got) != 0 {
			t.Fatalf("events %v at %v after the upgrade", got, at)
		}
	}
	saved, _ := st.RaisedHealthProblems(ctx)
	var full []store.RaisedHealthProblem
	for _, p := range saved {
		if strings.HasPrefix(p.Key, "storage.full") {
			full = append(full, p)
		}
	}
	if len(full) != 1 || full[0].Key != "storage.full:1" || !full[0].Since.Equal(began) {
		t.Errorf("saved %+v", saved)
	}
}

// The recordings disk's problems carry its disk id; with no disk they
// keep the bare key they had before recording disks.
func TestHealthKeysTheRecordingsDisksProblemsByDisk(t *testing.T) {
	ht := newHealthTest(t)
	ht.api.MinFree = 1 << 62
	if ov := ht.overview(t, ht.op); !strings.Contains(keys(ov.Problems), "critical storage.full") || strings.Contains(keys(ov.Problems), "storage.full:") {
		t.Errorf("no disk: %q", keys(ov.Problems))
	}
	ht.api.RecordingsDisk = 3
	if ov := ht.overview(t, ht.op); !strings.Contains(keys(ov.Problems), "critical storage.full:3") {
		t.Errorf("disk 3: %q", keys(ov.Problems))
	}
}
