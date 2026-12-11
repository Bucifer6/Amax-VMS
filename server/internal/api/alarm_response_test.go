package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestAlarmResponseAPI(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	a, _, _ := api.Store.StartAlarm(ctx, 1, "person", "", time.Now().Add(-time.Minute))
	rule := store.Rule{Name: "Gate", Enabled: true, When: store.RuleTrigger{Event: store.RuleAlarmStarts},
		Actions: []store.RuleAction{{Type: store.ActionBookmark}}, Plan: []string{"Check the gate", "Call the keyholder"}}
	if err := api.Store.SaveRule(ctx, &rule); err != nil {
		t.Fatal(err)
	}
	api.Store.SetAlarmRule(ctx, a.ID, rule.ID)

	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	path := "/api/v1/alarms/1"

	if res, _ := doAs(t, ts, guard, "POST", path+"/claim", nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer claim: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, op, "POST", path+"/claim", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"claimed_by":"op"`) {
		t.Fatalf("claim: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, op, "POST", path+"/notes", map[string]string{"text": "Guard sent"}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"by":"op"`) {
		t.Fatalf("note: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, op, "POST", path+"/notes", map[string]string{"text": " "}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty note: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/alarms/99/notes", map[string]string{"text": "x"}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("note on missing alarm: %d", res.StatusCode)
	}

	res, body := doAs(t, ts, guard, "GET", path, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"plan":["Check the gate","Call the keyholder"]`) ||
		!strings.Contains(string(body), `"text":"Guard sent"`) {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}

	// Acknowledging with a note keeps the note; then the alarm can't be claimed.
	if res, body := doAs(t, ts, op, "POST", path+"/ack", map[string]string{"note": "All clear"}); res.StatusCode != http.StatusOK {
		t.Fatalf("ack: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, guard, "GET", path, nil)
	if !strings.Contains(string(body), `"text":"All clear"`) {
		t.Fatalf("ack note missing: %s", body)
	}
	if res, _ := doAs(t, ts, op, "POST", path+"/claim", nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("claim after ack: %d", res.StatusCode)
	}
}
