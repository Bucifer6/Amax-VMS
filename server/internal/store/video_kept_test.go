package store

import (
	"context"
	"errors"
	"testing"
)

func TestKeepsLessVideo(t *testing.T) {
	two := []Stream{{ProfileToken: "hi"}, {ProfileToken: "lo"}}
	base := Camera{RetentionDays: 60, Streams: two}
	nights := &RuleSchedule{From: "18:00", To: "07:00"}
	weekdays := &RuleSchedule{Days: []int{1, 2, 3, 4, 5}, From: "00:00", To: "00:00"}
	late := &RuleSchedule{From: "20:00", To: "06:00"}
	with := func(f func(*Camera)) Camera {
		c := base
		f(&c)
		return c
	}
	cases := []struct {
		name          string
		before, after Camera
		less          bool
	}{
		{"nothing changes", base, base, false},
		{"a new name", base, with(func(c *Camera) { c.Name, c.Group, c.Location = "Gate", "Yard", "Pole" }), false},
		{"shorter retention", base, with(func(c *Camera) { c.RetentionDays = 7 }), true},
		{"longer retention", base, with(func(c *Camera) { c.RetentionDays = 90 }), false},
		{"back to a shorter default", base, with(func(c *Camera) { c.RetentionDays = 0 }), true},
		{"back to a longer default", with(func(c *Camera) { c.RetentionDays = 7 }), with(func(c *Camera) { c.RetentionDays = 0 }), false},
		{"the default it had", with(func(c *Camera) { c.RetentionDays = 0 }), with(func(c *Camera) { c.RetentionDays = 30 }), false},
		{"keep all video fewer days", base, with(func(c *Camera) { c.KeepAllDays = 2 }), true},
		{"keep all video more days", with(func(c *Camera) { c.KeepAllDays = 2 }), with(func(c *Camera) { c.KeepAllDays = 5 }), false},
		{"keep all video again", with(func(c *Camera) { c.KeepAllDays = 2 }), base, false},
		{"keep all longer than it is kept", base, with(func(c *Camera) { c.KeepAllDays = 90 }), false},
		{"recording off", base, with(func(c *Camera) { c.RecordingOff = true }), true},
		{"recording on", with(func(c *Camera) { c.RecordingOff = true }), base, false},
		{"a schedule while off", with(func(c *Camera) { c.RecordingOff = true }), with(func(c *Camera) { c.RecordingOff, c.RecordSchedule = true, nights }), false},
		{"main stream only", base, with(func(c *Camera) { c.RecordStreams = "hi" }), true},
		{"main stream only with one stream", with(func(c *Camera) { c.Streams = two[:1] }), with(func(c *Camera) { c.Streams, c.RecordStreams = two[:1], "hi" }), false},
		{"both streams", with(func(c *Camera) { c.RecordStreams = "hi" }), base, false},
		{"on motion", base, with(func(c *Camera) { c.RecordMode = RecordMotion }), true},
		{"on detections", with(func(c *Camera) { c.RecordMode = RecordMotion }), with(func(c *Camera) { c.RecordMode = RecordDetections }), true},
		{"all the time", with(func(c *Camera) { c.RecordMode = RecordDetections }), base, false},
		{"less after each event", with(func(c *Camera) { c.RecordMode, c.PostEventSeconds = RecordMotion, 30 }), with(func(c *Camera) { c.RecordMode, c.PostEventSeconds = RecordMotion, 10 }), true},
		{"less before each event", with(func(c *Camera) { c.RecordMode = RecordMotion }), with(func(c *Camera) { c.RecordMode, c.PreEventSeconds = RecordMotion, 1 }), true},
		{"more around each event", with(func(c *Camera) { c.RecordMode = RecordMotion }), with(func(c *Camera) { c.RecordMode, c.PreEventSeconds, c.PostEventSeconds = RecordMotion, 60, 120 }), false},
		{"buffers while recording all the time", base, with(func(c *Camera) { c.PreEventSeconds = 1 }), false},
		{"nights only", base, with(func(c *Camera) { c.RecordSchedule = nights }), true},
		{"always", with(func(c *Camera) { c.RecordSchedule = nights }), base, false},
		{"narrower nights", with(func(c *Camera) { c.RecordSchedule = nights }), with(func(c *Camera) { c.RecordSchedule = late }), true},
		{"wider nights", with(func(c *Camera) { c.RecordSchedule = late }), with(func(c *Camera) { c.RecordSchedule = nights }), false},
		{"weekdays for nights", with(func(c *Camera) { c.RecordSchedule = nights }), with(func(c *Camera) { c.RecordSchedule = weekdays }), true},
		{"a template like its schedule", with(func(c *Camera) { c.RecordSchedule = nights }),
			with(func(c *Camera) {
				c.template = &RecordingTemplate{Windows: []RuleSchedule{*late, {From: "17:00", To: "21:00"}, {From: "05:00", To: "08:00"}}}
			}), false},
		{"a narrower template", base, with(func(c *Camera) { c.template = &RecordingTemplate{Windows: []RuleSchedule{*nights}} }), true},
		{"removed while recording", base, base.Removed(), true},
		{"removed while off, kept as long", with(func(c *Camera) { c.RecordingOff, c.RetentionDays = true, 0 }), with(func(c *Camera) { c.RecordingOff, c.RetentionDays = true, 0 }).Removed(), false},
		{"removed while off, kept longer than the default", with(func(c *Camera) { c.RecordingOff = true }), with(func(c *Camera) { c.RecordingOff = true }).Removed(), true},
	}
	for _, c := range cases {
		if got := KeepsLessVideo(c.before, c.after, 30); got != c.less {
			t.Errorf("%s: keeps less %t, want %t", c.name, got, c.less)
		}
	}
	// With the server keeping video until the disk is full, a camera's own
	// time is always less.
	if !KeepsLessVideo(Camera{}, Camera{RetentionDays: 3650}, 0) {
		t.Error("own retention under a server that keeps video until the disk is full: not less")
	}
}

func TestCameraAfterUpdate(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, _, err := s.SetRecordingTemplates(ctx, []RecordingTemplate{{Name: "Nights", Windows: []RuleSchedule{{From: "18:00", To: "07:00"}}}}, nil); err != nil {
		t.Fatal(err)
	}
	c := Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service", RetentionDays: 60}
	if err := s.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	before, err := s.Camera(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	name := "nights"
	after, err := s.CameraAfterUpdate(ctx, before, CameraUpdate{RecordTemplate: &name})
	if err != nil || after.RecordTemplate != "Nights" || !KeepsLessVideo(before, after, 30) {
		t.Fatalf("on Nights: %+v %v, keeps less %t", after.RecordTemplate, err, KeepsLessVideo(before, after, 30))
	}
	// Nothing was saved.
	if now, _ := s.Camera(ctx, c.ID); now.RecordTemplate != "" {
		t.Errorf("saved: %q", now.RecordTemplate)
	}
	// What UpdateCamera refuses, this does too.
	bad := -1
	missing := "Weekends"
	for _, u := range []CameraUpdate{{RetentionDays: &bad}, {RecordTemplate: &missing}, {SetSchedule: true, Schedule: &RuleSchedule{From: "25:00", To: "07:00"}}} {
		_, err := s.CameraAfterUpdate(ctx, before, u)
		_, want := s.UpdateCamera(ctx, c.ID, u)
		if err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("%+v: %v, UpdateCamera %v", u, err, want)
		}
	}
	// And what it saves is what this said.
	longer := 90
	u := CameraUpdate{RetentionDays: &longer, RecordTemplate: &name}
	after, _ = s.CameraAfterUpdate(ctx, before, u)
	saved, err := s.UpdateCamera(ctx, c.ID, u)
	if err != nil || saved.RetentionDays != after.RetentionDays || saved.RecordTemplate != after.RecordTemplate || KeepsLessVideo(after, saved, 30) || KeepsLessVideo(saved, after, 30) {
		t.Errorf("saved %+v %v, said %+v", saved, err, after)
	}
}

func TestRecordingTemplatesKeepLess(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	nights := RecordingTemplate{Name: "Nights", Windows: []RuleSchedule{{From: "18:00", To: "07:00"}}}
	weekend := RecordingTemplate{Name: "Weekend", Windows: []RuleSchedule{{Days: []int{0, 6}, From: "00:00", To: "00:00"}}}
	ts, _, err := s.SetRecordingTemplates(ctx, []RecordingTemplate{nights, weekend}, nil)
	if err != nil {
		t.Fatal(err)
	}
	nights.ID, weekend.ID = ts[0].ID, ts[1].ID
	c := Camera{Name: "Gate", DeviceURL: "http://10.0.0.5/onvif/device_service"}
	if err := s.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	on := "Nights"
	if _, err := s.UpdateCamera(ctx, c.ID, CameraUpdate{RecordTemplate: &on}); err != nil {
		t.Fatal(err)
	}
	narrow := nights
	narrow.Windows = []RuleSchedule{{From: "20:00", To: "06:00"}}
	wide := nights
	wide.Windows = []RuleSchedule{{From: "17:00", To: "08:00"}}
	renamed := wide
	renamed.Name = "Evenings"
	cases := []struct {
		name     string
		ts       []RecordingTemplate
		reassign map[string]string
		less     bool
	}{
		{"unchanged", []RecordingTemplate{nights, weekend}, nil, false},
		{"narrower", []RecordingTemplate{narrow, weekend}, nil, true},
		{"wider", []RecordingTemplate{wide}, nil, false},
		{"renamed and wider", []RecordingTemplate{renamed}, nil, false},
		{"narrowing one no camera uses", []RecordingTemplate{nights, {ID: weekend.ID, Name: "Weekend", Windows: []RuleSchedule{{Days: []int{0}, From: "10:00", To: "11:00"}}}}, nil, false},
		{"removed, cameras to a narrower one", []RecordingTemplate{weekend}, map[string]string{"nights": "Weekend"}, true},
		{"removed, cameras to their own schedule (always)", []RecordingTemplate{weekend}, map[string]string{"Nights": ""}, false},
	}
	for _, c := range cases {
		less, err := s.RecordingTemplatesKeepLess(ctx, c.ts, c.reassign)
		if err != nil || less != c.less {
			t.Errorf("%s: keeps less %t %v, want %t", c.name, less, err, c.less)
		}
	}
	// It refuses what saving would, and changes nothing.
	if _, err := s.RecordingTemplatesKeepLess(ctx, []RecordingTemplate{weekend}, nil); !errors.Is(err, ErrTemplateInUse) {
		t.Errorf("removing one in use: %v", err)
	}
	if _, err := s.RecordingTemplatesKeepLess(ctx, []RecordingTemplate{{Name: ""}}, nil); !errors.Is(err, ErrBadTemplate) {
		t.Errorf("a template with no name: %v", err)
	}
	if got, _ := s.RecordingTemplates(ctx); len(got) != 2 || got[0].Windows[0].From != "18:00" {
		t.Errorf("templates changed: %+v", got)
	}
	// A camera with its recording off loses nothing.
	off := true
	if _, err := s.UpdateCamera(ctx, c.ID, CameraUpdate{RecordingOff: &off}); err != nil {
		t.Fatal(err)
	}
	if less, err := s.RecordingTemplatesKeepLess(ctx, []RecordingTemplate{narrow, weekend}, nil); less || err != nil {
		t.Errorf("narrower with the camera off: %t %v", less, err)
	}
}
