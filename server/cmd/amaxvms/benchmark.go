package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/detect"
)

// aiBenchmark times the person and vehicle detector on this machine and
// says roughly how many cameras it can keep up with, so an installer can
// size a server before cameras are added.
func aiBenchmark(args []string) error {
	fs := flag.NewFlagSet("ai-benchmark", flag.ExitOnError)
	ortPath := fs.String("onnxruntime", "", "path to the ONNX Runtime library (default: next to amaxvms)")
	device := fs.String("ai-device", "auto", "auto, cpu, cuda, openvino or coreml")
	seconds := fs.Duration("time", 10*time.Second, "how long to run")
	fps := fs.Float64("fps", 2, "pictures per second each camera is checked at while something moves")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ai := loadAI(*ortPath, *device, log)
	det, err := detect.NewYOLOX(ai.Runtime)
	if err != nil {
		return err
	}
	fmt.Printf("Engine: %s\n", det.Engine)
	if ai.Status.Note != "" {
		fmt.Println(ai.Status.Note)
	}
	// A plain 1280x720 picture: the detector's cost does not depend on
	// what is in it.
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	img.Set(0, 0, color.Black)
	ctx := context.Background()
	if _, err := det.Detect(ctx, img); err != nil { // warm up
		return err
	}
	var mu sync.Mutex
	runs := 0
	end := time.Now().Add(*seconds)
	start := time.Now()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				if _, err := det.Detect(ctx, img); err != nil {
					return
				}
				mu.Lock()
				runs++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	rate := float64(runs) / time.Since(start).Seconds()
	fmt.Printf("Pictures per second: %.1f\n", rate)
	fmt.Printf("Cameras with something moving at once, checked %.0f times a second: about %d\n", *fps, int(rate / *fps))
	return nil
}
