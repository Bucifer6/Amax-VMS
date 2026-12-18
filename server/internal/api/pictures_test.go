package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestNotePicture(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()

	park := &store.Camera{Name: "Car park", DeviceURL: "http://10.0.0.2/onvif/device_service", Group: "Site A"}
	yard := &store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.3/onvif/device_service", Group: "Site B"}
	for _, c := range []*store.Camera{park, yard} {
		if err := s.Store.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// A guard who sees Site A only.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	path := func(id int64) string { return fmt.Sprintf("/api/v1/cameras/%d/pictures", id) }
	last := func() store.AuditEntry {
		t.Helper()
		log, err := s.Store.AuditLog(ctx, 1)
		if err != nil || len(log) == 0 {
			t.Fatalf("audit log: %v %v", log, err)
		}
		return log[0]
	}

	res, body := doAs(t, ts, guard, "POST", path(park.ID), map[string]string{"at": "2026-12-15T15:11:52+00:00"})
	if res.StatusCode != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("note picture: %d %q", res.StatusCode, body)
	}
	e := last()
	want := fmt.Sprintf("camera %d (Car park), picture at 2026-12-15T15:11:52Z", park.ID)
	if e.Actor != "guard" || e.Action != VideoPicture || e.Target != want {
		t.Fatalf("audit entry = %+v, want guard %s %q", e, VideoPicture, want)
	}

	// The camera limits apply: a camera the guard may not see is not
	// there, and leaves no entry.
	if res, body := doAs(t, ts, guard, "POST", path(yard.ID), map[string]string{"at": "2026-12-15T15:11:52Z"}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("other site's camera: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, guard, "POST", path(9999), map[string]string{"at": "2026-12-15T15:11:52Z"}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("missing camera: %d %s", res.StatusCode, body)
	}
	if e := last(); e.Target != want {
		t.Fatalf("refused pictures were recorded: %+v", e)
	}

	// The time must be an RFC 3339 time.
	for _, b := range []any{map[string]string{"at": "yesterday"}, map[string]string{}, "not an object"} {
		if res, body := doAs(t, ts, guard, "POST", path(park.ID), b); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("body %v: %d %s", b, res.StatusCode, body)
		}
	}
	// Signed out: refused.
	if res, _ := doAs(t, ts, "", "POST", path(park.ID), map[string]string{"at": "2026-12-15T15:11:52Z"}); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
}

// One account can't fill the audit log with noted pictures.
func TestNotePictureLimit(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	c := &store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.3/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/cameras/%d/pictures", c.ID)
	limited := 0
	for i := 0; i < maxPicturesPerMinute+10; i++ {
		res, _ := doAs(t, ts, token, "POST", path, map[string]string{"at": "2026-12-15T15:11:52Z"})
		if res.StatusCode == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited != 10 {
		t.Fatalf("%d of %d refused, want 10", limited, maxPicturesPerMinute+10)
	}
	log, err := s.Store.AuditLog(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range log {
		if e.Action == VideoPicture {
			n++
		}
	}
	if n != maxPicturesPerMinute {
		t.Fatalf("%d entries, want %d", n, maxPicturesPerMinute)
	}
	// A minute later the user may note pictures again.
	var l pictureLimit
	now := time.Now()
	for i := 0; i < maxPicturesPerMinute; i++ {
		l.allow("Ann", now)
	}
	if l.allow("ann", now.Add(30*time.Second)) || !l.allow("ann", now.Add(time.Minute)) {
		t.Fatal("the limit is not one minute per user")
	}
}
