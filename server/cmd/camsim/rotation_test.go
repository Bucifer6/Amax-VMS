package main

import (
	"context"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
)

// The server reads and turns each kind of simulated camera's picture.
func TestRotationKinds(t *testing.T) {
	quarter := []int{90, 180, 270}
	for _, tc := range []struct {
		kind    string
		modes   []string
		degrees []int
		reboot  bool
		problem string
	}{
		{kind: "list", modes: []string{"OFF", "ON"}, degrees: quarter},
		{kind: "items", modes: []string{"OFF", "ON"}, degrees: quarter},
		{kind: "on", modes: []string{"OFF", "ON"}, degrees: []int{180}},
		{kind: "reboot", modes: []string{"OFF", "ON"}, degrees: quarter, reboot: true},
		{kind: "media2", modes: []string{"OFF", "ON"}, degrees: quarter},
		{kind: "auto", modes: []string{"OFF", "ON", "AUTO"}, degrees: quarter},
		{kind: "none", problem: onvif.RotationNotOffered},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			cam := &camera{n: 3, user: "admin", pass: "pw", w: 960, h: 540, rotation: tc.kind, rtsp: "rtsp://127.0.0.1:1"}
			srv := httptest.NewServer(cam)
			defer srv.Close()
			ctx := context.Background()
			c := onvif.NewClient(srv.URL+"/onvif/device_service", "admin", "pw")
			if err := c.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			l := c.Lens(ctx, "VideoSource_1")
			if l.Rotate != "OFF" && tc.kind != "none" || !reflect.DeepEqual(l.RotateModes, tc.modes) || !reflect.DeepEqual(l.Degrees, tc.degrees) ||
				l.RotateReboot != tc.reboot || l.RotateProblem != tc.problem {
				t.Fatalf("lens = %+v", l)
			}
			if tc.modes == nil {
				if err := c.SetOrientation(ctx, "ON", 180); err == nil {
					t.Error("turned a camera that can't turn")
				}
				return
			}
			d := tc.degrees[len(tc.degrees)-1]
			if err := c.SetOrientation(ctx, "ON", d); err != nil {
				t.Fatal(err)
			}
			if cam.rotate != "ON" || cam.degree != d {
				t.Errorf("camera turned %s %d, want ON %d", cam.rotate, cam.degree, d)
			}
			if l := c.Lens(ctx, "VideoSource_1"); l.Rotate != "ON" || l.Degree != d {
				t.Errorf("read back %s %d", l.Rotate, l.Degree)
			}
			if tc.kind == "auto" {
				if err := c.SetOrientation(ctx, "AUTO", 0); err != nil || cam.rotate != "AUTO" {
					t.Errorf("auto: %s %v", cam.rotate, err)
				}
			}
			if err := c.SetOrientation(ctx, "OFF", 0); err != nil || cam.rotate != "OFF" {
				t.Errorf("off: %s %v", cam.rotate, err)
			}
		})
	}
}
