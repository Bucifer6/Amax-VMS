package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/detect"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type noDetections struct{}

func (noDetections) Detect(context.Context, image.Image) ([]analytics.Detection, error) {
	return nil, nil
}

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(1, 1, color.Black)
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func TestTrainingKit(t *testing.T) {
	s := newCameraAPI(t)
	s.Snapshot = func(context.Context, store.Camera) ([]byte, error) { return testJPEG(640, 360), nil }
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	cam := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	s.Store.AddCamera(ctx, &cam)

	var ids []int64
	for range 5 {
		res, body := doAs(t, ts, token, "POST", "/api/v1/ai/training", map[string]any{"camera_id": cam.ID})
		var p store.TrainingPicture
		json.Unmarshal(body, &p)
		if res.StatusCode != 201 || p.Width != 640 || p.Height != 360 || p.CameraID != cam.ID {
			t.Fatalf("add: %d %s", res.StatusCode, body)
		}
		ids = append(ids, p.ID)
	}
	// A picture sent as is.
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/ai/training", bytes.NewReader(testJPEG(320, 240)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "image/jpeg")
	if res, err := ts.Client().Do(req); err != nil || res.StatusCode != 201 {
		t.Fatalf("upload: %v %v", res.StatusCode, err)
	}
	if res, _ := doAs(t, ts, token, "GET", "/api/v1/ai/training/kit", nil); res.StatusCode != 409 {
		t.Fatalf("kit with no boxes: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "PUT", fmt.Sprintf("/api/v1/ai/training/%d", ids[0]), map[string]any{"boxes": []any{map[string]any{"class": "forklift", "box": []float64{0.5, 0.5, 0.4, 0.9}}}}); res.StatusCode != 400 {
		t.Fatalf("upside-down box: %d", res.StatusCode)
	}
	for i, id := range ids {
		boxes := []any{map[string]any{"class": "Fork  Lift", "box": []float64{0.1, 0.2, 0.5, 0.6}}}
		if i%2 == 0 {
			boxes = append(boxes, map[string]any{"class": "hard hat", "box": []float64{0.6, 0.1, 0.7, 0.2}})
		}
		if res, body := doAs(t, ts, token, "PUT", fmt.Sprintf("/api/v1/ai/training/%d", id), map[string]any{"boxes": boxes}); res.StatusCode != 200 {
			t.Fatalf("boxes: %d %s", res.StatusCode, body)
		}
	}
	_, body := doAs(t, ts, token, "GET", "/api/v1/ai/training", nil)
	var list struct {
		Pictures []store.TrainingPicture
		Classes  map[string]int
	}
	json.Unmarshal(body, &list)
	if len(list.Pictures) != 6 || list.Classes["fork lift"] != 5 || list.Classes["hard hat"] != 3 {
		t.Fatalf("list: %s", body)
	}
	if res, body := doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/ai/training/%d/picture", ids[0]), nil); res.StatusCode != 200 || !bytes.HasPrefix(body, []byte{0xff, 0xd8}) {
		t.Fatalf("picture: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, token, "GET", "/api/v1/ai/training/kit", nil)
	if res.StatusCode != 200 {
		t.Fatalf("kit: %d %s", res.StatusCode, body)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}
	if files["classes.txt"] != "fork lift\nhard hat\n" {
		t.Errorf("classes.txt %q", files["classes.txt"])
	}
	var images, vals []string
	for name := range files {
		if strings.HasPrefix(name, "images/") {
			images = append(images, name)
		}
		if strings.HasPrefix(name, "images/val/") {
			vals = append(vals, name)
		}
	}
	if len(images) != 6 || len(vals) != 1 {
		t.Errorf("images %v", images)
	}
	first := fmt.Sprintf("labels/train/%06d.txt", ids[0])
	if files[first] != "0 0.300000 0.400000 0.400000 0.400000\n1 0.650000 0.150000 0.100000 0.100000\n" {
		t.Errorf("%s = %q", first, files[first])
	}
	if res, _ := doAs(t, ts, token, "DELETE", fmt.Sprintf("/api/v1/ai/training/%d", ids[1]), nil); res.StatusCode != 204 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	viewer := loginAs(t, ts, "guard", "viewer password 1")
	if res, _ := doAs(t, ts, viewer, "GET", "/api/v1/ai/training", nil); res.StatusCode != 403 {
		t.Fatalf("viewer: %d", res.StatusCode)
	}
}

func TestSiteModelInstall(t *testing.T) {
	s := newCameraAPI(t)
	site := &detect.Site{Base: noDetections{}, Dir: t.TempDir()}
	s.Site = site
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	kit := func(classes []string) []byte {
		var b bytes.Buffer
		zw := zip.NewWriter(&b)
		f, _ := zw.Create("out/detector.onnx")
		f.Write(detect.BuiltInModel())
		info, _ := json.Marshal(detect.SiteInfo{Classes: classes, Pictures: 120, Epochs: 50})
		f, _ = zw.Create("out/detector.json")
		f.Write(info)
		zw.Close()
		return b.Bytes()
	}
	put := func(body []byte) (*http.Response, []byte) {
		req, _ := http.NewRequest("PUT", ts.URL+"/api/v1/ai/detector", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	if res, body := put(kit([]string{"forklift"})); res.StatusCode != 400 || !strings.Contains(string(body), "classes") {
		t.Fatalf("wrong class count: %d %s", res.StatusCode, body)
	}
	names := make([]string, 80)
	for i := range names {
		names[i] = fmt.Sprintf("thing %d", i)
	}
	res, body := put(kit(names))
	if res.StatusCode != 200 {
		t.Fatalf("install: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/ai/detector", nil)
	var st detect.SiteStatus
	json.Unmarshal(body, &st)
	if !st.Installed || len(st.Info.Classes) != 80 || st.Info.Pictures != 120 || st.Engine != "built-in" {
		t.Fatalf("status %s", body)
	}
	// It comes back after a restart.
	again := &detect.Site{Base: noDetections{}, Dir: site.Dir}
	if err := again.Load(); err != nil || !slices.Equal(again.Classes(), names) {
		t.Fatalf("reload: %v %v", err, again.Classes())
	}
	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/ai/detector", nil); res.StatusCode != 204 {
		t.Fatalf("remove: %d", res.StatusCode)
	}
	if st := site.Status(); st.Installed {
		t.Fatal("still installed")
	}
	if err := (&detect.Site{Base: noDetections{}, Dir: site.Dir}).Load(); err != nil {
		t.Fatal(err)
	}
}
