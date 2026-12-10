// Package detect finds people and vehicles in pictures with a small
// neural network (YOLOX-nano), run by a minimal ONNX interpreter written
// in Go, so the server needs no native libraries.
package detect

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
)

// The parts of an ONNX model this package reads, decoded straight from
// the protobuf wire format.

type model struct {
	mu      sync.Mutex
	nodes   []node
	inits   map[string]*tensor
	inputs  []string
	outputs []string
}

type node struct {
	op      string
	inputs  []string
	outputs []string
	attrs   map[string]attr
}

type attr struct {
	i    int64
	f    float32
	s    string
	ints []int64
	t    *tensor
}

var errModel = errors.New("detect: unreadable model")

// wire reads protobuf fields.
type wire struct {
	b   []byte
	err error
}

func (w *wire) varint() uint64 {
	v, n := binary.Uvarint(w.b)
	if n <= 0 {
		w.err = errModel
		w.b = nil
		return 0
	}
	w.b = w.b[n:]
	return v
}

// next returns the next field's number, wire type and, for
// length-delimited fields, its bytes.
func (w *wire) next() (field int, typ int, val uint64, data []byte, ok bool) {
	if len(w.b) == 0 || w.err != nil {
		return 0, 0, 0, nil, false
	}
	key := w.varint()
	field, typ = int(key>>3), int(key&7)
	switch typ {
	case 0:
		val = w.varint()
	case 1:
		if len(w.b) < 8 {
			w.err = errModel
			return 0, 0, 0, nil, false
		}
		val = binary.LittleEndian.Uint64(w.b)
		w.b = w.b[8:]
	case 2:
		n := w.varint()
		if n > uint64(len(w.b)) {
			w.err = errModel
			return 0, 0, 0, nil, false
		}
		data = w.b[:n]
		w.b = w.b[n:]
	case 5:
		if len(w.b) < 4 {
			w.err = errModel
			return 0, 0, 0, nil, false
		}
		val = uint64(binary.LittleEndian.Uint32(w.b))
		w.b = w.b[4:]
	default:
		w.err = errModel
		return 0, 0, 0, nil, false
	}
	return field, typ, val, data, w.err == nil
}

func parseModel(b []byte) (*model, error) {
	w := &wire{b: b}
	var graph []byte
	for {
		f, _, _, data, ok := w.next()
		if !ok {
			break
		}
		if f == 7 {
			graph = data
		}
	}
	if w.err != nil || graph == nil {
		return nil, errModel
	}
	m := &model{inits: map[string]*tensor{}}
	g := &wire{b: graph}
	for {
		f, _, _, data, ok := g.next()
		if !ok {
			break
		}
		switch f {
		case 1:
			n, err := parseNode(data)
			if err != nil {
				return nil, err
			}
			// A Constant is a weight written as a node, as PyTorch's export
			// leaves some: keep it with the weights.
			if v := n.attrs["value"].t; n.op == "Constant" && v != nil && len(n.outputs) == 1 {
				m.inits[n.outputs[0]] = v
				continue
			}
			m.nodes = append(m.nodes, n)
		case 5:
			name, t, err := parseTensor(data)
			if err != nil {
				return nil, err
			}
			m.inits[name] = t
		case 11, 12:
			name := valueInfoName(data)
			if f == 11 {
				m.inputs = append(m.inputs, name)
			} else {
				m.outputs = append(m.outputs, name)
			}
		}
	}
	if g.err != nil {
		return nil, g.err
	}
	return m, nil
}

func valueInfoName(b []byte) string {
	w := &wire{b: b}
	for {
		f, _, _, data, ok := w.next()
		if !ok {
			return ""
		}
		if f == 1 {
			return string(data)
		}
	}
}

func parseNode(b []byte) (node, error) {
	n := node{attrs: map[string]attr{}}
	w := &wire{b: b}
	for {
		f, _, _, data, ok := w.next()
		if !ok {
			break
		}
		switch f {
		case 1:
			n.inputs = append(n.inputs, string(data))
		case 2:
			n.outputs = append(n.outputs, string(data))
		case 4:
			n.op = string(data)
		case 5:
			name, a, err := parseAttr(data)
			if err != nil {
				return n, err
			}
			n.attrs[name] = a
		}
	}
	return n, w.err
}

func parseAttr(b []byte) (string, attr, error) {
	var name string
	var a attr
	w := &wire{b: b}
	for {
		f, typ, val, data, ok := w.next()
		if !ok {
			break
		}
		switch f {
		case 1:
			name = string(data)
		case 2:
			a.f = math.Float32frombits(uint32(val))
		case 3:
			a.i = int64(val)
		case 4:
			a.s = string(data)
		case 5: // a tensor, as Constant nodes hold
			_, t, err := parseTensor(data)
			if err != nil {
				return "", a, err
			}
			a.t = t
		case 8:
			if typ == 2 { // packed
				p := &wire{b: data}
				for len(p.b) > 0 && p.err == nil {
					a.ints = append(a.ints, int64(p.varint()))
				}
				if p.err != nil {
					return "", a, p.err
				}
			} else {
				a.ints = append(a.ints, int64(val))
			}
		}
	}
	return name, a, w.err
}

// tensor is a dense array of float32, or of int64 for shapes and indexes.
type tensor struct {
	shape []int
	f     []float32
	i     []int64
}

func (t *tensor) size() int {
	n := 1
	for _, d := range t.shape {
		n *= d
	}
	return n
}

const (
	typeFloat = 1
	typeInt64 = 7
)

func parseTensor(b []byte) (string, *tensor, error) {
	var name string
	var dtype int
	var raw []byte
	t := &tensor{}
	w := &wire{b: b}
	for {
		f, typ, val, data, ok := w.next()
		if !ok {
			break
		}
		switch f {
		case 1:
			if typ == 2 {
				p := &wire{b: data}
				for len(p.b) > 0 && p.err == nil {
					t.shape = append(t.shape, int(p.varint()))
				}
			} else {
				t.shape = append(t.shape, int(val))
			}
		case 2:
			dtype = int(val)
		case 4: // float_data, packed
			for i := 0; i+4 <= len(data); i += 4 {
				t.f = append(t.f, math.Float32frombits(binary.LittleEndian.Uint32(data[i:])))
			}
		case 7: // int64_data, packed
			p := &wire{b: data}
			for len(p.b) > 0 && p.err == nil {
				t.i = append(t.i, int64(p.varint()))
			}
		case 8:
			name = string(data)
		case 9:
			raw = data
		}
	}
	if w.err != nil {
		return "", nil, w.err
	}
	n := t.size()
	if n < 0 || n > 1<<26 {
		return "", nil, fmt.Errorf("%w: tensor %q too large", errModel, name)
	}
	switch dtype {
	case typeFloat:
		if raw != nil {
			if len(raw) != 4*n {
				return "", nil, fmt.Errorf("%w: tensor %q size", errModel, name)
			}
			t.f = make([]float32, n)
			for i := range t.f {
				t.f[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
			}
		}
		if len(t.f) != n {
			return "", nil, fmt.Errorf("%w: tensor %q size", errModel, name)
		}
	case typeInt64:
		if raw != nil {
			if len(raw) != 8*n {
				return "", nil, fmt.Errorf("%w: tensor %q size", errModel, name)
			}
			t.i = make([]int64, n)
			for i := range t.i {
				t.i[i] = int64(binary.LittleEndian.Uint64(raw[8*i:]))
			}
		}
		if len(t.i) != n {
			return "", nil, fmt.Errorf("%w: tensor %q size", errModel, name)
		}
	default:
		return "", nil, fmt.Errorf("%w: tensor %q has type %d", errModel, name, dtype)
	}
	return name, t, nil
}
