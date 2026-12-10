package ort

import (
	"os"
	"testing"
)

// The library is not in the repository; tests that need it run when
// AMAXVMS_ONNXRUNTIME names one.
func testRuntime(t *testing.T) *Runtime {
	t.Helper()
	p := os.Getenv("AMAXVMS_ONNXRUNTIME")
	if p == "" {
		t.Skip("set AMAXVMS_ONNXRUNTIME to an ONNX Runtime library to run")
	}
	r, err := Load(p, Options{Threads: 2})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunYOLOX(t *testing.T) {
	r := testRuntime(t)
	model, err := os.ReadFile("../detect/yolox_nano.onnx")
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.NewSession(model)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(s.Inputs) != 1 || len(s.Outputs) != 1 {
		t.Fatalf("inputs %v outputs %v", s.Inputs, s.Outputs)
	}
	in := Tensor{Shape: []int64{1, 3, 416, 416}, F: make([]float32, 3*416*416)}
	out, err := s.Run([]Tensor{in})
	if err != nil {
		t.Fatal(err)
	}
	if got := out[0].Shape; len(got) != 3 || got[1] != 3549 || got[2] != 85 {
		t.Fatalf("output shape %v", got)
	}
	if _, err := s.Run([]Tensor{{Shape: []int64{1, 3}, F: make([]float32, 5)}}); err == nil {
		t.Fatal("wrong input size accepted")
	}
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load("/nonexistent/libonnxruntime.so", Options{}); err == nil {
		t.Fatal("loaded a missing library")
	}
}
