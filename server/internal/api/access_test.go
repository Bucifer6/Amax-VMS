package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestCameraAccess(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()

	// Three cameras: two in "Site A" (one in a subgroup), one in "Site B".
	var ids []int64
	for i, g := range []string{"Site A", "Site A/Car park", "Site B"} {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i+1), Group: g}
		if err := s.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	a, b := ids[0], ids[2]

	// A guard limited to Site A, an operator limited to one camera.
	res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{" Site A "}}})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"groups":["Site A"]`) {
		t.Fatalf("add limited user: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "op", "password": "operator password 1", "role": "operator"}); res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"camera_access":null`) {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	var users struct{ Users []store.User }
	_, body = doAs(t, ts, token, "GET", "/api/v1/users", nil)
	json.Unmarshal(body, &users)
	opID := users.Users[0].ID
	if users.Users[0].Username != "op" {
		opID = users.Users[1].ID
	}
	if res, body := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/users/%d", opID), map[string]any{"camera_access": map[string]any{"cameras": []int64{b, b}}}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"cameras":[%d]`, b)) {
		t.Fatalf("limit op: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/users/%d", opID), map[string]any{"camera_access": map[string]any{"cameras": []int64{-1}}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad camera id: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/users/%d", opID), map[string]any{"camera_access": map[string]any{"groups": []string{"a//b"}}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad group: %d", res.StatusCode)
	}

	guard := loginAs(t, ts, "guard", "viewer password 1")
	op := loginAs(t, ts, "op", "operator password 1")

	// Camera list and single cameras.
	_, body = doAs(t, ts, guard, "GET", "/api/v1/cameras", nil)
	var list struct{ Cameras []store.Camera }
	json.Unmarshal(body, &list)
	if len(list.Cameras) != 2 {
		t.Errorf("guard sees %d cameras, want 2: %s", len(list.Cameras), body)
	}
	if res, _ := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/cameras/%d", b), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("guard gets Site B camera: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/cameras/%d", a), nil); res.StatusCode != http.StatusOK {
		t.Errorf("guard gets Site A camera: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/cameras", nil)
	json.Unmarshal(body, &list)
	if len(list.Cameras) != 3 {
		t.Errorf("admin sees %d cameras", len(list.Cameras))
	}

	// Alarms: lists and acknowledging.
	alA, _, _ := s.Store.StartAlarm(ctx, a, "motion", "", time.Now().Add(-time.Minute))
	alB, _, _ := s.Store.StartAlarm(ctx, b, "tamper", "", time.Now().Add(-time.Minute))
	_, body = doAs(t, ts, guard, "GET", "/api/v1/alarms", nil)
	if strings.Contains(string(body), "tamper") || !strings.Contains(string(body), "motion") {
		t.Errorf("guard alarms: %s", body)
	}
	if res, _ := doAs(t, ts, op, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", alA.ID), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("op acks a camera they can't see: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, op, "POST", fmt.Sprintf("/api/v1/alarms/%d/ack", alB.ID), nil); res.StatusCode != http.StatusOK {
		t.Errorf("op acks own camera: %d %s", res.StatusCode, body)
	}

	// Bookmarks.
	start := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/bookmarks", map[string]any{"camera_id": a, "start": start, "note": "x"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("op bookmarks a hidden camera: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/bookmarks", map[string]any{"camera_id": b, "start": start, "note": "site b note"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("admin bookmark: %d %s", res.StatusCode, body)
	}
	if _, body := doAs(t, ts, guard, "GET", "/api/v1/bookmarks", nil); strings.Contains(string(body), "site b note") {
		t.Errorf("guard sees Site B bookmark: %s", body)
	}
	if _, body := doAs(t, ts, op, "GET", "/api/v1/bookmarks", nil); !strings.Contains(string(body), "site b note") {
		t.Errorf("op misses own camera's bookmark: %s", body)
	}

	// Export and PTZ answer as if the camera wasn't there.
	if res, _ := doAs(t, ts, op, "GET", fmt.Sprintf("/api/v1/cameras/%d/export?start=%s&end=%s", a, start, time.Now().UTC().Format(time.RFC3339)), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("op exports hidden camera: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "GET", fmt.Sprintf("/api/v1/cameras/%d/ptz", a), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("op PTZ on hidden camera: %d", res.StatusCode)
	}

	// Maps keep only the cameras the user sees.
	_, body = doAs(t, ts, token, "POST", "/api/v1/maps", map[string]any{"name": "Plan"})
	var m store.Map
	json.Unmarshal(body, &m)
	if res, body := doAs(t, ts, token, "PUT", fmt.Sprintf("/api/v1/maps/%d", m.ID), map[string]any{"layout": map[string]any{"cameras": []map[string]any{{"camera_id": a, "x": 0.1, "y": 0.1}, {"camera_id": b, "x": 0.5, "y": 0.5}}}}); res.StatusCode != http.StatusOK {
		t.Fatalf("map layout: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/maps/%d", m.ID), nil)
	json.Unmarshal(body, &m)
	if m.Layout == nil || len(m.Layout.Cameras) != 1 || m.Layout.Cameras[0].CameraID != a {
		t.Errorf("guard map: %s", body)
	}

	// Video: MediaMTX asks before it serves a path.
	auth := httptest.NewServer(s.MediaAuthHandler())
	defer auth.Close()
	ask := func(tok, path string) int {
		b, _ := json.Marshal(map[string]string{"ip": "10.0.0.9", "token": tok, "action": "read", "path": path})
		res, err := http.Post(auth.URL, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, c := range []struct {
		tok, path string
		want      int
	}{
		{guard, fmt.Sprintf("cam%d_hi", a), 200},
		{guard, fmt.Sprintf("cam%d_lo", ids[1]), 200},
		{guard, fmt.Sprintf("cam%d_hi", b), 401},
		{guard, "other", 401},
		{op, fmt.Sprintf("cam%d_web", b), 200},
		{op, fmt.Sprintf("cam%d_web", a), 401},
		{token, "other", 200},
	} {
		if got := ask(c.tok, c.path); got != c.want {
			t.Errorf("media %s: %d, want %d", c.path, got, c.want)
		}
	}

	// Clearing the list gives every camera again.
	if res, body := doAs(t, ts, token, "PATCH", fmt.Sprintf("/api/v1/users/%d", opID), map[string]any{"camera_access": nil}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"camera_access":null`) {
		t.Fatalf("clear: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, op, "GET", "/api/v1/cameras", nil)
	json.Unmarshal(body, &list)
	if len(list.Cameras) != 3 {
		t.Errorf("op after clear sees %d", len(list.Cameras))
	}
}

func TestEventStreamCameraAccess(t *testing.T) {
	api := newCameraAPI(t)
	api.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	a := store.Camera{Name: "a", DeviceURL: "http://10.0.0.1/onvif/device_service", Group: "Site A"}
	b := store.Camera{Name: "b", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site B"}
	api.Store.AddCamera(ctx, &a)
	api.Store.AddCamera(ctx, &b)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}})
	guard := openStream(t, ts, loginAs(t, ts, "guard", "viewer password 1"))

	api.publish("alarm.started", b.ID, nil)
	api.publish("alarm.ended", a.ID, nil)
	api.publish(MapChanged, 0, nil)
	// Moving camera a out of Site A takes it away: the guard hears it as removed.
	g := "Site C"
	api.Store.UpdateCamera(ctx, a.ID, store.CameraUpdate{Group: &g})
	api.publish(events.CameraChanged, a.ID, nil)
	api.publish("alarm.started", a.ID, nil)
	api.publish(events.CameraOnline, 0, nil)
	if got := readEvents(t, guard, 4); strings.Join(got, ",") != "alarm.ended,map.changed,camera.removed,camera.online" {
		t.Errorf("guard stream = %v", got)
	}
}

func TestEventStreamEndsWhenUserIsDisabled(t *testing.T) {
	old := streamRecheck
	streamRecheck = 50 * time.Millisecond
	t.Cleanup(func() { streamRecheck = old })
	api := newCameraAPI(t)
	api.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := openStream(t, ts, loginAs(t, ts, "guard", "viewer password 1"))
	u, _ := api.Store.Users(ctx)
	off := true
	if _, err := api.Store.UpdateUser(ctx, u[0].ID, store.UserUpdate{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	api.publish(events.CameraOnline, 0, nil)
	if got := readEvents(t, guard, 1); len(got) != 0 {
		t.Errorf("a disabled user still gets events: %v", got)
	}
}

// A user added with a bad camera access list must not be created at all:
// before, the account was saved with access to every camera and only
// then was the list refused, so a 400 left behind an account that could
// sign in and watch everything, with nothing in the audit log.
func TestAddUserWithBadAccessCreatesNoAccount(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	c := store.Camera{Name: "Gate", DeviceURL: "http://10.0.0.1/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &c); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		access map[string]any
	}{
		{"empty group", map[string]any{"groups": []string{""}}},
		{"camera id 0", map[string]any{"cameras": []int64{0}}},
		{"group with an empty part", map[string]any{"groups": []string{"a//b"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer", "camera_access": tc.access})
			if res.StatusCode != http.StatusBadRequest {
				t.Fatalf("bad access: %d %s, want 400", res.StatusCode, body)
			}
			if _, err := s.Store.UserByName(ctx, "guard"); err == nil {
				t.Fatal("the refused user was created anyway")
			}
			res, body = doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "viewer password 1"})
			if res.StatusCode != http.StatusUnauthorized {
				t.Errorf("the refused user can sign in: %d %s", res.StatusCode, body)
			}
		})
	}
	// With a good list the account is saved with it, in one step.
	res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer", "camera_access": map[string]any{"cameras": []int64{c.ID + 100}}})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), fmt.Sprintf(`"cameras":[%d]`, c.ID+100)) {
		t.Fatalf("good access: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	_, body = doAs(t, ts, guard, "GET", "/api/v1/cameras", nil)
	if strings.Contains(string(body), "Gate") {
		t.Errorf("a limited user sees a camera outside their list: %s", body)
	}
}
