package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

type prefsReply struct {
	Prefs struct {
		Kinds       map[string]string `json:"kinds"`
		Other       string            `json:"other"`
		Cameras     []int64           `json:"cameras"`
		Groups      []string          `json:"groups"`
		MinPriority int               `json:"min_priority"`
	} `json:"prefs"`
	Source string `json:"source"`
}

func TestEventPrefsPerUserAndRoleDefaults(t *testing.T) {
	ts := newCameraServer(t)
	for _, u := range []map[string]string{
		{"username": "anna", "password": "operator password 1", "role": "operator"},
		{"username": "ben", "password": "operator password 2", "role": "operator"},
		{"username": "vic", "password": "viewer password 1", "role": "viewer"},
	} {
		if res, body := doAs(t, ts, token, "POST", "/api/v1/users", u); res.StatusCode != http.StatusCreated {
			t.Fatalf("add user: %d %s", res.StatusCode, body)
		}
	}
	anna := loginAs(t, ts, "anna", "operator password 1")
	ben := loginAs(t, ts, "ben", "operator password 2")
	vic := loginAs(t, ts, "vic", "viewer password 1")

	get := func(tok string) prefsReply {
		t.Helper()
		res, body := doAs(t, ts, tok, "GET", "/api/v1/me/event-prefs", nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("get prefs: %d %s", res.StatusCode, body)
		}
		var p prefsReply
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Out of the box raw motion is only logged and alarms are on.
	p := get(anna)
	if p.Source != "built-in" || p.Prefs.Kinds["motion"] != "log" || p.Prefs.Kinds["fire"] != "popup" || p.Prefs.Cameras == nil {
		t.Fatalf("built-in default: %+v", p)
	}

	// Anna keeps her own choices; Ben still has the default.
	mine := map[string]any{"kinds": map[string]string{"motion": "show", "person": "sound"}, "cameras": []int{1}, "min_priority": 2}
	if res, body := doAs(t, ts, anna, "PUT", "/api/v1/me/event-prefs", mine); res.StatusCode != http.StatusOK {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	if p = get(anna); p.Source != "mine" || p.Prefs.Kinds["person"] != "sound" || p.Prefs.Other != "show" || p.Prefs.MinPriority != 2 {
		t.Fatalf("anna: %+v", p)
	}
	if p = get(ben); p.Source != "built-in" {
		t.Fatalf("ben: %+v", p)
	}

	// Bad levels are refused.
	if res, _ := doAs(t, ts, anna, "PUT", "/api/v1/me/event-prefs", map[string]any{"kinds": map[string]string{"motion": "loud"}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad level: %d", res.StatusCode)
	}

	// Only admins set role defaults.
	defaults := map[string]any{"roles": map[string]any{"operator": map[string]any{"kinds": map[string]string{"motion": "log", "tamper": "popup"}}}}
	if res, _ := doAs(t, ts, anna, "PUT", "/api/v1/event-prefs/defaults", defaults); res.StatusCode != http.StatusForbidden {
		t.Errorf("operator set defaults: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, token, "PUT", "/api/v1/event-prefs/defaults", defaults); res.StatusCode != http.StatusOK {
		t.Fatalf("set defaults: %d %s", res.StatusCode, body)
	}
	if p = get(ben); p.Source != "role" || p.Prefs.Kinds["tamper"] != "popup" {
		t.Fatalf("ben after role default: %+v", p)
	}
	if p = get(vic); p.Source != "built-in" {
		t.Fatalf("viewer keeps built-in: %+v", p)
	}
	if p = get(anna); p.Source != "mine" {
		t.Fatalf("anna keeps her own: %+v", p)
	}

	// Resetting users puts Anna back on the role default.
	defaults["reset_users"] = true
	if res, body := doAs(t, ts, token, "PUT", "/api/v1/event-prefs/defaults", defaults); res.StatusCode != http.StatusOK {
		t.Fatalf("reset users: %d %s", res.StatusCode, body)
	}
	if p = get(anna); p.Source != "role" {
		t.Fatalf("anna after reset: %+v", p)
	}

	// A user can go back to the default themselves.
	doAs(t, ts, ben, "PUT", "/api/v1/me/event-prefs", mine)
	if res, _ := doAs(t, ts, ben, "DELETE", "/api/v1/me/event-prefs", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("clear: %d", res.StatusCode)
	}
	if p = get(ben); p.Source != "role" {
		t.Fatalf("ben after clear: %+v", p)
	}

	res, body := doAs(t, ts, token, "GET", "/api/v1/event-prefs/defaults", nil)
	var d struct {
		Roles map[string]struct {
			Custom bool `json:"custom"`
		} `json:"roles"`
	}
	json.Unmarshal(body, &d)
	if res.StatusCode != http.StatusOK || !d.Roles["operator"].Custom || d.Roles["viewer"].Custom {
		t.Fatalf("defaults: %d %s", res.StatusCode, body)
	}
}
