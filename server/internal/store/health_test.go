package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestIntegrationLastMessageAndSilentMinutes(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	in, err := s.AddIntegration(ctx, Integration{Type: IntegrationHTTP, Name: "Plates", Enabled: true, Config: IntegrationConfig{SilentMinutes: 30}})
	if err != nil {
		t.Fatal(err)
	}
	if in.LastMessage != nil || in.Config.SilentMinutes != 30 {
		t.Fatalf("new: %+v", in)
	}
	for _, n := range []int{-1, MaxSilentMinutes + 1} {
		bad := in
		bad.Config.SilentMinutes = n
		if _, err := s.UpdateIntegration(ctx, bad, false); !errors.Is(err, ErrBadIntegration) {
			t.Errorf("silent_minutes %d: %v", n, err)
		}
	}

	at := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.TouchIntegration(ctx, in.ID, at); err != nil {
		t.Fatal(err)
	}
	// An older time doesn't go back.
	if err := s.TouchIntegration(ctx, in.ID, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Integration(ctx, in.ID, false)
	if err != nil || got.LastMessage == nil || !got.LastMessage.Equal(at) {
		t.Fatalf("after touch: %+v %v", got, err)
	}
	// Changing the integration keeps it.
	got.Config.SilentMinutes = MaxSilentMinutes
	if got, err = s.UpdateIntegration(ctx, got, false); err != nil || got.LastMessage == nil || got.Config.SilentMinutes != MaxSilentMinutes {
		t.Fatalf("after update: %+v %v", got, err)
	}
}

func TestLastBackup(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	// A backup made before the time was kept is in the audit log.
	before := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if _, err := s.db.Exec(`INSERT INTO audit (at, actor, action, target) VALUES (?, 'jo', 'settings.backup', '')`, before.Unix()); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LastBackup(ctx); err != nil || !got.Equal(before) {
		t.Fatalf("from the audit log: %v %v", got, err)
	}
	// Once found, it is kept even when the audit entry goes.
	s.db.Exec(`DELETE FROM audit`)
	if got, _ := s.LastBackup(ctx); !got.Equal(before) {
		t.Fatalf("after the audit entry went: %v", got)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SetLastBackup(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LastBackup(ctx); !got.Equal(now) {
		t.Fatalf("after a backup: %v", got)
	}

	fresh, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	for range 2 {
		if got, err := fresh.LastBackup(ctx); err != nil || !got.IsZero() {
			t.Fatalf("never: %v %v", got, err)
		}
	}
}

func TestLastDoorEvents(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	a, _ := s.AddAccessSystem(ctx, "A")
	b, _ := s.AddAccessSystem(ctx, "B")
	quiet, _ := s.AddAccessSystem(ctx, "Quiet")
	d1, _ := s.EnsureDoor(ctx, a.ID, "1", "")
	d2, _ := s.EnsureDoor(ctx, a.ID, "2", "")
	d3, _ := s.EnsureDoor(ctx, b.ID, "1", "")
	s.EnsureDoor(ctx, quiet.ID, "1", "")
	t0 := time.Now().UTC().Truncate(time.Millisecond)
	for _, e := range []DoorEvent{
		{DoorID: d1.ID, Kind: DoorGranted, At: t0.Add(-time.Hour)},
		{DoorID: d2.ID, Kind: DoorGranted, At: t0},
		{DoorID: d1.ID, Kind: DoorDenied, At: t0.Add(-2 * time.Hour)},
		{DoorID: d3.ID, Kind: DoorForced, At: t0.Add(-time.Minute)},
	} {
		if err := s.AddDoorEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LastDoorEvents(ctx)
	if err != nil || len(got) != 2 || !got[a.ID].Equal(t0) || !got[b.ID].Equal(t0.Add(-time.Minute)) {
		t.Fatalf("%v %v", got, err)
	}
}

// The health monitor's raised problems are kept across a restart, but
// not in a settings backup: a server restored from one finds its own.
func TestRaisedHealthProblemsKeptButNotBackedUp(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.RaisedHealthProblems(ctx); err != nil || len(got) != 0 {
		t.Fatalf("new server: %+v %v", got, err)
	}
	since := time.Now().UTC().Truncate(time.Millisecond)
	want := []RaisedHealthProblem{
		{Key: "camera.offline:3", Severity: "critical", Area: HealthCameras, Title: "Gate is offline", Since: since, CameraID: 3},
		{Key: "access.silent:2", Severity: "warning", Area: HealthAccess, Title: "Reception has gone quiet", Since: since, AccessSystemID: 2, Cameras: []int64{3, 4}},
	}
	if err := s.SetRaisedHealthProblems(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCamera(ctx, &Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.RaisedHealthProblems(ctx)
	if err != nil || len(got) != 2 || got[0].Key != want[0].Key || !got[0].Since.Equal(since) || got[0].CameraID != 3 ||
		got[1].AccessSystemID != 2 || len(got[1].Cameras) != 2 || got[1].Title != want[1].Title {
		t.Fatalf("after a restart: %+v %v", got, err)
	}
	// All cleared: nothing kept.
	if err := s.SetRaisedHealthProblems(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RaisedHealthProblems(ctx); err != nil || len(got) != 0 {
		t.Fatalf("cleared: %+v %v", got, err)
	}
	s.Close()

	other := t.TempDir()
	if _, err := StageRestore(ctx, other, data, "correct horse", RestoredBy{Actor: "jo"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := ApplyRestore(other); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	r, err := Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := r.RaisedHealthProblems(ctx); err != nil || len(got) != 0 {
		t.Fatalf("restored from a backup: %+v %v", got, err)
	}
	if cams, err := r.Cameras(ctx); err != nil || len(cams) != 1 {
		t.Fatalf("the backup's cameras: %+v %v", cams, err)
	}
}
