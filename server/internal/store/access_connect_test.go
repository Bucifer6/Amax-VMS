package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAccessEventCursor checks that the point a connected system's events
// got to only moves forward, unless it is in the future, and that a new
// address starts afresh.
func TestAccessEventCursor(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	pw := "secret"
	sys, err := s.AddConnectedAccessSystem(ctx, "Gate", AccessConnection{Kind: Access2N, Address: "10.0.0.5", Username: "api", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	if !sys.EventCursor.IsZero() {
		t.Fatalf("new system cursor %v", sys.EventCursor)
	}
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	s.SetAccessEventCursor(ctx, sys.ID, at)
	s.SetAccessEventCursor(ctx, sys.ID, at.Add(-time.Minute))
	if got, _ := s.AccessSystem(ctx, sys.ID); !got.EventCursor.Equal(at) {
		t.Errorf("cursor %v, want %v", got.EventCursor, at)
	}
	// Changing only the name keeps it.
	name := "Front gate"
	if got, err := s.UpdateAccessSystem(ctx, sys.ID, AccessSystemUpdate{Name: &name}); err != nil || !got.EventCursor.Equal(at) {
		t.Errorf("after rename: %v %v", got.EventCursor, err)
	}
	// The saved password does not go to a new address by itself.
	c := AccessConnection{Address: "10.0.0.6", Username: "api"}
	if _, err := s.UpdateAccessSystem(ctx, sys.ID, AccessSystemUpdate{Connection: &c}); !errors.Is(err, ErrPasswordForNewAddress) {
		t.Errorf("new address without the password: %v", err)
	}
	c.Password = &pw
	got, err := s.UpdateAccessSystem(ctx, sys.ID, AccessSystemUpdate{Connection: &c})
	if err != nil || got.Address != "https://10.0.0.6" || !got.EventCursor.IsZero() {
		t.Errorf("new address: %+v %v", got, err)
	}
	// The same address with the password left blank keeps the saved one.
	c.Password = nil
	if got, err := s.UpdateAccessSystem(ctx, sys.ID, AccessSystemUpdate{Connection: &c}); err != nil || got.Address != "https://10.0.0.6" {
		t.Errorf("same address: %+v %v", got, err)
	}
	if list, _ := s.ConnectedAccessSystems(ctx); len(list) != 1 || list[0].Password != pw {
		t.Errorf("password not kept: %+v", list)
	}
	// A cursor ahead of now was saved while the system's clock was
	// ahead; once the clock is right, the next event moves it back.
	ahead := time.Now().Add(24 * time.Hour).Truncate(time.Millisecond)
	s.SetAccessEventCursor(ctx, sys.ID, ahead)
	right := time.Now().Truncate(time.Millisecond)
	s.SetAccessEventCursor(ctx, sys.ID, right)
	if got, _ := s.AccessSystem(ctx, sys.ID); !got.EventCursor.Equal(right) {
		t.Errorf("cursor %v, want it back at %v", got.EventCursor, right)
	}
	s.SetAccessEventCursor(ctx, sys.ID, right.Add(-time.Minute))
	if got, _ := s.AccessSystem(ctx, sys.ID); !got.EventCursor.Equal(right) {
		t.Errorf("cursor %v moved back from %v", got.EventCursor, right)
	}
}
