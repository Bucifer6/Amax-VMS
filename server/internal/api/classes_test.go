package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/embed"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestTakeClasses(t *testing.T) {
	cs := []store.Class{{ID: 1, Name: "vest"}, {ID: 2, Name: "hi-vis vest"}, {ID: 3, Name: "forklift"}}
	ids, names, rest := takeClasses("Man in a Hi-Vis vest near forklifts", cs)
	if !reflect.DeepEqual(ids, []int64{2, 3}) || !reflect.DeepEqual(names, []string{"hi-vis vest", "forklift"}) || rest != "man in a near" {
		t.Fatalf("%v %v %q", ids, names, rest)
	}
}

// TestTeachClass teaches a class from made-up embeddings: no model is
// needed, since training uses the embeddings already saved.
func TestTeachClass(t *testing.T) {
	s := newCameraAPI(t)
	svc := &embed.Service{Store: s.Store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.SearchModel = svc
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	cam := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	s.Store.AddCamera(ctx, &cam)

	r := rand.New(rand.NewPCG(3, 4))
	const dim = 32
	vest, plain := make([]float64, dim), make([]float64, dim)
	for i := range dim {
		vest[i], plain[i] = r.NormFloat64(), r.NormFloat64()
	}
	vec := func(dir []float64) []byte {
		v := make([]float32, dim)
		var n float64
		for i := range v {
			x := dir[i] + r.NormFloat64()*0.3
			v[i], n = float32(x), n+x*x
		}
		for i := range v {
			v[i] /= float32(math.Sqrt(n))
		}
		return embed.Pack(v)
	}
	var vests, others []int64
	for i := range 40 {
		dir := plain
		if i%4 == 0 {
			dir = vest
		}
		o := store.Object{CameraID: cam.ID, Kind: "person", Class: "person", Started: time.Now().Add(-time.Hour), Ended: time.Now().Add(-time.Hour)}
		s.Store.AddObject(ctx, &o)
		s.Store.SetObjectEmbedding(ctx, o.ID, vec(dir))
		if i%4 == 0 {
			vests = append(vests, o.ID)
		} else {
			others = append(others, o.ID)
		}
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/ai/classes", map[string]any{"name": "Hi-vis  vest", "kind": "person", "positives": vests[:2]}); res.StatusCode != 400 {
		t.Fatalf("too few: %d %s", res.StatusCode, body)
	}
	res, body := doAs(t, ts, token, "POST", "/api/v1/ai/classes", map[string]any{"name": "Hi-vis  vest", "kind": "person", "positives": vests[:4], "negatives": others[:3]})
	var c store.Class
	json.Unmarshal(body, &c)
	if res.StatusCode != 201 || c.Name != "hi-vis vest" || c.Accuracy < 0.9 || len(c.Positives) != 4 {
		t.Fatalf("teach: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/ai/classes", map[string]any{"name": "hi-vis vest", "positives": vests[:4]}); res.StatusCode != 409 {
		t.Fatalf("duplicate: %d", res.StatusCode)
	}
	// Labelling runs in the background.
	var out struct {
		Objects    []store.Object
		Understood string
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		_, body = doAs(t, ts, token, "GET", "/api/v1/objects?q=people+in+hi-vis+vests", nil)
		json.Unmarshal(body, &out)
		if len(out.Objects) >= len(vests)-1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out.Understood != "people matching hi-vis vest" {
		t.Errorf("understood %q", out.Understood)
	}
	hits := 0
	for _, o := range out.Objects {
		for _, v := range vests {
			if o.ID == v {
				hits++
			}
		}
	}
	if hits < len(vests)-1 || len(out.Objects)-hits > 1 {
		t.Fatalf("found %d of %d vests and %d others", hits, len(vests), len(out.Objects)-hits)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/ai/classes", nil)
	var list struct{ Classes []store.Class }
	json.Unmarshal(body, &list)
	if len(list.Classes) != 1 || list.Classes[0].Matches < int64(len(vests)-1) {
		t.Fatalf("classes: %s", body)
	}
	if res, _ := doAs(t, ts, token, "DELETE", fmt.Sprintf("/api/v1/ai/classes/%d", c.ID), nil); res.StatusCode != 204 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "DELETE", fmt.Sprintf("/api/v1/ai/classes/%d", c.ID), nil); res.StatusCode != 404 {
		t.Fatalf("delete again: %d", res.StatusCode)
	}
}
