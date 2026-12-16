package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

// busyFor is how long after an event a camera counts as busy.
const busyFor = 2 * time.Minute

// openFor is how long an alarm counts as open at most. An alarm is closed
// here only by an event that says so, and some close without one: one
// pruned unacknowledged (store.PruneAlarms publishes nothing), or one whose
// event this subscriber missed. Without a limit such an alarm would keep
// its camera busy, and out of the daily balance, until the next restart.
const openFor = 24 * time.Hour

// busyCameras keeps which cameras are busy, for the recording disks'
// planner (section 3.2 of docs/product/recording-disks-design.md,
// Busy(cam)): a camera with an open alarm (started in the last day, and
// not yet acknowledged, resolved or ended), or an event in the last 2
// minutes. Their streams move to another disk only when they must, so a
// move's short gap does not fall in the middle of an incident.
type busyCameras struct {
	mu   sync.Mutex
	last map[int64]time.Time
	// open is each camera's open alarms: when each started, by alarm id.
	open map[int64]map[string]time.Time
	now  func() time.Time
}

func newBusyCameras() *busyCameras {
	return &busyCameras{last: map[int64]time.Time{}, open: map[int64]map[string]time.Time{}, now: time.Now}
}

// run follows the event bus until ctx ends.
func (b *busyCameras) run(ctx context.Context, bus *events.Bus) {
	ch, cancel := bus.Subscribe(256)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			b.note(e)
		}
	}
}

// note takes in one event: an alarm that starts or ends, or anything
// that happens at a camera other than its own state (online, offline,
// recording) and the server's. A Resync (this subscriber missed events,
// perhaps the end of an alarm) forgets the open alarms.
func (b *busyCameras) note(e events.Event) {
	if e.Type == events.Resync {
		b.mu.Lock()
		clear(b.open)
		b.mu.Unlock()
		return
	}
	if e.CameraID == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case e.Type == events.AlarmStarted:
		if b.open[e.CameraID] == nil {
			b.open[e.CameraID] = map[string]time.Time{}
		}
		b.open[e.CameraID][fmt.Sprint(e.Data["alarm_id"])] = b.now()
	case e.Type == events.AlarmAcknowledged || e.Type == "alarm.resolved" || e.Type == "alarm.ended":
		// Someone has seen to it, or it is over.
		delete(b.open[e.CameraID], fmt.Sprint(e.Data["alarm_id"]))
		if len(b.open[e.CameraID]) == 0 {
			delete(b.open, e.CameraID)
		}
		return
	case strings.HasPrefix(e.Type, "camera.") || strings.HasPrefix(e.Type, "recording.") ||
		strings.HasPrefix(e.Type, "media.") || strings.HasPrefix(e.Type, "health.") || strings.HasPrefix(e.Type, "storage."):
		return
	}
	b.last[e.CameraID] = b.now()
}

// busy lists the busy cameras now.
func (b *busyCameras) busy() map[int64]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	out := map[int64]bool{}
	for cam, at := range b.last {
		if now.Sub(at) < busyFor {
			out[cam] = true
		} else {
			delete(b.last, cam)
		}
	}
	for cam, alarms := range b.open {
		for id, at := range alarms {
			if now.Sub(at) >= openFor {
				delete(alarms, id)
			}
		}
		if len(alarms) == 0 {
			delete(b.open, cam)
			continue
		}
		out[cam] = true
	}
	return out
}
