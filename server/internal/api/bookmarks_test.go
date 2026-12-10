package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBookmarksAPI(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}
	for _, u := range []map[string]string{
		{"username": "guard", "password": "viewer password 1", "role": "viewer"},
		{"username": "op", "password": "operator password 1", "role": "operator"},
		{"username": "op2", "password": "operator password 2", "role": "operator"},
	} {
		doAs(t, ts, token, "POST", "/api/v1/users", u)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	op := loginAs(t, ts, "op", "operator password 1")
	op2 := loginAs(t, ts, "op2", "operator password 2")

	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	mark := map[string]any{"camera_id": 1, "start": start, "end": start.Add(30 * time.Second), "note": "Van at the gate"}
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/bookmarks", mark); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer add: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, op, "POST", "/api/v1/bookmarks", mark)
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"by":"op"`) {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var b struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(body, &b)

	for name, bad := range map[string]map[string]any{
		"no note":   {"camera_id": 1, "start": start, "note": " "},
		"end first": {"camera_id": 1, "start": start, "end": start.Add(-time.Second), "note": "x"},
		"future":    {"camera_id": 1, "start": time.Now().Add(time.Hour), "note": "x"},
		"no start":  {"camera_id": 1, "note": "x"},
		"long note": {"camera_id": 1, "start": start, "note": strings.Repeat("a", 501)},
	} {
		if res, _ := doAs(t, ts, op, "POST", "/api/v1/bookmarks", bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/bookmarks", map[string]any{"camera_id": 9, "start": start, "note": "x"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing camera: %d", res.StatusCode)
	}

	res, body = doAs(t, ts, guard, "GET", "/api/v1/bookmarks?camera=1&q=VAN&after="+start.Add(-time.Minute).Format(time.RFC3339), nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Van at the gate") {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}
	if _, body = doAs(t, ts, guard, "GET", "/api/v1/bookmarks?q=lorry", nil); strings.Contains(string(body), "Van") {
		t.Errorf("search matched: %s", body)
	}
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/bookmarks?after=yesterday", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad time: %d", res.StatusCode)
	}

	path := "/api/v1/bookmarks/" + itoa(b.ID)
	if res, _ := doAs(t, ts, op2, "DELETE", path, nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("other operator delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "DELETE", path, nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("own delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, op, "DELETE", path, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("second delete: %d", res.StatusCode)
	}
	_, body = do(t, ts, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), "bookmark.add") || !strings.Contains(string(body), "bookmark.remove") {
		t.Errorf("audit: %s", body)
	}
}
