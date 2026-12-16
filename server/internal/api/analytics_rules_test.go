package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A rule switched off, with a timeout and its own sensitivity, stays so
// when an older app saves the camera without those fields; the app that
// knows them can change them.
func TestCameraPatchKeepsRuleFields(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	p := fmt.Sprintf("/api/v1/cameras/%d", c.ID)
	rules := func(body []byte) []store.AnalyticsRule {
		t.Helper()
		var cam store.Camera
		if err := json.Unmarshal(body, &cam); err != nil || cam.Analytics == nil {
			t.Fatalf("camera %s (%v)", body, err)
		}
		return cam.Analytics.Rules
	}
	res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"objects": true, "rules": []any{
		map[string]any{"name": "Day activity", "type": "intrusion", "count": 2, "seconds": 5, "off": true, "timeout_seconds": 120, "sensitivity": 7},
	}}})
	if r := rules(body); res.StatusCode != http.StatusOK || len(r) != 1 || !r[0].Off || r[0].TimeoutSeconds != 120 || r[0].Sensitivity != 7 || r[0].Count != 2 || r[0].Seconds != 5 {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	// An older app sends the rule as it knows it.
	res, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"objects": true, "rules": []any{
		map[string]any{"name": "Day activity", "type": "intrusion", "targets": []string{}, "area": []any{}, "seconds": 5, "count": 2, "colour": ""},
	}}})
	if r := rules(body); res.StatusCode != http.StatusOK || !r[0].Off || r[0].TimeoutSeconds != 120 || r[0].Sensitivity != 7 {
		t.Errorf("older app's save switched it on or reset it: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"objects": true, "rules": []any{
		map[string]any{"name": "Day activity", "type": "intrusion", "off": false, "timeout_seconds": 0, "sensitivity": 0},
	}}})
	if r := rules(body); res.StatusCode != http.StatusOK || r[0].Off || r[0].TimeoutSeconds != 0 || r[0].Sensitivity != 0 {
		t.Errorf("switching on: %d %s", res.StatusCode, body)
	}
	for _, bad := range []map[string]any{{"timeout_seconds": 5}, {"timeout_seconds": 86401}, {"sensitivity": 11}} {
		bad["type"] = "intrusion"
		if res, body := doAs(t, ts, token, "PATCH", p, map[string]any{"analytics": map[string]any{"objects": true, "rules": []any{bad}}}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, res.StatusCode, body)
		}
	}
}
