package onvif

import (
	"context"
	"strings"
)

// Relay is a camera's digital output, which can switch a gate, a light or
// a siren.
type Relay struct {
	Token string `json:"token"`
	// Mode is Bistable (stays as set) or Monostable (returns to idle after
	// DelayTime by itself).
	Mode      string `json:"mode"`
	DelayTime string `json:"delay_time,omitempty"`
	// IdleState is open or closed: the contact when the relay is inactive.
	IdleState string `json:"idle_state"`
}

// RelayOutputs lists the camera's digital outputs; none is not an error.
func (c *Client) RelayOutputs(ctx context.Context) ([]Relay, error) {
	var r struct {
		Body struct {
			Resp struct {
				Outputs []struct {
					Token      string `xml:"token,attr"`
					Properties struct {
						Mode      string `xml:"Mode"`
						DelayTime string `xml:"DelayTime"`
						IdleState string `xml:"IdleState"`
					} `xml:"Properties"`
				} `xml:"RelayOutputs"`
			} `xml:"GetRelayOutputsResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetRelayOutputs/>`, &r); err != nil {
		return nil, err
	}
	out := []Relay{}
	for _, o := range r.Body.Resp.Outputs {
		out = append(out, Relay{
			Token:     o.Token,
			Mode:      strings.TrimSpace(o.Properties.Mode),
			DelayTime: strings.TrimSpace(o.Properties.DelayTime),
			IdleState: strings.TrimSpace(o.Properties.IdleState),
		})
	}
	return out, nil
}

// SetRelay makes a digital output active or inactive.
func (c *Client) SetRelay(ctx context.Context, token string, active bool) error {
	state := "inactive"
	if active {
		state = "active"
	}
	req := `<tds:SetRelayOutputState><tds:RelayOutputToken>` + xmlEscape(token) +
		`</tds:RelayOutputToken><tds:LogicalState>` + state + `</tds:LogicalState></tds:SetRelayOutputState>`
	var r struct{}
	return c.call(ctx, c.DeviceURL, true, req, &r)
}
