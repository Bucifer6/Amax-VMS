package alarms

import (
	"context"
	"log/slog"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Escalated is the event sent when an alarm has waited too long to be
// acknowledged. Rules can act on it (store.RuleAlarmEscalated).
const Escalated = store.RuleAlarmEscalated

// Escalations is what the escalator needs from the store.
type Escalations interface {
	EscalateAlarms(ctx context.Context, now time.Time) ([]store.Alarm, error)
}

// Escalator checks now and then for alarms nobody has acknowledged in
// the time the alarm settings give their priority, and escalates them:
// they are counted and noted, and an event goes out, so the app can
// make them stand out and rules can tell someone. The priority stays
// as it is (ISA-18.2).
type Escalator struct {
	Store Escalations
	Bus   *events.Bus
	Log   *slog.Logger
	// Every is how often alarms are checked; default 30 s.
	Every time.Duration
	// Now is the clock; default time.Now.
	Now func() time.Time
}

// Run checks alarms until ctx ends.
func (e *Escalator) Run(ctx context.Context) {
	every := e.Every
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Check(ctx)
		}
	}
}

// Check escalates the alarms that have waited too long, and returns them.
func (e *Escalator) Check(ctx context.Context) []store.Alarm {
	now := time.Now()
	if e.Now != nil {
		now = e.Now()
	}
	list, err := e.Store.EscalateAlarms(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			e.Log.Warn("alarms: cannot escalate alarms", "err", err)
		}
		return list
	}
	for _, a := range list {
		e.Log.Info("alarms: alarm escalated", "alarm", a.ID, "camera", a.CameraID, "kind", a.Kind, "priority", a.Priority, "escalations", a.Escalations)
		if e.Bus == nil {
			continue
		}
		data := map[string]any{
			"alarm_id":        a.ID,
			"kind":            a.Kind,
			"priority":        a.Priority,
			"escalations":     a.Escalations,
			"waiting_seconds": int64(now.Sub(a.Started) / time.Second),
			"started_at":      a.Started,
		}
		if a.Source != "" {
			data["source"] = a.Source
		}
		if a.ClaimedBy != "" {
			data["claimed_by"] = a.ClaimedBy
		}
		if a.Kind == store.RuleAlarmKind && a.RuleID != 0 {
			// Like the rule's other events, so rules skip it and cannot
			// loop on their own alarms.
			data["rule_id"] = a.RuleID
		}
		ev := events.New(Escalated, a.CameraID, data)
		ev.At = now.UTC()
		e.Bus.Publish(ev)
	}
	return list
}
