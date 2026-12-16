package analytics

import (
	"context"
	"image"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestLatestKeepsFreshPicturesOnly(t *testing.T) {
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	l := &Latest{Now: func() time.Time { return now }}
	img := scene(200, 0, 0, 0, 0)
	if _, _, ok := l.Get(1); ok {
		t.Fatal("a picture before any")
	}
	l.Put(1, img, now.Add(-2*time.Second))
	if got, at, ok := l.Get(1); !ok || got != image.Image(img) || !at.Equal(now.Add(-2*time.Second)) {
		t.Fatalf("fresh: %v %v", ok, at)
	}
	if _, _, ok := l.Get(2); ok {
		t.Fatal("another camera's picture")
	}
	now = now.Add(2 * time.Second) // 4 s old
	if _, _, ok := l.Get(1); ok {
		t.Fatal("a stale picture")
	}
	l.Put(1, img, now)
	l.Put(1, nil, time.Time{})
	if _, _, ok := l.Get(1); ok {
		t.Fatal("a forgotten picture")
	}
	var none *Latest
	none.Put(1, img, now)
	if _, _, ok := none.Get(1); ok {
		t.Fatal("nil Latest has a picture")
	}
}

// The engine keeps each camera's newest picture with its privacy zones
// covered, and forgets it when it stops watching the camera.
func TestEngineKeepsLatestCoveredPicture(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) { return scene(200, 0, 0, 0, 0), nil }, nil
	}
	cam := store.Camera{ID: 4, Analytics: &store.Analytics{Motion: true},
		Privacy: &store.Privacy{Zones: []store.Zone{{Name: "Neighbour", Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}}}}
	latest := &Latest{}
	e := &Engine{
		Store:    &fakeStore{cams: []store.Camera{cam}},
		Frames:   frames,
		Emit:     func(context.Context, int64, onvif.Alarm) {},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Latest:   latest,
		Interval: 5 * time.Millisecond,
	}
	done := make(chan struct{})
	go func() {
		e.Run(ctx)
		close(done)
	}()
	var img image.Image
	for deadline := time.Now().Add(2 * time.Second); img == nil; {
		if time.Now().After(deadline) {
			t.Fatal("no picture kept")
		}
		img, _, _ = latest.Get(cam.ID)
		time.Sleep(5 * time.Millisecond)
	}
	if r, _, _, _ := img.At(100, 180).RGBA(); r != 0 {
		t.Fatalf("privacy zone shows: %d", r>>8)
	}
	if r, _, _, _ := img.At(500, 180).RGBA(); r>>8 != 200 {
		t.Fatalf("rest of the picture: %d", r>>8)
	}
	cancel()
	<-done
	if _, _, ok := latest.Get(cam.ID); ok {
		t.Fatal("picture kept after the engine stopped")
	}
}
