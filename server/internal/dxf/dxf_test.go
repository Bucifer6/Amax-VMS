package dxf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
	d, err := Parse(context.Background(), strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	img, err := d.Render(context.Background(), 1040)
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
	if _, err := Parse(context.Background(), strings.NewReader("AutoCAD Binary DXF\r\n\x1a\x00junk")); err == nil {
		t.Error("binary DXF accepted")
	}
	if _, err := Parse(context.Background(), strings.NewReader(dxfOf("0", "SECTION", "2", "ENTITIES", "0", "ENDSEC", "0", "EOF"))); err == nil {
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
			d, err := Parse(context.Background(), strings.NewReader(fanOut(8, leaf...)))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if _, err := d.Render(context.Background(), 1000); !errors.Is(err, ErrTooComplex) {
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
	d, err := Parse(context.Background(), strings.NewReader(fanOut(4, leaf...)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Render(context.Background(), 2000); !errors.Is(err, ErrTooComplex) {
		t.Fatalf("got %v, want too complex", err)
	}
}

func TestHugeArcAngles(t *testing.T) {
	d, err := Parse(context.Background(), strings.NewReader(dxfOf(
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
		_, err := d.Render(context.Background(), 500)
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

// uploadLimit is the largest plan an upload may be (MaxMapImage in
// internal/api).
const uploadLimit = 15 << 20

// drawWithin parses and draws data as an upload does, and fails the test
// if that takes longer than budget.
func drawWithin(t *testing.T, data []byte, budget time.Duration) (image.Image, error) {
	t.Helper()
	if len(data) > uploadLimit {
		t.Fatalf("%d bytes is over the upload limit", len(data))
	}
	if !Looks(data) {
		t.Fatal("not taken as DXF")
	}
	type result struct {
		img image.Image
		err error
	}
	done := make(chan result, 1)
	start := time.Now()
	go func() {
		d, err := Parse(context.Background(), bytes.NewReader(data))
		if err != nil {
			done <- result{nil, err}
			return
		}
		img, err := d.Render(context.Background(), 4000)
		done <- result{img, err}
	}()
	select {
	case r := <-done:
		t.Logf("%d bytes drawn in %v: %v", len(data), time.Since(start).Round(time.Millisecond), r.err)
		return r.img, r.err
	case <-time.After(budget):
		t.Fatalf("drawing %d bytes took over %v", len(data), budget)
		return nil, nil
	}
}

// crafted builds a DXF file: a block A holding blockEnt, then the
// entities: a line, entsHead, and an insert of A, n times.
func crafted(blockEnt func(b *strings.Builder), entsHead func(b *strings.Builder), inserts int) []byte {
	var b strings.Builder
	b.WriteString("0\nSECTION\n2\nBLOCKS\n0\nBLOCK\n2\nA\n10\n0\n20\n0\n")
	if blockEnt != nil {
		blockEnt(&b)
	}
	b.WriteString("0\nENDBLK\n0\nENDSEC\n0\nSECTION\n2\nENTITIES\n0\nLINE\n10\n0\n20\n0\n11\n100\n21\n100\n")
	if entsHead != nil {
		entsHead(&b)
	}
	for range inserts {
		b.WriteString("0\nINSERT\n2\nA\n")
	}
	b.WriteString("0\nENDSEC\n0\nEOF\n")
	return []byte(b.String())
}

// TestCraftedFilesDrawQuickly checks that files within the upload limit
// built to make the most work per byte are drawn, or refused, in a few
// seconds (finding INPUT-2). They used to take from minutes to hours.
func TestCraftedFilesDrawQuickly(t *testing.T) {
	for name, data := range map[string][]byte{
		// One MTEXT in 3.5 million parts: joining them one at a time
		// copied the text over and over.
		"long mtext": crafted(nil, func(b *strings.Builder) {
			b.WriteString("0\nMTEXT\n10\n1\n20\n1\n40\n1\n")
			for range 3_500_000 {
				b.WriteString("3\na\n")
			}
			b.WriteString("1\nx\n")
		}, 0),
		// A line with 2.5 million unused codes, inserted 400,000 times:
		// each insert looked through all the codes again.
		"fat line inserted": crafted(func(b *strings.Builder) {
			b.WriteString("0\nLINE\n")
			for range 2_500_000 {
				b.WriteString("9\n\n")
			}
			b.WriteString("10\n0\n20\n0\n11\n1\n21\n1\n")
		}, nil, 400_000),
		// The same with a polyline, whose codes were all read as numbers
		// on each insert.
		"fat polyline inserted": crafted(func(b *strings.Builder) {
			b.WriteString("0\nLWPOLYLINE\n10\n0\n20\n0\n10\n1\n20\n1\n")
			for range 2_000_000 {
				b.WriteString("9\n\n")
			}
		}, nil, 500_000),
		// A half-megabyte text inserted a million times: each insert
		// cleaned the whole text again.
		"long text inserted": crafted(func(b *strings.Builder) {
			b.WriteString("0\nTEXT\n10\n0\n20\n0\n40\n1\n1\n")
			b.WriteString(strings.Repeat("{\\fArial;ab}", 512<<10/12))
			b.WriteString("\n")
		}, nil, 900_000),
		// The same with an insert naming a block by a long name, among
		// enough blocks that looking it up means reading all the name:
		// each insert looked the name up again.
		"long block name inserted": crafted(func(b *strings.Builder) {
			b.WriteString("0\nINSERT\n2\n")
			b.WriteString(strings.Repeat("n", 960<<10))
			b.WriteString("\n")
			for i := range 20 {
				fmt.Fprintf(b, "0\nENDBLK\n0\nBLOCK\n2\nB%d\n", i)
			}
		}, nil, 900_000),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := drawWithin(t, data, 10*time.Second); err != nil && !errors.Is(err, ErrTooComplex) {
				t.Fatal(err)
			}
		})
	}
}

// honestPlan writes a floor plan as CAD programs save it, with handles,
// layers and subclass markers, size bytes long: rooms in a grid, each
// with walls, a door block and swing, a window polyline and a name.
func honestPlan(size int) []byte {
	var b strings.Builder
	h := 0x100
	ent := func(typ, layer, sub string) {
		h++
		fmt.Fprintf(&b, "  0\n%s\n  5\n%X\n330\n1F\n100\nAcDbEntity\n  8\n%s\n100\n%s\n", typ, h, layer, sub)
	}
	num := func(code int, v float64) { fmt.Fprintf(&b, "%3d\n%.4f\n", code, v) }
	b.WriteString("  0\nSECTION\n  2\nHEADER\n  9\n$ACADVER\n  1\nAC1015\n  0\nENDSEC\n")
	b.WriteString("  0\nSECTION\n  2\nBLOCKS\n  0\nBLOCK\n  5\n20\n100\nAcDbEntity\n  8\n0\n100\nAcDbBlockBegin\n  2\nDOOR900\n 70\n0\n 10\n0.0\n 20\n0.0\n 30\n0.0\n")
	ent("LINE", "DOORS", "AcDbLine")
	num(10, 0)
	num(20, 0)
	num(11, 0)
	num(21, 900)
	ent("ARC", "DOORS", "AcDbCircle")
	num(10, 0)
	num(20, 0)
	num(40, 900)
	b.WriteString("100\nAcDbArc\n")
	num(50, 0)
	num(51, 90)
	b.WriteString("  0\nENDBLK\n  5\n21\n100\nAcDbEntity\n  8\n0\n100\nAcDbBlockEnd\n  0\nENDSEC\n")
	b.WriteString("  0\nSECTION\n  2\nENTITIES\n")
	const room = 4000.0
	for i := 0; b.Len() < size-2000; i++ {
		x, y := float64(i%125)*room, float64(i/125)*room
		ent("LWPOLYLINE", "WALLS", "AcDbPolyline")
		b.WriteString(" 90\n4\n 70\n1\n 43\n0.0\n")
		for _, p := range [][2]float64{{0, 0}, {room, 0}, {room, room}, {0, room}} {
			num(10, x+p[0])
			num(20, y+p[1])
		}
		for k := range 3 {
			ent("LINE", "FURNITURE", "AcDbLine")
			num(10, x+500+float64(k)*800)
			num(20, y+500)
			num(30, 0)
			num(11, x+1100+float64(k)*800)
			num(21, y+1500)
			num(31, 0)
		}
		ent("INSERT", "DOORS", "AcDbBlockReference")
		b.WriteString("  2\nDOOR900\n")
		num(10, x+300)
		num(20, y)
		num(30, 0)
		num(50, float64(i%4)*90)
		ent("TEXT", "ROOMS", "AcDbText")
		num(10, x+400)
		num(20, y+room/2)
		num(30, 0)
		num(40, 1000)
		fmt.Fprintf(&b, "  1\nRoom %d.%02d\n100\nAcDbText\n", i/125, i%125)
		ent("MTEXT", "NOTES", "AcDbMText")
		num(10, x+400)
		num(20, y+room/2-400)
		num(40, 120)
		b.WriteString("  3\n{\\fArial|b0|i0|c0|p34;Fire exit route, keep clear at all times. Floor finish: vinyl. Ceiling: suspended tiles at 2700. }\n  1\n{\\fArial|b0|i0|c0|p34;Smoke detector and sounder on the ceiling.\\PDoor held open on a magnet.}\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	return []byte(b.String())
}

// TestBigHonestPlanDraws checks that a real floor plan as big as an
// upload may be is still drawn, with its walls and all its room names.
func TestBigHonestPlanDraws(t *testing.T) {
	data := honestPlan(uploadLimit)
	img, err := drawWithin(t, data, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if n := dark(img, img.Bounds()); n < 500_000 {
		t.Errorf("only %d dark pixels", n)
	}
	d, err := Parse(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	names := bytes.Count(data, []byte("\nROOMS\n"))
	if _, n, err := d.render(context.Background(), 4000); err != nil || n.drawn != names || n.left != 0 {
		t.Errorf("%d labels drawn of %d, %d left out, %v", n.drawn, names, n.left, err)
	}
}

// TestManyBigLabelsDrawQuickly checks that labels can't take long to
// draw either: 50,000 of the longest labels at the largest size.
func TestManyBigLabelsDrawQuickly(t *testing.T) {
	data := crafted(func(b *strings.Builder) {
		b.WriteString("0\nTEXT\n10\n0\n20\n50\n40\n10\n1\n")
		b.WriteString(strings.Repeat("WM", 2000))
		b.WriteString("\n")
	}, nil, 60_000)
	if _, err := drawWithin(t, data, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	d, err := Parse(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, n, err := d.render(context.Background(), 4000); err != nil || n.left == 0 {
		t.Errorf("%d labels drawn, %d left out, %v", n.drawn, n.left, err)
	}
}

// TestStopsWhenAsked checks that parsing and drawing stop once their
// context is done, as when the upload's client goes away.
func TestStopsWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Parse(ctx, strings.NewReader(sample)); !errors.Is(err, ErrTooComplex) {
		t.Errorf("parse: %v", err)
	}
	d, err := Parse(context.Background(), strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Render(ctx, 1000); !errors.Is(err, ErrTooComplex) {
		t.Errorf("render: %v", err)
	}
}

// TestMTextParts checks that an MTEXT split into parts is read in order,
// and that a text too long to draw is cut short.
func TestMTextParts(t *testing.T) {
	d, err := Parse(context.Background(), strings.NewReader(dxfOf(
		"0", "SECTION", "2", "ENTITIES",
		"0", "MTEXT", "10", "0", "20", "0", "3", "Plant ", "3", "room ", "1", "north",
		"0", "TEXT", "10", "0", "20", "0", "1", "a"+strings.Repeat("é", maxText),
		"0", "ENDSEC", "0", "EOF")))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.texts[d.ents[0].ref]; got != "Plant room north" {
		t.Errorf("mtext %q", got)
	}
	if got := d.texts[d.ents[1].ref]; len(got) != maxText-1 || !utf8.ValidString(got) {
		t.Errorf("long text: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}
