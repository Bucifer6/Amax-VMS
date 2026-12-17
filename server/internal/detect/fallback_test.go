package detect

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

// An ONNX Runtime that loads the model but fails every run (as some
// graphics drivers do) hands over to the built-in interpreter, so people
// and vehicles are still found rather than only motion outlined.
func TestBuiltInTakesOverFromAFailingORT(t *testing.T) {
	y, err := NewYOLOX(nil)
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	y.m = nil
	y.onnx = BuiltInModel()
	y.slot = make(chan struct{}, 2)
	y.ses = func([]ort.Tensor) ([]ort.Tensor, error) {
		runs++
		return nil, errors.New("device lost")
	}
	var heard error
	y.OnFallback = func(err error) { heard = err }
	img := image.NewGray(image.Rect(0, 0, 64, 64))
	for i := 1; i < ortFailsBeforeTakeOver; i++ {
		if _, err := y.Detect(context.Background(), img); err == nil {
			t.Fatalf("run %d: a failed run should say so", i)
		}
	}
	if _, err := y.Detect(context.Background(), img); err != nil {
		t.Fatalf("after %d failures the built-in engine should run: %v", ortFailsBeforeTakeOver, err)
	}
	if heard == nil || heard.Error() != "device lost" {
		t.Errorf("fallback heard %v", heard)
	}
	if _, err := y.Detect(context.Background(), img); err != nil || runs != ortFailsBeforeTakeOver {
		t.Errorf("ONNX Runtime was tried again: %d runs, %v", runs, err)
	}
}
