package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
)

// A session token that got out, days old, could shorten a camera's
// retention, turn its recording off or remove it, and so lose video that
// the shorter audit log and history retention already guard against
// (AUTH-1, qa-live). Changes that keep less video now ask for the
// password again, like the other step-ups; changes that keep as much or
// more, and everyday work on your own bookmarks, don't.
func TestVideoChangesAskForThePasswordAgain(t *testing.T) {
	s := newCameraAPI(t)
	s.Probe = func(_ context.Context, deviceURL, user, pass string) (onvif.DeviceInfo, []onvif.Profile, error) {
		return onvif.DeviceInfo{Manufacturer: "Avigilon", Model: "H5A", SerialNumber: deviceURL}, []onvif.Profile{
			{Token: "p1", Name: "Primary", Encoding: "H264", Width: 2048, Height: 1536, StreamURI: "rtsp://10.0.0.5/primary"},
			{Token: "p2", Name: "Secondary", Encoding: "H264", Width: 640, Height: 480, StreamURI: "rtsp://10.0.0.5/secondary"},
		}, nil
	}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	for _, addr := range []string{"10.0.0.5", "10.0.0.6", "10.0.0.7"} {
		if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": addr, "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
			t.Fatalf("add camera: %d %s", res.StatusCode, body)
		}
	}
	// Camera 1 records all the time, both streams, kept 60 days. Camera 2
	// records nights by the "Nights" schedule. Camera 3 records on motion.
	for path, body := range map[string]any{
		"/api/v1/cameras/1": map[string]any{"record_mode": "", "record_streams": "", "retention_days": 60},
		"/api/v1/cameras/3": map[string]any{"record_mode": "motion", "pre_event_seconds": 10, "post_event_seconds": 20},
	} {
		if res, b := do(t, ts, "PATCH", path, body); res.StatusCode != http.StatusOK {
			t.Fatalf("set up %s: %d %s", path, res.StatusCode, b)
		}
	}
	nights := map[string]any{"name": "Nights", "windows": []map[string]any{{"days": []int{}, "from": "18:00", "to": "07:00"}}}
	res, body := do(t, ts, "PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{nights}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("templates: %d %s", res.StatusCode, body)
	}
	var saved struct {
		Templates []struct{ ID, Name string }
	}
	json.Unmarshal(body, &saved)
	nightsID := saved.Templates[0].ID
	if res, b := do(t, ts, "PATCH", "/api/v1/cameras/2", map[string]any{"record_mode": "", "record_template": "Nights"}); res.StatusCode != http.StatusOK {
		t.Fatalf("camera 2 on Nights: %d %s", res.StatusCode, b)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "amy", "password": "operator password", "role": "operator"})
	stolen := loginAs(t, ts, "john", "admin password 1")
	amy := loginAs(t, ts, "amy", "operator password")
	at := time.Now().Add(-time.Hour).UTC()
	mark := func(tok string) string {
		t.Helper()
		res, b := doAs(t, ts, tok, "POST", "/api/v1/bookmarks", map[string]any{"camera_id": 1, "start": at, "note": "van"})
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("bookmark: %d %s", res.StatusCode, b)
		}
		var v struct{ ID int64 }
		json.Unmarshal(b, &v)
		return "/api/v1/bookmarks/" + itoa(v.ID)
	}
	incident := func(tok string, clip bool) (string, string) {
		t.Helper()
		res, b := doAs(t, ts, tok, "POST", "/api/v1/incidents", map[string]any{"title": "Fence"})
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("incident: %d %s", res.StatusCode, b)
		}
		var in struct{ ID int64 }
		json.Unmarshal(b, &in)
		path := "/api/v1/incidents/" + itoa(in.ID)
		item := map[string]any{"type": "note", "text": "Seen from the road"}
		if clip {
			item = map[string]any{"type": "clip", "camera_id": 1, "at": at, "end_at": at.Add(time.Minute)}
		}
		res, b = doAs(t, ts, tok, "POST", path+"/items", item)
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("incident item: %d %s", res.StatusCode, b)
		}
		var it struct{ ID int64 }
		json.Unmarshal(b, &it)
		return path, path + "/items/" + itoa(it.ID)
	}
	amysMark := mark(amy)
	johnsMark := mark(stolen)
	amysIncident, amysClip := incident(amy, true)
	notesOnly, _ := incident(stolen, false)
	johnsIncident, johnsClip := incident(stolen, true)

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago

	narrower := map[string]any{"name": "Nights", "id": nightsID, "windows": []map[string]any{{"days": []int{}, "from": "20:00", "to": "06:00"}}}
	wider := map[string]any{"name": "Nights", "id": nightsID, "windows": []map[string]any{{"days": []int{}, "from": "17:00", "to": "08:00"}}}
	weekend := map[string]any{"name": "Weekend", "windows": []map[string]any{{"days": []int{0, 6}, "from": "00:00", "to": "00:00"}}}
	asks := []struct {
		name, method, path string
		body               any
	}{
		{"shorten retention", "PATCH", "/api/v1/cameras/1", map[string]any{"retention_days": 1}},
		{"retention back to the shorter default", "PATCH", "/api/v1/cameras/1", map[string]any{"retention_days": 0}},
		{"keep all video fewer days", "PATCH", "/api/v1/cameras/1", map[string]any{"keep_all_days": 2}},
		{"turn recording off", "PATCH", "/api/v1/cameras/1", map[string]any{"recording_off": true}},
		{"record only the main stream", "PATCH", "/api/v1/cameras/1", map[string]any{"record_streams": "hi"}},
		{"record only on motion", "PATCH", "/api/v1/cameras/1", map[string]any{"record_mode": "motion"}},
		{"record only on detections", "PATCH", "/api/v1/cameras/3", map[string]any{"record_mode": "detections"}},
		{"keep less after each event", "PATCH", "/api/v1/cameras/3", map[string]any{"post_event_seconds": 5}},
		{"record only at night", "PATCH", "/api/v1/cameras/1", map[string]any{"record_schedule": map[string]any{"days": []int{}, "from": "18:00", "to": "07:00"}}},
		{"record by a schedule", "PATCH", "/api/v1/cameras/1", map[string]any{"record_template": "Nights"}},
		{"remove a camera", "DELETE", "/api/v1/cameras/1", nil},
		{"narrow a schedule in use", "PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{narrower}}},
		{"move a schedule's cameras to a narrower one", "PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{weekend}, "reassign": map[string]string{"Nights": "Weekend"}}},
		{"put cameras on the recording defaults", "POST", "/api/v1/cameras/recording-defaults", map[string]any{"cameras": []int64{1}}},
		{"remove someone else's bookmark", "DELETE", amysMark, nil},
		{"delete an incident that keeps video", "DELETE", amysIncident, nil},
		{"remove video someone else added to an incident", "DELETE", amysClip, nil},
	}
	for _, c := range asks {
		res, body := confirmAs(t, ts, stolen, c.method, c.path, c.body, "", "")
		if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) || !strings.Contains(string(body), `"two_factor_required":false`) {
			t.Errorf("%s with an old session and no password: %d %s, want 403 password_required", c.name, res.StatusCode, body)
		}
	}
	// Nothing changed.
	_, body = do(t, ts, "GET", "/api/v1/cameras/1", nil)
	for _, want := range []string{`"retention_days":60`, `"keep_all_days":0`, `"recording_off":false`, `"record_streams":""`, `"record_mode":""`, `"record_schedule":null`, `"record_template":""`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("camera 1 changed, want %s: %s", want, body)
		}
	}
	if _, body = do(t, ts, "GET", "/api/v1/recording-templates", nil); !strings.Contains(string(body), `"from":"18:00"`) {
		t.Errorf("Nights changed: %s", body)
	}
	if res, _ := do(t, ts, "GET", amysIncident, nil); res.StatusCode != http.StatusOK {
		t.Errorf("Amy's incident went: %d", res.StatusCode)
	}

	// What keeps as much video or more, and your own bookmarks, doesn't ask.
	fine := []struct {
		name, tok, method, path string
		body                    any
	}{
		{"rename", stolen, "PATCH", "/api/v1/cameras/1", map[string]any{"name": "North gate", "group": "Yard", "location": "Pole"}},
		{"keep longer", stolen, "PATCH", "/api/v1/cameras/1", map[string]any{"retention_days": 90}},
		{"same retention as the default", stolen, "PATCH", "/api/v1/cameras/2", map[string]any{"retention_days": 30}},
		{"keep all video longer than it is kept", stolen, "PATCH", "/api/v1/cameras/2", map[string]any{"keep_all_days": 45}},
		{"record on events with more around them", stolen, "PATCH", "/api/v1/cameras/3", map[string]any{"pre_event_seconds": 20, "post_event_seconds": 30}},
		{"record all the time", stolen, "PATCH", "/api/v1/cameras/3", map[string]any{"record_mode": ""}},
		{"widen a schedule", stolen, "PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{wider, weekend}}},
		{"rename a schedule", stolen, "PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{map[string]any{"name": "Evenings", "id": nightsID, "windows": wider["windows"]}, weekend}}},
		{"record a wider schedule", stolen, "PATCH", "/api/v1/cameras/2", map[string]any{"record_template": "", "record_schedule": nil}},
		{"remove your own bookmark", stolen, "DELETE", johnsMark, nil},
		{"remove your own bookmark as an operator", amy, "DELETE", mark(amy), nil},
		{"remove your own video from an incident", stolen, "DELETE", johnsClip, nil},
		{"delete an incident that keeps no video", stolen, "DELETE", notesOnly, nil},
	}
	for _, c := range fine {
		if res, body := confirmAs(t, ts, c.tok, c.method, c.path, c.body, "", ""); res.StatusCode >= 300 {
			t.Errorf("%s with an old session and no password: %d %s, want it done", c.name, res.StatusCode, body)
		}
	}
	// Camera 3 records all the time now, so the defaults keep less there,
	// while cameras already on them change nothing and don't ask.
	if res, body := confirmAs(t, ts, stolen, "POST", "/api/v1/cameras/recording-defaults", map[string]any{"cameras": []int64{3}}, "", ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("recording defaults for a camera that records all the time: %d %s", res.StatusCode, body)
	}

	// With the password, each is done.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/api/v1/cameras/1", map[string]any{"retention_days": 7, "recording_off": true}},
		{"PUT", "/api/v1/recording-templates", map[string]any{"templates": []any{weekend}, "reassign": map[string]string{"Evenings": "Weekend"}}},
		{"DELETE", amysClip, nil},
		{"DELETE", amysMark, nil},
		{"DELETE", johnsIncident, nil},
		{"DELETE", amysIncident, nil},
		{"POST", "/api/v1/cameras/recording-defaults", nil},
		{"DELETE", "/api/v1/cameras/2", nil},
	} {
		if res, body := confirmAs(t, ts, stolen, c.method, c.path, c.body, "admin password 1", ""); res.StatusCode >= 300 {
			t.Errorf("%s %s with the password: %d %s", c.method, c.path, res.StatusCode, body)
		}
	}
	if _, body = do(t, ts, "GET", "/api/v1/cameras/1", nil); !strings.Contains(string(body), `"retention_days":7`) {
		t.Errorf("camera 1 not changed with the password: %s", body)
	}
}
