package rules

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeMQTT struct {
	mu   sync.Mutex
	sent []string
}

func (m *fakeMQTT) Publish(_ context.Context, id int64, topic string, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, topic+" "+string(payload))
	return nil
}

type fakeRecorder struct {
	mu  sync.Mutex
	got []string
}

func (r *fakeRecorder) RecordFor(id int64, d time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, d.String())
	_ = id
	return nil
}

func TestButtonsTimesDataAndNewActions(t *testing.T) {
	type call struct{ method, path, body, ctype, auth string }
	var mu sync.Mutex
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.RequestURI(), string(b), r.Header.Get("Content-Type"), r.Header.Get("Authorization")})
		mu.Unlock()
	}))
	defer srv.Close()

	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: `Gate "A"`}, 2: {ID: 2, Name: "Yard"}},
		rules: []store.Rule{
			{ID: 1, Name: "Open barrier", Enabled: true,
				When: store.RuleTrigger{Event: store.RuleButton, Cameras: []int64{1}},
				Actions: []store.RuleAction{{Type: store.ActionHTTP, Method: "POST", URL: srv.URL + "/barrier?cam={camera_id}",
					Body: `{"who": "{event}", "camera": "{camera}"}`, Headers: map[string]string{"Authorization": "Bearer x"}}}},
			{ID: 2, Name: "Other button", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleButton},
				Actions: []store.RuleAction{{Type: store.ActionHTTP, Method: "GET", URL: srv.URL + "/other"}}},
			{ID: 3, Name: "Evening", Enabled: true,
				When: store.RuleTrigger{Event: store.RuleTime, Times: []string{"18:00"}, Cameras: []int64{2},
					Schedule: &store.RuleSchedule{Days: []int{1, 2, 3, 4, 5}, From: "00:00", To: "00:00"}},
				Actions: []store.RuleAction{{Type: store.ActionMQTT, IntegrationID: 4, Topic: "site/{rule}"}, {Type: store.ActionRecord, Seconds: 120}}},
			{ID: 4, Name: "Watch plate", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleData, Sources: []int64{7}, Match: "ab12"},
				Actions: []store.RuleAction{{Type: store.ActionMQTT, IntegrationID: 4, Topic: "lpr", Body: "plate {text}"}, {Type: store.ActionSetPoint, PointID: 5, State: store.PointActive}}},
		},
	}
	mq := &fakeMQTT{}
	rec := &fakeRecorder{}
	var setPoints []string
	e := &Engine{Store: st, Bus: &events.Bus{}, Log: slog.New(slog.DiscardHandler), MQTT: mq,
		SetPoint: func(_ context.Context, id int64, state string) error {
			mu.Lock()
			setPoints = append(setPoints, state)
			mu.Unlock()
			return nil
		}}
	e.SetRecorder(rec)
	ctx := context.Background()

	// A press runs its own rule only.
	e.Handle(ctx, events.New(store.RuleButton, 1, map[string]any{OnlyRule: int64(1), "name": "Open barrier", "user": "jo"}))
	e.Wait()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	c := calls[0]
	if c.method != "POST" || c.path != "/barrier?cam=1" || c.ctype != "application/json" || c.auth != "Bearer x" {
		t.Errorf("call %+v", c)
	}
	if c.body != `{"who": "\"Open barrier\" pressed by jo", "camera": "Gate \"A\""}` {
		t.Errorf("body %s", c.body)
	}

	// Timed rules run on their days only.
	loc := time.UTC
	e.Tick(ctx, time.Date(2026, 12, 13, 18, 0, 0, 0, loc)) // Sunday
	e.Tick(ctx, time.Date(2026, 12, 14, 17, 59, 0, 0, loc))
	e.Wait()
	if len(mq.sent) != 0 || len(rec.got) != 0 {
		t.Fatalf("ran off its days or times: %v %v", mq.sent, rec.got)
	}
	e.Tick(ctx, time.Date(2026, 12, 14, 18, 0, 0, 0, loc)) // Monday
	e.Wait()
	if len(mq.sent) != 1 || mq.sent[0] != `site/Evening {"rule": "Evening", "event": "Timed rule at 18:00", "camera_id": "2", "time": "2026-12-14T18:00:00Z"}` {
		t.Errorf("mqtt %q", mq.sent)
	}
	if len(rec.got) != 1 || rec.got[0] != "2m0s" {
		t.Errorf("record %v", rec.got)
	}

	// Data rules match source and text.
	e.Handle(ctx, events.New(store.RuleData, 0, map[string]any{"source_id": int64(8), "text": "AB12CDE"}))
	e.Handle(ctx, events.New(store.RuleData, 0, map[string]any{"source_id": int64(7), "text": "XY99ZZZ"}))
	e.Wait()
	if len(mq.sent) != 1 {
		t.Fatalf("unmatched data ran a rule: %q", mq.sent)
	}
	e.Handle(ctx, events.New(store.RuleData, 0, map[string]any{"source_id": int64(7), "source": "LPR", "text": "AB12CDE", "cameras": []int64{2}}))
	e.Wait()
	if len(mq.sent) != 2 || mq.sent[1] != "lpr plate AB12CDE" {
		t.Errorf("mqtt %q", mq.sent)
	}
	if len(setPoints) != 1 || setPoints[0] != store.PointActive {
		t.Errorf("set points %v", setPoints)
	}
}
