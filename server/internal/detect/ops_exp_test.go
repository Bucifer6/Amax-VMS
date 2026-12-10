package detect

import (
	"math"
	"testing"
)

func TestExpf(t *testing.T) {
	for x := float32(-87); x <= 88; x += 0.0137 {
		want := math.Exp(float64(x))
		got := float64(expf(x))
		if math.Abs(got-want) > 1e-6*want {
			t.Fatalf("expf(%g) = %g, want %g", x, got, want)
		}
	}
	if expf(-1000) != 0 || !math.IsInf(float64(expf(1000)), 1) {
		t.Fatal("expf out of range")
	}
}
