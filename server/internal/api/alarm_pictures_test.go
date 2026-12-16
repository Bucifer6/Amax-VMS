package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/alarms"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// An alarm's picture is for whoever may see the alarm, and its alarm
// says it has one.
func TestAlarmPictureAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	onA := at.start(t, "Yard", at.camA, "tamper")
	onB := at.start(t, "Gate", at.camB, "tamper")
	bare := at.start(t, "Door", at.camB, "intruder")
	taken := time.Date(2026, 12, 15, 14, 2, 10, 123e6, time.UTC)
	for id, cam := range map[int64]int64{onA: at.camA, onB: at.camB} {
		if _, got, err := at.api.Store.SaveAlarmPicture(ctx, cam, taken, []byte(fmt.Sprintf("jpeg %d", id)), []int64{id}); len(got) != 1 || err != nil {
			t.Fatalf("save: %v %v", got, err)
		}
	}

	path := func(id int64) string { return fmt.Sprintf("/api/v1/alarms/%d/picture", id) }
	res, body := doAs(t, ts, at.guard, "GET", path(onA), nil)
	if res.StatusCode != http.StatusOK || string(body) != fmt.Sprintf("jpeg %d", onA) ||
		res.Header.Get("Content-Type") != "image/jpeg" || res.Header.Get("Cache-Control") != "private, max-age=86400" ||
		res.Header.Get("X-Taken-At") != "2026-12-15T14:02:10.123Z" {
		t.Fatalf("viewer: %d %v %s", res.StatusCode, res.Header, body)
	}
	// Someone limited to camera B gets B's, and A's is not there for them.
	if res, _ := doAs(t, ts, at.limited, "GET", path(onB), nil); res.StatusCode != http.StatusOK {
		t.Fatalf("limited, own camera: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, at.limited, "GET", path(onA), nil); res.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "no such alarm") {
		t.Fatalf("limited, other camera: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, at.guard, "GET", path(bare), nil); res.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "no picture") {
		t.Fatalf("no picture: %d %s", res.StatusCode, body)
	}
	for p, want := range map[string]int{path(99999): http.StatusNotFound, "/api/v1/alarms/x/picture": http.StatusBadRequest} {
		if res, _ := doAs(t, ts, at.guard, "GET", p, nil); res.StatusCode != want {
			t.Errorf("%s: %d, want %d", p, res.StatusCode, want)
		}
	}
	if res, _ := doAs(t, ts, "", "GET", path(onA), nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", res.StatusCode)
	}

	// Alarms say whether they have a picture.
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", onA), nil)
	if a := decodeAlarm(t, body); !a.HasPicture {
		t.Fatalf("one alarm: %s", body)
	}
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms?camera=%d", at.camB), nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"id":%d,`, onB)) || strings.Count(string(body), `"has_picture":true`) != 1 ||
		strings.Count(string(body), `"has_picture":false`) != 1 {
		t.Fatalf("list: %s", body)
	}
	// Viewers hear when a picture arrives.
	if !forViewers(alarms.Picture) {
		t.Fatal("alarm.picture is not sent to viewers")
	}
}

// Alarm settings can name kinds the server acknowledges as they start.
// Such an alarm is acknowledged by "Automatic", says so in its history,
// and is announced as started and acknowledged.
func TestAutoAcknowledgeAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	if res, body := doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", map[string]any{"auto_acknowledge": []string{"motion"}}); res.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(body), "motion needs no acknowledging") {
		t.Fatalf("motion: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, at.op, "PUT", "/api/v1/alarm-settings", map[string]any{"auto_acknowledge": []string{"manual"}}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("operator: %d", res.StatusCode)
	}
	_, body := doAs(t, ts, at.guard, "GET", "/api/v1/alarm-settings", nil)
	if !strings.Contains(string(body), `"auto_acknowledge":[]`) {
		t.Fatalf("default: %s", body)
	}
	res, body := doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", map[string]any{"auto_acknowledge": []string{" Manual "}})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"auto_acknowledge":["manual"]`) {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	at.event(t, AlarmSettingsChanged)
	_, body = doAs(t, ts, at.guard, "GET", "/api/v1/alarm-settings", nil)
	if !strings.Contains(string(body), `"auto_acknowledge":["manual"]`) {
		t.Fatalf("read back: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit?action=settings.alarms", nil)
	if !strings.Contains(string(body), "acknowledged automatically: manual") {
		t.Fatalf("audit: %s", body)
	}
	// An app from before auto_acknowledge saves the other settings
	// without it (or with null): the kinds stay. [] empties the list.
	for _, put := range []map[string]any{
		{"auto_acknowledge": nil},
		{"priorities": map[string]int{"manual": 3}, "require_disposition": false},
	} {
		res, body = doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", put)
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"auto_acknowledge":["manual"]`) {
			t.Fatalf("put %v: %d %s", put, res.StatusCode, body)
		}
		at.event(t, AlarmSettingsChanged)
	}
	if _, body = doAs(t, ts, at.guard, "GET", "/api/v1/alarm-settings", nil); !strings.Contains(string(body), `"manual":3`) ||
		!strings.Contains(string(body), `"auto_acknowledge":["manual"]`) {
		t.Fatalf("after an old app's save: %s", body)
	}
	res, body = doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", map[string]any{"auto_acknowledge": []string{}})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"auto_acknowledge":[]`) {
		t.Fatalf("emptied: %d %s", res.StatusCode, body)
	}
	at.event(t, AlarmSettingsChanged)
	res, body = doAs(t, ts, token, "PUT", "/api/v1/alarm-settings", map[string]any{"auto_acknowledge": []string{"manual"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"auto_acknowledge":["manual"]`) {
		t.Fatalf("again: %d %s", res.StatusCode, body)
	}
	at.event(t, AlarmSettingsChanged)

	res, body = doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/cameras/%d/alarm", at.camA), map[string]string{"note": "Help"})
	a := decodeAlarm(t, body)
	if res.StatusCode != http.StatusCreated || !a.AutoAcknowledged || a.AckedBy != store.AutoAckBy || a.State != store.AlarmAcknowledged {
		t.Fatalf("raise: %d %s", res.StatusCode, body)
	}
	started := at.event(t, "alarm.started")
	if started.Data["alarm_id"] != a.ID || started.Data["auto_acknowledged"] != true || started.Data["acked_by"] != store.AutoAckBy {
		t.Fatalf("started: %+v", started)
	}
	acked := at.event(t, AlarmAcked)
	if acked.Data["alarm_id"] != a.ID || acked.Data["by"] != store.AutoAckBy || acked.Data["automatic"] != true ||
		acked.Data["priority"] != store.PriorityCritical || acked.CameraID != at.camA || !acked.At.Equal(started.At) {
		t.Fatalf("acknowledged: %+v", acked)
	}
	_, body = doAs(t, ts, at.guard, "GET", fmt.Sprintf("/api/v1/alarms/%d", a.ID), nil)
	got := decodeAlarm(t, body)
	if !got.AutoAcknowledged || len(got.History) != 1 || got.History[0].Action != store.AlarmActionAcknowledged ||
		got.History[0].By != store.AutoAckBy || got.History[0].Detail != store.AutoAckDetail {
		t.Fatalf("history: %s", body)
	}
	// It is in the history, never in the queue.
	_, body = doAs(t, ts, at.op, "GET", "/api/v1/alarms?unacked=true", nil)
	if strings.Contains(string(body), fmt.Sprintf(`"id":%d,`, a.ID)) {
		t.Fatalf("queue: %s", body)
	}
	_, body = doAs(t, ts, at.op, "GET", "/api/v1/alarms?state=acknowledged", nil)
	if !strings.Contains(string(body), fmt.Sprintf(`"id":%d,`, a.ID)) {
		t.Fatalf("acknowledged list: %s", body)
	}
	// Other kinds wait as before, and are announced as before.
	other := at.start(t, "Yard", at.camA, "tamper")
	_, body = doAs(t, ts, at.op, "GET", fmt.Sprintf("/api/v1/alarms/%d", other), nil)
	if o := decodeAlarm(t, body); o.AutoAcknowledged || o.State != store.AlarmWaiting {
		t.Fatalf("other kind: %s", body)
	}
}

// Alarm starts from every source go through one announcer: it marks an
// automatic acknowledgement and announces it, carrying the rule that
// raised the alarm so rules skip it.
func TestPublishAlarmStarted(t *testing.T) {
	bus := &events.Bus{}
	seen, stop := bus.Subscribe(8)
	defer stop()
	at := time.Date(2026, 12, 15, 14, 2, 10, 0, time.UTC)
	plain := store.Alarm{ID: 1, CameraID: 2, Kind: "tamper", Priority: 3}
	bus.PublishAlarmStarted(plain, at, map[string]any{"alarm_id": int64(1)})
	if e := <-seen; e.Type != "alarm.started" || !e.At.Equal(at) || e.Data["auto_acknowledged"] != nil {
		t.Fatalf("plain: %+v", e)
	}
	auto := store.Alarm{ID: 3, CameraID: 2, Kind: "rule", Priority: 3, AckedBy: store.AutoAckBy, AutoAcknowledged: true}
	data := map[string]any{"alarm_id": int64(3), "rule_id": int64(9), "source": "Gate rule"}
	bus.PublishAlarmStarted(auto, at, data)
	if data["auto_acknowledged"] != nil {
		t.Fatal("the caller's data changed")
	}
	if e := <-seen; e.Type != "alarm.started" || e.Data["auto_acknowledged"] != true || e.Data["acked_by"] != store.AutoAckBy {
		t.Fatalf("auto started: %+v", e)
	}
	if e := <-seen; e.Type != AlarmAcked || e.Data["rule_id"] != int64(9) || e.Data["source"] != "Gate rule" || e.Data["automatic"] != true || !e.At.Equal(at) {
		t.Fatalf("auto acknowledged: %+v", e)
	}
	var none *events.Bus
	none.PublishAlarmStarted(auto, at, nil) // no events: nothing happens
}
