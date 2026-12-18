package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewCameraRecordsOnMotion(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var cam struct {
		RecordMode    string `json:"record_mode"`
		RecordStreams string `json:"record_streams"`
		Analytics     *struct {
			Motion  bool `json:"motion"`
			Objects bool `json:"objects"`
		} `json:"analytics"`
	}
	if err := json.Unmarshal(body, &cam); err != nil {
		t.Fatal(err)
	}
	if cam.RecordMode != "motion" || cam.RecordStreams != "hi" || cam.Analytics == nil || !cam.Analytics.Motion || !cam.Analytics.Objects {
		t.Fatalf("new camera defaults: %s", body)
	}

	// Back to continuous, both streams, no analytics; then the defaults again.
	res, body = do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_mode": "", "record_streams": "", "analytics": nil, "pre_event_seconds": 5, "post_event_seconds": 60})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d %s", res.StatusCode, body)
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"record_mode": "sometimes"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad mode: %d", res.StatusCode)
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"post_event_seconds": 9999}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad buffer: %d", res.StatusCode)
	}
	res, body = do(t, ts, "POST", "/api/v1/cameras/recording-defaults", nil)
	if res.StatusCode != http.StatusOK || string(body) != `{"cameras":[1]}`+"\n" {
		t.Fatalf("defaults: %d %s", res.StatusCode, body)
	}
	_, body = do(t, ts, "GET", "/api/v1/cameras/1", nil)
	var got struct {
		RecordMode    string `json:"record_mode"`
		RecordStreams string `json:"record_streams"`
		Pre           int    `json:"pre_event_seconds"`
		Analytics     *struct {
			Motion bool `json:"motion"`
		} `json:"analytics"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.RecordMode != "motion" || got.RecordStreams != "hi" || got.Analytics == nil || !got.Analytics.Motion || got.Pre != 5 {
		t.Fatalf("after defaults: %s", body)
	}
	if res, _ := do(t, ts, "POST", "/api/v1/cameras/recording-defaults", map[string]any{"cameras": []int{7}}); res.StatusCode != http.StatusOK {
		t.Errorf("unknown camera: %d", res.StatusCode)
	}
}

// A camera whose own analytics left people and vehicles off only ever
// outlined motion; the defaults turn looking for them on, when the
// server can.
func TestRecordingDefaultsLookForPeopleAndVehicles(t *testing.T) {
	for _, can := range []bool{true, false} {
		api := newCameraAPI(t)
		api.ObjectDetection = can
		ts := httptest.NewTLSServer(api.Handler())
		t.Cleanup(ts.Close)
		if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
			t.Fatalf("add: %d %s", res.StatusCode, body)
		}
		if res, body := do(t, ts, "PATCH", "/api/v1/cameras/1", map[string]any{"analytics": map[string]any{"motion": false, "objects": false, "sensitivity": 5, "zones": []any{}}}); res.StatusCode != http.StatusOK {
			t.Fatalf("patch: %d %s", res.StatusCode, body)
		}
		if res, body := do(t, ts, "POST", "/api/v1/cameras/recording-defaults", nil); res.StatusCode != http.StatusOK {
			t.Fatalf("defaults: %d %s", res.StatusCode, body)
		}
		_, body := do(t, ts, "GET", "/api/v1/cameras/1", nil)
		var got struct {
			Analytics *struct {
				Motion  bool `json:"motion"`
				Objects bool `json:"objects"`
			} `json:"analytics"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if got.Analytics == nil || !got.Analytics.Motion || got.Analytics.Objects != can {
			t.Errorf("server can detect %v: %s", can, body)
		}
	}
}
