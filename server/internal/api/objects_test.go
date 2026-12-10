package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestParseObjectQuery(t *testing.T) {
	for _, c := range []struct {
		q          string
		want       store.ObjectFilter
		understood string
		ignored    []string
	}{
		{"red car", store.ObjectFilter{Kind: "vehicle", Classes: []string{"car"}, Colour: "red"}, "red cars", nil},
		{"Person with a backpack", store.ObjectFilter{Kind: "person", Carrying: []string{"backpack"}}, "people with a backpack", nil},
		{"man in a blue jacket and black jeans", store.ObjectFilter{Kind: "person", Upper: "blue", Lower: "black"}, "people in blue top and black bottoms", nil},
		{"white van", store.ObjectFilter{Kind: "vehicle", Classes: []string{"truck"}, Colour: "white"}, "white vans and trucks", nil},
		{"someone in red", store.ObjectFilter{Kind: "person", Colour: "red"}, "people in red", nil},
		{"red and black", store.ObjectFilter{Kind: "person", Upper: "red", Lower: "black"}, "people in red top and black bottoms", nil},
		{"grey hatchback", store.ObjectFilter{Colour: "grey"}, "grey people and vehicles", []string{"hatchback"}},
		{"", store.ObjectFilter{}, "people and vehicles", nil},
	} {
		got := ParseObjectQuery(c.q)
		if !reflect.DeepEqual(got.Filter, c.want) || got.Understood != c.understood || !reflect.DeepEqual(got.Ignored, c.ignored) {
			t.Errorf("%q: got %+v %q %v", c.q, got.Filter, got.Understood, got.Ignored)
		}
	}
}

func TestObjectSearchAPI(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	var ids []int64
	for i, g := range []string{"Site A", "Site B"} {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i+1), Group: g}
		if err := s.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	now := time.Now().Add(-time.Hour)
	car := store.Object{CameraID: ids[0], Kind: "vehicle", Class: "car", Colour: "red", Started: now, Ended: now.Add(time.Second), Picture: []byte{0xff, 0xd8}}
	other := store.Object{CameraID: ids[1], Kind: "vehicle", Class: "car", Colour: "red", Started: now, Ended: now.Add(time.Second), Picture: []byte{0xff, 0xd8}}
	walker := store.Object{CameraID: ids[0], Kind: "person", Class: "person", Upper: "blue", Started: now, Ended: now.Add(time.Second)}
	for _, o := range []*store.Object{&car, &other, &walker} {
		if err := s.Store.AddObject(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	res, body := doAs(t, ts, token, "GET", "/api/v1/objects?q=red+car", nil)
	var out struct {
		Objects    []store.Object
		Understood string
		Ignored    []string
	}
	json.Unmarshal(body, &out)
	if res.StatusCode != 200 || len(out.Objects) != 2 || out.Understood != "red cars" || out.Ignored == nil {
		t.Fatalf("search: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}}); res.StatusCode != 201 {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	_, body = doAs(t, ts, guard, "GET", "/api/v1/objects?q=red+car", nil)
	json.Unmarshal(body, &out)
	if len(out.Objects) != 1 || out.Objects[0].ID != car.ID {
		t.Fatalf("guard search: %s", body)
	}
	if res, body := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/objects/%d/picture", car.ID), nil); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || len(body) != 2 {
		t.Errorf("picture: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", fmt.Sprintf("/api/v1/objects/%d/picture", other.ID), nil); res.StatusCode != 404 {
		t.Errorf("other site's picture: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/objects/%d/picture", walker.ID), nil); res.StatusCode != 404 {
		t.Errorf("no picture: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "GET", "/api/v1/objects?after=yesterday", nil); res.StatusCode != 400 {
		t.Errorf("bad time: %d", res.StatusCode)
	}
}
