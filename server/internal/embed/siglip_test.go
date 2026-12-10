package embed

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

func TestPack(t *testing.T) {
	v := []float32{0.5, -0.25, 0.1, 0, -0.5}
	p := Pack(v)
	if len(p) != 4+len(v) {
		t.Fatalf("len %d", len(p))
	}
	back := Unpack(p)
	for i := range v {
		if math.Abs(float64(back[i]-v[i])) > 0.005 {
			t.Errorf("%d: %v vs %v", i, back[i], v[i])
		}
	}
	want := 0.5*0.5 + 0.25*0.25 + 0.01 + 0.25
	if d := Dot(v, p); math.Abs(d-want) > 0.01 {
		t.Errorf("dot %v want %v", d, want)
	}
	if Dot(v[:2], p) != 0 {
		t.Error("dot of different lengths")
	}
}

// TestSigLIP checks the Go side against values the export script wrote
// with the reference Python code. It runs when AMAXVMS_SIGLIP names the
// folder holding the model and AMAXVMS_ONNXRUNTIME the library.
func TestSigLIP(t *testing.T) {
	dir, lib := os.Getenv("AMAXVMS_SIGLIP"), os.Getenv("AMAXVMS_ONNXRUNTIME")
	if dir == "" || lib == "" {
		t.Skip("set AMAXVMS_SIGLIP and AMAXVMS_ONNXRUNTIME to run")
	}
	rt, err := ort.Load(lib, ort.Options{Device: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(rt, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	b, err := os.ReadFile(filepath.Join(dir, "siglip2-golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Phrases   []string
		IDs       [][]int64   `json:"ids"`
		TextHead  [][]float64 `json:"text_embedding_head"`
		ImageHead []float64   `json:"image_embedding_head"`
		PixelHead [][]float64 `json:"pixel_head"`
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	for i, p := range g.Phrases {
		if got := m.Tokens(p); !reflect.DeepEqual(got, g.IDs[i]) {
			t.Errorf("%q tokens\n got %v\nwant %v", p, got, g.IDs[i])
			continue
		}
		e, err := m.Text(p)
		if err != nil {
			t.Fatal(err)
		}
		// 8-bit kernels differ a little between CPUs: compare directions.
		if c := cosine(e[:len(g.TextHead[i])], g.TextHead[i]); c < 0.98 {
			t.Errorf("%q embedding differs: cosine %.4f", p, c)
		} else {
			t.Logf("%q cosine %.4f", p, c)
		}
	}
	n := m.Info.ImageSize
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			img.Set(x, y, color.RGBA{uint8((x*3 + y*5) % 256), uint8((x * 7) % 256), uint8((y*2 + 60) % 256), 255})
		}
	}
	px := m.Pixels(img)
	for c := range 3 {
		for x := range 8 {
			if got, want := float64(px[c*n*n+x]), g.PixelHead[c][x]; math.Abs(got-want) > 1e-4 {
				t.Errorf("pixel %d,%d = %v want %v", c, x, got, want)
			}
		}
	}
	e, err := m.Image(img)
	if err != nil {
		t.Fatal(err)
	}
	if c := cosine(e[:len(g.ImageHead)], g.ImageHead); c < 0.98 {
		t.Errorf("image embedding differs: cosine %.4f", c)
	}
}

func cosine(a []float32, b []float64) float64 {
	var ab, aa, bb float64
	for i := range b {
		ab += float64(a[i]) * b[i]
		aa += float64(a[i]) * float64(a[i])
		bb += b[i] * b[i]
	}
	return ab / math.Sqrt(aa*bb)
}
