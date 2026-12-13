package analytics

import (
	"context"
	"image"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestMaskCoversZonesOnly(t *testing.T) {
	img := scene(200, 0, 0, 0, 0)
	if got := Mask(img, nil); got != image.Image(img) {
		t.Error("a camera with no zones got a new picture")
	}
	zone := store.Zone{Points: [][2]float64{{0.1, 0.1}, {0.6, 0.2}, {0.3, 0.9}}}
	got := Mask(img, &store.Privacy{Zones: []store.Zone{zone}})
	b := got.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			in := zone.Contains((float64(x)+0.5)/float64(b.Dx()), (float64(y)+0.5)/float64(b.Dy()))
			r, _, _, _ := got.At(x, y).RGBA()
			if in && r != 0 || !in && r>>8 != 200 {
				t.Fatalf("pixel %d,%d: %d, in the zone %v", x, y, r>>8, in)
			}
		}
	}
}

// TestEngineDoesNotSeeInPrivacyZones checks that something moving only in
// a privacy zone raises no motion, as the zone is covered before the
// picture is looked at.
func TestEngineDoesNotSeeInPrivacyZones(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	frame := 0
	frames := func(context.Context, store.Camera) (Grab, error) {
		return func(context.Context) (image.Image, error) {
			mu.Lock()
			defer mu.Unlock()
			frame++
			// A box moving about the left half, where the zone is.
			return scene(160, 20*(frame%10), 150, 60, 120), nil
		}, nil
	}
	var emu sync.Mutex
	var got []onvif.Alarm
	cam := store.Camera{ID: 3, Analytics: &store.Analytics{Motion: true, Sensitivity: 10},
		Privacy: &store.Privacy{Zones: []store.Zone{{Name: "Neighbour", Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}}}}
	e := &Engine{
		Store:  &fakeStore{cams: []store.Camera{cam}},
		Frames: frames,
		Emit: func(_ context.Context, _ int64, a onvif.Alarm) {
			emu.Lock()
			defer emu.Unlock()
			got = append(got, a)
		},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Interval: 5 * time.Millisecond,
	}
	go e.Run(ctx)
	for {
		mu.Lock()
		n := frame
		mu.Unlock()
		if n >= 40 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	emu.Lock()
	defer emu.Unlock()
	if len(got) != 0 {
		t.Fatalf("events %+v from movement inside a privacy zone", got)
	}
}

