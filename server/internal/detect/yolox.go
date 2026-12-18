package detect

import (
	"context"
	_ "embed"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The YOLOX-nano model (Apache License 2.0, Megvii), trained on COCO,
// exported to ONNX at 416x416. See THIRD_PARTY.md.
//
//go:embed yolox_nano.onnx
var yoloxNano []byte

const inputSize = 416

// cocoNames are the model's 80 classes, in order.
var cocoNames = strings.Fields(`person bicycle car motorcycle airplane bus train truck boat
traffic_light fire_hydrant stop_sign parking_meter bench bird cat dog horse sheep cow
elephant bear zebra giraffe backpack umbrella handbag tie suitcase frisbee skis
snowboard sports_ball kite baseball_bat baseball_glove skateboard surfboard
tennis_racket bottle wine_glass cup fork knife spoon bowl banana apple sandwich orange
broccoli carrot hot_dog pizza donut cake chair couch potted_plant bed dining_table
toilet tv laptop mouse remote keyboard cell_phone microwave oven toaster sink
refrigerator book clock vase scissors teddy_bear hair_drier toothbrush`)

// kinds are the classes the server raises alarms for, by class index.
var kinds = map[int]string{
	0: "person",
	1: "vehicle", // bicycle
	2: "vehicle", // car
	3: "vehicle", // motorcycle
	5: "vehicle", // bus
	7: "vehicle", // truck
}

// reported are the classes Detect returns: people, vehicles, and what
// people carry, which the footage search uses.
var reported = map[int]bool{0: true, 1: true, 2: true, 3: true, 5: true, 7: true, 24: true, 25: true, 26: true, 28: true}

// YOLOX finds people and vehicles. It is safe for concurrent use.
type YOLOX struct {
	// MinScore is the lowest confidence reported; default
	// store.LowestDetectFloor (0.30). The analytics drop what is under
	// each camera's own floor after detection (store.Analytics.Floor).
	MinScore float64
	// Engine says what runs the model: "onnxruntime 1.23.2 (cpu)" or
	// "built-in".
	Engine string

	// OnFallback, when set, hears that ONNX Runtime kept failing to run
	// the model, and the built-in interpreter took over.
	OnFallback func(err error)

	m    *model                                   // the built-in interpreter, when ses is nil
	ses  func([]ort.Tensor) ([]ort.Tensor, error) // ONNX Runtime's Run, much faster, when available
	mu   sync.Mutex                               // the built-in interpreter's runs take turns
	slot chan struct{}

	// onnx is the model, kept so the built-in interpreter can take over
	// from ONNX Runtime. A session can load and then fail every run, as
	// some graphics drivers do; detection would quietly stop, leaving
	// only motion outlined.
	onnx      []byte
	ortFails  atomic.Int32
	ortBroken atomic.Bool
	takeOver  sync.Once
	takeErr   error

	// names are the model's classes; report the ones Detect returns,
	// and kindOf the person or vehicle kind of each. custom marks a site
	// model trained on the site's own pictures.
	names  []string
	report map[int]bool
	kindOf map[int]string
	custom bool
}

// NewYOLOX loads the built-in model, run by ONNX Runtime when rt is not
// nil and by the built-in interpreter otherwise.
func NewYOLOX(rt *ort.Runtime) (*YOLOX, error) {
	y, err := load(rt, yoloxNano)
	if err != nil {
		return nil, err
	}
	y.names, y.report, y.kindOf = cocoNames, reported, kinds
	return y, nil
}

// NewSiteModel loads a YOLOX model trained on the site's own pictures
// (see packaging/models/train_detector.py), whose classes are names, in
// order. Everything it finds is reported, as Custom detections.
func NewSiteModel(rt *ort.Runtime, onnx []byte, names []string) (*YOLOX, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("detect: the model has no classes")
	}
	y, err := load(rt, onnx)
	if err != nil {
		return nil, err
	}
	y.names, y.report, y.kindOf, y.custom = names, map[int]bool{}, map[int]string{}, true
	for i := range names {
		y.report[i] = true
	}
	// A quick run checks the model's output fits its classes.
	blank := image.NewGray(image.Rect(0, 0, 64, 64))
	if _, err := y.Detect(context.Background(), blank); err != nil {
		return nil, err
	}
	return y, nil
}

func load(rt *ort.Runtime, onnx []byte) (*YOLOX, error) {
	if rt != nil {
		s, err := rt.NewSession(onnx)
		if err == nil {
			// Each run uses several threads; two at once keeps the CPU busy
			// without cameras queueing behind one another.
			return &YOLOX{ses: s.Run, onnx: onnx, Engine: "onnxruntime " + rt.Version + " (" + rt.Device + ")", slot: make(chan struct{}, 2)}, nil
		}
		// Fall back to the built-in interpreter, saying why.
		y, berr := load(nil, onnx)
		if berr != nil {
			return nil, fmt.Errorf("%w (and the built-in engine: %v)", err, berr)
		}
		y.Engine = "built-in (onnxruntime failed: " + err.Error() + ")"
		return y, nil
	}
	m, err := parseModel(onnx)
	if err != nil {
		return nil, err
	}
	for _, n := range m.nodes {
		switch n.op {
		case "Conv", "Sigmoid", "Mul", "Add", "Concat", "Slice", "MaxPool", "Resize", "Reshape", "Transpose":
		default:
			return nil, fmt.Errorf("detect: model uses %s, which is not supported", n.op)
		}
	}
	return &YOLOX{m: m, Engine: "built-in"}, nil
}

// ortFailsBeforeTakeOver is how many ONNX Runtime runs in a row may fail
// before the built-in interpreter takes over for good.
const ortFailsBeforeTakeOver = 3

// run runs the model on a 1x3x416x416 input.
func (y *YOLOX) run(ctx context.Context, in *tensor) (*tensor, error) {
	if y.ses == nil || y.ortBroken.Load() {
		y.mu.Lock()
		out, err := y.m.run(in)
		y.mu.Unlock()
		if err != nil {
			return nil, err
		}
		var raw *tensor
		for _, t := range out {
			raw = t
		}
		return raw, nil
	}
	select {
	case y.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-y.slot }()
	out, err := y.ses([]ort.Tensor{{Shape: []int64{1, 3, inputSize, inputSize}, F: in.f}})
	if err != nil {
		if y.ortFails.Add(1) < ortFailsBeforeTakeOver || y.onnx == nil {
			return nil, err
		}
		if terr := y.takeOverFromORT(err); terr != nil {
			return nil, fmt.Errorf("%w (and the built-in engine: %v)", err, terr)
		}
		return y.run(ctx, in)
	}
	y.ortFails.Store(0)
	shape := make([]int, len(out[0].Shape))
	for i, d := range out[0].Shape {
		shape[i] = int(d)
	}
	return &tensor{shape: shape, f: out[0].F}, nil
}

// takeOverFromORT has the built-in interpreter run the model from now on,
// as ONNX Runtime keeps failing with err.
func (y *YOLOX) takeOverFromORT(err error) error {
	y.takeOver.Do(func() {
		m, perr := parseModel(y.onnx)
		if perr != nil {
			y.takeErr = perr
			return
		}
		y.mu.Lock()
		y.m = m
		y.mu.Unlock()
		y.ortBroken.Store(true)
		if y.OnFallback != nil {
			y.OnFallback(err)
		}
	})
	return y.takeErr
}

// Detect implements analytics.Detector.
func (y *YOLOX) Detect(ctx context.Context, img image.Image) ([]analytics.Detection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	in, scale := letterbox(img)
	raw, err := y.run(ctx, in)
	if err != nil {
		return nil, err
	}
	if raw == nil || len(raw.shape) != 3 || raw.shape[2] != 5+len(y.names) {
		return nil, fmt.Errorf("detect: the model's output does not fit its %d classes", len(y.names))
	}
	minScore := y.MinScore
	if minScore == 0 {
		minScore = store.LowestDetectFloor
	}
	b := img.Bounds()
	return y.decode(raw.f, raw.shape[1], scale, float64(b.Dx()), float64(b.Dy()), minScore), nil
}

// letterbox scales the picture to fit 416x416 at the top left, pads the
// rest with grey 114, and lays it out as BGR planes of 0 to 255, as the
// model was trained.
func letterbox(img image.Image) (*tensor, float64) {
	b := img.Bounds()
	scale := math.Min(float64(inputSize)/float64(b.Dx()), float64(inputSize)/float64(b.Dy()))
	w := int(float64(b.Dx()) * scale)
	h := int(float64(b.Dy()) * scale)
	t := &tensor{shape: []int{1, 3, inputSize, inputSize}, f: make([]float32, 3*inputSize*inputSize)}
	for i := range t.f {
		t.f[i] = 114
	}
	plane := inputSize * inputSize
	yc, isYCbCr := img.(*image.YCbCr)
	for y := range h {
		sy := b.Min.Y + min(int((float64(y)+0.5)/scale), b.Dy()-1)
		for x := range w {
			sx := b.Min.X + min(int((float64(x)+0.5)/scale), b.Dx()-1)
			var r, g, bl uint32
			if isYCbCr {
				c := yc.YCbCrAt(sx, sy)
				rr, gg, bb := ycbcrToRGB(c.Y, c.Cb, c.Cr)
				r, g, bl = uint32(rr), uint32(gg), uint32(bb)
			} else {
				r16, g16, b16, _ := img.At(sx, sy).RGBA()
				r, g, bl = r16>>8, g16>>8, b16>>8
			}
			i := y*inputSize + x
			t.f[i] = float32(bl)
			t.f[plane+i] = float32(g)
			t.f[2*plane+i] = float32(r)
		}
	}
	return t, scale
}

func ycbcrToRGB(y, cb, cr uint8) (uint8, uint8, uint8) {
	yy := float64(y)
	cbf := float64(cb) - 128
	crf := float64(cr) - 128
	clamp := func(v float64) uint8 { return uint8(math.Max(0, math.Min(255, math.Round(v)))) }
	return clamp(yy + 1.402*crf), clamp(yy - 0.344136*cbf - 0.714136*crf), clamp(yy + 1.772*cbf)
}

// decode turns the model's raw rows into boxes on the original picture:
// each row is x, y, w, h on a grid cell, objectness, then a score for
// each class.
func (y *YOLOX) decode(f []float32, rows int, scale, imgW, imgH, minScore float64) []analytics.Detection {
	width := 5 + len(y.names)
	type cand struct {
		cls   int
		score float64
		box   [4]float64 // pixels
	}
	var cands []cand
	row := 0
	for _, stride := range []int{8, 16, 32} {
		g := inputSize / stride
		for gy := range g {
			for gx := range g {
				if row >= rows {
					break
				}
				r := f[row*width : (row+1)*width]
				row++
				obj := float64(r[4])
				if obj < minScore {
					continue
				}
				best, bestScore := -1, 0.0
				for cls := range y.report {
					if s := obj * float64(r[5+cls]); s > bestScore {
						best, bestScore = cls, s
					}
				}
				if best < 0 || bestScore < minScore {
					continue
				}
				cx := (float64(r[0]) + float64(gx)) * float64(stride)
				cy := (float64(r[1]) + float64(gy)) * float64(stride)
				w := math.Exp(float64(r[2])) * float64(stride)
				h := math.Exp(float64(r[3])) * float64(stride)
				cands = append(cands, cand{best, bestScore, [4]float64{
					(cx - w/2) / scale, (cy - h/2) / scale, (cx + w/2) / scale, (cy + h/2) / scale,
				}})
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	var out []analytics.Detection
	var kept []cand
	for _, c := range cands {
		dup := false
		for _, k := range kept {
			if k.cls == c.cls && iou(k.box, c.box) > 0.45 {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		kept = append(kept, c)
		clampf := func(v, hi float64) float64 { return math.Max(0, math.Min(1, v/hi)) }
		out = append(out, analytics.Detection{Kind: y.kindOf[c.cls], Class: y.names[c.cls], Custom: y.custom, Score: c.score, Box: [4]float64{
			clampf(c.box[0], imgW), clampf(c.box[1], imgH), clampf(c.box[2], imgW), clampf(c.box[3], imgH),
		}})
		if len(out) == 100 {
			break
		}
	}
	return out
}

func iou(a, b [4]float64) float64 {
	x0, y0 := math.Max(a[0], b[0]), math.Max(a[1], b[1])
	x1, y1 := math.Min(a[2], b[2]), math.Min(a[3], b[3])
	inter := math.Max(0, x1-x0) * math.Max(0, y1-y0)
	union := (a[2]-a[0])*(a[3]-a[1]) + (b[2]-b[0])*(b[3]-b[1]) - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

// BuiltInModel is the built-in YOLOX-nano model, for tests that need a
// real model file.
func BuiltInModel() []byte { return yoloxNano }
