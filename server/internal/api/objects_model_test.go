package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/embed"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// TestFreeTextSearch runs the real search model end to end. It needs
// AMAXVMS_ONNXRUNTIME, AMAXVMS_SIGLIP (the model folder) and
// AMAXVMS_TEST_PHOTOS (a folder with cat.png and astronaut.png).
func TestFreeTextSearch(t *testing.T) {
	lib, dir, photos := os.Getenv("AMAXVMS_ONNXRUNTIME"), os.Getenv("AMAXVMS_SIGLIP"), os.Getenv("AMAXVMS_TEST_PHOTOS")
	if lib == "" || dir == "" || photos == "" {
		t.Skip("set AMAXVMS_ONNXRUNTIME, AMAXVMS_SIGLIP and AMAXVMS_TEST_PHOTOS to run")
	}
	rt, err := ort.Load(lib, ort.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := newCameraAPI(t)
	svc := &embed.Service{Dir: dir, Runtime: rt, Store: s.Store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.SearchModel = svc
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	cam := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, name := range []string{"cat", "astronaut"} {
		f, err := os.Open(photos + "/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		jpeg.Encode(&buf, img, nil)
		o := store.Object{CameraID: cam.ID, Kind: "person", Class: "person", Started: time.Now().Add(-time.Hour), Ended: time.Now().Add(-time.Hour), Picture: buf.Bytes()}
		s.Store.AddObject(ctx, &o)
		ids[name] = o.ID
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		st := svc.Status(ctx)
		if st.State == "ready" && st.Waiting == 0 && st.Indexed == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", st)
		}
		time.Sleep(200 * time.Millisecond)
	}
	var out struct {
		Objects    []store.Object
		Understood string
		Ranked     bool
	}
	_, body := doAs(t, ts, token, "GET", "/api/v1/objects?q=a+cat", nil)
	json.Unmarshal(body, &out)
	if !out.Ranked || len(out.Objects) != 1 || out.Objects[0].ID != ids["cat"] {
		t.Fatalf("a cat: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/objects?q=astronaut+in+a+white+suit", nil)
	json.Unmarshal(body, &out)
	if len(out.Objects) == 0 || out.Objects[0].ID != ids["astronaut"] {
		t.Fatalf("astronaut: %s", body)
	}
	_, body = doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/objects?like=%d", ids["cat"]), nil)
	json.Unmarshal(body, &out)
	if len(out.Objects) != 2 || out.Objects[0].ID != ids["cat"] || out.Objects[0].Match < 0.99 {
		t.Fatalf("like: %s", body)
	}
}
