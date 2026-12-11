package detect

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

// patternInput is a deterministic test picture: smooth bands of 0..255 per
// plane, the same formula the reference script uses.
func patternInput() *tensor {
	t := &tensor{shape: []int{1, 3, inputSize, inputSize}, f: make([]float32, 3*inputSize*inputSize)}
	for c := range 3 {
		for y := range inputSize {
			for x := range inputSize {
				t.f[(c*inputSize+y)*inputSize+x] = float32((x*3 + y*5 + c*70) % 256)
			}
		}
	}
	return t
}

func TestModelRuns(t *testing.T) {
	y, err := NewYOLOX(nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := y.m.run(patternInput())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one run took %v", time.Since(start))
	o := out["output"]
	if o == nil || len(o.shape) != 3 || o.shape[1] != 3549 || o.shape[2] != 85 {
		t.Fatalf("output shape %v", o)
	}
	if path := os.Getenv("DETECT_DUMP"); path != "" {
		f, _ := os.Create(path)
		for _, v := range o.f {
			f.WriteString(formatF(v))
		}
		f.Close()
	}
	// The same input through ONNX Runtime gave these values (every 97th).
	golden, err := os.ReadFile("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(golden)), "\n") {
		var i int
		var want float64
		if _, err := fmt.Sscan(line, &i, &want); err != nil {
			t.Fatal(err)
		}
		if got := float64(o.f[i]); math.Abs(got-want) > 1e-3*math.Max(1, math.Abs(want)) || math.IsNaN(got) {
			t.Errorf("output[%d] = %g, ONNX Runtime gives %g", i, got, want)
		}
		n++
	}
	if n < 3000 {
		t.Errorf("only %d golden values", n)
	}
}

func TestDecodeAndNMS(t *testing.T) {
	// Two overlapping person rows and one car row, on a 832x832 picture
	// (scale 0.5).
	rows := 3549
	f := make([]float32, rows*85)
	set := func(row int, obj, cls float32, class int) {
		r := f[row*85:]
		r[0], r[1], r[2], r[3] = 0.5, 0.5, float32(math.Log(4)), float32(math.Log(8)) // 32x64 px at stride 8
		r[4] = obj
		r[5+class] = cls
	}
	set(10*52+10, 0.9, 0.9, 0)  // person at cell (10,10)
	set(10*52+11, 0.8, 0.9, 0)  // overlapping person
	set(30*52+30, 0.9, 0.8, 2)  // car
	set(40*52+40, 0.3, 0.9, 0)  // too weak
	set(45*52+45, 0.9, 0.9, 16) // a dog: not reported
	coco := &YOLOX{names: cocoNames, report: reported, kindOf: kinds}
	got := coco.decode(f, rows, 0.5, 832, 832, 0.45)
	if len(got) != 2 || got[0].Kind != "person" || got[1].Kind != "vehicle" {
		t.Fatalf("got %+v", got)
	}
	// Person centre (10.5*8)/0.5 = 168 px, 64 px wide, 128 tall.
	want := [4]float64{136.0 / 832, 104.0 / 832, 200.0 / 832, 232.0 / 832}
	for i := range 4 {
		if math.Abs(got[0].Box[i]-want[i]) > 1e-6 {
			t.Errorf("box %v, want %v", got[0].Box, want)
		}
	}
}

func TestLetterboxPadsAndOrdersBGR(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 832, 416))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 200, 100, 50, 255
	}
	in, scale := letterbox(img)
	if scale != 0.5 {
		t.Fatalf("scale %v", scale)
	}
	plane := inputSize * inputSize
	if in.f[0] != 50 || in.f[plane] != 100 || in.f[2*plane] != 200 {
		t.Errorf("first pixel BGR = %v %v %v", in.f[0], in.f[plane], in.f[2*plane])
	}
	if in.f[300*inputSize] != 114 {
		t.Errorf("padding = %v", in.f[300*inputSize])
	}
}

func TestBadModel(t *testing.T) {
	if _, err := parseModel([]byte{0xff, 0xff}); err == nil {
		t.Error("garbage parsed")
	}
	if _, err := parseModel(nil); err == nil {
		t.Error("empty parsed")
	}
}

func formatF(v float32) string { return string(append([]byte(nil), []byte(fmtFloat(v)+"\n")...)) }

func fmtFloat(v float32) string { return strconvFormat(float64(v)) }

func strconvFormat(v float64) string { return strconv.FormatFloat(v, 'g', 8, 64) }

func TestDetectImageFromEnv(t *testing.T) {
	path := os.Getenv("DETECT_IMAGE")
	if path == "" {
		t.Skip("set DETECT_IMAGE to a picture to see what is found")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := analyticsDecode(b)
	if err != nil {
		t.Fatal(err)
	}
	y, _ := NewYOLOX(nil)
	y.MinScore = 0.3
	start := time.Now()
	got, err := y.Detect(context.Background(), img)
	t.Logf("%v: %d found in %v", err, len(got), time.Since(start))
	for _, d := range got {
		t.Logf("%s %.2f %.3f", d.Kind, d.Score, d.Box)
	}
}

var analyticsDecode = analytics.Decode

// TestONNXRuntimeMatches runs the same input through ONNX Runtime, when
// AMAXVMS_ONNXRUNTIME names the library, and checks the boxes agree.
func TestONNXRuntimeMatches(t *testing.T) {
	p := os.Getenv("AMAXVMS_ONNXRUNTIME")
	if p == "" {
		t.Skip("set AMAXVMS_ONNXRUNTIME to an ONNX Runtime library to run")
	}
	rt, err := ort.Load(p, ort.Options{Device: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	fast, err := NewYOLOX(rt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fast.Engine, "onnxruntime") {
		t.Fatalf("engine %q", fast.Engine)
	}
	slow, _ := NewYOLOX(nil)
	in := patternInput()
	start := time.Now()
	a, err := fast.run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("onnxruntime run took %v", time.Since(start))
	b, err := slow.run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.f) != len(b.f) {
		t.Fatalf("sizes %d and %d", len(a.f), len(b.f))
	}
	worst := 0.0
	for i := range a.f {
		worst = math.Max(worst, math.Abs(float64(a.f[i]-b.f[i])))
	}
	if worst > 1e-2 {
		t.Fatalf("outputs differ by up to %g", worst)
	}
}

func TestSiteModel(t *testing.T) {
	// The COCO model stands in for a site model: what matters is that
	// the classes come from the names and everything is reported.
	if _, err := NewSiteModel(nil, yoloxNano, []string{"forklift", "hard hat"}); err == nil {
		t.Fatal("a model with 80 classes loaded as 2")
	}
	names := make([]string, 80)
	for i := range names {
		names[i] = fmt.Sprintf("thing %d", i)
	}
	y, err := NewSiteModel(nil, yoloxNano, names)
	if err != nil {
		t.Fatal(err)
	}
	rows := 3549
	f := make([]float32, rows*85)
	r := f[(10*52+10)*85:]
	r[0], r[1], r[2], r[3], r[4], r[5+16] = 0.5, 0.5, 1, 1, 0.9, 0.9
	got := y.decode(f, rows, 0.5, 832, 832, 0.45)
	if len(got) != 1 || got[0].Class != "thing 16" || !got[0].Custom || got[0].Kind != "" {
		t.Fatalf("got %+v", got)
	}
}

// TestSiteModelFile loads a site model the training script made, named
// by AMAXVMS_SITE_MODEL (CI's detector-kit job sets it), with the built-in
// engine and, when AMAXVMS_ONNXRUNTIME names it, ONNX Runtime.
func TestSiteModelFile(t *testing.T) {
	path := os.Getenv("AMAXVMS_SITE_MODEL")
	if path == "" {
		t.Skip("AMAXVMS_SITE_MODEL is not set")
	}
	zipped, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runtimes := []*ort.Runtime{nil}
	if lib := os.Getenv("AMAXVMS_ONNXRUNTIME"); lib != "" {
		rt, err := ort.Load(lib, ort.Options{})
		if err != nil {
			t.Fatal(err)
		}
		runtimes = append(runtimes, rt)
	}
	for _, rt := range runtimes {
		s := &Site{Dir: t.TempDir(), Runtime: rt}
		if err := s.Install(zipped); err != nil {
			t.Fatalf("runtime %v: %v", rt != nil, err)
		}
		st := s.Status()
		t.Logf("installed: %+v", st)
		if len(st.Info.Classes) == 0 {
			t.Fatal("no classes")
		}
		// It finds the drawn things in a picture like the ones it learned.
		img := image.NewRGBA(image.Rect(0, 0, 640, 360))
		for i := range img.Pix {
			img.Pix[i] = 100
		}
		for y := 100; y < 200; y++ {
			for x := 300; x < 400; x++ {
				if (x-350)*(x-350)+(y-150)*(y-150) < 50*50 {
					img.Set(x, y, color.RGBA{230, 30, 30, 255})
				}
			}
		}
		s.mu.RLock()
		m := s.model
		s.mu.RUnlock()
		m.MinScore = 0.1
		dets, err := m.Detect(context.Background(), img)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("engine %s found %+v", m.Engine, dets)
	}
}

func BenchmarkModel(b *testing.B) {
	y, err := NewYOLOX(nil)
	if err != nil {
		b.Fatal(err)
	}
	in := patternInput()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := y.m.run(in); err != nil {
			b.Fatal(err)
		}
	}
}
