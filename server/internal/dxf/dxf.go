// Package dxf draws the plan in an AutoCAD DXF file (the text format) as a
// picture, so CAD floor plans can be used as site maps. It draws lines,
// polylines, circles, arcs, text and blocks; hatches, dimensions and
// colours are left out, since a site map needs the walls and room names.
package dxf

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Looks reports whether data seems to be a text DXF file.
func Looks(data []byte) bool {
	head := data[:min(len(data), 2048)]
	return bytes.Contains(head, []byte("SECTION")) && (bytes.Contains(data, []byte("ENTITIES")))
}

type pair struct {
	code int
	val  string
}

type entity struct {
	typ   string
	codes []pair
}

func (e *entity) f(code int) float64 {
	for _, p := range e.codes {
		if p.code == code {
			v, _ := strconv.ParseFloat(strings.TrimSpace(p.val), 64)
			return v
		}
	}
	return 0
}

func (e *entity) fOr(code int, def float64) float64 {
	for _, p := range e.codes {
		if p.code == code {
			if v, err := strconv.ParseFloat(strings.TrimSpace(p.val), 64); err == nil {
				return v
			}
		}
	}
	return def
}

func (e *entity) s(code int) string {
	for _, p := range e.codes {
		if p.code == code {
			return p.val
		}
	}
	return ""
}

type block struct {
	baseX, baseY float64
	ents         []entity
}

// Drawing is a parsed DXF file.
type Drawing struct {
	ents   []entity
	blocks map[string]*block
}

const maxPairs = 20_000_000

// Parse reads a text DXF file.
func Parse(r io.Reader) (*Drawing, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var pairs []pair
	for {
		if !sc.Scan() {
			break
		}
		codeLine := strings.TrimSpace(sc.Text())
		if !sc.Scan() {
			break
		}
		code, err := strconv.Atoi(codeLine)
		if err != nil {
			return nil, fmt.Errorf("dxf: line %d is not a group code; is this a binary DXF? Save it as ASCII DXF", len(pairs)*2+1)
		}
		pairs = append(pairs, pair{code, strings.TrimRight(sc.Text(), "\r")})
		if len(pairs) > maxPairs {
			return nil, errors.New("dxf: the file is too big")
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	d := &Drawing{blocks: map[string]*block{}}
	section := ""
	var cur *entity
	var blk *block
	var inBlockHeader bool
	flush := func() {
		if cur == nil {
			return
		}
		if section == "BLOCKS" && blk != nil {
			blk.ents = append(blk.ents, *cur)
		} else if section == "ENTITIES" {
			d.ents = append(d.ents, *cur)
		}
		cur = nil
	}
	for i := 0; i < len(pairs); i++ {
		p := pairs[i]
		if p.code != 0 {
			if inBlockHeader && blk != nil {
				switch p.code {
				case 2:
					d.blocks[p.val] = blk
				case 10:
					blk.baseX, _ = strconv.ParseFloat(strings.TrimSpace(p.val), 64)
				case 20:
					blk.baseY, _ = strconv.ParseFloat(strings.TrimSpace(p.val), 64)
				}
			} else if cur != nil {
				cur.codes = append(cur.codes, p)
			} else if p.code == 2 && section == "" {
				section = p.val
			}
			continue
		}
		flush()
		inBlockHeader = false
		v := strings.TrimSpace(p.val)
		switch v {
		case "SECTION":
			section = ""
		case "ENDSEC":
			section = "-"
		case "BLOCK":
			blk = &block{}
			inBlockHeader = true
		case "ENDBLK":
			blk = nil
		case "EOF":
			i = len(pairs)
		default:
			if section == "ENTITIES" || (section == "BLOCKS" && blk != nil) {
				cur = &entity{typ: v}
			}
		}
	}
	flush()
	if len(d.ents) == 0 {
		return nil, errors.New("dxf: the drawing has nothing in it")
	}
	return d, nil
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
// after about a second's work instead of running the server out of
// memory.
const (
	maxVisits = 2_000_000   // entities walked, counting each block insert's again
	maxSegs   = 4_000_000   // line segments
	maxLabels = 50_000      // labels drawn; more are left out
	maxInk    = 200_000_000 // pixel steps drawing the lines
)

// walker collects the segments and labels of a drawing within the limits.
type walker struct {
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
		if w.visits++; w.visits > maxVisits {
			return ErrTooComplex
		}
		e := &ents[i]
		switch e.typ {
		case "LINE":
			add(e.f(10), e.f(20), e.f(11), e.f(21))
		case "LWPOLYLINE":
			var xs, ys []float64
			for _, p := range e.codes {
				v, _ := strconv.ParseFloat(strings.TrimSpace(p.val), 64)
				switch p.code {
				case 10:
					xs = append(xs, v)
				case 20:
					ys = append(ys, v)
				}
			}
			n := min(len(xs), len(ys))
			for j := 1; j < n; j++ {
				add(xs[j-1], ys[j-1], xs[j], ys[j])
			}
			if int(e.f(70))&1 == 1 && n > 2 {
				add(xs[n-1], ys[n-1], xs[0], ys[0])
			}
		case "POLYLINE":
			closed := int(e.f(70))&1 == 1
			var xs, ys []float64
			for i+1 < len(ents) && ents[i+1].typ == "VERTEX" {
				i++
				xs = append(xs, ents[i].f(10))
				ys = append(ys, ents[i].f(20))
			}
			if i+1 < len(ents) && ents[i+1].typ == "SEQEND" {
				i++
			}
			for j := 1; j < len(xs); j++ {
				add(xs[j-1], ys[j-1], xs[j], ys[j])
			}
			if closed && len(xs) > 2 {
				add(xs[len(xs)-1], ys[len(ys)-1], xs[0], ys[0])
			}
		case "CIRCLE":
			arc(e.f(10), e.f(20), e.f(40), 0, 360)
		case "ARC":
			arc(e.f(10), e.f(20), e.f(40), e.f(50), e.f(51))
		case "TEXT", "MTEXT":
			text := e.s(1)
			for _, p := range e.codes {
				if p.code == 3 && e.typ == "MTEXT" {
					text = p.val + text
				}
			}
			text = cleanMText(text)
			if text == "" {
				continue
			}
			if len(w.labels) == maxLabels {
				continue
			}
			x, y := t.apply(e.f(10), e.f(20))
			w.labels = append(w.labels, label{x, y, e.fOr(40, 1) * t.scale(), text})
		case "INSERT":
			b := w.d.blocks[e.s(2)]
			if b == nil {
				continue
			}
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
// black on white.
func (d *Drawing) Render(maxSide int) (image.Image, error) {
	wk := walker{d: d}
	if err := wk.walk(d.ents, identity, 0); err != nil {
		return nil, err
	}
	segs, labels := wk.segs, wk.labels
	if len(segs) == 0 {
		return nil, errors.New("dxf: the drawing has no lines")
	}
	// Bounds from the lines, leaving out far-off stray points: use the 0.5
	// and 99.5 percentiles when there are many.
	minX, minY, maxX, maxY := bounds(segs)
	w, h := maxX-minX, maxY-minY
	if w <= 0 && h <= 0 {
		return nil, errors.New("dxf: the drawing has no size")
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
	for _, s := range segs {
		x1, y1 := px(s.x1, s.y1)
		x2, y2 := px(s.x2, s.y2)
		if ink += line(img, x1, y1, x2, y2); ink > maxInk {
			return nil, ErrTooComplex
		}
	}
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return img, nil
	}
	faces := map[int]font.Face{}
	defer func() {
		for _, f := range faces {
			f.Close()
		}
	}()
	for _, l := range labels {
		size := int(math.Round(l.h * scale * 1.3))
		if size < 7 {
			continue
		}
		size = min(size, 200)
		face := faces[size]
		if face == nil {
			face, err = opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull})
			if err != nil {
				continue
			}
			faces[size] = face
		}
		x, y := px(l.x, l.y)
		dr := font.Drawer{Dst: img, Src: image.NewUniform(color.Gray{0x30}), Face: face, Dot: fixed.P(int(x), int(y))}
		dr.DrawString(l.text)
	}
	return img, nil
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
