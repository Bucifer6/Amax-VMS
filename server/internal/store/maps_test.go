package store

import (
	"context"
	"errors"
	"testing"
)

func TestMaps(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	m, err := s.CreateMap(ctx, "Ground floor")
	if err != nil || m.HasImage || len(m.Layout.Cameras) != 0 {
		t.Fatalf("create: %+v %v", m, err)
	}
	s.CreateMap(ctx, "car park")
	list, _ := s.Maps(ctx)
	if len(list) != 2 || list[0].Name != "car park" || list[0].Layout != nil {
		t.Fatalf("list: %+v", list)
	}

	layout := &MapLayout{
		Cameras: []MapCamera{{CameraID: 1, X: 0.25, Y: 0.5, Angle: 90}},
		Shapes:  []MapShape{{Type: "text", Points: [][2]float64{{0.1, 0.1}}, Text: "Reception", Color: "#1F5FAD"}},
	}
	m, err = s.UpdateMap(ctx, m.ID, "Ground", layout)
	if err != nil || m.Name != "Ground" || m.Layout.Cameras[0].Angle != 90 || m.Layout.Shapes[0].Text != "Reception" {
		t.Fatalf("update: %+v %v", m, err)
	}
	if m, _ = s.UpdateMap(ctx, m.ID, "Ground floor", nil); len(m.Layout.Cameras) != 1 {
		t.Fatal("rename lost the layout")
	}
	for name, bad := range map[string]*MapLayout{
		"off map": {Cameras: []MapCamera{{CameraID: 1, X: 1.5}}},
		"twice":   {Cameras: []MapCamera{{CameraID: 1}, {CameraID: 1}}},
		"type":    {Shapes: []MapShape{{Type: "circle", Points: [][2]float64{{0, 0}}}}},
		"colour":  {Shapes: []MapShape{{Type: "line", Points: [][2]float64{{0, 0}}, Color: "red"}}},
		"empty":   {Shapes: []MapShape{{Type: "line"}}},
	} {
		if _, err := s.UpdateMap(ctx, m.ID, "x", bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	if _, _, err := s.MapImage(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no image yet: %v", err)
	}
	if err := s.SetMapImage(ctx, m.ID, []byte("png"), "image/png", 800, 600); err != nil {
		t.Fatal(err)
	}
	data, typ, err := s.MapImage(ctx, m.ID)
	if err != nil || string(data) != "png" || typ != "image/png" {
		t.Fatalf("image: %q %q %v", data, typ, err)
	}
	if m, _ = s.Map(ctx, m.ID); !m.HasImage || m.Width != 800 {
		t.Fatalf("after image: %+v", m)
	}
	if err := s.DeleteMap(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMap(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.UpdateMap(ctx, 999, "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}
