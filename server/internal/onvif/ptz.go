package onvif

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrNoPTZ means the camera has no PTZ service or no profile that uses it.
var ErrNoPTZ = errors.New("camera has no pan, tilt or zoom control")

// Preset is a saved PTZ position.
type Preset struct {
	Token string `json:"token"`
	Name  string `json:"name"`
}

// PTZProfile returns the token of the first media profile with a PTZ
// configuration, or ErrNoPTZ. Call Connect first.
func (c *Client) PTZProfile(ctx context.Context) (string, error) {
	if c.mediaURL == "" {
		return "", fmt.Errorf("call Connect first")
	}
	if c.ptzURL == "" {
		return "", ErrNoPTZ
	}
	var r struct {
		Body struct {
			Resp struct {
				Profiles []struct {
					Token string    `xml:"token,attr"`
					PTZ   *struct{} `xml:"PTZConfiguration"`
				} `xml:"Profiles"`
			} `xml:"GetProfilesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.mediaURL, true, `<trt:GetProfiles/>`, &r); err != nil {
		return "", err
	}
	for _, p := range r.Body.Resp.Profiles {
		if p.PTZ != nil {
			return p.Token, nil
		}
	}
	return "", ErrNoPTZ
}

// ContinuousMove starts moving at the given speeds, each from -1 to 1
// (pan right, tilt up and zoom in are positive). The camera stops by
// itself after timeout, so a lost client can't leave it moving.
func (c *Client) ContinuousMove(ctx context.Context, profile string, pan, tilt, zoom float64, timeout time.Duration) error {
	if c.ptzURL == "" {
		return ErrNoPTZ
	}
	var b strings.Builder
	b.WriteString(`<tptz:ContinuousMove><tptz:ProfileToken>` + xmlEscape(profile) + `</tptz:ProfileToken><tptz:Velocity>`)
	// Send only the axes that move: zoom-only cameras reject PanTilt.
	if pan != 0 || tilt != 0 {
		b.WriteString(`<tt:PanTilt x="` + speed(pan) + `" y="` + speed(tilt) + `"/>`)
	}
	if zoom != 0 {
		b.WriteString(`<tt:Zoom x="` + speed(zoom) + `"/>`)
	}
	b.WriteString(`</tptz:Velocity>`)
	if timeout > 0 {
		b.WriteString(`<tptz:Timeout>PT` + strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64) + `S</tptz:Timeout>`)
	}
	b.WriteString(`</tptz:ContinuousMove>`)
	var r struct{}
	return c.call(ctx, c.ptzURL, true, b.String(), &r)
}

// Stop stops pan, tilt and zoom.
func (c *Client) Stop(ctx context.Context, profile string) error {
	if c.ptzURL == "" {
		return ErrNoPTZ
	}
	var r struct{}
	return c.call(ctx, c.ptzURL, true, `<tptz:Stop><tptz:ProfileToken>`+xmlEscape(profile)+
		`</tptz:ProfileToken><tptz:PanTilt>true</tptz:PanTilt><tptz:Zoom>true</tptz:Zoom></tptz:Stop>`, &r)
}

// Presets lists the camera's saved positions.
func (c *Client) Presets(ctx context.Context, profile string) ([]Preset, error) {
	if c.ptzURL == "" {
		return nil, ErrNoPTZ
	}
	var r struct {
		Body struct {
			Resp struct {
				Presets []struct {
					Token string `xml:"token,attr"`
					Name  string `xml:"Name"`
				} `xml:"Preset"`
			} `xml:"GetPresetsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.ptzURL, true, `<tptz:GetPresets><tptz:ProfileToken>`+xmlEscape(profile)+`</tptz:ProfileToken></tptz:GetPresets>`, &r); err != nil {
		return nil, err
	}
	out := []Preset{}
	for _, p := range r.Body.Resp.Presets {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = "Preset " + p.Token
		}
		out = append(out, Preset{Token: p.Token, Name: name})
	}
	return out, nil
}

// GotoPreset moves to a saved position.
func (c *Client) GotoPreset(ctx context.Context, profile, preset string) error {
	if c.ptzURL == "" {
		return ErrNoPTZ
	}
	var r struct{}
	return c.call(ctx, c.ptzURL, true, `<tptz:GotoPreset><tptz:ProfileToken>`+xmlEscape(profile)+
		`</tptz:ProfileToken><tptz:PresetToken>`+xmlEscape(preset)+`</tptz:PresetToken></tptz:GotoPreset>`, &r)
}

func speed(v float64) string {
	v = max(-1, min(1, v))
	return strconv.FormatFloat(v, 'f', 3, 64)
}

// GotoHome moves to the camera's home position.
func (c *Client) GotoHome(ctx context.Context, profile string) error {
	if c.ptzURL == "" {
		return ErrNoPTZ
	}
	var r struct{}
	return c.call(ctx, c.ptzURL, true, `<tptz:GotoHomePosition><tptz:ProfileToken>`+xmlEscape(profile)+
		`</tptz:ProfileToken></tptz:GotoHomePosition>`, &r)
}
