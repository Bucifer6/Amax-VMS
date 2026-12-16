package detect

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// randomRaw is a model output of rows rows for classes classes, where
// about share of the rows hold something: a small box with a random
// objectness and class scores. Small boxes on many cells keep most of
// them apart, so a dense output passes the 100-box cap.
func randomRaw(r *rand.Rand, rows, classes int, share float64) []float32 {
	width := 5 + classes
	f := make([]float32, rows*width)
	for row := range rows {
		if r.Float64() >= share {
			continue
		}
		v := f[row*width : (row+1)*width]
		v[0], v[1] = r.Float32(), r.Float32()
		v[2] = float32(math.Log(0.3 + r.Float64()*2.5))
		v[3] = float32(math.Log(0.3 + r.Float64()*2.5))
		v[4] = r.Float32()
		for c := range classes {
			v[5+c] = r.Float32()
		}
	}
	return f
}

func sameDetections(a, b []analytics.Detection) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The shared detector reports down to store.LowestDetectFloor, and each
// camera drops what is under its own floor afterwards. A camera left at
// the default floor must get exactly what the detector gave it when it
// reported down to 0.45 itself: the objectness cut, the per-class
// overlap check and the 100-box cap all keep the same boxes. A change to
// decode that breaks this (a cap on candidates before sorting, an
// overlap check that lets a weaker box remove a stronger one) would
// change every existing camera.
func TestLowerMinScoreThenFloorMatchesTheOldMinScore(t *testing.T) {
	const rows = 3549
	r := rand.New(rand.NewPCG(1, 2))
	site := &YOLOX{names: []string{"a", "b"}, report: map[int]bool{0: true, 1: true}, kindOf: map[int]string{}, custom: true}
	coco := &YOLOX{names: cocoNames, report: reported, kindOf: kinds}
	capped, under := 0, 0
	for i := range 300 {
		y := site
		if i%3 == 2 {
			y = coco
		}
		share := []float64{0.005, 0.02, 0.08, 0.3, 1}[i%5]
		f := randomRaw(r, rows, len(y.names), share)
		old := y.decode(f, rows, 0.5, 832, 832, store.DefaultDetectFloor)
		all := y.decode(f, rows, 0.5, 832, 832, store.LowestDetectFloor)
		now := analytics.AboveFloor(all, store.DefaultDetectFloor)
		if !sameDetections(old, now) {
			t.Fatalf("case %d (share %g, %d classes): 0.45 gave %d boxes; 0.30 then the floor gave %d",
				i, share, len(y.names), len(old), len(now))
		}
		if len(old) == 100 {
			capped++
		} else if len(old) > 0 {
			under++
		}
	}
	if capped == 0 || under == 0 {
		t.Fatalf("cases at the 100-box cap %d, under it %d; want some of each", capped, under)
	}
}

// More than 100 strong boxes far apart: both ways keep the same 100,
// the strongest.
func TestFloorKeepsTheSameHundredStrongest(t *testing.T) {
	const rows = 3549
	f := make([]float32, rows*85)
	for i := range 150 {
		row := i * 23 // cells far enough apart that no two boxes overlap
		v := f[row*85:]
		v[0], v[1], v[2], v[3] = 0.5, 0.5, 0, 0 // one stride square
		v[4] = 0.5 + float32(i)/300             // 0.5 to 1.0
		v[5] = 1                                // person
	}
	// And weak ones the lower minimum now reports first.
	for i := range 150 {
		row := i*23 + 11
		v := f[row*85:]
		v[0], v[1], v[2], v[3] = 0.5, 0.5, 0, 0
		v[4] = 0.35
		v[5] = 1
	}
	coco := &YOLOX{names: cocoNames, report: reported, kindOf: kinds}
	old := coco.decode(f, rows, 0.5, 832, 832, store.DefaultDetectFloor)
	all := coco.decode(f, rows, 0.5, 832, 832, store.LowestDetectFloor)
	now := analytics.AboveFloor(all, store.DefaultDetectFloor)
	if len(old) != 100 || !sameDetections(old, now) {
		t.Fatalf("0.45 gave %d boxes, 0.30 then the floor %d; want the same 100", len(old), len(now))
	}
	if old[99].Score < 0.5+49.0/300-1e-6 {
		t.Errorf("weakest kept %.3f; want the 100 strongest", old[99].Score)
	}
}
