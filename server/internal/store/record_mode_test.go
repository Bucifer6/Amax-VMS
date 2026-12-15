package store

import (
	"context"
	"testing"
	"time"
)

func TestRecordMode(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	c := Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service"}
	NewCameraDefaults(&c)
	if err := s.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	got, err := s.Camera(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RecordMode != RecordMotion || got.RecordStreams != "hi" || got.Analytics == nil || !got.Analytics.Motion || got.RecordModeSince.IsZero() {
		t.Fatalf("added: %+v", got)
	}
	if got.PreEvent() != 10*time.Second || got.PostEvent() != 30*time.Second || !got.OnEvents() {
		t.Errorf("buffers %s %s", got.PreEvent(), got.PostEvent())
	}
	since := got.RecordModeSince
	time.Sleep(5 * time.Millisecond)
	mode, pre := RecordMotion, 3
	if got, err = s.UpdateCamera(ctx, c.ID, CameraUpdate{RecordMode: &mode, PreEventSeconds: &pre}); err != nil {
		t.Fatal(err)
	}
	if !got.RecordModeSince.Equal(since) || got.PreEvent() != 3*time.Second {
		t.Errorf("same mode moved since: %s -> %s, pre %s", since, got.RecordModeSince, got.PreEvent())
	}
	mode = RecordContinuous
	if got, err = s.UpdateCamera(ctx, c.ID, CameraUpdate{RecordMode: &mode}); err != nil {
		t.Fatal(err)
	}
	if !got.RecordModeSince.After(since) || got.OnEvents() {
		t.Errorf("mode change: since %s -> %s", since, got.RecordModeSince)
	}
	mode = "never"
	if _, err := s.UpdateCamera(ctx, c.ID, CameraUpdate{RecordMode: &mode}); err != ErrBadRecordMode {
		t.Errorf("bad mode: %v", err)
	}
	// An alarm still going and one ended long ago.
	if _, _, err := s.StartAlarm(ctx, c.ID, "motion", "", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	spans, err := s.EventSpans(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(spans[c.ID]) != 1 || spans[c.ID][0].Kind != "motion" {
		t.Fatalf("spans %v %v", spans, err)
	}
}

func TestRecordingWindows(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	s.AddRecordingWindow(ctx, 1, now.Add(-2*time.Hour), now.Add(-time.Hour))
	s.AddRecordingWindow(ctx, 1, now, now.Add(10*time.Minute))
	s.AddRecordingWindow(ctx, 2, now, now.Add(time.Hour))
	got, err := s.RecordingWindows(ctx, now.Add(-90*time.Minute))
	if err != nil || len(got[1]) != 2 || len(got[2]) != 1 || !got[2][0][1].Equal(now.Add(time.Hour)) {
		t.Fatalf("windows = %v, %v", got, err)
	}
	// Stopped early: the window ends then; finished ones stay as they were.
	if err := s.EndRecordingWindows(ctx, 1, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.RecordingWindows(ctx, time.Time{})
	if !got[1][0][1].Equal(now.Add(-time.Hour)) || !got[1][1][1].Equal(now.Add(time.Minute)) || !got[2][0][1].Equal(now.Add(time.Hour)) {
		t.Errorf("after stopping camera 1: %v", got)
	}
	if n, err := s.PruneRecordingWindows(ctx, now.Add(-30*time.Minute)); err != nil || n != 1 {
		t.Errorf("pruned %d, %v", n, err)
	}
	if got, _ = s.RecordingWindows(ctx, time.Time{}); len(got[1]) != 1 {
		t.Errorf("after pruning: %v", got)
	}
}
