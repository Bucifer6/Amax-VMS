package api

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestPrivacyZones(t *testing.T) {
	s := newCameraAPI(t)
	fd := &fakeDevices{}
	s.Devices = fd
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	_, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right", "name": "Gate"})
	var cam struct {
		ID      int64 `json:"id"`
		Privacy *struct {
			Zones    []map[string]any `json:"zones"`
			OnCamera bool             `json:"on_camera"`
			Error    string           `json:"error"`
			Tokens   []string         `json:"tokens"`
		} `json:"privacy"`
	}
	json.Unmarshal(body, &cam)
	path := "/api/v1/cameras/" + itoa(cam.ID) + "/privacy"
	window := []map[string]any{{"name": "", "points": [][2]float64{{0.1, 0.1}, {0.3, 0.1}, {0.3, 0.4}}}}

	res, body := do(t, ts, "PUT", path, map[string]any{"zones": window})
	if res.StatusCode != 200 {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	json.Unmarshal(body, &cam)
	if cam.Privacy == nil || !cam.Privacy.OnCamera || !slices.Equal(cam.Privacy.Tokens, []string{"mask1"}) || cam.Privacy.Zones[0]["name"] != "Privacy 1" {
		t.Fatalf("privacy %+v", cam.Privacy)
	}

	// A camera that can't: saved for the app to cover, with the reason;
	// the masks it made before are remembered.
	fd.noMasks = true
	res, body = do(t, ts, "PUT", path, map[string]any{"zones": window})
	json.Unmarshal(body, &cam)
	if res.StatusCode != 200 || cam.Privacy.OnCamera || cam.Privacy.Error == "" || !slices.Equal(cam.Privacy.Tokens, []string{"mask1"}) {
		t.Fatalf("no masks: %d %+v", res.StatusCode, cam.Privacy)
	}
	fd.noMasks = false

	// Removing them removes the camera's masks too.
	res, body = do(t, ts, "PUT", path, map[string]any{"zones": []any{}})
	cam.Privacy = nil
	json.Unmarshal(body, &cam)
	if res.StatusCode != 200 || cam.Privacy != nil || !slices.Equal(fd.oldMasks, []string{"mask1"}) {
		t.Fatalf("remove: %d %+v old %v", res.StatusCode, cam.Privacy, fd.oldMasks)
	}
	bad := []map[string]any{{"points": [][2]float64{{0, 0}, {2, 0}, {1, 1}}}}
	if res, _ := do(t, ts, "PUT", path, map[string]any{"zones": bad}); res.StatusCode != 400 {
		t.Fatalf("bad corner: %d", res.StatusCode)
	}
}
