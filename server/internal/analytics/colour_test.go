package analytics

import (
	"image"
	"image/color"
	"testing"
)

func TestColourName(t *testing.T) {
	for _, c := range []struct {
		r, g, b float64
		want    string
	}{
		{10, 10, 10, "black"}, {240, 240, 240, "white"}, {128, 128, 128, "grey"},
		{200, 30, 30, "red"}, {230, 130, 20, "orange"}, {230, 210, 30, "yellow"},
		{40, 160, 60, "green"}, {30, 60, 200, "blue"}, {120, 40, 170, "purple"},
		{240, 150, 190, "pink"}, {100, 60, 30, "brown"}, {90, 20, 20, "brown"},
	} {
		if got := colourName(c.r, c.g, c.b); got != c.want {
			t.Errorf("%v,%v,%v: got %s want %s", c.r, c.g, c.b, got, c.want)
		}
	}
}

func TestDominantColour(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 200))
	for y := range 200 {
		for x := range 100 {
			c := color.RGBA{200, 30, 30, 255} // red top
			if y >= 100 {
				c = color.RGBA{20, 20, 25, 255} // black bottom
			}
			img.Set(x, y, c)
		}
	}
	if got := dominantColour(img, img.Bounds(), [4]float64{0, 0, 1, 0.5}); got != "red" {
		t.Errorf("top %s", got)
	}
	if got := dominantColour(img, img.Bounds(), [4]float64{0, 0.5, 1, 1}); got != "black" {
		t.Errorf("bottom %s", got)
	}
}
