package detect

import (
	"encoding/binary"
	"math"
	"testing"
)

// pb writes protobuf fields for hand-made test models.
type pb []byte

func (p pb) varint(v uint64) pb {
	for v >= 0x80 {
		p = append(p, byte(v)|0x80)
		v >>= 7
	}
	return append(p, byte(v))
}

func (p pb) bytes(field int, b []byte) pb {
	p = p.varint(uint64(field<<3 | 2))
	return append(p.varint(uint64(len(b))), b...)
}

func (p pb) num(field int, v uint64) pb {
	return p.varint(uint64(field << 3)).varint(v)
}

// A Constant node, as PyTorch's export leaves some, becomes a weight.
func TestConstantNode(t *testing.T) {
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw, math.Float32bits(2))
	binary.LittleEndian.PutUint32(raw[4:], math.Float32bits(3))
	value := pb{}.num(1, 2).num(2, typeFloat).bytes(9, raw)
	constant := pb{}.bytes(2, []byte("k")).bytes(4, []byte("Constant")).
		bytes(5, pb{}.bytes(1, []byte("value")).bytes(5, value))
	mul := pb{}.bytes(1, []byte("x")).bytes(1, []byte("k")).bytes(2, []byte("y")).bytes(4, []byte("Mul"))
	graph := pb{}.bytes(1, constant).bytes(1, mul).
		bytes(11, pb{}.bytes(1, []byte("x"))).bytes(12, pb{}.bytes(1, []byte("y")))
	m, err := parseModel(pb{}.bytes(7, graph))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.nodes) != 1 || m.nodes[0].op != "Mul" {
		t.Fatalf("nodes %+v", m.nodes)
	}
	k := m.inits["k"]
	if k == nil || len(k.f) != 2 || k.f[0] != 2 || k.f[1] != 3 {
		t.Fatalf("k = %+v", k)
	}
	out, err := m.run(&tensor{shape: []int{2}, f: []float32{5, 7}})
	if err != nil {
		t.Fatal(err)
	}
	if y := out["y"]; y == nil || y.f[0] != 10 || y.f[1] != 21 {
		t.Fatalf("y = %+v", out["y"])
	}
}
