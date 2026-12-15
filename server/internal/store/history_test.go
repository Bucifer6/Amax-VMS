package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHistorySettings(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if h, err := s.HistorySettings(ctx); err != nil || h.RetentionDays != 0 {
		t.Fatalf("default %+v, %v", h, err)
	}
	for _, bad := range []int{-1, MinHistoryDays - 1, MaxHistoryDays + 1} {
		if err := s.SetHistorySettings(ctx, HistorySettings{RetentionDays: bad}); !errors.Is(err, ErrBadHistoryRetention) {
			t.Errorf("%d days: %v", bad, err)
		}
	}
	if err := s.SetHistorySettings(ctx, HistorySettings{RetentionDays: 90}); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.HistorySettings(ctx); h.RetentionDays != 90 {
		t.Errorf("saved %+v", h)
	}
}

func TestHistoryDays(t *testing.T) {
	cams := []Camera{{ID: 1}, {ID: 2, RetentionDays: 60}}
	for _, c := range []struct {
		name  string
		set   int
		video int
		cams  []Camera
		want  int
	}{
		{"follows the longest video", 0, 30, cams, 60},
		{"follows the server's video", 0, 90, cams, 90},
		// Video kept until the disk is full used to keep history for
		// ever; now it has a limit.
		{"video until the disk is full", 0, 0, nil, DefaultHistoryDays},
		{"a camera keeps more", 0, 0, []Camera{{RetentionDays: 400}}, 400},
		{"set by an admin", 14, 30, cams, 14},
		// Event-only video needs its alarms as long as it is kept.
		{"event-only video", 14, 30, []Camera{{KeepAllDays: 3}}, 30},
		{"event-only video until the disk is full", 14, 0, []Camera{{KeepAllDays: 3}}, 0},
		{"event-only camera not recording", 14, 0, []Camera{{KeepAllDays: 3, RecordingOff: true}}, 14},
	} {
		if got := (HistorySettings{RetentionDays: c.set}).Days(c.video, c.cams); got != c.want {
			t.Errorf("%s: %d days, want %d", c.name, got, c.want)
		}
	}
}

// TestDoorHistoryOutlivesDoors checks that deleting a door, or its access
// system, keeps its events with the door's name, in a new database and in
// one made before events outlived their doors.
func TestDoorHistoryOutlivesDoors(t *testing.T) {
	ctx := context.Background()
	for _, old := range []bool{false, true} {
		s := openTest(t)
		if old {
			// The table as it was: events went with their door.
			if _, err := s.db.Exec(`DROP TABLE door_events; CREATE TABLE door_events (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				door_id INTEGER NOT NULL REFERENCES doors(id) ON DELETE CASCADE,
				kind TEXT NOT NULL, person TEXT NOT NULL DEFAULT '', credential TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL)`); err != nil {
				t.Fatal(err)
			}
		}
		sys, _ := s.AddAccessSystem(ctx, "ACS", 0)
		front, _ := s.EnsureDoor(ctx, sys.ID, "1", "Front door")
		back, _ := s.EnsureDoor(ctx, sys.ID, "2", "Back door")
		at := time.Now().Add(-time.Minute)
		if old {
			for _, id := range []int64{front.ID, back.ID} {
				if _, err := s.db.Exec(`INSERT INTO door_events (door_id, kind, at) VALUES (?, 'granted', ?)`, id, at.UnixMilli()); err != nil {
					t.Fatal(err)
				}
			}
			if err := keepDoorHistory(s.db); err != nil {
				t.Fatal(err)
			}
		} else {
			for _, id := range []int64{front.ID, back.ID} {
				e := DoorEvent{DoorID: id, Kind: DoorGranted, Person: "Sam", At: at}
				if err := s.AddDoorEvent(ctx, &e); err != nil || e.DoorName == "" {
					t.Fatalf("add: %+v %v", e, err)
				}
			}
		}
		if err := s.DeleteDoor(ctx, front.ID); err != nil {
			t.Fatal(err)
		}
		list, err := s.DoorEvents(ctx, DoorEventFilter{Before: time.Now()})
		if err != nil || len(list) != 2 {
			t.Fatalf("old %v: %d events (%v) after deleting a door", old, len(list), err)
		}
		names := map[string]int64{}
		for _, e := range list {
			names[e.DoorName] = e.DoorID
		}
		if id, ok := names["Front door"]; !ok || id != 0 || names["Back door"] != back.ID {
			t.Errorf("old %v: events %+v", old, list)
		}
		// Deleting the system takes its doors, not their history.
		if err := s.DeleteAccessSystem(ctx, sys.ID); err != nil {
			t.Fatal(err)
		}
		if list, _ := s.DoorEvents(ctx, DoorEventFilter{Before: time.Now()}); len(list) != 2 || list[0].DoorID != 0 || list[1].DoorID != 0 {
			t.Errorf("old %v: after deleting the system %+v", old, list)
		}
		e := DoorEvent{DoorID: 12345, Kind: DoorGranted, At: at}
		if err := s.AddDoorEvent(ctx, &e); err == nil {
			t.Errorf("old %v: an event for a door that isn't there was saved", old)
		}
	}
}
