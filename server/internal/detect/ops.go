package detect

import (
	"fmt"
	"math"
	"runtime"
	"sync"
)

// run executes the graph in order on one input and returns the outputs.
// Values no later node needs are dropped as it goes, to keep memory low.
func (m *model) run(input *tensor) (map[string]*tensor, error) {
	vals := map[string]*tensor{}
	for k, v := range m.inits {
		vals[k] = v
	}
	if len(m.inputs) == 0 {
		return nil, fmt.Errorf("detect: model has no input")
	}
	for _, in := range m.inputs {
		if _, isInit := m.inits[in]; !isInit {
			vals[in] = input
			break
		}
	}
	lastUse := map[string]int{}
	for i, n := range m.nodes {
		for _, in := range n.inputs {
			lastUse[in] = i
		}
	}
	keep := map[string]bool{}
	for _, o := range m.outputs {
		keep[o] = true
	}
	for i, n := range m.nodes {
		in := make([]*tensor, len(n.inputs))
		for j, name := range n.inputs {
			if name == "" {
				continue
			}
			t, ok := vals[name]
			if !ok {
				return nil, fmt.Errorf("detect: %s needs %q, not computed", n.op, name)
			}
			in[j] = t
		}
		out, err := apply(n, in)
		if err != nil {
			return nil, fmt.Errorf("detect: %s: %w", n.op, err)
		}
		vals[n.outputs[0]] = out
		for _, name := range n.inputs {
			if _, isInit := m.inits[name]; !isInit && lastUse[name] == i && !keep[name] {
				delete(vals, name)
			}
		}
	}
	out := map[string]*tensor{}
	for _, o := range m.outputs {
		out[o] = vals[o]
	}
	return out, nil
}

func apply(n node, in []*tensor) (*tensor, error) {
	switch n.op {
	case "Conv":
		return conv(n, in)
	case "Sigmoid":
		out := &tensor{shape: in[0].shape, f: make([]float32, len(in[0].f))}
		for i, v := range in[0].f {
			out.f[i] = float32(1 / (1 + math.Exp(-float64(v))))
		}
		return out, nil
	case "Mul", "Add":
		return elementwise(n.op, in[0], in[1])
	case "Concat":
		return concat(int(n.attrs["axis"].i), in)
	case "Slice":
		return slice(in)
	case "MaxPool":
		return maxPool(n, in[0])
	case "Resize":
		return resize(n, in)
	case "Reshape":
		return reshape(in[0], in[1])
	case "Transpose":
		return transpose(in[0], n.attrs["perm"].ints)
	}
	return nil, fmt.Errorf("unsupported operator")
}

// parallel runs f(i) for i in [0, n) on all CPUs.
func parallel(n int, f func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		for i := range n {
			f(i)
		}
		return
	}
	var wg sync.WaitGroup
	next := make(chan int, n)
	for i := range n {
		next <- i
	}
	close(next)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f(i)
			}
		}()
	}
	wg.Wait()
}

func ints(a attr, def ...int) []int {
	if len(a.ints) == 0 {
		return def
	}
	out := make([]int, len(a.ints))
	for i, v := range a.ints {
		out[i] = int(v)
	}
	return out
}

// conv is a 2D convolution on a batch of one: x [1,C,H,W], w [M,C/g,kh,kw].
func conv(n node, in []*tensor) (*tensor, error) {
	x, w := in[0], in[1]
	var bias []float32
	if len(in) > 2 && in[2] != nil {
		bias = in[2].f
	}
	if len(x.shape) != 4 || x.shape[0] != 1 || len(w.shape) != 4 {
		return nil, fmt.Errorf("shape %v * %v", x.shape, w.shape)
	}
	C, H, W := x.shape[1], x.shape[2], x.shape[3]
	M, cpg, kh, kw := w.shape[0], w.shape[1], w.shape[2], w.shape[3]
	group := int(n.attrs["group"].i)
	if group == 0 {
		group = 1
	}
	strides := ints(n.attrs["strides"], 1, 1)
	pads := ints(n.attrs["pads"], 0, 0, 0, 0)
	dil := ints(n.attrs["dilations"], 1, 1)
	if dil[0] != 1 || dil[1] != 1 || C != cpg*group || M%group != 0 {
		return nil, fmt.Errorf("unsupported conv")
	}
	sh, sw := strides[0], strides[1]
	pt, pl := pads[0], pads[1]
	OH := (H+pads[0]+pads[2]-kh)/sh + 1
	OW := (W+pads[1]+pads[3]-kw)/sw + 1
	out := &tensor{shape: []int{1, M, OH, OW}, f: make([]float32, M*OH*OW)}
	mpg := M / group
	plane := OH * OW

	if group == C && cpg == 1 && mpg == 1 {
		// Depthwise: each channel with its own small kernel.
		parallel(M, func(m int) {
			src := x.f[m*H*W : (m+1)*H*W]
			dst := out.f[m*plane : (m+1)*plane]
			k := w.f[m*kh*kw : (m+1)*kh*kw]
			var b float32
			if bias != nil {
				b = bias[m]
			}
			for oy := range OH {
				for ox := range OW {
					s := b
					for ky := range kh {
						iy := oy*sh - pt + ky
						if iy < 0 || iy >= H {
							continue
						}
						row := src[iy*W:]
						kr := k[ky*kw:]
						for kx := range kw {
							ix := ox*sw - pl + kx
							if ix < 0 || ix >= W {
								continue
							}
							s += row[ix] * kr[kx]
						}
					}
					dst[oy*OW+ox] = s
				}
			}
		})
		return out, nil
	}

	// General case per group: build columns (im2col) unless the kernel is
	// 1x1 with stride 1, where the input already is the columns, then
	// multiply: out[m] = sum over k of w[m,k] * col[k].
	K := cpg * kh * kw
	for g := range group {
		xg := x.f[g*cpg*H*W : (g+1)*cpg*H*W]
		var col []float32
		if kh == 1 && kw == 1 && sh == 1 && sw == 1 && pt == 0 && pl == 0 {
			col = xg
		} else {
			col = make([]float32, K*plane)
			parallel(cpg, func(c int) {
				src := xg[c*H*W : (c+1)*H*W]
				for ky := range kh {
					for kx := range kw {
						dst := col[((c*kh+ky)*kw+kx)*plane:]
						for oy := range OH {
							iy := oy*sh - pt + ky
							d := dst[oy*OW : (oy+1)*OW]
							if iy < 0 || iy >= H {
								clear(d)
								continue
							}
							row := src[iy*W : (iy+1)*W]
							for ox := range d {
								ix := ox*sw - pl + kx
								if ix < 0 || ix >= W {
									d[ox] = 0
								} else {
									d[ox] = row[ix]
								}
							}
						}
					}
				}
			})
		}
		wg := w.f[g*mpg*K : (g+1)*mpg*K]
		parallel(mpg, func(mi int) {
			m := g*mpg + mi
			dst := out.f[m*plane : (m+1)*plane]
			if bias != nil {
				b := bias[m]
				for i := range dst {
					dst[i] = b
				}
			}
			wr := wg[mi*K : (mi+1)*K]
			for k, wv := range wr {
				if wv == 0 {
					continue
				}
				axpy(dst, col[k*plane:(k+1)*plane], wv)
			}
		})
	}
	return out, nil
}

// axpy adds a*x to y.
func axpy(y, x []float32, a float32) {
	x = x[:len(y)]
	i := 0
	for ; i+4 <= len(y); i += 4 {
		y[i] += a * x[i]
		y[i+1] += a * x[i+1]
		y[i+2] += a * x[i+2]
		y[i+3] += a * x[i+3]
	}
	for ; i < len(y); i++ {
		y[i] += a * x[i]
	}
}

// binary multiplies or adds two tensors of the same shape, or a tensor
// and a single number.
func elementwise(op string, a, b *tensor) (*tensor, error) {
	if len(b.f) == 1 && len(a.f) != 1 {
		a, b = b, a
	}
	if len(a.f) == 1 {
		out := &tensor{shape: b.shape, f: make([]float32, len(b.f))}
		s := a.f[0]
		for i, v := range b.f {
			if op == "Mul" {
				out.f[i] = s * v
			} else {
				out.f[i] = s + v
			}
		}
		return out, nil
	}
	if len(a.f) != len(b.f) {
		return nil, fmt.Errorf("shapes %v and %v", a.shape, b.shape)
	}
	out := &tensor{shape: a.shape, f: make([]float32, len(a.f))}
	if op == "Mul" {
		for i := range out.f {
			out.f[i] = a.f[i] * b.f[i]
		}
	} else {
		for i := range out.f {
			out.f[i] = a.f[i] + b.f[i]
		}
	}
	return out, nil
}

func concat(axis int, in []*tensor) (*tensor, error) {
	rank := len(in[0].shape)
	if axis < 0 {
		axis += rank
	}
	shape := append([]int(nil), in[0].shape...)
	shape[axis] = 0
	for _, t := range in {
		if len(t.shape) != rank {
			return nil, fmt.Errorf("ranks differ")
		}
		shape[axis] += t.shape[axis]
	}
	outer := 1
	for _, d := range shape[:axis] {
		outer *= d
	}
	out := &tensor{shape: shape}
	out.f = make([]float32, 0, outer*shape[axis]*inner(shape, axis))
	for o := range outer {
		for _, t := range in {
			chunk := t.shape[axis] * inner(t.shape, axis)
			out.f = append(out.f, t.f[o*chunk:(o+1)*chunk]...)
		}
	}
	return out, nil
}

// inner is the number of elements after an axis.
func inner(shape []int, axis int) int {
	n := 1
	for _, d := range shape[axis+1:] {
		n *= d
	}
	return n
}

// slice takes data, starts, ends, axes and steps, as in opset 10 and up,
// for 4D float data.
func slice(in []*tensor) (*tensor, error) {
	x := in[0]
	if len(x.shape) != 4 || len(in) < 3 {
		return nil, fmt.Errorf("unsupported slice")
	}
	starts, ends := in[1].i, in[2].i
	axes := []int64{0, 1, 2, 3}[:len(starts)]
	if len(in) > 3 && in[3] != nil {
		axes = in[3].i
	}
	steps := make([]int64, len(starts))
	for i := range steps {
		steps[i] = 1
	}
	if len(in) > 4 && in[4] != nil {
		steps = in[4].i
	}
	lo := []int{0, 0, 0, 0}
	st := []int{1, 1, 1, 1}
	cnt := append([]int(nil), x.shape...)
	for i, a := range axes {
		ax := int(a)
		if ax < 0 {
			ax += 4
		}
		d := int64(x.shape[ax])
		s, e, p := starts[i], ends[i], steps[i]
		if p <= 0 {
			return nil, fmt.Errorf("unsupported slice step")
		}
		if s < 0 {
			s += d
		}
		if e < 0 {
			e += d
		}
		s, e = min(max(s, 0), d), min(max(e, 0), d)
		lo[ax], st[ax] = int(s), int(p)
		cnt[ax] = max(0, int((e-s+p-1)/p))
	}
	out := &tensor{shape: cnt, f: make([]float32, cnt[0]*cnt[1]*cnt[2]*cnt[3])}
	S := x.shape
	k := 0
	for a := range cnt[0] {
		for b := range cnt[1] {
			for c := range cnt[2] {
				base := (((lo[0]+a*st[0])*S[1]+lo[1]+b*st[1])*S[2] + lo[2] + c*st[2]) * S[3]
				for d := range cnt[3] {
					out.f[k] = x.f[base+lo[3]+d*st[3]]
					k++
				}
			}
		}
	}
	return out, nil
}

func maxPool(n node, x *tensor) (*tensor, error) {
	k := ints(n.attrs["kernel_shape"])
	if len(k) != 2 || len(x.shape) != 4 {
		return nil, fmt.Errorf("unsupported pool")
	}
	strides := ints(n.attrs["strides"], 1, 1)
	pads := ints(n.attrs["pads"], 0, 0, 0, 0)
	C, H, W := x.shape[1], x.shape[2], x.shape[3]
	OH := (H+pads[0]+pads[2]-k[0])/strides[0] + 1
	OW := (W+pads[1]+pads[3]-k[1])/strides[1] + 1
	out := &tensor{shape: []int{1, C, OH, OW}, f: make([]float32, C*OH*OW)}
	parallel(C, func(c int) {
		src := x.f[c*H*W:]
		dst := out.f[c*OH*OW:]
		for oy := range OH {
			for ox := range OW {
				best := float32(math.Inf(-1))
				for ky := range k[0] {
					iy := oy*strides[0] - pads[0] + ky
					if iy < 0 || iy >= H {
						continue
					}
					for kx := range k[1] {
						ix := ox*strides[1] - pads[1] + kx
						if ix >= 0 && ix < W && src[iy*W+ix] > best {
							best = src[iy*W+ix]
						}
					}
				}
				dst[oy*OW+ox] = best
			}
		}
	})
	return out, nil
}

// resize handles nearest-neighbour upscaling by whole factors, as the
// model's feature pyramid uses.
func resize(n node, in []*tensor) (*tensor, error) {
	x := in[0]
	if n.attrs["mode"].s != "nearest" || len(in) < 3 || in[2] == nil || len(in[2].f) != 4 || len(x.shape) != 4 {
		return nil, fmt.Errorf("unsupported resize")
	}
	sc := in[2].f
	if sc[0] != 1 || sc[1] != 1 || sc[2] != float32(int(sc[2])) || sc[3] != float32(int(sc[3])) {
		return nil, fmt.Errorf("unsupported resize scales %v", sc)
	}
	fy, fx := int(sc[2]), int(sc[3])
	C, H, W := x.shape[1], x.shape[2], x.shape[3]
	OH, OW := H*fy, W*fx
	out := &tensor{shape: []int{1, C, OH, OW}, f: make([]float32, C*OH*OW)}
	for c := range C {
		for oy := range OH {
			src := x.f[(c*H+oy/fy)*W:]
			dst := out.f[(c*OH+oy)*OW:]
			for ox := range OW {
				dst[ox] = src[ox/fx]
			}
		}
	}
	return out, nil
}

func reshape(x, shape *tensor) (*tensor, error) {
	dims := make([]int, len(shape.i))
	known, unknown := 1, -1
	for i, d := range shape.i {
		switch {
		case d == -1:
			unknown = i
		case d == 0:
			dims[i] = x.shape[i]
			known *= dims[i]
		default:
			dims[i] = int(d)
			known *= dims[i]
		}
	}
	if unknown >= 0 {
		dims[unknown] = len(x.f) / known
	}
	out := &tensor{shape: dims, f: x.f}
	if out.size() != len(x.f) {
		return nil, fmt.Errorf("cannot reshape %v to %v", x.shape, shape.i)
	}
	return out, nil
}

// transpose supports swapping the last two axes of a 3D tensor.
func transpose(x *tensor, perm []int64) (*tensor, error) {
	if len(x.shape) != 3 || len(perm) != 3 || perm[0] != 0 || perm[1] != 2 || perm[2] != 1 {
		return nil, fmt.Errorf("unsupported transpose %v", perm)
	}
	B, R, C := x.shape[0], x.shape[1], x.shape[2]
	out := &tensor{shape: []int{B, C, R}, f: make([]float32, len(x.f))}
	for b := range B {
		for r := range R {
			for c := range C {
				out.f[(b*C+c)*R+r] = x.f[(b*R+r)*C+c]
			}
		}
	}
	return out, nil
}
