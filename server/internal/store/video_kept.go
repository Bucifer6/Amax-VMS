package store

import (
	"context"
	"slices"
	"time"
)

// What video a camera keeps, so that a change that keeps less of it can
// ask for the admin's password again: a session token that got out must
// not be enough to lose recordings.

// weekMinutes is the minutes in a week.
const weekMinutes = 7 * 24 * 60

// week marks the minutes of a week, from Sunday 00:00, that a camera
// records in.
type week [weekMinutes/64 + 1]uint64

// weekStart is a Sunday midnight. Schedules are read in the time zone of
// the time they are given, so any week in UTC does.
var weekStart = time.Date(2023, time.January, 1, 0, 0, 0, 0, time.UTC)

// weekOf marks the minutes of the week at which records says yes.
func weekOf(records func(time.Time) bool) week {
	var w week
	for m := range weekMinutes {
		if records(weekStart.Add(time.Duration(m) * time.Minute)) {
			w[m/64] |= 1 << (m % 64)
		}
	}
	return w
}

// lacks reports whether w misses a minute that other has.
func (w *week) lacks(other *week) bool {
	for i := range w {
		if other[i]&^w[i] != 0 {
			return true
		}
	}
	return false
}

// shorter reports whether keeping something days days keeps it for less
// time than than days; 0 is until the disk needs the space.
func shorter(days, than int) bool {
	return days > 0 && (than <= 0 || days < than)
}

// modeRank orders record modes by how little they keep.
func modeRank(mode string) int {
	switch mode {
	case RecordMotion:
		return 1
	case RecordDetections:
		return 2
	}
	return 0
}

// keptDays is how many days a camera keeps its video (0 until the disk
// needs the space) and how many of those it keeps all of it, rather than
// only the minutes around events. defaultDays stands in for a camera
// without its own retention, as it does for the retention sweep.
func (c Camera) keptDays(defaultDays int) (days, all int) {
	days = c.RetentionDays
	if days <= 0 {
		days = max(defaultDays, 0)
	}
	all = days
	if k := c.KeepAllDays; k > 0 && (days == 0 || k < days) {
		all = k
	}
	return days, all
}

// sameTimes reports whether two set-ups of a camera record at the same
// times of the week without working it out minute by minute.
func sameTimes(a, b Camera) bool {
	if a.RecordingOff != b.RecordingOff || a.template != b.template {
		return false
	}
	if a.RecordingOff || a.template != nil {
		return true
	}
	if a.RecordSchedule == nil || b.RecordSchedule == nil {
		return a.RecordSchedule == b.RecordSchedule
	}
	return a.RecordSchedule.From == b.RecordSchedule.From && a.RecordSchedule.To == b.RecordSchedule.To && slices.Equal(a.RecordSchedule.Days, b.RecordSchedule.Days)
}

// KeepsLessVideo reports whether a camera set up as after keeps any video
// that set up as before it would have kept: recordings kept, or all of
// them kept, for fewer days; recording off, or at fewer times of the
// week; the second stream no longer recorded; recording only around
// motion or detections where it kept more; or less video kept around
// each event. defaultDays is the server's retention, which a camera
// without its own follows. Names, groups, analytics and the like don't
// count.
func KeepsLessVideo(before, after Camera, defaultDays int) bool {
	bd, ba := before.keptDays(defaultDays)
	ad, aa := after.keptDays(defaultDays)
	switch {
	case shorter(ad, bd), shorter(aa, ba):
		return true
	case before.RecordStreams == "" && after.RecordStreams != "" && len(before.Streams) > 1:
		return true
	case modeRank(after.RecordMode) > modeRank(before.RecordMode):
		return true
	case before.OnEvents() && after.OnEvents() && (after.PreEvent() < before.PreEvent() || after.PostEvent() < before.PostEvent()):
		return true
	}
	if sameTimes(before, after) {
		return false
	}
	was, now := weekOf(before.RecordingAt), weekOf(after.RecordingAt)
	return now.lacks(&was)
}

// Removed returns the camera as the retention sweep treats it once it is
// removed: nothing more is recorded, and what was is kept for the
// server's retention, as every removed camera's is.
func (c Camera) Removed() Camera {
	c.RecordingOff, c.RetentionDays, c.KeepAllDays, c.RecordMode = true, 0, 0, RecordContinuous
	return c
}

// CameraAfterUpdate returns the camera c as UpdateCamera would leave it,
// without saving anything, or the error UpdateCamera would give for a
// value it refuses.
func (s *Store) CameraAfterUpdate(ctx context.Context, c Camera, u CameraUpdate) (Camera, error) {
	if err := u.clean(); err != nil {
		return Camera{}, err
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	setInt := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	set(&c.Name, u.Name)
	set(&c.Group, u.Group)
	set(&c.Location, u.Location)
	set(&c.RecordStreams, u.RecordStreams)
	set(&c.RecordMode, u.RecordMode)
	setInt(&c.PreEventSeconds, u.PreEventSeconds)
	setInt(&c.PostEventSeconds, u.PostEventSeconds)
	setInt(&c.RetentionDays, u.RetentionDays)
	setInt(&c.KeepAllDays, u.KeepAllDays)
	if u.RecordingOff != nil {
		c.RecordingOff = *u.RecordingOff
	}
	if u.SetSchedule {
		c.RecordSchedule = u.Schedule
	}
	if u.SetAnalytics {
		c.Analytics = u.Analytics
	}
	if u.RecordTemplate != nil {
		c.RecordTemplate, c.template = "", nil
		if *u.RecordTemplate != "" {
			t, err := s.templateNamed(ctx, *u.RecordTemplate)
			if err != nil {
				return Camera{}, err
			}
			c.RecordTemplate, c.template = t.Name, t
		}
	}
	return c, nil
}

// RecordingTemplatesKeepLess reports whether saving templates with
// SetRecordingTemplates would make a camera on one of them record at
// fewer times of the week: a template it follows records less, or the
// cameras of a removed template move to one, or to their own schedule,
// that records less. It fails as SetRecordingTemplates would, without
// changing anything.
func (s *Store) RecordingTemplatesKeepLess(ctx context.Context, ts []RecordingTemplate, reassign map[string]string) (bool, error) {
	ts, _, moves, err := planTemplates(ctx, s.db, ts, reassign)
	if err != nil {
		return false, err
	}
	cams, err := s.Cameras(ctx)
	if err != nil {
		return false, err
	}
	to := map[int64]string{}
	for _, m := range moves {
		to[m.CameraID] = m.To
	}
	// A template's week is worked out once, however many cameras use it.
	weeks := map[*RecordingTemplate]*week{}
	weekOfTemplate := func(t *RecordingTemplate) *week {
		if w, ok := weeks[t]; ok {
			return w
		}
		w := weekOf(t.Contains)
		weeks[t] = &w
		return &w
	}
	for _, c := range cams {
		if c.RecordTemplate == "" || c.RecordingOff {
			continue
		}
		name, moved := to[c.ID]
		if !moved {
			name = c.RecordTemplate
		}
		var next *RecordingTemplate
		if i := findTemplate(ts, name); name != "" && i >= 0 {
			next = &ts[i]
		}
		var was, now *week
		if c.template != nil {
			was = weekOfTemplate(c.template)
		} else {
			w := weekOf(c.RecordSchedule.Contains)
			was = &w
		}
		if next != nil {
			now = weekOfTemplate(next)
		} else {
			w := weekOf(c.RecordSchedule.Contains)
			now = &w
		}
		if now.lacks(was) {
			return true, nil
		}
	}
	return false, nil
}
