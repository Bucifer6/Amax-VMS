package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateCamera(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "group": " Head office / Car park "})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"group":"Head office/Car park"`) {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	path := "/api/v1/cameras/1"
	if res, _ := doAs(t, ts, op, "PATCH", path, map[string]string{"name": "Gate"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("operator rename: %d", res.StatusCode)
	}
	res, body = do(t, ts, "PATCH", path, map[string]string{"name": "North gate"})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"North gate"`) || !strings.Contains(string(body), `"group":"Head office/Car park"`) {
		t.Fatalf("rename: %d %s", res.StatusCode, body)
	}
	if res, body = do(t, ts, "PATCH", path, map[string]string{"group": ""}); !strings.Contains(string(body), `"group":""`) {
		t.Fatalf("ungroup: %d %s", res.StatusCode, body)
	}
	for _, bad := range []map[string]string{{"name": ""}, {"group": "a//b"}} {
		if res, _ := do(t, ts, "PATCH", path, bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, res.StatusCode)
		}
	}
	if res, _ := do(t, ts, "PATCH", "/api/v1/cameras/9", map[string]string{"name": "x"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing: %d", res.StatusCode)
	}
	_, body = do(t, ts, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(body), "camera.update") {
		t.Errorf("not audited: %s", body)
	}
}
