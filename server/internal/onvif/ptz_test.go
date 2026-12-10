package onvif

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPTZ(t *testing.T) {
	cam := newFakeCamera(t)
	cam.ptz = true
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	prof, err := c.PTZProfile(ctx)
	if err != nil || prof != "profile_1_h265" {
		t.Fatalf("PTZProfile = %q, %v", prof, err)
	}
	if err := c.ContinuousMove(ctx, prof, 0.5, -2, 0, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.ContinuousMove(ctx, prof, 0, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx, prof); err != nil {
		t.Fatal(err)
	}
	presets, err := c.Presets(ctx, prof)
	if err != nil {
		t.Fatal(err)
	}
	want := []Preset{{"1", "Gate"}, {"2", "Preset 2"}}
	if !reflect.DeepEqual(presets, want) {
		t.Errorf("presets = %+v", presets)
	}
	if err := c.GotoPreset(ctx, prof, "1"); err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		`<tptz:ContinuousMove><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:Velocity><tt:PanTilt x="0.500" y="-1.000"/></tptz:Velocity><tptz:Timeout>PT1S</tptz:Timeout></tptz:ContinuousMove>`,
		`<tptz:ContinuousMove><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:Velocity><tt:Zoom x="1.000"/></tptz:Velocity></tptz:ContinuousMove>`,
		`<tptz:Stop><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:PanTilt>true</tptz:PanTilt><tptz:Zoom>true</tptz:Zoom></tptz:Stop>`,
		`<tptz:GetPresets><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken></tptz:GetPresets>`,
		`<tptz:GotoPreset><tptz:ProfileToken>profile_1_h265</tptz:ProfileToken><tptz:PresetToken>1</tptz:PresetToken></tptz:GotoPreset>`,
	}
	if !reflect.DeepEqual(cam.ptzCalls, wantCalls) {
		t.Errorf("calls:\n%s\nwant:\n%s", cam.ptzCalls, wantCalls)
	}
}

func TestNoPTZ(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PTZProfile(ctx); !errors.Is(err, ErrNoPTZ) {
		t.Fatalf("err = %v, want ErrNoPTZ", err)
	}
	if err := c.Stop(ctx, "x"); !errors.Is(err, ErrNoPTZ) {
		t.Fatalf("Stop err = %v", err)
	}
}
