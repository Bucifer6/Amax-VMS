package onvif

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func f64(v float64) *float64 { return &v }

func TestPictureSettings(t *testing.T) {
	cam := newFakeCamera(t)
	cam.imaging = true
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	src, err := c.VideoSource(ctx)
	if err != nil || src != "VideoSource_1" {
		t.Fatalf("VideoSource = %q, %v", src, err)
	}
	p, o, err := c.Picture(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	want := Picture{Brightness: f64(50), Contrast: f64(45), Saturation: f64(60), Sharpness: f64(30), IRCut: "AUTO", WDR: "ON", WDRLevel: f64(70), Backlight: "OFF"}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("picture = %+v", p)
	}
	if o.Brightness == nil || o.Brightness.Max != 100 || !reflect.DeepEqual(o.IRCut, []string{"ON", "OFF", "AUTO"}) || o.WDRLevel == nil || len(o.Backlight) != 2 {
		t.Errorf("options = %+v", o)
	}
	if err := c.SetPicture(ctx, src, Picture{Brightness: f64(62.5), IRCut: "OFF", WDR: "ON", WDRLevel: f64(40)}); err != nil {
		t.Fatal(err)
	}
	wantSet := `<timg:SetImagingSettings><timg:VideoSourceToken>VideoSource_1</timg:VideoSourceToken><timg:ImagingSettings><tt:Brightness>62.5</tt:Brightness><tt:IrCutFilter>OFF</tt:IrCutFilter><tt:WideDynamicRange><tt:Mode>ON</tt:Mode><tt:Level>40</tt:Level></tt:WideDynamicRange></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`
	if len(cam.setCalls) != 1 || cam.setCalls[0] != wantSet {
		t.Errorf("set calls = %q", cam.setCalls)
	}
}

func TestNoImaging(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Picture(context.Background(), "x"); !errors.Is(err, ErrNoImaging) {
		t.Fatalf("err = %v", err)
	}
}

func TestEncoders(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := c.Encoders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("encoders = %+v", list)
	}
	lo := list[1]
	if lo.Token != "v2" || lo.Profile != "profile_2_h264" || lo.Width != 640 || lo.FrameRate != 15 || lo.Bitrate != 512 {
		t.Errorf("lo = %+v", lo)
	}
	if len(lo.Options.Sizes) != 2 || lo.Options.FrameRate.Max != 30 || lo.Options.Bitrate.Max != 16000 || lo.Options.GOP.Max != 250 {
		t.Errorf("options = %+v", lo.Options)
	}
	if err := c.SetEncoder(ctx, "v2", EncoderChange{Width: 1920, Height: 1080, FrameRate: 25, Bitrate: 2048}); err != nil {
		t.Fatal(err)
	}
	want := `<trt:SetVideoEncoderConfiguration><trt:Configuration token="v2"><tt:Name>v2</tt:Name><tt:UseCount>0</tt:UseCount><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>1920</tt:Width><tt:Height>1080</tt:Height></tt:Resolution><tt:Quality>0</tt:Quality><tt:RateControl><tt:FrameRateLimit>25</tt:FrameRateLimit><tt:EncodingInterval>1</tt:EncodingInterval><tt:BitrateLimit>2048</tt:BitrateLimit></tt:RateControl><tt:Multicast><tt:Address><tt:Type>IPv4</tt:Type><tt:IPv4Address>0.0.0.0</tt:IPv4Address></tt:Address><tt:Port>0</tt:Port><tt:TTL>0</tt:TTL><tt:AutoStart>false</tt:AutoStart></tt:Multicast><tt:SessionTimeout>PT60S</tt:SessionTimeout></trt:Configuration><trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoEncoderConfiguration>`
	if len(cam.setCalls) != 1 || cam.setCalls[0] != want {
		t.Errorf("set calls:\n%s\nwant:\n%s", cam.setCalls, want)
	}
	if err := c.SetEncoder(ctx, "nope", EncoderChange{}); err == nil {
		t.Error("unknown encoder accepted")
	}
}
