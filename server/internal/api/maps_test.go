package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMapsAPI(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")

	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/maps", map[string]string{"name": "Yard"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer create: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/maps", map[string]string{"name": " "}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank name: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, token, "POST", "/api/v1/maps", map[string]string{"name": "Ground floor"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	var m struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(body, &m)

	layout := map[string]any{"layout": map[string]any{
		"cameras": []map[string]any{{"camera_id": 1, "x": 0.5, "y": 0.5, "angle": 45}},
		"shapes":  []map[string]any{{"type": "line", "points": [][]float64{{0, 0}, {1, 1}}, "color": "#C62828"}},
	}}
	path := "/api/v1/maps/" + itoa(m.ID)
	if res, body := doAs(t, ts, token, "PUT", path, layout); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"angle":45`) {
		t.Fatalf("update: %d %s", res.StatusCode, body)
	}
	bad := map[string]any{"layout": map[string]any{"cameras": []map[string]any{{"camera_id": 1, "x": 2}}}}
	if res, _ := doAs(t, ts, token, "PUT", path, bad); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad layout: %d", res.StatusCode)
	}
	if res, body := doAs(t, ts, guard, "GET", path, nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"Ground floor"`) || !strings.Contains(string(body), `#C62828`) {
		t.Fatalf("viewer get: %d %s", res.StatusCode, body)
	}

	// The plan image goes up as a raw PNG body.
	var img bytes.Buffer
	png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	put := func(tok string, data []byte) *http.Response {
		req, _ := http.NewRequest("PUT", ts.URL+path+"/image", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res, _ := doAs(t, ts, guard, "GET", path+"/image", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("no image yet: %d", res.StatusCode)
	}
	if r := put(guard, img.Bytes()); r.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer upload: %d", r.StatusCode)
	}
	if r := put(token, []byte("<svg></svg>")); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("not an image: %d", r.StatusCode)
	}
	if r := put(token, img.Bytes()); r.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d", r.StatusCode)
	}
	res, body = doAs(t, ts, guard, "GET", path+"/image", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body, img.Bytes()) {
		t.Fatalf("image: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if _, body := doAs(t, ts, guard, "GET", "/api/v1/maps", nil); !strings.Contains(string(body), `"width":40`) || !strings.Contains(string(body), `"has_image":true`) {
		t.Fatalf("list: %s", body)
	}

	// A DXF drawing is drawn into a PNG.
	dxfPlan := strings.Join([]string{"0", "SECTION", "2", "ENTITIES", "0", "LINE", "10", "0", "20", "0", "11", "2000", "21", "1000", "0", "ENDSEC", "0", "EOF"}, "\n")
	if r := put(token, []byte(dxfPlan)); r.StatusCode != http.StatusOK {
		t.Fatalf("dxf upload: %d", r.StatusCode)
	}
	if _, body := doAs(t, ts, guard, "GET", "/api/v1/maps", nil); !strings.Contains(string(body), `"width":4000`) || !strings.Contains(string(body), `"height":2020`) {
		t.Fatalf("dxf size: %s", body)
	}

	// One plan is drawn at a time; an upload waits its turn for at most
	// dxfTimeout (finding INPUT-2).
	dxfSlot <- struct{}{}
	defer func(d time.Duration) { dxfTimeout = d }(dxfTimeout)
	dxfTimeout = 200 * time.Millisecond
	start := time.Now()
	if r := put(token, []byte(dxfPlan)); r.StatusCode != http.StatusServiceUnavailable || time.Since(start) > 5*time.Second {
		t.Fatalf("dxf upload while another is drawn: %d after %v", r.StatusCode, time.Since(start))
	}
	<-dxfSlot
	if r := put(token, []byte(dxfPlan)); r.StatusCode != http.StatusOK {
		t.Fatalf("dxf upload after: %d", r.StatusCode)
	}

	if res, _ := doAs(t, ts, token, "DELETE", path, nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", path, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted: %d", res.StatusCode)
	}
}
