package embed

import "math"

// Example is one embedding taught as an example of a class (Yes) or of
// what it isn't, with how much it counts.
type Example struct {
	V      []float32
	Yes    bool
	Weight float64
	// Background marks other pictures nobody picked, taught as "no"
	// because most aren't; they don't count towards the accuracy.
	Background bool
}

// Train fits a small classifier on top of the search model's embeddings:
// the model already knows what things look like, so a few examples are
// enough to tell one more thing apart. It returns one weight per
// embedding value then the bias, and the share of the examples it gets
// right. It takes milliseconds on a CPU.
//
// With a handful of examples a free classifier learns the examples
// themselves rather than what they share, and pushes away similar
// pictures nobody picked. So the weights start as the direction from the
// average "no" to the average "yes" (which only learns what they share),
// with a free part on top held small: it grows only as more examples
// call for it.
func Train(examples []Example) ([]float32, float64) {
	if len(examples) == 0 {
		return nil, 0
	}
	dim := len(examples[0].V)
	// Yes and no examples count equally in total, however many of each.
	var yesW, noW float64
	yesM, noM := make([]float64, dim), make([]float64, dim)
	for _, e := range examples {
		m := noM
		if e.Yes {
			yesW += e.Weight
			m = yesM
		} else {
			noW += e.Weight
		}
		for i, x := range e.V {
			m[i] += e.Weight * float64(x)
		}
	}
	direction := func(skip int) []float64 {
		d := make([]float64, dim)
		sw := yesW
		if skip >= 0 {
			sw -= examples[skip].Weight
		}
		var n float64
		for i := range d {
			y := yesM[i]
			if skip >= 0 {
				y -= examples[skip].Weight * float64(examples[skip].V[i])
			}
			if sw > 0 {
				d[i] = y / sw
			}
			if noW > 0 {
				d[i] -= noM[i] / noW
			}
			n += d[i] * d[i]
		}
		if n > 0 {
			for i := range d {
				d[i] /= math.Sqrt(n)
			}
		}
		return d
	}
	dir := direction(-1)
	// score = a*(dir·x) + free·x + bias, fitted by gradient descent.
	const (
		rate   = 2.0
		rounds = 500
		scale  = 16 // embeddings are unit length with small values
	)
	// The fewer examples, the smaller the free part is kept.
	l2 := 20 / float64(len(examples))
	free := make([]float64, dim)
	grad := make([]float64, dim)
	// Each "yes" is measured along the direction found from the others,
	// as a new picture would be: measured along its own, the examples
	// look more alike than the pictures they stand for.
	proj := make([]float64, len(examples))
	for k, e := range examples {
		d := dir
		if e.Yes && yesW > e.Weight {
			d = direction(k)
		}
		for i, x := range e.V {
			proj[k] += d[i] * float64(x)
		}
	}
	// Measured in spreads of the projections, so a converges quickly
	// however close together the pictures are.
	var mean, spread float64
	for _, p := range proj {
		mean += p
	}
	mean /= float64(len(proj))
	for _, p := range proj {
		spread += (p - mean) * (p - mean)
	}
	spread = math.Sqrt(spread / float64(len(proj)))
	if spread == 0 {
		spread = 1
	}
	for k := range proj {
		proj[k] /= spread
	}
	var a, bias float64
	for range rounds {
		clear(grad)
		var ga, gb float64
		for k, e := range examples {
			z := bias + a*proj[k]
			for i, x := range e.V {
				z += free[i] * float64(x) * scale
			}
			p := 1 / (1 + math.Exp(-z))
			y, cw := 0.0, e.Weight/(2*noW)
			if e.Yes {
				y, cw = 1, e.Weight/(2*yesW)
			}
			g := (p - y) * cw
			ga += g * proj[k]
			gb += g
			for i, x := range e.V {
				grad[i] += g * float64(x) * scale
			}
		}
		a -= rate * ga
		bias -= rate * gb
		// Shrinking after the step stays stable however strong l2 is.
		for i := range free {
			free[i] = (free[i] - rate*grad[i]) / (1 + rate*l2)
		}
	}
	out := make([]float32, dim+1)
	for i := range dim {
		out[i] = float32(a*dir[i]/spread + free[i]*scale)
	}
	out[dim] = float32(bias)
	right, all := 0.0, 0.0
	for _, e := range examples {
		if e.Background {
			continue
		}
		if (Classify(out, e.V) >= 0.5) == e.Yes {
			right += e.Weight
		}
		all += e.Weight
	}
	if all == 0 {
		return out, 0
	}
	return out, right / all
}

// Classify returns the probability an embedding belongs to the class.
func Classify(w []float32, v []float32) float64 {
	if len(w) != len(v)+1 {
		return 0
	}
	z := float64(w[len(v)])
	for i, x := range v {
		z += float64(w[i]) * float64(x)
	}
	return 1 / (1 + math.Exp(-z))
}

// ClassifyPacked is Classify for a packed embedding.
func ClassifyPacked(w []float32, packed []byte) float64 {
	if len(w) != len(packed)-4+1 || len(packed) < 4 {
		return 0
	}
	n := len(w) - 1
	return 1 / (1 + math.Exp(-(float64(w[n]) + Dot(w[:n], packed))))
}
