package embed

import (
	"math"
	"math/rand/v2"
	"testing"
)

// unit returns a random unit vector leaning towards dir.
func unit(r *rand.Rand, dir []float64, lean float64) []float32 {
	v := make([]float32, len(dir))
	var n float64
	for i := range v {
		x := r.NormFloat64()*0.05 + dir[i]*lean
		v[i] = float32(x)
		n += x * x
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(n))
	}
	return v
}

func TestTrain(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const dim = 64
	a, b := make([]float64, dim), make([]float64, dim)
	for i := range dim {
		a[i], b[i] = r.NormFloat64()*0.1, r.NormFloat64()*0.1
	}
	var ex []Example
	for range 8 {
		ex = append(ex, Example{V: unit(r, a, 1), Yes: true, Weight: 1})
	}
	for range 40 {
		ex = append(ex, Example{V: unit(r, b, 1), Weight: 1})
	}
	w, acc := Train(ex)
	if acc < 0.95 {
		t.Fatalf("accuracy %v", acc)
	}
	// New pictures it hasn't seen.
	right := 0
	for i := range 100 {
		yes := i%2 == 0
		dir := b
		if yes {
			dir = a
		}
		v := unit(r, dir, 1)
		if p := ClassifyPacked(w, Pack(v)); (p >= 0.5) == yes {
			right++
		}
		if math.Abs(Classify(w, v)-ClassifyPacked(w, Pack(v))) > 0.05 {
			t.Fatal("packed and plain disagree")
		}
	}
	if right < 95 {
		t.Fatalf("%d of 100 new ones right", right)
	}
	if w, _ := Train(nil); w != nil {
		t.Fatal("trained on nothing")
	}
}
