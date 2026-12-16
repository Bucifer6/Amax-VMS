package store

import (
	"errors"
	"math"
	"testing"
)

func TestDetectFloor(t *testing.T) {
	want := map[int]float64{0: 0.45, 1: 0.70, 3: 0.575, 5: 0.45, 6: 0.42, 8: 0.36, 10: 0.30, 11: 0.45, -1: 0.45}
	for s, w := range want {
		if got := DetectFloor(s); math.Abs(got-w) > 1e-9 {
			t.Errorf("DetectFloor(%d) = %v; want %v", s, got, w)
		}
	}
	for s := 2; s <= 10; s++ {
		if DetectFloor(s) >= DetectFloor(s-1) {
			t.Errorf("sensitivity %d is not more sensitive than %d", s, s-1)
		}
	}
	if (Analytics{}).Floor() != DefaultDetectFloor || (Analytics{DetectSensitivity: 10}).Floor() != LowestDetectFloor {
		t.Error("Analytics.Floor")
	}
}

func TestAnalyticsNewFieldsAreChecked(t *testing.T) {
	for _, c := range []struct {
		a  Analytics
		ok bool
	}{
		{Analytics{}, true},
		{Analytics{MotionSeconds: 1, DetectSensitivity: 1}, true},
		{Analytics{MotionSeconds: 10, DetectSensitivity: 10}, true},
		{Analytics{MotionSeconds: 11}, false},
		{Analytics{MotionSeconds: -1}, false},
		{Analytics{DetectSensitivity: 11}, false},
		{Analytics{DetectSensitivity: -1}, false},
	} {
		a := c.a
		err := a.Validate()
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrBadAnalytics)) {
			t.Errorf("%+v: %v", c.a, err)
		}
		// 0 stays 0, so a camera never set keeps the old behaviour.
		if err == nil && (a.MotionSeconds != c.a.MotionSeconds || a.DetectSensitivity != c.a.DetectSensitivity) {
			t.Errorf("%+v became %+v", c.a, a)
		}
	}
}

func TestPatchAnalytics(t *testing.T) {
	stored := &Analytics{Motion: true, Sensitivity: 3, MotionSeconds: 5, DetectSensitivity: 9, Objects: true, Targets: []string{"car"},
		Zones: []Zone{{Name: "Yard", Points: [][2]float64{{0, 0}, {1, 0}, {1, 1}}}}}
	got, err := PatchAnalytics(stored, []byte(`{"motion":false,"SENSITIVITY":4,"zones":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Motion || got.Sensitivity != 4 || len(got.Zones) != 0 || got.MotionSeconds != 5 || got.DetectSensitivity != 9 || !got.Objects || len(got.Targets) != 1 {
		t.Errorf("patched %+v", got)
	}
	if stored.Sensitivity != 3 || len(stored.Zones) != 1 {
		t.Errorf("stored changed: %+v", stored)
	}
	// Nothing stored: what is sent, as before.
	got, err = PatchAnalytics(nil, []byte(`{"motion":true}`))
	if err != nil || !got.Motion || got.MotionSeconds != 0 || got.Sensitivity != 0 {
		t.Errorf("from nothing %+v (%v)", got, err)
	}
	for _, bad := range []string{`5`, `[]`, `null`, `{"motion":"yes"}`, `{`} {
		if _, err := PatchAnalytics(stored, []byte(bad)); !errors.Is(err, ErrBadAnalytics) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
