package store

import (
	"context"
	"testing"
	"time"
)

func TestObjects(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	add := func(o Object) int64 {
		t.Helper()
		if err := s.AddObject(ctx, &o); err != nil {
			t.Fatal(err)
		}
		return o.ID
	}
	car := add(Object{CameraID: 1, Kind: "vehicle", Class: "car", Colour: "red", Started: t0, Ended: t0.Add(5 * time.Second), Picture: []byte("jpeg")})
	van := add(Object{CameraID: 2, Kind: "vehicle", Class: "truck", Colour: "white", Started: t0.Add(time.Minute), Ended: t0.Add(2 * time.Minute)})
	walker := add(Object{CameraID: 1, Kind: "person", Class: "person", Upper: "red", Lower: "black", Carrying: []string{"backpack", "umbrella"}, Started: t0.Add(2 * time.Minute), Ended: t0.Add(3 * time.Minute)})
	before := t0.Add(time.Hour)
	ids := func(f ObjectFilter) []int64 {
		t.Helper()
		f.Before = before
		list, err := s.Objects(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, o := range list {
			out = append(out, o.ID)
		}
		return out
	}
	eq := func(got []int64, want ...int64) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("got %v want %v", got, want)
			}
		}
	}
	eq(ids(ObjectFilter{}), walker, van, car)
	eq(ids(ObjectFilter{Colour: "red"}), walker, car)
	eq(ids(ObjectFilter{Colour: "red", Kind: "vehicle"}), car)
	eq(ids(ObjectFilter{Classes: []string{"truck", "bus"}}), van)
	eq(ids(ObjectFilter{Carrying: []string{"backpack"}}), walker)
	eq(ids(ObjectFilter{Carrying: []string{"backpack", "suitcase"}}))
	eq(ids(ObjectFilter{Lower: "black"}), walker)
	eq(ids(ObjectFilter{Upper: "black"}))
	eq(ids(ObjectFilter{CameraID: 2}), van)
	eq(ids(ObjectFilter{Only: Restriction{2}}), van)
	eq(ids(ObjectFilter{After: t0.Add(90 * time.Second)}), walker, van)

	list, _ := s.Objects(ctx, ObjectFilter{Before: before, Kind: "person"})
	if len(list[0].Carrying) != 2 || list[0].Carrying[0] != "backpack" {
		t.Fatalf("carrying %v", list[0].Carrying)
	}
	pic, cam, err := s.ObjectPicture(ctx, car)
	if err != nil || string(pic) != "jpeg" || cam != 1 {
		t.Fatalf("picture %q %d %v", pic, cam, err)
	}
	if _, _, err := s.ObjectPicture(ctx, 999); err != ErrNotFound {
		t.Fatalf("missing picture: %v", err)
	}
	todo, err := s.ObjectsToEmbed(ctx, 10)
	if err != nil || len(todo) != 3 || todo[0].ID != walker {
		t.Fatalf("to embed: %v %v", todo, err)
	}
	if err := s.SetObjectEmbedding(ctx, car, []byte{1, 2, 3, 4, 5}); err != nil {
		t.Fatal(err)
	}
	s.SetObjectEmbedding(ctx, van, nil)
	if done, waiting, _ := s.EmbeddingCounts(ctx); done != 2 || waiting != 1 {
		t.Fatalf("counts %d %d", done, waiting)
	}
	withEmb, _ := s.Objects(ctx, ObjectFilter{Before: before, WithEmbedding: true})
	if len(withEmb) != 1 || withEmb[0].ID != car || len(withEmb[0].Embedding) != 5 {
		t.Fatalf("with embedding: %+v", withEmb)
	}
	eq(ids(ObjectFilter{IDs: []int64{van, walker}}), walker, van)
	if emb, cam, err := s.ObjectEmbedding(ctx, car); err != nil || cam != 1 || len(emb) != 5 {
		t.Fatalf("embedding %v %d %v", emb, cam, err)
	}
	if n, err := s.PruneObjects(ctx, t0.Add(time.Minute)); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
}
