package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDoorsStore(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	sys, err := s.AddAccessSystem(ctx, "ACS", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAccessSystem(ctx, "  ", 0); !errors.Is(err, ErrBadDoor) {
		t.Errorf("empty name: %v", err)
	}
	if got, err := s.AccessSystemForToken(ctx, sys.Token, time.Now()); err != nil || got.ID != sys.ID || got.LastSeen == nil {
		t.Errorf("token lookup: %+v %v", got, err)
	}

	// A door without a name is named by its id; a later name renames it,
	// and an event without a name keeps it.
	d, err := s.EnsureDoor(ctx, sys.ID, "D7", "")
	if err != nil || d.Name != "D7" {
		t.Fatalf("new door: %+v %v", d, err)
	}
	if d, _ = s.EnsureDoor(ctx, sys.ID, "D7", "Loading bay"); d.Name != "Loading bay" {
		t.Errorf("rename: %q", d.Name)
	}
	if d, _ = s.EnsureDoor(ctx, sys.ID, "D7", ""); d.Name != "Loading bay" {
		t.Errorf("kept name: %q", d.Name)
	}
	if _, err := s.EnsureDoor(ctx, sys.ID, " ", ""); !errors.Is(err, ErrBadDoor) {
		t.Errorf("empty door id: %v", err)
	}

	old := time.Now().AddDate(0, 0, -40)
	for _, e := range []DoorEvent{{DoorID: d.ID, Kind: DoorGranted, Person: "Jo_e", At: old}, {DoorID: d.ID, Kind: DoorHeld, At: time.Now()}} {
		if err := s.AddDoorEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDoorEvent(ctx, &DoorEvent{DoorID: d.ID, Kind: "bad"}); !errors.Is(err, ErrBadDoor) {
		t.Errorf("bad kind: %v", err)
	}
	// "_" is matched literally, not as a wildcard.
	if list, _ := s.DoorEvents(ctx, DoorEventFilter{Before: time.Now().Add(time.Minute), Person: "o_"}); len(list) != 1 {
		t.Errorf("person search: %+v", list)
	}
	if list, _ := s.DoorEvents(ctx, DoorEventFilter{Before: time.Now().Add(time.Minute), Person: "ox"}); len(list) != 0 {
		t.Errorf("no match: %+v", list)
	}
	if list, _ := s.DoorEvents(ctx, DoorEventFilter{Before: time.Now().Add(time.Minute), Doors: Restriction{}}); len(list) != 0 {
		t.Errorf("empty restriction: %+v", list)
	}
	if d, _ = s.Door(ctx, d.ID); d.Last == nil || d.Last.Kind != DoorHeld {
		t.Errorf("last event: %+v", d.Last)
	}
	if n, err := s.PruneDoorEvents(ctx, time.Now().AddDate(0, 0, -30)); err != nil || n != 1 {
		t.Errorf("prune: %d %v", n, err)
	}

	// Unlock address is stored encrypted and can be removed.
	u := "https://acs.local/open?key=x"
	if d, err = s.UpdateDoor(ctx, d.ID, DoorUpdate{Unlock: &u, SetCameras: true, Cameras: []int64{3, 1, 3}}); err != nil || d.Unlock != u || len(d.Cameras) != 2 {
		t.Fatalf("update: %+v %v", d, err)
	}
	name := "Bay"
	if d, _ = s.UpdateDoor(ctx, d.ID, DoorUpdate{Name: &name}); d.Unlock != u {
		t.Errorf("unlock lost on rename: %+v", d)
	}
	empty := ""
	if d, _ = s.UpdateDoor(ctx, d.ID, DoorUpdate{Unlock: &empty}); d.UnlockSet {
		t.Errorf("unlock not removed")
	}
}
