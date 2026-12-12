package onvif

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Aim is a click or a box on the picture, for click to point. X and Y are
// the click, or the middle of the box, as fractions of the picture from
// its top-left corner. W and H are the box's size as fractions of the
// picture, 0 for a click. Out zooms out instead of in: the picture as it
// is now shrinks into the box. Aspect is the picture's width over its
// height, 0 for 16:9.
type Aim struct {
	X, Y, W, H float64
	Out        bool
	Aspect     float64
}

// Zoom is how many times the box makes the picture bigger (or smaller,
// with Out): 1 for a click.
func (a Aim) Zoom() float64 {
	side := max(a.W, a.H)
	if side <= 0 || side >= 1 {
		return 1
	}
	return min(1/side, maxAimZoom)
}

// maxAimZoom caps one box zoom, so a tiny box can't ask for the moon.
const maxAimZoom = 40

// How a point move was made, as Point reports it.
const (
	PointFOV       = "fov"       // ONVIF relative move in field-of-view units: exact
	PointHikvision = "hikvision" // Hikvision 3D positioning: exact
	PointEstimate  = "estimate"  // ONVIF generic relative move, field of view guessed
)

// Assumptions for cameras that can't take a move in field-of-view units:
// the widest horizontal view, the optical zoom range, and how many
// degrees one generic unit of pan and tilt turns (pan -1 to 1 is a full
// turn; tilt -1 to 1 is about a quarter turn on a dome).
const (
	guessWideFOV     = 60.0
	guessZoomRatio   = 20.0
	guessPanDegrees  = 180.0
	guessTiltDegrees = 45.0
)

// SpaceRange is a numeric range a camera reports for a PTZ space.
type SpaceRange struct{ Min, Max float64 }

// interp maps v from -1..1 onto the range.
func (r SpaceRange) interp(v float64) float64 {
	v = max(-1, min(1, v))
	return r.Min + (v+1)/2*(r.Max-r.Min)
}

// PTZSpaces says which relative moves a camera's PTZ node takes.
type PTZSpaces struct {
	// FOVPanTilt is the URI of the pan/tilt space in field-of-view units,
	// empty when the camera has none.
	FOVPanTilt string
	FOVX, FOVY SpaceRange
	// FOVZoom is the URI of the zoom space in field-of-view units (target
	// view over current view), empty when the camera has none.
	FOVZoom      string
	FOVZoomRange SpaceRange
	// GenericZoom is true when the camera takes relative zoom in its
	// generic -1 to 1 units.
	GenericZoom bool
}

const (
	fovPanTiltSuffix = "TranslationSpaceFov"
)

// Spaces reads the PTZ node's supported spaces.
func (c *Client) Spaces(ctx context.Context) (PTZSpaces, error) {
	if c.ptzURL == "" {
		return PTZSpaces{}, ErrNoPTZ
	}
	type space struct {
		URI    string `xml:"URI"`
		XRange struct {
			Min string `xml:"Min"`
			Max string `xml:"Max"`
		} `xml:"XRange"`
		YRange struct {
			Min string `xml:"Min"`
			Max string `xml:"Max"`
		} `xml:"YRange"`
	}
	var r struct {
		Body struct {
			Resp struct {
				Nodes []struct {
					Spaces struct {
						PanTilt []space `xml:"RelativePanTiltTranslationSpace"`
						Zoom    []space `xml:"RelativeZoomTranslationSpace"`
					} `xml:"SupportedPTZSpaces"`
				} `xml:"PTZNode"`
			} `xml:"GetNodesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.ptzURL, true, `<tptz:GetNodes/>`, &r); err != nil {
		return PTZSpaces{}, err
	}
	rng := func(lo, hi string) SpaceRange {
		a, errA := strconv.ParseFloat(strings.TrimSpace(lo), 64)
		b, errB := strconv.ParseFloat(strings.TrimSpace(hi), 64)
		if errA != nil || errB != nil || math.IsInf(a, 0) || math.IsInf(b, 0) || math.IsNaN(a) || math.IsNaN(b) || a >= b {
			return SpaceRange{-1, 1}
		}
		return SpaceRange{a, b}
	}
	var out PTZSpaces
	for _, n := range r.Body.Resp.Nodes {
		for _, s := range n.Spaces.PanTilt {
			uri := strings.TrimSpace(s.URI)
			if strings.HasSuffix(uri, fovPanTiltSuffix) && out.FOVPanTilt == "" {
				out.FOVPanTilt = uri
				out.FOVX = rng(s.XRange.Min, s.XRange.Max)
				out.FOVY = rng(s.YRange.Min, s.YRange.Max)
			}
		}
		for _, s := range n.Spaces.Zoom {
			uri := strings.TrimSpace(s.URI)
			switch {
			case strings.HasSuffix(uri, fovPanTiltSuffix) && out.FOVZoom == "":
				out.FOVZoom = uri
				out.FOVZoomRange = rng(s.XRange.Min, s.XRange.Max)
			case strings.HasSuffix(uri, "TranslationGenericSpace"):
				out.GenericZoom = true
			}
		}
	}
	return out, nil
}

// RelativeMove moves pan/tilt and zoom by the given amounts. An empty
// space is the camera's generic space; hasPT and hasZoom pick the axes.
func (c *Client) RelativeMove(ctx context.Context, profile string, hasPT bool, ptSpace string, x, y float64, hasZoom bool, zSpace string, z float64) error {
	if c.ptzURL == "" {
		return ErrNoPTZ
	}
	if !hasPT && !hasZoom {
		return nil
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	sp := func(s string) string {
		if s == "" {
			return ""
		}
		return ` space="` + xmlEscape(s) + `"`
	}
	var b strings.Builder
	b.WriteString(`<tptz:RelativeMove><tptz:ProfileToken>` + xmlEscape(profile) + `</tptz:ProfileToken><tptz:Translation>`)
	if hasPT {
		b.WriteString(`<tt:PanTilt x="` + f(x) + `" y="` + f(y) + `"` + sp(ptSpace) + `/>`)
	}
	if hasZoom {
		b.WriteString(`<tt:Zoom x="` + f(z) + `"` + sp(zSpace) + `/>`)
	}
	b.WriteString(`</tptz:Translation></tptz:RelativeMove>`)
	var r struct{}
	return c.call(ctx, c.ptzURL, true, b.String(), &r)
}

// ZoomPosition reads the camera's zoom position, 0 (wide) to 1 (tele) in
// the generic space.
func (c *Client) ZoomPosition(ctx context.Context, profile string) (float64, error) {
	if c.ptzURL == "" {
		return 0, ErrNoPTZ
	}
	var r struct {
		Body struct {
			Resp struct {
				Status struct {
					Position struct {
						Zoom struct {
							X string `xml:"x,attr"`
						} `xml:"Zoom"`
					} `xml:"Position"`
				} `xml:"PTZStatus"`
			} `xml:"GetStatusResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.ptzURL, true, `<tptz:GetStatus><tptz:ProfileToken>`+xmlEscape(profile)+`</tptz:ProfileToken></tptz:GetStatus>`, &r); err != nil {
		return 0, err
	}
	z, err := strconv.ParseFloat(strings.TrimSpace(r.Body.Resp.Status.Position.Zoom.X), 64)
	if err != nil {
		return 0, fmt.Errorf("camera did not report its zoom")
	}
	return max(0, min(1, z)), nil
}

// PointFOV turns the camera to the aim with a relative move in
// field-of-view units. sp must have a FOVPanTilt space.
func (c *Client) PointFOV(ctx context.Context, profile string, sp PTZSpaces, a Aim) error {
	pan := sp.FOVX.interp((a.X - 0.5) * 2)
	tilt := sp.FOVY.interp((0.5 - a.Y) * 2)
	hasZoom, zSpace, z := c.zoomStep(sp, a)
	return c.RelativeMove(ctx, profile, true, sp.FOVPanTilt, pan, tilt, hasZoom, zSpace, z)
}

// zoomStep works out the zoom part of a point move.
func (c *Client) zoomStep(sp PTZSpaces, a Aim) (bool, string, float64) {
	m := a.Zoom()
	if m <= 1.001 {
		return false, "", 0
	}
	// Field-of-view zoom is the new view over the old one: under 1 zooms
	// in. Only trust it when the camera's range says it is a ratio.
	if sp.FOVZoom != "" && sp.FOVZoomRange.Min >= 0 {
		v := 1 / m
		if a.Out {
			v = m
		}
		return true, sp.FOVZoom, max(sp.FOVZoomRange.Min, min(sp.FOVZoomRange.Max, v))
	}
	if !sp.GenericZoom {
		return false, "", 0
	}
	d := math.Log(m) / math.Log(guessZoomRatio)
	if a.Out {
		d = -d
	}
	return true, "", max(-1, min(1, d))
}

// PointEstimate turns the camera to the aim with a generic relative move,
// guessing the field of view from the zoom position. It lands near the
// spot rather than on it; another click closes in.
func (c *Client) PointEstimate(ctx context.Context, profile string, sp PTZSpaces, a Aim) error {
	z, err := c.ZoomPosition(ctx, profile)
	if err != nil {
		z = 0
	}
	aspect := a.Aspect
	if aspect <= 0 {
		aspect = 16.0 / 9
	}
	hfov := guessWideFOV / math.Pow(guessZoomRatio, z)
	vfov := 2 * math.Atan(math.Tan(hfov*math.Pi/360)/aspect) * 180 / math.Pi
	pan := (a.X - 0.5) * hfov / guessPanDegrees
	tilt := (0.5 - a.Y) * vfov / guessTiltDegrees
	hasZoom, zSpace, dz := c.zoomStep(PTZSpaces{GenericZoom: sp.GenericZoom}, a)
	return c.RelativeMove(ctx, profile, true, "", max(-1, min(1, pan)), max(-1, min(1, tilt)), hasZoom, zSpace, dz)
}

// HikvisionHas3D asks a Hikvision camera, over its ISAPI web interface,
// whether it does 3D positioning (click to centre, box to zoom).
func (c *Client) HikvisionHas3D(ctx context.Context) (bool, error) {
	status, body, err := c.isapi(ctx, http.MethodGet, "/ISAPI/PTZCtrl/channels/1/capabilities", "")
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, nil
	}
	var caps struct {
		Has3D string `xml:"isSupportPosition3D"`
	}
	if err := xml.Unmarshal(body, &caps); err != nil {
		return false, nil
	}
	return strings.EqualFold(strings.TrimSpace(caps.Has3D), "true"), nil
}

// PointHikvision uses a Hikvision camera's 3D positioning. Its points run
// 0 to 255 across the picture, with the origin at the bottom left. A box
// drawn from top left to bottom right zooms in; the other way zooms out.
func (c *Client) PointHikvision(ctx context.Context, a Aim) error {
	px := func(v float64) int { return int(math.Round(max(0, min(1, v)) * 255)) }
	py := func(v float64) int { return 255 - px(v) }
	x1, y1, x2, y2 := a.X, a.Y, a.X, a.Y
	if a.Zoom() > 1.001 {
		x1, y1 = a.X-a.W/2, a.Y-a.H/2
		x2, y2 = a.X+a.W/2, a.Y+a.H/2
		if a.Out {
			x1, y1, x2, y2 = x2, y2, x1, y1
		}
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>`+
		`<position3D><StartPoint><positionX>%d</positionX><positionY>%d</positionY></StartPoint>`+
		`<EndPoint><positionX>%d</positionX><positionY>%d</positionY></EndPoint></position3D>`,
		px(x1), py(y1), px(x2), py(y2))
	status, resp, err := c.isapi(ctx, http.MethodPut, "/ISAPI/PTZCtrl/channels/1/position3D", body)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("camera refused 3D positioning (HTTP %d): %s", status, isapiReason(resp))
	}
	return nil
}

func isapiReason(b []byte) string {
	var r struct {
		Sub string `xml:"subStatusCode"`
		Str string `xml:"statusString"`
	}
	if xml.Unmarshal(b, &r) == nil && (r.Sub != "" || r.Str != "") {
		return strings.TrimSpace(r.Str + " " + r.Sub)
	}
	return "no reason given"
}

// isapi sends a request to the camera's own web interface on the host and
// port of its ONVIF address, answering a digest or basic challenge.
func (c *Client) isapi(ctx context.Context, method, path, body string) (int, []byte, error) {
	du, err := url.Parse(c.DeviceURL)
	if err != nil || du.Host == "" {
		return 0, nil, fmt.Errorf("bad camera address %q", c.DeviceURL)
	}
	uri := du.Scheme + "://" + du.Host + path
	send := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, uri, bytes.NewBufferString(body))
		if err != nil {
			return nil, err
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/xml")
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return c.HTTP.Do(req)
	}
	res, err := send("")
	if err != nil {
		return 0, nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		challenges := res.Header.Values("WWW-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		auth := ""
		for _, ch := range challenges {
			if strings.HasPrefix(strings.ToLower(ch), "digest ") {
				auth = digestAuth(ch, c.Username, c.Password, method, uri)
				break
			}
		}
		if auth == "" {
			req, _ := http.NewRequest(method, uri, nil)
			req.SetBasicAuth(c.Username, c.Password)
			auth = req.Header.Get("Authorization")
		}
		if res, err = send(auth); err != nil {
			return 0, nil, err
		}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		return 0, nil, ErrUnauthorized
	}
	return res.StatusCode, data, nil
}
