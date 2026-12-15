package onvif

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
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
	// camera offers (see Rotation). Empty RotateModes means it can't be
	// turned, and RotateProblem then says why in one plain sentence.
	// RotateReboot is true when the camera restarts to turn its picture.
	Rotate        string   `json:"rotate,omitempty"`
	Degree        int      `json:"degree"`
	RotateModes   []string `json:"rotate_modes,omitempty"`
	Degrees       []int    `json:"degrees,omitempty"`
	RotateReboot  bool     `json:"rotate_reboot"`
	RotateProblem string   `json:"rotate_problem"`
	// rotateErr is why the rotation could not be read, for the log.
	rotateErr error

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
	if r, err := c.Orientation(ctx); err != nil {
		l.RotateProblem, l.rotateErr = RotationUnreadable+shortReason(err)+".", err
	} else {
		l.Rotate, l.Degree, l.RotateModes, l.Degrees = r.Mode, r.Degree, r.Modes, r.Degrees
		l.RotateReboot, l.RotateProblem, l.rotateErr = r.Reboot, r.Problem, r.readErr
	}
	l.IRLamp = irLampStates(c.AuxCommands(ctx))
	return l
}

// RotateError is why the camera's rotation could not be read, with the
// camera's own words, for the server's log; nil when it was read.
func (l Lens) RotateError() error { return l.rotateErr }

// LensUnreadable is the lens of a camera that could not be read at all,
// such as one that can't be reached: nothing is offered, and
// RotateProblem says why in a sentence, as it does when only the
// rotation can't be read.
func LensUnreadable(err error) Lens {
	return Lens{RotateProblem: RotationUnreadable + shortReason(err) + ".", rotateErr: err}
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
//
// It is read over Media 1 and, when that offers no rotation, over Media2,
// which some cameras use for it alone; SetOrientation writes it back
// through the same service. A camera with several video source
// configurations has its rotation read and set on the one its first
// video profile streams from (the main stream), or else on one with that
// profile's video source; configurations for other video sources, such
// as the other sensors of a multi-sensor camera, are left as they are.
type Rotation struct {
	// Mode is OFF, ON or AUTO, and Degree how far the picture is turned
	// when ON: 180 when the camera gives no angle, as ONVIF says.
	Mode   string
	Degree int
	// Modes and Degrees are what the camera offers, OFF, ON and AUTO in
	// that order; empty Modes means it can't turn its picture. Degrees
	// is sorted, each 1 to 359; a camera that offers ON without a list of
	// angles offers 180, as ONVIF says.
	Modes   []string
	Degrees []int
	// Reboot is true when the camera restarts to turn its picture.
	Reboot bool
	// Problem says, in one plain sentence, why the camera's rotation is
	// not offered; it is empty when it is.
	Problem string
	// Media2 is true when the rotation came from the camera's Media2
	// service.
	Media2 bool

	service string // the media service it came from
	listed  bool   // the camera listed its angles
	readErr error  // why the camera's rotation options could not be read
	raw     videoSourceConfig
}

// RotationNotOffered and RotationUnreadable begin Lens.RotateProblem; the
// second is followed by a short reason.
const (
	RotationNotOffered = "The camera does not offer rotation over ONVIF."
	RotationUnreadable = "Could not read the camera's rotation: "
)

var errNoSourceConfig = errors.New("the camera has no video source configuration")

type videoSourceConfig struct {
	Token       string `xml:"token,attr"`
	ViewMode    string `xml:"ViewMode,attr"`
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
		// Others are the extension's other parts, such as the lens
		// description and scene orientation, sent back as they came.
		Others []rawElement `xml:",any"`
	} `xml:"Extension"`
}

// rotateOptions is a camera's tt:RotateOptions.
type rotateOptions struct {
	Reboot  string   `xml:"Reboot,attr"`
	Modes   []string `xml:"Mode"`
	Degrees *struct {
		// tt:IntList repeats Items, one number each; some cameras put
		// them all in one, apart by spaces. Both are read.
		Items []string `xml:"Items"`
	} `xml:"DegreeList"`
	Extension *struct {
		Reboot string `xml:"Reboot,attr"`
	} `xml:"Extension"`
}

// Orientation reads the rotation of the camera's video source
// configuration (see Rotation). It fails only when no configuration can
// be read at all; Problem says why rotation is not offered otherwise.
func (c *Client) Orientation(ctx context.Context) (Rotation, error) {
	if c.mediaURL == "" {
		return Rotation{}, fmt.Errorf("call Connect first")
	}
	prefer := c.streamingSource(ctx)
	r1, opt1, err1 := c.readRotation(ctx, c.mediaURL, false, prefer)
	if err1 == nil && opt1 == nil && len(r1.Modes) > 0 {
		return r1, nil
	}
	// Some cameras offer rotation over Media2 only.
	var r2 Rotation
	opt2, err2 := error(nil), error(ErrNoMasks)
	if m2, err := c.media2URL(ctx); err == nil {
		r2, opt2, err2 = c.readRotation(ctx, m2, true, prefer)
		if err2 == nil && opt2 == nil && len(r2.Modes) > 0 {
			return r2, nil
		}
	}
	out := r1
	switch {
	case err1 == nil:
	case err2 == nil:
		out = r2
	default:
		return Rotation{}, err1
	}
	switch {
	case err1 == nil && opt1 == nil, err2 == nil && opt2 == nil:
		// A service answered, and offered no rotation.
		out.Problem = RotationNotOffered
	case opt1 != nil:
		out.Problem, out.readErr = RotationUnreadable+shortReason(opt1)+".", opt1
	default:
		out.Problem, out.readErr = RotationUnreadable+shortReason(opt2)+".", opt2
	}
	return out, nil
}

// readRotation reads the rotation from one media service (Media 1, or
// Media2 when media2). err is why no configuration could be read, optErr
// why the options could not be, with what the configuration says.
func (c *Client) readRotation(ctx context.Context, service string, media2 bool, prefer func() (string, string)) (rot Rotation, optErr, err error) {
	p := "trt"
	if media2 {
		p = "tr2"
	}
	var r struct {
		Body struct {
			Resp struct {
				Configs []videoSourceConfig `xml:"Configurations"`
			} `xml:"GetVideoSourceConfigurationsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, service, true, `<`+p+`:GetVideoSourceConfigurations/>`, &r); err != nil {
		return Rotation{}, nil, err
	}
	if len(r.Body.Resp.Configs) == 0 {
		return Rotation{}, nil, errNoSourceConfig
	}
	v := pickSourceConfig(r.Body.Resp.Configs, prefer)
	rot = Rotation{raw: v, service: service, Media2: media2, Mode: "OFF"}
	if v.Extension != nil && v.Extension.Rotate != nil {
		if m := strings.ToUpper(strings.TrimSpace(v.Extension.Rotate.Mode)); m != "" {
			rot.Mode = m
		}
		if d := v.Extension.Rotate.Degree; d != nil {
			rot.Degree = *d
		} else if rot.Mode == "ON" {
			rot.Degree = 180 // ON without an angle is half a turn
		}
	}
	var o struct {
		Body struct {
			Resp struct {
				O struct {
					Extension *struct {
						Rotate *rotateOptions `xml:"Rotate"`
					} `xml:"Extension"`
				} `xml:"Options"`
			} `xml:"GetVideoSourceConfigurationOptionsResponse"`
		} `xml:"Body"`
	}
	req := `<` + p + `:GetVideoSourceConfigurationOptions><` + p + `:ConfigurationToken>` + xmlEscape(strings.TrimSpace(v.Token)) +
		`</` + p + `:ConfigurationToken></` + p + `:GetVideoSourceConfigurationOptions>`
	if err := c.call(ctx, service, true, req, &o); err != nil {
		return rot, err, nil
	}
	if e := o.Body.Resp.O.Extension; e != nil && e.Rotate != nil {
		rot.offers(*e.Rotate)
	}
	return rot, nil, nil
}

// offers fills in what the camera's rotate options offer, tidied: modes
// in upper case, OFF, ON then AUTO; angles 1 to 359, sorted, each once;
// 180 for ON without angles. A camera that offers only OFF offers nothing.
func (r *Rotation) offers(o rotateOptions) {
	r.Reboot = xmlTrue(o.Reboot) || o.Extension != nil && xmlTrue(o.Extension.Reboot)
	r.Modes, r.Degrees, r.listed = nil, nil, false
	for _, want := range []string{"OFF", "ON", "AUTO"} {
		for _, m := range o.Modes {
			if strings.EqualFold(strings.TrimSpace(m), want) {
				r.Modes = append(r.Modes, want)
				break
			}
		}
	}
	if !slices.Contains(r.Modes, "ON") && !slices.Contains(r.Modes, "AUTO") {
		r.Modes = nil
		return
	}
	if !slices.Contains(r.Modes, "ON") {
		return
	}
	if o.Degrees != nil {
		for _, item := range o.Degrees.Items {
			for _, f := range strings.Fields(item) {
				if d, err := strconv.Atoi(f); err == nil && d >= 1 && d <= 359 && !slices.Contains(r.Degrees, d) {
					r.Degrees = append(r.Degrees, d)
				}
			}
		}
	}
	slices.Sort(r.Degrees)
	r.listed = len(r.Degrees) > 0
	if !r.listed {
		r.Degrees = []int{180}
	}
}

func xmlTrue(s string) bool {
	s = strings.TrimSpace(s)
	return s == "true" || s == "1"
}

// streamingSource returns, when first called, the video source
// configuration and video source tokens of the camera's first video
// profile, the one cameras stream their main stream on; "" when the
// camera doesn't say.
func (c *Client) streamingSource(ctx context.Context) func() (config, source string) {
	asked := false
	var config, source string
	return func() (string, string) {
		if asked {
			return config, source
		}
		asked = true
		var r struct {
			Body struct {
				Resp struct {
					Profiles []struct {
						Source *struct {
							Token       string `xml:"token,attr"`
							SourceToken string `xml:"SourceToken"`
						} `xml:"VideoSourceConfiguration"`
						Video *struct{} `xml:"VideoEncoderConfiguration"`
					} `xml:"Profiles"`
				} `xml:"GetProfilesResponse"`
			} `xml:"Body"`
		}
		if c.call(ctx, c.mediaURL, true, `<trt:GetProfiles/>`, &r) != nil {
			return "", ""
		}
		for _, video := range []bool{true, false} {
			for _, p := range r.Body.Resp.Profiles {
				if p.Source != nil && (!video || p.Video != nil) {
					config, source = strings.TrimSpace(p.Source.Token), strings.TrimSpace(p.Source.SourceToken)
					return config, source
				}
			}
		}
		return "", ""
	}
}

// pickSourceConfig picks the configuration the camera streams from (see
// streamingSource), else one with its video source, else the first. The
// profiles are only asked for when there is more than one.
func pickSourceConfig(configs []videoSourceConfig, prefer func() (string, string)) videoSourceConfig {
	if len(configs) == 1 {
		return configs[0]
	}
	config, source := prefer()
	for _, v := range configs {
		if config != "" && strings.TrimSpace(v.Token) == config {
			return v
		}
	}
	for _, v := range configs {
		if source != "" && strings.TrimSpace(v.SourceToken) == source {
			return v
		}
	}
	return configs[0]
}

// shortReason says in a few plain words why a camera call failed, for
// people: no addresses, camera messages or XML.
func shortReason(err error) string {
	var fault *FaultError
	var nerr net.Error
	switch {
	case errors.Is(err, ErrUnauthorized):
		return "the camera refused the saved username or password"
	case errors.Is(err, ErrCertificateChanged):
		return "the camera's certificate has changed"
	case errors.Is(err, errNoSourceConfig):
		return "the camera has no video source configuration"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &nerr) && nerr.Timeout():
		return "the camera did not answer in time"
	case errors.As(err, &fault):
		return "the camera answered with an error"
	case errors.As(err, &nerr):
		return "the camera could not be reached"
	}
	return "the camera's answer could not be read"
}

// SetOrientation turns the picture: mode OFF, ON (by degree, one of those
// Orientation offers) or AUTO, through the media service the rotation was
// read from. An angle is sent only to a camera that listed its angles:
// ON alone is half a turn.
func (c *Client) SetOrientation(ctx context.Context, mode string, degree int) error {
	r, err := c.Orientation(ctx)
	if err != nil {
		return err
	}
	if len(r.Modes) == 0 {
		return fmt.Errorf("the camera can't turn its picture")
	}
	mode = strings.ToUpper(strings.TrimSpace(mode))
	if !slices.Contains(r.Modes, mode) {
		return fmt.Errorf("the camera does not offer rotation %q", mode)
	}
	el := func(name, val string) string { return `<tt:` + name + `>` + val + `</tt:` + name + `>` }
	rot := el("Mode", mode)
	if mode == "ON" {
		if !slices.Contains(r.Degrees, degree) {
			return fmt.Errorf("the camera can't turn its picture %d°", degree)
		}
		if r.listed {
			rot += el("Degree", strconv.Itoa(degree))
		}
	}
	v := r.raw
	p := "trt"
	if r.Media2 {
		p = "tr2"
	}
	var b strings.Builder
	b.WriteString(`<` + p + `:SetVideoSourceConfiguration><` + p + `:Configuration token="` + xmlEscape(strings.TrimSpace(v.Token)) + `"`)
	if v.ViewMode != "" {
		b.WriteString(` ViewMode="` + xmlEscape(v.ViewMode) + `"`)
	}
	b.WriteString(`>` + el("Name", xmlEscape(v.Name)) + el("UseCount", strconv.Itoa(v.UseCount)) +
		el("SourceToken", xmlEscape(strings.TrimSpace(v.SourceToken))) +
		fmt.Sprintf(`<tt:Bounds x="%d" y="%d" width="%d" height="%d"/>`, v.Bounds.X, v.Bounds.Y, v.Bounds.Width, v.Bounds.Height) +
		`<tt:Extension><tt:Rotate>` + rot + `</tt:Rotate>`)
	if v.Extension != nil {
		for _, e := range v.Extension.Others {
			e.write(&b, "")
		}
	}
	b.WriteString(`</tt:Extension></` + p + `:Configuration>`)
	if !r.Media2 {
		// Media2 configurations are always kept.
		b.WriteString(`<trt:ForcePersistence>true</trt:ForcePersistence>`)
	}
	b.WriteString(`</` + p + `:SetVideoSourceConfiguration>`)
	var out struct{}
	return c.call(ctx, r.service, true, b.String(), &out)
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
