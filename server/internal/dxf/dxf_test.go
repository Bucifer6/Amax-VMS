package dxf

import (
	"errors"
	"image"
	"strconv"
	"strings"
	"testing"
	"time"
)

func dxfOf(pairs ...string) string { return strings.Join(pairs, "\n") + "\n" }

var sample = dxfOf(
	"0", "SECTION", "2", "HEADER", "0", "ENDSEC",
	"0", "SECTION", "2", "BLOCKS",
	"0", "BLOCK", "2", "DOOR", "10", "0", "20", "0",
	"0", "LINE", "8", "0", "10", "0", "20", "0", "11", "900", "21", "0",
	"0", "ENDBLK",
	"0", "ENDSEC",
	"0", "SECTION", "2", "ENTITIES",
	"0", "LWPOLYLINE", "8", "WALLS", "90", "4", "70", "1",
	"10", "0", "20", "0", "10", "10000", "20", "0", "10", "10000", "20", "5000", "10", "0", "20", "5000",
	"0", "CIRCLE", "10", "2500", "20", "2500", "40", "500",
	"0", "TEXT", "10", "6000", "20", "2500", "40", "300", "1", "Kitchen",
	"0", "MTEXT", "10", "6000", "20", "1500", "40", "300", "1", "{\\fArial|b0;Plant\\Proom}",
	"0", "INSERT", "2", "DOOR", "10", "4000", "20", "0", "50", "90",
	"0", "ENDSEC", "0", "EOF",
)

func dark(img image.Image, r image.Rectangle) int {
	g := img.(*image.Gray)
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if g.GrayAt(x, y).Y < 128 {
				n++
			}
		}
	}
	return n
}

func TestRender(t *testing.T) {
	if !Looks([]byte(sample)) {
		t.Fatal("not recognised as DXF")
	}
	d, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	img, err := d.Render(1040)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != 1040 || b.Dy() != 540 {
		t.Fatalf("size %v", b)
	}
	// The outer walls: the top edge (y = 5000 drawn at row 20) is dark.
	if n := dark(img, image.Rect(30, 19, 1010, 22)); n < 900 {
		t.Errorf("top wall: %d dark pixels", n)
	}
	// The circle around (2500, 2500), radius 50 px, centred at (270, 260).
	if n := dark(img, image.Rect(210, 200, 330, 320)); n < 200 {
		t.Errorf("circle: %d", n)
	}
	// The block, rotated 90 degrees at x = 4000: a vertical line at x = 420.
	if n := dark(img, image.Rect(418, 435, 423, 515)); n < 80 {
		t.Errorf("door block: %d", n)
	}
	// The text left ink to the right of x = 620.
	if n := dark(img, image.Rect(620, 200, 900, 270)); n < 50 {
		t.Errorf("text: %d", n)
	}
}

func TestMText(t *testing.T) {
	if got := cleanMText(`{\fArial|b0|i0;Plant\Proom}`); got != "Plant room" {
		t.Errorf("got %q", got)
	}
}

func TestBadFiles(t *testing.T) {
	if _, err := Parse(strings.NewReader("AutoCAD Binary DXF\r\n\x1a\x00junk")); err == nil {
		t.Error("binary DXF accepted")
	}
	if _, err := Parse(strings.NewReader(dxfOf("0", "SECTION", "2", "ENTITIES", "0", "ENDSEC", "0", "EOF"))); err == nil {
		t.Error("empty drawing accepted")
	}
}

// fanOut is a few-KB drawing whose blocks each insert the next one 20
// times, depth deep: for 8, about 25 billion entities once drawn.
func fanOut(depth int, leaf ...string) string {
	var p []string
	p = append(p, "0", "SECTION", "2", "BLOCKS")
	for i := range depth {
		p = append(p, "0", "BLOCK", "2", "B"+strconv.Itoa(i), "10", "0", "20", "0")
		for j := range 20 {
			p = append(p, "0", "INSERT", "2", "B"+strconv.Itoa(i+1), "10", strconv.Itoa(j), "20", "0")
		}
		p = append(p, "0", "ENDBLK")
	}
	p = append(p, "0", "BLOCK", "2", "B"+strconv.Itoa(depth), "10", "0", "20", "0")
	p = append(p, leaf...)
	p = append(p, "0", "ENDBLK", "0", "ENDSEC",
		"0", "SECTION", "2", "ENTITIES",
		"0", "LINE", "10", "0", "20", "0", "11", "100", "21", "100",
		"0", "INSERT", "2", "B0", "10", "0", "20", "0",
		"0", "ENDSEC", "0", "EOF")
	return dxfOf(p...)
}

func TestDrawingTooComplex(t *testing.T) {
	for name, leaf := range map[string][]string{
		"labels":  {"0", "TEXT", "10", "0", "20", "0", "40", "1", "1", "x"},
		"nothing": nil,
		"lines":   {"0", "LINE", "10", "0", "20", "0", "11", "1", "21", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := Parse(strings.NewReader(fanOut(8, leaf...)))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if _, err := d.Render(1000); !errors.Is(err, ErrTooComplex) {
				t.Fatalf("got %v, want too complex", err)
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %v to refuse", took)
			}
		})
	}
}

// TestTooMuchInk checks that lines within the other limits, but each
// crossing the whole picture, stop being drawn once they would take too
// long.
func TestTooMuchInk(t *testing.T) {
	var leaf []string
	for range 10 {
		leaf = append(leaf, "0", "LINE", "10", "0", "20", "0", "11", "100", "21", "100")
	}
	d, err := Parse(strings.NewReader(fanOut(4, leaf...)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Render(2000); !errors.Is(err, ErrTooComplex) {
		t.Fatalf("got %v, want too complex", err)
	}
}

func TestHugeArcAngles(t *testing.T) {
	d, err := Parse(strings.NewReader(dxfOf(
		"0", "SECTION", "2", "ENTITIES",
		"0", "LINE", "10", "0", "20", "0", "11", "100", "21", "100",
		"0", "ARC", "10", "50", "20", "50", "40", "10", "50", "1e300", "51", "0",
		"0", "ARC", "10", "50", "20", "50", "40", "10", "50", "0", "51", "1e12",
		"0", "ENDSEC", "0", "EOF")))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := d.Render(500)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an arc with a huge angle did not finish")
	}
}
