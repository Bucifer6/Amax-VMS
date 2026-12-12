package analytics

import (
	"testing"
	"time"
)

func TestLiveKeepsRecentOutlinesOnly(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	l := &Live{Now: func() time.Time { return now }}
	l.Put(1, []LiveBox{{Kind: "person", Box: [4]float64{0.1, 0.1, 0.2, 0.4}}})
	l.Put(2, []LiveBox{{Kind: "motion", Box: [4]float64{0, 0, 1, 1}}})
	if got := l.Frames(nil); len(got) != 2 {
		t.Fatalf("frames = %v", got)
	}
	if got := l.Frames(func(c int64) bool { return c == 2 }); len(got) != 1 || got[2].Boxes[0].Kind != "motion" {
		t.Fatalf("filtered frames = %v", got)
	}
	l.Put(2, nil)
	now = now.Add(4 * time.Second)
	if got := l.Frames(nil); len(got) != 0 {
		t.Fatalf("stale frames kept: %v", got)
	}
	var none *Live
	none.Put(1, nil)
	if len(none.Frames(nil)) != 0 {
		t.Fatal("nil Live returned frames")
	}
}

func TestLiveBoxes(t *testing.T) {
	m := &Motion{Box: [4]float64{0.2, 0.2, 0.5, 0.5}}
	got := liveBoxes(m, true, []Detection{
		{Kind: "person", Class: "person", Score: 0.9, Box: [4]float64{0.1, 0.1, 0.3, 0.6}},
		{Class: "backpack", Score: 0.8},
		{Class: "forklift", Custom: true, Score: 0.7},
	})
	if len(got) != 2 || got[0].Kind != "person" || got[1].Kind != "forklift" {
		t.Fatalf("boxes = %+v", got)
	}
	if got := liveBoxes(m, true, nil); len(got) != 1 || got[0].Kind != "motion" {
		t.Fatalf("motion only = %+v", got)
	}
	if got := liveBoxes(m, false, nil); len(got) != 0 {
		t.Fatalf("still picture = %+v", got)
	}
}
