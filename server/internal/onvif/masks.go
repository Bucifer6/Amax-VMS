package onvif

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrNoMasks means the camera cannot draw privacy masks over ONVIF (it
// has no Media2 service or no mask support).
var ErrNoMasks = errors.New("camera cannot hide areas itself over ONVIF")

const media2NS = "http://www.onvif.org/ver20/media/wsdl"

// media2URL finds the camera's Media2 service, which privacy masks need.
func (c *Client) media2URL(ctx context.Context) (string, error) {
	var r struct {
		Body struct {
			Resp struct {
				Services []struct {
					Namespace string `xml:"Namespace"`
					XAddr     string `xml:"XAddr"`
				} `xml:"Service"`
			} `xml:"GetServicesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetServices><tds:IncludeCapability>false</tds:IncludeCapability></tds:GetServices>`, &r); err != nil {
		return "", err
	}
	for _, s := range r.Body.Resp.Services {
		if strings.TrimSpace(s.Namespace) == media2NS && strings.TrimSpace(s.XAddr) != "" {
			return c.sameHost(strings.TrimSpace(s.XAddr)), nil
		}
	}
	return "", ErrNoMasks
}

// MaskArea is one area to hide, as corners from 0,0 (top left) to 1,1.
type MaskArea [][2]float64

// SetPrivacyMasks replaces the masks the server made before (old, by
// token, hiding oldAreas) with one black mask per area, drawn by the
// camera itself so live video, recordings and exports all hide them. It
// returns the new masks' tokens. Masks made on the camera by other means
// are left alone.
//
// The new masks are made before the old ones are deleted, so a mask the
// camera refuses leaves the old ones hiding what they hid. When the
// camera has no room for both, the old ones go first, and are drawn
// again if the new ones can't be made. On error it returns the tokens of
// the server's masks left on the camera.
func (c *Client) SetPrivacyMasks(ctx context.Context, old []string, oldAreas, areas []MaskArea) ([]string, error) {
	m2, err := c.media2URL(ctx)
	if err != nil {
		return old, err
	}
	var cfg struct {
		Body struct {
			Resp struct {
				Configs []struct {
					Token string `xml:"token,attr"`
				} `xml:"Configurations"`
			} `xml:"GetVideoSourceConfigurationsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, m2, true, `<tr2:GetVideoSourceConfigurations/>`, &cfg); err != nil {
		return old, err
	}
	if len(cfg.Body.Resp.Configs) == 0 || strings.TrimSpace(cfg.Body.Resp.Configs[0].Token) == "" {
		return old, fmt.Errorf("camera has no video source configuration")
	}
	source := strings.TrimSpace(cfg.Body.Resp.Configs[0].Token)

	maxMasks := 0
	if len(areas) > 0 {
		var opt struct {
			Body struct {
				Resp struct {
					Options struct {
						MaxMasks  int      `xml:"MaxMasks,attr"`
						MaxPoints int      `xml:"MaxPoints,attr"`
						Types     []string `xml:"Types"`
					} `xml:"Options"`
				} `xml:"GetMaskOptionsResponse"`
			} `xml:"Body"`
		}
		if err := c.call(ctx, m2, true, `<tr2:GetMaskOptions><tr2:ConfigurationToken>`+xmlEscape(source)+`</tr2:ConfigurationToken></tr2:GetMaskOptions>`, &opt); err != nil {
			return old, fmt.Errorf("%w: %v", ErrNoMasks, err)
		}
		o := opt.Body.Resp.Options
		if o.MaxMasks > 0 && len(areas) > o.MaxMasks {
			return old, fmt.Errorf("this camera can hide at most %d areas", o.MaxMasks)
		}
		for _, a := range areas {
			if o.MaxPoints > 0 && len(a) > o.MaxPoints {
				return old, fmt.Errorf("this camera takes areas of at most %d corners", o.MaxPoints)
			}
		}
		maxMasks = o.MaxMasks
	}

	if maxMasks == 0 || len(old)+len(areas) <= maxMasks {
		made, err := c.createMasks(ctx, m2, source, areas)
		if err == nil {
			c.deleteMasks(ctx, m2, old)
			return made, nil
		}
		c.deleteMasks(ctx, m2, made)
		return old, err
	}
	c.deleteMasks(ctx, m2, old)
	made, err := c.createMasks(ctx, m2, source, areas)
	if err == nil {
		return made, nil
	}
	c.deleteMasks(ctx, m2, made)
	again, err2 := c.createMasks(ctx, m2, source, oldAreas)
	if err2 != nil {
		c.deleteMasks(ctx, m2, again)
		return nil, fmt.Errorf("%w; the areas hidden before could not be hidden again either: %v", err, err2)
	}
	return again, err
}

// createMasks makes one black mask per area. It returns the tokens of
// those it made, even when one fails.
func (c *Client) createMasks(ctx context.Context, m2, source string, areas []MaskArea) ([]string, error) {
	var made []string
	for _, a := range areas {
		var b strings.Builder
		for _, p := range a {
			// ONVIF runs -1 to 1, left to right and bottom to top.
			x := strconv.FormatFloat(p[0]*2-1, 'f', 4, 64)
			y := strconv.FormatFloat(1-p[1]*2, 'f', 4, 64)
			b.WriteString(`<tt:Point x="` + x + `" y="` + y + `"/>`)
		}
		req := `<tr2:CreateMask><tr2:Mask>` +
			`<tt:ConfigurationToken>` + xmlEscape(source) + `</tt:ConfigurationToken>` +
			`<tt:Polygon>` + b.String() + `</tt:Polygon>` +
			`<tt:Type>Color</tt:Type>` +
			`<tt:Color X="16" Y="128" Z="128" Colorspace="http://www.onvif.org/ver10/colorspace/YCbCr"/>` +
			`<tt:Enabled>true</tt:Enabled>` +
			`</tr2:Mask></tr2:CreateMask>`
		var r struct {
			Body struct {
				Resp struct {
					Token string `xml:"Token"`
				} `xml:"CreateMaskResponse"`
			} `xml:"Body"`
		}
		if err := c.call(ctx, m2, true, req, &r); err != nil {
			return made, err
		}
		made = append(made, strings.TrimSpace(r.Body.Resp.Token))
	}
	return made, nil
}

// deleteMasks deletes masks by token. A mask removed on the camera
// already is fine.
func (c *Client) deleteMasks(ctx context.Context, m2 string, tokens []string) {
	for _, t := range tokens {
		var ignore struct{}
		_ = c.call(ctx, m2, true, `<tr2:DeleteMask><tr2:Token>`+xmlEscape(t)+`</tr2:Token></tr2:DeleteMask>`, &ignore)
	}
}
