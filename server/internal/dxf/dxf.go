// Package dxf draws the plan in an AutoCAD DXF file (the text format) as a
// picture, so CAD floor plans can be used as site maps. It draws lines,
// polylines, circles, arcs, text and blocks; hatches, dimensions and
// colours are left out, since a site map needs the walls and room names.
package dxf

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// HeadLen is how much of the start of a file MightBe needs.
const HeadLen = 2048

// MightBe reports whether a file that starts with head (its first
// HeadLen bytes, or all of a shorter one) may be a text DXF file. Looks
// is never true of a file MightBe rules out.
func MightBe(head []byte) bool {
	return bytes.Contains(head[:min(len(head), HeadLen)], []byte("SECTION"))
}

// Looks reports whether data seems to be a text DXF file.
func Looks(data []byte) bool {
	return MightBe(data) && bytes.Contains(data, []byte("ENTITIES"))
}

// kind is an entity type the walker draws or reads; others are skipped
// when parsing.
type kind uint8

const (
	kLine kind = iota + 1
	kLWPolyline
	kPolyline
	kVertex
	kSeqEnd
	kCircle
	kArc
	kText
	kMText
	kInsert
)

var kinds = map[string]kind{
	"LINE": kLine, "LWPOLYLINE": kLWPolyline, "POLYLINE": kPolyline, "VERTEX": kVertex, "SEQEND": kSeqEnd,
	"CIRCLE": kCircle, "ARC": kArc, "TEXT": kText, "MTEXT": kMText, "INSERT": kInsert,
}

// numCodes lists, for each kind, the group codes the walker reads
// numbers from, in the order the entity keeps them.
var numCodes = [...][]int{
	kLine:       {10, 20, 11, 21},
	kLWPolyline: {70},
	kPolyline:   {70},
	kVertex:     {10, 20},
	kCircle:     {10, 20, 40},
	kArc:        {10, 20, 40, 50, 51},
	kText:       {10, 20, 40},
	kMText:      {10, 20, 40},
	kInsert:     {10, 20, 41, 42, 50},
}

func slot(k kind, code int) int {
	for i, c := range numCodes[k] {
		if c == code {
			return i
		}
	}
	return -1
}

// noBlock is an INSERT's ref when the block it names isn't in the file.
const noBlock = math.MaxUint32

// entity is one entity the walker draws, read out of its group codes
// once when the file is parsed: looking up a number, the text or the
// block costs the same however the entity was written.
type entity struct {
	kind    kind
	set, ok uint8 // per slot: given, and given as a number
	// ref is, for TEXT and MTEXT, the label in Drawing.texts; for INSERT,
	// the block in Drawing.list; for LWPOLYLINE, the first vertex's x in
	// Drawing.pts, with n vertices.
	ref, n uint32
	num    [5]float64
}

// f is the entity's first number for code, or 0.
func (e *entity) f(code int) float64 {
	if i := slot(e.kind, code); i >= 0 {
		return e.num[i]
	}
	return 0
}

// fOr is the entity's first number for code, or def if it gave none.
func (e *entity) fOr(code int, def float64) float64 {
	if i := slot(e.kind, code); i >= 0 && e.ok&(1<<i) != 0 {
		return e.num[i]
	}
	return def
}

type block struct {
	baseX, baseY float64
	ents         []entity
}

// Drawing is a parsed DXF file.
type Drawing struct {
	ents  []entity
	list  []*block  // the blocks, as INSERTs refer to them
	texts []string  // the labels
	pts   []float64 // the vertices of the polylines: x, y, x, y...
}

const (
	maxPairs = 20_000_000
	maxEnts  = 1_000_000 // entities kept; a 15 MB plan has well under half this
	maxText  = 16 << 10  // bytes of one label's text kept, before cleaning
)

// Parse reads a text DXF file. It stops with ErrTooComplex once ctx is
// done.
func Parse(ctx context.Context, r io.Reader) (*Drawing, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	d := &Drawing{}
	blocks := map[string]uint32{} // block names
	var names []string            // each INSERT's block name, in the order read
	var (
		section       string
		blk           *block
		inBlockHeader bool
		open          bool   // an entity is being read
		cur           entity // the entity being read, if it is one to keep
		text          []byte // its text so far: an MTEXT's code-3 parts, in order
		text1, name   string // its first code 1 (a TEXT's text, the end of an MTEXT's) and 2
		has1, has2    bool
		xs, ys        []float64 // its vertices so far
		seen, kept    int
	)
	flush := func() error {
		if !open {
			return nil
		}
		open = false
		switch cur.kind {
		case 0:
			return nil
		case kText, kMText:
			cur.ref = uint32(len(d.texts))
			d.texts = append(d.texts, cleanMText(string(appendText(text, []byte(text1)))))
		case kInsert:
			cur.ref = uint32(len(names))
			names = append(names, name)
		case kLWPolyline:
			n := min(len(xs), len(ys))
			cur.ref, cur.n = uint32(len(d.pts)), uint32(n)
			for j := range n {
				d.pts = append(d.pts, xs[j], ys[j])
			}
		}
		if kept++; kept > maxEnts {
			return ErrTooComplex
		}
		if section == "BLOCKS" && blk != nil {
			blk.ents = append(blk.ents, cur)
		} else {
			d.ents = append(d.ents, cur)
		}
		return nil
	}
	for n := 0; ; n++ {
		if !sc.Scan() {
			break
		}
		code, err := strconv.Atoi(string(bytes.TrimSpace(sc.Bytes())))
		if !sc.Scan() {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("dxf: line %d is not a group code; is this a binary DXF? Save it as ASCII DXF", n*2+1)
		}
		if n >= maxPairs {
			return nil, errors.New("dxf: the file is too big")
		}
		if n%(1<<16) == 0 && ctx.Err() != nil {
			return nil, ErrTooComplex
		}
		val := bytes.TrimRight(sc.Bytes(), "\r")
		if code != 0 {
			switch {
			case inBlockHeader && blk != nil:
				switch code {
				case 2:
					blocks[string(val)] = uint32(len(d.list) - 1)
				case 10:
					blk.baseX, _ = strconv.ParseFloat(string(bytes.TrimSpace(val)), 64)
				case 20:
					blk.baseY, _ = strconv.ParseFloat(string(bytes.TrimSpace(val)), 64)
				}
			case open:
				switch k := cur.kind; {
				case k == 0:
				case k == kLWPolyline && (code == 10 || code == 20):
					v, _ := strconv.ParseFloat(string(bytes.TrimSpace(val)), 64)
					if code == 10 {
						xs = append(xs, v)
					} else {
						ys = append(ys, v)
					}
				case code == 1 && (k == kText || k == kMText):
					if !has1 {
						has1, text1 = true, string(val)
					}
				case code == 2 && k == kInsert:
					if !has2 {
						has2, name = true, string(val)
					}
				case code == 3 && k == kMText:
					text = appendText(text, val)
				default:
					if i := slot(k, code); i >= 0 && cur.set&(1<<i) == 0 {
						v, err := strconv.ParseFloat(string(bytes.TrimSpace(val)), 64)
						cur.num[i] = v
						cur.set |= 1 << i
						if err == nil {
							cur.ok |= 1 << i
						}
					}
				}
			case code == 2 && section == "":
				section = string(val)
			}
			continue
		}
		if err := flush(); err != nil {
			return nil, err
		}
		inBlockHeader = false
		v := bytes.TrimSpace(val)
		switch string(v) {
		case "SECTION":
			section = ""
		case "ENDSEC":
			section = "-"
		case "BLOCK":
			blk = &block{}
			d.list = append(d.list, blk)
			inBlockHeader = true
		case "ENDBLK":
			blk = nil
		case "EOF":
			return d.done(seen, blocks, names)
		default:
			if section == "ENTITIES" || (section == "BLOCKS" && blk != nil) {
				if section == "ENTITIES" {
					seen++
				}
				open = true
				cur = entity{kind: kinds[string(v)]}
				text, text1, name, has1, has2 = text[:0], "", "", false, false
				xs, ys = xs[:0], ys[:0]
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return d.done(seen, blocks, names)
}

// done finishes parsing: each INSERT, which has its block's name in
// names, gets the block itself, so drawing it needn't look up the name
// each time.
func (d *Drawing) done(seen int, blocks map[string]uint32, names []string) (*Drawing, error) {
	if seen == 0 {
		return nil, errors.New("dxf: the drawing has nothing in it")
	}
	resolve := func(ents []entity) {
		for i := range ents {
			if e := &ents[i]; e.kind == kInsert {
				b, ok := blocks[names[e.ref]]
				if !ok {
					b = noBlock
				}
				e.ref = b
			}
		}
	}
	for _, b := range d.list {
		resolve(b.ents)
	}
	resolve(d.ents)
	return d, nil
}

// appendText adds s to a label's text, up to maxText bytes in all and
// without cutting a character in two.
func appendText(text, s []byte) []byte {
	if room := max(maxText-len(text), 0); len(s) > room {
		for room > 0 && !utf8.RuneStart(s[room]) {
			room--
		}
		s = s[:room]
	}
	return append(text, s...)
}

// xf maps drawing coordinates through block inserts.
type xf struct {
	a, b, c, d, e, f float64 // x' = a*x + b*y + c; y' = d*x + e*y + f
}

var identity = xf{1, 0, 0, 0, 1, 0}

func (t xf) apply(x, y float64) (float64, float64) {
	return t.a*x + t.b*y + t.c, t.d*x + t.e*y + t.f
}

func (t xf) then(u xf) xf {
	// u after t: u(t(p)).
	return xf{
		u.a*t.a + u.b*t.d, u.a*t.b + u.b*t.e, u.a*t.c + u.b*t.f + u.c,
		u.d*t.a + u.e*t.d, u.d*t.b + u.e*t.e, u.d*t.c + u.e*t.f + u.f,
	}
}

func (t xf) scale() float64 { return math.Sqrt(math.Abs(t.a*t.e - t.b*t.d)) }

type seg struct{ x1, y1, x2, y2 float64 }

type label struct {
	x, y, h float64
	text    string
}

// ErrTooComplex is returned for a drawing that would take too much memory
// or time to draw, such as a small file whose blocks insert each other
// many times over.
var ErrTooComplex = errors.New("dxf: the drawing is too complex")

// What drawing one file may take. A real floor plan of the largest file
// accepted (15 MB) stays well inside these; a crafted one is stopped
// after a few seconds' work instead of running the server out of
// memory.
const (
	maxVisits  = 2_000_000   // entities walked, counting each block insert's again
	maxSegs    = 4_000_000   // line segments
	maxLabels  = 50_000      // labels drawn; more are left out
	maxInk     = 200_000_000 // pixel steps drawing the lines
	maxTextInk = 200_000_000 // work drawing the labels (see drawLabel); more are left out
)

// walker collects the segments and labels of a drawing within the limits.
type walker struct {
	ctx    context.Context
	d      *Drawing
	segs   []seg
	labels []label
	visits int
}

// walk adds every line segment and label of ents, after block inserts.
func (w *walker) walk(ents []entity, t xf, depth int) error {
	if depth > 8 {
		return nil
	}
	full := false
	add := func(x1, y1, x2, y2 float64) {
		if len(w.segs) >= maxSegs {
			full = true
			return
		}
		ax, ay := t.apply(x1, y1)
		bx, by := t.apply(x2, y2)
		w.segs = append(w.segs, seg{ax, ay, bx, by})
	}
	arc := func(cx, cy, r, from, to float64) {
		if r <= 0 || math.IsNaN(from) || math.IsNaN(to) || math.IsInf(from, 0) || math.IsInf(to, 0) {
			return
		}
		// Within one turn, so a huge angle can't make thousands of
		// pieces or, past what a float can add 360 to, never end.
		if to-from < 360 {
			from, to = math.Mod(from, 360), math.Mod(to, 360)
		} else {
			from, to = 0, 360
		}
		for to <= from {
			to += 360
		}
		n := max(8, int((to-from)/10))
		px, py := cx+r*math.Cos(from*math.Pi/180), cy+r*math.Sin(from*math.Pi/180)
		for i := 1; i <= n; i++ {
			a := (from + (to-from)*float64(i)/float64(n)) * math.Pi / 180
			x, y := cx+r*math.Cos(a), cy+r*math.Sin(a)
			add(px, py, x, y)
			px, py = x, y
		}
	}
	for i := 0; i < len(ents); i++ {
		if full {
			return ErrTooComplex
		}
		if w.visits++; w.visits > maxVisits || (w.visits%(1<<16) == 0 && w.ctx.Err() != nil) {
			return ErrTooComplex
		}
		e := &ents[i]
		switch e.kind {
		case kLine:
			add(e.f(10), e.f(20), e.f(11), e.f(21))
		case kLWPolyline:
			p := w.d.pts[e.ref : e.ref+2*e.n]
			n := int(e.n)
			for j := 1; j < n && !full; j++ {
				add(p[2*j-2], p[2*j-1], p[2*j], p[2*j+1])
			}
			if int(e.f(70))&1 == 1 && n > 2 {
				add(p[2*n-2], p[2*n-1], p[0], p[1])
			}
		case kPolyline:
			closed := int(e.f(70))&1 == 1
			var xs, ys []float64
			for i+1 < len(ents) && ents[i+1].kind == kVertex {
				i++
				xs = append(xs, ents[i].f(10))
				ys = append(ys, ents[i].f(20))
			}
			if i+1 < len(ents) && ents[i+1].kind == kSeqEnd {
				i++
			}
			for j := 1; j < len(xs); j++ {
				add(xs[j-1], ys[j-1], xs[j], ys[j])
			}
			if closed && len(xs) > 2 {
				add(xs[len(xs)-1], ys[len(ys)-1], xs[0], ys[0])
			}
		case kCircle:
			arc(e.f(10), e.f(20), e.f(40), 0, 360)
		case kArc:
			arc(e.f(10), e.f(20), e.f(40), e.f(50), e.f(51))
		case kText, kMText:
			text := w.d.texts[e.ref]
			if text == "" || len(w.labels) == maxLabels {
				continue
			}
			x, y := t.apply(e.f(10), e.f(20))
			w.labels = append(w.labels, label{x, y, e.fOr(40, 1) * t.scale(), text})
		case kInsert:
			if e.ref == noBlock {
				continue
			}
			b := w.d.list[e.ref]
			sx, sy := e.fOr(41, 1), e.fOr(42, 1)
			rot := e.f(50) * math.Pi / 180
			cos, sin := math.Cos(rot), math.Sin(rot)
			// Move the block's base point to the origin, scale, rotate,
			// then move to the insertion point.
			in := xf{1, 0, -b.baseX, 0, 1, -b.baseY}.
				then(xf{sx, 0, 0, 0, sy, 0}).
				then(xf{cos, -sin, e.f(10), sin, cos, e.f(20)})
			if err := w.walk(b.ents, in.then(t), depth+1); err != nil {
				return err
			}
		}
	}
	if full {
		return ErrTooComplex
	}
	return nil
}

// cleanMText drops MTEXT formatting codes such as \P (new paragraph) and
// {\fArial|b0;...}.
func cleanMText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '{' || c == '}':
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'P', 'p', 'X':
				b.WriteByte(' ')
			case '\\', '{', '}':
				b.WriteByte(s[i])
			case 'f', 'F', 'H', 'W', 'Q', 'T', 'A', 'C', 'c':
				for i < len(s) && s[i] != ';' {
					i++
				}
			}
		default:
			b.WriteByte(c)
		}
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(b.String(), "%%c", "Ø")), " ")
}

// Render draws the drawing at most maxSide pixels on its longer side,
// black on white. It stops with ErrTooComplex once ctx is done.
func (d *Drawing) Render(ctx context.Context, maxSide int) (image.Image, error) {
	img, _, err := d.render(ctx, maxSide)
	if err != nil {
		return nil, err
	}
	return img, nil
}

// labelCount says how many labels render drew, and how many it left out
// to keep within maxTextInk.
type labelCount struct{ drawn, left int }

// render is Render, also counting the labels.
func (d *Drawing) render(ctx context.Context, maxSide int) (*image.Gray, labelCount, error) {
	var n labelCount
	wk := walker{ctx: ctx, d: d}
	if err := wk.walk(d.ents, identity, 0); err != nil {
		return nil, n, err
	}
	segs, labels := wk.segs, wk.labels
	if len(segs) == 0 {
		return nil, n, errors.New("dxf: the drawing has no lines")
	}
	// Bounds from the lines, leaving out far-off stray points: use the 0.5
	// and 99.5 percentiles when there are many.
	minX, minY, maxX, maxY := bounds(segs)
	w, h := maxX-minX, maxY-minY
	if w <= 0 && h <= 0 {
		return nil, n, errors.New("dxf: the drawing has no size")
	}
	scale := float64(maxSide-40) / math.Max(w, h)
	W, H := int(w*scale)+40, int(h*scale)+40
	img := image.NewGray(image.Rect(0, 0, W, H))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	px := func(x, y float64) (float64, float64) {
		return (x-minX)*scale + 20, float64(H) - ((y-minY)*scale + 20)
	}
	ink := 0
	for i, s := range segs {
		if i%(1<<16) == 0 && ctx.Err() != nil {
			return nil, n, ErrTooComplex
		}
		x1, y1 := px(s.x1, s.y1)
		x2, y2 := px(s.x2, s.y2)
		if ink += line(img, x1, y1, x2, y2); ink > maxInk {
			return nil, n, ErrTooComplex
		}
	}
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return img, n, nil
	}
	faces := map[int]font.Face{}
	defer func() {
		for _, f := range faces {
			f.Close()
		}
	}()
	textInk := 0
	for i, l := range labels {
		if i%256 == 0 && ctx.Err() != nil {
			return nil, n, ErrTooComplex
		}
		size := int(math.Round(l.h * scale * 1.3))
		if size < 7 {
			continue
		}
		size = min(size, 200)
		x, y := px(l.x, l.y)
		if !(x < float64(W) && x > -1e6 && y+float64(size) > 0 && y-float64(size) < float64(H)) {
			continue // off the picture
		}
		if textInk >= maxTextInk {
			n.left++
			continue
		}
		face := faces[size]
		if face == nil {
			face, err = opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull})
			if err != nil {
				continue
			}
			faces[size] = face
		}
		textInk += drawLabel(img, face, size, fixed.P(int(x), int(y)), l.text, maxTextInk-textInk)
		n.drawn++
	}
	return img, n, nil
}

// What drawLabel counts for each character it looks at, and for each
// glyph it draws on top of the glyph's size squared: about what each
// takes, in units of the time drawing one pixel of a glyph takes.
const (
	textLook  = 100
	textGlyph = 500
)

// drawLabel draws text from dot, as font.Drawer.DrawString does, but
// leaves out the characters off the picture, and stops once its work
// reaches budget. It returns the work done.
func drawLabel(img *image.Gray, face font.Face, size int, dot fixed.Point26_6, text string, budget int) int {
	src := image.NewUniform(color.Gray{0x30})
	right := fixed.I(img.Rect.Max.X)
	work := 0
	prev := rune(-1)
	for _, c := range text {
		if work >= budget || dot.X >= right {
			break
		}
		work += textLook
		if prev >= 0 {
			dot.X += face.Kern(prev, c)
		}
		if adv, _ := face.GlyphAdvance(c); dot.X+adv <= 0 {
			dot.X += adv // left of the picture
			prev = c
			continue
		}
		dr, mask, maskp, adv, ok := face.Glyph(dot, c)
		if !ok {
			continue
		}
		work += textGlyph + size*size
		draw.DrawMask(img, dr, src, image.Point{}, mask, maskp, draw.Over)
		dot.X += adv
		prev = c
	}
	return work
}

func bounds(segs []seg) (minX, minY, maxX, maxY float64) {
	xs := make([]float64, 0, len(segs)*2)
	ys := make([]float64, 0, len(segs)*2)
	for _, s := range segs {
		for _, v := range [][2]float64{{s.x1, s.y1}, {s.x2, s.y2}} {
			if !math.IsNaN(v[0]) && !math.IsInf(v[0], 0) && !math.IsNaN(v[1]) && !math.IsInf(v[1], 0) {
				xs = append(xs, v[0])
				ys = append(ys, v[1])
			}
		}
	}
	pick := func(v []float64) (float64, float64) {
		slices.Sort(v)
		if len(v) < 200 {
			return v[0], v[len(v)-1]
		}
		k := len(v) / 200
		return v[k], v[len(v)-1-k]
	}
	minX, maxX = pick(xs)
	minY, maxY = pick(ys)
	return
}

// line draws an antialiased line one pixel wide (Xiaolin Wu), and returns
// how many steps that took.
func line(img *image.Gray, x0, y0, x1, y1 float64) int {
	plot := func(x, y int, c float64) {
		if !(image.Point{x, y}.In(img.Rect)) {
			return
		}
		i := img.PixOffset(x, y)
		v := float64(img.Pix[i]) * (1 - c*0.9)
		img.Pix[i] = uint8(v)
	}
	steep := math.Abs(y1-y0) > math.Abs(x1-x0)
	if steep {
		x0, y0, x1, y1 = y0, x0, y1, x1
	}
	if x0 > x1 {
		x0, x1, y0, y1 = x1, x0, y1, y0
	}
	// Clip very long lines to the picture so a stray point costs nothing.
	limit := float64(max(img.Rect.Dx(), img.Rect.Dy()) + 10)
	if !(x1-x0 <= 4*limit) {
		return 0
	}
	dx, dy := x1-x0, y1-y0
	grad := 1.0
	if dx != 0 {
		grad = dy / dx
	}
	y := y0 + grad*(math.Round(x0)-x0)
	steps := 0
	for x := int(math.Round(x0)); x <= int(math.Round(x1)); x++ {
		steps++
		fl := math.Floor(y)
		frac := y - fl
		if steep {
			plot(int(fl), x, 1-frac)
			plot(int(fl)+1, x, frac)
		} else {
			plot(x, int(fl), 1-frac)
			plot(x, int(fl)+1, frac)
		}
		y += grad
	}
	return steps
}
