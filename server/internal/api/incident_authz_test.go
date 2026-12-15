package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// An operator can't delete an incident or someone else's bookmark, and
// so can't open someone else's closed incident and take out the clips
// that keep its video either: only the incident's owner or an admin opens
// it again, and only whoever added an item, or an admin, removes it
// (INC-1).
func TestOperatorCannotReleaseIncidentEvidence(t *testing.T) {
	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "boss", "password": "admin password 1", "role": "admin"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password", "role": "operator"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "lead", "password": "operator password", "role": "operator"})
	boss := loginAs(t, ts, "boss", "admin password 1")
	op := loginAs(t, ts, "op", "operator password")
	lead := loginAs(t, ts, "lead", "operator password")

	_, body := doAs(t, ts, boss, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"})
	var cam struct{ ID int64 }
	json.Unmarshal(body, &cam)
	_, body = doAs(t, ts, boss, "POST", "/api/v1/incidents", map[string]any{"title": "Break-in", "priority": 4})
	var in struct{ ID int64 }
	json.Unmarshal(body, &in)
	path := fmt.Sprintf("/api/v1/incidents/%d", in.ID)
	at := time.Now().Add(-2 * time.Hour)
	_, body = doAs(t, ts, boss, "POST", path+"/items", map[string]any{"type": "clip", "camera_id": cam.ID, "at": at, "end_at": at.Add(10 * time.Minute)})
	var item struct {
		ID         int64 `json:"id"`
		BookmarkID int64 `json:"bookmark_id"`
	}
	json.Unmarshal(body, &item)
	if res, b := doAs(t, ts, boss, "PATCH", path, map[string]any{"owner": "lead", "status": "closed", "outcome": "Police report 123"}); res.StatusCode != http.StatusOK {
		t.Fatalf("close: %d %s", res.StatusCode, b)
	}

	if res, b := doAs(t, ts, op, "PATCH", path, map[string]any{"status": "open"}); res.StatusCode != http.StatusForbidden || !strings.Contains(string(b), "only lead or an admin") {
		t.Fatalf("an operator opens someone else's closed incident: %d %s", res.StatusCode, b)
	}
	if res, b := doAs(t, ts, lead, "PATCH", path, map[string]any{"status": "open"}); res.StatusCode != http.StatusOK {
		t.Fatalf("the owner opens it again: %d %s", res.StatusCode, b)
	}
	items := path + "/items/"
	for _, tok := range []string{op, lead} {
		if res, b := doAs(t, ts, tok, "DELETE", fmt.Sprintf("%s%d", items, item.ID), nil); res.StatusCode != http.StatusForbidden || !strings.Contains(string(b), "only boss or an admin") {
			t.Fatalf("an operator removes the admin's clip: %d %s", res.StatusCode, b)
		}
	}
	if _, b := doAs(t, ts, boss, "GET", fmt.Sprintf("/api/v1/bookmarks?camera=%d", cam.ID), nil); !strings.Contains(string(b), fmt.Sprintf(`"id":%d`, item.BookmarkID)) {
		t.Fatalf("the clip's bookmark is gone: %s", b)
	}
	// Their own items, they remove.
	_, body = doAs(t, ts, op, "POST", path+"/items", map[string]any{"type": "clip", "camera_id": cam.ID, "at": at, "end_at": at.Add(time.Minute)})
	var own struct{ ID int64 }
	json.Unmarshal(body, &own)
	if res, b := doAs(t, ts, op, "DELETE", fmt.Sprintf("%s%d", items, own.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("own clip: %d %s", res.StatusCode, b)
	}
	// An admin may do both.
	doAs(t, ts, lead, "PATCH", path, map[string]any{"status": "closed", "outcome": "Police report 123"})
	if res, b := doAs(t, ts, boss, "PATCH", path, map[string]any{"status": "open"}); res.StatusCode != http.StatusOK {
		t.Fatalf("an admin opens it again: %d %s", res.StatusCode, b)
	}
	if res, b := doAs(t, ts, boss, "DELETE", fmt.Sprintf("%s%d", items, item.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("an admin removes the clip: %d %s", res.StatusCode, b)
	}
	_, b := doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if strings.Count(string(b), `"action":"incident.reopen"`) != 2 || !strings.Contains(string(b), `"action":"incident.item.remove"`) {
		t.Errorf("audit: %s", b)
	}
}
