package onvif

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrNoImaging means the camera has no imaging service, so its picture
// settings cannot be read or changed over ONVIF.
var ErrNoImaging = errors.New("camera has no picture settings over ONVIF")

// Range is the lowest and highest value a setting takes.
type Range struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// Picture is a camera's image settings. A nil number or an empty mode
// means the camera does not offer that setting; in a change, it means
// leave it as it is.
type Picture struct {
	Brightness *float64 `json:"brightness,omitempty"`
	Contrast   *float64 `json:"contrast,omitempty"`
	Saturation *float64 `json:"saturation,omitempty"`
	Sharpness  *float64 `json:"sharpness,omitempty"`
	// IRCut is the day/night filter: ON (day, colour), OFF (night, black
	// and white) or AUTO.
	IRCut string `json:"ir_cut,omitempty"`
	// WDR is wide dynamic range, ON or OFF, with its level.
	WDR      string   `json:"wdr,omitempty"`
	WDRLevel *float64 `json:"wdr_level,omitempty"`
	// Backlight is backlight compensation, ON or OFF.
	Backlight string `json:"backlight,omitempty"`
	// Exposure (AUTO or MANUAL), Focus (the auto focus mode, AUTO or
	// MANUAL) and WhiteBalance (AUTO or MANUAL) are the camera's modes.
	Exposure     string `json:"exposure,omitempty"`
	Focus        string `json:"focus,omitempty"`
	WhiteBalance string `json:"white_balance,omitempty"`
	// Stabilization is electronic image stabilisation: OFF, ON, AUTO or
	// Extended. IRCutAdjust is not kept here; Defog and Tone (tone
	// compensation) are OFF, ON or AUTO; NoiseReduction is a level from 0
	// to 1.
	Stabilization  string   `json:"stabilization,omitempty"`
	Defog          string   `json:"defog,omitempty"`
	Tone           string   `json:"tone,omitempty"`
	NoiseReduction *float64 `json:"noise_reduction,omitempty"`
}

// PictureOptions says which settings a camera offers and their ranges.
type PictureOptions struct {
	Brightness *Range   `json:"brightness,omitempty"`
	Contrast   *Range   `json:"contrast,omitempty"`
	Saturation *Range   `json:"saturation,omitempty"`
	Sharpness  *Range   `json:"sharpness,omitempty"`
	IRCut      []string `json:"ir_cut,omitempty"`
	WDR        []string `json:"wdr,omitempty"`
	WDRLevel   *Range   `json:"wdr_level,omitempty"`
	Backlight  []string `json:"backlight,omitempty"`

	Exposure       []string `json:"exposure,omitempty"`
	Focus          []string `json:"focus,omitempty"`
	WhiteBalance   []string `json:"white_balance,omitempty"`
	Stabilization  []string `json:"stabilization,omitempty"`
	Defog          []string `json:"defog,omitempty"`
	Tone           []string `json:"tone,omitempty"`
	NoiseReduction *Range   `json:"noise_reduction,omitempty"`
}

// modeEl is an element holding a Mode, as many imaging settings are.
type modeEl struct {
	Mode string `xml:"Mode"`
}

func (m *modeEl) get() string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m.Mode)
}

// modesEl lists the modes a camera offers for a setting.
type modesEl struct {
	Mode []string `xml:"Mode"`
}

func (m *modesEl) get() []string {
	if m == nil {
		return nil
	}
	return trimAll(m.Mode)
}

type xmlRange struct {
	Min *float64 `xml:"Min"`
	Max *float64 `xml:"Max"`
}

func (r *xmlRange) get() *Range {
	if r == nil || r.Min == nil || r.Max == nil || *r.Max <= *r.Min {
		return nil
	}
	return &Range{Min: *r.Min, Max: *r.Max}
}

func trimAll(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// VideoSource returns the token of the camera's first video source, which
// picture settings are kept against.
func (c *Client) VideoSource(ctx context.Context) (string, error) {
	if c.mediaURL == "" {
		return "", fmt.Errorf("call Connect first")
	}
	var r struct {
		Body struct {
			Resp struct {
				Sources []struct {
					Token string `xml:"token,attr"`
				} `xml:"VideoSources"`
			} `xml:"GetVideoSourcesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.mediaURL, true, `<trt:GetVideoSources/>`, &r); err != nil {
		return "", err
	}
	for _, s := range r.Body.Resp.Sources {
		if t := strings.TrimSpace(s.Token); t != "" {
			return t, nil
		}
	}
	return "", fmt.Errorf("camera has no video source")
}

// Picture reads the picture settings of a video source and what the
// camera offers.
func (c *Client) Picture(ctx context.Context, source string) (Picture, PictureOptions, error) {
	if c.imagingURL == "" {
		return Picture{}, PictureOptions{}, ErrNoImaging
	}
	var r struct {
		Body struct {
			Resp struct {
				S struct {
					Backlight *struct {
						Mode string `xml:"Mode"`
					} `xml:"BacklightCompensation"`
					Brightness *float64 `xml:"Brightness"`
					Saturation *float64 `xml:"ColorSaturation"`
					Contrast   *float64 `xml:"Contrast"`
					IRCut      string   `xml:"IrCutFilter"`
					Sharpness  *float64 `xml:"Sharpness"`
					WDR        *struct {
						Mode  string   `xml:"Mode"`
						Level *float64 `xml:"Level"`
					} `xml:"WideDynamicRange"`
					Exposure *modeEl `xml:"Exposure"`
					Focus    *struct {
						Mode string `xml:"AutoFocusMode"`
					} `xml:"Focus"`
					WhiteBalance *modeEl `xml:"WhiteBalance"`
					Ext          *struct {
						Stabilization *modeEl `xml:"ImageStabilization"`
						Ext           *struct {
							Ext *struct {
								Tone  *modeEl `xml:"ToneCompensation"`
								Defog *modeEl `xml:"Defogging"`
								Noise *struct {
									Level *float64 `xml:"Level"`
								} `xml:"NoiseReduction"`
							} `xml:"Extension"`
						} `xml:"Extension"`
					} `xml:"Extension"`
				} `xml:"ImagingSettings"`
			} `xml:"GetImagingSettingsResponse"`
		} `xml:"Body"`
	}
	tok := `<timg:VideoSourceToken>` + xmlEscape(source) + `</timg:VideoSourceToken>`
	if err := c.call(ctx, c.imagingURL, true, `<timg:GetImagingSettings>`+tok+`</timg:GetImagingSettings>`, &r); err != nil {
		return Picture{}, PictureOptions{}, err
	}
	s := r.Body.Resp.S
	p := Picture{
		Brightness: s.Brightness,
		Contrast:   s.Contrast,
		Saturation: s.Saturation,
		Sharpness:  s.Sharpness,
		IRCut:      strings.TrimSpace(s.IRCut),
	}
	if s.Backlight != nil {
		p.Backlight = strings.TrimSpace(s.Backlight.Mode)
	}
	if s.WDR != nil {
		p.WDR = strings.TrimSpace(s.WDR.Mode)
		p.WDRLevel = s.WDR.Level
	}
	p.Exposure = s.Exposure.get()
	p.WhiteBalance = s.WhiteBalance.get()
	if s.Focus != nil {
		p.Focus = strings.TrimSpace(s.Focus.Mode)
	}
	if e := s.Ext; e != nil {
		p.Stabilization = e.Stabilization.get()
		if e.Ext != nil && e.Ext.Ext != nil {
			x := e.Ext.Ext
			p.Tone = x.Tone.get()
			p.Defog = x.Defog.get()
			if x.Noise != nil {
				p.NoiseReduction = x.Noise.Level
			}
		}
	}

	var o struct {
		Body struct {
			Resp struct {
				O struct {
					Backlight *struct {
						Mode []string `xml:"Mode"`
					} `xml:"BacklightCompensation"`
					Brightness *xmlRange `xml:"Brightness"`
					Saturation *xmlRange `xml:"ColorSaturation"`
					Contrast   *xmlRange `xml:"Contrast"`
					IRCut      []string  `xml:"IrCutFilterModes"`
					Sharpness  *xmlRange `xml:"Sharpness"`
					WDR        *struct {
						Mode  []string  `xml:"Mode"`
						Level *xmlRange `xml:"Level"`
					} `xml:"WideDynamicRange"`
					Exposure *modesEl `xml:"Exposure"`
					Focus    *struct {
						Modes []string `xml:"AutoFocusModes"`
					} `xml:"Focus"`
					WhiteBalance *modesEl `xml:"WhiteBalance"`
					Ext          *struct {
						Stabilization *modesEl `xml:"ImageStabilization"`
						Ext           *struct {
							Ext *struct {
								Tone  *modesEl `xml:"ToneCompensationOptions"`
								Defog *modesEl `xml:"DefoggingOptions"`
								Noise *struct {
									Level string `xml:"Level"`
								} `xml:"NoiseReductionOptions"`
							} `xml:"Extension"`
						} `xml:"Extension"`
					} `xml:"Extension"`
				} `xml:"ImagingOptions"`
			} `xml:"GetOptionsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.imagingURL, true, `<timg:GetOptions>`+tok+`</timg:GetOptions>`, &o); err != nil {
		return Picture{}, PictureOptions{}, err
	}
	oo := o.Body.Resp.O
	opts := PictureOptions{
		Brightness: oo.Brightness.get(),
		Contrast:   oo.Contrast.get(),
		Saturation: oo.Saturation.get(),
		Sharpness:  oo.Sharpness.get(),
		IRCut:      trimAll(oo.IRCut),
	}
	if oo.Backlight != nil {
		opts.Backlight = trimAll(oo.Backlight.Mode)
	}
	if oo.WDR != nil {
		opts.WDR = trimAll(oo.WDR.Mode)
		opts.WDRLevel = oo.WDR.Level.get()
	}
	opts.Exposure = oo.Exposure.get()
	opts.WhiteBalance = oo.WhiteBalance.get()
	if oo.Focus != nil {
		opts.Focus = trimAll(oo.Focus.Modes)
	}
	if e := oo.Ext; e != nil {
		opts.Stabilization = e.Stabilization.get()
		if e.Ext != nil && e.Ext.Ext != nil {
			x := e.Ext.Ext
			opts.Tone = x.Tone.get()
			opts.Defog = x.Defog.get()
			if x.Noise != nil && strings.EqualFold(strings.TrimSpace(x.Noise.Level), "true") {
				opts.NoiseReduction = &Range{Min: 0, Max: 1}
			}
		}
	}
	// Settings the camera reports but gives no range for can't be changed
	// safely, so they are shown read-only by leaving the option out.
	return p, opts, nil
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// SetPicture changes the picture settings that are set in p, keeping them
// after a restart. Elements go in the order the ONVIF schema lists them,
// which strict cameras require.
func (c *Client) SetPicture(ctx context.Context, source string, p Picture) error {
	if c.imagingURL == "" {
		return ErrNoImaging
	}
	var b strings.Builder
	if p.Backlight != "" {
		b.WriteString(`<tt:BacklightCompensation><tt:Mode>` + xmlEscape(p.Backlight) + `</tt:Mode></tt:BacklightCompensation>`)
	}
	if p.Brightness != nil {
		b.WriteString(`<tt:Brightness>` + num(*p.Brightness) + `</tt:Brightness>`)
	}
	if p.Saturation != nil {
		b.WriteString(`<tt:ColorSaturation>` + num(*p.Saturation) + `</tt:ColorSaturation>`)
	}
	if p.Contrast != nil {
		b.WriteString(`<tt:Contrast>` + num(*p.Contrast) + `</tt:Contrast>`)
	}
	mode := func(el, v string) {
		if v != "" {
			b.WriteString(`<tt:` + el + `><tt:Mode>` + xmlEscape(v) + `</tt:Mode></tt:` + el + `>`)
		}
	}
	mode("Exposure", p.Exposure)
	if p.Focus != "" {
		b.WriteString(`<tt:Focus><tt:AutoFocusMode>` + xmlEscape(p.Focus) + `</tt:AutoFocusMode></tt:Focus>`)
	}
	if p.IRCut != "" {
		b.WriteString(`<tt:IrCutFilter>` + xmlEscape(p.IRCut) + `</tt:IrCutFilter>`)
	}
	if p.Sharpness != nil {
		b.WriteString(`<tt:Sharpness>` + num(*p.Sharpness) + `</tt:Sharpness>`)
	}
	if p.WDR != "" {
		b.WriteString(`<tt:WideDynamicRange><tt:Mode>` + xmlEscape(p.WDR) + `</tt:Mode>`)
		if p.WDRLevel != nil {
			b.WriteString(`<tt:Level>` + num(*p.WDRLevel) + `</tt:Level>`)
		}
		b.WriteString(`</tt:WideDynamicRange>`)
	}
	mode("WhiteBalance", p.WhiteBalance)
	if p.Stabilization != "" || p.Tone != "" || p.Defog != "" || p.NoiseReduction != nil {
		// Newer settings sit in nested Extension elements, in schema order.
		b.WriteString(`<tt:Extension>`)
		mode("ImageStabilization", p.Stabilization)
		if p.Tone != "" || p.Defog != "" || p.NoiseReduction != nil {
			b.WriteString(`<tt:Extension><tt:Extension>`)
			mode("ToneCompensation", p.Tone)
			mode("Defogging", p.Defog)
			if p.NoiseReduction != nil {
				b.WriteString(`<tt:NoiseReduction><tt:Level>` + num(*p.NoiseReduction) + `</tt:Level></tt:NoiseReduction>`)
			}
			b.WriteString(`</tt:Extension></tt:Extension>`)
		}
		b.WriteString(`</tt:Extension>`)
	}
	if b.Len() == 0 {
		return nil
	}
	req := `<timg:SetImagingSettings><timg:VideoSourceToken>` + xmlEscape(source) +
		`</timg:VideoSourceToken><timg:ImagingSettings>` + b.String() +
		`</timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`
	var r struct{}
	return c.call(ctx, c.imagingURL, true, req, &r)
}

// Encoder is a video stream's encoder settings with what the camera
// allows for them.
type Encoder struct {
	// Token names the encoder configuration; Profile the media profile
	// that uses it.
	Token     string `json:"token"`
	Profile   string `json:"profile"`
	Name      string `json:"name"`
	Encoding  string `json:"encoding"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	FrameRate int    `json:"frame_rate"`
	Bitrate   int    `json:"bitrate_kbps"`
	// GOP is the key frame interval in frames; 0 when the camera does not
	// say.
	GOP     int     `json:"gop,omitempty"`
	Quality float64 `json:"quality"`

	Options EncoderOptions `json:"options"`

	raw encoderConfig
}

// Size is a picture size in pixels.
type Size struct {
	Width  int `xml:"Width" json:"width"`
	Height int `xml:"Height" json:"height"`
}

// EncoderOptions are the values the camera allows for an encoder.
type EncoderOptions struct {
	Sizes     []Size `json:"sizes,omitempty"`
	FrameRate *Range `json:"frame_rate,omitempty"`
	GOP       *Range `json:"gop,omitempty"`
	Quality   *Range `json:"quality,omitempty"`
	// Bitrate, in kbit/s, is only reported by some cameras.
	Bitrate *Range `json:"bitrate_kbps,omitempty"`
}

// EncoderChange is a change to an encoder; zero values are left as they
// are.
type EncoderChange struct {
	Width     int `json:"width"`
	Height    int `json:"height"`
	FrameRate int `json:"frame_rate"`
	Bitrate   int `json:"bitrate_kbps"`
	GOP       int `json:"gop"`
	// Quality is the camera's own image quality level, in its own range;
	// nil leaves it as it is.
	Quality *float64 `json:"quality,omitempty"`
}

// encoderConfig is a whole Media 1 VideoEncoderConfiguration, which must be
// sent back complete to change any part of it.
type encoderConfig struct {
	Token       string  `xml:"token,attr"`
	Name        string  `xml:"Name"`
	UseCount    int     `xml:"UseCount"`
	Encoding    string  `xml:"Encoding"`
	Resolution  Size    `xml:"Resolution"`
	Quality     float64 `xml:"Quality"`
	RateControl *struct {
		FrameRateLimit   int `xml:"FrameRateLimit"`
		EncodingInterval int `xml:"EncodingInterval"`
		BitrateLimit     int `xml:"BitrateLimit"`
	} `xml:"RateControl"`
	MPEG4 *struct {
		GovLength    int    `xml:"GovLength"`
		Mpeg4Profile string `xml:"Mpeg4Profile"`
	} `xml:"MPEG4"`
	H264 *struct {
		GovLength   int    `xml:"GovLength"`
		H264Profile string `xml:"H264Profile"`
	} `xml:"H264"`
	Multicast *struct {
		Address struct {
			Type        string `xml:"Type"`
			IPv4Address string `xml:"IPv4Address"`
			IPv6Address string `xml:"IPv6Address"`
		} `xml:"Address"`
		Port      int    `xml:"Port"`
		TTL       int    `xml:"TTL"`
		AutoStart string `xml:"AutoStart"`
	} `xml:"Multicast"`
	SessionTimeout string `xml:"SessionTimeout"`
}

// Encoders lists the encoder settings of the camera's video profiles.
func (c *Client) Encoders(ctx context.Context) ([]Encoder, error) {
	if c.mediaURL == "" {
		return nil, fmt.Errorf("call Connect first")
	}
	var r struct {
		Body struct {
			Resp struct {
				Profiles []struct {
					Token string         `xml:"token,attr"`
					Name  string         `xml:"Name"`
					Video *encoderConfig `xml:"VideoEncoderConfiguration"`
				} `xml:"Profiles"`
			} `xml:"GetProfilesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.mediaURL, true, `<trt:GetProfiles/>`, &r); err != nil {
		return nil, err
	}
	var out []Encoder
	seen := map[string]bool{}
	for _, p := range r.Body.Resp.Profiles {
		v := p.Video
		if v == nil || v.Token == "" || seen[v.Token] {
			continue
		}
		seen[v.Token] = true
		e := Encoder{
			Token:    v.Token,
			Profile:  p.Token,
			Name:     strings.TrimSpace(p.Name),
			Encoding: strings.TrimSpace(v.Encoding),
			Width:    v.Resolution.Width,
			Height:   v.Resolution.Height,
			Quality:  v.Quality,
			raw:      *v,
		}
		if v.RateControl != nil {
			e.FrameRate = v.RateControl.FrameRateLimit
			e.Bitrate = v.RateControl.BitrateLimit
		}
		if v.H264 != nil {
			e.GOP = v.H264.GovLength
		} else if v.MPEG4 != nil {
			e.GOP = v.MPEG4.GovLength
		}
		e.Options, _ = c.encoderOptions(ctx, v.Token, p.Token, e.Encoding)
		out = append(out, e)
	}
	return out, nil
}

func (c *Client) encoderOptions(ctx context.Context, token, profile, encoding string) (EncoderOptions, error) {
	type codec struct {
		Sizes     []Size    `xml:"ResolutionsAvailable"`
		GOP       *xmlRange `xml:"GovLengthRange"`
		FrameRate *xmlRange `xml:"FrameRateRange"`
	}
	var r struct {
		Body struct {
			Resp struct {
				O struct {
					Quality   *xmlRange `xml:"QualityRange"`
					JPEG      *codec    `xml:"JPEG"`
					MPEG4     *codec    `xml:"MPEG4"`
					H264      *codec    `xml:"H264"`
					Extension *struct {
						H264 *struct {
							Bitrate *xmlRange `xml:"BitrateRange"`
						} `xml:"H264"`
						JPEG *struct {
							Bitrate *xmlRange `xml:"BitrateRange"`
						} `xml:"JPEG"`
						MPEG4 *struct {
							Bitrate *xmlRange `xml:"BitrateRange"`
						} `xml:"MPEG4"`
					} `xml:"Extension"`
				} `xml:"Options"`
			} `xml:"GetVideoEncoderConfigurationOptionsResponse"`
		} `xml:"Body"`
	}
	req := `<trt:GetVideoEncoderConfigurationOptions><trt:ConfigurationToken>` + xmlEscape(token) +
		`</trt:ConfigurationToken><trt:ProfileToken>` + xmlEscape(profile) +
		`</trt:ProfileToken></trt:GetVideoEncoderConfigurationOptions>`
	if err := c.call(ctx, c.mediaURL, true, req, &r); err != nil {
		return EncoderOptions{}, err
	}
	o := r.Body.Resp.O
	out := EncoderOptions{Quality: o.Quality.get()}
	var cd *codec
	var br *xmlRange
	switch strings.ToUpper(encoding) {
	case "H264":
		cd = o.H264
		if o.Extension != nil && o.Extension.H264 != nil {
			br = o.Extension.H264.Bitrate
		}
	case "MPEG4":
		cd = o.MPEG4
		if o.Extension != nil && o.Extension.MPEG4 != nil {
			br = o.Extension.MPEG4.Bitrate
		}
	case "JPEG":
		cd = o.JPEG
		if o.Extension != nil && o.Extension.JPEG != nil {
			br = o.Extension.JPEG.Bitrate
		}
	}
	out.Bitrate = br.get()
	if cd != nil {
		for _, s := range cd.Sizes {
			if s.Width > 0 && s.Height > 0 {
				out.Sizes = append(out.Sizes, s)
			}
		}
		out.FrameRate = cd.FrameRate.get()
		out.GOP = cd.GOP.get()
	}
	return out, nil
}

// SetEncoder changes an encoder, sending its whole configuration back with
// the change, kept after a restart.
func (c *Client) SetEncoder(ctx context.Context, token string, ch EncoderChange) error {
	list, err := c.Encoders(ctx)
	if err != nil {
		return err
	}
	var e *Encoder
	for i := range list {
		if list[i].Token == token {
			e = &list[i]
		}
	}
	if e == nil {
		return fmt.Errorf("camera has no encoder %q", token)
	}
	v := e.raw
	if ch.Width > 0 && ch.Height > 0 {
		v.Resolution = Size{Width: ch.Width, Height: ch.Height}
	}
	if ch.Quality != nil {
		v.Quality = *ch.Quality
	}
	if v.RateControl != nil {
		if ch.FrameRate > 0 {
			v.RateControl.FrameRateLimit = ch.FrameRate
		}
		if ch.Bitrate > 0 {
			v.RateControl.BitrateLimit = ch.Bitrate
		}
	}
	if ch.GOP > 0 {
		if v.H264 != nil {
			v.H264.GovLength = ch.GOP
		} else if v.MPEG4 != nil {
			v.MPEG4.GovLength = ch.GOP
		}
	}
	req := `<trt:SetVideoEncoderConfiguration>` + encoderXML(v) +
		`<trt:ForcePersistence>true</trt:ForcePersistence></trt:SetVideoEncoderConfiguration>`
	var r struct{}
	return c.call(ctx, c.mediaURL, true, req, &r)
}

// encoderXML writes a configuration in the order the schema gives.
func encoderXML(v encoderConfig) string {
	el := func(name, val string) string { return `<tt:` + name + `>` + val + `</tt:` + name + `>` }
	var b strings.Builder
	b.WriteString(`<trt:Configuration token="` + xmlEscape(v.Token) + `">`)
	b.WriteString(el("Name", xmlEscape(v.Name)))
	b.WriteString(el("UseCount", strconv.Itoa(v.UseCount)))
	b.WriteString(el("Encoding", xmlEscape(strings.TrimSpace(v.Encoding))))
	b.WriteString(`<tt:Resolution>` + el("Width", strconv.Itoa(v.Resolution.Width)) + el("Height", strconv.Itoa(v.Resolution.Height)) + `</tt:Resolution>`)
	b.WriteString(el("Quality", num(v.Quality)))
	if rc := v.RateControl; rc != nil {
		b.WriteString(`<tt:RateControl>` + el("FrameRateLimit", strconv.Itoa(rc.FrameRateLimit)) +
			el("EncodingInterval", strconv.Itoa(max(rc.EncodingInterval, 1))) +
			el("BitrateLimit", strconv.Itoa(rc.BitrateLimit)) + `</tt:RateControl>`)
	}
	if m := v.MPEG4; m != nil {
		b.WriteString(`<tt:MPEG4>` + el("GovLength", strconv.Itoa(m.GovLength)) + el("Mpeg4Profile", xmlEscape(strings.TrimSpace(m.Mpeg4Profile))) + `</tt:MPEG4>`)
	}
	if h := v.H264; h != nil {
		b.WriteString(`<tt:H264>` + el("GovLength", strconv.Itoa(h.GovLength)) + el("H264Profile", xmlEscape(strings.TrimSpace(h.H264Profile))) + `</tt:H264>`)
	}
	m := v.Multicast
	if m == nil {
		// The schema requires Multicast; an unused one is all zeros.
		b.WriteString(`<tt:Multicast><tt:Address><tt:Type>IPv4</tt:Type><tt:IPv4Address>0.0.0.0</tt:IPv4Address></tt:Address>` +
			el("Port", "0") + el("TTL", "0") + el("AutoStart", "false") + `</tt:Multicast>`)
	} else {
		typ := strings.TrimSpace(m.Address.Type)
		if typ == "" {
			typ = "IPv4"
		}
		b.WriteString(`<tt:Multicast><tt:Address>` + el("Type", xmlEscape(typ)))
		if a := strings.TrimSpace(m.Address.IPv4Address); a != "" || typ == "IPv4" {
			if a == "" {
				a = "0.0.0.0"
			}
			b.WriteString(el("IPv4Address", xmlEscape(a)))
		}
		if a := strings.TrimSpace(m.Address.IPv6Address); a != "" {
			b.WriteString(el("IPv6Address", xmlEscape(a)))
		}
		auto := strings.TrimSpace(m.AutoStart)
		if auto == "" {
			auto = "false"
		}
		b.WriteString(`</tt:Address>` + el("Port", strconv.Itoa(m.Port)) + el("TTL", strconv.Itoa(m.TTL)) + el("AutoStart", xmlEscape(auto)) + `</tt:Multicast>`)
	}
	st := strings.TrimSpace(v.SessionTimeout)
	if st == "" {
		st = "PT60S"
	}
	b.WriteString(el("SessionTimeout", xmlEscape(st)))
	b.WriteString(`</trt:Configuration>`)
	return b.String()
}
