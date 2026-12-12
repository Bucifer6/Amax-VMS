package onvif

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Lens is what a camera offers beyond its picture settings: moving the
// focus of a motorised lens, turning the picture, and its IR lamp.
type Lens struct {
	// FocusMove says how the focus can be moved by hand: "continuous"
	// (hold to move), "relative" (steps), or "" when it can't be.
	FocusMove string `json:"focus_move,omitempty"`
	// FocusAuto is true when the camera offers auto focus, so the server
	// can focus once on request.
	FocusAuto bool `json:"focus_auto,omitempty"`

	// Rotate is the picture rotation mode (OFF, ON or AUTO) and Degree
	// how far it is turned when ON; RotateModes and Degrees what the
	// camera offers. Empty RotateModes means it can't be turned.
	Rotate      string   `json:"rotate,omitempty"`
	Degree      int      `json:"degree"`
	RotateModes []string `json:"rotate_modes,omitempty"`
	Degrees     []int    `json:"degrees,omitempty"`

	// IRLamp lists the IR lamp states the camera can be set to: On, Off,
	// Auto. The camera does not say which one it is in.
	IRLamp []string `json:"ir_lamp,omitempty"`
}

type focusMoveOptions struct {
	continuous *Range
	relative   *Range
}

func (c *Client) focusMoveOptions(ctx context.Context, source string) (focusMoveOptions, error) {
	var r struct {
		Body struct {
			Resp struct {
				O struct {
					Relative *struct {
						Distance *xmlRange `xml:"Distance"`
					} `xml:"Relative"`
					Continuous *struct {
						Speed *xmlRange `xml:"Speed"`
					} `xml:"Continuous"`
				} `xml:"MoveOptions"`
			} `xml:"GetMoveOptionsResponse"`
		} `xml:"Body"`
	}
	req := `<timg:GetMoveOptions><timg:VideoSourceToken>` + xmlEscape(source) + `</timg:VideoSourceToken></timg:GetMoveOptions>`
	if err := c.call(ctx, c.imagingURL, true, req, &r); err != nil {
		return focusMoveOptions{}, err
	}
	var o focusMoveOptions
	if x := r.Body.Resp.O.Continuous; x != nil {
		o.continuous = x.Speed.get()
	}
	if x := r.Body.Resp.O.Relative; x != nil {
		o.relative = x.Distance.get()
	}
	return o, nil
}

// Lens reads what the camera offers for its lens, rotation and IR lamp.
// Parts the camera doesn't answer for are left empty.
func (c *Client) Lens(ctx context.Context, source string) Lens {
	var l Lens
	if c.imagingURL != "" {
		if o, err := c.focusMoveOptions(ctx, source); err == nil {
			switch {
			case o.continuous != nil:
				l.FocusMove = "continuous"
			case o.relative != nil:
				l.FocusMove = "relative"
			}
		}
		if _, po, err := c.Picture(ctx, source); err == nil {
			for _, m := range po.Focus {
				l.FocusAuto = l.FocusAuto || strings.EqualFold(m, "AUTO")
			}
		}
	}
	if r, err := c.Orientation(ctx); err == nil {
		l.Rotate, l.Degree, l.RotateModes, l.Degrees = r.Mode, r.Degree, r.Modes, r.Degrees
	}
	l.IRLamp = irLampStates(c.AuxCommands(ctx))
	return l
}

// FocusMove moves the focus nearer (dir < 0) or further (dir > 0) until
// FocusStop, or by one step on cameras that only move in steps. Auto
// focus is turned off first, as cameras ignore hand moves while it is on.
func (c *Client) FocusMove(ctx context.Context, source string, dir float64) error {
	if c.imagingURL == "" {
		return ErrNoImaging
	}
	if p, _, err := c.Picture(ctx, source); err == nil && strings.EqualFold(p.Focus, "AUTO") {
		if err := c.SetPicture(ctx, source, Picture{Focus: "MANUAL"}); err != nil {
			return err
		}
	}
	o, err := c.focusMoveOptions(ctx, source)
	if err != nil {
		return err
	}
	sign := 1.0
	if dir < 0 {
		sign = -1
	}
	var move string
	switch {
	case o.continuous != nil:
		// Half speed is easier to stop in the right place.
		sp := o.continuous.Max * 0.5
		if sign < 0 {
			sp = o.continuous.Min * 0.5
			if o.continuous.Min >= 0 {
				sp = -o.continuous.Max * 0.5
			}
		}
		move = `<tt:Continuous><tt:Speed>` + num(sp) + `</tt:Speed></tt:Continuous>`
	case o.relative != nil:
		step := (o.relative.Max - o.relative.Min) * 0.02
		move = `<tt:Relative><tt:Distance>` + num(sign*step) + `</tt:Distance></tt:Relative>`
	default:
		return fmt.Errorf("the camera's focus can't be moved by hand")
	}
	req := `<timg:Move><timg:VideoSourceToken>` + xmlEscape(source) + `</timg:VideoSourceToken><timg:Focus>` +
		move + `</timg:Focus></timg:Move>`
	var r struct{}
	return c.call(ctx, c.imagingURL, true, req, &r)
}

// FocusStop stops a focus move.
func (c *Client) FocusStop(ctx context.Context, source string) error {
	if c.imagingURL == "" {
		return ErrNoImaging
	}
	var r struct{}
	return c.call(ctx, c.imagingURL, true,
		`<timg:Stop><timg:VideoSourceToken>`+xmlEscape(source)+`</timg:VideoSourceToken></timg:Stop>`, &r)
}

// FocusOnce lets the camera focus by itself, then, if it was focused by
// hand before, holds the new focus by turning auto focus off again.
func (c *Client) FocusOnce(ctx context.Context, source string, wait time.Duration) error {
	p, _, err := c.Picture(ctx, source)
	if err != nil {
		return err
	}
	if err := c.SetPicture(ctx, source, Picture{Focus: "AUTO"}); err != nil {
		return err
	}
	if strings.EqualFold(p.Focus, "AUTO") {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
	}
	return c.SetPicture(ctx, source, Picture{Focus: "MANUAL"})
}

// Rotation is a video source configuration's rotation and what the camera
// allows for it.
type Rotation struct {
	Mode    string
	Degree  int
	Modes   []string
	Degrees []int
	raw     videoSourceConfig
}

type videoSourceConfig struct {
	Token       string `xml:"token,attr"`
	Name        string `xml:"Name"`
	UseCount    int    `xml:"UseCount"`
	SourceToken string `xml:"SourceToken"`
	Bounds      struct {
		X      int `xml:"x,attr"`
		Y      int `xml:"y,attr"`
		Width  int `xml:"width,attr"`
		Height int `xml:"height,attr"`
	} `xml:"Bounds"`
	Extension *struct {
		Rotate *struct {
			Mode   string `xml:"Mode"`
			Degree *int   `xml:"Degree"`
		} `xml:"Rotate"`
	} `xml:"Extension"`
}

// Orientation reads the rotation of the camera's first video source
// configuration (Media 1).
func (c *Client) Orientation(ctx context.Context) (Rotation, error) {
	if c.mediaURL == "" {
		return Rotation{}, fmt.Errorf("call Connect first")
	}
	var r struct {
		Body struct {
			Resp struct {
				Configs []videoSourceConfig `xml:"Configurations"`
			} `xml:"GetVideoSourceConfigurationsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.mediaURL, true, `<trt:GetVideoSourceConfigurations/>`, &r); err != nil {
		return Rotation{}, err
	}
	if len(r.Body.Resp.Configs) == 0 {
		return Rotation{}, fmt.Errorf("camera has no video source configuration")
	}
	v := r.Body.Resp.Configs[0]
	out := Rotation{raw: v, Mode: "OFF"}
	if v.Extension != nil && v.Extension.Rotate != nil {
		out.Mode = strings.TrimSpace(v.Extension.Rotate.Mode)
		if d := v.Extension.Rotate.Degree; d != nil {
			out.Degree = *d
		}
	}
	var o struct {
		Body struct {
			Resp struct {
				O struct {
					Extension *struct {
						Rotate *struct {
							Mode    []string `xml:"Mode"`
							Degrees *struct {
								Items string `xml:"Items"`
							} `xml:"DegreeList"`
						} `xml:"Rotate"`
					} `xml:"Extension"`
				} `xml:"Options"`
			} `xml:"GetVideoSourceConfigurationOptionsResponse"`
		} `xml:"Body"`
	}
	req := `<trt:GetVideoSourceConfigurationOptions><trt:ConfigurationToken>` + xmlEscape(v.Token) +
		`</trt:ConfigurationToken></trt:GetVideoSourceConfigurationOptions>`
	if err := c.call(ctx, c.mediaURL, true, req, &o); err != nil {
		return out, nil
	}
	if e := o.Body.Resp.O.Extension; e != nil && e.Rotate != nil {
		out.Modes = trimAll(e.Rotate.Mode)
		if e.Rotate.Degrees != nil {
			for _, f := range strings.Fields(e.Rotate.Degrees.Items) {
				if d, err := strconv.Atoi(f); err == nil {
					out.Degrees = append(out.Degrees, d)
				}
			}
		}
	}
	return out, nil
}

// SetOrientation turns the picture: mode OFF, ON (by degree) or AUTO.
func (c *Client) SetOrientation(ctx context.Context, mode string, degree int) error {
	r, err := c.Orientation(ctx)
	if err != nil {
		return err
	}
	if len(r.Modes) == 0 {
		return fmt.Errorf("the camera can't turn its picture")
	}
	v := r.raw
	el := func(name, val string) string { return `<tt:` + name + `>` + val + `</tt:` + name + `>` }
	rot := el("Mode", xmlEscape(mode))
	if strings.EqualFold(mode, "ON") {
		rot += el("Degree", strconv.Itoa(degree))
	}
	req := `<trt:SetVideoSourceConfiguration><trt:Configuration token="` + xmlEscape(v.Token) + `">` +
		el("Name", xmlEscape(v.Name)) + el("UseCount", strconv.Itoa(v.UseCount)) +
		el("SourceToken", xmlEscape(strings.TrimSpace(v.SourceToken))) +
		fmt.Sprintf(`<tt:Bounds x="%d" y="%d" width="%d" height="%d"/>`, v.Bounds.X, v.Bounds.Y, v.Bounds.Width, v.Bounds.Height) +
		`<tt:Extension><tt:Rotate>` + rot + `</tt:Rotate></tt:Extension>` +
		`</trt:Configuration><trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoSourceConfiguration>`
	var out struct{}
	return c.call(ctx, c.mediaURL, true, req, &out)
}

// AuxCommands lists the camera's auxiliary commands, such as
// "tt:IRLamp|On", from its device service capabilities.
func (c *Client) AuxCommands(ctx context.Context) []string {
	var r struct {
		Body struct {
			Resp struct {
				Caps struct {
					Misc *struct {
						Aux string `xml:"AuxiliaryCommands,attr"`
					} `xml:"Misc"`
				} `xml:"Capabilities"`
			} `xml:"GetServiceCapabilitiesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetServiceCapabilities/>`, &r); err != nil || r.Body.Resp.Caps.Misc == nil {
		return nil
	}
	return strings.Fields(r.Body.Resp.Caps.Misc.Aux)
}

// irLampStates picks the IR lamp states out of auxiliary commands, in the
// order On, Off, Auto.
func irLampStates(aux []string) []string {
	have := map[string]bool{}
	for _, a := range aux {
		name, state, ok := strings.Cut(a, "|")
		if ok && strings.EqualFold(strings.TrimPrefix(name, "tt:"), "IRLamp") {
			have[strings.ToLower(state)] = true
		}
	}
	var out []string
	for _, s := range []string{"On", "Off", "Auto"} {
		if have[strings.ToLower(s)] {
			out = append(out, s)
		}
	}
	return out
}

// SetIRLamp turns the IR lamp On, Off or to Auto.
func (c *Client) SetIRLamp(ctx context.Context, state string) error {
	states := irLampStates(c.AuxCommands(ctx))
	ok := false
	for _, s := range states {
		if strings.EqualFold(s, state) {
			ok, state = true, s
		}
	}
	if !ok {
		return fmt.Errorf("the camera can't set its IR lamp to %q", state)
	}
	req := `<tds:SendAuxiliaryCommand><tds:AuxiliaryCommand>tt:IRLamp|` + xmlEscape(state) +
		`</tds:AuxiliaryCommand></tds:SendAuxiliaryCommand>`
	var r struct{}
	return c.call(ctx, c.DeviceURL, true, req, &r)
}
