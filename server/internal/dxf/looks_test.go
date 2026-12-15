package dxf

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

// The server decides from the start of an upload whether it may be a DXF
// drawing, before it reads the rest: no file Looks takes for one may be
// ruled out by its start.
func TestMightBe(t *testing.T) {
	var img bytes.Buffer
	png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	plan := "0\nSECTION\n2\nENTITIES\n0\nLINE\n10\n0\n20\n0\n11\n5\n21\n5\n0\nENDSEC\n0\nEOF\n"
	late := strings.Repeat("999\nfill\n", 400) + plan
	for _, c := range []struct {
		name  string
		data  []byte
		might bool
	}{
		{"a plan", []byte(plan), true},
		{"a plan with a long comment first", []byte(late), false},
		{"a picture", img.Bytes(), false},
		{"nothing", nil, false},
	} {
		head := c.data[:min(len(c.data), HeadLen)]
		if got := MightBe(head); got != c.might {
			t.Errorf("%s: MightBe %t, want %t", c.name, got, c.might)
		}
		if Looks(c.data) && !MightBe(head) {
			t.Errorf("%s: Looks a DXF, but its start rules one out", c.name)
		}
	}
}
