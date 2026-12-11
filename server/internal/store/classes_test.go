package store

import (
	"context"
	"testing"
	"time"
)

func TestClasses(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	var ids []int64
	for i := range 3 {
		o := Object{CameraID: 1, Kind: "person", Class: "person", Started: t0.Add(time.Duration(i) * time.Minute), Ended: t0.Add(time.Duration(i) * time.Minute)}
		s.AddObject(ctx, &o)
		s.SetObjectEmbedding(ctx, o.ID, []byte{1, 0, 0, 0, byte(i)})
		ids = append(ids, o.ID)
	}
	c := Class{Name: "hi-vis vest", Kind: "person", Positives: []int64{ids[0]}, Weights: []float32{0.5, -1}, Accuracy: 0.9, By: "john"}
	if err := s.SaveClass(ctx, &c); err != nil || c.ID == 0 {
		t.Fatalf("save: %v", err)
	}
	if err := s.SaveClass(ctx, &Class{Name: "hi-vis vest"}); err != ErrClassExists {
		t.Fatalf("duplicate: %v", err)
	}
	other := Class{Name: "forklift"}
	s.SaveClass(ctx, &other)
	s.SetObjectLabels(ctx, ids[0], []int64{c.ID, other.ID})
	s.SetObjectLabels(ctx, ids[1], []int64{c.ID})
	list, err := s.Classes(ctx)
	if err != nil || len(list) != 2 || list[1].Name != "hi-vis vest" || list[1].Matches != 2 || len(list[1].Weights) != 2 || list[1].Weights[1] != -1 || list[1].Negatives == nil {
		t.Fatalf("classes: %+v %v", list, err)
	}
	found, _ := s.Objects(ctx, ObjectFilter{Before: t0.Add(time.Hour), Labels: []int64{c.ID}})
	if len(found) != 2 || len(found[1].Labels) != 2 {
		t.Fatalf("labelled: %+v", found)
	}
	n := 0
	s.EmbeddedObjects(ctx, func(o Object) error { n++; return nil })
	if n != 3 {
		t.Fatalf("embedded %d", n)
	}
	if err := s.DeleteClass(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	found, _ = s.Objects(ctx, ObjectFilter{Before: t0.Add(time.Hour), Labels: []int64{other.ID}})
	if len(found) != 1 || len(found[0].Labels) != 1 || found[0].Labels[0] != other.ID {
		t.Fatalf("after delete: %+v", found)
	}
	c.Name = "vest"
	if err := s.SaveClass(ctx, &c); err != ErrNotFound {
		t.Fatalf("save deleted: %v", err)
	}
}
