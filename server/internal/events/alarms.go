package events

import (
	"maps"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Alarm events sent from more than one place.
const (
	AlarmStarted      = "alarm.started"
	AlarmAcknowledged = "alarm.acknowledged"
)

// PublishAlarmStarted announces that alarm a started, at at (now when
// zero), with data as the alarm.started event's data. Everything that
// starts alarms announces them with it.
//
// An alarm the server acknowledged as it started (the alarm settings'
// auto_acknowledge) says so in alarm.started, with
// data.auto_acknowledged true and data.acked_by, and is then announced
// with alarm.acknowledged, as an operator's acknowledgement is, with
// data.by and data.automatic true. So open apps, old ones too, never
// keep it waiting. A nil bus does nothing.
func (b *Bus) PublishAlarmStarted(a store.Alarm, at time.Time, data map[string]any) {
	if b == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	if a.AutoAcknowledged {
		data = maps.Clone(data)
		if data == nil {
			data = map[string]any{}
		}
		data["auto_acknowledged"] = true
		data["acked_by"] = a.AckedBy
	}
	started := New(AlarmStarted, a.CameraID, data)
	started.At = at.UTC()
	b.Publish(started)
	if !a.AutoAcknowledged {
		return
	}
	ack := map[string]any{"alarm_id": a.ID, "kind": a.Kind, "priority": a.Priority, "by": a.AckedBy, "automatic": true}
	// As the start says them: rules skip the events of their own alarms.
	for _, k := range []string{"source", "rule_id"} {
		if v, ok := data[k]; ok {
			ack[k] = v
		}
	}
	acked := New(AlarmAcknowledged, a.CameraID, ack)
	acked.At = started.At
	b.Publish(acked)
}
